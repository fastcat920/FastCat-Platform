import assert from 'node:assert/strict'
import { confirmDiscard } from './confirm-discard.mjs'
import { randomBytes } from 'node:crypto'
import { readFile, mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'

const root = process.env.FCP_LAB_DIR
if (!root) throw Error('Use tools/test-web.sh to create a local disposable lab')
const operators = JSON.parse(await readFile(join(root, 'operators.json'), 'utf8'))
const { web } = JSON.parse(await readFile(join(root, 'test.json'), 'utf8'))
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const email = randomBytes(8).toString('hex') + '@example.invalid'
const secret = randomBytes(18).toString('hex')
const errors = []
const directory = join(root, '..', 'ui')
await mkdir(directory, { recursive: true })
const browser = await chromium.launch({
  channel: process.env.FCP_BROWSER || 'chrome',
  headless: true,
})
let phase = 'init'
const screenshot = async (p, id) => {
  await p.screenshot({ path: join(directory, 'web-' + id + '.png'), animations: 'disabled' })
  assert.ok(
    await p.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
    'horizontal overflow ' + id,
  )
}
function button(p, name) {
  return p.getByRole('button', { name, exact: true })
}
function text(p, what) {
  return p.getByText(what, { exact: true }).first().waitFor()
}
async function stepThrough(p, scope) {
  const items = p.locator('.recordGrid [data-record]:enabled')
  await items.nth(1).waitFor()
  const second = await items.nth(1).getAttribute('data-record')
  const modal = p.getByRole('dialog')
  // Drawer navigation is synchronous, but each selected member loads its own
  // entitlements. Verify both records before switching or capturing the panel.
  const ready = async () => {
    if (scope === 'members') {
      await modal
        .locator('.detailMetrics')
        .getByText('剩余流量', { exact: true })
        .waitFor({ timeout: 30000 })
    }
  }
  for (const width of [1230, 390]) {
    await p.setViewportSize({ width, height: 850 })
    await items.first().click()
    await ready()
    await button(modal, '下一条').click()
    await modal.locator('.recordStep').getByText('2 /').waitFor()
    await ready()
    await screenshot(p, scope + '-detail-' + width)
    await p.keyboard.press('Escape')
    await modal.waitFor({ state: 'hidden' })
    await p.waitForFunction((x) => document.activeElement?.dataset.record === x, second)
  }
  await p.setViewportSize({ width: 1230, height: 850 })
}
async function navigate(p, name) {
  const tree = [
    ['工作台', '工作概览'],
    ['会员业务', '套餐管理', '用户管理', '订单记录', '权限组管理'],
    ['财务管理', '支付方式', '对账与退款'],
    ['营销推广', '优惠券'],
    ['网络管理', '节点管理', '服务器管理'],
    [
      '云资源',
      '云账号',
      '云主机',
      '对象存储',
      '云解析',
      '流量调度',
      'CF 解析',
      '证书监控',
      '自定义文件分发',
    ],
    ['消息通知', '通知规则', '通知渠道', '消息模板', '发送记录'],
    ['在线客服', '在线会话'],
    ['系统设置', '操作审计'],
    ['内容与发布', '公告', '文档', '客户端配置'],
  ]
  const [group] = tree.find((row) => row.includes(name))
  if (p.viewportSize().width <= 700) {
    await button(p, '全部分区').click()
    await button(p.getByRole('dialog'), group).click()
  } else await button(p.locator('nav'), group).click()
  await button(p.locator('.sectionBar'), name).click()
  await p.locator('.adminContent[aria-label="' + name + '"]').waitFor()
}
async function create(mode = false, width = 1230, theme = 'light') {
  const tab = await browser.newPage({
    viewport: { width, height: 850 },
    colorScheme: theme,
    locale: 'zh-CN',
  })
  tab.setDefaultTimeout(8000)
  // Report the phase when a resource failed. Never include query strings or record IDs.
  tab.on('response', (response) => {
    if (response.status() < 400) return
    const path = new URL(response.url()).pathname
    const area = path.match(/^\/v1\/(?:admin|user|public|account|client)(?:\/[a-z-]+)?(?=\/|$)/)?.[0]
    console.warn('HTTP', phase, response.status(), area || response.request().resourceType())
  })
  tab.on('pageerror', (e) => errors.push(phase + ' ' + e.name))
  tab.on('console', (line) => {
    if (line.type() !== 'error') return
    const status = line.text().match(/server responded with a status of (\d{3})/)
    errors.push(phase + ' ' + (status ? 'HTTP ' + status[1] : line.text().slice(0, 50)))
  })
  await tab.route('**/*', (route) => {
    if (new URL(route.request().url()).origin !== web) {
      errors.push('outgoing request')
      return route.abort()
    }
    return route.continue()
  })
  const response = await tab.goto(web + (mode ? '/#/console' : '/#/login'))
  assert.ok(response.headers()['content-security-policy'].includes("frame-ancestors 'none'"))
  await tab.locator('input[name=password]').waitFor()
  return tab
}
try {
  const user = await create(false, 390)
  await screenshot(user, 'mobile-access')
  phase = 'guest'
  await button(user, '访客咨询').click()
  await user.getByLabel('消息', { exact: true }).fill('手机流量什么时候重置')
  await button(user, '发送').click()
  await text(user, '手机流量什么时候重置')
  await screenshot(user, 'guest')
  await button(user, '关闭').click()
  phase = 'registration'
  await button(user, '注册账号').click()
  await user.locator('[name=email]').fill(email)
  await user.locator('[name=password]').fill(secret)
  await button(user, '注册并登录').click()
  await text(user, '选择你的套餐')
  phase = 'console'
  const staff = await create(true)
  await staff.locator('[name=email]').fill('manager@example.invalid')
  await staff.locator('[name=password]').fill(operators.manager)
  await button(staff, '登录').click()
  await text(staff, '完成订单金额')
  const baseline = Math.round(
    100 * Number((await staff.locator('.statCell strong').first().innerText()).slice(1)),
  )
  await screenshot(staff, 'console')
  phase = 'single recipient'
  await navigate(staff, '用户管理')
  await staff.locator('.listFilter > button').first().click()
  await staff.getByLabel('欲检索内容').fill(email)
  await button(staff, '检索').click()
  const memberRow = staff.locator('.recordGrid tbody tr').filter({ hasText: email })
  await button(memberRow, '操作').click()
  await button(memberRow, '调整余额').click()
  const adjustment = staff.getByRole('dialog')
  await adjustment.getByLabel('金额（元）').fill('1.25')
  await adjustment.getByLabel('操作原因').fill('预览测试')
  await adjustment.getByLabel('已核对用户及变更内容').check()
  assert.ok(await button(adjustment, '确认调整余额').isEnabled())
  staff.once('dialog', async (dialog) => {
    assert.match(dialog.message(), /未保存的修改/)
    await dialog.accept()
  })
  await button(adjustment, '关闭').click()
  await adjustment.waitFor({ state: 'hidden' })
  await button(memberRow, '操作').click()
  await button(staff, '发放优惠券').click()
  assert.equal(await staff.getByLabel('收件邮箱').inputValue(), email)
  await staff.getByLabel('券名').fill('开通优惠')
  await staff.locator('[name=value]').fill('10')
  await button(staff, '预估人数').click()
  const single = staff.getByRole('dialog')
  await text(single, '1 人')
  await single.getByLabel('确认向以上范围发放').check()
  await button(single, '确认发放').click()
  await text(staff, '已发放 1 张优惠券')
  phase = 'coupons'
  await button(user, '刷新').click()
  await button(user, '商店').click()
  await user
    .locator('[aria-label="优惠券"][aria-description="1 张可用"] .memberUnread')
    .filter({ hasText: /^1$/ })
    .waitFor()
  await button(user, '优惠券').click()
  await button(user, '去使用').click()
  await text(user, '¥17.10')
  phase = 'cycle'
  await user.getByRole('button', { name: /^年付/ }).click()
  await text(user, '¥143.64')
  const price = user.locator('.memberConfirmation details.priceBreakdown')
  await price.locator('summary').filter({ hasText: '已优惠 ¥15.96' }).click()
  await text(price, '−¥15.96')
  await screenshot(user, 'mobile-checkout')
  phase = 'submit'
  await button(user, '提交订单').click()
  await button(user, '模拟支付').click()
  await user.getByText('已完成', { exact: true }).filter({ visible: true }).first().waitFor()
  await user.locator('button.viewOrder').first().click()
  await text(user, '订单详情')
  assert.equal(await user.locator('.memberShell aside').isVisible(), false)
  await user.goBack()
  await user.locator('button.viewOrder').first().waitFor()
  await user.goBack()
  await button(user, '返回商店').click()
  await button(user, '首页').click()
  await text(user, '飞跃计划')
  await text(user, '已支付 · ¥143.64')
  await screenshot(user, 'mobile-home')
  phase = 'desktop'
  await user.setViewportSize({ width: 1280, height: 880 })
  await user.emulateMedia({ colorScheme: 'dark' })
  await screenshot(user, 'dark-home')
  await button(user, '商店').click()
  await button(user, '优惠券').click()
  await text(user, '已使用')
  assert.equal(await button(user, '去使用').count(), 0)
  await button(user, '我的').click()
  await user.getByRole('button', { name: /^设备管理/ }).click()
  await text(user, '暂无设备记录')
  phase = 'wallet'
  await button(user, '我的').click()
  await user.getByRole('button', { name: /^钱包余额/ }).click()
  await button(user, '充值').click()
  await user.locator('[name=amount]').fill('12.34')
  await button(user.getByRole('dialog'), '充值').click()
  await button(user, '提交订单').click()
  await button(user, '模拟支付').click()
  phase = 'top-up confirmation'
  await user.getByRole('dialog').waitFor({ state: 'hidden' })
  await text(user, '订单已更新')
  await button(user, '我的').click()
  await user.getByRole('button', { name: /^钱包余额/ }).click()
  phase = 'balance'
  await text(user, '¥12.34')
  await button(user, '收支明细').click()
  await user.locator('.line', { hasText: '充值' }).filter({ hasText: '¥12.34' }).waitFor()
  await navigate(staff, '工作概览')
  phase = 'receipts'
  await staff.locator('.statCell strong').first().waitFor()
  assert.equal(
    await staff.locator('.statCell strong').first().innerText(),
    '¥' + ((baseline + 14364 + 1234) / 100).toFixed(2),
  )
  await staff.locator('.statCell').first().click()
  await staff.locator('.recordGrid tbody tr').nth(1).waitFor()
  await staff.locator('.listFilter > button').first().click()
  assert.equal(await staff.getByLabel('字段名').first().inputValue(), 'state')
  assert.equal(await staff.getByLabel('欲检索内容').first().inputValue(), 'paid')
  assert.equal(await staff.getByLabel('字段名').last().inputValue(), 'paid')
  await staff.keyboard.press('Escape')
  await stepThrough(staff, 'orders')
  phase = 'settlement and targeted marketing'
  await navigate(staff, '对账与退款')
  await button(staff, '查看平台账单').click()
  await text(staff, '平台账单')
  await text(staff, '未提供渠道明细，未核对')
  await screenshot(staff, 'reconcile')
  await navigate(staff, '优惠券')
  await button(staff, '直接发放').click()
  await staff.getByLabel('收件邮箱').fill(email + '\n' + email)
  await staff.getByLabel('券名').fill('定向试用')
  phase = 'recipient count'
  await button(staff, '预估人数').click()
  const couponPreview = staff.getByRole('dialog')
  await text(couponPreview, '1 人')
  assert.ok(await button(couponPreview, '确认发放').isDisabled())
  await couponPreview.getByLabel('确认向以上范围发放').check()
  phase = 'batch issue'
  await button(couponPreview, '确认发放').click()
  await couponPreview.waitFor({ state: 'hidden' })
  await button(staff, '发放批次').click()
  await staff
    .locator('.booking')
    .filter({ hasText: '定向试用' })
    .filter({ hasText: '发放 1 张' })
    .waitFor()
  await screenshot(staff, 'campaign')
  await staff.keyboard.press('Escape')
  await couponPreview.waitFor({ state: 'hidden' })
  await navigate(staff, '对账与退款')
  await button(staff, '退款复核').click()
  await text(staff, '未收到退款回执')
  phase = 'library'
  await navigate(staff, '文档')
  await staff.getByRole('button', { name: '分类管理', exact: true }).click()
  await staff.getByRole('button', { name: '新建分类', exact: true }).click()
  await staff.locator('dialog input[name=name]').fill('客户端')
  await staff.getByRole('button', { name: '保存分类', exact: true }).click()
  await staff.getByRole('dialog', { name: '新建分类' }).waitFor({ state: 'hidden' })
  await staff.locator('.guideCategory').filter({ hasText: '客户端' }).first().waitFor()
  await staff.keyboard.press('Escape')
  await staff.getByRole('dialog').waitFor({ state: 'hidden' })
  await button(staff, '新建文档').click()
  await staff.locator('dialog select').first().selectOption({ label: '客户端' })
  await staff.getByLabel('标题', { exact: true }).fill('流量重置时间')
  await staff.locator('.guideSource').fill('请在首页查看下一次流量重置的日期。')

  await button(staff, '保存内容').click()
  await staff.locator('tr:has(.docTitle)').filter({ hasText: '流量重置时间' }).waitFor()
  const visibility = staff.getByRole('switch', { name: '流量重置时间 显示' })
  assert.equal(await visibility.isChecked(), false)
  await visibility.click()
  await staff.locator('tr:has(.docTitle) input[role=switch]:checked').first().waitFor()

  await navigate(staff, '公告')
  await button(staff, '新建公告').click()
  await staff.getByLabel('标题', { exact: true }).fill('公告分类测试')
  await staff.getByLabel('正文', { exact: true }).fill('仅供公告列表测试')
  await button(staff, '保存草稿').click()
  await button(staff, '公告分类测试').waitFor()
  assert.equal(await staff.getByText('流量重置时间', { exact: true }).count(), 0)
  await navigate(staff, '文档')
  await staff.locator('tr:has(.docTitle)').filter({ hasText: '流量重置时间' }).waitFor()
  assert.equal(await staff.locator('summary').filter({ hasText: '公告分类测试' }).count(), 0)
  await button(user, '我的').click()
  await button(user, '使用文档').click()
  await user.locator('.guideLink').filter({ hasText: '流量重置时间' }).click()
  await text(user, '请在首页查看下一次流量重置的日期。')
  phase = 'support'
  const seat = await create(true)
  await seat.locator('[name=email]').fill('support@example.invalid')
  await seat.locator('[name=password]').fill(operators.support)
  await button(seat, '登录').click()
  await navigate(seat, '在线会话')
  await text(seat, '接待队列')
  assert.equal(await seat.locator('nav button').count(), 4)
  await button(seat, '待接待').click()
  await button(seat, '预览会话').first().click()
  await button(seat, '接单').click()
  await text(seat, '手机流量什么时候重置')
  assert.equal(await button(seat, '查看诊断').isDisabled(), true)
  const original = seat.locator('.chatEntry').filter({ hasText: '手机流量什么时候重置' }).first()
  await original.hover()
  await button(original, '引用').click()
  await seat.locator('.replyPreview').waitFor()
  assert.equal(await seat.locator('textarea').inputValue(), '')
  await button(seat, '取消引用').click()
  await original.hover()
  await button(original, '引用').click()
  await button(seat, '推荐回复').click()
  await seat.getByRole('button', { name: /流量重置时间/ }).click()
  assert.equal(await seat.locator('textarea').inputValue(), '请在首页查看下一次流量重置的日期。')
  await button(seat, '返回接待队列').click()
  await button(seat, '我负责').click()
  await button(seat, '继续接待').click()
  await seat.locator('textarea').waitFor()
  assert.equal(await seat.locator('textarea').inputValue(), '请在首页查看下一次流量重置的日期。')
  await button(seat, '发送').click()
  await user.setViewportSize({ width: 390, height: 850 })
  await button(user, '返回使用文档').click()
  await button(user, '返回我的').click()
  await button(user, '首页').click()
  await user.getByRole('button', { name: /^在线客服/ }).click()
  await text(user, '请在首页查看下一次流量重置的日期。')
  await user.locator('.chatLine .quoteStrip').filter({ hasText: '手机流量什么时候重置' }).click()
  assert.equal(await seat.getByText(/工单/).count(), 0)
  assert.equal(await user.getByText(/工单/).count(), 0)
  phase = 'consent'
  assert.equal(await button(user, '授权客服诊断').count(), 0)
  const requestText = '为排查问题，请在会话中授权客服诊断。授权 5 分钟，可随时撤销。'
  await seat.locator('.deskChat textarea').fill(requestText)
  await button(seat, '发送').click()
  await text(user, requestText)
  assert.equal(await button(user, '允许查看 5 分钟').count(), 0)
  await button(user, '允许查看 5 分钟').click()
  await button(seat, '查看诊断').click()
  await seat.locator('.summaryInfo').filter({ hasText: '飞跃计划' }).waitFor()
  await screenshot(seat, 'desk')
  await screenshot(user, 'chat')
  const diagnosis = seat.getByRole('dialog', { name: 'VPN 排查' })
  const advice = await diagnosis
    .locator('strong')
    .filter({ hasText: '建议回复' })
    .locator('+ p')
    .innerText()
  assert.ok(advice.length > 0)
  await button(diagnosis, '填入回复草稿').click()
  assert.equal(await seat.locator('.deskChat textarea').inputValue(), advice)
  await seat.locator('.deskChat textarea').fill('')
  await button(seat, '查看诊断').click()
  await diagnosis.waitFor()
  await button(user, '撤销诊断授权').click()
  await seat.locator('.summaryInfo').waitFor({ state: 'hidden' })
  assert.equal(await button(seat, '查看诊断').isDisabled(), true)
  await button(seat, '结束会话').click()
  await text(user, '会话已结束，发送新消息可重新咨询')
  assert.equal(await button(user, '提交评价').count(), 0)
  assert.equal(await button(user, '5 分').count(), 0)
  await navigate(staff, '操作审计')
  await staff.locator('.listFilter > button').first().click()
  await staff.getByLabel('字段名').selectOption('action')
  await staff.getByLabel('欲检索内容').fill('diagnose')
  await button(staff, '检索').click()
  const auditRow = staff.locator('.recordGrid tbody tr').filter({ hasText: '撤回客服诊断授权' }).first()
  await auditRow.waitFor()
  assert.equal(await button(auditRow, '操作').count(), 0)
  await button(auditRow, '详情').click()
  const auditDrawer = staff.getByRole('dialog', { name: '审计详情' })
  await auditDrawer.getByText('revoke diagnose', { exact: true }).waitFor()
  await button(auditDrawer, '关闭').click()
  await auditDrawer.waitFor({ state: 'hidden' })
  phase = 'cloud navigation and retired bookmarks'
  const form = staff.getByRole('dialog')
  const activeCloud = staff.locator(
    '.adminContent[aria-label="云账号"] .cloudResources #app[aria-busy="false"]',
  )
  const requests = []
  const trackLegacy = (req) => {
    if (/^\/v1\/admin\/cloud(?:\/|$)/.test(new URL(req.url()).pathname)) requests.push(req.url())
  }
  staff.on('request', trackLegacy)
  await navigate(staff, '云账号')
  await activeCloud.waitFor()
  await button(activeCloud, '添加云账号').first().waitFor()
  await screenshot(staff, 'cloud-accounts')
  await staff.setViewportSize({ width: 380, height: 850 })
  await button(staff, '全部分区').waitFor()
  await staff.locator('.sectionBar [aria-current=page]').filter({ hasText: '云账号' }).waitFor()
  await screenshot(staff, 'cloud-accounts-narrow')
  await staff.setViewportSize({ width: 1230, height: 850 })
  // Leaving before the config editor has loaded must not block navigation.
  let release
  const hold = new Promise((resolve) => {
    release = resolve
  })
  await staff.route(
    '**/v1/admin/cloud-desk/overview',
    async (route) => {
      await hold
      await route.continue()
    },
    { times: 1 },
  )
  await navigate(staff, '自定义文件分发')
  try {
    await staff.locator('.cloudResources #app[aria-busy="true"]').waitFor()
    await button(staff.locator('.sectionBar'), '云账号').click()
    await staff.locator('.adminContent[aria-label="云账号"]').waitFor()
  } finally {
    release()
  }
  await activeCloud.waitFor()
  for (const old of ['domains', 'costs', '资源台账', '成本统计', '域名与证书']) {
    await staff.goto(web + '/#/console/' + encodeURIComponent(old) + '?id=old-resource')
    await staff.waitForURL(web + '/#/console/cloud')
    await activeCloud.waitFor()
    assert.equal(await staff.locator('.sectionBar button').count(), 8)
    assert.equal(await staff.locator('.sectionBar [aria-current=page]').innerText(), '云账号')
  }
  staff.off('request', trackLegacy)
  assert.deepEqual(requests, [])
  phase = 'release preview and signed promotion'
  await navigate(staff, '客户端配置')
  await button(staff, '发布历史').click()
  await staff.getByText('旧版配置（V1）', { exact: true }).click()
  await text(staff, '修订 1 生效中')
  await button(staff, '发布配置').click()
  await form.locator('input[type=file]').setInputFiles(join(root, 'candidate.json'))
  await button(staff, '验证并预览').click()
  await button(staff, '确认发布').waitFor()
  await screenshot(staff, 'promotion')
  await button(staff, '确认发布').click()
  await text(staff, '修订 2 生效中')
  const file = await staff.evaluate(async () => {
    const r = await fetch('/oss/fastcat.json')
    return r.text()
  })
  assert.equal(file, await readFile(join(root, 'candidate.json'), 'utf8'))
  await screenshot(staff, 'release')
  phase = 'machines'
  await navigate(staff, '服务器管理')
  await button(staff, '添加服务器').click()
  await staff.getByLabel('服务器名称').fill('新加坡 01')
  await staff.getByLabel('公网 IP 或域名').fill('sg.example.invalid')
  await screenshot(staff, 'machine-invite')
  await button(staff.getByRole('dialog'), '添加').click()
  await button(staff, '生成安装命令').waitFor()
  await staff.keyboard.press('Escape')
  const pendingHost = staff.locator('tbody tr').filter({ hasText: 'sg.example.invalid' })
  await pendingHost.getByText('待安装').waitFor()
  await button(pendingHost, '操作').click()
  await button(staff, '编辑').click()
  await staff.getByLabel('服务器名称').fill('新加坡 02')
  await button(staff.getByRole('dialog'), '保存').click()
  await pendingHost.getByText('新加坡 02').waitFor()
  assert.equal(await button(staff, '一键安装').count(), 0)
  await button(staff, '添加服务器').click()
  await staff.getByText(/继续安装已添加的服务器/).click()
  await staff
    .getByRole('dialog')
    .getByText(/新加坡 02/)
    .click()
  await button(staff, '生成安装命令').waitFor()
  await staff.keyboard.press('Escape')
  await button(pendingHost, '操作').click()
  await button(staff, '删除').click()
  await button(staff, '确认删除').click()
  await pendingHost.waitFor({ state: 'hidden' })
  await staff.setViewportSize({ width: 390, height: 844 })
  await staff.getByRole('heading', { name: '服务器管理', exact: true }).waitFor()
  await screenshot(staff, 'machines-mobile')
  await staff.setViewportSize({ width: 1230, height: 850 })
  phase = 'managed monitoring and overview shortcut'
  const dialog = staff.getByRole('dialog')
  assert.equal(await button(staff, '线路状态').count(), 0)
  await navigate(staff, '工作概览')
  await button(staff.locator('.adminContent'), '节点管理').click()
  assert.equal(
    await button(staff.locator('.sectionBar'), '节点管理').getAttribute('aria-current'),
    'page',
  )
  assert.equal(await staff.locator('nav [aria-current=page]').innerText(), '网络管理')
  await button(staff, '节点统计').click()
  const metrics = staff.getByRole('group', { name: '全平台会话与流量' })
  await metrics.getByText('有效设备会话').waitFor()
  for (const label of ['有效设备会话', '有效线路授权', '24 小时传输', '24 小时计费']) {
    await metrics.getByText(label, { exact: true }).waitFor()
  }
  await button(dialog, '关闭').click()
  await screenshot(staff, 'network')
  await staff.setViewportSize({ width: 380, height: 850 })
  await staff.emulateMedia({ colorScheme: 'dark' })
  await screenshot(staff, 'network-small')
  await button(staff, '服务器管理').click()
  // An open pre-upgrade tab must land in monitoring instead of a stale menu.
  await staff.evaluate(() => {
    const state = history.state
    history.replaceState(
      { ...state, fastcat: { ...state.fastcat, menu: '线路状态', servers: 'hosts' } },
      '',
      '#/console',
    )
  })
  await staff.reload()
  await button(staff, '更多').click()
  await button(staff, '节点统计').waitFor()
  await staff.keyboard.press('Escape')
  assert.equal(
    await button(staff.locator('.sectionBar'), '节点管理').getAttribute('aria-current'),
    'page',
  )
  await button(staff, '节点管理').click()
  await navigate(staff, '工作概览')
  await button(staff, '全部分区').click()
  await button(staff.getByRole('dialog'), '网络管理').click()
  await button(staff, '新建节点').waitFor()
  assert.equal(
    await button(staff.locator('.sectionBar'), '节点管理').getAttribute('aria-current'),
    'page',
  )
  await staff.setViewportSize({ width: 1230, height: 850 })
  await staff.emulateMedia({ colorScheme: 'light' })
  phase = 'management tables'
  for (const [menu, id] of [
    ['订单记录', 'orders'],
    ['套餐管理', 'plans'],
    ['支付方式', 'payments'],
    ['用户管理', 'users'],
  ]) {
    await navigate(staff, menu)
    const table = staff.locator('.recordGrid')
    if (id === 'payments') {
      await button(staff, '添加支付方式').waitFor()
      if (await button(staff, '添加支付方式').isDisabled()) {
        await text(staff, '当前服务已配置其他收银台。切换前请先停用该服务的收款配置。')
        let order = ['0', '1']
        await staff.route('**/v1/admin/epay/sort', async (route) => {
          const { before, after } = route.request().postDataJSON()
          assert.deepEqual(before, order)
          assert.deepEqual(after, [...order].reverse())
          order = after
          await route.fulfill({ json: { ok: true } })
        })
        await staff.route('**/v1/admin/epay', async (route) => {
          const response = await route.fetch()
          const methods = ['支付宝', '微信支付'].map((name, i) => ({
            channel: String(i),
            name,
            type: i ? 'wxpay' : 'alipay',
            pid: String(100 + i),
            revision: i + 1,
            enabled: !i,
            url: 'https://pay.example.invalid',
            origin: 'https://board.example.invalid',
          }))
          await route.fulfill({
            response,
            json: { external: false, methods: order.map((i) => methods[Number(i)]) },
          })
        })
        await button(staff.locator('.card'), '刷新').click()
        const grips = table.locator('.guideGrip')
        await grips.first().waitFor()
        assert.equal(await button(staff, '支付方式排序').count(), 0)
        await grips.first().dragTo(grips.last())
        await table.locator('tbody tr').first().getByText('微信支付', { exact: true }).first().waitFor()
        await grips.first().press('ArrowDown')
        await table.locator('tbody tr').first().getByText('支付宝', { exact: true }).first().waitFor()
        assert.deepEqual(order, ['0', '1'])
      }
      assert.equal(await staff.getByText('默认渠道').count(), 0)
      await button(staff, '添加支付方式').click()
      await dialog.getByLabel('显示名称').waitFor()
      await button(dialog, '关闭').click()
    }
    await table.locator('tbody tr').first().waitFor()
    if (id === 'plans') {
      await table.getByText('用户数', { exact: true }).waitFor()
      assert.ok(
        await table.evaluate((grid) => grid.scrollWidth <= grid.clientWidth + 1),
        'plan columns fit at desktop width',
      )
      await button(staff, '订单设置').click()
      await dialog.getByLabel('允许有效期内更换套餐').waitFor()
      await screenshot(staff, 'policy')
      await dialog.getByLabel('允许有效期内更换套餐').uncheck()
      assert.equal(await dialog.getByLabel('折抵剩余套餐价值').isDisabled(), true)
      await dialog.getByLabel('允许有效期内更换套餐').check()
      await button(dialog, '保存设置').click()
      await dialog.waitFor({ state: 'hidden' })
    }
    if (id === 'users') await stepThrough(staff, 'members')
    await screenshot(staff, 'admin-' + id)
    await staff.setViewportSize({ width: 360, height: 800 })
    await staff.emulateMedia({ colorScheme: 'dark' })
    await screenshot(staff, 'admin-' + id + '-small')
    await staff.setViewportSize({ width: 1230, height: 850 })
    await staff.emulateMedia({ colorScheme: 'light' })
    if (id === 'orders') {
      const number = table.locator('.orderNumber').first()
      assert.match(await number.getAttribute('title'), /^\d{25}$/)
      await number.click()
      await dialog.getByText(await number.getAttribute('title'), { exact: true }).waitFor()
      await button(dialog, '关闭').click()
      assert.equal(await button(table, '详情').count(), 0)
    } else if (id !== 'users') {
      if (id === 'payments') await button(table, '编辑').first().click()
      else await table.locator('[data-record]').first().click()
      if (id === 'plans') {
        await staff.getByRole('dialog', { name: '编辑套餐' }).waitFor()
        await dialog.getByText('周期定价').waitFor()
      }
      await button(dialog, '关闭').click()
    }
  }
  phase = 'member review'
  await navigate(staff, '用户管理')
  await staff.locator('.listFilter > button').first().click()
  await staff.getByLabel('欲检索内容').fill(email)
  await button(staff, '检索').click()
  await button(staff.locator('.recordGrid tbody tr').filter({ hasText: email }), '操作').click()
  await staff
    .locator('.recordGrid tbody tr')
    .filter({ hasText: email })
    .getByRole('button', { name: '停用账户' })
    .click()
  await button(dialog, '确认停用账户').waitFor()
  await button(dialog, '关闭').click()
  await button(staff.locator('.recordGrid tbody tr').filter({ hasText: email }), email).click()
  await button(dialog, '设备管理').click()
  await dialog.locator('.detailMetrics').getByText('剩余流量').waitFor({ timeout: 30000 })
  await button(dialog, '流量记录').click()
  await dialog.getByText(/近 30 天/).waitFor()
  await button(dialog, '订单记录').click()
  await dialog.getByText(/近期订单（/).waitFor()
  await screenshot(staff, 'member-review')
  await button(dialog, '关闭').click()
  phase = 'access group and unified plan editor'
  await navigate(staff, '权限组管理')
  await button(staff, '新增权限组').click()
  await dialog.getByLabel('权限组名称').fill('套餐测试组')
  assert.equal(await dialog.locator('input[type=checkbox]').count(), 0)
  await button(dialog, '保存').click()
  await dialog.waitFor({ state: 'hidden' })
  await navigate(staff, '套餐管理')
  await button(staff, '新建套餐').click()
  assert.equal(await dialog.getByLabel('套餐编号').inputValue(), '保存后自动分配')
  await dialog.getByLabel('套餐名称').fill('临时套餐')
  await dialog.locator('[name=quota]').fill('20')
  await dialog.locator('[name=count]').fill('2')
  await button(dialog, '保存').click()
  const disposable = staff.locator('.recordGrid tbody tr').filter({ hasText: '临时套餐' })
  await button(disposable, '删除').click()
  await staff.getByRole('dialog', { name: '删除套餐' }).waitFor()
  await button(dialog, '确认删除').click()
  await disposable.waitFor({ state: 'detached' })
  await button(staff, '新建套餐').click()
  assert.ok(!(await dialog.getByLabel('套餐编号').isEditable()))
  await dialog.getByLabel(/套餐测试组/).check()
  await dialog.locator('[name=period1]').fill('30')
  await dialog.getByLabel('套餐等级').fill('2')
  await dialog.getByLabel('套餐名称').fill('轻量计划')
  await dialog.locator('[name=quota]').fill('40')
  await dialog.locator('[name=count]').fill('3')
  await button(dialog, '保存').click()
  const saver = staff.locator('.recordGrid tbody tr').filter({ hasText: '轻量计划' })
  await saver.getByTitle('查看节点授权').click()
  await dialog.locator('.lineChecks input:enabled').first().check()
  await button(dialog, '核对授权').click()
  await button(staff, '确认保存').click()
  await text(staff, '线路授权已保存')
  await button(dialog, '关闭').click()
  assert.match(await saver.locator('td').first().innerText(), /^[1-9]\d*$/)
  assert.equal(await saver.locator('td').first().getAttribute('data-title'), 'ID')
  assert.deepEqual(await saver.locator('td[data-title="操作"] button').allTextContents(), [
    '编辑',
    '删除',
  ])
  assert.equal(await button(saver, '价格试算').count(), 0)
  assert.equal(await button(saver, '详情').count(), 0)
  assert.ok(await button(saver, '删除').isEnabled())
  await button(saver, '编辑').click()
  assert.equal(await dialog.locator('[name=period1]').inputValue(), '30')
  assert.ok(await dialog.getByLabel(/套餐测试组/).isChecked())
  assert.equal(await dialog.getByLabel('套餐名称').inputValue(), '轻量计划')
  assert.equal(await dialog.getByLabel('套餐等级').inputValue(), '2')
  const sync = dialog.locator('[name=syncExisting]')
  await dialog.getByLabel(/强制更新到用户/).waitFor()
  assert.equal(await dialog.getByText(/同一设备在同一落地/).count(), 0)
  assert.equal(await sync.isChecked(), false)
  await dialog.locator('[name=bandwidth]').fill('75')
  await dialog.getByText(/带宽 不限速 → 75 Mbps/).waitFor()
  await sync.check()
  await dialog.getByText(/之前保留的旧值也会更新/).waitFor()
  await sync.uncheck()
  phase = 'plan change and wallet credit'
  assert.equal(await dialog.locator('[name=visible],[name=renewable]').count(), 0)
  await confirmDiscard(staff, () => button(dialog, '关闭').click())
  await dialog.waitFor({ state: 'hidden' })
  const sale = saver.getByRole('switch', { name: '轻量计划 销售状态' })
  const renew = saver.getByRole('switch', { name: '轻量计划 允许续费' })
  assert.equal(await sale.isChecked(), false)
  assert.equal(await renew.isChecked(), false)
  await sale.click()
  await saver.locator('[role=switch]:checked').waitFor()
  assert.equal(await renew.isChecked(), false)
  await renew.click()
  await saver.locator('[role=switch]:checked').nth(1).waitFor()
  assert.ok(await button(saver, '删除').isDisabled())
  await button(saver, '轻量计划').click()
  assert.equal(await dialog.locator('[name=bandwidth]').inputValue(), '0')
  await dialog.getByLabel(/强制更新到用户/).waitFor()
  assert.equal(await dialog.getByText(/同一设备在同一落地/).count(), 0)
  assert.equal(await sync.isChecked(), false)
  await button(dialog, '保存').click()
  await dialog.waitFor({ state: 'hidden' })
  await saver.locator('[role=switch]:checked').nth(1).waitFor()
  phase = 'compact plan editor'
  await staff.setViewportSize({ width: 375, height: 812 })
  await staff.locator('.recordGrid.byRow').waitFor()
  assert.deepEqual(await saver.locator('td[data-title="操作"] button').allTextContents(), [
    '编辑',
    '删除',
  ])
  await button(saver, '轻量计划').click()
  assert.equal(await dialog.getByLabel('套餐名称').inputValue(), '轻量计划')
  await button(dialog, '关闭').click()
  await dialog.waitFor({ state: 'hidden' })
  await staff.setViewportSize({ width: 1230, height: 850 })
  phase = 'change checkout'
  await button(user, '返回首页').click()
  await button(user, '刷新').click()
  await button(user, '商店').click()
  await button(user.locator('.card').filter({ hasText: '轻量计划' }), '立即购买').click()
  const checkout = user.locator('.memberConfirmation')
  await checkout.locator('select').selectOption('-')
  await text(checkout, '变更')
  await text(checkout, '−¥30.00')
  await text(checkout, '完成后退回钱包 · ¥113.64')
  await checkout.locator('.changeSummary summary').click()
  await screenshot(user, 'plan-change')
  await button(checkout, '提交订单').click()
  await checkout.waitFor({ state: 'hidden' })
  await text(user, '订单已更新')
  await button(user, '返回商店').click()
  await button(user, '我的').click()
  await user.getByRole('button', { name: /^钱包余额/ }).click()
  phase = 'wallet credit'
  await text(user, '¥125.98')
  phase = 'change order record'
  await navigate(staff, '订单记录')
  await staff.locator('.listFilter > button').first().click()
  await staff.getByLabel('字段名').selectOption('action')
  await staff.getByLabel('欲检索内容').selectOption('change')
  // The same order is also present before filtering. Wait for the new
  // result rather than reading the old row as the drawer closes.
  const filtered = staff.waitForResponse(
    (response) =>
      response.url().endsWith('/v1/admin/orders/search') &&
      response.request().postDataJSON()?.conditions?.[0]?.value === 'change',
  )
  await button(staff, '检索').click()
  assert.ok((await filtered).ok())
  const row = staff.locator('.recordGrid tbody tr').filter({ hasText: '轻量计划' })
  await row.getByText('变更', { exact: true }).waitFor()
  await row
    .locator('strong')
    .filter({ hasText: /^¥0\.00$/ })
    .waitFor()
  assert.deepEqual(
    await row.locator('td[data-title="订单金额"], td[data-title="实际收款"]').allTextContents(),
    ['¥0.00', '¥0.00'],
  )
  const receipt = await row.locator('.orderNumber').getAttribute('title')
  assert.match(receipt, /^\d{25}$/)
  await staff.locator('.listFilter > button').first().click()
  await button(staff, '添加条件').click()
  await staff.getByLabel('欲检索内容').last().fill(receipt.slice(-8))
  await button(staff, '检索').click()
  await row.locator('.orderNumber').click()
  await button(dialog, '费用明细').click()
  await text(dialog, '已退回钱包 · ¥113.64')
  await screenshot(staff, 'change-record')
  await staff.mouse.click(55, 185)
  await dialog.waitFor({ state: 'hidden' })
  assert.equal(await row.locator('.orderNumber').getAttribute('title'), receipt)
  await staff.locator('.listFilter > button').first().click()
  assert.equal(await staff.getByLabel('欲检索内容').last().inputValue(), receipt.slice(-8))
  assert.equal(await staff.getByLabel('欲检索内容').first().inputValue(), 'change')
  await staff.mouse.click(55, 185)
  await dialog.waitFor({ state: 'hidden' })
  await button(user, '返回我的').click()
  await button(user, '首页').click()
  await user.locator('.memberPlan').waitFor()
  assert.equal(
    await user
      .locator('.memberPlan')
      .getByRole('button', { name: /续费套餐|开启新周期/ })
      .count(),
    0,
  )
  await button(user, '商店').click()
  await button(user, '续费套餐').click()
  await text(checkout, '续费')
  await button(user, '返回商店').click()
  phase = 'reload and server-side logout'
  for (const p of [user, staff, seat]) {
    const member = p === user
    const name = member ? 'fcp.member.v1' : 'fcp.staff.v1'
    // Unread counts arrive separately from the active navigation label.
    const active = p.locator('nav [aria-current=page]')
    const pageName = (await active.getAttribute('aria-label')) || (await active.innerText())
    assert.ok(
      await p.evaluate(async (name) => {
        if (localStorage.length || document.cookie || sessionStorage.length !== 1) return false
        const value = sessionStorage.getItem(name)
        const item = JSON.parse(value)
        if (
          !item.id.startsWith(name + '.') ||
          Object.keys(item).sort().join(',') !== 'body,id,iv' ||
          /[a-f0-9]{48}/.test(value)
        )
          return false
        const db = await new Promise((resolve, reject) => {
          const open = indexedDB.open('fastcat-web-auth')
          open.onsuccess = () => resolve(open.result)
          open.onerror = () => reject(open.error)
        })
        try {
          const keys = await new Promise((resolve, reject) => {
            const req = db.transaction('keys').objectStore('keys').get(item.id)
            req.onsuccess = () => resolve(req.result)
            req.onerror = () => reject(req.error)
          })
          return (
            keys.expires > Date.now() &&
            keys.identity.privateKey.extractable === false &&
            keys.seal.extractable === false &&
            !keys.token
          )
        } finally {
          db.close()
        }
      }, name),
    )
    const identity = p.waitForResponse(web + (member ? '/v1/account' : '/v1/admin/me'))
    await p.reload()
    assert.equal((await identity).status(), 200)
    if (!member) await button(p, '退出登录').waitFor()
    await active.and(button(p, pageName)).waitFor()
    assert.equal((await active.getAttribute('aria-label')) || (await active.innerText()), pageName)
    if (p === seat) assert.equal(await p.locator('nav button').count(), 4)
    let logoutRenewals = 0
    p.on('request', (request) => {
      if (request.url() === web + '/v1/admin/session/renew') logoutRenewals++
    })
    const done = p.waitForResponse(web + (member ? '/v1/auth/logout' : '/v1/admin/logout'))
    if (member) {
      await button(p, '我的').click()
      await button(p, '账号信息').click()
      await button(p.locator('.accountExit'), '退出登录').click()
      await button(p.getByRole('dialog'), '退出登录').click()
    } else await button(p, '退出登录').click()
    assert.equal((await done).status(), 200)
    await button(p, '登录').waitFor()
    assert.equal(logoutRenewals, 0, 'logout triggered a concurrent session renewal')
    assert.ok(await p.evaluate(() => !localStorage.length && !sessionStorage.length && !document.cookie))
    await p.reload()
    await button(p, '登录').waitFor()
  }
  phase = 'account recovery'
  async function readCode(purpose, to) {
    for (let i = 0; i < 80; i++) {
      const raw = await readFile(join(root, 'mail.json'), 'utf8').catch(() => '')
      if (raw) {
        const entry = JSON.parse(raw)
        if (entry.purpose === purpose && entry.recipient === to) return entry.code
      }
      await new Promise((resolve) => setTimeout(resolve, 80))
    }
    throw Error('missing local verification')
  }
  const recovery = user.getByRole('dialog')
  const changed = randomBytes(18).toString('hex')
  await button(user, '忘记密码').click()
  await recovery.getByLabel('登录邮箱').fill(email)
  await button(recovery, '发送验证码').click()
  await recovery.getByLabel('六位验证码').fill(await readCode('reset', email))
  await recovery.getByLabel('新密码').fill(changed)
  await button(recovery, '重置密码').click()
  await recovery.waitFor({ state: 'hidden' })
  await user.locator('[name=email]').fill(email)
  await user.locator('[name=password]').fill(changed)
  await button(user, '登录').click()
  await button(user, '我的').click()
  await button(user, '账号信息').click()
  phase = 'avatar'
  await user.getByRole('button', { name: /更换头像/ }).click()
  const buffer = await user.locator('dialog header').screenshot({ type: 'png' })
  await user.getByLabel('选择照片').setInputFiles({ name: 'sample.png', mimeType: 'image/png', buffer })
  await button(recovery, '保存头像').click()
  await user.getByAltText('账户头像').waitFor()
  phase = 'verify new address'
  const moved = 'moved-' + email
  await user.getByRole('button', { name: /修改邮箱/ }).click()
  await recovery.getByLabel('新邮箱').fill(moved)
  await recovery.getByLabel('当前密码').fill(changed)
  await button(recovery, '发送验证码').click()
  await recovery.getByLabel('六位验证码').fill(await readCode('email', moved))
  await button(recovery, '确认修改邮箱').click()
  await button(user, '登录').waitFor()
  assert.deepEqual(errors, [])
  console.log(
    'PASS Chrome web enrollment without VPN slot, one recipient, coupon, annual order, top up, ledger, admin, mobile, dark, guest, role queue, suggestions, consent + revocation, audit, cloud, publication, managed monitoring, restored navigation, member review, password recovery, avatar, address change, session restore and signed logout',
  )
} catch (e) {
  console.error(
    'FAILED',
    phase,
    e.name,
    e.stack?.split('\n').find((x) => x.includes('web.mjs:')),
    e.message
      .split('\n')[0]
      .replace(/[a-f0-9]{24,}/g, '[opaque]')
      .slice(0, 120),
    errors,
  )
  throw new Error('Web acceptance failed at ' + phase)
} finally {
  await browser.close()
}
