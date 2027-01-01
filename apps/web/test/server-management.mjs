import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
const base = process.argv[2]
assert.match(base, /^https:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const page = await browser.newPage({
  ignoreHTTPSErrors: true,
  locale: 'zh-CN',
  viewport: { width: 1440, height: 850 },
  serviceWorkers: 'block',
})
const errors = []
page.on('pageerror', (e) => errors.push(e.message))
page.on('response', (r) => {
  if (r.status() >= 400) errors.push(r.status() + ' ' + new URL(r.url()).pathname)
})
page.setDefaultTimeout(9000)
page.on('dialog', async (d) => {
  assert.equal(d.message(), '有未保存的修改，确定放弃并关闭？')
  await d.accept()
})
await page.route('**/*', (r) => (new URL(r.request().url()).origin === base ? r.continue() : r.abort()))
const button = (name, scope = page) => scope.getByRole('button', { name, exact: true })
const click = (name, scope) => button(name, scope).click()
const dialog = page.locator('dialog[open]').last()
const shot = async (name) => {
  await page.screenshot({ path: '../../build/ui/fleet-' + name + '.png', animations: 'disabled' })
  assert.equal(
    await page.evaluate(
      () =>
        document.documentElement.scrollWidth > innerWidth ||
        [...document.querySelectorAll('dialog[open]')].some((e) => e.scrollWidth > e.clientWidth + 1),
    ),
    false,
    name,
  )
}
try {
  await page.goto(base + '/#/console/serverStatus')
  await page.locator('[name=email]').fill('consoleops@example.invalid')
  await page.locator('[name=password]').fill('Dedicated-test-only-consoleops')
  await click('登录')
  await button('exit-1').waitFor()
  assert.deepEqual(await page.locator('.sectionBar button').allTextContents(), [
    '服务器管理',
    '节点管理',
    '路由管理',
  ])
  assert.equal(await page.locator('.serverSection tbody tr').count(), 5)
  assert.equal(await page.locator('.resourceBars[data-level="warn"]').count(), 1)
  assert.equal(await page.locator('.resourceBars[data-level="high"]').count(), 1)
  await shot('desktop')
  assert.ok(
    await page
      .locator('.serverSection .recordGrid')
      .first()
      .evaluate((e) => e.scrollWidth <= e.clientWidth + 1),
    'default server columns should fit',
  )
  await page.getByText('在线 / 已启用').waitFor()
  for (const width of [320, 390, 768, 1080, 1200, 1440]) {
    await page.setViewportSize({ width, height: 850 })
    const bar = page.locator('.sectionTools').first()
    assert(await bar.evaluate((e) => e.scrollWidth <= e.clientWidth + 1), 'toolbar overflow ' + width)
    assert(await button('添加服务器').evaluate((e) => e.getBoundingClientRect().right <= innerWidth))
  }
  const hideColumn = async () => {
    await click('显示列')
    await dialog.getByLabel('服务器版本').uncheck()
    await dialog.getByLabel('最近心跳').check()
    await click('应用', dialog)
  }
  await hideColumn()
  await click('收起概览')
  await click('收起全部')
  await page.reload()
  await button('显示概览').waitFor()
  await button('展开全部').waitFor()
  assert.equal(await page.locator('.fleetOverview, .serverSection table').count(), 0)
  await click('展开全部')
  await click('显示概览')
  assert.equal(await page.getByRole('columnheader', { name: '服务器版本' }).count(), 0)
  await page.getByRole('columnheader', { name: '最近心跳' }).waitFor()
  await click('显示列')
  await click('恢复默认')
  await click('应用', dialog)
  await page.getByRole('columnheader', { name: '服务器版本' }).waitFor()
  let reports = 0,
    configs = 0
  page.on('request', (r) => {
    if (r.url().endsWith('/v1/admin/machines')) reports++
    if (r.url().endsWith('/v1/admin/front-pools')) configs++
  })
  await click('暂停刷新')
  const before = [reports, configs]
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await page.waitForTimeout(3300)
  assert.deepEqual([reports, configs], before)
  const resumed = page.waitForResponse((r) => r.url().endsWith('/v1/admin/machines'))
  await click('继续刷新')
  await resumed
  const testSelection = page.getByRole('checkbox', { name: 'exit-1', exact: true })
  await testSelection.check()
  const count = reports
  const received = page.waitForResponse((r) => r.url().endsWith('/v1/admin/machines'), { timeout: 4800 })
  await received
  assert.equal(reports, count + 1)
  assert(await testSelection.isChecked())
  await testSelection.uncheck()
  await page.waitForTimeout(180)
  const focus = page.waitForResponse((r) => r.url().endsWith('/v1/admin/machines'), { timeout: 2100 })
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await focus

  await click('收起全部')
  assert.equal(await page.locator('.serverSection table').count(), 0)
  await page.locator('.fleetRates').getByText(/上行/).waitFor()
  await click('展开全部')
  await page.getByRole('checkbox', { name: '全选 未分组' }).check()
  await page.getByText(/已选 4 台 · 筛选外 0 台/).waitFor()
  await page.getByRole('checkbox', { name: '全选 未分组' }).uncheck()
  await click('exit-1')
  await dialog.getByText('服务器编号').waitFor()
  await click('关闭', dialog)
  await click('管理分组')
  await button('创建服务器分组', dialog).waitFor()
  await click('关闭', dialog)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await shot('mobile')
  await click('更多')
  await button('任务中心').waitFor()
  await click('显示列')
  await dialog.getByLabel('最近心跳').waitFor()
  await click('关闭', dialog)
  await page.locator('.serverSection .recordGrid').evaluate((e) => (e.scrollLeft = e.scrollWidth))
  const sticky = await page
    .locator('.serverSection tr')
    .first()
    .evaluate((row) =>
      [row.cells[0], row.cells[row.cells.length - 1]].every(
        (c) => c.getBoundingClientRect().left >= 0 && c.getBoundingClientRect().right <= innerWidth,
      ),
    )
  assert(sticky)
  await page.setViewportSize({ width: 1280, height: 820 })
  await page.goto(base + '/#/console/serverGroups')
  await button('创建服务器分组', dialog).waitFor()
  await click('关闭', dialog)
  const groupRow = (name) =>
    page.locator('.poolRecord').filter({ has: page.getByText(name, { exact: true }) })
  await click('管理分组')
  for (const [name, members] of [
    ['AWS', ['front-1', 'relay-1']],
    ['JP', ['front-1', 'exit-1']],
  ]) {
    await click('创建服务器分组', dialog)
    await dialog.getByLabel('组名称').fill(name)
    for (const id of members) await dialog.getByLabel('添加服务器成员').selectOption(id)
    await click('保存服务器分组', dialog)
    await groupRow(name).waitFor()
  }
  await click('分组排序', dialog)
  await button('上移', dialog).last().click()
  await click('保存排序', dialog)
  await page.locator('.poolRecord').first().getByText('JP', { exact: true }).waitFor()
  await shot('groups')
  await click('关闭', dialog)
  assert.deepEqual(await page.locator('.fleetFold strong').allTextContents(), ['JP', 'AWS', '未分组'])
  assert.equal(await page.locator('.fleetOverview dd').first().textContent(), '5')
  const speeds = async (name) =>
    page.getByRole('region', { name, exact: true }).locator('.fleetRates b').allTextContents()
  assert.deepEqual(await speeds('JP'), ['240.00 Mbps', '130.00 Mbps'])
  assert.deepEqual(await speeds('AWS'), ['220.00 Mbps', '110.00 Mbps'])
  assert.deepEqual((await page.locator('.fleetOverview dd').allTextContents()).slice(2, 5), [
    '260.00 Mbps',
    '140.00 Mbps',
    '201',
  ])
  const search = async (name) => {
    await page.locator('.listFilter button').first().click()
    await dialog.getByLabel('搜索服务器').fill(name)
    await click('查看结果', dialog)
  }
  await page.getByLabel('跨筛选保留').check()
  await page.getByRole('checkbox', { name: 'exit-1', exact: true }).check()
  await search('front-1')
  await page.getByLabel('全选当前').check()
  await page.getByText(/已选 2 台 · 筛选外 1 台/).waitFor()
  await page.getByLabel('全选当前').uncheck()
  await page.getByText(/已选 1 台 · 筛选外 1 台/).waitFor()
  await page.getByLabel('跨筛选保留').uncheck()
  await page.getByText(/已选 0 台 · 筛选外 0 台/).waitFor()
  assert.equal(await page.locator('.serverSection tbody tr').count(), 2)
  assert.deepEqual(await speeds('JP'), ['240.00 Mbps', '130.00 Mbps'])
  await click('front-1', page.getByRole('region', { name: 'JP', exact: true }))
  await dialog.getByText('1 天 1 小时 31 分钟').waitFor()
  await click('关闭', dialog)
  await search('')
  await page.getByLabel('全选 AWS', { exact: true }).check()
  await page.getByLabel('全选 JP', { exact: true }).check()
  await page.getByText(/已选 3 台 · 筛选外 0 台/).waitFor()
  await click('调整分组')
  await click('操作', groupRow('AWS'))
  await click('加入所选（1）', groupRow('AWS'))
  await click('保存服务器分组', dialog)
  await groupRow('AWS').getByText('3 台').waitFor()
  await click('操作', groupRow('AWS'))
  await click('移出所选（3）', groupRow('AWS'))
  await click('保存服务器分组', dialog)
  await groupRow('AWS').getByText('0 台').waitFor()
  await click('关闭', dialog)
  await click('清空')
  await click('编辑分组 JP')
  await dialog.getByLabel('组名称').fill('东京入口')
  await click('保存服务器分组', dialog)
  await groupRow('东京入口').waitFor()
  await click('关闭', dialog)
  await click('添加服务器到东京入口')
  assert.equal(await dialog.locator('select[name=pool] option:checked').innerText(), '东京入口')
  await click('取消', dialog)
  const grids = page.locator('.fleetSections .recordGrid')
  const aligned = async () =>
    await grids.evaluateAll((list) => list.every((g) => Math.abs(g.scrollLeft - list[0].scrollLeft) < 2))
  assert(await aligned(), 'new sections follow horizontal scrolling')
  await grids.first().evaluate((e) => (e.scrollLeft = 0))
  await page.waitForTimeout(100)
  assert(await aligned(), 'sections scroll together')
  await page.setViewportSize({ width: 1440, height: 850 })
  await page.locator('.toast').waitFor({ state: 'hidden' })
  await shot('grouped')
  const row = (name) => page.locator('.serverSection tbody tr').filter({ has: button(name) })
  const act = async (name, action) => {
    await click('操作', row(name))
    await click(action, row(name))
  }
  await act('relay-1', '编辑服务器')
  assert.equal(await dialog.locator('[name=name]').inputValue(), 'relay-1')
  await click('关闭', dialog)
  await click('relay-1', row('relay-1'))
  await click('关联节点', dialog)
  await dialog.getByText('暂无关联节点').waitFor()
  await click('关闭', dialog)
  await act('relay-1', 'SSH 登录')
  await dialog.getByLabel('SSH 地址').fill('example.invalid')
  await dialog.getByLabel('SSH 用户名').fill('deploy')
  await dialog.getByLabel('SSH 端口').fill('2222')
  assert.match(
    await dialog.getByLabel('SSH 登录命令').inputValue(),
    /StrictHostKeyChecking=yes .* -p 2222 -- 'deploy@example.invalid'/,
  )
  await dialog.getByLabel('SSH 地址').fill('unsafe; arg')
  assert(await button('复制登录命令', dialog).isDisabled())
  await click('关闭', dialog)
  await act('relay-1', '检查更新')
  await dialog.getByText('已检查 1 台 · 可升级 0 台').waitFor()
  await click('完成', dialog)
  await act('relay-1', '重启 Agent')
  await dialog.getByText('确认重启 Agent').waitFor()
  await click('关闭', dialog)
  const selected = ['relay-1', 'outlet-1']
  const chooseHosts = async () => {
    for (const name of selected) await page.getByRole('checkbox', { name, exact: true }).check()
  }
  await chooseHosts()
  await click('检查更新')
  await dialog.getByText('已检查 2 台 · 可升级 0 台').waitFor()
  await click('完成', dialog)
  await page.getByLabel('运维操作').selectOption('archive')
  assert(await button('预览操作').isDisabled())
  await page.getByLabel('运维操作').selectOption('disable')
  await click('预览操作')
  await dialog.getByText('确认停用服务器').waitFor()
  assert.equal(await dialog.locator('.machineSlot').count(), 2)
  await click('确认执行', dialog)
  await page.locator('.taskBatch').getByText('停用服务器', { exact: true }).first().waitFor()
  await click('网络管理')
  await row('relay-1').getByText('已停用').waitFor()
  await chooseHosts()
  await page.getByLabel('运维操作').selectOption('archive')
  await click('预览操作')
  await dialog.getByText('确认删除服务器').waitFor()
  assert.equal(await dialog.locator('.machineSlot').count(), 2)
  assert(await button('确认删除', dialog).isDisabled())
  const confirm = dialog.getByLabel(/输入「解除托管/)
  await confirm.fill('解除托管 1 台')
  assert(await button('确认删除', dialog).isDisabled())
  await confirm.fill('解除托管 2 台')
  await shot('archive')
  await click('确认删除', dialog)
  await page.locator('.taskBatch').getByText('删除服务器', { exact: true }).first().waitFor()
  await click('网络管理')
  await row('exit-1').waitFor()
  for (const name of selected) assert.equal(await row(name).count(), 0)
  assert.equal(await page.locator('.fleetOverview dd').first().textContent(), '3')
  assert.deepEqual(errors, [])
  console.log(
    'PASS unified navigation, legacy links, global and group counters, shared selection, history, sticky columns and responsive layout',
  )
} finally {
  await browser.close()
}
