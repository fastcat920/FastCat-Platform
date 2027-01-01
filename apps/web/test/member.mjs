// End-to-end in the private experience fixture only. No email, download or real payment.
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { randomBytes } from 'node:crypto'
import { join } from 'node:path'
import { chromium } from 'playwright-core'

const root = process.env.FCP_LAB_DIR
if (!root) throw Error('Run tools/test-web.sh')
const { web, email, password } = JSON.parse(await readFile(join(root, 'test.json'), 'utf8'))
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const errors = []
async function page(width = 1320) {
  const p = await browser.newPage({
    viewport: { width, height: 900 },
    locale: 'zh-CN',
    permissions: ['clipboard-write', 'clipboard-read'],
  })
  p.setDefaultTimeout(7500)
  p.on('pageerror', (e) => errors.push(e.name))
  p.on('response', (r) => {
    if (r.status() >= 400) errors.push(new URL(r.url()).pathname + ' ' + r.status())
  })
  await p.route('**/*', (r) => {
    if (new URL(r.request().url()).origin === web) return r.continue()
    errors.push('external request')
    return r.abort()
  })
  return p
}
const button = (p, name) => p.getByRole('button', { name, exact: true })
const text = (p, name) => p.getByText(name, { exact: true }).first().waitFor()
// Match native logical sizes at both densities. Content can increase the height.
async function checkHeight(p, selector, token, desktop, phone) {
  const el = p.locator(selector).first()
  await el.waitFor()
  const { expected, minimum, actual, touch } = await el.evaluate((element, token) => {
    const style = getComputedStyle(element)
    return {
      expected: parseFloat(style.getPropertyValue('--fc-' + token)),
      minimum: parseFloat(style.minHeight),
      actual: element.getBoundingClientRect().height,
      touch: matchMedia('(max-width: 700px), (pointer: coarse)').matches,
    }
  }, token)
  assert.equal(expected, touch ? phone : desktop, selector + ' token')
  assert.equal(minimum, expected, selector + ' minimum')
  assert.ok(actual >= expected, selector + ' rendered height')
}
// Exercise an actual card at both sides of the wrapping thresholds. The
// detached copy is synchronous and leaves React state and the fixture untouched.
async function checkPlanWidths(p, selector) {
  const widths = await p
    .locator(selector)
    .first()
    .evaluate((grid) => {
      const copy = grid.cloneNode(false)
      copy.style.position = 'absolute'
      copy.style.visibility = 'hidden'
      grid.after(copy)
      try {
        return [280, 304, 460, 619, 620, 790, 936, 1024].map((space) => {
          copy.style.width = space + 'px'
          copy.replaceChildren(
            ...Array.from({ length: 4 }, () => grid.firstElementChild.cloneNode(true)),
          )
          const rects = Array.from(copy.children, (child) => child.getBoundingClientRect())
          const columns = rects.filter((r) => Math.abs(r.top - rects[0].top) < 1).length
          const card = rects[0].width
          copy.replaceChildren(grid.firstElementChild.cloneNode(true))
          const single = copy.firstElementChild.getBoundingClientRect().width
          return { space, columns, card, single }
        })
      } finally {
        copy.remove()
      }
    })
  for (const { space, columns, card, single } of widths) {
    assert.equal(columns, Math.max(1, Math.floor((space + 12) / 316)), selector + ' at ' + space)
    assert.ok(card >= Math.min(space, 304) && card <= 420, selector + ' width ' + card)
    assert.equal(single, Math.min(space, 420))
  }
}
// Exercise the browser setting separately from zoom. Page zoom must still work.
async function checkClientType(p, selector, label) {
  const session = await p.context().newCDPSession(p)
  const initial = p.viewportSize()
  try {
    for (const [standard, expected] of [
      [16, 15],
      [18, 16.875],
      [32, 18.75],
    ]) {
      await session.send('Page.setFontSizes', { fontSizes: { standard } })
      const size = await p.evaluate(() =>
        parseFloat(getComputedStyle(document.documentElement).fontSize),
      )
      assert.ok(Math.abs(size - expected) < 0.01, label + ' size ' + size + ' at ' + standard)
    }
    await checkPlanWidths(p, selector)
    for (const width of [390, 320]) {
      await p.setViewportSize({ width, height: 830 })
      await shot(p, label + '-xl-' + width)
    }
  } finally {
    await session.send('Page.setFontSizes', { fontSizes: { standard: 16 } })
    await session.detach()
    await p.setViewportSize(initial)
  }
}
async function shot(p, label) {
  await p.screenshot({
    path: join(root, '..', 'ui', 'member-' + label + '.png'),
    animations: 'disabled',
  })
  assert.ok(
    await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    'overflow ' + label,
  )
}
try {
  const legal = await page(320)
  await legal.route('**/v1/public/features', async (route) => {
    const response = await route.fetch()
    const data = await response.json()
    data.client_features = {
      ...data.client_features,
      links: { privacy: 'https://example.invalid/privacy', terms: 'https://example.invalid/terms' },
    }
    await route.fulfill({ response, json: data })
  })
  await legal.goto(web + '/#/login')
  const agree = legal.locator('input[name=agree]')
  await agree.waitFor()
  assert.equal(await agree.isChecked(), false)
  assert.equal(await agree.evaluate((node) => node.validity.valueMissing), true)
  await agree.check()
  assert.equal(await agree.evaluate((node) => node.checkValidity()), true)
  for (const label of ['隐私政策', '服务条款']) {
    const link = legal.getByRole('link', { name: label })
    assert.equal(await link.count(), 1)
    assert.equal(await link.evaluate((el) => el.getClientRects().length), 1)
  }
  await shot(legal, 'login-policy')
  await legal.close()
  const owner = await page()
  await owner.goto(web)
  await text(owner, '飞跃计划')
  await text(owner, '¥19.00')
  assert.equal(await owner.getByText('¥17.10').count(), 0)
  await shot(owner, 'site')
  for (const width of [390, 320, 768, 1100]) {
    await owner.setViewportSize({ width, height: 840 })
    await shot(owner, 'site-' + width)
    await checkHeight(owner, '.site-login', 'action', 44, 52)
    await checkHeight(owner, '.site-cta :is(.primary, .fastDownload)', 'action', 44, 52)
  }
  await owner.setViewportSize({ width: 390, height: 840 })
  await owner.emulateMedia({ colorScheme: 'dark' })
  await button(owner, '展开导航').click()
  await button(owner, '客户端下载').click()
  for (const os of ['macOS', 'Windows', 'Linux', 'Apple TV', 'iOS', 'Android']) {
    await button(owner, os).click()
    await text(owner, os + ' 安装指南')
  }
  await shot(owner, 'download')
  await owner.emulateMedia({ colorScheme: 'light' })
  await owner.setViewportSize({ width: 1320, height: 900 })
  await button(owner, '套餐').click()
  await shot(owner, 'price')
  await checkPlanWidths(owner, '.product-grid')
  await checkClientType(owner, '.product-grid', 'public-plans')
  const planMetrics = (card) =>
    card
      .getByRole('list', { name: '套餐权益' })
      .locator('li')
      .evaluateAll((items) => items.map((item) => [item.title, item.textContent]))
  const limits = await planMetrics(owner.locator('article').filter({ hasText: '飞跃计划' }).first())
  assert.deepEqual(
    limits.map(([title]) => title),
    ['套餐流量', '单设备带宽', '设备数量'],
  )
  await owner
    .locator('article')
    .filter({ hasText: '飞跃计划' })
    .getByRole('link', { name: '登录查看优惠' })
    .click()
  await shot(owner, 'login')
  await checkHeight(owner, '.memberLogin .signin button.primary', 'action', 44, 52)
  await owner.locator('[name=email]').fill(email)
  await owner.locator('[name=password]').fill(password)
  await button(owner, '登录').click()
  await text(owner, '¥17.10')
  await text(owner, '已含券优惠')
  await shot(owner, 'quote')
  await checkPlanWidths(owner, '.member-products')
  await checkHeight(owner, '.member-products .planFeatures li', 'feature', 68, 68)
  await checkHeight(owner, '.member-products .primary.full', 'action', 44, 52)
  const featureEnd = await owner
    .locator('.planFeatures')
    .first()
    .evaluate((el) => el.getBoundingClientRect().bottom)
  assert.ok(
    await button(owner, '立即购买')
      .first()
      .evaluate((el, y) => el.getBoundingClientRect().top >= y, featureEnd),
  )
  const chosen = owner.locator('.member-products .card').first()
  await text(chosen, '飞跃计划')
  assert.deepEqual(await planMetrics(chosen), limits)
  await button(chosen, '立即购买').click()
  const preview = owner.locator('.memberConfirmation')
  const firstMonth = preview.locator('.periods [aria-pressed="true"]')
  await firstMonth.locator('.periodPrice').getByText('¥17.10').waitFor()
  assert.equal(await firstMonth.locator('.periodBody del').innerText(), '¥19.00')
  assert.equal(await firstMonth.locator('.periodPrice .periodOffer').innerText(), '−10%')
  await preview.locator('details.priceBreakdown:not([open])').waitFor()
  await text(preview, '应付金额')
  await preview.locator('.priceBreakdown summary').click()
  await text(preview, '套餐原价')
  assert.equal(await owner.getByRole('dialog').count(),0)
  await button(owner,'返回商店').click()
  // Exercise native sharing without opening a system sheet or sending anything.
  await owner.evaluate(() => {
    Object.defineProperty(navigator, 'share', {
      configurable: true,
      value: async ({ url }) => {
        window.testInvite = url
        throw new DOMException('Cancelled', 'AbortError')
      },
    })
  })
  await button(owner, '邀请').click()
  await button(owner, '复制邀请码').click()
  await text(owner.locator('.toast.memberFeedback'), '邀请码已复制')
  await button(owner, '复制邀请码').click()
  const status = owner.locator('.toast.memberFeedback')
  await text(status, '邀请码已复制')
  assert.equal(await status.count(), 1)
  const copiedCode = await owner.evaluate(() => navigator.clipboard.readText())
  assert.ok(copiedCode && !(await status.innerText()).includes(copiedCode))
  await button(owner, '分享邀请链接').click()
  assert.equal(await owner.evaluate(() => navigator.clipboard.readText()), copiedCode)
  await owner.evaluate(() => Object.defineProperty(navigator, 'share', { value: undefined }))
  await button(owner, '邀请记录').click()
  await text(owner, '暂无邀请记录')
  assert.equal(await status.count(), 0)
  await button(owner, '返回邀请').click()
  await button(owner, '复制邀请链接').click()
  await text(owner.locator('.toast.memberFeedback'), '邀请链接已复制')
  const link = await owner.evaluate(() => navigator.clipboard.readText())
  assert.equal(link, await owner.evaluate(() => window.testInvite))
  assert.ok(link.endsWith(copiedCode))
  assert.equal(new URL(link).origin, web)
  assert.match(new URL(link).hash, /^#\/register\?invite=[a-zA-Z0-9]{8}$/)
  // A denied clipboard must never look like a successful copy.
  await owner.evaluate(() => Object.defineProperty(navigator.clipboard, 'writeText', {
    configurable: true,
    value: () => Promise.reject(new DOMException('denied', 'NotAllowedError')),
  }))
  await button(owner, '复制邀请码').click()
  await text(owner.locator('.toast.memberFeedback[role=alert]'), '复制失败')
  assert.equal(await owner.getByLabel('请手动复制').inputValue(), copiedCode)
  assert.equal(await status.count(), 1)
  await owner.evaluate(() => { delete navigator.clipboard.writeText })
  const member = await page(390)
  // Never update a real OS badge or send a message for this check.
  await member.addInitScript(() => {
    window.iconCount = null
    Object.defineProperties(navigator, {
      setAppBadge: {
        value: async (count) => {
          window.iconCount = count
        },
      },
      clearAppBadge: {
        value: async () => {
          window.iconCount = 0
        },
      },
    })
  })
  await member.goto(link)
  const invite = await member.locator('[name=invite]').inputValue()
  await shot(member, 'register')
  assert.ok(invite && link.endsWith(invite))
  const who = 'qa' + randomBytes(5).toString('hex') + 'ab@example.invalid'
  await member.locator('[name=email]').fill(who)
  await member.locator('[name=password]').fill(randomBytes(16).toString('hex'))
  await button(member, '注册并登录').click()
  await text(member, '选择你的套餐')
  assert.deepEqual(await member.locator('aside nav button').allTextContents(), [
    '首页',
    '商店',
    '邀请',
    '我的',
  ])
  await button(owner, '邀请记录').click()
  await button(owner, '刷新').click()
  await text(owner, '待首购')
  const item = owner.locator('.invite-line').first()
  assert.ok((await item.innerText()).includes('qa***ab@example.invalid'))
  assert.ok((await item.locator('small').textContent()).length >= 8)
  await button(member, '商店').click()
  await member.locator('.member-products > .card').first().waitFor()
  await checkClientType(member, '.member-products', 'member-plans')
  await button(member.locator('.card').filter({ hasText: '飞跃计划' }), '立即购买').click()
  const sheet = member.locator('.memberConfirmation')
  await button(sheet, '提交订单').waitFor()
  assert.equal(await sheet.locator('.periods button[aria-pressed=true] .periodRadio svg').count(), 1)
  assert.ok(
    await button(sheet, '提交订单').evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight),
  )
  await shot(member, 'checkout')
  await checkHeight(member, '.memberCheckout .periods button', 'detail', 62, 66)
  await checkHeight(member, '.checkoutSubmit button', 'action', 44, 52)
  await member.setViewportSize({ width: 320, height: 580 })
  const buyButton = button(sheet, '提交订单')
  await sheet.locator('.priceBreakdown summary').click()
  const anchor = await buyButton.evaluate((el) => el.getBoundingClientRect().bottom)
  await sheet.locator('.periods').scrollIntoViewIfNeeded()
  await shot(member, 'checkout-compact')
  await checkHeight(member, '.memberCheckout .periods button', 'detail', 62, 66)
  await checkHeight(member, '.checkoutSubmit button', 'action', 44, 52)
  assert.ok(
    anchor <= 580 &&
      Math.abs(anchor - (await buyButton.evaluate((el) => el.getBoundingClientRect().bottom))) < 2,
  )
  await member.setViewportSize({ width: 390, height: 840 })
  let creates = 0
  const track = (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === '/v1/orders') creates++
  }
  member.on('request', track)
  await button(member, '提交订单').click()
  await button(member, '模拟支付').waitFor()
  await member.goBack()
  await member.locator('.member-products').waitFor()
  await member.goForward()
  await member.getByRole('heading', { name: '订单详情' }).waitFor()
  await button(member, '模拟支付').waitFor()
  assert.equal(creates, 1)
  member.off('request', track)
  await shot(member,'order-detail')
  await button(member, '模拟支付').click()
  await member.getByText('已完成',{exact:true}).filter({visible:true}).first().waitFor()
  await button(member, '返回商店').click()
  await button(owner, '刷新').click()
  await text(item, '有效邀请')
  await button(owner, '返回邀请').click()
  await button(owner, '刷新').click()
  await button(owner, '有效邀请').click()
  await owner.locator('.invite-tip').waitFor()
  await shot(owner, 'referrals')
  await owner.setViewportSize({ width: 390, height: 840 })
  await shot(owner, 'referrals-mobile')
  await button(owner, '划转到钱包').click()
  const transfer = owner.getByRole('dialog')
  await transfer.locator('input[name=amount]').fill('1')
  await button(transfer, '划转到钱包').click()
  await text(transfer, '¥1.00')
  await transfer.locator('input[name=amount]').fill('1.10')
  assert.equal(await button(transfer, '确认划转').count(), 0)
  await button(transfer, '划转到钱包').click()
  await text(transfer, '¥1.10')
  await button(transfer, '确认划转').click()
  await owner.locator('.toast.memberFeedback').waitFor()
  assert.ok(
    await owner
      .locator('.toast.memberFeedback')
      .evaluate((el) => el.getBoundingClientRect().top > innerHeight / 2),
  )
  await transfer.waitFor({ state: 'hidden' })
  await button(owner, '我的').click()
  await shot(owner, 'profile-mobile')
  await checkHeight(owner, '.memberServices button.line', 'menu', 48, 54)
  const notice = owner.locator('.toast.memberFeedback')
  if (await notice.isVisible())
    assert.ok(
      await notice.evaluate(
        (el) =>
          el.getBoundingClientRect().bottom <=
          document.querySelector('.memberShell aside').getBoundingClientRect().top,
      ),
    )
  await owner.getByRole('button', { name: /^钱包余额/ }).click()
  assert.equal(await button(owner, '兑换礼品卡').count(), 0)
  assert.equal(await button(owner, '礼品卡记录').count(), 0)
  await text(owner, '¥1.10')
  await button(member, '邀请').click()
  await button(member, '邀请记录').click()
  await text(member, '暂无邀请记录')
  await button(member, '返回邀请').click()
  await button(member, '首页').click()
  const meter = member.getByRole('progressbar', { name: '已用流量' })
  await meter.waitFor()
  const usage = await meter.evaluate((el) => [el.value, el.max])
  assert.equal(usage[0], 0)
  assert.ok(usage[1] > 0)
  await shot(member, 'home-mobile')
  await button(member, '流量明细').click()
  await member.getByText(/暂无流量记录|仅显示近一个月的流量明细/).waitFor()
  await button(member, '返回首页').click()
  await button(member, '我的').click()
  assert.deepEqual(await meter.evaluate((el) => [el.value, el.max]), usage)
  await member.route('**/v1/public/articles/web', async (route) => {
    const guide = {
      kind: 'guide',
      category: '使用教程',
      title: '设置指南',
      updated: 1701000000,
      body: '<h2>使用步骤</h2><p>先选择节点</p>',
    }
    await route.fulfill({
      json: [
        { ...guide, id: '12' },
        { ...guide, id: '11', title: '故障排查' },
        { ...guide, id: '8', category: '', title: '账号与设备' },
      ],
    })
  })
  await button(member, '使用文档').click()
  const titles = member.locator('.guideDirectory .guideLink strong')
  await titles.first().waitFor()
  assert.deepEqual(await titles.allTextContents(), ['设置指南', '故障排查', '账号与设备'])
  assert.equal(await member.locator('.guideEntries').count(),2)
  assert.match(await member.locator('.guideLink small').first().innerText(),/更新：2023-11-/)
  await shot(member,'directory-mobile')
  await titles.first().click()
  await text(member, '先选择节点')
  assert.equal(await member.locator('.toast.memberFeedback').count(), 0)
  await shot(member, 'documents-mobile')
  assert.equal(await member.locator('.memberShell aside').isVisible(),false)
  await member.goBack()
  await titles.first().waitFor()
  assert.deepEqual(await titles.allTextContents(), ['设置指南', '故障排查', '账号与设备'])
  await button(member, '返回我的').click()
  await member.route('**/v1/account/traffic',r=>r.fulfill({json:{
    used:40,quota:100,days:Array.from({length:13},(_,i)=>({
      day:'2026-06-'+String(i+1).padStart(2,'0'),up:1024,down:2048,billed:4096
    }))
  }}))
  await button(member, '流量明细').click()
  const days=member.locator('.fcDay')
  await days.first().waitFor()
  assert.match(await days.first().innerText(),/2026-06-13/)
  assert.deepEqual(await days.first().locator('b').allTextContents(),['1.00 KB','2.00 KB','3.00 KB'])
  await days.last().scrollIntoViewIfNeeded()
  await text(member,'仅显示近一个月的流量明细')
  assert.equal(await days.count(),13)
  await days.first().scrollIntoViewIfNeeded()
  await shot(member, 'traffic')
  await button(member,'返回我的').click()
  await button(member, '首页').click()
  await member.getByRole('button', { name: /^查看消息/ }).click()
  const inbox = member.locator('.memberInbox')
  for (
    let i = 0;
    i < 12 && !(await inbox.locator('.inboxMessage').filter({ hasText: '订单支付成功' }).count());
    i++
  ) {
    await button(member, '返回首页').click()
    await member.waitForTimeout(350)
    await member.getByRole('button', { name: /^查看消息/ }).click()
  }
  await inbox.locator('.inboxMessage').filter({ hasText: '订单支付成功' }).first().waitFor()
  assert.equal(await member.locator('aside').isVisible(),false)
  await button(member,'返回首页').click()
  const homeBadge = member.locator('nav button').nth(0).locator('.memberUnread')
  const profileBadge = member.locator('nav button').nth(3).locator('.memberUnread')
  assert.equal(await profileBadge.count(), 0)
  await homeBadge.waitFor()
  assert.equal(
    await homeBadge.textContent(),
    await member.locator('button:has(.lucide-bell) .memberUnread').first().textContent(),
  )
  const titleBadge = member.locator('button:has(.lucide-bell) .memberUnread').first()
  const color = (locator) => locator.evaluate((el) => getComputedStyle(el).backgroundColor)
  const originalSize = member.viewportSize()
  for (const width of [390, 1280]) {
    await member.setViewportSize({ width, height: 840 })
    assert.equal(await color(titleBadge), 'rgb(69, 102, 174)')
    assert.equal(await color(homeBadge), 'rgb(204, 31, 54)')
    await button(member,'查看消息').click()
    await inbox.waitFor()
    assert.equal(await member.locator('aside').isVisible(),width>700)
    assert.equal(await color(inbox.locator('.memberUnreadDot').first()), 'rgb(204, 31, 54)')
    await button(member,'返回首页').click()
    await button(member,'查看消息').waitFor()
  }
  await member.setViewportSize(originalSize)
  const homeBefore = Number(await homeBadge.textContent())
  assert.ok(homeBefore > 0)
  await member.waitForFunction((n) => window.iconCount === n, homeBefore)
  const support = '**/v1/support/status'
  await member.route(support, (route) => route.fulfill({ json: { unread: 3 } }))
  const updateSupport = async (total) => {
    await member.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
    await member.waitForFunction((n) => window.iconCount === n, total)
    assert.equal(Number(await homeBadge.textContent()), total)
  }
  await updateSupport(homeBefore + 3)
  const chatBadge = member.locator('button:has(.lucide-headset) .memberUnread').first()
  assert.equal(await color(chatBadge), 'rgb(69, 102, 174)')
  assert.equal(await chatBadge.textContent(), '3')
  assert.equal(Number(await titleBadge.textContent()), homeBefore)
  await member.unroute(support)
  await updateSupport(homeBefore)
  assert.equal(await member.locator('nav button:not(:first-child) .memberUnread').count(), 0)
  await button(member,'查看消息').click()
  await shot(member, 'inbox')
  const messages = button(inbox, '消息')
  await messages.click()
  await inbox.locator('.inboxMessage').filter({ hasText: '订单支付成功' }).first().click()
  await member.getByText('已完成',{exact:true}).filter({visible:true}).first().waitFor()
  await member.waitForFunction(
    (n) =>
      Number(
        document.querySelectorAll('nav button')[0]?.querySelector('.memberUnread')?.textContent || 0,
      ) ===
      n - 1,
    homeBefore,
  )
  assert.equal(Number((await homeBadge.allTextContents())[0] || 0), homeBefore - 1)
  await member.waitForFunction((n) => window.iconCount === n, homeBefore - 1)
  console.log(
    'PASS user font limits, plan widths, root vs shortcut badges, and installed app unread totals',
  )
  const openOrder = member.locator('button.viewOrder').first()
  await shot(member,'order-rows')
  await openOrder.click()
  await member.getByRole('heading', { name: '订单详情' }).waitFor()
  await member.goBack()
  await openOrder.waitFor()
  await button(member, '返回消息中心').click()
  await messages.waitFor()
  assert.equal(await messages.getAttribute('aria-pressed'), 'true', 'return to the filtered inbox')
  await member.goForward()
  await member.getByText('已完成',{exact:true}).filter({visible:true}).first().waitFor()
  await member.goBack()
  await messages.waitFor()
  assert.equal(await messages.getAttribute('aria-pressed'), 'true', 'browser back restores filter')
  await button(member, '返回首页').click()
  await button(member, '查看消息').click()
  assert.equal(await button(inbox, '全部').getAttribute('aria-pressed'), 'true', 'fresh inbox')
  await button(member, '返回首页').click()
  console.log('PASS filtered inbox, nested order detail, browser history and fresh entry')
  await button(member, '我的').click()
  await member.setViewportSize({ width: 1320, height: 860 })
  await shot(member, 'profile')
  await checkHeight(member, '.memberServices button.line', 'menu', 48, 54)
  await button(member, '账号信息').click()
  for (const width of [1320, 320]) {
    await member.setViewportSize({ width, height: 800 })
    await checkHeight(member, '.accountExit button', 'action', 44, 52)
    const actions = await member.locator('.accountExit button').evaluateAll((buttons) =>
      buttons.map((button) => {
        const { height, left, right, top, bottom } = button.getBoundingClientRect()
        return { height, left, right, top, bottom, shadow: getComputedStyle(button).boxShadow }
      }),
    )
    const [logout, close] = actions
    assert.equal(actions.length, 2)
    assert.equal(logout.height, close.height)
    assert.equal(logout.shadow, 'none')
    assert.equal(close.shadow, 'none')
    assert.ok(close.left - logout.right >= 12 || close.top - logout.bottom >= 12)
    await shot(member, 'account-' + width)
  }
  await member.setViewportSize({ width: 1320, height: 860 })
  await button(member, '返回我的').click()
  await button(member, '工具设置').click()
  await button(member, '深色').click()
  assert.equal(
    await member.evaluate(() => getComputedStyle(document.documentElement).colorScheme),
    'dark',
  )
  await member.reload()
  await button(member, '深色').waitFor()
  assert.equal(await button(member, '深色').getAttribute('aria-pressed'), 'true')
  await button(member, '关于').click()
  await button(member, '使用文档').click()
  await button(member, '返回关于').click()
  await button(member, '返回工具设置').click()
  await member.setViewportSize({ width: 320, height: 680 })
  await shot(member, 'tools-dark')
  await checkHeight(member, '.themePicker button', 'medium', 36, 40)
  await button(member, '跟随系统').click()
  await member.setViewportSize({ width: 390, height: 840 })
  await button(member, '通知偏好').click()
  await text(member, '外部提醒')
  await member.getByLabel('Telegram', { exact: true }).uncheck()
  await member.locator('[name=start]').fill('22:00')
  await member.locator('[name=end]').fill('08:00')
  await button(member, '保存偏好').click()
  await text(member, '通知偏好已保存')
  await button(member,'返回工具设置').click()
  await button(member,'返回我的').click()
  await button(member, '工具设置').click()
  await button(member, '通知偏好').click()
  await text(member, '外部提醒')
  assert.equal(await member.getByLabel('Telegram', { exact: true }).isChecked(), false)
  assert.equal(await member.locator('[name=start]').inputValue(), '22:00')
  await button(member,'返回工具设置').click()
  await button(member,'返回我的').click()
  await button(member, '首页').click()
  await member.getByRole('link', { name: '访问快猫官网' }).click()
  await member.locator('.site-head').getByRole('link', { name: '会员中心' }).click()
  await button(member, '客户端下载').click()
  await text(member, '此平台暂无公开下载')
  await shot(member, 'setup')
  await button(member,'返回首页').click()
  const drawer=member.getByRole('dialog')
  // This member has a real paid order. Verify the renewal offer before testing
  // the separate high-usage scenario without committing a new cycle.
  await button(member, '商店').click()
  await button(member, '续费套餐').click()
  await text(sheet, '下次按期重置')
  await text(sheet, '预计到期时间')
  await sheet.getByText(/本期剩余流量不变/).waitFor()
  await shot(member, 'renew')
  await button(member, '返回商店').click()
  let periodAction = 0
  await member.route('**/v1/account/advance', async (r) => {
    periodAction++
    return r.abort()
  })
  await member.route('**/v1/web/overview', async (r) => {
    const response = await r.fetch()
    const data = await response.json()
    data.devices = [
      {
        id: 'device-00000100',
        name: 'Lab Mac',
        platform: 'macos',
        last_seen: 1900000000,
        session_state: 'active', state: 'offline', last_online: 1800000001, vpn_state: 'offline',
      },
      {
        id: 'device-00000101',
        name: 'Lab Phone',
        current: true,
        platform: 'ios',
        os_version: '18.2',
        version: '4.5.6',
        build: 42,
        location: '中国 · 广东 · 深圳',
        isp: '中国移动',
        located_at: 1800000000,
        vpn_state: 'online', state: 'online', last_online: 1800000000,
        last_seen: 1800000000,
        session_state: 'active',
      },
    ]
    data.removed_devices = [
      { id: 'device-00000102', name: 'Tablet', platform: 'android', session_state: 'expired', state: 'removed', last_online: 1800000001, removed_at: 1800000002 },
      { id: 'device-00000103', name: 'Old TV', platform: 'tvos', state: 'removed', removed_by: 'idle', last_online: 1790000000, removed_at: 1800000003 },
    ]
    data.coupons = [
      { state: 'available' },
      { state: 'available', blocked: 'no_matching_plan' },
      { state: 'pending' },
      { state: 'reserved' },
    ]
    data.can_advance = true
    data.account.used = data.account.quota
    data.account.expires = data.account.reset_at + 90 * 86400
    return r.fulfill({ response, json: data })
  })
  await member.route('**/v1/store/quote', async (r) => {
    const response = await r.fetch()
    const data = await response.json()
    data.reset_on_renew = true
    return r.fulfill({ response, json: data })
  })
  await button(member, '刷新').click()
  await button(member, '开启新周期').waitFor()
  const tickets = button(member, '优惠券')
  assert.equal(await tickets.locator('.memberUnread').innerText(), '1')
  assert.equal(await button(member, '商店').locator('.memberUnread').count(), 0)
  await button(member, '开启新周期').click()
  await text(drawer, '原定重置时间')
  await text(drawer, '原到期时间')
  await text(drawer, '预计提前至')
  const times = await drawer.locator('.line .right').allTextContents()
  assert.ok(Date.parse(times[1]) > Date.parse(times[2]))
  await shot(member, 'new-period')
  await button(drawer, '关闭').click()
  assert.equal(periodAction, 0)
  await button(member, '续费套餐').click()
  await sheet.getByText(/本期流量立即恢复满额/).waitFor()
  await text(sheet, '下次按期重置')
  await button(member, '返回商店').click()
  await button(member, '我的').click()
  await member.getByRole('button', { name: /^设备管理/ }).click()
  const offline=member.locator('.memberDevice').filter({hasText:'Lab Mac'})
  const signedIn=member.locator('.memberDevice').filter({hasText:'Lab Phone'})
  await text(signedIn, 'Lab Phone')
  const phoneInfo = await signedIn.innerText()
  assert.ok(phoneInfo.includes('在线') && phoneInfo.includes('系统版本: 18.2') && phoneInfo.includes('4.5.6 (42)'),phoneInfo)
  assert.ok(phoneInfo.includes('中国 · 广东 · 深圳 · 中国移动'), phoneInfo)
  assert.ok((await offline.innerText()).includes('离线占用'))
  assert.ok((await offline.innerText()).includes('最后在线'))
  await member.getByText(/活跃 2 台 · 限额/).waitFor()
  await text(member,'离线超过30天的设备会被自动移除')
  const history = member.locator('.memberDeviceHistory')
  assert.equal(await history.getByText('Tablet', { exact: true }).isVisible(), false)
  assert.match(await history.innerText(),/90 天/)
  await history.locator('summary').click()
  assert.ok((await history.innerText()).includes('移除时间'))
  await text(history, 'Tablet')
  assert.equal(await history.getByRole('button').count(), 0)
  assert.deepEqual(await member.locator('.memberDeviceHeading strong').allTextContents(), [
    'Lab Phone',
    'Lab Mac',
    'Old TV',
    'Tablet',
  ])
  await shot(member, 'device-sessions')
  await button(offline, '移除 Lab Mac #00000100').click()
  await text(drawer, '移除设备')
  await text(drawer, '移除 "Lab Mac"?')
  await button(drawer, '关闭').click()
  assert.equal(await member.locator('.memberDevice').count(), 4)
  await text(history, '移除来源: 自动移除')
  let revoked = 0
  await member.route('**/v1/devices/device-00000101', async (route) => {
    assert.equal(route.request().method(), 'DELETE')
    revoked++
    await route.fulfill({ json: { ok: true } })
  })
  await button(signedIn, '移除 Lab Phone #00000101').click()
  await text(drawer, '这台设备是当前登录设备，移除后会立即退出登录。')
  await button(drawer, '移除').click()
  await member.locator('input[type=password]').first().waitFor()
  assert.equal(revoked, 1)
  assert.equal(await member.locator('.memberDevice').count(), 0)
  console.log('PASS client device history by removal time, cancel, current-device warning and sign-out')
  console.log(
    'PASS checkout details, local copy feedback, both renewal policies and new period confirmation',
  )
  assert.deepEqual(errors, [])
  console.log(
    'PASS public website, 6 installation guides, personal estimate vs checkout, invite deep link, masked date + status, actual commission transfer, member-only data',
  )
} finally {
  await browser.close()
}
