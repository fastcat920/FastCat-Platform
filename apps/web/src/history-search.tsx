import { FieldFilter, type Fields, type Condition, encodeConditions } from './field-filter'
import { useQuery } from './ui'
import { usePageState } from './page-state'

export function useHistorySearch<T>(
  path: string,
  fields: Fields,
  initial: Condition[] = [],
  scope: Condition[] = [],
) {
  const [conditions, apply] = usePageState(path + '/conditions', initial)
  const [offset, move] = usePageState(path + '/offset', 0)
  const { data, message, loading } = useQuery<{ total: number; items: T[] }>(path, {
    offset,
    conditions: [...scope, ...encodeConditions(fields, conditions)],
  })
  const filter = (
    <FieldFilter
      result={data && '共 ' + data.total + (path === '/v1/admin/content/guides/search' ? ' 篇' : ' 条')}
      fields={fields}
      initial={conditions}
      apply={(rows) => {
        move(0)
        apply(rows)
      }}
    />
  )
  const pages = (offset > 0 || (data?.total || 0) > 50) && (
    <div className="recordStep">
      <button disabled={loading || offset === 0} onClick={() => move(Math.max(0, offset - 50))}>
        上一页
      </button>
      <span>第 {1 + offset / 50} 页</span>
      <button disabled={loading || !data || offset + 50 >= data.total} onClick={() => move(offset + 50)}>
        下一页
      </button>
    </div>
  )
  return {
    data: data?.items,
    total: data?.total,
    filtered: conditions.length > 0 || scope.length > 0,
    firstPage: () => move(0),
    filter,
    pages,
    message,
  }
}
