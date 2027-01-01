// Only accept ephemeral, synthetic, loopback test fixtures from the Go test.
import { readFileSync } from 'node:fs'
import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
const origin = process.argv[2]
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
const [email, password, code] = JSON.parse(readFileSync(0, 'utf8'))
assert.ok(email.endsWith('@example.invalid'))
const browser = await chromium.launch({
  channel: process.env.FCP_BROWSER || 'chrome',
  headless: true,
  args: ['--disable-background-networking', '--disable-sync', '--no-first-run'],
})
const page = await browser.newPage({ locale: 'zh-CN', serviceWorkers: 'block' })
const errors = []
page.setDefaultTimeout(10000)
page.on('response', res => { if (res.status() >= 400) errors.push([res.status(), new URL(res.url()).pathname]) })
page.on('pageerror', err => { errors.push(err.name) })
await page.route('**/*', r => new URL(r.request().url()).origin === origin ? r.continue() : r.abort())
const click = (loc, name) => loc.getByRole('button', { name, exact: true }).click()
try {
  await page.goto(origin + '/#/login')
  await page.getByLabel('邮箱', { exact: true }).fill(email)
  await page.getByLabel(/^密码/).and(page.locator('input')).fill(password)
  await click(page, '登录')
  await page.getByText('长期有效', { exact: true }).first().waitFor()
  // Start with the real imported account. Composite old lists may contain
  // removed or expired records next to active sessions. Test both projections.
  const home = page.locator('.memberOverview')
  await home.getByText('已用 0 台 · 不限设备', { exact: true }).waitFor()
  const path = origin + '/v1/web/overview'
  const mixed = async route => {
    const response = await route.fetch({ maxRedirects: 0 })
    const data = await response.json()
    data.devices = [
      { id: 'old-expired', name: 'Lab expired', session_state: 'expired', platform: 'tvos' },
      { id: 'old-out', name: 'Lab signed out', session_state: 'signed_out', platform: 'ios' },
      { id: 'old-removed', name: 'Lab removed', state: 'removed', platform: 'android' },
      { id: 'current-live', name: 'Lab active', state: 'online', session_state: 'active', platform: 'ios' },
      { id: 'current-away', name: 'Lab offline', state: 'offline', session_state: 'active', platform: 'linux' },
    ]
    await route.fulfill({ response, json: data })
  }
  await page.route(path, mixed)
  await click(page, '刷新')
  await home.getByText('已用 2 台 · 不限设备', { exact: true }).waitFor()
  assert.equal(await home.getByText(/Lab (expired|signed out|removed)/).count(), 0)
  await click(page, '设备管理')
  const intro = page.locator('.fcDeviceIntro')
  await intro.getByText('已用 2 台 · 不限设备', { exact: true }).waitFor()
  assert.equal(await page.locator('.memberDevice:visible').count(), 2)
  await page.unroute(path, mixed)
  await click(page, '刷新')
  await intro.getByText('已用 0 台 · 不限设备', { exact: true }).waitFor()
  assert.equal(await page.getByRole('progressbar', { name: '设备名额' }).count(), 0)
  await click(page.locator('nav'), '我的')
  await click(page, '兑换礼品卡')
  const form = page.locator('main form')
  await form.getByPlaceholder('粘贴完整兑换码').fill(code)
  await click(form, '预览权益')
  await form.getByText('卡内权益', { exact: true }).waitFor()
  await click(form, '确认兑换')
  await page.getByText('礼品卡已兑换').first().waitFor()
  assert.deepEqual(errors, [])
} catch (error) {
  const overview = await page.locator('body').ariaSnapshot().catch(() => '')
  console.error('flow', error.name, error.message.split('\n')[0], errors, overview.replaceAll(password, '***').replaceAll(code, '***').slice(0, 900))
  process.exitCode = 1
} finally {
  await browser.close()
}
