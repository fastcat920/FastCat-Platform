import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { mkdir } from 'node:fs/promises'
const base = process.argv[2]
assert.match(base, /^https:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome' })
const page = await browser.newPage({
  ignoreHTTPSErrors: true,
  locale: 'zh-CN',
  colorScheme: 'light',
  viewport: { width: 1150, height: 850 },
})
const errors = []
const changes = []
page.setDefaultTimeout(10000)
page.on('pageerror', (e) => errors.push(e.message))
page.on('response', (r) => {
  if (r.status() >= 400 && r.status() !== 409) errors.push(r.status() + ' ' + r.url())
  if (r.url().endsWith('/remove') && r.ok()) changes.push(new URL(r.url()).pathname)
})
await page.route('**/*', (r) => (new URL(r.request().url()).origin === base ? r.continue() : r.abort()))
const button = (s, name) => s.getByRole('button', { name, exact: true }).first()
const row = (name) => page.locator('tbody tr').filter({ has: page.getByText(name, { exact: true }) })
async function manage(name) {
  await row(name).locator('button.itemName').first().click()
}
const dialog = page.getByRole('dialog')
const click = (name) => button(dialog, name).click()
const input = dialog.locator('input[name=confirmation]')
async function capture(name) {
  await mkdir('../../build/ui', { recursive: true })
  await page.locator('.toast').waitFor({ state: 'hidden' })
  await page.screenshot({ path: '../../build/ui/legacy-' + name + '.png', animations: 'disabled' })
  assert.equal(
    await page.evaluate(
      () =>
        document.documentElement.scrollWidth > innerWidth ||
        [...document.querySelectorAll('dialog[open]')].some((d) => d.scrollWidth > d.clientWidth + 1),
    ),
    false,
    'horizontal overflow ' + name,
  )
}
async function confirm(name, id) {
  const submit = button(dialog, '确认删除' + name)
  await input.waitFor()
  assert.equal(await input.inputValue(), '')
  assert.equal(await submit.isDisabled(), true)
  await input.fill('wrong')
  assert.equal(await submit.isDisabled(), true)
  await input.fill(id)
  await submit.click()
}
try {
  await page.goto(base + '/#/console')
  await page.locator('[name=email]').fill('retireops@example.invalid')
  await page.locator('[name=password]').fill('Dedicated-test-only-retireops')
  await button(page, '登录').click()
  await button(page, '网络管理').click()
  await manage('new-host')
  await dialog.waitFor()
  assert.equal(await button(dialog, '删除实例').count(), 0)
  await click('关闭')
  await manage('front-01')
  let unlinkRequests = 0
  page.on('request', (req) => {
    if (req.url().endsWith('/v1/admin/cloud/link')) unlinkRequests++
  })
  const unbind = page.getByRole('dialog', { name: '解除云主机关联' })
  await click('解除云主机关联')
  await button(unbind, '取消').click()
  await unbind.waitFor({ state: 'hidden' })
  assert.equal(unlinkRequests, 0)
  await click('解除云主机关联')
  await button(unbind, '确认解除关联').click()
  await unbind.waitFor({ state: 'hidden' })
  await button(dialog, '解除云主机关联').waitFor({ state: 'hidden' })
  assert.equal(unlinkRequests, 1)
  await click('删除实例')
  await button(dialog, '删除线路').waitFor()
  assert.equal(await button(dialog, '确认删除实例').count(), 0)
  await capture('linked')
  await click('删除线路')
  await dialog.getByText('其他线路共用', { exact: true }).waitFor()
  await capture('shared')
  await input.fill('front-01')
  await click('取消')
  await button(dialog, '删除线路').waitFor()
  assert.equal(changes.length, 0)
  await click('删除线路')
  await confirm('线路', 'front-01')
  await button(dialog, '确认删除实例').waitFor()
  await input.waitFor()
  await capture('instance')
  await confirm('实例', 'front-01')
  await row('front-01').waitFor({ state: 'detached' })
  await row('exit').waitFor()
  assert.equal(await button(page, '线路状态').count(), 0)
  await manage('exit')
  await click('删除实例')
  await dialog.getByText('香港直连', { exact: true }).waitFor()
  await capture('status')
  await page.setViewportSize({ width: 360, height: 760 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await button(dialog, '删除线路').scrollIntoViewIfNeeded()
  await capture('status-mobile')
  await page.route(
    '**/lines/direct/removal',
    async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      await route.fulfill({ response, json: { ...data, digest: '0'.repeat(64) } })
    },
    { times: 1 },
  )
  await click('删除线路')
  await input.waitFor()
  await capture('line-mobile')
  await confirm('线路', 'direct')
  await dialog.getByRole('alert').waitFor()
  assert.equal(changes.length, 2)
  await click('重新核对')
  await confirm('线路', 'direct')
  await button(dialog, '确认删除实例').waitFor()
  assert.equal(await dialog.getByText('香港直连', { exact: true }).count(), 0)
  await confirm('实例', 'exit')
  await row('exit').waitFor({ state: 'detached' })
  await page.reload()
  await row('new-host').waitFor()
  assert.equal(await row('exit').count(), 0)
  assert.equal(await row('front-01').count(), 0)
  assert.deepEqual(changes, [
    '/v1/admin/lines/front-01/remove',
    '/v1/admin/agents/front-01/remove',
    '/v1/admin/lines/direct/remove',
    '/v1/admin/agents/exit/remove',
  ])
  assert.deepEqual(errors, [])
  console.log(
    'PASS desktop and mobile deletion, shared path, managed isolation, separate confirmations, stale preview and refresh',
  )
} finally {
  await browser.close()
}
