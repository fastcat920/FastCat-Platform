import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { API, describe, Fault } from './api'
import type { EntryLinks, Features } from './api'
import { AppScope, Empty, Feedback, LoginForm } from './ui'
import { Portal } from './portal'
import { Website } from './website'
import { Visitor } from './chat'
import './style.css'
import './ops.css'
import './admin.css'
import './workspace.css'

const Console = lazy(() => import('./console').then(({ Console }) => ({ default: Console })))
const consoleHash = () => /^#\/console(?:\/|$)/.test(location.hash)
function App() {
  const [hash, route] = useState(location.hash)
  const [authenticated, enter] = useState(false)
  const [features, setFeatures] = useState<Features>()
  const [offline, setOffline] = useState(false)
  const [revision, revise] = useState(0)
  const reload = useCallback(() => revise((v) => v + 1), [])
  const [notice, tell] = useState<{ message: string; error: boolean }>()
  const notify = useCallback((message: string, error = false) => tell({ message, error }), [])
  const [api] = useState(
    () =>
      new API(consoleHash(), () => {
        enter(false)
        notify('登录已过期，请重新登录', true)
      }),
  )
  useEffect(() => {
    if (!authenticated || !api.consoleMode) return
    let next = 0
    function active(e: Event) {
      if (!e.isTrusted || document.hidden || Date.now() < next) return
      // A logout gesture must not start a concurrent renewal of the same session.
      if (e.target instanceof Element && e.target.closest('[data-sign-out]')) return
      next = Date.now() + 15 * 60 * 1000
      void api.renew().catch(() => {
        next = Date.now() + 60000
      })
    }
    const events = ['pointerdown', 'keydown', 'wheel']
    events.forEach((k) => window.addEventListener(k, active, { passive: true }))
    return () => events.forEach((k) => window.removeEventListener(k, active))
  }, [api, authenticated])
  useEffect(() => {
    if (!notice) return
    const timer = setTimeout(() => tell(undefined), 4600)
    return () => clearTimeout(timer)
  }, [notice])
  useEffect(() => {
    let active = true
    let timer: number | undefined
    const delays = [600, 1400, 3000]
    async function boot(attempt = 0) {
      try {
        const [flags, entry] = await Promise.all([
          api.request<Features>('/v1/public/features'),
          api.request<EntryLinks>('/v1/public/entry'),
        ])
        if (!flags || typeof flags.signup !== 'boolean') throw new Fault('failed')
        // Only navigate to configured origins. Carry the invitation, selected
        // product or payment reference, never a session or visitor credential.
        const [path, query = ''] = location.hash.split('?')
        if (!api.consoleMode && !path && entry.home === 'console') {
          location.replace('#/console')
          return
        }
        if (
          !api.consoleMode &&
          ['#/member', '#/register', '#/login'].includes(path) &&
          entry.member &&
          entry.member !== location.origin
        ) {
          const src = new URLSearchParams(query),
            safe = new URLSearchParams()
          for (const k of ['invite', 'tab', 'plan', 'payment', 'chat']) {
            const v = src.get(k)
            if (v && v.length <= 100) safe.set(k, v)
          }
          location.replace(entry.member + '/' + path + (safe.size ? '?' + safe.toString() : ''))
          return
        }
        if (path === '#/site' && entry.website && entry.website !== location.origin) {
          const guide = new URLSearchParams(query).get('guide') || ''
          location.replace(
            entry.website + '/#/site' + (/^[\w-]{1,64}$/.test(guide) ? '?guide=' + guide : ''),
          )
          return
        }
        const signedIn =
          api.consoleMode || !entry.member || entry.member === location.origin
            ? await api.restore()
            : false
        if (!active) return
        enter(signedIn)
        setFeatures({ ...flags, entry })
      } catch (e) {
        if (!active) return
        // Only retry startup reads. Do not replay purchases or admin actions.
        if (
          attempt < delays.length &&
          (!(e instanceof Fault) || ['failed', 'internal', 'timeout', 'cancelled'].includes(e.code))
        ) {
          timer = window.setTimeout(() => void boot(attempt + 1), delays[attempt])
          return
        }
        setOffline(true)
        notify(describe(e), true)
      }
    }
    void boot()
    function onPageShow(event: PageTransitionEvent) {
      if (event.persisted) location.reload()
    }
    function onHash() {
      if (api.consoleMode !== consoleHash()) location.reload()
      else if (!api.consoleMode) route(location.hash)
    }
    window.addEventListener('hashchange', onHash)
    window.addEventListener('pageshow', onPageShow)
    return () => {
      active = false
      window.clearTimeout(timer)
      window.removeEventListener('hashchange', onHash)
      window.removeEventListener('pageshow', onPageShow)
    }
  }, [api, notify])
  const signOut = useCallback(() => {
    void api.logout().catch(() => notify('已清除本地登录，会话撤销未确认', true))
    enter(false)
  }, [api, notify])
  const [path, raw = ''] = hash.split('?')
  const params = new URLSearchParams(raw)
  const publicPage =
    !api.consoleMode &&
    (path === '#/site' ||
      (!authenticated &&
        features?.entry?.home !== 'member' &&
        !['#/login', '#/register', '#/member'].includes(path)))
  const signup = !api.consoleMode && path === '#/register' && features?.signup
  const memberTab = params.get('tab') || ''
  const plan = memberTab === 'shop' ? (params.get('plan') || '').slice(0, 100) : ''
  const ref = params.get('payment') || ''
  const payment = memberTab === 'orders' && /^[0-9a-f]{32}$/.test(ref) ? ref : ''
  function login() {
    if (!api.consoleMode) {
      const to =
        '#/member' +
        (['orders', 'shop', 'help', 'downloads', 'account'].includes(memberTab)
          ? '?tab=' + memberTab
          : '') +
        (plan ? '&plan=' + encodeURIComponent(plan) : '') +
        (payment ? '&payment=' + payment : '')
      history.replaceState(history.state, '', to)
      route(to)
    }
    enter(true)
  }
  useEffect(() => {
    document.title = api.consoleMode
      ? 'FastCat · 运营工作台'
      : publicPage
        ? 'FastCat · 快猫'
        : 'FastCat · 会员中心'
    if (!api.consoleMode) window.scrollTo(0, 0)
  }, [publicPage, api, authenticated])
  return (
    <>
      {features ? (
        <AppScope.Provider value={{ api, features, revision, reload, signOut, notify }}>
          {publicPage ? (
            <Website signedIn={authenticated} guide={params.get('guide') || ''} />
          ) : authenticated ? (
            api.consoleMode ? (
              <Suspense fallback={<Empty>正在打开工作台…</Empty>}>
                <Console />
              </Suspense>
            ) : (
              <Portal key={hash} tab={memberTab} planID={plan} payment={payment} />
            )
          ) : (
            <LoginForm
              guest={(locked) => <Visitor locked={locked} autoOpen={params.get('chat') === '1'} />}
              api={api}
              features={features}
              key={String(signup)}
              signup={signup}
              invite={api.consoleMode ? '' : (params.get('invite') || '').slice(0, 100)}
              enter={login}
            />
          )}
        </AppScope.Provider>
      ) : (
        <Empty>
          {offline ? (
            <>
              <span>连接暂时中断</span>
              <button onClick={() => location.reload()}>重试</button>
            </>
          ) : (
            '正在连接 FastCat…'
          )}
        </Empty>
      )}
      {notice && <Feedback {...notice} />}
    </>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
