import { RowActions } from './list-tools'
import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import './admin-table.css'

export function AdminTable<T>({
  columns,
  widths,
  items,
  rowKey,
  label,
}: {
  widths?: Record<string, number>
  columns: [string, (item: T) => ReactNode][]
  items: T[]
  rowKey: (item: T) => string
  label: string
}) {
  const total = widths && columns.reduce((sum, [name]) => sum + (widths[name] ?? 114), 0)
  const action = columns.at(-1)?.[0]
  const pinned = action === '操作' || action === '操作详情'
  const ref = useRef<HTMLDivElement>(null)
  const id = useId()
  const [rows, showRows] = useState(
    () => columns.length >= 5 && window.matchMedia('(max-width: 640px)').matches,
  )
  const [edges, setEdges] = useState({ back: false, next: false })
  useLayoutEffect(() => {
    const pane = ref.current!,
      table = pane.querySelector('table')!
    const check = () => {
      const back = pane.scrollLeft > 1,
        next = pane.scrollWidth - pane.clientWidth - pane.scrollLeft > 1
      setEdges((old) => (old.back === back && old.next === next ? old : { back, next }))
    }
    check()
    const observer = new ResizeObserver(check)
    observer.observe(pane)
    observer.observe(table)
    pane.addEventListener('scroll', check, { passive: true })
    return () => {
      observer.disconnect()
      pane.removeEventListener('scroll', check)
    }
  }, [rows])
  const scroll = (direction: number) => {
    const pane = ref.current!
    const fixed = Array.from(pane.querySelectorAll('th'))
      .filter((h) => getComputedStyle(h).position === 'sticky')
      .reduce((n, h) => n + h.offsetWidth, 0)
    // Keep a little overlap so a wide cell can be read without skipping its middle.
    pane.scrollLeft += direction * Math.max(32, pane.clientWidth - fixed - 16)
  }
  const more = edges.back || edges.next
  return (
    <>
      {(more || rows) && (
        <div role="group" aria-label={label + '显示方式'} className="tableNav">
          <button
            type="button"
            className="rowMode"
            aria-controls={id}
            aria-pressed={rows}
            onClick={() => showRows(!rows)}
          >
            {rows ? '恢复表格' : '逐行查看'}
          </button>
          {!rows && (
            <>
              <span>可横滑 · {columns.length} 列</span>
              <button
                type="button"
                aria-controls={id}
                aria-label="向左查看"
                disabled={!edges.back}
                onClick={() => scroll(-1)}
              >
                <ChevronLeft size={16} />
              </button>
              <button
                type="button"
                aria-controls={id}
                aria-label="向右查看"
                disabled={!edges.next}
                onClick={() => scroll(1)}
              >
                <ChevronRight size={16} />
              </button>
            </>
          )}
        </div>
      )}
      <div
        className={rows ? 'recordGrid byRow' : 'recordGrid'}
        id={id}
        ref={ref}
        tabIndex={more && !rows ? 0 : undefined}
        role={more && !rows ? 'region' : undefined}
        aria-label={more && !rows ? label + '，可左右滚动' : undefined}
      >
        <table
          aria-label={label}
          style={
            rows
              ? undefined
              : total
                ? { minWidth: total, tableLayout: 'fixed' }
                : pinned
                  ? { minWidth: Math.max(460, columns.length * 114) }
                  : undefined
          }
        >
          {widths && total ? (
            <colgroup>
              {columns.map(([name], index) => (
                <col
                  key={index + '-' + name}
                  style={{ width: ((widths[name] ?? 114) * 100) / total + '%' }}
                />
              ))}
            </colgroup>
          ) : null}
          <thead>
            <tr>
              {columns.map(([name], index) => (
                <th
                  className={pinned && index === columns.length - 1 ? 'pinned' : undefined}
                  key={index + '-' + name}
                  scope="col"
                >
                  {name}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {items.map((item) => (
              <tr key={rowKey(item)}>
                {columns.map(([name, render], index) => (
                  <td
                    className={pinned && index === columns.length - 1 ? 'pinned' : undefined}
                    key={index + '-' + name}
                    data-title={name}
                  >
                    <div>
                      {pinned && index === columns.length - 1 ? (
                        <ActionCell>{render(item)}</ActionCell>
                      ) : (
                        render(item)
                      )}
                    </div>
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  )
}

function ActionCell({ children }: { children: ReactNode }) {
  return typeof children === 'string' || !children ? children : <RowActions>{children}</RowActions>
}
