import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
const base = process.argv[2]
assert.match(base, /^https:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const p = await browser.newPage({
  locale: 'zh-CN',
  ignoreHTTPSErrors: true,
  viewport: { width: 1330, height: 840 },
  serviceWorkers: 'block',
})
p.setDefaultTimeout(7500)
const errors = []
p.on('pageerror', (err) => errors.push(err.message))
p.on('response', (res) => {
  if (res.status() >= 400) errors.push(new URL(res.url()).pathname + ' ' + res.status())
})
const button = (parent, name) => parent.getByRole('button', { name, exact: true })
async function visit(group, key) {
  await button(p.locator('nav'), group).click()
  await button(p.locator('.sectionBar'), key).click()
  await p.locator('.adminContent[aria-label="' + key + '"]').waitFor()
}
const capture = (name) =>
  p.screenshot({ path: '../../build/ui/admin-' + name + '.png', animations: 'disabled' })
const content = p.locator('.adminContent'),
  d = p.getByRole('dialog')
try {
  await p.route('**/*', (r) => {
    if (new URL(r.request().url()).origin === base) return r.continue()
    errors.push('unexpected external request')
    return r.abort()
  })
  await p.goto(base + '/#/console')
  await p.locator('input[name=email]').fill('journeys@example.invalid')
  await p.locator('input[name=password]').fill('Dedicated-test-only-journeys')
  await button(p, '登录').click()
  await p.locator('.adminContent[aria-label="工作概览"]').waitFor()
  await visit('内容与发布', '客户端配置')
  await button(content, 'API 地址').click()
  const publish = button(content, '发布配置')
  await publish.waitFor()
  assert.ok(await publish.isDisabled())
  await button(content, '编辑配置').click()
  await d.getByLabel('主接口').fill(base)
  await button(d, '添加备用接口').click()
  await d.getByLabel('备用接口 1').fill('https://backup.example.invalid')
  await button(d, '保存草稿').click()
  await d.waitFor({ state: 'hidden' })
  await content.getByText('待发布草稿 · 尚未生效').waitFor()
  assert.equal((await p.request.get(base + '/oss/fastcat-v2.json')).ok(), false)
  await button(content, '基础设置').click()
  await button(content, 'API 地址').click()
  await publish.click()
  await d.getByRole('checkbox').check()
  await button(d, '确认发布').click()
  await d.waitFor({ state: 'hidden' })
  const file = await (await p.request.get(base + '/oss/fastcat-v2.json')).json()
  assert.deepEqual(file.document.apis, [base, 'https://backup.example.invalid'])
  assert.equal(file.document.revision, 1)
  await button(content, '管理发布目标').click()
  await p.getByText('多云发布目标', { exact: true }).first().waitFor()
  await button(content, '编辑配置').waitFor()
  await button(content, '发布历史').click()
  await content.getByText('修订 1 ·', { exact: false }).first().waitFor()
  assert.equal(await content.getByText('旧版配置（V1）').count(), 0)
  await button(content, '基础设置').click()
  await button(content, '分流规则').click()
  await button(content, '配置分流').click()
  await d.getByLabel('发布平台').selectOption('android')
  await d.getByLabel('补充规则').fill('代理 example.com')
  await button(d, '发布第 1 版 · Android 100%').click()
  await d.waitFor({ state: 'hidden' })
  await content.getByText('第 1 版 · Android · 100%').waitFor()
  await button(content, '编辑').click()
  assert.equal(await d.getByLabel('补充规则').inputValue(), '代理 example.com')
  await d.getByLabel('默认模式').selectOption('global')
  await button(d, '发布第 2 版 · Android 100%').click()
  await button(content, '恢复此版').click()
  assert.equal(await d.getByLabel('默认模式').inputValue(), 'rule')
  await button(d, '发布第 3 版 · Android 100%').click()
  await content.getByText('第 3 版 · Android · 100%').waitFor()
  await button(content, '基础设置').click()
  await button(content, '设置客户端功能').click()
  await d.getByRole('switch', { name: '在线客服' }).uncheck()
  await d.getByLabel('官网地址').fill('https://site.example.invalid')
  const site = await browser.newPage({ ignoreHTTPSErrors: true })
  await site.goto(base + '/#/site')
  const footer = site.locator('.site-footer')
  await footer.waitFor()
  assert.equal(await footer.locator('a').count(), 0)
  await d.getByLabel('隐私政策地址').fill('https://site.example.invalid/privacy')
  await d.getByLabel('用户协议地址').fill('https://site.example.invalid/terms')
  await d.getByLabel('节点延迟显示').selectOption('icon')
  await button(d, '保存').click()
  await d.waitFor({ state: 'hidden' })
  await visit('营销推广', '邀请返佣')
  await button(content, '客户端邀请入口').click()
  await d.getByRole('switch').uncheck()
  await button(d, '保存').click()
  await d.waitFor({ state: 'hidden' })
  const flags = (await (await p.request.get(base + '/v1/public/features')).json()).client_features
  await site.reload()
  await footer.waitFor()
  for (const [name, path] of [
    ['隐私政策', 'privacy'],
    ['用户协议', 'terms'],
  ]) {
    assert.equal(
      await footer.getByRole('link', { name }).getAttribute('href'),
      'https://site.example.invalid/' + path,
    )
  }
  await site.close()
  console.log('PASS website shared legal links')
  assert.equal(flags.links.site, 'https://site.example.invalid')
  assert.equal(flags.support, false)
  assert.equal(flags.invite, false)
  assert.equal(flags.latency, 'icon')
  await visit('财务管理', '对账与退款')
  await button(content, '查看平台账单').click()
  const single = content.getByText('未提供渠道明细，未核对')
  await single.waitFor()
  assert.equal(await content.getByText('当日差异').count(), 0)
  await button(content, '退款复核').click()
  await button(content, '账单核对').click()
  await single.waitFor()
  await content.locator('textarea[name=rows]').fill('payment,trade001,order001,1900')
  await single.waitFor({ state: 'detached' })
  await button(content, '核对账单').waitFor()
  await visit('会员业务', '权限组管理')
  await button(content, '1 人').click()
  await button(p, 'pair@example.invalid').waitFor()
  assert.equal(await content.locator('tbody tr').count(), 1)
  await button(p, 'pair@example.invalid').click()
  await button(p, '套餐权益').click()
  await d.getByText('指定权限组 · 测试权限').waitFor()
  await d.getByText(/实际可用节点/).click()
  await capture('rights')
  await button(d, '订单记录').click()
  await button(p, '全部订单').click()
  for (let i = 0; i < 2; i++) {
    if (i) await p.reload()
    const emails = content.locator('td[data-title="邮箱"]')
    await emails.first().waitFor()
    assert.deepEqual(await emails.allTextContents(), ['pair@example.invalid'])
    assert.ok(!p.url().includes('pair'))
    assert.ok(!JSON.stringify(await p.evaluate(() => history.state)).includes('pair@example'))
  }
  await p.goBack()
  await button(p, '查询流水').click()
  await content.getByText(/限定用户/).waitFor()
  await p.reload()
  await content.getByText(/限定用户/).waitFor()
  await p.goBack()
  assert.equal(await button(d, '下发预览').count(), 0)
  await button(d, '订单记录').click()
  await button(p, '全部订单').click()
  await content.locator('tbody tr td:first-child button').first().click()
  await button(p, '查看本单退款').waitFor()
  await d
    .getByText(/原价未记录/)
    .first()
    .waitFor()
  await capture('order')
  await button(p, '查看本单退款').click()
  await content.getByText('proof', { exact: false }).first().waitFor()
  console.log('PASS account, authorization, exact orders, ledger, refresh, back and refund')

  await visit('财务管理', '提现审核')
  await button(content, '操作').first().click()
  await button(p, '详情').first().click()
  await d.getByText(/历史申请缺少/).waitFor()
  await button(d, '录入已付款凭证').click()
  await d.locator('[name=receipt]').fill('receipt-123')
  await d.locator('[name=note]').fill('已核实')
  await button(d, '确认登记').click()
  await d.waitFor({ state: 'hidden' })
  await content.locator('table').getByText('已打款', { exact: true }).waitFor()
  console.log('PASS approval isolated from payment')
  await visit('会员业务', '用户管理')
  await content.locator('.listFilter > button').first().click()
  await p.getByLabel('欲检索内容').fill('samplebatch-')
  await button(p, '检索').click()
  await content.locator('tbody tr').filter({ hasText: 'samplebatch-' }).first().waitFor()
  await button(p, '批量操作').click()
  await button(d, '载入全部筛选结果').click()
  await d.getByText(/已固定范围 101 人.*可操作 101 人.*已选 0 人/).waitFor()
  assert.equal(await d.getByRole('checkbox').count(), 100)
  await button(d, '全选本批').click()
  assert.equal(await d.getByRole('checkbox', { checked: true }).count(), 100)
  await button(d, '下一批').click()
  assert.equal(await d.getByRole('checkbox').count(), 1)
  assert.equal(await d.getByRole('checkbox', { checked: true }).count(), 0)
  await button(d, '全选本批').click()
  await d.locator('input[name=reason]').fill('隔离验收')
  await capture('batch')
  const submitted = p.waitForRequest(
    (req) => req.method() === 'POST' && new URL(req.url()).pathname === '/v1/admin/members/batch',
  )
  await button(d, '确认处理 1 人（最多 100 人）').click()
  const request = await submitted
  assert.equal(request.postDataJSON().members.length, 1)
  assert.ok((await request.response()).ok())
  await d
    .getByText(/已提交 1 人.*剩余 100 人/)
    .first()
    .waitFor()
  await button(d, '关闭').click({ timeout: 25000 })
  await d.waitFor({ state: 'hidden', timeout: 25000 })
  await visit('网络管理', '服务器管理')
  await button(content, '过滤器').first().click()
  await d.getByLabel('搜索服务器').fill('cancel-check')
  await button(d, '关闭过滤器').click()
  await d.waitFor({ state: 'hidden' })
  await button(content, '过滤器').first().click()
  assert.equal(await d.getByLabel('搜索服务器').inputValue(), '')
  await p.keyboard.press('Escape')
  await d.waitFor({ state: 'hidden' })
  await p.route('**/v1/admin/support/queue', (r) => {
    const items = [
      {
        id: 'mock-guest',
        member: false,
        label: '模拟访客',
        state: 'waiting',
        round: 1,
        latest: 1700000000,
        assigned: false,
      },
      {
        id: 'mock-user',
        member: true,
        label: '模拟会员',
        state: 'waiting',
        round: 1,
        latest: 1700000100,
        assigned: false,
      },
    ].filter((x) => !r.request().postDataJSON().filters.includes('member') || x.member)
    return r.fulfill({ json: { items, total: items.length, counts: { open: 2, member: 1, guest: 1 } } })
  })
  await p.route('**/support/*/claim', (r) => r.fulfill({ json: { ok: true } }))
  await p.route('**/support/mock-guest/**', (r) =>
    r.request().url().endsWith('/claim') ? r.fallback() : r.fulfill({ json: [] }),
  )
  await visit('在线客服', '在线会话')
  await button(content,'待接待').click()
  await button(content,'过滤器').first().click()
  await d.getByLabel('客户身份').selectOption('member')
  await button(d,'应用筛选').click()
  await content.getByText('模拟访客',{exact:true}).waitFor({state:'hidden'})
  await content.getByText('模拟会员', { exact: true }).waitFor()
  const claim = p.waitForRequest('**/support/*/claim')
  await button(content, '接待下一位').click()
  assert.ok((await claim).url().endsWith('/mock-user/claim'))
  assert.deepEqual(errors, [])
  console.log('PASS filtered batch 101, clear selections when switching pages, submit one account')
} finally {
  await browser.close()
}
