import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { randomBytes, createHash, generateKeyPairSync, sign } from 'node:crypto'
import { setTimeout as wait } from 'node:timers/promises'
import { chromium } from 'playwright-core'

const {
  FCP_UPGRADE_OLD: old,
  FCP_UPGRADE_PANEL: next,
  FCP_UPGRADE_PORT: port,
  FCP_UPGRADE_DB: database,
} = process.env
assert.match(database, /^postgres:\/\/postgres:[a-f0-9]+@127\.0\.0\.1:\d+\/fcp_lab\?sslmode=disable$/)
assert.match(port, /^\d+$/)
const address = '127.0.0.1:' + port,
  base = 'http://' + address
const fresh = () => randomBytes(32).toString('hex')
const secret = fresh()
const env = { FCP_DB: database, FCP_ADMIN: fresh(), FCP_SEED: fresh(), FCP_CA_SEED: fresh() }
const admin = 'manager@example.invalid'
const member = 'member@example.invalid'
const operator = 'ops@example.invalid'
let child
let browser
async function start(file) {
  child = spawn(file, ['-listen', address], { env, stdio: ['ignore', 'ignore', 'inherit'] })
  for (let i = 0; i < 90; i++) {
    if (child.exitCode !== null) throw Error('panel exited')
    try {
      if ((await fetch(base + '/v1/ready')).ok) return
    } catch {}
    await wait(100)
  }
  throw Error('readiness timeout')
}
async function stop() {
  if (!child || child.exitCode !== null || child.signalCode !== null) return
  const end = once(child, 'exit')
  child.kill('SIGTERM')
  await end
  child = null
}
async function post(path, data) {
  const r = await fetch(base + path, {
    method: 'POST',
    body: JSON.stringify(data),
    headers: { Authorization: 'Bearer ' + env.FCP_ADMIN, 'Content-Type': 'application/json' },
  })
  assert.equal(r.status, 200, path)
  return r.json()
}
const hash = (s) => createHash('sha256').update(s).digest('hex')
async function sessionBeforeUpgrade(staff) {
  const { privateKey, publicKey } = generateKeyPairSync('ec', { namedCurve: 'P-256' })
  const signed = (method, path, token = '', body = '') => {
    const nonce = Math.floor(Date.now() / 1000) + '.' + randomBytes(16).toString('hex')
    const data = ['fcp-request-1', method, path, hash(token), nonce, hash(body)].join('\n')
    return {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: 'Bearer ' + token } : {}),
      'X-FCP-Nonce': nonce,
      'X-FCP-Proof': sign('sha256', Buffer.from(data), privateKey).toString('base64url'),
    }
  }
  const loginPath = staff ? '/v1/staff/login' : '/v1/auth/web'
  const body = JSON.stringify({
    email: staff ? admin : member,
    password: secret,
    name: 'upgrade-lab',
    public_key: publicKey.export({ format: 'der', type: 'spki' }).toString('base64'),
  })
  const r = await fetch(base + loginPath, {
    method: 'POST',
    body,
    headers: signed('POST', loginPath, '', body),
  })
  assert.equal(r.status, 200)
  const { token } = await r.json()
  const path = staff ? '/v1/admin/me' : '/v1/account'
  return async () => {
    const response = await fetch(base + path, { headers: signed('GET', path, token) })
    assert.equal(response.status, 200)
    assert.equal((await response.json()).email, staff ? admin : member)
  }
}
const click = (p, name) => p.getByRole('button', { name, exact: true }).first().click()
const ready = (p, name) =>
  ['工作台', '网络管理', '在线客服', '营销推广'].includes(name)
    ? p.locator('nav [aria-current=page]').filter({ hasText: name }).waitFor()
    : p.getByRole('heading', { name, exact: true }).first().waitFor()
async function login(p, email) {
  await p.locator('[name=email]').fill(email)
  await p.locator('[name=password]').fill(secret)
  await click(p, '登录')
  await p.getByRole('button', { name: '退出登录', exact: true }).first().waitFor()
}
const slots = (p) => p.evaluate(() => Object.keys(sessionStorage).sort())
try {
  await start(old)
  await post('/v1/admin/plans', { id: 'test', name: 'Test', devices: 2, quota: 1048576 })
  await post('/v1/admin/accounts', {
    email: member,
    password: secret,
    plan: 'test',
    expires: Math.floor(Date.now() / 1000) + 7200,
  })
  await post('/v1/admin/staff', { email: admin, name: 'Manager', role: 'manager', password: secret })
  await post('/v1/admin/agents', { id: 'previous-exit', secret: '' })
  await post('/v1/admin/lines', {
    line: {
      id: 'old-line',
      name: '原线路',
      address: 'exit.example.invalid:30501',
      server_name: 'exit.example.invalid',
    },
    agent: 'previous-exit',
    plan: 'test',
  })
  const a = await sessionBeforeUpgrade(true),
    u = await sessionBeforeUpgrade(false)
  await a()
  await u()
  await stop()
  await start(next)
  await a()
  await u()
  console.log('PASS existing staff and member signed sessions survive server upgrade')
  // Current deployments manage employee access from the member account.
  await post('/v1/admin/accounts', {
    email: operator,
    password: secret,
    plan: 'test',
    expires: Math.floor(Date.now() / 1000) + 7200,
  })
  async function employee(enabled) {
    const { members } = await post('/v1/admin/members/search', { query: operator })
    const account = members.find((v) => v.email === operator)
    assert.ok(account)
    await post('/v1/admin/members/' + account.id + '/rights', {
      is_staff: enabled,
      is_admin: false,
      revision: account.revision,
    })
  }
  await employee(true)
  async function adminView(path) {
    const res = await fetch(base + path, { headers: { Authorization: 'Bearer ' + env.FCP_ADMIN } })
    assert.equal(res.status, 200, path)
    return res.json()
  }
  const review = await adminView('/v1/admin/agents/previous-exit/removal')
  assert.equal(review.lines[0].id, 'old-line')
  const inventory = await adminView('/v1/admin/network')
  assert.equal(inventory.lines[0].id, 'old-line')
  assert.equal(inventory.lines[0].enabled, true)
  assert.deepEqual(inventory.lines[0].plans, ['test'])
  assert.equal(inventory.lines[0].available, true)
  const previous = (await adminView('/v1/admin/machines')).find((m) => m.id === 'previous-exit')
  assert.equal(previous.legacy, true)
  assert.equal(previous.address, 'exit.example.invalid')
  assert.deepEqual(previous.services[0].lines, ['原线路'])
  console.log('PASS existing single-role line, plan and exit dependency survive schema change')
  browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome' })
  const ctx = await browser.newContext({ locale: 'zh-CN' })
  ctx.setDefaultTimeout(12000)
  const errors = []
  ctx.on('page', (p) => p.on('pageerror', (e) => errors.push(e.message)))
  await ctx.route('**/*', (r) => (new URL(r.request().url()).origin === base ? r.continue() : r.abort()))
  if (process.env.FCP_PRIOR_MARKETING === '1') {
    await stop()
    await start(old)
    const staffTab = await ctx.newPage()
    const memberTab = await ctx.newPage()
    await staffTab.goto(base + '/#/console')
    await login(staffTab, admin)
    await click(staffTab, '营销推广')
    await staffTab.locator('.sectionBar [aria-current=page]').filter({ hasText: '优惠券' }).waitFor()
    await memberTab.goto(base + '/#/member')
    await login(memberTab, member)
    await click(memberTab, '商店')
    await click(memberTab, '优惠券')
    await ready(memberTab, '优惠券')
    const saved = await Promise.all([
      staffTab.evaluate(() => sessionStorage.getItem('fcp.staff.v1')),
      memberTab.evaluate(() => sessionStorage.getItem('fcp.member.v1')),
    ])
    assert.ok(saved.every(Boolean))
    await stop()
    await start(next)
    await Promise.all([staffTab.reload(), memberTab.reload()])
    await staffTab.getByRole('button', { name: '创建模板', exact: true }).waitFor()
    await ready(memberTab, '优惠券')
    assert.equal(await memberTab.getByRole('button', { name: '领取', exact: true }).count(), 0)
    for (const title of ['邀请返佣', '礼品卡', '优惠活动', '优惠券']) {
      await click(staffTab, title)
      await staffTab.locator('.sectionBar [aria-current=page]').filter({ hasText: title }).waitFor()
    }
    assert.equal(await staffTab.evaluate(() => sessionStorage.getItem('fcp.staff.v1')), saved[0])
    assert.equal(await memberTab.evaluate(() => sessionStorage.getItem('fcp.member.v1')), saved[1])
    await staffTab.close()
    await memberTab.close()
    console.log('PASS previous marketing pages survive upgrade, same admin and member sessions')
  }
  const p = await ctx.newPage()
  let logins = 0
  p.on('request', (r) => {
    if (/\/(staff\/login|auth\/web)$/.test(r.url())) logins++
  })
  await p.goto(base + '/#/console')
  await login(p, admin)
  await click(p, '网络管理')
  await click(p, '节点管理')
  await p.locator('.sectionBar [aria-current=page]').filter({ hasText: '节点管理' }).first().waitFor()
  await stop()
  await start(next)
  const me = base + '/v1/admin/me'
  let attempt = 0
  await p.route(me, async (r) => {
    attempt++
    if (attempt === 1)
      return r.fulfill({ status: 502, body: 'Temporarily unavailable', contentType: 'text/plain' })
    if (attempt === 2)
      return r.fulfill({ status: 401, body: 'Gateway unavailable', contentType: 'text/plain' })
    return r.continue()
  })
  await p.reload()
  await ready(p, '网络管理')
  assert.equal(
    await p.getByRole('button', { name: '节点管理', exact: true }).getAttribute('aria-current'),
    'page',
  )
  assert.equal(attempt, 3)
  await p.unroute(me)
  await p.route(
    me,
    (r) =>
      r.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ code: 'unauthorized' }),
      }),
    { times: 1 },
  )
  await p.reload()
  await ready(p, '网络管理')
  console.log('PASS signed account recheck after transient API 401')
  assert.equal(logins, 1)
  console.log(
    'PASS actual process restart, 502 and non-API 401, original server tab and no password resubmission',
  )
  // A longer outage exposes a retry button without expiring the browser slot.
  const ticketAtRestart = await p.evaluate(() => sessionStorage.getItem('fcp.staff.v1'))
  assert.ok(ticketAtRestart)
  await p.route(me, (r) => r.abort('connectionfailed'))
  await p.reload()
  await p.getByRole('button', { name: '重试', exact: true }).waitFor()
  assert.equal(await p.locator('[name=password]').count(), 0)
  assert.equal(await p.evaluate(() => sessionStorage.getItem('fcp.staff.v1')), ticketAtRestart)
  await p.unroute(me)
  await click(p, '重试')
  await ready(p, '网络管理')
  assert.equal(await p.evaluate(() => sessionStorage.getItem('fcp.staff.v1')), ticketAtRestart)
  assert.equal(logins, 1)
  console.log('PASS retry after extended outage keeps exact original ticket and deadline')
  const other = await ctx.newPage()
  await other.goto(base + '/#/console')
  await other.locator('[name=password]').waitFor()
  await login(other, operator)
  await ready(other, '工作台')
  await click(other, '在线客服')
  await ready(other, '在线客服')
  assert.equal(await other.getByRole('button', { name: '网络管理', exact: true }).count(), 0)
  await employee(false)
  await other.reload()
  await other.locator('[name=password]').waitFor()
  assert.deepEqual(await slots(other), [])
  await other.close()
  await p.goto(base + '/#/member')
  await login(p, member)
  await click(p, '我的')
  await p.getByRole('button',{name:/^设备管理/}).click()
  await p.reload()
  await p.getByRole('heading',{name:'设备管理',exact:true}).first().waitFor()
  assert.deepEqual(await slots(p), ['fcp.member.v1', 'fcp.staff.v1'])
  await p.goto(base + '/#/console')
  await p.getByRole('button', { name: '网络管理', exact: true }).first().waitFor()
  const done = p.waitForResponse(base + '/v1/admin/logout')
  await click(p, '退出登录')
  assert.equal((await done).status(), 200)
  assert.deepEqual(await slots(p), ['fcp.member.v1'])
  await p.reload()
  await p.locator('[name=password]').waitFor()
  await p.goto(base + '/#/member')
  await ready(p, '首页')
  assert.equal(logins, 2)
  console.log('PASS server revocation, independent new tab, staff/member separation, signed logout')
  const key = 'fcp.member.v1'
  await p.evaluate((k) => {
    const v = JSON.parse(sessionStorage.getItem(k))
    v.body = (v.body[0] === 'A' ? 'B' : 'A') + v.body.slice(1)
    sessionStorage.setItem(k, JSON.stringify(v))
  }, key)
  await p.reload()
  await p.locator('[name=password]').waitFor()
  assert.deepEqual(await slots(p), [])
  const expired = await ctx.newPage()
  await expired.goto(base + '/#/console')
  await login(expired, admin)
  await ready(expired, '工作台')
  let lookups = 0
  expired.on('request', (r) => {
    if (r.url() === me) lookups++
  })
  // Adjust this tab only. A context-wide clock would break subsequent signed logins.
  await expired.addInitScript(
    (now) => {
      Date.now = () => now
    },
    Date.now() + (24 * 3600 + 120) * 1000,
  )
  await expired.reload()
  await expired.locator('[name=password]').waitFor()
  assert.deepEqual(await slots(expired), [])
  assert.equal(lookups, 0)
  await expired.close()
  console.log('PASS original staff deadline enforced before a private API request')
  const trusted = await ctx.newPage()
  await trusted.goto(base + '/#/console')
  await trusted.locator('[name=remember]').check()
  await login(trusted, admin)
  await trusted.close()
  const reopened = await ctx.newPage()
  await reopened.goto(base + '/#/console')
  await ready(reopened, '工作台')
  await click(reopened, '退出登录')
  await reopened.locator('[name=password]').waitFor()
  assert.equal(await reopened.evaluate(() => localStorage.getItem('fcp.staff.v1')), null)
  await reopened.close()
  console.log('PASS remembered staff reopens and logout clears persistence')
  const locked = await ctx.newPage()
  await locked.addInitScript(() =>
    Object.defineProperty(window, 'indexedDB', {
      get() {
        throw new Error('storage disabled')
      },
    }),
  )
  await locked.goto(base + '/#/console')
  await login(locked, admin)
  await ready(locked, '工作台')
  assert.deepEqual(await slots(locked), [])
  await locked.reload()
  await locked.locator('[name=password]').waitFor()
  assert.deepEqual(errors, [])
  console.log(
    'PASS corrupted ticket rejected, blocked storage can still sign in without plaintext storage',
  )
} finally {
  await browser?.close()
  await stop()
}
