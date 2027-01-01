import { useEffect, useRef, useState, type ReactNode } from 'react'
import icons from '../../../design/icons/service/ServiceIcons.json'
import { webText } from './web-language'
import './service-page.css'

export function ServiceIcon({ name, size = 24 }: { name: keyof typeof icons; size?: number }) {
  return (
    <svg
      className="fcGlyph"
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      style={{ width: size, height: size, flexShrink: 0 }}
    >
      <path d={icons[name]} fill="currentColor" stroke="none" />
    </svg>
  )
}

export function NoRecords({ name, children }: { name: keyof typeof icons; children: ReactNode }) {
  return (
    <div className="fcEmpty">
      <ServiceIcon name={name} size={64} />
      {children}
    </div>
  )
}

// Keep a date-only traffic bucket in the billing time zone. Other timestamps
// use the local display time, with the same fixed digit layout as the app.
export function serviceDate(at?: number) {
  if (!at) return '—'
  const d = new Date(at * 1000)
  const t = (v: number) => String(v).padStart(2, '0')
  return (
    d.getFullYear() +
    '-' +
    t(d.getMonth() + 1) +
    '-' +
    t(d.getDate()) +
    ' ' +
    t(d.getHours()) +
    ':' +
    t(d.getMinutes())
  )
}

export function trafficBytes(raw: number) {
  if (!Number.isFinite(raw) || raw <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let unit = 0
  while (raw >= 1024 && unit < 3) {
    raw /= 1024
    unit++
  }
  return raw.toFixed(raw >= 100 ? 0 : raw >= 10 ? 1 : 2) + ' ' + units[unit]
}

// Reveal ten cards at a time. A keyboard-accessible fallback is available
// in browsers without IntersectionObserver, or after a failed next request.
export function RecordFeed<T>({
  items,
  children,
  more,
  footer,
}: {
  items: T[]
  children: (row: T) => ReactNode
  more?: () => Promise<void>
  footer?: ReactNode
}) {
  const [limit, show] = useState(10)
  const [failed, fail] = useState(false)
  const [loading, wait] = useState(false)
  const marker = useRef<HTMLDivElement>(null)
  const pending = useRef(false)
  const canContinue = limit < items.length || !!more
  async function next() {
    if (pending.current) return
    if (limit < items.length) {
      show(limit + 10)
      return
    }
    if (!more) return
    pending.current = true
    wait(true)
    fail(false)
    try {
      await more()
      show(limit + 10)
    } catch {
      fail(true)
    } finally {
      pending.current = false
      wait(false)
    }
  }
  useEffect(() => {
    const el = marker.current
    if (!el || failed || loading || !canContinue || !window.IntersectionObserver) return
    const io = new IntersectionObserver((rows) => {
      if (rows[0]?.isIntersecting) void next()
    })
    io.observe(el)
    return () => io.disconnect()
  })
  return (
    <>
      {items.slice(0, limit).map(children)}
      {canContinue ? (
        <div ref={marker} className="fcMore" aria-live="polite">
          {failed || !window.IntersectionObserver ? (
            <button disabled={loading} onClick={next}>
              {failed ? webText('重试', 'Retry') : webText('加载更多', 'Load more')}
            </button>
          ) : loading ? (
            <span role="status">{webText('正在加载…', 'Loading…')}</span>
          ) : null}
        </div>
      ) : (
        footer
      )}
    </>
  )
}
