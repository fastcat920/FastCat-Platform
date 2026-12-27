import { chromium } from 'playwright-core'
export async function supportPage(pages, handle) {
  const browser = await chromium.launch({ channel: process.env.FCP_BROWSER || 'chrome', headless: true })
  const page = await browser.newPage({
    locale: 'zh-CN',
    viewport: { width: 1280, height: 860 },
    serviceWorkers: 'block',
  })
  page.setDefaultTimeout(6000)
  const failures = []
  page.on('pageerror', (e) => failures.push(e.message))
  const origin = 'https://127.0.0.1:9443'
  const staff = {
    id: 'me',
    name: '客服',
    email: 'admin@example.invalid',
    role: 'manager',
    roles: ['manager'],
    enabled: true,
    revision: 1,
  }
  await page.route('**/*', async (route) => {
    const req = route.request()
    const u = new URL(req.url())
    if (u.origin !== origin) return route.abort()
    const p = u.pathname
    if (p === '/v1/admin/support/events' || p === '/v1/support/events') return route.abort()
    const ok = (json, status = 200) => route.fulfill({ json, status })
    if (p === '/' || p === '/mark.svg' || /^\/assets\/[\w.-]+$/.test(p))
      return route.fulfill({
        path: new URL('../dist' + (p === '/' ? '/index.html' : p), import.meta.url).pathname,
      })
    if (p === '/v1/public/features') return ok({ signup: false })
    if (p === '/v1/public/entry') return ok({ home: 'console' })
    if (p === '/v1/staff/login')
      return ok({ token: 'test-only', expires: Math.floor(Date.now() / 1000) + 3600, staff })
    if (p === '/v1/admin/session/renew') return ok({ expires: Math.floor(Date.now() / 1000) + 3600 })
    if (p === '/v1/admin/navigation') return ok({ staff, pages })
    if (p === '/v1/admin/inbox') return ok({ items: [], unread: 0 })
    return handle(p, req, ok, () => {
      failures.push(p)
      return route.abort()
    })
  })
  const button = (name) => page.getByRole('button', { name, exact: true })
  const field = (name) => page.getByLabel(name)
  async function login(key) {
    await page.goto(origin + '/#/console/' + key)
    await page.locator('input[name=email]').fill(staff.email)
    await page.locator('input[name=password]').fill('testing-only-1234')
    await button('登录').click()
  }
  return { page, browser, button, login, field, origin, failures }
}
