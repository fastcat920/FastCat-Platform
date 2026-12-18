import { useCallback, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { API, describe, Fault } from './api'
import type { Features } from './api'
import { AppScope, Empty, Feedback, LoginForm } from './ui'
import { Portal } from './portal'
import { Console } from './console'
import { Visitor } from './chat'
import './style.css'
import './ops.css'

function App() {
  const [authenticated, enter] = useState(false)
  const [features, setFeatures] = useState<Features>()
  const [offline, setOffline] = useState(false)
  const [revision, revise] = useState(0)
  const reload = useCallback(() => revise((v) => v + 1), [])
  const [notice, tell] = useState<{ message: string; error: boolean }>()
  const notify = useCallback((message: string, error = false) => tell({ message, error }), [])
  const [api] = useState(
    () =>
      new API(location.hash === '#/console', () => {
        enter(false)
        notify('登录已过期，请重新登录', true)
      }),
  )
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
        const flags = await api.request<Features>('/v1/public/features')
        if (!flags || typeof flags.signup !== 'boolean') throw new Fault('failed')
        const signedIn = await api.restore()
        if (!active) return
        enter(signedIn)
        setFeatures(flags)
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
      if (api.consoleMode !== (location.hash === '#/console')) location.reload()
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
  return (
    <>
      {features ? (
        <AppScope.Provider value={{ api, features, revision, reload, signOut, notify }}>
          {authenticated ? (
            api.consoleMode ? (
              <Console />
            ) : (
              <Portal />
            )
          ) : (
            <LoginForm
              guest={(locked) => <Visitor locked={locked} />}
              api={api}
              features={features}
              enter={() => enter(true)}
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
