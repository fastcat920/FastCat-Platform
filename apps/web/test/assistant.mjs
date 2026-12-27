import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { zipSync, strToU8 } from 'fflate'
const base = process.argv[2]
assert.match(base, /^https:\/\/127\.0\.0\.1:\d+$/)
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
const errors = []
const button = (p, name) => p.getByRole('button', { name, exact: true })
const click = (p, name) => button(p, name).click()
const drawer = (p, name) => p.getByRole('dialog', { name, exact: true })
const confirmDiscard = async (p, action, accept = true) => {
  const decision = p.waitForEvent('dialog').then(async (d) => {
    assert.equal(d.type(), 'confirm')
    assert.equal(d.message(), '有未保存的修改，确定放弃并关闭？')
    if (accept) await d.accept()
    else await d.dismiss()
  })
  await Promise.all([decision, action()])
}
const act = async (p, row, name) => {
  await click(p.locator('tbody tr').filter({ hasText: row }), '操作')
  await click(p.locator('.optionList:popover-open'), name)
}
const login = async (role, width) => {
  const p = await browser.newPage({
    ignoreHTTPSErrors: true,
    locale: 'zh-CN',
    viewport: { width, height: 860 },
    serviceWorkers: 'block',
  })
  p.setDefaultTimeout(7500)
  p.on('pageerror', (e) => {
    errors.push(e.message)
    console.error(e.message)
  })
  p.on('response', (r) => {
    if (r.status() >= 400) {
      const msg = r.status() + ' ' + new URL(r.url()).pathname
      errors.push(msg)
      console.error(msg)
    }
  })
  await p.route('**/*', (r) => (new URL(r.request().url()).origin === base ? r.continue() : r.abort()))
  await p.goto(base + '/#/console/' + (role === 'aieditor' ? 'models' : 'desk'))
  await p.locator('[name=email]').fill(role + '@example.invalid')
  await p.locator('[name=password]').fill('Dedicated-test-only-' + role)
  await click(p, '登录')
  await p.locator('.sectionBar').waitFor()
  return p
}
const shot = async (p, name) => {
  await p.screenshot({ path: '../../build/ui/assistant-' + name + '.png', animations: 'disabled' })
  assert.ok(
    await p.evaluate(
      () =>
        document.documentElement.scrollWidth <= innerWidth &&
        [...document.querySelectorAll('dialog[open]')].every(
          (e) => e.scrollWidth <= e.clientWidth + 1 && e.classList.contains('sidePanel'),
        ),
    ),
    name,
  )
}
const row = (p, name) => p.locator('tbody tr').filter({ hasText: name }).first()
const pdf = () => {
  const data = 'BT /F1 14 Tf 20 60 Td (FastCat sample) Tj ET'
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 100] /Contents 5 0 R /Resources << /Font << /F1 4 0 R >> >> >>',
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
    '<< /Length ' + data.length + ' >>\nstream\n' + data + '\nendstream',
  ]
  let text = '%PDF-1.4\n'
  const offsets = []
  for (const [i, o] of objects.entries()) {
    offsets.push(String(text.length).padStart(10, '0'))
    text += i + 1 + ' 0 obj\n' + o + '\nendobj\n'
  }
  const start = text.length
  text +=
    'xref\n0 6\n0000000000 65535 f \n' +
    offsets.map((n) => n + ' 00000 n \n').join('') +
    'trailer\n<< /Root 1 0 R /Size 6 >>\nstartxref\n' +
    start +
    '\n%%EOF\n'
  return Buffer.from(text)
}
let p
try {
  p = await login('aieditor', 1360)
  await click(p, '添加模型服务')
  let panel = drawer(p, '添加模型服务')
  await panel.getByLabel('常用服务').selectOption('DeepSeek')
  assert.equal(await panel.getByLabel('基础地址').inputValue(), 'https://api.deepseek.com/v1')
  assert.equal(await panel.getByLabel('首个对话模型').inputValue(), 'deepseek-chat')
  await panel.getByLabel('常用服务').selectOption('')
  await panel.getByLabel('服务名称').fill('隔离测试')
  await panel.getByLabel('基础地址').fill('https://lab.example.invalid/v1')
  await panel.getByLabel('API 密钥').fill('browser-test-only')
  await panel.getByLabel('首个对话模型').fill('local-chat')
  await click(panel, '保存')
  await row(p, '隔离测试').waitFor()
  await act(p, '隔离测试', '连接配置')
  panel = drawer(p, '连接配置')
  assert.equal(await panel.getByLabel('API 密钥').inputValue(), '')
  await click(panel, '取消')
  await click(p, '添加模型')
  panel = drawer(p, '添加模型')
  await click(panel, '获取模型列表')
  await panel.getByLabel('常用模型与服务返回的模型').selectOption('local-spare')
  await click(panel, '保存')
  await row(p, 'local-spare').waitFor()
  await act(p, 'local-chat', '测试连接')
  await p.getByText(/local-chat 连接成功/).waitFor()
  await click(p, '添加模型')
  panel = drawer(p, '添加模型')
  await panel.getByLabel('模型类型').selectOption('embedding')
  await panel.getByLabel('模型标识', { exact: true }).fill('knowledge-vector')
  await click(panel, '保存')
  await row(p, 'knowledge-vector').waitFor()
  await shot(p, 'models')
  await click(p, '知识库')
  await click(p, '新建知识库')
  panel = drawer(p, '新建知识库')
  await panel.getByLabel('知识库名称').fill('会员指南')
  await panel.getByLabel('检索模式').selectOption('hybrid')
  await panel.locator('select[name=embedding]').waitFor()
  await click(panel, '保存')
  await click(p, '管理知识库')
  await click(drawer(p, '管理知识库'), '编辑')
  panel = drawer(p, '编辑知识库')
  const description = panel.getByLabel('说明')
  await description.fill('临时编辑')
  await confirmDiscard(p, () => p.keyboard.press('Escape'), false)
  assert.equal(await description.inputValue(), '临时编辑')
  await confirmDiscard(p, () => p.keyboard.press('Escape'))
  await panel.waitFor({ state: 'hidden' })
  await drawer(p, '管理知识库').waitFor()
  await p.keyboard.press('Escape')
  await click(p, '添加知识')
  panel = drawer(p, '添加知识')
  await click(panel, 'GitHub 项目')
  await panel.getByLabel('公开仓库地址').fill('https://github.com/example/project')
  assert.equal(await panel.getByLabel('文件路径').inputValue(), 'README.md')
  await p.route('**/v1/admin/support/ai/source', (r) =>
    r.fulfill({
      json: {
        name: 'example/project',
        body: '知识库预览',
        source: 'https://github.com/example/project/tree/' + 'a'.repeat(40),
      },
    }),
  )
  await click(panel, '导入并替换正文')
  await p.waitForFunction(
    () => document.querySelector('dialog[open] input[name=enabled]')?.checked === false,
  )
  assert.equal(await panel.getByLabel('启用并允许检索').isChecked(), false)
  await confirmDiscard(p, () => click(panel, '取消'))
  await panel.waitFor({ state: 'hidden' })
  await click(p, '添加知识')
  panel = drawer(p, '添加知识')
  await click(panel, '文件导入')
  const file = panel.getByLabel('选择文件')
  const docx = zipSync({
    'word/document.xml': strToU8(
      '<w:document xmlns:w="urn:test"><w:p><w:t>文档测试</w:t></w:p></w:document>',
    ),
  })
  await file.setInputFiles({
    name: 'guide.docx',
    mimeType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    buffer: Buffer.from(docx),
  })
  await p.waitForFunction(() => document.querySelector('dialog[open] textarea')?.value === '文档测试')
  await file.setInputFiles({ name: 'guide.pdf', mimeType: 'application/pdf', buffer: pdf() })
  await p.waitForFunction(
    () => document.querySelector('dialog[open] textarea')?.value === 'FastCat sample',
  )
  await file.setInputFiles({
    name: 'guide.md',
    mimeType: 'text/markdown',
    buffer: Buffer.from('注册赠送套餐，七天有效。'),
  })
  await p.waitForFunction(() =>
    document.querySelector('dialog[open] textarea')?.value.includes('七天有效'),
  )
  await panel.getByLabel('标题').fill('注册赠送')
  assert.equal(await panel.getByLabel('启用并允许检索').isChecked(), false)
  await panel.getByLabel('启用并允许检索').check()
  await click(panel, '保存')
  await row(p, '注册赠送').waitFor()
  await click(p, '导入问答')
  panel = drawer(p, '导入问答')
  await panel.getByLabel('问答内容').fill('question,answer\n如何续费,在商店下单')
  assert.equal(await panel.getByLabel(/导入后启用/).isChecked(), false)
  await panel.getByLabel(/导入后启用/).check()
  await click(panel, '导入')
  await row(p, '如何续费').waitFor()
  await click(p, '管理知识库')
  await click(drawer(p, '管理知识库'), '建立索引')
  await click(drawer(p, '建立索引'), '确认建立索引')
  await drawer(p, '管理知识库')
    .getByText(/已索引 2 \/ 2/)
    .waitFor()
  await p.keyboard.press('Escape')
  await shot(p, 'knowledge')
  await click(p, '检索测试')
  panel = drawer(p, '检索测试')
  await panel.getByLabel('检索方式').selectOption('configured')
  await panel.getByLabel('测试问题').fill('注册赠送')
  await click(panel, '检索')
  await panel.locator('summary').first().click()
  await panel.getByText(/七天有效/).waitFor()
  await p.keyboard.press('Escape')
  await click(p, 'AI 助手')
  assert.equal(await p.getByText(/工作流|工具集成|技能与设备/).count(), 0)
  await click(p, '创建智能体')
  panel = drawer(p, '创建智能体')
  await panel.getByLabel('名称', { exact: true }).fill('会员助手')
  await panel.getByLabel('职业 / 角色').fill('会员客服')
  assert.equal(await panel.locator('[name=wait]').inputValue(), '3')
  await panel.locator('[name=turns]').fill('6')
  await panel.locator('[name=wait]').fill('2')
  await panel.getByLabel('服务指令').fill('按会员指南回答，遇到不确定的信息请提醒人工核实。')
  await panel.getByLabel('知识范围').selectOption('selected')
  assert.ok(await button(panel, '保存').isDisabled())
  await panel.getByLabel('会员指南').check()
  await panel.getByLabel('备用对话模型').selectOption({ index: 1 })
  await shot(p, 'editor')
  await click(panel, '保存')
  await row(p, '会员助手').waitFor()
  await act(p, '会员助手', '编辑')
  panel = drawer(p, '编辑智能体')
  assert.equal(await panel.locator('[name=turns]').inputValue(), '6')
  assert.equal(await panel.locator('[name=wait]').inputValue(), '2')
  await p.keyboard.press('Escape')
  await act(p, '会员助手', '调试')
  panel = drawer(p, '调试智能体')
  // This collection is staff-only. Test scoped internal retrieval explicitly.
  assert.equal(await panel.getByLabel(/调试模式/).inputValue(), 'yes')
  await panel.getByLabel(/调试模式/).selectOption('no')
  await panel.getByLabel('测试问题').fill('注册赠送')
  await click(panel, '开始调试')
  await panel.getByText('请在七天内使用赠送套餐。').waitFor()
  await shot(p, 'debug')
  await p.keyboard.press('Escape')
  await click(p, '模型管理')
  await click(p, '模型目录')
  await act(p, 'local-chat', '编辑')
  panel = drawer(p, '编辑模型')
  await panel
    .getByText(/智能体主模型|智能体备用模型/)
    .first()
    .waitFor()
  await panel.getByLabel('启用模型', { exact: true }).uncheck()
  await panel.getByLabel('替代模型', { exact: true }).selectOption({ index: 1 })
  await click(panel, '测试替代模型')
  await panel.getByText(/连接成功/).waitFor()
  assert.equal(await panel.getByLabel(/确认停用/).isChecked(), false)
  await confirmDiscard(p, () => click(panel, '取消'))
  await panel.waitFor({ state: 'hidden' })
  await click(p, '调用记录')
  await p.getByText(/按服务返回值统计/).waitFor()
  await click(p, 'AI 助手')
  await p.setViewportSize({ width: 390, height: 824 })
  await p.emulateMedia({ colorScheme: 'dark' })
  await shot(p, 'agents-mobile')
  await click(p, '知识库')
  await click(p, '更多')
  await click(p.locator('.optionList:popover-open'), '管理知识库')
  await drawer(p, '管理知识库').waitFor()
  await shot(p, 'groups-mobile')
  await p.keyboard.press('Escape')
  await p.goto(base + '/#/console/members')
  await button(p, '注册设置').waitFor()
  await shot(p, 'members-mobile')
  await click(p, '更多')
  await click(p.locator('.optionList:popover-open'), '批量操作')
  await drawer(p, '批量管理用户').waitFor()
  await p.setViewportSize({ width: 1250, height: 800 })
  await drawer(p, '批量管理用户').waitFor()
  await p.keyboard.press('Escape')
  await p.close()
  p = await login('aidesk', 1310)
  assert.equal(await button(p, '模型管理').count(), 0)
  await button(p, '预览会话').first().click()
  await click(p, '接单')
  await p.getByLabel('消息', { exact: true }).fill('您好')
  await click(p, 'AI 草稿')
  panel = drawer(p, 'AI 草稿')
  await panel.getByLabel('选择智能体').waitFor()
  await panel.getByLabel('问题摘要').fill('注册赠送')
  await click(panel, '生成草稿')
  await panel.getByLabel('编辑回复').waitFor()
  assert.equal(await panel.getByLabel('编辑回复').inputValue(), '请在七天内使用赠送套餐。')
  await shot(p, 'draft')
  await click(panel, '追加到草稿')
  assert.equal(
    await p.getByLabel('消息', { exact: true }).inputValue(),
    '您好\n请在七天内使用赠送套餐。',
  )
  await click(p, '知识库')
  await row(p, '注册赠送').waitFor()
  assert.equal(await button(p, '管理知识库').count(), 0)
  assert.equal(await button(p, '添加知识').count(), 0)
  await click(p, '快捷回复')
  await click(p, '新建分类')
  panel = drawer(p, '新建分类')
  await panel.getByLabel('分类名称').fill('网络帮助')
  await click(panel, '保存分类')
  await button(p, '网络帮助').waitFor()
  await click(p, '新建回复')
  panel = drawer(p, '新建回复')
  assert.equal(await panel.getByLabel('回复分类').inputValue(), '网络帮助')
  assert.equal(await panel.locator('input[name=title]').count(), 0)
  await panel.locator('textarea[name=body]').fill('请先查看线路列表')
  await click(panel, '保存内容')
  await panel.waitFor({ state: 'hidden' })
  await p
    .locator('.replyGrid strong')
    .getByText('请先查看线路列表', { exact: true })
    .or(p.locator('.replyGrid strong').filter({ hasText: '请先查看线路列表' }))
    .first()
    .waitFor()
  assert.deepEqual(errors, [])
  console.log(
    'PASS services, discovery, PDF, DOCX, Markdown, QA, scoped retrieval, agent debug, desk draft, role isolation and responsive drawers',
  )
} catch (e) {
  if (p && !p.isClosed())
    await p.screenshot({ path: '../../build/ui/assistant-failure.png', animations: 'disabled' })
  throw e
} finally {
  await browser.close()
}
