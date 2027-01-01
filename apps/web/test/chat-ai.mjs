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
const own_keys = {}
const portraits = {
  4: 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=',
}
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
      const view = req.postDataJSON().scope
      const items = (view === 'mine' && thread.mine) || view === thread.state ? [thread] : []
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
      if (sent.length === 2) return ok({ code: 'unavailable' }, 503)
      if (sent.length === 3) {
        const m = {
          seq: 7,
          source: 'user',
          name: '访客',
          staff: false,
          at: 7,
          round: 1,
          text: sent[2].text,
        }
        history.push(m)
        own_keys[7] = sent[2].key
        return ok(m)
      }
      thread.state = 'waiting'
      return ok({ ok: true })
    }
    if (p === '/v1/admin/support/messages' || p === '/v1/support/messages') {
      const { after } = req.postDataJSON()
      return ok({
        thread,
        portraits,
        speakers: { 4: '4' },
        own_keys,
        messages: history.filter((m) => m.seq > after),
        more: false,
      })
    }
    if (p === '/v1/admin/support/presence' || p === '/v1/support/presence') return ok({ ok: true })
    return unhandled()
  },
)
const drawer = (name) => page.getByRole('dialog', { name, exact: true })
const draft = page.getByLabel('消息', { exact: true })
try {
  await login('desk')
  await button('AI 接待').click()
  await button('预览会话').waitFor()
  assert.ok(await button('接待下一位').isDisabled())
  await button('待接待').click()
  await page.getByText('当前无人等待接待').waitFor()
  assert.equal(await button('预览会话').count(), 0)
  await button('AI 接待').click()
  await button('预览会话').click()
  await button('人工接管').click()
  await button('交回 AI').waitFor()
  const feed = page.getByRole('log')
  assert.equal(await feed.locator('.sent').count(), 1)
  await feed.locator('.sent').getByText('已排查').waitFor()
  await feed.getByText(/同事 · 小明/).waitFor()
  await feed.locator('article[data-source="system"]').getByText('欢迎咨询').waitFor()
  await feed.getByText('AI 助手', { exact: true }).waitFor()
  await feed.locator('.sent time').getByLabel('已发送').waitFor()
  assert.equal(await feed.locator('.chatDay').count(), 1)
  assert.equal(await feed.locator('time').count(), 5)
  assert.equal(await feed.locator('article:not(.sent) time [role=img]').count(), 0)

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
  await button('AI 接待').click()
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
  thread.peer_seen = 1
  history[0].at -= 86400
  history.push({ ...history.at(-1), seq: 6, at: 6, text: '后续回复' })
  await button('访客咨询').click()
  await feed.locator('.sent time').getByLabel('已读').waitFor()
  assert.equal(await feed.locator('.chatDay').count(), 2)
  assert.equal(await feed.locator('article[data-grouped=true]').count(), 1)
  assert.equal(await feed.locator('article[data-grouped=true] small').count(), 0)
  assert.ok(await feed.evaluate((el) => el.scrollWidth <= el.clientWidth))
  if (process.env.FCP_CHAT_SHOT) await feed.screenshot({ path: process.env.FCP_CHAT_SHOT })
  // The guest composer stays empty. No proactive FAQ chips or device controls.
  assert.equal(await draft.inputValue(), '')
  assert.equal(await button('套餐信息').count(), 0)
  assert.equal(await button('远程协助').count(), 0)
  assert.equal(await button('请求授权').count(), 0)
  assert.equal(sent.length, 0)
  await draft.fill('尚未发送的用户消息')
  await button('转人工').click()
  await page.getByText('等待客服接待', { exact: true }).waitFor()
  assert.equal(await draft.inputValue(), '尚未发送的用户消息')
  assert.equal(sent.length, 1)
  assert.equal(sent[0].text, '转人工')
  assert.equal(sent[0].thread, thread.id)
  assert.equal(sent[0].round, thread.round)
  assert.equal(await feed.locator('img[alt="客服头像"]').count(), 0)
  assert.equal(await feed.locator('.bubble small').count(), 0)
  assert.equal(await feed.locator('[data-message="5"] article[data-tail="false"]').count(), 1)
  assert.equal(await feed.locator('[data-message="6"] article[data-tail="true"]').count(), 1)
  Object.assign(thread, {
    state: 'human',
    assigned: true,
    owner: '演练坐席',
    owner_avatar: portraits[4],
  })
  await page.locator('.memberChatHeading img[alt="客服头像"]').waitFor()
  assert.equal(await page.locator('.memberChatHeading').innerText(), '演练坐席')
  assert.equal(
    await page.getByLabel('添加图片', { exact: true }).getAttribute('accept'),
    'image/jpeg,image/png',
  )
  assert.equal(
    await page.getByLabel('添加文件', { exact: true }).getAttribute('accept'),
    'text/plain,.txt',
  )
  assert.ok(await page.locator('.messageEditor').evaluate((el) => el.scrollWidth <= el.clientWidth))
  if (process.env.FCP_CHAT_VIEW) await page.screenshot({ path: process.env.FCP_CHAT_VIEW })
  await draft.fill('你好')
  await draft.evaluate((el) => el.setSelectionRange(1, 1))
  await button('表情').click()
  await button('😀').click()
  assert.equal(await draft.inputValue(), '你😀好')
  await feed.getByText('请检查网络').click()
  assert.equal(await page.getByRole('group', { name: '选择表情' }).count(), 0)
  await draft.focus()
  await feed.getByText('请检查网络').click()
  assert.equal(await draft.evaluate((el) => document.activeElement === el), false)
  await button('发送').click()
  await button('重试发送').click()
  await feed.locator('.sent:not([data-source="pending"])').getByText('你😀好').waitFor()
  assert.equal(sent[1].key, sent[2].key)
  assert.equal(await feed.getByText('你😀好').count(), 1)
  assert.deepEqual(failures, [])
  console.log('Web AI takeover, summary, handback, knowledge and customer handoff passed')
} catch (e) {
  console.error(failures, (await page.locator('body').innerText()).slice(-750))
  throw e
} finally {
  await browser.close()
}
