// Real signed native device sessions and the administrator browser share
// only the disposable loopback experience database.
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { createHash, generateKeyPairSync, randomBytes, sign } from 'node:crypto'
import { chromium } from 'playwright-core'
const root = process.env.FCP_LAB_DIR
const read = async (name) => JSON.parse(await readFile(join(root, name + '.json'), 'utf8'))
const { web, email, password } = await read('test')
const accounts = await read('operators')
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const hash = (s) => createHash('sha256').update(s).digest('hex')
async function native(platform, name, version) {
  const { privateKey, publicKey } = generateKeyPairSync('ec', { namedCurve: 'prime256v1' })
  async function request(path, token = '', input) {
    const method = input ? 'POST' : 'GET'
    const body = input ? JSON.stringify(input) : ''
    const nonce = Math.floor(Date.now() / 1000) + '.' + randomBytes(16).toString('hex')
    const proof = ['fcp-request-1', method, path, hash(token), nonce, hash(body)].join('\n')
    const headers = {
      'Content-Type': 'application/json',
      'X-FCP-Nonce': nonce,
      'X-FCP-Proof': sign('sha256', Buffer.from(proof), privateKey).toString('base64url'),
      'X-FCP-OS-Version': '18.2',
      'X-FCP-Platform': platform,
      'X-FCP-Version': version,
      'X-FCP-Build': '48',
    }
    if (token) headers.Authorization = 'Bearer ' + token
    const r = await fetch(web + path, { method, headers, body: body || undefined, redirect: 'error' })
    assert.ok(r.ok, path + ' ' + r.status)
    return r.json()
  }
  const { token } = await request('/v1/auth/login', '', {
    email,
    password,
    name,
    public_key: publicKey.export({ format: 'der', type: 'spki' }).toString('base64'),
  })
  await request('/v1/devices', token)
  return (path, body) => request(path, token, body)
}
const phone = await native('ios', 'Device phone', '4.5.6')
const pc = await native('windows', 'Device PC', '3.2.1')
const presence = (client, foreground) =>
  client('/v1/devices/presence', { foreground, at_ms: Date.now() })
await presence(phone, true)
await presence(pc, false)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const page = await browser.newPage({ viewport: { width: 1400, height: 910 }, locale: 'zh-CN' })
const errors = []
page.setDefaultTimeout(8000)
page.on('pageerror', (e) => errors.push(e.message))
page.on('response', (r) => {
  if (r.status() >= 400) errors.push([r.status(), new URL(r.url()).pathname])
})
await page.route('**/*', (r) => (new URL(r.request().url()).origin === web ? r.continue() : r.abort()))
const button = (name) => page.getByRole('button', { name, exact: true })
const click = (name) => button(name).click()
const capture = (name) =>
  page.screenshot({ path: join(root, '..', 'ui', 'devices-' + name + '.png'), animations: 'disabled' })
const zone = page.locator('.deviceStats')
const ready = async (label) => {
  if (label === 'iOS') return button(label).waitFor()
  await zone
    .getByText(label, { exact: !label.startsWith('Device ') })
    .filter({ visible: true })
    .first()
    .waitFor()
}
try {
  await page.goto(web + '/#/console')
  await page.locator('input[name=email]').fill('manager@example.invalid')
  await page.locator('input[name=password]').fill(accounts.manager)
  await click('登录')
  await page.locator('.adminContent[aria-label="工作概览"]').waitFor()
  await click('会员业务')
  await click('设备统计')
  await ready('所属用户 1 人')
  await ready('iOS')
  const totals = zone.locator('.deviceMetrics div dd:first-of-type')
  assert.deepEqual(await totals.allTextContents(), ['2', '1', '1', '0'])
  await presence(pc, true)
  await zone.getByRole('button', { name: '刷新' }).click()
  await ready('离线 0 台')
  assert.deepEqual(await totals.allTextContents(), ['2', '2', '1', '0'])
  await presence(pc, false)
  await zone.getByRole('button', { name: '刷新' }).click()
  await ready('离线 1 台')
  const period = zone.getByLabel('趋势时间范围')
  const bars = zone.locator('.deviceBars button')
  await bars.nth(6).waitFor()
  assert.equal(await bars.count(), 7)
  assert.match(await bars.last().getAttribute('aria-label'), /活跃 1 人/)
  await capture('overview')
  await bars.last().press('ArrowLeft')
  assert.equal(await bars.nth(5).getAttribute('aria-pressed'), 'true')
  await period.selectOption('30d')
  await bars.nth(29).waitFor()
  await period.selectOption('yesterday')
  await ready('这段时间暂无活跃记录和在线采样。')
  await period.selectOption('custom')
  const first = zone.getByLabel('趋势开始日期'),
    last = zone.getByLabel('趋势结束日期')
  const today = await last.inputValue()
  await first.fill(today)
  await last.fill('2000-01-01')
  assert.ok(await button('应用').isDisabled())
  await last.fill(today)
  await click('应用')
  await zone.getByRole('group', { name: '按小时查看' }).waitFor()
  await period.selectOption('7d')
  await zone.getByRole('group', { name: '按天查看' }).waitFor()
  await bars.nth(6).waitFor()
  await zone.getByLabel('客户端平台').selectOption('windows')
  await ready('共 1 位用户')
  await bars.nth(6).waitFor()
  assert.match(await bars.last().getAttribute('aria-label'), /活跃 1 人/)
  await click('重置')
  await ready('iOS')
  await click('版本分布')
  await ready('iOS · 4.5.6 (48)')
  await ready('Windows · 3.2.1 (48)')
  await capture('versions')
  await click('iOS · 4.5.6 (48)')
  await ready('Device phone')
  assert.equal(await zone.getByText('Device PC').count(), 0)
  await click('返回分布')
  await ready('iOS · 4.5.6 (48)')
  await click('地区与运营商')
  await ready('100.0%')
  await zone.getByLabel('统计维度').selectOption('isp')
  await ready('未识别')
  await click('未识别')
  await ready('共 1 台设备')
  await click('设备列表')
  await ready('共 2 台设备')
  await zone.getByLabel('客户端平台').selectOption('windows')
  await ready('共 1 台设备')
  await ready('Device PC')
  await zone.getByLabel('搜索设备').fill('notfound')
  await click('查询')
  await ready('暂无符合条件的设备')
  await click('重置')
  await ready('共 2 台设备')
  await zone.getByLabel('客户端平台').selectOption('ios')
  await ready('共 1 台设备')
  await capture('list')
  await zone
    .getByRole('button', { name: new RegExp(email) })
    .first()
    .click()
  await page
    .locator('.adminContent[aria-label="用户管理"]')
    .getByText(email, { exact: true })
    .first()
    .waitFor()
  await page.goBack()
  await ready('Device phone')
  assert.equal(await zone.getByLabel('客户端平台').inputValue(), 'ios')
  await click('版本分布')
  await click('查看记录')
  await page.locator('.adminContent[aria-label="版本发布"]').waitFor()
  await button('发布记录').and(page.locator('[aria-pressed="true"]')).waitFor()
  await click('版本统计')
  await click('查看各版本在线用户')
  await ready('Windows · 3.2.1 (48)')
  await page.setViewportSize({ width: 390, height: 844 })
  await click('统计概览')
  await period.selectOption('30d')
  await bars.nth(29).waitFor()
  await bars.last().focus()
  await capture('trend-mobile')
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 2))
  await click('设备列表')
  await ready('共 2 台设备')
  await capture('narrow')
  const state = zone.getByLabel('设备状态', { exact: true })
  const vpn = zone.getByLabel('VPN 连接状态')
  await state.selectOption('online')
  await ready('共 1 台设备')
  await ready('Device phone')
  await ready('VPN 未连接')
  await vpn.selectOption('online')
  await ready('暂无符合条件的设备')
  await vpn.selectOption('')
  await ready('Device phone')
  await state.selectOption('offline')
  await ready('Device PC')
  await pc('/v1/auth/logout', {})
  await state.selectOption('removed')
  await ready('已移除')
  await ready('Device PC')
  assert.equal(await vpn.count(), 0)
  assert.equal(await zone.getByText('最近网络').count(), 0)
  assert.equal(await zone.getByText('版本未上报').count(), 0)
  await capture('removed')
  await click('统计概览')
  await ready('所属用户 1 人')
  assert.equal(await state.inputValue(), '')
  assert.deepEqual(await totals.allTextContents(), ['1', '1', '1', '0'])
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 2))
  await page.setViewportSize({ width: 1400, height: 910 })
  await click('设备列表')
  await ready('Device phone')
  await zone
    .getByRole('button', { name: new RegExp(email) })
    .first()
    .click()
  await page
    .locator('.adminContent[aria-label="用户管理"]')
    .getByRole('button', { name: email, exact: true })
    .click()
  const dialog = page.locator('dialog[open]').last()
  await dialog.getByRole('button', { name: '设备管理', exact: true }).click()
  await dialog.getByText(/有效设备 1 .*在线 1/).waitFor()
  await dialog.getByText('VPN 未连接').waitFor()
  const history = dialog.getByText(/已移除设备 1/)
  await history.waitFor()
  assert.equal(await dialog.getByText('Device PC').isVisible(), false)
  await history.click()
  await dialog.getByText('Device PC').waitFor()
  await capture('member')
  await dialog.getByRole('button', { name: '移除单台设备' }).click()
  const choices = page.locator('dialog[open] select[name=device]')
  await choices.locator('option').nth(1).waitFor({ state: 'attached' })
  assert.equal(await choices.locator('option').count(), 2)
  assert.match(await choices.locator('option').nth(1).textContent(), /Device phone.*在线/)
  assert.deepEqual(errors, [])
  console.log(
    'PASS device statistics, signed sessions, drill-downs, filters, navigation and narrow screen',
  )
} catch (e) {
  await capture('error')
  console.error(
    (
      await page
        .locator('.adminContent')
        .innerText()
        .catch(() => '')
    ).slice(0, 420),
  )
  throw e
} finally {
  await browser.close()
}
