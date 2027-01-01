import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { confirmDiscard } from './confirm-discard.mjs'
import { chromium } from 'playwright-core'
const dir = process.env.FCP_LAB_DIR
const desktop = process.env.FCP_EXERCISE === 'release-ui'
const read = async (name) => JSON.parse(await readFile(join(dir, name + '.json'), 'utf8'))
const { web } = await read('test')
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const p = await browser.newPage({ viewport: { width: 1280, height: 820 }, locale: 'zh-CN' })
const click = (name) => p.getByRole('button', { name, exact: true }).click()
const failures = []
p.on('pageerror', (e) => failures.push(e.message))
p.on('response', (r) => {
  if (r.status() >= 400) failures.push(new URL(r.url()).pathname + ' ' + r.status())
})
await p.route('**/*', (r) => (new URL(r.request().url()).origin === web ? r.continue() : r.abort()))
p.setDefaultTimeout(7000)
try {
  await p.goto(web + '/#/console')
  await p.locator('[name=email]').fill('manager@example.invalid')
  await p.locator('[name=password]').fill((await read('operators')).manager)
  await click('登录')
  await click('内容与发布')
  await click('版本发布')
  await click('发布版本')
  const dialog = p.getByRole('dialog')
  assert.equal(await dialog.locator('input[type=file]').count(), 0)

  const field = (name) => dialog.getByLabel(name, { exact: !['发布方式', '提醒方式'].includes(name) })
  const advanced = () => dialog.getByText('高级设置', { exact: true }).click()
  const selected = async (name) =>
    assert.equal(
      await dialog.getByRole('button', { name, exact: true }).getAttribute('aria-pressed'),
      'true',
    )
  const verifyPreset = async (platform) => {
    await dialog.getByLabel('客户端平台').selectOption(platform)
    await selected('日常更新')
    const direct = ['windows', 'linux', 'macos'].includes(platform)
    const apk = platform === 'android'
    const auto = direct && desktop
    await advanced()
    assert.equal(await field('灰度比例（%）').inputValue(), '20')
    assert.equal(await field('提醒方式').inputValue(), 'normal')
    assert.equal(await field('稍后提醒间隔（小时）').inputValue(), '24')
    assert.equal(await field('通过消息中心提醒').isChecked(), false)
    assert.ok(await field('允许忽略此版本').isChecked())
    assert.equal(await field('自动安装并重启应用').count(), Number(direct))
    assert.equal(await field('允许客户端后台下载').count(), Number(auto || apk))
    assert.equal(await field('更新后恢复原 VPN 连接').count(), Number(auto))
    assert.equal(await field('安装失败率阈值（%）').count(), Number(auto))
    assert.equal(await field('异常时自动暂停').count(), Number(direct || apk))
    if (apk || direct) assert.equal(await field('最小样本量').inputValue(), '20')
    if (auto) assert.equal(await field('安装失败率阈值（%）').inputValue(), '5')
    if (auto || apk) assert.ok(await field('健康检查通过后自动扩大灰度').isChecked())
    await field('更新标题').fill('版本体验')
    await dialog.locator('textarea').fill('保留我的说明')
    await dialog.locator('input[type=url]').fill('https://updates.example.org/keep')
    await click('重要更新')
    await selected('重要更新')
    assert.equal(await field('灰度比例（%）').inputValue(), '5')
    assert.equal(await field('提醒方式').inputValue(), 'recommended')
    assert.equal(await field('稍后提醒间隔（小时）').inputValue(), '6')
    assert.ok(await field('通过消息中心提醒').isChecked())
    assert.equal(await field('允许忽略此版本').isChecked(), false)
    await click('紧急修复')
    await selected('紧急修复')
    assert.equal(await field('发布方式').inputValue(), 'required')
    assert.equal(await field('灰度比例（%）').count(), 0)
    assert.equal(await field('允许忽略此版本').count(), 0)
    assert.equal(await field('提醒方式').count(), 0)
    assert.ok(await field('通过消息中心提醒').isDisabled())
    await field('构建号').fill('121')
    assert.equal(await field('低于此构建号必须更新').inputValue(), '121')
    await field('构建号').fill('125')
    assert.equal(await field('低于此构建号必须更新').inputValue(), '125')
    await field('低于此构建号必须更新').fill('110')
    await dialog.getByRole('button', { name: '确认强制更新', exact: true }).waitFor()
    await field('构建号').clear()
    await field('构建号').fill('126')
    assert.equal(await field('低于此构建号必须更新').inputValue(), '110')
    await dialog.getByText('已自定义').waitFor()
    await click('日常更新')
    await selected('日常更新')
    assert.equal(await field('低于此构建号必须更新').count(), 0)
    assert.equal(await field('更新标题').inputValue(), '版本体验')
    assert.equal(await dialog.locator('textarea').inputValue(), '保留我的说明')
    assert.equal(
      await dialog.locator('input[type=url]').inputValue(),
      'https://updates.example.org/keep',
    )
    assert.equal(await field('构建号').inputValue(), '126')
    await field('灰度比例（%）').clear()
    await click('日常更新')
    assert.equal(await field('灰度比例（%）').inputValue(), '20')
    await field('灰度比例（%）').fill('12.25')
    await dialog.getByText('已自定义').waitFor()
    await click('重要更新')
    assert.equal(await field('灰度比例（%）').inputValue(), '5')
    await advanced()
  }
  for (const platform of ['android', 'ios', 'tvos', 'macos-store', 'macos', 'linux', 'windows'])
    await verifyPreset(platform)
  console.log('All seven distribution channels passed template, override and capability checks')
  await field('版本号').fill('1.2.6')
  await dialog.locator('textarea').fill('改善网络切换时的连接稳定性，修复部分设备的重连问题。')
  await dialog.locator('input[type=url]').fill('https://updates.example.org/FastCat-1.2.6.exe')
  await p.setViewportSize({ width: 390, height: 800 })
  await p.emulateMedia({ colorScheme: 'dark' })
  await dialog.evaluate(async (el) => {
    await Promise.all(el.getAnimations().map((a) => a.finished))
    el.scrollTop = 0
  })
  assert.ok(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
  await p.screenshot({
    animations: 'disabled',
    path: join(dir, '..', 'ui', 'version-templates-mobile.png'),
  })
  await p.setViewportSize({ width: 1280, height: 820 })
  await p.emulateMedia({ colorScheme: 'light' })
  await dialog.evaluate((el) => {
    el.scrollTop = 0
  })
  await p.screenshot({ animations: 'disabled', path: join(dir, '..', 'ui', 'version-templates.png') })
  await dialog.getByLabel('客户端平台').selectOption('windows')
  assert.equal(await dialog.getByLabel('自动安装并重启应用').isDisabled(), !desktop)
  await dialog.getByText('高级设置').click()
  await dialog.locator('input[type=datetime-local]').fill('2032-01-01T12:15')
  await dialog.getByRole('button', { name: '确认定时发布' }).waitFor()
  await click('紧急修复')
  await dialog.getByRole('button', { name: '确认定时强制更新' }).waitFor()
  await click('重要更新')
  assert.equal(await dialog.locator('input[type=datetime-local]').inputValue(), '2032-01-01T12:15')
  await dialog.getByLabel('提醒方式').selectOption('recommended')
  await dialog.getByLabel('稍后提醒间隔（小时）').fill('12')
  await dialog.getByLabel('客户端平台').selectOption('ios')
  await dialog.getByPlaceholder('1.2.0').fill('1.2.0')
  await field('构建号').fill('120')
  await dialog.locator('textarea').fill('提升连接稳定性')
  const url = 'https://apps.apple.com/app/id123456789'
  await dialog.locator('input[type=url]').fill(url)
  await click('重要更新')
  await advanced()
  assert.equal(await dialog.locator('input[type=datetime-local]').inputValue(), '')
  await field('发布方式').selectOption('full')
  await advanced()
  await dialog.evaluate(async (el) => {
    await Promise.all(el.getAnimations().map((a) => a.finished))
  })
  await p.screenshot({ animations: 'disabled', path: join(dir, '..', 'ui', 'version-desk.png') })
  await click('确认发布')
  await p.getByText('1.2.0 (120)', { exact: true }).waitFor()
  const catalog = await (
    await p.request.get(web + '/v1/public/features', { headers: { 'X-FCP-Platform': 'ios' } })
  ).json()
  const ios = catalog.client_releases.releases.find((v) => v.platform === 'ios')
  assert.equal(ios.prompt.mode, 'recommended')
  assert.equal(ios.prompt.ignore, false)
  assert.equal(ios.prompt.reminder_hours, 6)
  assert.equal(ios.desktop, undefined)
  assert.equal(ios.prompt.background, undefined)
  const getFiles = async () => await (await p.request.get(web + '/v1/public/downloads')).json()
  assert.equal((await getFiles()).find((v) => v.platform === 'ios').artifacts[0].url, url)
  // Use the live local catalog with device user agents. No external package is opened.
  for (const [os, agent] of [
    ['Android', 'Mozilla/5.0 (Linux; Android 14; Mobile) AppleWebKit/537.36'],
    ['iOS', 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15'],
    ['iOS', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) AppleWebKit/605.1.15'],
  ]) {
    const site = await browser.newPage({
      locale: 'zh-CN',
      viewport: { width: 390, height: 844 },
      hasTouch: true,
      userAgent: agent,
    })
    site.setDefaultTimeout(7500)
    if (agent.includes('Macintosh')) {
      // Playwright's single touch point is not representative of iPadOS.
      await site.addInitScript(() =>
        Object.defineProperty(navigator, 'maxTouchPoints', { get: () => 5 }),
      )
    }
    await site.route('**/*', (r) =>
      new URL(r.request().url()).origin === web ? r.continue() : r.abort(),
    )
    await site.goto(web)
    const files = site.locator('.client-files')
    if (os === 'Android') {
      await site.getByRole('button', { name: '查看 Android 安装说明' }).click()
      await files.getByText('此平台暂无公开下载').waitFor()
      await site.screenshot({
        path: join(dir, '..', 'ui', 'download-alternative.png'),
        animations: 'disabled',
      })
      await files.getByRole('button', { name: '查看 iOS 版' }).click()
      await files.getByText('iOS 安装指南').waitFor()
      await site.getByRole('button', { name: '查看 Android 安装说明' }).click()
      await files.getByText('Android 安装指南').waitFor()
      await files.getByRole('button', { name: '查看 iOS 版' }).click()
    } else {
      await files.getByText('iOS 安装指南').waitFor()
      await files.getByRole('link', { name: /iOS · App Store/ }).waitFor()
      const direct = site.getByRole('link', { name: 'iOS · 前往 App Store' })
      await direct.waitFor()
      assert.equal(await direct.getAttribute('href'), url)
    }
    assert.equal(await files.getByRole('link', { name: /iOS · App Store/ }).getAttribute('href'), url)
    assert.ok(await site.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await site.close()
  }
  console.log('PASS platform-specific download, touch Mac UA, unavailable platform fallback and return')
  const stable = web + '/v1/public/downloads/ios/universal'
  const redirect = await p.request.get(stable, { maxRedirects: 0 })
  assert.equal(redirect.status(), 302)
  assert.equal(redirect.headers().location, url)
  await click('文档')
  await p.getByRole('button', { name: '分类管理', exact: true }).click()
  await p.getByRole('button', { name: '新建分类', exact: true }).click()
  await p.locator('dialog input[name=name]').fill('客户端')
  await p.getByRole('button', { name: '保存分类', exact: true }).click()
  await p.getByRole('dialog', { name: '新建分类' }).waitFor({ state: 'hidden' })
  await p.locator('.guideCategory').filter({ hasText: '客户端' }).first().waitFor()
  await p.keyboard.press('Escape')
  await dialog.waitFor({ state: 'hidden' })
  await click('新建文档')
  await p.locator('dialog select').first().selectOption({ label: '客户端' })
  const chooser = dialog.getByLabel('插入客户端下载链接')
  await chooser.selectOption({ label: 'iOS App Store · 跟随最新版本' })
  await chooser.selectOption({ label: 'iOS App Store · 固定直链' })
  const text = await dialog.locator('textarea[name=body]').inputValue()
  assert.ok(text.includes(stable) && text.includes(url))
  await confirmDiscard(p, () => p.keyboard.press('Escape'))
  await dialog.waitFor({ state: 'hidden' })
  await click('版本发布')
  await click('操作')
  await click('编辑版本')
  await dialog.getByText('已自定义').waitFor()
  await advanced()
  assert.equal(await field('发布方式').inputValue(), 'full')
  assert.equal(await field('提醒方式').inputValue(), 'recommended')
  assert.equal(await field('稍后提醒间隔（小时）').inputValue(), '6')
  await field('稍后提醒间隔（小时）').clear()
  await field('发布方式').selectOption('required')
  await field('构建号').fill('121')
  await field('低于此构建号必须更新').fill('122')
  await advanced()
  await click('确认强制更新')
  assert.ok(await field('低于此构建号必须更新').isVisible())
  assert.ok(await field('低于此构建号必须更新').evaluate((el) => el.validity.rangeOverflow))
  await click('紧急修复')
  await selected('紧急修复')
  assert.equal(await field('低于此构建号必须更新').inputValue(), '121')
  await advanced()
  await dialog.evaluate((el) => {
    el.scrollTop = 0
  })
  await p.screenshot({ animations: 'disabled', path: join(dir, '..', 'ui', 'version-urgent.png') })
  await click('确认强制更新')
  await dialog.waitFor({ state: 'hidden' })
  await p.getByText('强制更新', { exact: true }).waitFor()
  const urgent = (
    await (
      await p.request.get(web + '/v1/public/features', { headers: { 'X-FCP-Platform': 'ios' } })
    ).json()
  ).client_releases.releases.find((r) => r.platform === 'ios')
  assert.equal(urgent.required_below, 121)
  assert.equal(urgent.rollout_bps, 10000)
  assert.equal(urgent.prompt.ignore, false)
  assert.equal(urgent.prompt.notify, true)
  assert.equal(urgent.prompt.background, undefined)
  assert.equal(urgent.artifacts[0].url, url)
  await click('操作')
  await click('暂停发布')
  await click('确认暂停')
  await p.getByText('已暂停', { exact: true }).waitFor()
  assert.equal(
    (await getFiles()).some((x) => x.platform === 'ios'),
    false,
  )
  assert.equal((await p.request.get(stable, { maxRedirects: 0 })).status(), 404)
  await click('操作')
  await click('撤回版本')
  await click('确认撤回')
  await p.getByText(/暂无版本/).waitFor()
  await click('更新健康')
  await p.getByText('暂无异常记录').waitFor()
  await click('版本统计')
  await click('发布记录')
  await p.getByText('撤回', { exact: true }).waitFor()
  if (desktop) {
    const asset = (await read('client')).base + '/lab/updates/FastCat.AppImage'
    const openDesktop = async () => {
      await click('发布版本')
      await dialog.getByLabel('客户端平台').selectOption('linux')
      assert.ok(await dialog.getByLabel('自动安装并重启应用').isChecked())
      await dialog.getByLabel('版本号', { exact: true }).fill('1.2.1')
      await dialog.getByLabel('构建号', { exact: true }).fill('121')
      await dialog.locator('textarea').fill('升级后恢复连接')
      await dialog.locator('input[type=url]').fill(asset)
      await click('重要更新')
      await advanced()
      await dialog.getByLabel('提醒方式').selectOption('silent')
      await dialog.getByLabel('健康检查通过后自动扩大灰度').check()
      assert.ok(await dialog.getByLabel('异常时自动暂停').isDisabled())
      assert.ok(await dialog.getByLabel('更新后恢复原 VPN 连接').isChecked())
    }
    await click('当前版本')
    await openDesktop()
    const day = new Date(Date.now() + 3 * 86400000)
    await dialog.locator('input[type=datetime-local]').fill(day.toISOString().slice(0, 16))
    await click('确认定时发布')
    await p.getByText('等待发布').waitFor()
    assert.equal(
      (await getFiles()).some((x) => x.platform === 'linux'),
      false,
    )
    await click('取消定时发布')
    await p.getByText('等待发布').waitFor({ state: 'hidden' })
    await openDesktop()
    await dialog.evaluate(async (el) => {
      await Promise.all(el.getAnimations().map((a) => a.finished))
    })
    await p.screenshot({
      animations: 'disabled',
      path: join(dir, '..', 'ui', 'version-desktop-signed.png'),
    })
    await click('确认发布')
    await dialog.waitFor({ state: 'hidden' })
    await p.getByText('灰度 5%', { exact: true }).waitFor()
    assert.equal(
      (await getFiles()).some((x) => x.platform === 'linux'),
      false,
    )
    await click('操作')
    await click('暂停发布')
    await click('确认暂停')
    await p.getByText('已暂停', { exact: true }).waitFor()
    await click('操作')
    await click('编辑版本')
    assert.ok(await dialog.getByRole('button', { name: '确认发布' }).isDisabled())
    await click('重要更新')
    assert.ok(await dialog.getByRole('button', { name: '确认发布' }).isEnabled())
    await p.keyboard.press('Escape')
    await click('操作')
    await click('恢复发布')
    await click('确认恢复')
    await dialog.waitFor({ state: 'hidden' })
    await p.getByText('灰度 5%', { exact: true }).waitFor()
    await click('操作')
    await click('编辑版本')
    await advanced()
    await dialog.getByLabel('发布方式').selectOption('full')
    await click('确认发布')
    await dialog.waitFor({ state: 'hidden' })
    await p.getByText('全量发布', { exact: true }).waitFor()
    assert.equal((await getFiles()).find((x) => x.platform === 'linux').artifacts[0].url, asset)
    console.log(
      'Signed desktop release, schedule cancellation, automatic rollout policy, 5% resume and public download passed',
    )
  }
  assert.deepEqual(failures, [])
  console.log('Panel publication, public link, document insertion, pause and withdrawal passed')
} catch (e) {
  console.error(failures, (await p.locator('body').innerText()).slice(-400))
  throw e
} finally {
  await browser.close()
}
