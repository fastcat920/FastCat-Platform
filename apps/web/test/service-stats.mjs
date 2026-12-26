// After npm run build. Local fixtures only, including guest tokens and anonymous ratings.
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
const votes = []
const ranges = []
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
    if (p === '/v1/support/messages') return ok({ thread, messages: [], more: false })
    if (p === '/v1/support/presence') return ok({ ok: true })
    if (p === '/v1/support/rating') {
      const vote = req.postDataJSON()
      votes.push(vote)
      if (votes.length === 1) return ok({ code: 'temporarily_unavailable' }, 503)
      if (votes.length === 3) {
        Object.assign(thread, { can_rate: false, rating: 3 })
        return ok({ code: 'conflict' }, 409)
      }
      Object.assign(thread, { can_rate: false, rating: vote.rating })
      return ok({ ok: true })
    }
    return unhandled()
  },
)
const fit = async () =>
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
const metrics = page.locator('.serviceMetrics')
const goGuest = async () => {
  await page.goto(origin + '/?guest=' + thread.round + '#/login')
  await button('访客咨询').click()
  await page.getByText('会话已结束，发送新消息可重新咨询').waitFor()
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
  assert.ok(await button('提交评价').isDisabled())
  await button('4 分').click()
  await button('提交评价').click()
  await page.locator('.chatRating [role=alert]').waitFor()
  assert.equal(await button('4 分').getAttribute('aria-pressed'), 'true')
  await button('提交评价').click()
  await page.getByText('已评价 4 分，感谢反馈。').waitFor()
  assert.equal(await draft.inputValue(), '保留用户草稿')
  assert.equal(await button('提交评价').count(), 0)
  assert.deepEqual(votes, [
    { thread: thread.id, round: 4, rating: 4 },
    { thread: thread.id, round: 4, rating: 4 },
  ])
  await fit()
  Object.assign(thread, { round: 5, can_rate: true, rating: 0 })
  await goGuest()
  await button('5 分').click()
  await button('提交评价').click()
  await page.getByText('已评价 3 分，感谢反馈。').waitFor()
  assert.deepEqual(votes[2], { thread: thread.id, round: 5, rating: 5 })
  Object.assign(thread, { round: 6, can_rate: false, rating: 0 })
  await goGuest()
  assert.equal(await button('提交评价').count(), 0)
  assert.deepEqual(failures, [])
  console.log('Service stats ranges, empty samples, guest rating retry, conflict and eligibility passed')
} finally {
  await browser.close()
}
