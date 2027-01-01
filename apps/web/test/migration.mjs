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
  const basic = { id: 'fcp-basic', name: '香港', rate_bp: 12500, enabled: true, available: true }
  await p.route(web + '/v1/admin/network', (r) =>
    r.fulfill({
      json: {
        lines: [
          basic,
          { ...basic, id: 'fcp-other', name: '日本', rate_bp: 10000 },
          { ...basic, id: 'down', name: '故障', available: false },
        ],
      },
    }),
  )
  await btn('数据迁移').click()
  const file = p.locator('.mapFile input')
  const load = (doc) =>
    file.setInputFiles({
      name: 'groups.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify(doc)),
    })
  const group = {
    group_id: 2,
    old_nodes: [{ node_id: 10, rate_bp: 12500 }],
    lines: [],
    change_review: '',
  }
  const draft = { source: 'source1', captured: 1700000000, groups: [group, { ...group, group_id: 3 }] }
  await load({ ...draft, users: [] })
  await p.getByText(/清单无效/).waitFor()
  await load({
    draft,
    summary: [2, 3].map((i) => ({ group_id: i, name: '旧组' + i, assigned: 10, eligible: 9 })),
  })
  await p.getByText('9', { exact: false }).first().waitFor()
  assert.ok(await btn('导出映射').isDisabled())
  await btn('选择线路').first().click()
  const line = (n) => p.getByRole('dialog').getByRole('checkbox', { name: new RegExp(n) })
  assert.ok(await line('故障').isDisabled())
  await line('香港').check()
  await btn('保存选择').click()
  await btn('选择线路').click()
  await line('香港').check()
  await line('日本').check()
  assert.ok(await btn('保存选择').isDisabled())
  await p.getByPlaceholder(/字母或数字/).fill('review-2')
  await btn('保存选择').click()
  await p.setViewportSize({ width: 390, height: 840 })
  assert.ok(await p.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
  const [download] = await Promise.all([p.waitForEvent('download'), btn('导出映射').click()])
  const result = JSON.parse(await readFile(await download.path(), 'utf8'))
  const hk = { line_id: 'fcp-basic', rate_bp: 12500 }
  assert.deepEqual(result, {
    ...draft,
    groups: [
      { ...group, lines: [hk] },
      {
        ...group,
        group_id: 3,
        lines: [hk, { line_id: 'fcp-other', rate_bp: 10000 }],
        change_review: 'review-2',
      },
    ],
  })
  basic.rate_bp = 20000
  await btn('导出映射').click()
  await p.getByText(/线路状态或倍率已变化/).waitFor()
  assert.deepEqual(errors, [])
  console.log(
    'PASS manager mapping, mixed groups, offline rejection, local export, mobile layout and reprice block',
  )
} finally {
  await browser.close()
}
