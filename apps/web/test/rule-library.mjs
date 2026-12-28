import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { build } from 'esbuild'
const { outputFiles } = await build({
  stdin: {
    contents: `
 import {createRoot} from 'react-dom/client'
 import {RuleLibrary} from './src/rule-library'
 import {AppScope} from './src/ui'
 import './src/style.css'
 import './src/workspace.css'
 const state={candidate:[1,2,3].map(count=>({count,digest:'test',size:1024})),settings:{platform:'',percent:100,fetchAt:'04:00',publishAt:'04:30',weekly:true,check:true,day:1,notify:true}}
 window.actions=[]
 const api={request:async(path,body)=>{if(body)window.actions.push(body);return path.endsWith('/library')?{state,stats:[{revision:5,total:12,ready:8,failed:1}],history:[{manifest:{revision:5,files:state.candidate},percent:100,platform:''}],sources:['https://example.org']} : []}}
 createRoot(document.getElementById('root')).render(<AppScope.Provider value={{api,notify:()=>{},reload:()=>{}}}><main className="adminShell"><section className="stack"><RuleLibrary/></section></main></AppScope.Provider>)
 `,
    resolveDir: process.cwd(),
    loader: 'tsx',
  },
  jsx: 'automatic',
  bundle: true,
  write: false,
  outfile: 'rules.js',
  define: {
    'import.meta.url': JSON.stringify('http://127.0.0.1/'),
    'process.env.NODE_ENV': '"production"',
  },
  loader: { '.woff2': 'dataurl', '.png': 'dataurl', '.svg': 'dataurl' },
})
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome' })
try {
  const p = await browser.newPage({ viewport: { width: 1150, height: 805 } })
  p.setDefaultTimeout(3500)
  p.on('pageerror', (e) => console.error(e.message))
  await p.setContent('<div id="root"></div>')
  for (const file of outputFiles)
    if (file.path.endsWith('.css')) await p.addStyleTag({ content: file.text })
    else await p.addScriptTag({ content: file.text })
  const click = (name) => p.getByRole('button', { name, exact: true }).click()
  await click('规则库')
  await p.getByText(/待更新 3 · 失败重试 1/).waitFor()
  await click('检查更新')
  await click('更新设置')
  await p.locator('[name="percent"]').fill('10')
  await click('保存设置')
  await click('国内域名详情')
  await p.keyboard.press('Escape')
  await click('立即发布')
  await click('确认发布')
  await click('发布记录')
  await click('恢复此版')
  await click('确认发布')
  await click('分流设置')
  await click('配置分流')
  const actions = await p.evaluate(() => window.actions)
  assert.deepEqual(
    actions.map((x) => x.action),
    ['check', 'settings', 'publish', 'restore'],
  )
  assert.equal(actions[1].settings.percent, 10)
  assert.equal(actions[3].restore, 5)
  console.log('PASS rule library settings, details, check, publish, restore and policy')
} finally {
  await browser.close()
}
