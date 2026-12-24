import { RowActions } from './list-tools'
import type { ReactNode } from 'react'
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
  return (
    <div className="recordGrid">
      <table
        aria-label={label}
        style={
          total
            ? { minWidth: total, tableLayout: 'fixed' }
            : pinned
              ? { minWidth: Math.max(460, columns.length * 114) }
              : undefined
        }
      >
        {widths && total ? (
          <colgroup>
            {columns.map(([name]) => (
              <col key={name} style={{ width: ((widths[name] ?? 114) * 100) / total + '%' }} />
            ))}
          </colgroup>
        ) : null}
        <thead>
          <tr>
            {columns.map(([name]) => (
              <th className={pinned && name === action ? 'pinned' : undefined} key={name} scope="col">
                {name}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={rowKey(item)}>
              {columns.map(([name, render]) => (
                <td
                  className={pinned && name === action ? 'pinned' : undefined}
                  key={name}
                  data-title={name}
                >
                  <div>
                    {pinned && name === action ? <ActionCell>{render(item)}</ActionCell> : render(item)}
                  </div>
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function ActionCell({ children }: { children: ReactNode }) {
  return typeof children === 'string' || !children ? children : <RowActions>{children}</RowActions>
}
