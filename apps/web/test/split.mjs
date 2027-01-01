// Only ephemeral loopback listeners and synthetic identities. Never open the
// gateway checkout URL. Only a simulated browser return is exercised.
import { readFileSync } from 'node:fs'
import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'

const { pin, links, email, password, pay, number } = JSON.parse(readFileSync(0, 'utf8'))
const allow = Object.values(links)
assert.equal(new Set(allow).size, 6)
for (const v of allow) assert.match(v, /^https:\/\/127\.0\.0\.1:\d+$/)
const fields = new URL(pay).searchParams
const back = fields.get('return_url')
assert.equal(back, links.payment + '/v1/payments/epay/return')
const ref = fields.get('out_trade_no')
assert.match(ref, /^[a-f0-9]{32}$/)
assert.match(pin, /^[A-Za-z0-9+/]{43}=$/)
const browser = await chromium.launch({
  channel: process.env.FCP_BROWSER || 'chrome',
  headless: true,
  args: ['--ignore-certificate-errors-spki-list=' + pin],
})
const p = await browser.newPage({
  locale: 'zh-CN',
  viewport: { width: 1280, height: 900 },
})
const errors = []
p.setDefaultTimeout(9500)
p.on('pageerror', (e) => errors.push(e.name))
p.on('response', (r) => {
  if (r.status() >= 400) errors.push(r.status() + ' ' + new URL(r.url()).pathname)
})
const guardTraffic = (r) => {
  const u = new URL(r.request().url())
  if (!allow.includes(u.origin)) {
    errors.push('unexpected network origin')
    return r.abort()
  }
  if (
    u.origin === links.website &&
    (r.request().headers().authorization ||
      (!u.pathname.startsWith('/v1/public/') && u.pathname.startsWith('/v1/')))
  )
    errors.push('private website request')
  return r.continue()
}
await p.route('**/*', guardTraffic)
const click = (name) => p.getByRole('button', { name, exact: true }).first().click()
const text = (name) => p.getByText(name, { exact: true }).first().waitFor()
async function login(user = email, pw = password) {
  await p.locator('[name=email]').fill(user)
  await p.locator('[name=password]').fill(pw)
  await click('登录')
}
async function download() {
  await click('Android')
  const file = p.locator('a[href$="client.apk"]')
  await file.waitFor()
  assert.equal(await file.getAttribute('href'), 'https://files.example.invalid/client.apk')
  await p.getByText('3.6.8', { exact: false }).first().waitFor()
}
try {
  // External checkout may open the return URL in another browser. No
  // account data may be fetched until the owner has actually signed in.
  const cold = await browser.newPage({
    viewport: { width: 390, height: 844 },
    locale: 'zh-CN',
  })
  cold.setDefaultTimeout(9500)
  cold.on('pageerror', (e) => errors.push(e.name))
  let lookups = 0
  cold.on('request', (r) => {
    if (new URL(r.url()).pathname.startsWith('/v1/web/payment/')) lookups++
  })
  await cold.route('**/*', guardTraffic)
  await cold.goto(back + '?out_trade_no=' + ref + '&trade_status=TRADE_SUCCESS&sign=untrusted')
  await cold.locator('[name=email]').waitFor()
  assert.equal(lookups, 0)
  assert.equal(await cold.getByText(number, { exact: true }).count(), 0)
  await cold.locator('[name=email]').fill(email)
  await cold.locator('[name=password]').fill(password)
  await cold.getByRole('button', { name: '登录', exact: true }).click()
  await cold.getByText(number, { exact: true }).first().waitFor()
  await cold.getByText('尚未收到支付确认', { exact: false }).waitFor()
  assert.ok(lookups > 0)
  await cold.close()
  await p.goto(links.website)
  await click('客户端下载')
  await download()
  await click('访客咨询')
  await p.getByLabel('消息', { exact: true }).fill('分域名访客消息')
  assert.equal(new URL(p.url()).origin, links.member)
  assert.match(new URL(p.url()).hash, /^#\/login\?chat=1&tab=help$/)
  await click('发送')
  await text('分域名访客消息')
  await click('关闭')
  await login()
  await p.waitForURL(links.member + '/#/member?tab=help')
  await text('分域名访客消息')
  await p.goto(links.member + '/#/member?tab=downloads')
  await download()
  await p.goto(back + '?out_trade_no=' + ref + '&trade_status=TRADE_SUCCESS&sign=untrusted')
  await text('本次支付订单')
  await text(number)
  await p.getByText('尚未收到支付确认', { exact: false }).waitFor()
  assert.equal(p.url(), links.member + '/#/member?tab=orders&payment=' + ref)
  await click('查看全部订单')
  await text('最近订单')
  await p.goto(links.admin)
  await login('network@example.invalid', 'Dedicated-test-only-network')
  await click('网络管理')
  await text('外部落地')
  await click('添加服务器')
  await p.locator('dialog [name=name]').fill('独立入口')
  await p.locator('dialog [name=address]').fill('split-gateway.example.invalid')
  await click('添加')
  await p.locator('tbody tr').filter({ hasText: '独立入口' }).getByText('待安装').waitFor()
  const install = p.getByRole('dialog', { name: '生成安装命令' })
  await install.getByText('独立入口', { exact: true }).waitFor()
  await install.locator('summary').filter({ hasText: '本机 SSH' }).click()
  await install.getByLabel('安装方式').selectOption('local')
  await click('生成安装命令')
  const command = await p.getByLabel('服务器安装命令').inputValue()
  assert.ok(
    command.includes(links.agent + '/agent-dist/install.sh') && !command.includes(links.admin),
    'wrong Agent origin',
  )
  await p.goto(links.member + '/#/member?tab=orders')
  await text('最近订单')
  assert.deepEqual(errors, [])
  console.log(
    'PASS six isolated HTTPS origins, identical verified download, cold and warm payment return, guest-to-member handoff, independent member and staff sessions, external Agent address',
  )
} finally {
  await browser.close()
}
