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
  const owner = await page()
  await owner.goto(web)
  await text(owner, '飞跃计划')
  await text(owner, '¥19.00')
  assert.equal(await owner.getByText('¥17.10').count(), 0)
  await shot(owner, 'site')
  for (const width of [390, 320, 768, 1100]) {
    await owner.setViewportSize({ width, height: 840 })
    await shot(owner, 'site-' + width)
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
  await owner
    .locator('article')
    .filter({ hasText: '飞跃计划' })
    .getByRole('link', { name: '登录查看优惠' })
    .click()
  await owner.locator('[name=email]').fill(email)
  await owner.locator('[name=password]').fill(password)
  await button(owner, '登录').click()
  await text(owner, '¥17.10')
  await text(owner, '已含券优惠')
  await shot(owner, 'quote')
  const chosen = owner.locator('.member-products .card').first()
  await text(chosen, '飞跃计划')
  await button(chosen, '立即购买').click()
  const preview = owner.getByRole('dialog')
  await preview.locator('.periods [aria-pressed="true"]').getByText('¥17.10').waitFor()
  await button(preview, '关闭').click()
  await button(owner, '邀请').click()
  await text(owner, '暂无邀请记录')
  await button(owner, '复制邀请链接').click()
  const link = await owner.evaluate(() => navigator.clipboard.readText())
  assert.equal(new URL(link).origin, web)
  assert.match(new URL(link).hash, /^#\/register\?invite=[a-z0-9]+$/)
  const member = await page(390)
  await member.goto(link)
  const invite = await member.locator('[name=invite]').inputValue()
  assert.ok(invite && link.endsWith(invite))
  const who = 'qa' + randomBytes(5).toString('hex') + 'ab@example.invalid'
  await member.locator('[name=email]').fill(who)
  await member.locator('[name=password]').fill(randomBytes(16).toString('hex'))
  await button(member, '注册并登录').click()
  await text(member, '选择你的套餐')
  assert.deepEqual(await member.locator('aside nav button').allTextContents(),['首页','商店','邀请','我的'])
  await button(owner, '刷新').click()
  await text(owner, '待首购')
  const item = owner.locator('.invite-line').first()
  assert.ok((await item.innerText()).includes('qa***ab@example.invalid'))
  assert.ok((await item.locator('small').textContent()).length >= 8)
  await button(member, '商店').click()
  await button(member.locator('.card').filter({ hasText: '飞跃计划' }), '立即购买').click()
  await button(member, '提交订单').click()
  await button(member, '模拟支付').click()
  await text(member, '已支付')
  await button(owner, '刷新').click()
  await text(item, '有效邀请')
  await button(owner, '有效邀请').click()
  await owner.locator('.invite-tip').waitFor()
  await shot(owner, 'referrals')
  await owner.setViewportSize({ width: 390, height: 840 })
  await shot(owner, 'referrals-mobile')
  await button(owner, '划转到钱包').click()
  await preview.locator('input[name=amount]').fill('1')
  await button(preview, '划转到钱包').click()
  await text(preview, '¥1.00')
  await preview.locator('input[name=amount]').fill('1.10')
  assert.equal(await button(preview, '确认划转').count(), 0)
  await button(preview, '划转到钱包').click()
  await text(preview, '¥1.10')
  await button(preview, '确认划转').click()
  await preview.waitFor({ state: 'hidden' })
  await button(owner, '我的').click()
  await button(owner, '钱包').click()
  await text(owner, '¥1.10')
  await button(member, '邀请').click()
  await text(member, '暂无邀请记录')
  await button(member, '首页').click()
  await member.getByRole('button', { name: /^查看消息/ }).click()
  const drawer = member.getByRole('dialog')
  for (
    let i = 0;
    i < 12 && !(await drawer.locator('.inboxMessage').filter({ hasText: '订单支付成功' }).count());
    i++
  ) {
    await button(drawer, '关闭').click()
    await member.waitForTimeout(350)
    await member.getByRole('button', { name: /^查看消息/ }).click()
  }
  await drawer.locator('.inboxMessage').filter({ hasText: '订单支付成功' }).first().waitFor()
  const homeBadge = member.locator('nav button').nth(0).locator('.memberUnread')
  const profileBadge = member.locator('nav button').nth(3).locator('.memberUnread')
  await profileBadge.waitFor()
  await homeBadge.waitFor()
  assert.equal(await homeBadge.textContent(), await member.locator('button:has(.lucide-bell) .memberUnread').first().textContent())
  const profileBefore = Number(await profileBadge.textContent())
  assert.ok(profileBefore > 0)
  await shot(member, 'inbox')
  await drawer.locator('.inboxMessage').filter({ hasText: '订单支付成功' }).first().click()
  await text(member, '已支付')
  await member.waitForFunction(
    (n) => Number(document.querySelectorAll('nav button')[3]?.querySelector('.memberUnread')?.textContent || 0) === n - 1,
    profileBefore,
  )
  await button(member, '我的').click()
  await button(member, '设备与账户').click()
  await text(member, '外部提醒')
  await member.getByLabel('Telegram', { exact: true }).uncheck()
  await member.locator('[name=start]').fill('22:00')
  await member.locator('[name=end]').fill('08:00')
  await button(member, '保存偏好').click()
  await text(member, '通知偏好已保存')
  await button(member, '首页').click()
  await button(member, '我的').click()
  await button(member, '设备与账户').click()
  await text(member, '外部提醒')
  assert.equal(await member.getByLabel('Telegram', { exact: true }).isChecked(), false)
  assert.equal(await member.locator('[name=start]').inputValue(), '22:00')
  await button(member, '首页').click()
  await member.getByRole('link', { name: '访问 FastCat 官网' }).click()
  await member.locator('.site-head').getByRole('link', { name: '会员中心' }).click()
  await button(member, '客户端下载').click()
  await text(member, '此平台暂无公开下载')
  await shot(member, 'setup')
  assert.deepEqual(errors, [])
  console.log(
    'PASS public website, 6 installation guides, personal estimate vs checkout, invite deep link, masked date + status, actual commission transfer, member-only data',
  )
} finally {
  await browser.close()
}
