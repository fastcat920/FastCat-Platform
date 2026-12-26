// Run after npm run build. Use the compiled console with a deterministic local API.
import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'

const origin = 'https://127.0.0.1:9443'
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const page = await browser.newPage({
  locale: 'zh-CN',
  viewport: { width: 1280, height: 800 },
  serviceWorkers: 'block',
})
page.setDefaultTimeout(6000)
const failures = []
page.on('pageerror', (e) => failures.push(e.message))
const email = 'admin@example.invalid'
const staff = {
  id: 'admin',
  name: '主管',
  email,
  enabled: true,
  role: 'manager',
  roles: ['manager'],
  revision: 1,
}
const account = { id: 'user-1', email: 'employee@example.invalid', member_no: 22, revision: 19 }
const template = {
  ...staff,
  member_no: 1,
  self: true,
  employee: false,
  seat_only: false,
  supervisor: false,
  enabled: true,
  seat_enabled: true,
  editable: true,
  eligible: false,
  foreground: false,
  pushable: true,
  duty: false,
  available: false,
  automatic: false,
  mode: 'auto',
  start_min: 540,
  end_min: 1080,
  capacity: 5,
  max_capacity: 50,
  chats: [],
  handled: 0,
  revision: 0,
  capabilities: ['profile', 'orders', 'ai', 'diagnose', 'transfer'],
}
const seats = [
  template,
  {
    ...template,
    id: 'other',
    self: false,
    name: '其他管理员',
    email: 'second@example.invalid',
    member_no: 2,
    editable: false,
  },
  {
    ...template,
    id: 'current',
    role: 'support',
    self: false,
    name: '接待中',
    email: 'existing@example.invalid',
    employee: true,
    eligible: true,
    member_no: 3,
    automatic: true,
    available: true,
    foreground: true,
    duty: true,
    chats: [{ id: 'open', latest: 1000, round: 4 }],
    revision: 2,
  },
]
const returns = []
const writes = []
let conflict = false
await page.route('**/*', async (route) => {
  const req = route.request()
  const u = new URL(req.url())
  if (u.origin !== origin) return route.abort()
  const p = u.pathname
  const reply = (json, status = 200) => route.fulfill({ json, status })
  if (p === '/' || p === '/mark.svg' || /^\/assets\/[\w.-]+$/.test(p))
    return route.fulfill({
      path: new URL('../dist' + (p === '/' ? '/index.html' : p), import.meta.url).pathname,
    })
  if (p === '/v1/public/features') return reply({ signup: false })
  if (p === '/v1/public/entry') return reply({ home: 'console' })
  if (p === '/v1/staff/login')
    return reply({ token: 'test-only', expires: Math.floor(Date.now() / 1000) + 3600, staff })
  if (p === '/v1/admin/session/renew') return reply({ expires: Math.floor(Date.now() / 1000) + 3600 })
  if (p === '/v1/admin/navigation') return reply({ staff, pages: ['seats', 'members'] })
  if (p === '/v1/admin/inbox') return reply({ items: [], unread: 0 })
  if (p === '/v1/admin/seats') return reply({ seats, waiting: 0, oldest: 0 })
  if (p === '/v1/admin/seats/candidates') {
    const { q } = req.postDataJSON()
    return reply({ items: q === '22' ? [account] : [] })
  }
  if (p === '/v1/admin/seats/open/return') {
    returns.push(req.postDataJSON())
    return reply({ ok: true })
  }
  if (p === '/v1/admin/seats/settings') {
    const body = req.postDataJSON()
    writes.push(body)
    if (conflict) return reply({ code: 'conflict' }, 409)
    if (body.account)
      seats.push({
        ...template,
        ...account,
        id: 'new',
        role: 'support',
        employee: true,
        self: false,
        seat_only: true,
        eligible: true,
        name: body.name,
        revision: 1,
        mode: body.mode,
        automatic: body.autoAssign,
        dispatch_enabled: false,
        start_min: body.start,
        end_min: body.end,
        max_capacity: body.capacity,
        capacity: body.capacity,
        capabilities: body.capabilities,
      })
    return reply({ ok: true })
  }
  failures.push('Unexpected request ' + p)
  return route.abort()
})
const button = (root, name) => root.getByRole('button', { name, exact: true })
const panel = page.getByRole('dialog')
const row = (text) => page.locator('tbody tr').filter({ hasText: text })
const toggle = (name) => panel.getByRole('switch', { name, exact: true })
const options = page.locator('.optionList:popover-open')
const edit = async (name, action = '编辑坐席') => {
  await button(row(name), '操作').click()
  await button(options, action).click()
  await panel.waitFor()
}
const checkWidth = async () => {
  assert.ok(
    await panel.evaluate(
      (el) =>
        el.classList.contains('sidePanel') &&
        el.scrollWidth <= el.clientWidth + 1 &&
        document.documentElement.scrollWidth <= innerWidth,
    ),
  )
}
try {
  await page.goto(origin + '/#/console/seats')
  await page.locator('input[name=email]').fill(email)
  await page.locator('input[name=password]').fill('testing-only-1234')
  await button(page, '登录').click()
  await row('接待中').getByText('可自动接待').waitFor()
  await row('其他管理员').getByText('待本人加入').waitFor()
  await button(row('其他管理员'), '操作').click()
  await options.waitFor()
  assert.equal(await button(options, '加入接待').count(), 0)
  await page.keyboard.press('Escape')
  await button(row('接待中'), '操作').click()
  await button(options, '查看会话').click()
  await button(page, '退回队列').click()
  await button(page, '确认退回').click()
  await button(page, '确认退回').waitFor({ state: 'hidden' })
  assert.deepEqual(returns, [{ owner: 'current', round: 4 }])
  await page.keyboard.press('Escape')
  await panel.waitFor({ state: 'hidden' })
  await edit(email, '加入接待')
  await checkWidth()
  assert.equal(await panel.getByLabel('接待上限').inputValue(), '5')
  await button(panel, '确认加入').click()
  await panel.waitFor({ state: 'hidden' })
  assert.equal(writes[0].id, 'admin')
  assert.equal(writes[0].enabled, true)
  assert.equal(writes[0].revision, 0)
  await edit('接待中')
  await toggle('启用坐席').uncheck()
  await panel.getByRole('alert').waitFor()
  assert.ok(await button(panel, '保存').isDisabled())
  await toggle('启用坐席').check()
  page.once('dialog', (d) => d.accept())
  await button(panel, '取消').click()
  await panel.waitFor({ state: 'hidden' })
  assert.equal(writes.length, 1)

  await button(page, '添加坐席').click()
  await checkWidth()
  assert.ok(await button(panel, '添加坐席').isDisabled())
  await panel.getByLabel('查找用户').fill('22')
  await panel.getByLabel('关联用户').selectOption(account.id)
  await panel.getByLabel('坐席名称').fill('夜班客服')
  await panel.getByLabel('值班方式').selectOption('schedule')
  await panel.getByLabel('开始时间').fill('22:00')
  await panel.getByLabel('结束时间').fill('22:00')
  assert.ok(await button(panel, '添加坐席').isDisabled())
  await panel.getByLabel('结束时间').fill('06:30')
  await panel.getByText(/次日结束/).waitFor()
  await toggle('自动接待').check()
  await panel.getByLabel('接待上限').fill('7')
  await panel
    .locator('input[name=capabilities]')
    .evaluateAll((fields) => fields.filter((f) => f.checked).forEach((f) => f.click()))
  await button(panel, '添加坐席').click()
  await panel.waitFor({ state: 'hidden' })
  assert.deepEqual(writes[1], {
    account: account.id,
    revision: 19,
    name: '夜班客服',
    enabled: true,
    supervisor: false,
    mode: 'schedule',
    start: 1320,
    end: 390,
    capacity: 7,
    autoAssign: true,
    capabilities: [],
  })

  await page.setViewportSize({ width: 390, height: 844 })
  await row('夜班客服').getByText('全局派单暂停').waitFor()
  await edit('夜班客服')
  await checkWidth()
  await panel.locator('input[name=capabilities][value=ai]').check()
  await toggle('客服主管').check()
  conflict = true
  await button(panel, '保存').click()
  await panel.getByText(/账号或值班设置已变化/).waitFor()
  assert.deepEqual(writes[2].capabilities, ['ai'])
  assert.equal(writes[2].supervisor, true)
  assert.equal(writes[2].id, 'new')
  assert.equal(writes[2].revision, 1)
  assert.deepEqual(failures, [])
  console.log('Seat management UI passed')
} finally {
  await browser.close()
}
