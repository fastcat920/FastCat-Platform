// Only use the throwaway, loopback-only experience fixture.
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'

const root = process.env.FCP_LAB_DIR
if (!root) throw Error('Run tools/test-web.sh')
const read = async (name) => JSON.parse(await readFile(join(root, name + '.json'), 'utf8'))
const { web, email, password } = await read('test')
const operators = await read('operators')
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const errors = []
const button = (p, name) => p.getByRole('button', { name, exact: true })
async function page(locale, width = 1320) {
  const p = await browser.newPage({ locale, viewport: { width, height: 875 } })
  p.setDefaultTimeout(8000)
  p.on('pageerror', (e) => errors.push(e.message))
  await p.route('**/*', (r) => (new URL(r.request().url()).origin === web ? r.continue() : r.abort()))
  return p
}
async function signIn(p, admin = false) {
  await p.goto(web + (admin ? '/#/console' : '/#/login?tab=shop'))
  await p.locator('[name=email]').fill(admin ? 'manager@example.invalid' : email)
  await p.locator('[name=password]').fill(admin ? operators.manager : password)
  await button(p, admin ? '登录' : 'Sign in').click()
}
async function fits(p) {
  assert.ok(
    await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1),
    'horizontal overflow',
  )
}
try {
  const p = await page('en-US')
  await signIn(p, true)
  await button(p.locator('nav'), '会员业务').click()
  await button(p.locator('.sectionBar'), '套餐管理').click()
  const plan = p.locator('button.itemName').filter({ hasText: '飞跃计划' }).first()
  await plan.click()
  const dialog = p.getByRole('dialog')
  const copy = dialog.getByRole('group', { name: '编辑语言' })
  await button(copy, 'English').click()
  await dialog.getByLabel('英文套餐名称').fill('Flight plan')
  await dialog.getByLabel('英文套餐说明', { exact: true }).fill('Your monthly allowance')
  await button(copy, '中文').click()
  assert.equal(await dialog.locator('[name=name]').inputValue(), '飞跃计划')
  const saved = p.waitForRequest('**/v1/admin/plans/save')
  const refresh = p.waitForResponse('**/v1/admin/catalog')
  await button(dialog, '保存').click()
  assert.equal((await saved).postDataJSON().product.name_en, 'Flight plan')
  const catalog = await (await refresh).json()
  assert.ok(JSON.stringify(catalog).includes('Flight plan'))
  await dialog.waitFor({ state: 'hidden' })
  await plan.click()
  await button(copy, 'English').click()
  assert.equal(await dialog.getByLabel('英文套餐名称').inputValue(), 'Flight plan')
  await dialog.getByText('Your monthly allowance', { exact: true }).first().waitFor()
  await p.keyboard.press('Escape')
  await dialog.waitFor({ state: 'hidden' })
  await button(p.locator('nav'), '内容与发布').click()
  await button(p.locator('.sectionBar'), '公告').click()
  await button(p, '新建公告').click()
  await dialog.getByLabel('标题', { exact: true }).fill('双语标题')
  await dialog.getByLabel('正文', { exact: true }).fill('保留中文正文')
  await button(copy, 'English').click()
  await dialog.getByLabel('英文标题').fill('Bilingual notice')
  await button(dialog, '重要').click()
  await button(dialog, '发布').click()
  await dialog.waitFor({ state: 'hidden' })
  console.log('PASS admin bilingual plan and announcement editing')
  for (const locale of ['zh-TW', 'de-DE', 'en-US']) {
    const english = locale !== 'zh-TW'
    const q = await page(locale, locale === 'en-US' ? 1320 : 320)
    await q.goto(web)
    await q
      .locator('.product-grid h3')
      .filter({ hasText: english ? 'Flight plan' : '飞跃计划' })
      .first()
      .waitFor()
    assert.equal(await q.title(), english ? 'FastCat' : '快猫')
    const manifest = await q.evaluate(async () =>
      (await fetch(document.querySelector('link[rel=manifest]').href)).json(),
    )
    assert.equal(manifest.short_name, await q.title())
    assert.equal(manifest.name, await q.title())
    assert.equal(manifest.start_url, '/#/member')
    if (english)
      await q.locator('.planDescription').getByText('Your monthly allowance').first().waitFor()
    await fits(q)
    await q
      .locator('.bulletinStrip')
      .getByText(english ? 'Bilingual notice' : '双语标题')
      .click()
    const article = q.getByRole('region', { name: english ? 'Announcement' : '公告详情', exact: true })
    await article.getByText('保留中文正文').waitFor()
    await article.getByRole('heading', {name: english ? 'Bilingual notice' : '双语标题'}).waitFor()
    assert.equal(await q.getByRole('dialog').count(), 0)
    await q.keyboard.press('Escape')
    await article.waitFor({state:'hidden'})
    if (locale === 'en-US') {
      await q.locator('select.webLanguage').first().selectOption('zh')
      await q.locator('.product-grid h3').filter({ hasText: '飞跃计划' }).first().waitFor()
      await q.reload()
      await q.getByText('飞跃计划', { exact: true }).first().waitFor()
      assert.equal(await q.title(), '快猫')
      await q.locator('select.webLanguage').first().selectOption('system')
      await q.getByText('Flight plan', { exact: true }).first().waitFor()
    }
    await q.close()
  }
  console.log('PASS website locale, brand, fallback, override, narrow viewports')
  const member = await page('ja-JP')
  await signIn(member)
  await member.locator('.member-products').getByText('Flight plan', { exact: true }).first().waitFor()
  await member.locator('.member-products').getByText('Your monthly allowance').first().waitFor()
  await button(member, 'Invite').click()
  // The interaction test owns no OS clipboard data.
  await member.evaluate(() => Object.defineProperty(navigator.clipboard, 'writeText', {
    configurable: true,
    value: async () => {},
  }))
  await button(member, 'Copy invite code').click()
  await member.locator('.memberFeedback').filter({ hasText: 'Invite code copied' }).waitFor()
  assert.equal(await member.getByRole('dialog').count(), 0)
  await member.goBack()
  await member.locator('.member-products').waitFor()
  assert.equal(await member.locator('.memberFeedback').count(), 0)
  await member.goto(web + '/#/member?tab=preferences')
  const messages = member.locator('[name=messageSound]')
  const support = member.locator('[name=supportSound]')
  await messages.waitFor()
  assert.equal(await messages.isChecked(), true)
  assert.equal(await support.isChecked(), true)
  await support.uncheck()
  await button(member, 'Save settings').click()
  await member.getByText('Notification settings saved').first().waitFor()
  await member.reload()
  await support.waitFor()
  assert.equal(await support.isChecked(), false)
  assert.equal(await messages.isChecked(), true)
  await member.setViewportSize({ width: 320, height: 800 })
  await fits(member)
  assert.deepEqual(errors, [])
  console.log('PASS member plan and independent sound preference persistence')
} finally {
  await browser.close()
}
