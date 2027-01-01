import { RowActions, rowActionCount } from './list-tools'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import './admin-table.css'

export function AdminTable<T>({
  columns: supplied,
  widths,
  items,
  rowKey,
  label,
  secondary = [],
  pinFirst = false,
}: {
  widths?: Record<string, number>
  columns: [string, (item: T) => ReactNode][]
  items: T[]
  rowKey: (item: T) => string
  label: string
  secondary?: string[]
  pinFirst?: boolean
}) {
  const last = supplied.at(-1)
  const actions =
    last && (last[0] === '操作' || last[0] === '操作详情')
      ? items.map((item) => {
          const content = last[1](item)
          return { content, count: rowActionCount(content) }
        })
      : undefined
  const pinned = !!actions?.some((action) => action.count > 0)
  const columns = actions && !pinned ? supplied.slice(0, -1) : supplied
  const pair = actions?.some((action) => action.count === 2)
  const width = (name: string) => Math.max(widths?.[name] ?? 114, pair && name === last?.[0] ? 152 : 0)
  const total = widths && columns.reduce((sum, [name]) => sum + width(name), 0)
  const ref = useRef<HTMLDivElement>(null)
  const [rows, showRows] = useState(false)
  const [expanded, expand] = useState('')
  const compact = rows && pinned && columns.some(([name]) => secondary.includes(name))
  useLayoutEffect(() => {
    const pane = ref.current!
    const update = () => {
      const width = pane.clientWidth
      showRows(width > 0 && width <= 560 && (columns.length >= 4 || (pinned && width < 460)))
    }
    const observer = new ResizeObserver(update)
    observer.observe(pane)
    update()
    return () => observer.disconnect()
  }, [columns.length, pinned])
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
  const more = edges.back || edges.next
  return (
    <div
      data-more-right={!rows && edges.next ? 'true' : undefined}
      data-pin-first={pinFirst && !rows && more ? 'true' : undefined}
      data-action-pair={pair || undefined}
      className={rows ? 'recordGrid byRow' : 'recordGrid'}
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
              <col key={index + '-' + name} style={{ width: (width(name) * 100) / total + '%' }} />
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
          {items.map((item, row) => {
            const action = actions?.[row]
            const expandable = compact && !!action?.count
            return (
              <tr key={rowKey(item)}>
                {columns.map(([name, render], index) => (
                  <td
                    className={pinned && index === columns.length - 1 ? 'pinned' : undefined}
                    key={index + '-' + name}
                    data-title={name}
                    hidden={
                      (expandable && expanded !== rowKey(item) && secondary.includes(name)) ||
                      (rows && pinned && index === columns.length - 1 && !action?.count)
                    }
                  >
                    <div>
                      {pinned && index === columns.length - 1 ? (
                        <>
                          {!!action?.count && (
                            <RowActions count={action.count}>{action.content}</RowActions>
                          )}
                          {expandable && (
                            <button
                              type="button"
                              className="expandRecord"
                              aria-expanded={expanded === rowKey(item)}
                              onClick={() => expand(expanded === rowKey(item) ? '' : rowKey(item))}
                            >
                              {expanded === rowKey(item) ? '收起信息' : '更多信息'}
                            </button>
                          )}
                        </>
                      ) : (
                        render(item)
                      )}
                    </div>
                  </td>
                ))}
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
