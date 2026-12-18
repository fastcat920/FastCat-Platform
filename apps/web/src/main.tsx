import { useCallback, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { API, describe } from './api'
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
    api
      .request<Features>('/v1/public/features')
      .then(setFeatures)
      .catch((e) => notify(describe(e), true))
    function onHash() {
      if (api.consoleMode !== (location.hash === '#/console')) location.reload()
    }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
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
          {notice ? <button onClick={() => location.reload()}>重试</button> : '正在连接 FastCat…'}
        </Empty>
      )}
      {notice && <Feedback {...notice} />}
    </>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
