// Local responses only. Hold the network instead of comparing wall-clock times.
import assert from 'node:assert/strict'
import { supportPage } from './support-page.mjs'

const thread = {
  id: 'guest-a',
  round: 1,
  state: 'human',
  owner: '演练坐席',
  assigned: true,
  member: false,
  closed: false,
  latest: 65,
  seen: 0,
  unread: 1,
}
const rows = Array.from({ length: 65 }, (_, index) => ({
  seq: index + 1,
  round: 1,
  staff: true,
  source: 'human',
  name: '演练坐席',
  at: index + 1,
  text: '演练消息 ' + (index + 1),
}))
let opens = 0,
  reads = 0,
  visible = 0,
  delayed = false,
  denied = false,
  release
const queries = []
const { page, browser, origin, button, failures } = await supportPage(
  [],
  async (p, req, ok, unhandled) => {
    if (p === '/v1/support/guest')
      return ok({ token: 'test-only', expires: Math.floor(Date.now() / 1000) + 3600 })
    if (p === '/v1/support/open') {
      opens++
      return ok(thread)
    }
    if (p === '/v1/support/read') {
      reads++
      return ok({})
    }
    if (p === '/v1/support/presence') {
      if (req.postDataJSON().visible) visible++
      return ok({})
    }
    if (p === '/v1/support/messages') {
      const q = req.postDataJSON()
      queries.push(q)
      if (denied) return ok({ code: 'forbidden' }, 403)
      if (delayed)
        await new Promise((r) => {
          release = r
        })
      const batch = rows.filter((x) => x.seq > (q.after || 0) && (!q.before || x.seq < q.before))
      return ok({ thread, messages: batch.slice(-60), more: batch.length > 60 })
    }
    return unhandled()
  },
)
try {
  const edit = page.getByRole('textbox', { name: '消息', exact: true })
  const feed = page.getByRole('log')
  await page.goto(origin + '/?guest#/login')
  await button('访客咨询').click()
  await feed.locator('[data-message="65"]').waitFor()
  assert.equal(await feed.locator('.chatEntry').count(), 50)
  const n = queries.length
  await button('加载更早消息').click()
  await feed.locator('[data-message="6"]').waitFor()
  assert.equal(queries.length, n)
  await feed.locator('[data-message="64"] .chatQuote').click()
  await edit.fill('我还没写完')
  await button('关闭').click()
  await edit.waitFor({ state: 'hidden' })
  const before = [reads, visible]
  delayed = true
  rows.push({ ...rows[0], seq: 66, text: '新到的消息', at: 66 })
  await button('访客咨询').click()
  await feed.locator('[data-message="65"]').waitFor()
  assert.equal(await edit.inputValue(), '我还没写完')
  await page.locator('.replyPreview').getByText('演练消息 64', { exact: true }).waitFor()
  assert.equal(await page.getByText('正在同步消息…').count(), 0)
  await page.getByText('正在同步消息…').waitFor()
  assert.equal(await button('发送').isDisabled(), true)
  assert.deepEqual([reads, visible], before)
  assert.equal(opens, 1)
  assert.equal(queries.at(-1).after, 65)
  assert.equal(await feed.getByText('新到的消息').count(), 0)
  delayed = false
  release()
  await feed.getByText('新到的消息').waitFor()
  assert.equal(await feed.locator('[data-message="65"]').count(), 1)
  assert.equal(await button('发送').isEnabled(), true)
  await button('关闭').click()
  denied = true
  await button('访客咨询').click()
  await button('重试').waitFor()
  assert.equal(await feed.count(), 0)
  assert.equal(await edit.count(), 0)
  assert.deepEqual(failures, [])
  console.log(
    'Member chat preview, drafts, guarded receipts, incremental replay and invalidation passed',
  )
} finally {
  release?.()
  await browser.close()
}
