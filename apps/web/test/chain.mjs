import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
const origin = process.argv[2]
assert.match(origin, /^https:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const p = await browser.newPage({
  ignoreHTTPSErrors: true,
  locale: 'zh-CN',
  viewport: { width: 1340, height: 860 },
})
p.setDefaultTimeout(9000)
const errors = []
p.on('pageerror', (e) => errors.push(e.message))
p.on('response', (r) => {
  if (r.status() >= 400) errors.push(r.status() + ' ' + new URL(r.url()).pathname)
})
await p.route('**/*', (r) => (new URL(r.request().url()).origin === origin ? r.continue() : r.abort()))
const action = (name, loc = p) => loc.getByRole('button', { name, exact: true }).click()
const drawer = p.getByRole('dialog')
const shot = async (name) => {
  await p.screenshot({ path: '../../build/ui/chain-' + name + '.png', animations: 'disabled' })
  assert.equal(
    await p.evaluate(
      () =>
        document.documentElement.scrollWidth > innerWidth ||
        [...document.querySelectorAll('dialog[open]')].some((d) => d.scrollWidth > d.clientWidth + 1),
    ),
    false,
    name + ' overflow',
  )
}
const row = (name) => p.locator('table[aria-label=节点列表] tr').filter({ hasText: name })
async function create(type, name) {
  await action('新建节点')
  await action('单个节点')
  if (type === '链路节点') await action('链路', drawer)
  await drawer.locator('input[name=name]').fill(name)
  await drawer.locator('input[name=accessGroup]').first().check()
}
async function enableNode(row) {
  await row.getByText('已停用', { exact: true }).waitFor({ timeout: 35000 })
  const toggle = row.getByRole('switch')
  assert.equal(await toggle.isChecked(), false)
  await toggle.click()
}
try {
  await p.goto(origin + '/#/console')
  await p.locator('[name=email]').fill('consoleops@example.invalid')
  await p.locator('[name=password]').fill('Dedicated-test-only-consoleops')
  await action('登录')
  await action('网络管理')
  await action('节点管理')
  await create('直连节点', '测试直连')
  await drawer.getByLabel('落地服务器', { exact: true }).selectOption('exit-1')
  await action('预览链路')
  await drawer.getByText('确认链路', { exact: true }).waitFor()
  await action('创建并部署')
  await enableNode(row('测试直连'))
  await row('测试直连').getByText('可用', { exact: true }).waitFor({ timeout: 35000 })
  await create('链路节点', '测试链路')
  await drawer.locator('[name=front]').selectOption('front-1')
  await drawer.locator('[name=delivery]').selectOption('hybrid')
  await drawer.locator('[name=gtm_domain]').fill('sg.example.invalid')
  await drawer.locator('[name=delivery]').selectOption('')
  assert.equal(await drawer.locator('[name=gtm_domain]').count(), 0)
  await drawer.locator('[data-stage=tunnel] summary').click()
  await drawer.locator('[name=relay]').selectOption('relay-1')
  await action('添加中继', drawer)
  await drawer.locator('[name=relay_1]').selectOption('outlet-1')
  await drawer.locator('[name=relay_port_1]').fill('35601')
  await action('上移中继 2', drawer)
  assert.equal(await drawer.locator('[name=relay]').inputValue(), 'outlet-1')
  await action('下移中继 1', drawer)
  assert.equal(await drawer.locator('[name=relay_port_1]').inputValue(), '35601')
  await drawer.getByLabel('落地服务器', { exact: true }).selectOption('exit-1')
  await drawer.evaluate((d) => (d.scrollTop = 0))
  await shot('create')
  await p.setViewportSize({ width: 390, height: 844 })
  await p.emulateMedia({ colorScheme: 'dark' })
  await shot('mobile')
  await action('一键创建')
  await enableNode(row('测试链路'))
  await row('测试链路').getByText('可用', { exact: true }).waitFor({ timeout: 35000 })
  await p.setViewportSize({ width: 1340, height: 860 })
  await row('测试链路').getByText('复用落地', { exact: true }).waitFor()
  assert.equal(
    await row('测试链路').locator('[data-role=exit]').innerText(),
    await row('测试直连').locator('[data-role=exit]').innerText(),
  )
  await shot('list')
  await row('测试链路').locator('button.chainName').click()
  await drawer.getByText('编辑节点', { exact: true }).waitFor()
  await action('关闭', drawer)
  await row('测试链路').locator('button.recordBadge').click()
  assert.equal(await drawer.locator('.routeTrack .hop').count(), 4)
  const checks = drawer.locator('.nodeChecks')
  await checks.getByText(/链路可用/).waitFor()
  await checks.getByText(/测试权限组/).waitFor()
  await checks.getByText(/独立节点/).waitFor()
  await action('关闭', drawer)
  await action('操作', row('测试链路'))
  assert.equal(await row('测试链路').getByText('节点详情').count(), 0)
  assert.equal(await row('测试链路').getByText('调整路径').count(), 0)
  assert.deepEqual(errors, [])
  console.log('PASS direct preview, one-click managed chain, topology, responsive drawer, details')
} catch (error) {
  console.error(errors)
  console.error((await p.locator('body').innerText()).slice(-500))
  await shot('failure')
  throw error
} finally {
  await browser.close()
}
