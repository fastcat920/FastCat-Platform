// Simulated server. No replies are sent outside this test.
import assert from 'node:assert/strict'
import { supportPage } from './support-page.mjs'

const thread = {
  id: 'member-chat',
  state: 'human',
  round: 2,
  channel: 'client',
  label: '测试会员',
  owner_id: 'me',
  owner: '客服',
  member: true,
  assigned: true,
  mine: true,
  latest: 1798290000,
  unread: 0,
  closed: false,
}
const profile = {
  member_no: 123,
  balance: 1234,
  commission: 567,
  avatar: 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIW2P4//8/AwAI/AL+KDvZAAAAAElFTkSuQmCC',
  email: 'billing.member@example.invalid',
  state: 'active',
  plan: '体验套餐',
  quota: 53687091200,
  used: 10737418240,
  remaining: 42949672960,
  expires: 1800000000,
  devices: 1,
  limit: 3,
}
const base = '/v1/admin/support/'
let filters = []
const devices = ['iOS', 'Android'].map((platform, i) => ({
  target: String(i + 1).repeat(48),
  platform,
  seen: 1798290000,
}))
let grant
const requests = []
const { page, browser, login, button, failures } = await supportPage(['desk'], (path, req, ok, fail) => {
  const p = path.slice(base.length)
  if (p === 'heartbeat' || p === 'duty')
    return ok({
      allowed: true,
      active: true,
      capabilities: ['orders', 'profile', 'diagnose'],
      settings: { mode: 'on', capacity: 2 },
    })
  if (p === 'queue') return ok({ items: [thread], total: 1, counts: { open: 1, mine: 1 } })
  if (p === 'messages')
    return ok({
      thread,
      messages: [
        {
          seq: 7,
          round: 2,
          name: '用户',
          text: '你好，请问如何切换节点？',
          at: 1798290000,
          source: 'user',
          staff: false,
        },
      ],
      more: false,
    })
  if (p === 'presence' || p === 'read') return ok(true)
  if (p === 'member-chat/assist') {
    const { action, round, scope, key, target, operation, request } = req.postDataJSON()
    if (round !== thread.round) return fail()
    if (action === 'request') {
      if (
        !key ||
        target !== devices[1].target ||
        scope !== 'repair' ||
        operation !== 'refresh_routes' ||
        grant
      )
        return fail()
      requests.push(key)
      grant = {
        id: 'demo',
        target,
        state: 'pending',
        scope,
        operation,
        name: '客服',
        title: '刷新线路列表 · 等待确认',
        explanation: '请用户在设备上确认。',
        expires: 1798290300,
      }
    } else if (action === 'cancel') {
      if (!grant || request !== grant.id) return fail()
      grant = null
    } else if (action !== 'state') return fail()
    return ok({ now: 1798290000, devices, scopes: ['basic', 'deep', 'repair'], grants: grant ? [grant] : [] })
  }
  if (p === 'member-chat/context')
    return ok({
      channel: 'client',
      round: 2,
      member: true,
      environment: { kind: 'web', os: 'macOS', version: 'Safari 18.2' },
      profile,
      orders: [
        {
          number: '001123',
          plan: '体验套餐',
          kind: 'renew',
          state: 'paid',
          payable: 1999,
          created: 1797900000,
        },
      ],
    })
  if (p === 'member-chat/history')
    return ok({
      rounds: [{ round: 1, started: 14, ended: 88, count: 2 }],
      round: 1,
      messages: [{ seq: 6, at: 14, text: '历史咨询内容', source: 'human' }],
      more: false,
    })
  if (p === 'ai/retrieve') return ok([{ name: '接入指南', body: '请检查网络', chunk: 1, document: 'd1' }])
  if (p === 'reply-categories') return ok(['连接问题'])
  if (p === 'snippets') {
    filters = req.postDataJSON().conditions
    return ok({ items: [], total: 0 })
  }
  return fail()
})
try {
  await page.setViewportSize({ width: 1480, height: 900 })
  await login('desk')
  await page.getByText('测试会员', { exact: true }).first().click()
  await page.getByText('billing.member@example.invalid').waitFor()
  await page.getByText(/12\.34/).waitFor()
  await page.getByText(/5\.67/).waitFor()
  await page.getByText('Safari 18.2').waitFor()
  await page.getByText('macOS', { exact: true }).waitFor()
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', {
      value: {
        writeText: async (s) => {
          window.copiedEmail = s
        },
      },
    })
  })
  await page.getByRole('button', { name: '复制邮箱' }).click()
  assert.equal(await page.evaluate(() => window.copiedEmail), profile.email)
  await page.locator('.deskIdentity img').evaluate((img) => img.decode())
  await page.getByText(/尾号 001123.*19.99/).waitFor()
  const ys = await page
    .locator('.deskFactTabs button')
    .evaluateAll((nodes) => nodes.map((n) => n.getBoundingClientRect().top))
  assert.equal(new Set(ys).size, 1)
  if (process.env.FCP_DESK_PREVIEW) await page.screenshot({ path: process.env.FCP_DESK_PREVIEW })
  const assist = page.getByRole('dialog', { name: '远程协助' })
  await page.locator('.deskContextPane').getByRole('button', { name: '远程协助' }).click()
  const choose = assist.getByRole('combobox')
  await choose.waitFor()
  assert.equal(await choose.inputValue(), '')
  const refresh = assist
    .locator('.assistRow')
    .filter({ hasText: '刷新线路列表' })
    .getByRole('button', { name: '请求授权' })
  assert.ok(await refresh.isDisabled())
  await choose.selectOption(devices[1].target)
  await refresh.click()
  await assist.getByText(/222222.*等待确认/).waitFor()
  assert.equal(await assist.locator('button:enabled').filter({ hasText: '请求授权' }).count(), 0)
  await assist.getByRole('button', { name: '停止协助' }).click()
  await assist.getByText(/222222.*等待确认/).waitFor({ state: 'hidden' })
  assert.equal(requests.length, 1)
  assert.equal(grant, null)
  await page.keyboard.press('Escape')
  await assist.waitFor({ state: 'hidden' })
  await button('历史').click()
  await page.getByText('历史咨询内容').waitFor()
  await button('知识').click()
  const input = page.locator('.deskChat textarea')
  await input.fill('已有内容')
  await page.getByLabel('检索知识库').fill('网络')
  await button('检索').click()
  await button('追加到草稿').click()
  assert.equal(await input.inputValue(), '已有内容\n请检查网络')
  await button('插入回复').click()
  await page.getByLabel('快捷回复分类').selectOption({ label: '连接问题' })
  await page.getByText('没有匹配的内容').waitFor()
  assert.ok(filters.some((f) => f.field === 'category' && f.value === '连接问题'))
  assert.deepEqual(failures, [])
  console.log('Desk member context, history, knowledge insertion and category search passed')
} finally {
  await browser.close()
}
