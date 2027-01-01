import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { build } from 'esbuild'

const { outputFiles } = await build({
  stdin: {
    contents: `
    import {createRoot} from 'react-dom/client'
    import {RichEditor} from './src/rich-editor'
    import {Shop} from './src/commerce'
    import './src/style.css'
    import './src/website.css'
    import './src/member.css'
    import './src/workspace.css'
    const root = createRoot(document.getElementById('root'))
    const plan={visible:true,quota:10000,devices:2,prices:[{months:1,amount:1900}],plan:'p',name:'套餐 A'}
    window.draw=(initial)=> root.render(<><div className="adminShell"><RichEditor alignment name="description" label="套餐说明" key={initial} initial={initial}/></div><div className="memberShell"><Shop items={[{...plan,description:initial},{...plan,plan:'q', name:'套餐 B',description:'短说明'}]}/></div></>)
    window.draw('### 套餐权益\\n\\n每月 **100 GB**\\n\\n- <span class="ink-red">设备上限</span>')
  `,
    resolveDir: process.cwd(),
    loader: 'tsx',
  },
  jsx: 'automatic',
  bundle: true,
  write: false,
  outfile: 'align.js',
  loader: { '.woff2': 'dataurl', '.png': 'dataurl', '.svg': 'dataurl' },
  define: {
    'import.meta.url': JSON.stringify('http://127.0.0.1/'),
    'process.env.NODE_ENV': '"production"',
  },
})
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome' })
try {
  const page = await browser.newPage({ viewport: { width: 980, height: 900 } })
  page.setDefaultTimeout(5000)
  page.on('pageerror', (error) => console.error(error.message))
  await page.setContent('<div id="root"></div>')
  for (const file of outputFiles) {
    if (file.path.endsWith('.css')) await page.addStyleTag({ content: file.text })
    else await page.addScriptTag({ content: file.text })
  }
  const edit = page.locator('.ProseMirror')
  await edit.locator('h3').click()
  await page.getByRole('button', { name: '居中对齐' }).click()
  await edit.locator('li p').click()
  await page.getByRole('button', { name: '右对齐' }).click()
  const value = await page.locator('.richValue').inputValue()
  console.log(value)
  assert.match(value, /align-center/)
  assert.match(value, /align-right/)
  await page.evaluate((v) => window.draw(v), value)
  const item = page.locator('.member-products .reading').first()
  await item.locator('h3[data-align="center"]').waitFor()
  for (const wrap of [edit, item]) {
    await wrap.locator('h3').evaluate((el) => {
      if (getComputedStyle(el).textAlign !== 'center') throw new Error('heading')
    })
    assert.equal(
      await wrap
        .locator('[data-align="right"]')
        .first()
        .evaluate((el) => getComputedStyle(el).textAlign),
      'right',
    )
    assert.equal(await wrap.locator('li').evaluate((el) => getComputedStyle(el).textAlign), 'right')
    assert.equal(await wrap.locator('strong').textContent(), '100 GB')
    assert.equal(await wrap.locator('.ink-red').textContent(), '设备上限')
    assert.doesNotMatch(await wrap.innerText(), /align-|<span/)
  }
  for (const width of [980, 390]) {
    await page.setViewportSize({ width, height: 900 })
    // The description is centered as a block. Explicit paragraph alignment
    // belongs to the saved editor content and must remain intact.
    const centered = await page.locator('.member-products .details > .reading').evaluateAll((rows) =>
      rows.map((row) => {
        const box = row.parentElement.getBoundingClientRect()
        const text = row.getBoundingClientRect()
        return Math.abs(box.left + box.right - text.left - text.right) < 2 && text.width <= box.width + 1
      }),
    )
    assert.deepEqual(centered, [true, true], 'centered plan descriptions ' + width)
    const delta = await page
      .locator('.member-products .details')
      .last()
      .evaluate((box) => {
        const b = box.getBoundingClientRect(),
          p = box.querySelector('p').getBoundingClientRect()
        return Math.abs(b.top + b.bottom - (p.top + p.bottom))
      })
    assert.ok(delta < 2, 'vertical offset ' + delta)
  }
  await edit.locator('h3').click()
  await page.getByRole('button', { name: '标题大小' }).click()
  await page.getByRole('button', { name: 'H2', exact: true }).click()
  assert.equal(await edit.locator('h2').getAttribute('data-align'), 'center')
  await page.getByRole('button', { name: '左对齐' }).click()
  assert.doesNotMatch(await page.locator('.richValue').inputValue(), /align-center/)
  console.log('PASS saved paragraph alignment, styles, vertical centering and reset')
} finally {
  await browser.close()
}
