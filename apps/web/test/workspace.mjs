import { chooseAction } from './row-action.mjs'
// Requires the disposable experience server; block every external request.
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'
const root = process.env.FCP_LAB_DIR
if (!root) throw Error('Run tools/test-web.sh')
const read = async (name) => JSON.parse(await readFile(join(root, name + '.json'), 'utf8'))
const { web } = await read('test'),
  operators = await read('operators')
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const menus = [
  ['工作台', '工作概览', '告警中心', '任务中心'],
  ['会员业务', '用户管理', '设备统计', '套餐管理', '权限组管理', '订单记录'],
  ['财务管理', '支付方式', '钱包流水', '对账与退款', '提现审核'],
  ['营销推广', '优惠券', '邀请返佣', '礼品卡', '优惠活动'],
  ['网络管理', '服务器管理', '节点管理', '旧版节点', '路由管理', '数据迁移'],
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
  ['消息通知', '通知规则', '通知渠道', '消息模板', '群发消息', '发送记录'],
  [
    '在线客服',
    '在线会话',
    '远程协助',
    '快捷回复',
    '坐席管理',
    '接待设置',
    '接待统计',
    'AI 助手',
    '知识库',
    '模型管理',
  ],
  ['内容与发布', '公告', '文档', '版本发布', '客户端配置'],
  ['系统设置', '操作审计', '数据库备份', '系统任务', '平台设置'],
]
const errors = []
function button(p, name) {
  return p.getByRole('button', { name, exact: true })
}
async function login(role) {
  const p = await browser.newPage({
    viewport: { width: 1330, height: 862 },
    locale: 'zh-CN',
    hasTouch: true,
  })
  p.setDefaultTimeout(6500)
  p.on('dialog', async (d) => {
    assert.equal(d.message(), '有未保存的修改，确定放弃并关闭？')
    await d.accept()
  })
  p.on('pageerror', (err) => {
    errors.push(role + ' ' + err.message.slice(0, 160))
    console.error(errors.at(-1))
  })
  p.on('response', (r) => {
    if (r.status() >= 400) {
      errors.push(
        role + ' ' + p.url().split('#')[1] + ' ' + new URL(r.url()).pathname + ' ' + r.status(),
      )
      console.error(errors.at(-1))
    }
  })
  await p.route('**/*', (r) => {
    if (new URL(r.request().url()).origin !== web) {
      errors.push('outbound request')
      return r.abort()
    }
    return r.continue()
  })
  await p.goto(web + '/#/console')
  await p.locator('input[name=email]').fill(role + '@example.invalid')
  await p.locator('input[name=password]').fill(operators[role])
  await button(p, '登录').click()
  await p.locator('.adminContent[aria-label="工作概览"]').waitFor()
  return p
}
const capture = (p, name) =>
  p.screenshot({ path: join(root, '..', 'ui', 'workspace-' + name + '.png'), animations: 'disabled' })
async function checkDrawer(dialog) {
  await dialog.waitFor()
  const geometry = await dialog.evaluate(async (el) => {
    await Promise.all(el.getAnimations().map((a) => a.finished))
    const box = el.getBoundingClientRect()
    return [
      el.classList.contains('sidePanel'),
      Math.round(box.top),
      Math.round(box.right - innerWidth),
      Math.round(box.bottom - innerHeight),
      el.scrollWidth - el.clientWidth,
    ]
  })
  assert.deepEqual(geometry, [true, 0, 0, 0, 0])
}
async function visit(p, group, key, width) {
  if (width < 701) {
    await button(p, '全部分区').click()
    await button(p.getByRole('dialog'), group).click()
  } else await button(p.locator('nav'), group).click()
  await button(p.locator('.sectionBar'), key).click()
  await p.locator('.adminContent[aria-label="' + key + '"]').waitFor()
}
async function inspect(p, group, key, width, role) {
  await visit(p, group, key, width)
  await p
    .locator('.adminContent')
    .getByText('正在加载…', { exact: true })
    .first()
    .waitFor({ state: 'hidden' })
  await p.evaluate(
    () =>
      new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true)))),
  )
  const view = await p.evaluate(() => {
    const zone = document.querySelector('.adminContent')
    return {
      clippedTools: [...zone.querySelectorAll('.sectionTools, .recordGrid')]
        .filter(
          (el) =>
            el.clientWidth &&
            (el.matches('.sectionTools') || el.clientWidth < 460) &&
            el.scrollWidth > el.clientWidth + 2,
        )
        .map((el) => el.className),
      width: document.documentElement.scrollWidth,
      inner: window.innerWidth,
      length: (
        zone.querySelector('.cloudResources')?.shadowRoot?.querySelector('#app')?.innerText ||
        zone.innerText
      ).trim().length,
      errors: [...zone.querySelectorAll('[role=alert]')].map((n) => n.textContent.slice(0, 100)),
      overflow: [...zone.querySelectorAll('*')]
        .filter((e) => e.getBoundingClientRect().right > innerWidth)
        .slice(0, 3)
        .map((el) => el.tagName + '.' + el.className),
    }
  })
  if (!view.length || view.width > view.inner || view.errors.length || view.clippedTools.length) {
    errors.push([role, key, width, view])
    console.error(errors.at(-1))
  }
  if (key === '工作概览' && role === 'manager') {
    const cards = p.locator('.dashboardGrid + .statStrip .statCell')
    await cards.nth(5).waitFor()
    const tops = await cards.evaluateAll((items) =>
      items.map((item) => Math.round(item.getBoundingClientRect().top)),
    )
    const rows = [...new Set(tops)].map((y) => tops.filter((value) => value === y).length)
    assert.ok(rows[0] >= 2 && rows.every((size) => size === rows[0]), 'uneven metric rows ' + rows)
  }
  if (key === '支付方式') {
    const tools = p.locator('.sectionTools')
    const pos = await tools.locator('button').evaluateAll((nodes) =>
      nodes.map((n) => {
        const b = n.getBoundingClientRect()
        return b.y + b.height / 2
      }),
    )
    assert.ok(pos.length >= 3 && Math.max(...pos) - Math.min(...pos) < 2)
    assert.equal(await p.locator('.adminContent .card > header h2').count(), 0)
  }
  if (role === 'manager') await capture(p, key + '-' + width)
}
try {
  const p = await login('manager')
  assert.equal(await p.locator('nav button').count(), 10)
  for (const width of [1330, 390]) {
    await p.setViewportSize({ width, height: 862 })
    await p.emulateMedia({ colorScheme: width === 390 ? 'dark' : 'light' })
    for (const [group, ...keys] of menus) {
      for (const key of keys) await inspect(p, group, key, width, 'manager')
      assert.deepEqual(await p.locator('.sectionBar button').allTextContents(), keys)
    }
    await visit(p, '会员业务', '用户管理', width)
    const register = p.getByRole('dialog', { name: '注册设置' })
    await button(p, '注册设置').click()
    await checkDrawer(register)
    const open = register.getByLabel('开放用户注册')
    await register.getByLabel('邮箱验证', { exact: false }).waitFor()
    await register.getByLabel('禁止使用多别名').check()
    await register.getByLabel('邮箱后缀白名单').check()
    await register.locator('[name=email_domains]').fill('example.invalid, qq.com')
    await register.getByLabel('邮箱后缀白名单').uncheck()
    await register.locator('[name=email_domains]').waitFor({ state: 'hidden' })
    const before = await open.isChecked()
    await open.setChecked(!before)
    await button(register, '取消').click()
    await register.waitFor({ state: 'hidden' })
    await p.waitForFunction(() => document.activeElement?.textContent?.trim() === '注册设置')
    if (width < 500) {
      const row = p.locator('table[aria-label="用户列表"] tbody tr').first()
      await button(row, '更多信息').click()
      await row.locator('[data-title="设备数"]').waitFor()
      await button(row, '收起信息').click()
      assert.equal(await row.locator('[data-title="设备数"]').isVisible(), false)
    }
    await p.goto(web + '/#/console/registration')
    await checkDrawer(register)
    assert.equal(await open.isChecked(), before)
    await capture(p, 'registration-' + width)
    await p.keyboard.press('Escape')
    await register.waitFor({ state: 'hidden' })
    assert.ok(p.url().endsWith('/#/console/members'))
    const dialog = p.getByRole('dialog')
    const nav = await p.locator('nav button').first().boundingBox()
    await button(p, '新增用户').click()
    await checkDrawer(dialog)
    if (width > 700) {
      // The covered dashboard button must not receive this click.
      await p.mouse.click(nav.x + nav.width / 2, nav.y + nav.height / 2)
      await dialog.waitFor({ state: 'hidden' })
      assert.ok(p.url().endsWith('/#/console/members'))
    } else await p.keyboard.press('Escape')
    await button(p, '过滤器').click()
    await checkDrawer(dialog)
    if (width > 700) {
      const search = dialog.getByLabel('欲检索内容')
      await search.fill('drawer-test')
      const box = await search.boundingBox()
      await p.mouse.move(box.x + 90, box.y + box.height / 2)
      await p.mouse.down()
      await p.mouse.move(65, 160, { steps: 8 })
      await p.mouse.up()
      assert.equal(await search.inputValue(), 'drawer-test')
      await p.touchscreen.tap(65, 160)
      await dialog.waitFor({ state: 'hidden' })
      assert.ok(p.url().endsWith('/#/console/members'))
      await button(p, '过滤器').click()
      assert.equal(await search.inputValue(), '')
    }
    await p.keyboard.press('Escape')
    console.log(
      width,
      menus.reduce((n, [, ...pages]) => n + pages.length, 0),
      'pages',
    )
  }
  await p.setViewportSize({ width: 1330, height: 862 })
  await p.emulateMedia({ colorScheme: 'light' })
  // A linked view must preserve its scope on reload and browser back.
  await visit(p, '工作台', '工作概览', 1330)
  const period = p.getByLabel('统计日期')
  await period.selectOption('week')
  await p.getByRole('button', { name: /业务告警 · 未恢复/ }).click()
  await p.locator('.adminContent[aria-label="告警中心"]').waitFor()
  await button(p, '过滤器').first().click()
  assert.equal(await p.getByLabel('欲检索内容').inputValue(), 'true')
  await p.keyboard.press('Escape')
  await p.goBack()
  await period.waitFor()
  assert.equal(await period.inputValue(), 'week')
  await p.getByText('在售套餐缺少启用线路', { exact: true }).click()
  await p.getByText('没有符合条件的套餐').waitFor()
  await visit(p, '工作台', '工作概览', 1330)
  await p.getByText('待复核退款', { exact: true }).click()
  await button(p, '过滤器').click()
  assert.equal(await p.getByLabel('欲检索内容').inputValue(), 'review')
  await p.keyboard.press('Escape')
  await visit(p, '会员业务', '用户管理', 1330)
  await button(p, 'pair@example.invalid').first().click()
  await button(p, '套餐权益').click()
  await p
    .getByRole('dialog')
    .getByText(/实际可用节点/)
    .waitFor()
  const scoped = async () => {
    const request = p.waitForRequest((r) => r.url().endsWith('/v1/admin/orders/search'))
    return request.then((r) => r.postDataJSON().conditions)
  }
  const before = scoped()
  await button(p.getByRole('dialog'), '订单记录').click()
  await button(p, '全部订单').click()
  const conditions = await before
  assert.equal(conditions[0].field, 'member')
  assert.equal(conditions[0].op, '=')
  const after = scoped()
  await p.reload()
  assert.deepEqual(await after, conditions)
  assert.ok(!JSON.stringify(await p.evaluate(() => history.state)).includes('pair@example'))
  await p.goBack()
  await button(p.getByRole('dialog'), '订单记录').waitFor()
  await p.keyboard.press('Escape')
  await p.goto(web + '/#/console/' + encodeURIComponent('套餐与定价'))
  await p.locator('.adminContent[aria-label="套餐管理"]').waitFor()
  await p.goto(web + '/#/console/site')
  await p.locator('.adminContent[aria-label="公告"]').waitFor()
  assert.equal(await button(p, '官网内容').count(), 0)
  await p.goto(web + '/#/site')
  await p.getByText('网页登录会占用一个设备名额吗？').waitFor()
  await p.goto(web + '/#/console/library')
  await p.locator('.adminContent[aria-label="公告"]').waitFor()
  await visit(p, '网络管理', '节点管理', 1330)
  await button(p, '独立转发').click()
  await button(p, '添加规则').waitFor()
  await p.reload()
  await button(p, '返回节点列表').click()
  await p.goto(web + '/#/console/forwards')
  await button(p, '返回节点列表').click()
  await button(p, '新建节点').click()
  await button(p, '手动接入').click()
  const addNode = p.getByRole('dialog')
  await addNode.getByLabel('节点名称').fill('待安装样例')
  await addNode.getByLabel('公网 IP 或域名').fill('lab.example.invalid')
  await button(addNode, '保存并生成安装命令').click()
  await p.getByRole('dialog', { name: '节点安装' }).waitFor()
  await button(addNode, '关闭').click()
  const draft = p.locator('tbody tr').filter({ hasText: '待安装样例' })
  assert.equal(await button(draft, '操作').count(), 0)
  await button(draft, '删除待部署节点').click()
  await button(addNode, '确认删除').click()
  await draft.waitFor({ state: 'hidden' })
  await visit(p, '网络管理', '路由管理', 1330)
  await button(p, '添加路由').click()
  const routeDialog = p.getByRole('dialog')
  await routeDialog.getByLabel('备注').fill('测试路由')
  await routeDialog.getByLabel('匹配值').fill('domain:example.invalid\nfull:sub.example.invalid')
  await routeDialog.getByLabel('动作').selectOption('block')
  await button(routeDialog, '保存路由').click()
  const routeRow = p.locator('tbody tr').filter({ hasText: '测试路由' })
  await button(routeRow, '测试路由').click()
  await routeDialog
    .getByText(/example.invalid/)
    .first()
    .waitFor()
  await routeDialog.getByText('目标试算', { exact: true }).click()
  await routeDialog.getByLabel('目标域名或 IP').fill('www.example.invalid')
  await button(routeDialog, '开始试算').click()
  await routeDialog.getByText(/命中优先级 .* · 拒绝/).waitFor()
  await button(routeDialog, '关闭').click()
  await button(routeRow, '操作').click()
  await button(routeRow, '删除').click()
  await checkDrawer(routeDialog)
  await button(routeDialog, '确认删除').click()
  await routeRow.waitFor({ state: 'hidden' })
  const allowed = {
    support: ['工作概览', '用户管理', '套餐管理', '在线会话', '快捷回复', '知识库', '公告'],
  }
  for (const role of Object.keys(allowed)) {
    const q = await login(role)
    const list = allowed[role]
    const permitted = menus.filter(([, ...keys]) => keys.some((k) => list.includes(k)))
    assert.deepEqual(
      await q.locator('nav button').allTextContents(),
      permitted.map((g) => g[0]),
    )
    for (const width of [390, 1330]) {
      await q.setViewportSize({ width, height: 862 })
      await q.emulateMedia({ colorScheme: width === 390 ? 'dark' : 'light' })
      for (const [group, ...keys] of permitted) {
        const valid = keys.filter((k) => list.includes(k))
        for (const key of valid) await inspect(q, group, key, width, role)
        assert.deepEqual(await q.locator('.sectionBar button').allTextContents(), valid)
      }
    }
    await visit(q, '在线客服', '在线会话', 1330)
    await button(q, '在线状态').click()
    const shift = q.locator('dialog[open]')
    await shift.getByLabel('接待状态').selectOption('schedule')
    await shift.getByLabel('开始时间').fill('23:00')
    await shift.getByLabel('结束时间').fill('07:00')
    await shift.getByLabel('在线时自动接待').check()
    await shift.getByLabel('最多同时接待').fill('2')
    await button(shift, '保存在线状态').click()
    await shift.waitFor({ state: 'hidden' })
    await button(q, '后台收件箱').click()
    await button(shift, '接收设置').click()
    await shift.getByText('外部提醒').waitFor()
    await q.keyboard.press('Escape')
    await shift.waitFor({ state: 'hidden' })
    await q.goto(web + '/#/console/registration')
    await q.locator('.adminContent[aria-label="用户管理"]').waitFor()
    assert.equal(await button(q, '注册设置').count(), 0)
    assert.equal(await q.getByRole('dialog').count(), 0)
    console.log(role, list.length, 'pages')
    await q.close()
  }
  await visit(p, '会员业务', '用户管理', 1330)
  assert.equal(await p.locator('main > .title').count(), 0)
  await p.setViewportSize({ width: 390, height: 830 })
  const grid = p.locator('.recordGrid')
  const op = button(grid, '操作').first()
  await op.waitFor()
  assert.equal(await p.locator('.tableNav').count(), 0)
  await p.locator('.recordGrid.byRow td[data-title="邮箱"]').first().waitFor()
  await button(grid, '更多信息').first().click()
  await grid.locator('[data-title="设备数"]').first().waitFor()
  assert.ok(
    await grid.evaluate(
      (el) =>
        el.scrollWidth <= el.clientWidth + 1 &&
        [...el.querySelectorAll('tbody tr:first-child td')].every(
          (td) => td.clientWidth > 0 && td.scrollWidth <= td.clientWidth + 1,
        ),
    ),
  )
  await op.click()
  await p.keyboard.press('Escape')
  await grid.locator('button[data-record]').first().click()
  await button(p.getByRole('dialog'), '关闭').click()
  await p.setViewportSize({ width: 900, height: 830 })
  // A mobile card retains its visually hidden header. Wait for the scrollable
  // table to finish the media-query transition before measuring the sticky cell.
  await p.locator('.recordGrid:not(.byRow)[data-more-right] th.pinned').waitFor()
  const first = (await op.boundingBox()).x
  await grid.evaluate((el) => (el.scrollLeft = el.scrollWidth))
  await p.locator('.recordGrid:not([data-more-right]) th.pinned').waitFor()
  assert.ok(Math.abs((await op.boundingBox()).x - first) < 1)
  assert.ok(
    await grid.evaluate((el) => {
      el.scrollLeft = 180
      return el.scrollLeft > 0
    }),
  )
  assert.ok(Math.abs((await op.boundingBox()).x - first) < 1)
  await op.click()
  await p.keyboard.press('Escape')
  await grid.locator('button[data-record]').first().click()
  await button(p.getByRole('dialog'), '关闭').click()
  await p.setViewportSize({ width: 1330, height: 862 })
  await p.locator('.listFilter > button').first().click()
  await p.getByLabel('欲检索内容').fill('support@example.invalid')
  await button(p, '检索').click()
  await button(grid, 'support@example.invalid').first().waitFor()
  await button(p, '批量操作').click()
  const batch = p.getByRole('dialog', { name: '批量管理用户' })
  await batch.getByText('排除原因：员工 1 人').waitFor()
  await batch.getByLabel('批量操作类型').selectOption('mail')
  await button(batch, '全选').click()
  assert.ok(await batch.getByRole('checkbox', { name: 'support@example.invalid' }).isChecked())
  await batch.getByLabel('批量操作类型').selectOption('suspend')
  assert.equal(await batch.getByRole('checkbox').count(), 0)
  await p.keyboard.press('Escape')
  await batch.waitFor({ state: 'hidden' })
  await button(grid, 'support@example.invalid').first().click()
  const drawer = p.getByRole('dialog', { name: '用户详情' })
  await drawer.getByText('后台权限', { exact: true }).waitFor({ timeout: 20000 })
  assert.equal(await drawer.getByRole('switch', { name: '是否员工' }).isChecked(), true)
  await drawer.getByRole('switch', { name: '是否管理员' }).check()
  await button(drawer, '保存权限并结束该用户的后台会话').click()
  await drawer.waitFor({ state: 'hidden' })
  await button(grid, 'support@example.invalid').first().click()
  await drawer.getByRole('switch', { name: '是否管理员' }).uncheck()
  await button(drawer, '保存权限并结束该用户的后台会话').click()
  await drawer.waitFor({ state: 'hidden' })
  {
    const dialog = p.getByRole('dialog')
    await visit(p, '内容与发布', '文档', 1330)
    await button(p, '新建文档').click()
    await dialog.getByLabel('标题', { exact: true }).fill('测试分类回填')
    await dialog.locator('.guideSource').fill('新建分类不能清空文稿。')
    await button(dialog, '新建分类').click()
    await dialog.getByLabel('分类名称').fill('装机帮助')
    assert.ok(await button(dialog, '保存内容').isDisabled())
    await dialog.getByLabel('分类名称').press('Enter')
    await dialog.getByLabel('分类名称').waitFor({ state: 'hidden' })
    assert.equal(await dialog.getByLabel('文档分类').inputValue(), '装机帮助')
    assert.equal(await dialog.getByLabel('标题', { exact: true }).inputValue(), '测试分类回填')
    assert.equal(await dialog.locator('.guideSource').inputValue(), '新建分类不能清空文稿。')
    await Promise.all([p.waitForEvent('dialog'), p.keyboard.press('Escape')])
    await dialog.waitFor({ state: 'hidden' })
    await p.getByRole('button', { name: '分类管理', exact: true }).click()
    await p.getByRole('button', { name: '新建分类', exact: true }).click()
    await p.locator('dialog input[name=name]').fill('客户端')
    await p.getByRole('button', { name: '保存分类', exact: true }).click()
    await p.getByRole('dialog', { name: '新建分类' }).waitFor({ state: 'hidden' })
    await p.locator('.guideCategory').filter({ hasText: '客户端' }).first().waitFor()
    await p.keyboard.press('Escape')
    await dialog.waitFor({ state: 'hidden' })
    await button(p, '新建文档').click()
    await p.locator('dialog select').first().selectOption({ label: '客户端' })
    await dialog.getByLabel('标题', { exact: true }).fill('客户端安装帮助')
    await dialog
      .locator('.guideSource')
      .fill(
        '    <div>\n\n    <p><strong>请从官网选择安装包。</strong></p>\n    <script>window.badGuide=true</script></div>',
      )

    await button(dialog, '保存内容').click()
    await p.locator('tr:has(.docTitle)').filter({ hasText: '客户端安装帮助' }).waitFor()
    const feedback = p.locator('.toast').filter({ hasText: '内容已保存' })
    await feedback.waitFor()
    assert.ok(await feedback.evaluate((el) => el.getBoundingClientRect().top > innerHeight / 2))
    const visibility = p.getByRole('switch', { name: '客户端安装帮助 显示' })
    assert.equal(await visibility.isChecked(), false)
    await visibility.click()
    await p.locator('tr:has(.docTitle) input[role=switch]:checked').first().waitFor()

    await visit(p, '在线客服', '快捷回复', 1330)
    await button(p, '新建回复').click()
    await dialog.locator('textarea').fill('如何安装客户端')
    await button(dialog, '引用已发布文档').click()
    const select = p.getByRole('dialog', { name: '引用已发布文档' })
    await select.locator('button').filter({ hasText: '客户端安装帮助' }).click()
    await select.waitFor({ state: 'hidden' })
    const url = (await dialog.locator('textarea').inputValue()).split('\n').at(-1)
    assert.ok(url.startsWith(web + '/#/site?guide='))
    await dialog.getByLabel('发布此版本').check()
    await button(dialog, '保存内容').click()
    await p.locator('.replyGrid strong').filter({ hasText: '如何安装客户端' }).waitFor()
    const publicPage = await browser.newPage({ locale: 'zh-CN' })
    await publicPage.route('**/*', (r) =>
      new URL(r.request().url()).origin === web ? r.continue() : r.abort(),
    )
    await publicPage.goto(url)
    const reader = publicPage.getByRole('region', { name: '使用文档', exact: true })
    await reader.getByRole('heading', { name: '客户端安装帮助' }).waitFor()
    assert.equal(await publicPage.getByRole('dialog').count(), 0)
    await reader
      .locator('strong')
      .filter({ hasText: '请从官网选择安装包。' })
      .waitFor({ timeout: 6000 })
    assert.equal(await reader.locator('script').count(), 0)
    await publicPage.close()
    await visit(p, '内容与发布', '文档', 1330)
    const entry = p.locator('tr:has(.docTitle)').filter({ hasText: '客户端安装帮助' }).first()
    await chooseAction(entry, '编辑')
    await dialog.getByText(/关联快捷回复 1 条/).waitFor()
    await button(dialog, '关闭').click()
    const toggle = entry.getByRole('switch')
    await toggle.click()
    const warning = p.getByRole('dialog', { name: '确认文档下架影响' })
    await warning.waitFor()
    await button(warning, '取消').click()
    assert.equal((await p.request.get(web + '/v1/public/guides/' + url.split('=').at(-1))).status(), 200)
    await toggle.click()
    await button(warning, '确认下架').click()
    await dialog.waitFor({ state: 'hidden' })
    await entry.locator('input[role=switch]:not(:checked)').waitFor()
    assert.equal((await p.request.get(web + '/v1/public/guides/' + url.split('=').at(-1))).status(), 404)
    await visit(p, '在线客服', '快捷回复', 1330)
    await button(p, '检查文档与下载引用').click()
    await p
      .locator('.replyGrid')
      .getByText(/文档未在官网发布或已下架/)
      .waitFor()
    console.log(
      'PASS live guide, shared reply, public URL, cancel and confirm impact, withdrawn warning',
    )
  }
  {
    const dialog = p.getByRole('dialog')
    await p.route('**/v1/admin/backups', async (route) => {
      const response = await route.fetch()
      await route.fulfill({ response, json: { ...(await response.json()), transfer: true } })
    })
    await visit(p, '系统设置', '数据库备份', 1330)
    await button(p, '绑定 Google Drive').click()
    const cmd = await dialog.getByLabel('授权命令', { exact: true }).inputValue()
    assert.deepEqual(JSON.parse(Buffer.from(cmd.split(' ').at(-1), 'base64').toString()), {
      scope: 'drive.file',
    })
    assert.equal(await dialog.locator('input[name=authorization]').getAttribute('type'), 'password')
    assert.equal(await dialog.getByText('回调地址').count(), 0)
    await dialog.locator('input[name=authorization]').fill('invalid')
    await button(dialog, '验证并绑定').click()
    await p.getByText('请粘贴完整的 rclone 授权结果，不要粘贴网页地址。', { exact: true }).waitFor()
    await button(dialog, '关闭').click()
    await p.unroute('**/v1/admin/backups')
    console.log('PASS local rclone binding command, masked input and malformed token')
    await button(p, '高级设置').click()
    await dialog.getByText('手动填写凭据').waitFor()
    assert.equal(await dialog.locator('input[name=secret]').isVisible(), false)
    await dialog
      .locator('input[type=file]')
      .setInputFiles({ name: 'invalid.json', mimeType: 'application/json', buffer: Buffer.from('{}') })
    await p.getByText('请选择 Google Web 应用的 OAuth 客户端 JSON 文件', { exact: true }).waitFor()
    await button(dialog, '关闭').click()
    console.log('PASS Drive advanced setup, hidden secret and invalid credentials import')
    await visit(p, '系统设置', '平台设置', 1330)
    const input = p.locator('input[name="website"]')
    assert.equal(await input.inputValue(), '')
    assert.equal(await button(p, '恢复上一版').count(), 0)
    await input.fill('https://website.example.invalid')
    await button(p, '预览 1 项变更').click()
    await checkDrawer(dialog)
    await button(dialog, '保存配置').click()
    await button(p, '恢复上一版').click()
    await checkDrawer(dialog)
    await dialog.getByText(/第 1 版的地址/).waitFor()
    await button(dialog, '关闭').click()
    assert.equal(await input.inputValue(), 'https://website.example.invalid')
    await button(p, '恢复上一版').click()
    await button(dialog, '确认恢复地址').click()
    await p.getByText(/部署配置 · 第 3 版/).waitFor()
    assert.equal(await input.inputValue(), '')
    await visit(p, '系统设置', '操作审计', 1330)
    await button(p, '过滤器').first().click()
    await dialog.getByLabel('字段名').selectOption('target')
    await dialog.getByLabel('欲检索内容').fill('platform_origins')
    await button(dialog, '检索').click()
    const row = p.locator('.recordGrid tbody tr').filter({ hasText: 'platform_origins' }).first()
    await row.getByText('保存接入地址').waitFor()
    await row.getByText('演练 manager', { exact: true }).waitFor()
    assert.equal(await row.getByText(/POST \/v1\/admin/).count(), 0)
    assert.equal(await button(row, '操作').count(), 0)
    await button(row, '详情').click()
    await checkDrawer(dialog)
    await dialog.getByText('操作者标识', { exact: true }).first().waitFor()
    await dialog.getByText('POST /v1/admin/settings', { exact: true }).waitFor()
    await dialog.getByText(/变更前.*https:\/\/website\.example\.invalid/).waitFor()
    await capture(p, '接入地址审计-1330')
    await button(dialog, '关闭').click()
    await button(p, '清除筛选条件').click()
    await p.locator('.currentFilters').waitFor({ state: 'hidden' })
    console.log('PASS settings preview, rollback, audit diff, quick clear')
  }
  assert.deepEqual(errors, [])
  console.log(
    'Workspace passed. Administrator and employee, all pages, responsive navigation, legacy link, publishing.',
  )
} finally {
  await browser.close()
}
