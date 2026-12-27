// Run after npm run build. All chat, knowledge and AI responses are local fixtures.
import assert from 'node:assert/strict'
import { supportPage } from './support-page.mjs'

const thread = {
  id: 't1',
  label: '测试访客',
  state: 'ai',
  round: 1,
  channel: 'guest',
  assigned: false,
  member: false,
  mine: false,
  closed: false,
  latest: 5,
  unread: 0,
}
const history = [
  { source: 'user', name: '访客', text: '为什么不能连接？' },
  { source: 'system', name: '通知', text: '欢迎咨询' },
  { source: 'ai', name: '机器人', text: '请检查网络' },
  { source: 'human', actor: 'other', name: '小明', text: '设备是否联网？' },
  { source: 'human', actor: 'me', name: '客服', text: '已排查' },
].map((m, i) => ({ ...m, round: 1, seq: i + 1, staff: m.source !== 'user', at: i + 1 }))
let summaries = 0,
  handbacks = 0
let collection
const sent = []
const { page, browser, login, origin, button, field, failures } = await supportPage(
  ['desk', 'knowledge', 'assistant'],
  (p, req, ok, unhandled) => {
    if (p === '/v1/admin/support/heartbeat')
      return ok({
        allowed: true,
        seat_enabled: true,
        active: true,
        settings: { mode: 'on', autoAssign: false, capacity: 5, revision: 1 },
        capabilities: ['ai'],
      })
    if (p === '/v1/admin/support/queue') {
      const view = req.postDataJSON().view
      const items = view === 'open' || view === thread.state ? [thread] : []
      return ok({ items, total: items.length, counts: { open: 1, [thread.state]: 1 } })
    }
    if (p === '/v1/admin/support/t1/preview') return ok({ thread, messages: history, more: false })
    if (p === '/v1/admin/support/t1/context') return ok({ member: false, channel: 'guest', round: 1 })
    if (p === '/v1/admin/support/t1/claim') {
      Object.assign(thread, {
        state: 'human',
        mine: true,
        owner_id: 'me',
        owner: '客服',
        assigned: true,
        waiting_since: 5,
      })
      return ok(thread)
    }
    if (p === '/v1/admin/support/t1/summary') {
      summaries++
      return ok({ text: '本轮咨询连接问题' })
    }
    if (p === '/v1/admin/support/t1/handback') {
      if (!handbacks++) return ok({ code: 'ai_disabled' }, 409)
      Object.assign(thread, { state: 'ai', mine: false, owner_id: '', owner: '', assigned: false })
      return ok({ ok: true })
    }
    if (p === '/v1/admin/support/ai/knowledge')
      return ok({ collections: collection ? [collection] : [], documents: [] })
    if (p === '/v1/admin/support/ai/collections') {
      collection = { ...req.postDataJSON(), id: 'library', revision: 1 }
      return ok({ ok: true })
    }
    if (p === '/v1/support/guest')
      return ok({ token: 'guest-only', expires: Math.floor(Date.now() / 1000) + 7200 })
    if (p === '/v1/support/open') return ok(thread)
    if (p === '/v1/support/send') {
      sent.push(req.postDataJSON())
      thread.state = 'waiting'
      return ok({ ok: true })
    }
    if (p === '/v1/admin/support/messages' || p === '/v1/support/messages') {
      const { after } = req.postDataJSON()
      return ok({ thread, messages: history.filter((m) => m.seq > after), more: false })
    }
    if (p === '/v1/admin/support/presence' || p === '/v1/support/presence') return ok({ ok: true })
    return unhandled()
  },
)
const drawer = (name) => page.getByRole('dialog', { name, exact: true })
const draft = page.getByLabel('消息', { exact: true })
try {
  await login('desk')
  await button('预览会话').waitFor()
  assert.ok(await button('接待下一位').isDisabled())
  await field('会话分类').selectOption('waiting')
  await page.getByText('当前没有待处理的会话').waitFor()
  assert.equal(await button('预览会话').count(), 0)
  await field('会话分类').selectOption('ai')
  await button('预览会话').click()
  await button('人工接管').click()
  await button('交回 AI').waitFor()
  const feed = page.getByRole('log')
  assert.equal(await feed.locator('.sent').count(), 1)
  await feed.locator('.sent').getByText('已排查').waitFor()
  await feed.getByText(/同事 · 小明/).waitFor()
  await feed.getByText(/^系统 · /).waitFor()
  await feed.getByText(/^AI 助手 · /).waitFor()

  await draft.fill('保留的回复草稿')
  await button('会话摘要').click()
  assert.equal(await field('摘要内容').inputValue(), '本轮咨询连接问题')
  await field('摘要内容').fill('暂存内部摘要')
  await button('暂存摘要').click()
  assert.equal(await draft.inputValue(), '保留的回复草稿')
  await button('会话摘要').click()
  assert.equal(await field('摘要内容').inputValue(), '暂存内部摘要')
  assert.equal(summaries, 1)
  await button('暂存摘要').click()

  await button('交回 AI').click()
  assert.ok(await button('确认交回').isDisabled())
  thread.waiting_since = 0
  await button('确认交回').click()
  await drawer('交回 AI')
    .getByText(/智能体不可用/)
    .waitFor()
  await button('确认交回').click()
  await drawer('交回 AI').waitFor({ state: 'hidden' })
  await button('预览会话').click()
  await button('人工接管').click()
  await button('会话摘要').click()
  assert.equal(await field('摘要内容').inputValue(), '本轮咨询连接问题')
  assert.equal(summaries, 2)
  await button('暂存摘要').click()
  assert.equal(await draft.inputValue(), '')

  await button('知识库').click()
  await button('新建知识库').click()
  const auto = page.locator('dialog[open] input[name=auto_reply]')
  assert.equal(await auto.isChecked(), false)
  await drawer('新建知识库').getByLabel('知识库名称').fill('公开帮助')
  await auto.check()
  await button('保存').click()
  await button('管理知识库').click()
  assert.equal(collection.auto_reply, true)
  await button('编辑').click()
  assert.equal(await auto.isChecked(), true)
  await auto.uncheck()
  await drawer('编辑知识库').getByRole('button', { name: '保存', exact: true }).click()
  await drawer('编辑知识库').waitFor({ state: 'hidden' })
  assert.equal(collection.auto_reply, false)

  Object.assign(thread, { state: 'ai', mine: false, assigned: false, owner_id: '', owner: '' })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(origin + '/?guest#/login')
  await button('访客咨询').click()
  await button('套餐信息').click()
  assert.equal(await draft.inputValue(), '套餐信息')
  assert.equal(await button('套餐信息').count(), 0)
  assert.equal(sent.length, 0)
  await draft.fill('尚未发送的用户消息')
  await button('转人工').click()
  await page.getByText('等待客服接待', { exact: true }).waitFor()
  assert.equal(await draft.inputValue(), '尚未发送的用户消息')
  assert.equal(sent.length, 1)
  assert.equal(sent[0].text, '转人工')
  assert.equal(sent[0].thread, thread.id)
  assert.equal(sent[0].round, thread.round)
  assert.deepEqual(failures, [])
  console.log('Web AI takeover, summary, handback, knowledge and customer handoff passed')
} catch (e) {
  console.error(failures, (await page.locator('body').innerText()).slice(-750))
  throw e
} finally {
  await browser.close()
}
