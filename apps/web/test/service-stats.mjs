// After npm run build. Local fixtures only, including guest tokens and historical ratings.
import assert from 'node:assert/strict'
import { supportPage } from './support-page.mjs'
const thread = {
  id: 'test-customer',
  round: 4,
  state: 'closed',
  closed: true,
  member: false,
  can_rate: true,
  assigned: false,
  unread: 0,
  latest: 7,
}
const summary = {
  total: 12,
  closed: 9,
  open: 3,
  human: 8,
  ai: 6,
  handoff: 4,
  aiHandoff: 3,
  firstReplies: 8,
  firstResponseSeconds: 90,
  rated: 5,
  averageRating: 4.2,
  satisfied: 4,
}
const empty = Object.fromEntries(Object.keys(summary).map((k) => [k, 0]))
const ranges = []
let request = {}
const { page, browser, login, origin, button, failures } = await supportPage(
  ['serviceStats'],
  (p, req, ok, unhandled) => {
    if (p.startsWith('/v1/admin/support/stats/')) {
      const days = Number(p.split('/').at(-1))
      ranges.push(days)
      return ok({
        days,
        start: 1767196800,
        end: 1767204000,
        summary: days === 1 ? empty : summary,
        seats: days === 1 ? [] : [{ id: 't', name: '坐席一', ...summary }],
      })
    }
    if (p === '/v1/support/guest')
      return ok({ token: 'visitor', expires: Math.floor(Date.now() / 1000) + 3600 })
    if (p === '/v1/support/open') return ok(thread)
    if (p === '/v1/support/messages') return ok({ thread, messages: [], more: false, ...request })
    if (p === '/v1/support/presence') return ok({ ok: true })
    return unhandled()
  },
)
const fit = async () =>
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
const metrics = page.locator('.serviceMetrics')
const goGuest = async () => {
  await page.goto(origin + '/?guest=' + thread.round + '#/login')
  await button('访客咨询').click()
  if (thread.closed) await page.getByText('会话已结束，发送新消息可重新咨询').waitFor()
  else if (thread.state === 'ai') await button('转人工').waitFor()
}
try {
  await login('serviceStats')
  await metrics.getByText('4.2 分').waitFor()
  await metrics.getByText('80.0%').waitFor()
  await metrics.getByText('1.5 分钟').waitFor()
  await page.getByRole('table', { name: '坐席明细' }).getByText('坐席一').waitFor()
  await fit()
  await button('今天').click()
  await page.getByText('当前时段暂无坐席接待记录').waitFor()
  assert.equal(await metrics.getByText('—', { exact: true }).count(), 3)
  await page.setViewportSize({ width: 390, height: 850 })
  await button('近 30 天').click()
  await metrics.getByText('4.2 分').waitFor()
  await fit()
  assert.deepEqual(ranges, [7, 1, 30])
  await goGuest()
  const draft = page.getByLabel('消息', { exact: true })
  await draft.fill('保留用户草稿')
  assert.equal(await draft.inputValue(), '保留用户草稿')
  assert.equal(await button('提交评价').count(), 0)
  assert.equal(await button('5 分').count(), 0)
  await fit()
  Object.assign(thread, { round: 5, can_rate: false, rating: 3 })
  await goGuest()
  await draft.waitFor()
  assert.equal(await page.getByText(/已评价/).count(), 0)
  Object.assign(thread, { round: 6, state: 'ai', closed: false, rating: 0 })
  await goGuest()
  await draft.waitFor()
  for (const label of ['套餐信息', '剩余流量', '订单状态', '我的设备', '可用节点']) {
    assert.equal(await button(label).count(), 0)
  }
  Object.assign(thread, { round: 7, state: 'human', assigned: true, member: true, owner_id: 'seat', owner: '坐席一' })
  await goGuest()
  await draft.waitFor()
  assert.equal(await button('授权客服诊断').count(), 0)
  for (const scope of ['diagnose', 'refresh']) {
    const seq = ++thread.round
    const text = '授权提示 ' + seq
    request = { assistance: scope, assistance_seq: seq,
      messages: [{ seq, text, staff: true, source: 'human', round: seq, at: Math.floor(Date.now()/1000) }] }
    await goGuest()
    await page.getByText(text, { exact: true }).waitFor()
    const allow = button(scope === 'diagnose' ? '允许查看 5 分钟' : '仅允许一次')
    request = {}
    await page.waitForTimeout(2400)
    assert.equal(await allow.count(), 0)
    await allow.waitFor({ timeout: 2500 })
    await button('暂不允许').click()
  }
  assert.deepEqual(failures, [])
  console.log('Service stats and simplified guest conversation passed')
} finally {
  await browser.close()
}
