import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'
const root = process.env.FCP_LAB_DIR
assert.ok(root)
const read = async (name) => JSON.parse(await readFile(join(root, name + '.json'), 'utf8'))
const { web } = await read('test')
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({
  channel: process.env.FCP_BROWSER || 'chrome',
  headless: true,
  args: ['--disable-background-networking'],
})
try {
  const p = await browser.newPage({ locale: 'zh-CN', serviceWorkers: 'block' })
  p.setDefaultTimeout(10000)
  const errors = []
  p.on('pageerror', (e) => errors.push(e.message))
  await p.route('**/*', (r) => (new URL(r.request().url()).origin === web ? r.continue() : r.abort()))
  const btn = (name) => p.getByRole('button', { name, exact: true })
  await p.goto(web + '/#/console')
  await p.locator('[name=email]').fill('manager@example.invalid')
  await p.locator('[name=password]').fill((await read('operators')).manager)
  await btn('登录').click()
  await p.locator('.adminContent[aria-label="工作概览"]').waitFor()
  await btn('网络管理').click()
  await btn('数据迁移').click()
  await p.getByText(/暂无迁入的权限组/).waitFor()
  const inputs = p.locator('.migrationFiles input')
  await inputs.first().waitFor()
  assert.equal(await inputs.count(), 3)
  const preview = btn('检查兼容性并预览')
  assert.ok(await preview.isDisabled())
  for (const [i, doc] of [{ v2_user: [{}] }, { dg_devices: [{}] }].entries())
    await inputs.nth(i).setInputFiles({
      name: 'backup.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify(doc)),
    })
  await preview.click()
  await p.getByText(/请补齐以下资料/).waitFor()
  const row = { id: 'a', name: '青铜', legacy_id: 2, plans: 1, old_rates: [12500], rates: [], ready: 0 }
  await p.route(web + '/v1/admin/migration/groups', (r) => r.fulfill({ json: [row] }))
  const check = async (title) => {
    await btn('刷新状态').click()
    await p.getByRole('cell', { name: title, exact: true }).waitFor()
  }
  await check('待配置')
  row.rates = [10000]
  await check('有节点不可用')
  row.ready = 1
  await check('数量或倍率待核对')
  row.rates = [12500]
  await check('节点可用')
  await p.setViewportSize({ width: 390, height: 840 })
  assert.ok(await p.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
  await p.setViewportSize({ width: 1360, height: 850 })
  await btn('内容与发布').click()
  await btn('客户端配置').click()
  await btn('旧版客户端兼容').click()
  await p.locator('textarea[name=gateway]').fill('https://a.invalid\nhttps://b.invalid')
  await p.locator('textarea[name=domains]').fill('https://api.invalid')
  await p.locator('input[name=member]').fill('https://site.invalid/member')
  await p.locator('input[name=until]').fill('2030-01-01T00:00')
  assert.ok(await p.locator('input[name=enabled]').isDisabled())
  await btn('保存兼容设置').click()
  await p.getByText('兼容设置已保存，OSS 文件未发布').first().waitFor()
  assert.deepEqual(errors, [])
  console.log('PASS direct group migration and readiness')
} finally {
  await browser.close()
}
