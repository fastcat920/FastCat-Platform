// Run with node test/reception.mjs after npm run build. No real messages or API calls.
import assert from 'node:assert/strict'
import { supportPage } from './support-page.mjs'
const thread = {
  id: 'first',
  round: 1,
  state: 'human',
  label: '访客一',
  owner_id: 'me',
  owner: '客服',
  mine: true,
  assigned: true,
  closed: false,
  member: false,
  latest: 10,
  unread: 0,
}
let policy = {
  revision: 0,
  mode: 'manual',
  channels: {},
  start: 540,
  end: 1080,
  autoAssign: true,
  offlineSeconds: 30,
  firstResponseSeconds: 180,
  escalationSeconds: 600,
  welcome: '',
  queue: '',
  agentId: '',
  aiTimeoutSeconds: 15,
  maxRounds: 2,
}
const transfers = []
let allowTransfer = false
let targets = [{ id: 'me', name: '客服', active: 1, capacity: 4, foreground: true }]
let owned = true
const { page, browser, button, login, field, failures } = await supportPage(
  ['desk', 'seats', 'reception', 'assistant'],
  (p, req, ok, unhandled) => {
    if (p === '/v1/admin/support/policy') {
      if (req.method() === 'POST') {
        const body = req.postDataJSON()
        if (body.revision !== policy.revision) return ok({ code: 'conflict' }, 409)
        policy = { ...body, revision: body.revision + 1 }
      }
      return ok(policy)
    }
    if (p === '/v1/admin/support/ai/options') return ok([{ id: 'active', name: '启用智能体' }])
    if (p === '/v1/admin/support/heartbeat')
      return ok({
        allowed: true,
        seat_enabled: true,
        active: true,
        settings: { mode: 'on', autoAssign: false, capacity: 4, revision: 1 },
        capabilities: allowTransfer ? ['transfer'] : [],
      })
    if (p === '/v1/admin/support/queue')
      return ok({ items: owned ? [thread] : [], total: owned ? 1 : 0, counts: { open: owned ? 1 : 0 } })
    if (p === '/v1/admin/support/first/context') return ok({ member: false, channel: 'guest', round: 1 })
    if (p === '/v1/admin/support/messages') return ok({ thread, messages: [], more: false })
    if (p === '/v1/admin/support/presence') return ok({ ok: true })
    if (p === '/v1/admin/support/targets') return ok(targets)
    if (p === '/v1/admin/support/first/transfer') {
      transfers.push(req.postDataJSON())
      if (transfers.length === 1) return ok({ code: 'conflict' }, 409)
      owned = false
      return ok({ ok: true })
    }
    return unhandled()
  },
)
const save = button('保存设置')
const fit = async () =>
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
try {
  await login('reception')
  assert.equal(await field('默认接待方式').inputValue(), 'manual')
  assert.equal(await field('接待智能体').count(), 0)
  await fit()
  await field('默认接待方式').selectOption('schedule')
  assert.equal(await field('官网访客').isVisible(), false)
  await page.getByText(/按入口单独设置/).click()
  await field('官网访客').selectOption('manual')
  await field('会员中心').selectOption('human_first')
  await field('客户端').selectOption('ai_first')
  assert.ok(await save.isDisabled())
  await field('接待智能体').selectOption('active')
  await field('人工优先开始时间').fill('21:00')
  await field('人工优先结束时间').fill('21:00')
  assert.ok(await save.isDisabled())
  await field('人工优先结束时间').fill('07:00')
  await page.getByText(/次日结束/).waitFor()
  await field('无人值班提醒（秒）').fill('181')
  assert.ok(await save.isDisabled())
  await field('无人值班提醒（秒）').fill('90')
  await field('自动分配人工会话').uncheck()
  await field('欢迎语').fill('欢迎咨询')
  await field('排队提示').fill('请稍候')
  await page.setViewportSize({ width: 390, height: 844 })
  await fit()
  await save.click()
  await page.getByText('接待设置已保存', { exact: true }).waitFor()
  assert.deepEqual(policy.channels, { guest: 'manual', member: 'human_first', client: 'ai_first' })
  assert.equal(policy.start, 1260)
  assert.equal(policy.end, 420)
  assert.equal(policy.agentId, 'active')
  assert.equal(policy.autoAssign, false)
  assert.equal(policy.queue, '请稍候')
  await field('会员中心').selectOption('')
  policy = { ...policy, revision: 2, welcome: '新的设置' }
  await save.click()
  await button('载入最新设置').click()
  assert.equal(await field('欢迎语').inputValue(), '新的设置')
  await field('会员中心').selectOption('')
  await field('客户端').selectOption('')
  await field('人工优先开始时间').fill('07:00')
  await field('AI 回复超时（秒）').fill('')
  await field('默认接待方式').selectOption('manual')
  await save.click()
  await page.waitForFunction(
    () =>
      document.querySelector('.receptionForm [type=submit]').disabled &&
      !document.querySelector('.receptionForm fieldset').disabled,
  )
  assert.deepEqual(policy.channels, { guest: 'manual' })
  assert.equal(policy.start, 1260)
  assert.equal(policy.aiTimeoutSeconds, 15)
  await page.setViewportSize({ width: 1280, height: 860 })
  await button('在线会话').click()
  await button('继续接待').click()
  await button('退回队列').waitFor()
  assert.equal(await button('转交会话').count(), 0)
  allowTransfer = true
  await button('接待设置').click()
  await button('在线会话').click()
  await button('继续接待').click()
  await button('转交会话').click()
  await page.getByText(/暂无其他在班/).waitFor()
  targets.push({ id: 'next', name: '同事', active: 0, capacity: 5, foreground: true })
  await button('刷新坐席').click()
  await field('接收坐席').selectOption('next')
  assert.equal(await field('接收坐席').locator('option[value=me]').count(), 0)
  await button('确认转交').click()
  await page.getByText(/会话归属或坐席状态已变化/).waitFor()
  assert.ok(await button('确认转交').isDisabled())
  await field('接收坐席').selectOption('next')
  await button('确认转交').click()
  await page.getByText('会话已转交给同事').waitFor()
  await page.getByRole('dialog').waitFor({ state: 'hidden' })
  await page.getByText('你暂无负责的会话').waitFor()
  assert.deepEqual(transfers, [
    { owner: 'me', target: 'next', round: 1 },
    { owner: 'me', target: 'next', round: 1 },
  ])
  assert.deepEqual(failures, [])
  console.log('Reception policy and transfers passed')
} catch (e) {
  console.error(failures, (await page.locator('body').innerText()).slice(-850))
  throw e
} finally {
  await browser.close()
}
