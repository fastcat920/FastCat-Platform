// Advance the one isolated config shared with the installed app builds.
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'

const root = process.env.FCP_LAB_DIR
const fixture = async (name) => readFile(join(root, name + '.json'), 'utf8')
const { web } = JSON.parse(await fixture('test'))
assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
const { manager } = JSON.parse(await fixture('operators'))
const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
try {
  const page = await browser.newPage({ locale: 'zh-CN' })
  page.setDefaultTimeout(12000)
  await page.route('**/*', (r) => (new URL(r.request().url()).origin === web ? r.continue() : r.abort()))
  const click = (name) => page.getByRole('button', { name, exact: true }).click()
  const check = async (revision, name) => {
    await page.getByText('修订 ' + revision + ' 生效中', { exact: true }).waitFor()
    const served = await page.evaluate(async () => {
      const res = await fetch('/oss/fastcat.json', { cache: 'no-store' })
      if (!res.ok) throw Error('public origin not ready')
      return res.text()
    })
    assert.equal(served, await fixture(name))
  }
  await page.goto(web + '/#/console')
  await page.locator('[name=email]').fill('manager@example.invalid')
  await page.locator('[name=password]').fill(manager)
  await click('登录')
  await page.locator('nav').getByRole('button', { name: '内容与发布', exact: true }).click()
  await page.locator('.sectionBar').getByRole('button', { name: '客户端配置', exact: true }).click()
  await click('发布历史')
  await page.getByText('旧版配置（V1）', { exact: true }).click()
  await check(1, 'public')
  await click('发布配置')
  await page.getByRole('dialog').locator('input[type=file]').setInputFiles(join(root, 'candidate.json'))
  await click('验证并预览')
  await click('确认发布')
  await check(2, 'candidate')
  await click('退出登录')
  await page.getByRole('button', { name: '登录', exact: true }).waitFor()
  console.log('PASS signed promotion by manager, bytes identical')
} finally {
  await browser.close()
}
