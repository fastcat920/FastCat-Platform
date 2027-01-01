import assert from 'node:assert/strict'
import { build } from 'esbuild'
import { chromium } from 'playwright-core'
import { chooseAction } from './row-action.mjs'

const { outputFiles } = await build({
  stdin: {
    contents: `
      import {createRoot} from 'react-dom/client'
      import {AdminTable} from './src/admin-table'
      import {RowActions} from './src/list-tools'
      import {table, dialogs, button} from './src/cloud/ui.js'
      import './src/style.css'
      const root = createRoot(document.getElementById('root'))
      function Remove() {return <button disabled>删除</button>}
      const actions = n => n === 0 ? '—' : <div className="operatorActions">
        <button onClick={()=> window.selected = n}>编辑</button>
        {n > 1 && <><Remove />{n > 2 && <button>复制</button>}</>}
        <button hidden>不可用</button>
      </div>
      window.draw = items => root.render(<div className="adminShell">
        <RowActions>{false}</RowActions>
        <AdminTable label="布局测试" rowKey={String} items={items} secondary={['状态']}
        columns={[['ID', String],['名称', n=>'记录'+n],['状态',()=>'已保存'],['操作',actions]]} />
      </div>)
      window.openCloud = () => {
        const headers = ['标题','操作']
        const html = table(headers,[['无','—']]) +
          table(headers,[['无','—'],['单个',button('重试')],['两个',button('查看')+button('编辑')],
          ['三个',button('查看')+button('编辑')+button('复制')]]) + table(['操作','时间'],[['历史动作','昨天']])
        dialogs(document.querySelector('#cloud')).modal('投递','',html,async()=>{})
      }
      window.draw([0])
    `,
    resolveDir: process.cwd(),
    loader: 'tsx',
  },
  jsx: 'automatic',
  bundle: true,
  write: false,
  outfile: 'actions.js',
  loader: { '.woff2': 'dataurl', '.png': 'dataurl', '.svg': 'dataurl' },
  define: {
    'import.meta.url': JSON.stringify('http://127.0.0.1/'),
    'process.env.NODE_ENV': '"production"',
  },
})
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome' })
try {
  const page = await browser.newPage({ viewport: { width: 1100, height: 820 } })
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  page.setDefaultTimeout(4500)
  await page.setContent(
    '<div id="root"></div><section id="cloud"><dialog id="dialog"></dialog></section>',
  )
  for (const file of outputFiles) {
    if (file.path.endsWith('.css')) await page.addStyleTag({ content: file.text })
    else await page.addScriptTag({ content: file.text })
  }
  const grid = page.locator('.recordGrid')
  await grid.waitFor()
  assert.deepEqual(await grid.locator('th').allTextContents(), ['ID', '名称', '状态'])
  assert.equal(await page.locator('.rowOptions, .rowButtons').count(), 0)
  await page.evaluate(() => window.draw([0, 1, 2, 3]))
  const rows = grid.locator('tbody tr')
  await rows.nth(3).waitFor()
  assert.equal(await grid.locator('.rowOptions').count(), 1)
  assert.equal(await grid.locator('.rowButtons').count(), 2)
  assert.equal(await rows.nth(0).locator('td').last().innerText(), '')
  assert.ok(await rows.nth(2).getByRole('button', { name: '删除' }).isDisabled())
  for (const n of [1, 2, 3]) {
    const row = rows.nth(n)
    if (n === 3) {
      await row.getByRole('button', { name: '操作' }).click()
      await row.getByRole('button', { name: '复制' }).waitFor()
    }
    await row.getByRole('button', { name: '编辑' }).click()
    assert.equal(await page.evaluate(() => window.selected), n)
  }
  await page.setViewportSize({ width: 375, height: 830 })
  await page.locator('.recordGrid.byRow').waitFor()
  assert.equal(await rows.nth(0).locator('td[data-title="操作"]').isVisible(), false)
  assert.ok(await rows.nth(0).locator('td[data-title="状态"]').isVisible())
  assert.ok(await rows.nth(2).getByRole('button', { name: '编辑' }).isVisible())
  await page.evaluate(() => window.draw([0]))
  await rows.nth(1).waitFor({ state: 'detached' })
  assert.equal(await grid.locator('th.pinned,td.pinned').count(), 0)
  await page.evaluate(() => window.openCloud())
  const tables = page.locator('#dialog table')
  assert.deepEqual(await tables.nth(0).locator('th').allTextContents(), ['标题'])
  assert.deepEqual(await tables.nth(2).locator('th').allTextContents(), ['操作', '时间'])
  const mixed = tables.nth(1).locator('tbody tr')
  assert.equal(await mixed.first().locator('td').last().innerText(), '')
  await chooseAction(mixed.nth(1), '重试')
  await chooseAction(mixed.nth(2), '编辑')
  await chooseAction(mixed.nth(3), '复制')
  assert.deepEqual(errors, [])
  console.log('PASS empty, mixed, nested, disabled and mobile row actions, cloud drawer and history')
} finally {
  await browser.close()
}
