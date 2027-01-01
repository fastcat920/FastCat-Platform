import { useEffect, useRef } from 'react'

import { useApp } from '../ui'
import { dismissOnBackdrop } from '../dialog-backdrop'
import { useSpace } from '../workspace'
import { mountCloud } from './app.js'
import type { CloudRoute } from './app.js'
const routes = {
  cloud: 'accounts',
  cloudHosts: 'servers',
  storage: 'storage',
  dns: 'dns',
  gtm: 'gtm',
  cf: 'cloudflare',
  certificates: 'certificates',
  cloudConfig: 'configs',
} satisfies Record<string, CloudRoute>

// The resource forms contain their own IDs and events. Scope them to this
// page and use the signed platform API for every action, including file I/O.
export default function CloudPage({
  page,
  systemTargets = false,
}: {
  page: keyof typeof routes
  systemTargets?: boolean
}) {
  const { api, reload } = useApp()
  const changed = useRef(reload)
  changed.current = reload
  const { target, visit, protect, can } = useSpace()
  const legacy = can('legacyNodes')
  const host = useRef<HTMLDivElement>(null)
  const navigate = useRef(visit)
  navigate.current = visit
  useEffect(() => {
    if (!host.current) return
    const container = host.current
    const shadow = container.shadowRoot || container.attachShadow({ mode: 'open' })
    const scope = document.createElement('div')
    scope.className = 'cloud-module'
    scope.innerHTML =
      '<div class="loading-line" hidden></div><div id="app"><p role="status">正在加载云资源…</p></div><dialog id="dialog" aria-labelledby="dialog-title"></dialog><div id="toasts" role="status" aria-live="polite"></div>'
    const style = document.createElement('link')
    style.rel = 'stylesheet'
    style.href = new URL('./cloud.css', import.meta.url).href
    shadow.replaceChildren(style, scope)
    // Delegate inside the shadow root so dynamically created GTM drawers
    // and the shared form both expose their actual dialog as event target.
    const unbind = dismissOnBackdrop(scope)
    // The document's :has(dialog[open]) cannot see past the shadow boundary.
    const drawers = new MutationObserver(() => {
      container.toggleAttribute('data-drawer-open', !!scope.querySelector('dialog[open]'))
    })
    drawers.observe(scope, { subtree: true, attributeFilter: ['open'], childList: true })
    const controller = mountCloud(
      scope,
      routes[page],
      async (action, data) => {
        if (action === 'legacy.addresses') return api.request('/v1/admin/legacy-config')
        const result = await api.request(
          action === 'refs'
            ? '/v1/admin/cloud-references'
            : '/v1/admin/cloud-desk/' + action.replaceAll('.', '-'),
          data,
        )
        if (systemTargets && ['target.save', 'target.delete'].includes(action)) changed.current()
        return result
      },
      (route, id) =>
        route === 'alerts'
          ? navigate.current('alerts', { id })
          : route === 'managed'
            ? navigate.current('servers', { filter: 'cloud', account: id })
            : navigate.current(route === 'servers' ? 'cloudHosts' : 'cf', { id }),
      target.id,
      { ...target, legacy, filter: systemTargets ? 'systemTargets' : target.filter },
    )
    protect(controller.beforeLeave)
    return () => {
      protect(undefined)
      unbind()
      drawers.disconnect()
      container.removeAttribute('data-drawer-open')
      controller.dispose()
      shadow.replaceChildren()
    }
  }, [page, api, protect, target, systemTargets, legacy])
  return (
    <>
      <div key="cloud" className="cloudResources" ref={host} />
    </>
  )
}
