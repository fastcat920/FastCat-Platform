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
  const statusPath = web + '/v1/admin/migration/status'
  await p.route(statusPath, (r) =>
    r.fulfill({ json: { enabled: true, converter: true, data_only: true } }),
  )
  await btn('数据迁移').click()
  await p.getByText(/只需上传面板库/).waitFor()
  assert.equal(await p.getByText(/高级设置 · 冻结资料/).count(), 0)
  await p
    .locator('.migrationFiles input')
    .first()
    .setInputFiles({
      name: 'panel.json',
      mimeType: 'application/json',
      buffer: Buffer.from('{"v2_user":[]}'),
    })
  assert.ok(await btn('检查兼容性并预览').isEnabled())
  await p.unroute(statusPath)
  await btn('节点管理').click()
  await btn('数据迁移').click()
  await p.getByText(/暂无迁入的权限组/).waitFor()
  const inputs = p.locator('.migrationFiles input')
  await inputs.first().waitFor()
  assert.equal(await inputs.count(), 3)
  assert.equal(await inputs.last().getAttribute('accept'), '.zip')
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
  await p.route(web + '/v1/admin/migration/preview', (r) =>
    r.fulfill({
      json: {
        review: {
          v2_user: '1',
          max_member_id: '46',
          avatars: '1',
          dg_devices: '1',
          v2_plan: '1',
          v2_server_group: '1',
          nodes: '2',
          missing_hosts: '1',
          v2_order: '3',
          balance: '1500',
          commission_balance: '20',
          u: '23',
          d: '56',
        },
      },
    }),
  )
  await preview.click()
  await p.getByText('双库初检 · 尚未写入').waitFor()
  await p.getByText('余额 ¥15.00').waitFor()
  await p.getByText('最大用户 ID 46').waitFor()
  await p.getByText('自定义头像 1 张').waitFor()
  await p.getByText(/未选头像包/).waitFor()
  await p.getByText(/有 1 个入口缺少明文地址/).waitFor()
  assert.ok(await p.locator('input[name=addresses]').isVisible())
  await inputs.nth(0).setInputFiles([])
  assert.equal(await p.getByText('双库初检 · 尚未写入').count(), 0)
  assert.ok(await preview.isDisabled())
  await p.unroute(web + '/v1/admin/migration/preview')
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
  // Use a real isolated admin and the normal signed management requests.
  // Only the migration summary above is stubbed.
  await btn('管理旧版节点').click()
  await btn('新建旧版节点').click()
  const dlg = p.locator('dialog[open]').last()
  const label = (name) =>
    ['父节点', '节点协议', '可见范围', '下发方式', '客户端平台', '节点类型', '传输方式'].includes(name)
      ? dlg.getByRole('combobox', { name, exact: true })
      : dlg.getByLabel(name, { exact: true })
  const click = (name) => dlg.getByRole('button', { name, exact: true }).click()
  const shot = async (name) => {
    if (process.env.FCP_LEGACY_SCREENSHOTS)
      await p.screenshot({ path: join(process.env.FCP_LEGACY_SCREENSHOTS, name + '.png') })
  }
  const fits = async () =>
    assert.ok(
      await p.evaluate(() =>
        [
          document.documentElement,
          ...document.querySelectorAll('dialog[open],.lcForm,.lcSection'),
        ].every((el) => el.scrollWidth <= el.clientWidth + 1),
      ),
    )
  const save = async (name) => {
    const res = p.waitForResponse(
      (r) => r.url().endsWith('/v1/admin/legacy-nodes') && r.request().method() === 'POST',
    )
    await click(name)
    const reply = await res
    assert.equal(reply.status(), 200, (await reply.text()).slice(0, 125))
    await dlg.waitFor({ state: 'hidden' })
  }
  await label('节点名称').fill('新加坡 · 测试')
  await label('旧节点 ID').fill('71')
  await shot('legacy-initial')
  await label('节点协议').selectOption('fcn-v3')
  await label('域名或 IP').fill('edge.invalid')
  await label('连接端口').fill('10001')
  await label('服务端监听端口').fill('443')
  await label('服务器名称（SNI）').fill('origin.invalid')
  await label('下发方式').selectOption('auto_fallback')
  await label('连通性检测地址').fill('https://test.invalid/ping')
  await click('添加入口')
  await label('域名或 IP').nth(1).fill('backup.invalid')
  await label('可见范围').selectOption('allowlist')
  await click('添加策略')
  await label('客户端平台').selectOption('iOS')
  await label('最低版本').fill('3.8.0')
  await click('生成')
  assert.ok((await label('通信密钥').inputValue()).length >= 16)
  await dlg.evaluate((el) => (el.scrollTop = 0))
  await fits()
  await shot('legacy-create')
  await p.setViewportSize({ width: 390, height: 844 })
  await fits()
  await shot('legacy-mobile')
  await p.setViewportSize({ width: 1440, height: 900 })
  await save('保存节点')
  await btn('新加坡 · 测试').click()
  assert.equal(await label('通信密钥').inputValue(), '')
  assert.equal(await label('节点协议').inputValue(), 'fcn-v3')
  assert.equal(await label('域名或 IP').count(), 2)
  assert.equal(await label('最低版本').inputValue(), '3.8.0')
  await label('将入口2设为主入口').check()
  assert.notEqual(await label('入口名称').first().inputValue(), '主入口')
  await label('在旧客户端展示').uncheck()
  await save('保存修改')
  const rootRow = p.getByRole('row').filter({ hasText: '新加坡 · 测试' }).first()
  await rootRow.getByText(/已隐藏/).waitFor()
  await rootRow.getByText('backup.invalid:10001', { exact: true }).waitFor()
  assert.equal(await rootRow.getByRole('switch').isChecked(), false)
  await rootRow.locator('.rowOptions>button').click()
  await btn('新建子节点').click()
  assert.equal(await label('父节点').inputValue(), '71')
  assert.equal(await label('通信密钥').count(), 0)
  await label('节点名称').fill('上海入口')
  await label('域名或 IP').fill('relay.invalid')
  await save('保存节点')
  await btn('上海入口').waitFor()
  await shot('legacy-list')
  await rootRow.locator('.rowOptions>button').click()
  await p.locator(':popover-open').getByRole('button', { name: '删除', exact: true }).click()
  await dlg.getByText(/请先转移或删除/).waitFor()
  await click('返回列表')
  const child = p.getByRole('row').filter({ hasText: '上海入口' }).first()
  await child.getByRole('button', { name: '复制', exact: true }).click()
  await label('节点名称').fill('广州入口')
  await label('域名或 IP').fill('gz.invalid')
  await save('保存节点')
  await btn('广州入口').waitFor()
  await child.getByRole('button', { name: '删除', exact: true }).click()
  await click('确认删除')
  await btn('上海入口').waitFor({ state: 'hidden' })
  // Independent tables reuse legacy numeric IDs.
  await btn('新建旧版节点').click()
  await label('节点名称').fill('东京 · 测试')
  await label('节点类型').selectOption('vless')
  await label('旧节点 ID').fill('71')
  await label('域名或 IP').fill('jp.invalid')
  await label('连接端口').fill('7443')
  await label('传输方式').selectOption('ws')
  await label('请求主机').fill('origin.jp.invalid')
  await save('保存节点')
  const independent = p.getByRole('row').filter({ hasText: '东京 · 测试' })
  const orderSaved = p.waitForResponse(
    (r) => r.url().endsWith('/v1/admin/legacy-nodes') && r.request().method() === 'POST',
  )
  await independent.locator('.guideGrip').press('ArrowUp')
  assert.equal((await orderSaved).status(), 200)
  await p
    .locator('tr')
    .filter({ has: p.locator('.guideGrip') })
    .nth(1)
    .getByText('东京 · 测试')
    .waitFor()
  await shot('legacy-sorted')
  await btn('东京 · 测试').click()
  assert.equal(await label('旧节点 ID').inputValue(), '71')
  assert.equal(await label('服务端监听端口').inputValue(), '7443')
  assert.equal(await label('节点类型').inputValue(), 'vless')
  assert.equal(await label('传输方式').inputValue(), 'ws')
  assert.equal(await label('请求主机').inputValue(), 'origin.jp.invalid')
  await click('取消')
  await btn('节点管理').click()
  assert.equal(await btn('广州入口').count(), 0)
  assert.equal(await btn('东京 · 测试').count(), 0)
  assert.deepEqual(errors, [])
  console.log('PASS direct group migration and readiness')
} finally {
  await browser.close()
}
