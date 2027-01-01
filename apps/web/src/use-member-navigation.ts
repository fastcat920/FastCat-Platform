import { useLayoutEffect, useRef, useState } from 'react'
import { memberParent } from './member-navigation'
import type { Selection } from './commerce'
import { useApp } from './ui'

export const roots = [0, 1, 5, 10]

type Detail =
  | { kind: 'inbox' }
  | { kind: 'bulletin'; id: string }
  | { kind: 'guide'; id: string }
  | { kind: 'order'; id: string }
  | { kind: 'checkout'; selection: Selection }

type Entry = {
  index: number
  key: number
  from?: number
  inboxKey?: number
  root: number
  detail?: Detail
  scroll?: number
  focus?: WeakRef<HTMLElement>
}

function rootOf(index: number) {
  while (!roots.includes(index)) index = memberParent(index)
  return index
}

// Keep references in this signed-in tree only. No identifiers, payment details,
// credentials or form values go into URLs, history.state or browser storage.
export function useMemberNavigation(initial: number) {
  const { dismissFeedback } = useApp()
  const [scope] = useState(() => performance.timeOrigin + '-' + performance.now())
  const [page, render] = useState<Entry>(() => ({ index: initial, key: 0, root: rootOf(initial) }))
  const current = useRef(page)
  const entries = useRef(new Map<number, Entry>())
  const sequence = useRef(0)
  const mounted = useRef(false)
  const returning = useRef(false)
  const parent = entries.current.get(page.from ?? -1)
  const subpage = !!page.detail || !roots.includes(page.index)
  // Keep one list per inbox visit while navigating through nested destinations.
  // Returning to a root starts a new path; inactive lists do not poll.
  const inboxKey = page.detail?.kind === 'inbox' ? page.key : page.inboxKey

  function remember() {
    const here = current.current
    here.scroll = window.scrollY
    // Only retain a focus reference while the underlying list stays mounted.
    const active = document.activeElement
    if (typeof WeakRef !== 'undefined' && active instanceof HTMLElement && active.matches('button,a'))
      here.focus = new WeakRef(active)
  }

  function commit(next: Entry, replace = false) {
    dismissFeedback()
    const marker = { member: scope, key: next.key }
    if (replace) history.replaceState(marker, '', '#/member')
    else {
      if (location.hash !== '#/member') history.replaceState(history.state, '', '#/member')
      history.pushState(marker, '', '#/member')
    }
    entries.current.set(next.key, next)
    if (entries.current.size > 80) entries.current.delete(entries.current.keys().next().value!)
    current.current = next
    render(next)
  }

  function visit(index: number, detail?: Detail, replace = false) {
    if (!mounted.current || page !== current.current || returning.current) return
    if (!detail && !page.detail && page.index === index) {
      window.scrollTo(0, 0)
      return
    }
    remember()
    const root = !detail && roots.includes(index)
    const from = root ? undefined : replace ? page.from : page.key
    const next = {
      index,
      key: ++sequence.current,
      from,
      detail,
      root: root ? index : page.root,
      inboxKey: root ? undefined : inboxKey,
    }
    commit(next, replace)
    if (replace) entries.current.delete(page.key)
  }

  function back() {
    if (returning.current || current.current !== page) return
    if (parent && history.state?.member === scope && history.state.key === page.key) {
      returning.current = true
      history.back()
    } else {
      const index = page.detail ? page.index : memberParent(page.index)
      commit({ index, key: ++sequence.current, root: rootOf(index) }, true)
    }
  }

  useLayoutEffect(() => {
    mounted.current = true
    const first = current.current
    entries.current.set(first.key, first)
    history.replaceState({ member: scope, key: first.key }, '')
    const old = history.scrollRestoration
    history.scrollRestoration = 'manual'
    function pop(event: PopStateEvent) {
      dismissFeedback()
      returning.current = false
      if (event.state?.member !== scope) {
        // A prior login or reload can leave an entry with the same hash.
        if (location.hash === '#/member') commit({ index: 0, root: 0, key: ++sequence.current }, true)
        return
      }
      remember()
      const target = entries.current.get(event.state.key)
      if (!target) {
        commit({ index: 0, root: 0, key: ++sequence.current }, true)
        return
      }
      current.current = target
      render(target)
    }
    window.addEventListener('popstate', pop)
    return () => {
      mounted.current = false
      window.removeEventListener('popstate', pop)
      history.scrollRestoration = old
    }
  }, [scope, dismissFeedback])

  useLayoutEffect(() => {
    const heading = document.querySelector<HTMLElement>('.memberShell main > .title h1')
    const focus = page.focus?.deref()
    if (focus?.isConnected && focus.closest('main,aside') && !focus.closest('[hidden]'))
      focus.focus({ preventScroll: true })
    else if (page.key || subpage) heading?.focus({ preventScroll: true })
    const y = page.scroll ?? 0
    window.scrollTo(0, y)
    function close(event: KeyboardEvent) {
      if (
        subpage &&
        event.key === 'Escape' &&
        !event.defaultPrevented &&
        !document.querySelector('dialog[open],[role=dialog]')
      ) {
        event.preventDefault()
        back()
      }
    }
    window.addEventListener('keydown', close)
    return () => window.removeEventListener('keydown', close)
  }, [page])

  return {
    page,
    parent,
    subpage,
    inboxKey,
    back,
    go: (index: number) => visit(index),
    open: (detail: Detail) => visit(page.index, detail),
    // Completing a checkout replaces the task. Back/forward can never submit it.
    complete: () => visit(2, undefined, true),
    // Once creation starts, browser history restores the order list or the
    // existing order, even if we left during a slow response.
    submitted: (id?: string) => {
      if (!mounted.current || page.detail?.kind !== 'checkout' || !entries.current.has(page.key)) return
      entries.current.set(page.key, {
        ...page,
        index: 2,
        detail: id ? { kind: 'order', id } : undefined,
        scroll: 0,
        focus: undefined,
      })
    },
    active: () => mounted.current && page === current.current && !returning.current,
  }
}
