import { createContext, useContext, useState, useLayoutEffect, useEffect, type ReactNode } from 'react'
import type { TabSession } from './tab-session'

type Stored = Record<string, unknown>
type Entry = { values: Stored; write: (key: string, value: unknown) => void }
const View = createContext<Entry | null>(null)

// Only explicitly opted-in query state is retained. Form drafts, selected
// rows for mutations, API responses and credentials are never replayed.
export function usePageState<T>(key: string, initial: T | (() => T)) {
  const view = useContext(View)
  const state = useState<T>(() =>
    view && Object.hasOwn(view.values, key)
      ? (view.values[key] as T)
      : typeof initial === 'function'
        ? (initial as () => T)()
        : initial,
  )
  const value = state[0]
  useLayoutEffect(() => {
    view?.write(key, value)
  }, [view, key, value])
  return state
}

function entry(session: TabSession, scope: string, values: Stored): Entry {
  const id = crypto.randomUUID()
  let version = 0
  const state = history.state
  history.replaceState({ ...state, adminView: { id, login: session.id, scope } }, '')
  const write = (key: string, value: unknown) => {
    if (history.state?.adminView?.id !== id || !session.id) return
    values[key] = value
    const current = ++version
    queueMicrotask(async () => {
      if (current !== version || history.state?.adminView?.id !== id) return
      try {
        const data = await session.sealView(scope, JSON.stringify(values))
        if (current !== version || history.state?.adminView?.id !== id) return
        history.replaceState({ ...history.state, adminView: { id, login: session.id, scope, data } }, '')
      } catch {
        // A missing payload must never turn a scoped list into an unfiltered one.
        if (current === version && history.state?.adminView?.id === id)
          history.replaceState({ ...history.state, adminView: { id, login: session.id, scope } }, '')
      }
    })
  }
  write('target', values.target)
  return { values, write }
}

export function PageState<T>({
  session,
  scope,
  initial,
  children,
}: {
  session: TabSession
  scope: string
  initial: T
  children: (target: T) => ReactNode
}) {
  const [view, set] = useState<Entry>()
  const [invalid, fail] = useState(false)
  useLayoutEffect(() => {
    let live = true
    const saved = history.state?.adminView
    if (!session.id) {
      set({ values: { target: initial }, write: () => {} })
    } else if (saved?.login === session.id && saved.scope === scope) {
      session
        .readView(scope, saved.data)
        .then((values) => {
          if (live && history.state?.adminView?.id === saved.id) set(entry(session, scope, values))
        })
        .catch(() => {
          if (live) fail(true)
        })
    } else set(entry(session, scope, { target: initial }))
    return () => {
      live = false
    }
  }, [session, scope, initial])
  useEffect(() => {
    if (!view) return
    let t = 0
    const save = () => {
      clearTimeout(t)
      t = window.setTimeout(() => view.write('scrollY', window.scrollY), 160)
    }
    window.addEventListener('scroll', save, { passive: true })
    return () => {
      window.removeEventListener('scroll', save)
      clearTimeout(t)
    }
  }, [view])
  useEffect(() => {
    if (!view) return
    const y = Number(view.values.scrollY)
    if (!y || !Number.isFinite(y)) return
    const observer = new ResizeObserver(() => {
      if (document.documentElement.scrollHeight >= y + innerHeight) {
        window.scrollTo(0, y)
        observer.disconnect()
      }
    })
    observer.observe(document.body)
    const timer = setTimeout(() => observer.disconnect(), 3000)
    return () => {
      observer.disconnect()
      clearTimeout(timer)
    }
  }, [view])
  if (invalid)
    return (
      <div role="alert" className="stale">
        无法恢复原查询。请重新选择条件。
        <button
          onClick={() => {
            set(entry(session, scope, { target: initial }))
            fail(false)
          }}
        >
          重新打开此页
        </button>
      </div>
    )
  return view ? <View.Provider value={view}>{children(view.values.target as T)}</View.Provider> : null
}
