// Run after npm run build. A simulated queue tests seat behavior without live messages.
import assert from 'node:assert/strict'
import { supportPage } from './support-page.mjs'

const base = '/v1/admin/support/'
const rows = Array.from({ length: 22 }, (_, i) => ({
  id: 'thread' + i,
  round: 1,
  desk_revision: 1,
  priority: 1,
  progress: 'active',
  state: 'waiting',
  member: false,
  channel: 'guest',
  owner: '',
  owner_id: '',
  assigned: false,
  mine: false,
  closed: false,
  label: '会话编号' + i,
  latest: 1700000000 + i,
  unread: 1,
}))
function assign(i, owner) {
  Object.assign(rows[i], {
    state: 'human',
    owner_id: owner,
    owner,
    assigned: true,
    mine: owner === 'me',
  })
}
assign(1, 'me')
assign(20, 'me')
Object.assign(rows[20], { awaiting: true, unread: 0, preview: '已读仍需回复' })
assign(21, 'other')
Object.assign(rows[3], { closed: true, state: 'closed' })
const calls = []
const searches = []
let supervisor = true
let mode = 'on'
const { page, browser, login, field, button, failures } = await supportPage(
  ['desk'],
  (p, req, ok, unhandled) => {
    if (!p.startsWith(base)) return unhandled()
    const action = p.slice(base.length)
    const body = req.method() === 'POST' ? req.postDataJSON() : {}
    if (action === 'duty') {
      mode = body.mode
      return ok(true)
    }
    if (action === 'heartbeat')
      return ok({
        supervisor,
        allowed: true,
        seat_enabled: true,
        active: true,
        capabilities: ['transfer', 'profile'],
        settings: { mode, start: 540, end: 1080, revision: 1, autoAssign: false, capacity: 5 },
      })
    if (action === 'queue') {
      searches.push(body)
      const { q, view, offset, limit } = body
      const visible = rows.filter((x) => !q || x.id === q)
      const views = {
        open: visible.filter((x) => !x.closed),
        mine: visible.filter((x) => x.mine),
        waiting: visible.filter((x) => x.state === 'waiting'),
        all: visible,
        closed: visible.filter((x) => x.closed),
      }
      const filtered = views[body.scope].filter(
        (x) => body.status === 'any' || x.closed === (body.status === 'closed'),
      )
      return ok({
        items: filtered.slice(offset, offset + limit),
        total: filtered.length,
        counts: Object.fromEntries(Object.entries(views).map(([k, v]) => [k, v.length])),
      })
    }
    calls.push({ action, body })
    const thread = rows.find((x) => x.id === (body.thread || action.split('/')[0]))
    if (action === 'targets')
      return ok([{ id: 'me', name: '我', active: 2, capacity: 5, foreground: true }])
    if (!thread) return unhandled()
    if (action.endsWith('/case')) {
      Object.assign(thread, body, { desk_revision: 2 })
      return ok({ ok: true })
    }
    if (action.endsWith('/preview') || action === 'messages')
      return ok({
        thread,
        messages: body.after
          ? []
          : [{ seq: 5, source: 'user', name: '访客', text: thread.label + '的咨询', at: thread.latest }],
        more: false,
      })
    if (action.endsWith('/context')) return ok({ member: false, channel: 'guest', round: thread.round })
    if (action.endsWith('/claim') || action.endsWith('/transfer')) assign(rows.indexOf(thread), 'me')
    else if (!['presence', 'read'].includes(action)) return unhandled()
    return ok({ ok: true })
  },
)
const row = (i) => page.locator('.deskRows').getByText('会话编号' + i, { exact: true })
const resize = async (width) => {
  await page.setViewportSize({ width, height: 810 })
  await page.waitForFunction(() => document.documentElement.scrollWidth <= innerWidth)
}
const draft = page.getByLabel('消息', { exact: true })
try {
  await login('desk')
  await row(1).waitFor()
  await page.locator('.deskRow[data-tone="awaiting"]').getByText('已读仍需回复').waitFor()
  await page.locator('.deskRow[data-tone="replied"]').getByText('会话编号1', { exact: true }).waitFor()
  await button('在线状态').click()
  await page.getByLabel('接待状态', { exact: true }).selectOption('busy')
  await button('保存在线状态').click()
  await page.locator('.deskShift [data-state="忙碌"]').waitFor()
  assert.equal(mode, 'busy')
  await button('全部').click()
  await row(0).click()
  await button('接单').waitFor()
  await page.locator('.deskContextPane').waitFor()
  await page.getByText('会话编号0的咨询').waitFor()
  assert.deepEqual(calls.map((c) => c.action).sort(), ['thread0/context', 'thread0/preview'])
  assert.equal(await draft.count(), 0)
  assert.equal(await page.locator('.deskContextPane').count(), 1)
  await button('接单').click()
  await draft.fill('尚未发送')
  await button('会话设置').click()
  await field('内部备注').fill('等待用户重试')
  await field('会话主题').fill('设备无法连接')
  await field('优先级').selectOption('3')
  await field('处理进度').selectOption('customer')
  await button('保存设置').click()
  await page.getByRole('dialog').waitFor({ state: 'hidden' })
  assert.equal(rows[0].note, '等待用户重试')
  assert.equal(rows[0].priority, 3)
  assert.equal(rows[0].progress, 'customer')
  assert.equal(rows[0].subject, '设备无法连接')
  await page.locator('.deskContextPane').waitFor()
  await button('收起资料').click()
  assert.equal(await page.locator('.deskContextPane').count(), 0)
  await button('展开资料').click()
  await page.locator('.deskContextPane').waitFor()
  const positions = await page
    .locator('.deskWorkspace > .deskQueue, .deskWorkspace > .talk, .deskWorkspace > .deskContextPane')
    .evaluateAll((el) => el.map((x) => x.getBoundingClientRect().x))
  assert.ok(positions[0] < positions[1] && positions[1] < positions[2])
  await button('下一页').click()
  await row(21).waitFor()
  assert.deepEqual(searches.at(-1), {
    q: '',
    scope: 'all',
    status: 'open',
    filters: [],
    owner: '',
    since: 0,
    until: 0,
    offset: 20,
    limit: 20,
  })
  assert.equal(await draft.inputValue(), '尚未发送')
  await row(21).click()
  await button('转交会话').click()
  await field('接收坐席').selectOption('me')
  await button('确认转交').click()
  await page.getByRole('dialog').waitFor({ state: 'hidden' })
  assert.deepEqual(calls.find((x) => x.action === 'thread21/transfer').body, {
    target: 'me',
    owner: 'other',
    round: 1,
  })
  await button('上一页').click()
  await row(0).click()
  assert.equal(await draft.inputValue(), '尚未发送')
  await resize(1000)
  await button('客户资料').click()
  await page.getByRole('dialog').locator('.deskContextPane').waitFor()
  await page.keyboard.press('Escape')
  await resize(390)
  await button('返回接待队列').click()
  await field('会话状态').selectOption('closed')
  await row(3).click()
  await page.getByText('会话编号3的咨询').waitFor()
  assert.equal(await draft.count(), 0)
  assert.equal(await button('接单').count(), 0)
  assert.equal(await button('转交会话').count(), 0)
  await button('返回接待队列').click()
  await field('会话状态').selectOption('any')
  await field('查找会话').fill('  thread21  ')
  await button('搜索会话').click()
  await page.getByText('第 1 页 · 共 1 条').waitFor()
  await row(21).waitFor()
  assert.deepEqual(searches.at(-1), {
    q: 'thread21',
    scope: 'all',
    status: 'any',
    filters: [],
    owner: '',
    since: 0,
    until: 0,
    offset: 0,
    limit: 20,
  })
  await button('清除搜索').click()
  await row(0).waitFor()
  supervisor = false
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
  await button('全部').waitFor({ state: 'detached' })
  await row(1).waitFor()
  assert.equal(await button('全部').count(), 0)
  assert.deepEqual(failures, [])
  console.log(
    'Desk preview, claim, supervisor handoff, pagination, drafts, search and responsive views passed',
  )
} finally {
  await browser.close()
}
