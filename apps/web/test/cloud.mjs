import { chooseAction } from './row-action.mjs'
import assert from 'node:assert/strict'
import { confirmDiscard } from './confirm-discard.mjs'
import { chromium } from 'playwright-core'
import { readFile } from 'node:fs/promises'
const base = process.argv[2]
assert.match(base, /^https:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const p = await browser.newPage({
  colorScheme: 'dark',
  locale: 'zh-CN',
  ignoreHTTPSErrors: true,
  viewport: { width: 1440, height: 900 },
  serviceWorkers: 'block',
})
p.setDefaultTimeout(7000)
const errors = []
p.on('pageerror', (e) => {
  console.error(e.stack)
  errors.push(e.message)
})
p.on('console', (m) => {
  if (m.type() === 'error') {
    errors.push(m.text().slice(0, 100))
    console.error(m.text().slice(0, 100))
  }
})
p.on('response', async (r) => {
  if (r.status() >= 400) {
    errors.push(new URL(r.url()).pathname)
    console.error(r.status(), new URL(r.url()).pathname, (await r.json().catch(() => ({}))).message)
  }
})
const root = p.locator('.cloudResources')
const drawer = root.locator('#dialog[open]')
const button = (parent, name) => parent.getByRole('button', { name, exact: true })
const click = (name, parent = root) => button(parent, name).first().click()
const tab = async (name) => {
  console.log('tab', name)
  await click(name, p.locator('.sectionBar'))
  await root.locator('#app[aria-busy="false"]').waitFor()
}
const shot = async (name) => {
  await p.waitForTimeout(230)
  await p.screenshot({ path: '../../build/ui/cloud-' + name + '.png', animations: 'disabled' })
  const result = await root.evaluate((node) => {
    const d = node.shadowRoot.querySelector('dialog[open]')
    const bounds = d?.getBoundingClientRect()
    return {
      body: document.documentElement.scrollWidth - innerWidth,
      drawer: d
        ? [
            Math.round(bounds.right - innerWidth),
            Math.round(bounds.top),
            Math.round(bounds.bottom - innerHeight),
            d.scrollWidth - d.clientWidth,
          ]
        : [0, 0, 0, 0],
    }
  })
  assert.deepEqual(result, { body: 0, drawer: [0, 0, 0, 0] }, name)
}
const op = async (text, action) => {
  const row = root.locator('tr').filter({ hasText: text }).first()
  await chooseAction(row, action)
}
const fill = (name, value) => drawer.locator('[name=' + name + ']').fill(value)
const ready = () => drawer.waitFor({ state: 'hidden' })
const select = async (account) =>
  root.locator('#resource-form select[name=account_id]').selectOption(String(account))
try {
  await p.route('**/*', (r) => (new URL(r.request().url()).origin === base ? r.continue() : r.abort()))
  await p.goto(base + '/#/console/cloud')
  await p.locator('[name=email]').fill('cloudmanager@example.invalid')
  await p.locator('[name=password]').fill('Dedicated-test-only-cloudmanager')
  await click('登录', p)
  await root.locator('#app[aria-busy="false"]').waitFor()
  await shot('empty')
  await click('工作台', p.locator('nav'))
  await click('告警中心', p.locator('.sectionBar'))
  await click('测试主机 A', p)
  const opsDrawer = p.getByRole('dialog')
  await opsDrawer.getByText('运维巡检 + 通知监控', { exact: true }).waitFor()
  await click('确认收到', opsDrawer)
  await opsDrawer.getByText('已确认未恢复', { exact: true }).waitFor()
  await p.keyboard.press('Escape')
  await click('节点异常 B', p)
  await opsDrawer.getByText(/部分入口异常，其他可用/).waitFor()
  await p.keyboard.press('Escape')
  await click('任务中心', p.locator('.sectionBar'))
  await click('变更流量调度', p)
  await opsDrawer.getByText('已停止', { exact: true }).waitFor()
  await click('查看审计记录', opsDrawer)
  await p.getByText('共 1 条', { exact: true }).waitFor()
  await p.goBack()
  await opsDrawer.getByText('已停止', { exact: true }).waitFor()
  await p.reload()
  await opsDrawer.getByText('已停止', { exact: true }).waitFor()
  await p.keyboard.press('Escape')
  await opsDrawer.waitFor({ state: 'hidden' })
  await click('云资源', p.locator('nav'))
  await root.locator('#app[aria-busy="false"]').waitFor()
  console.log('PASS merged alert, partial task, scoped audit, restored drawer')
  for (const [label, provider] of [
    ['华东生产', 'aliyun'],
    ['公共域名', 'cloudflare'],
  ]) {
    await click('添加云账号')
    await drawer.waitFor()
    await drawer.locator('[name=provider]').selectOption(provider)
    await fill('name', label)
    if (provider === 'aliyun') {
      await fill('key', 'mock-id')
      await fill('secret', 'mock-secret')
      await shot('account')
    } else {
      assert.equal(await drawer.locator('[name=key]').isVisible(), false)
      await fill('token', 'mock-cf')
    }
    await click('保存', drawer)
    await ready()
    await root.getByText(label, { exact: true }).waitFor()
  }
  await shot('accounts')
  await click('校验', root.locator('.account-card').filter({ hasText: '公共域名' }))
  await click('开始校验', drawer)
  await ready()
  await root.getByText(/最近校验.*CF 解析.*通过/).waitFor()
  await click('过滤器')
  await fill('keyword', '华东')
  await click('应用', drawer)
  await ready()
  await root.getByText('公共域名', { exact: true }).waitFor({ state: 'hidden' })
  const scrollLock = () => p.evaluate(() => getComputedStyle(document.documentElement).overflowY)
  const originalScroll = await scrollLock()
  await click('添加云账号')
  await fill('name', '未保存')
  assert.equal(await scrollLock(), 'hidden')
  await drawer.locator('input[name=name]').click()
  assert.equal(await drawer.locator('input[name=name]').inputValue(), '未保存')
  await confirmDiscard(p, () => p.mouse.click(70, 174), false)
  assert.equal(await drawer.locator('input[name=name]').inputValue(), '未保存')
  await confirmDiscard(p, () => p.mouse.click(70, 174))
  await ready()
  assert.ok(p.url().endsWith('/#/console/cloud'))
  assert.equal(await scrollLock(), originalScroll)
  assert.equal(await root.getByText('公共域名', { exact: true }).isVisible(), false)
  await click('清空')
  await click('查看资源')
  await root.getByText('杭州入口').waitFor()
  await op('杭州入口', '重启')
  await drawer.waitFor()
  await click('取消', drawer)
  await shot('servers')
  await click('关联服务器')
  const linked = p.getByRole('dialog')
  await button(linked, '接入新服务器').waitFor()
  await click('接入新服务器', linked)
  await linked.getByText(/将同时关联/).waitFor()
  assert.equal(await linked.locator('input[name=name]').inputValue(), '杭州入口')
  await p.keyboard.press('Escape')
  await linked.waitFor({ state: 'hidden' })
  await p.goBack()
  await root.locator('#resource-form').waitFor()
  await tab('对象存储')
  await select(1)
  await click('查询')
  await op('bucket-one', '打开')
  await root.getByText('sample.bin', { exact: true }).waitFor()
  await op('sample.bin', '文件引用')
  await drawer.getByText(/配置分发引用/).waitFor()
  await click('关闭', drawer)
  const download = p.waitForEvent('download')
  await op('sample.bin', '下载')
  const file = await download
  assert.equal((await readFile(await file.path())).toString(), 'fixture\x00object')
  await click('上传文件')
  await drawer.locator('[type=file]').setInputFiles({
    name: 'sample.bin',
    mimeType: 'application/octet-stream',
    buffer: Buffer.alloc(600000, 90),
  })
  await click('上传并确认覆盖', drawer)
  await ready()
  await shot('storage')
  for (const [key, id, domain, ip] of [
    ['云解析', 1, 'example.net', '192.0.2.13'],
    ['CF 解析', 2, 'example.org', '192.0.2.12'],
  ]) {
    await tab(key)
    await select(id)
    await op(domain, '管理解析')
    const filter = root.getByRole('searchbox', { name: '筛选本页' })
    await filter.fill('nomatch')
    assert.equal(await root.locator('tbody tr:visible').count(), 0)
    await filter.fill(ip)
    await op(ip, '编辑')
    await shot('dns-' + id)
    await click('预览变更', drawer)
    await drawer.getByText('变更后', { exact: true }).waitFor()
    if (id === 1)
      await drawer
        .getByText(/节点地址/)
        .first()
        .waitFor()
    if (id === 2) await drawer.getByText(/目标端口和传输协议/).waitFor()
    await shot('dns-review-' + id)
    await fill('value', '192.0.2.55')
    assert.equal(await button(drawer, '确认保存').count(), 0)
    await fill('value', ip)
    await click('预览变更', drawer)
    await click('确认保存', drawer)
    await ready()
    await root.getByText(/厂商回读一致/).waitFor()
    await op(ip, '删除')
    await drawer.getByText('将删除这条记录').waitFor()
    await click('取消', drawer)
  }
  await tab('流量调度')
  await select(1)
  await click('查询')
  await root.getByText('gtm.example.net').first().waitFor()
  await shot('gtm')
  await op('gtm.example.net', '面板关联')
  await drawer.getByText(/当前阿里云账号维护/).waitFor()
  await click('关闭', drawer)
  await op('gtm.example.net', '删除')
  await drawer.getByText(/查询范围.*gtm.example.net/).waitFor()
  await click('取消', drawer)
  await op('gtm.example.net', '可视化配置')
  await root.locator('.gtm-workbench').waitFor()
  await shot('gtm-graph')
  await click('返回列表')
  await click('地址池')
  await root.getByText('杭州地址池', { exact: true }).first().waitFor()
  await click('创建地址池')
  const poolDrawer = root.locator('#gtm-drawer[open]')
  await poolDrawer.locator('#gtm-editor-form').waitFor()
  await shot('gtm-drawer')
  // The backdrop must respect the GTM editor's unsaved-change guard, even
  // when a second dialog covers the first one inside the cloud shadow root.
  const poolName = poolDrawer.locator('[data-gtm-path*="AddressPoolName"] input').first()
  await poolName.fill('测试地址池')
  await poolDrawer.locator('button[type=submit]').first().click()
  await drawer.getByText('预览调度变更').waitFor()
  await drawer.getByText('测试地址池', { exact: true }).first().waitFor()
  await shot('gtm-change-review')
  await click('取消', drawer)
  await ready()
  await p.mouse.click(70, 174)
  await drawer.getByText('确认放弃修改').waitFor()
  await p.mouse.click(70, 174)
  await ready()
  assert.equal(await poolName.inputValue(), '测试地址池')
  assert.equal(await scrollLock(), 'hidden')
  await poolDrawer.locator('[data-action="gtm.inspector.close"]').first().click()
  await click('继续', drawer)
  await poolDrawer.waitFor({ state: 'hidden' })
  assert.equal(await scrollLock(), originalScroll)
  await click('地址')
  await root.getByText('192.0.2.15', { exact: true }).first().waitFor()
  await click('探测模板')
  await root.getByText('连通性测试', { exact: true }).first().waitFor()
  await click('变更记录')

  await tab('证书监控')
  await click('提醒渠道')
  await click('添加渠道', drawer)
  await fill('name', '到期通知')
  await fill('chat_id', '-10012345')
  await fill('token', '123456:abcde12345abcde12345abcde12345')
  await click('保存', drawer)
  await drawer.getByText('到期通知', { exact: true }).waitFor()
  await click('完成', drawer)
  await click('添加监控')
  assert.match(await drawer.locator('select[name=channel_id]').innerText(), /到期通知/)
  await shot('cert')
  await click('取消', drawer)
  await op('edge.example.net', '关联与提醒')
  await drawer.getByText(/下次提醒.*到期前 14 天/).waitFor()
  await drawer
    .getByText(/节点地址/)
    .first()
    .waitFor()
  await drawer.getByText('面板关联 · 1 处').waitFor()
  await shot('cert-references')
  await click('查看关联告警', drawer)
  await opsDrawer
    .getByText(/edge\.example\.net/)
    .first()
    .waitFor()
  await p.goBack()
  await root.locator('#app[aria-busy="false"]').waitFor()
  console.log('PASS DNS filter, change review, provider receipt, certificate references and alert')
  await tab('自定义文件分发')
  assert.equal(await root.locator('[data-action="config.new"]').count(), 1)
  await click('新建草稿')
  await drawer.getByLabel('草稿来源').selectOption('template')
  await click('创建草稿', drawer)
  await root.locator('#config-form').waitFor()
  await click('新建草稿')
  assert.equal(await drawer.getByLabel('草稿来源').inputValue(), 'revision')
  await click('创建草稿', drawer)
  await root.locator('#config-form [name=summary]').waitFor()
  await ready()
  assert.match(await root.locator('#config-form [name=summary]').inputValue(), /基于 r\d+ 新建/)
  await shot('configs')
  await click('预览')
  await drawer.locator('[name=preview]').waitFor()
  await click('取消', drawer)
  await root.locator('[data-action="tree.add"][data-path="[]"]').click()
  await drawer.locator('select[name=type]').selectOption('boolean')
  await drawer.locator('#parameter-value input[type=checkbox]').waitFor()
  await confirmDiscard(p, () => click('取消', drawer))
  await drawer.waitFor({ state: 'hidden' })
  const summary = root.locator('#config-form [name=summary]')
  await summary.fill('保留修改')
  await click('新建草稿')
  await root.getByText('请先保存当前修订，再新建草稿。').waitFor()
  assert.equal(await summary.inputValue(), '保留修改')
  await click('云主机', p.locator('.sectionBar'))
  await drawer.getByText('确认放弃修改').waitFor()
  await click('取消', drawer)
  assert.equal(await summary.inputValue(), '保留修改')
  await click('云主机', p.locator('.sectionBar'))
  await click('继续', drawer)
  await root.locator('#resource-form').waitFor()
  await p.emulateMedia({ colorScheme: 'light' })
  await p.setViewportSize({ width: 390, height: 844 })
  for (const key of [
    '云账号',
    '云主机',
    '对象存储',
    '云解析',
    '流量调度',
    'CF 解析',
    '证书监控',
    '自定义文件分发',
  ]) {
    await tab(key)
    await shot(key + '-390')
    if (key === '云账号') {
      await click('添加云账号')
      await shot('add-mobile')
      await click('取消', drawer)
    }
  }
  assert.deepEqual(errors, [])
  console.log(
    'PASS cloud integration, provider fixtures, file transfer, certificate channels, revision guard, mobile and dark themes',
  )
} catch (e) {
  console.error(
    (
      await root
        .locator('#app')
        .innerText()
        .catch(() => '')
    ).slice(0, 240),
  )
  console.error(await root.locator('.dialog-error').allInnerTexts())
  await p.screenshot({ path: '../../build/ui/cloud-failure.png' })
  throw e
} finally {
  await browser.close()
}
