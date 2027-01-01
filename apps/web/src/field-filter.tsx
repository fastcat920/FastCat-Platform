import { useState, useContext } from 'react'
import { createPortal } from 'react-dom'
import { Filter, Plus, Trash2, X } from 'lucide-react'
import { FilterSlot, Modal, useTask } from './ui'
import { dateValue, dateInput } from './calendar'
import './list-tools.css'

type Kind = 'text' | 'number' | 'date' | Record<string, string>
export type Fields = Record<string, [string, Kind]>
export type Condition = { field: string; op: string; value: string }
type Row = Condition & { id: number }
let serial = 0
export const yesNo = { true: '是', false: '否' }
const ops = (kind: Kind) =>
  kind === 'text'
    ? ['contains', '=', '!=']
    : typeof kind === 'object'
      ? ['=', '!=']
      : ['=', '!=', '>=', '>', '<=', '<']
export function dateConditions(field: string, start?: number, end?: number): Condition[] {
  const result: Condition[] = []
  if (start) result.push({ field, op: '>=', value: dateInput(start) })
  if (end) result.push({ field, op: '<=', value: dateInput(end - 1) })
  return result
}
export function encodeConditions(fields: Fields, rows: Condition[]) {
  return rows.map((r) =>
    fields[r.field][1] === 'date'
      ? { ...r, value: String(dateValue(r.value)), end: dateValue(r.value, true) }
      : r,
  )
}
export function matches(rows: Condition[], values: Record<string, string | boolean | number>) {
  return rows.every(({ field, op, value }) => {
    const a = values[field]
    const v = typeof a === 'number' ? Number(value) : value.toLowerCase()
    const x = typeof a === 'number' ? a : String(a).toLowerCase()
    switch (op) {
      case 'contains':
        return String(x).includes(String(v))
      case '=':
        return x === v
      case '!=':
        return x !== v
      case '>':
        return x > v
      case '<':
        return x < v
      case '>=':
        return x >= v
      case '<=':
        return x <= v
      default:
        return false
    }
  })
}
export function FieldFilter({
  fields,
  initial = [],
  matchAny,
  apply,
  result,
  disabled = false,
}: {
  fields: Fields
  initial?: Condition[]
  matchAny?: boolean
  apply: (rows: Condition[], anyMatch: boolean) => Promise<void> | void
  result?: string
  disabled?: boolean
}) {
  const slot = useContext(FilterSlot)
  const [either, choose] = useState(false)
  const [saved, save] = useState(initial)
  const [draft, set] = useState<Row[]>()
  const { busy, run } = useTask()
  const first = Object.keys(fields)[0]
  const fresh = (field = first): Row => ({
    id: ++serial,
    field,
    op: ops(fields[field][1])[0],
    value: '',
  })
  const change = (id: number, patch: Partial<Row>) =>
    set((old) => old?.map((r) => (r.id === id ? { ...r, ...patch } : r)))
  const commit = (rows: Row[]) =>
    run(async () => {
      const conditions = rows.map(({ field, op, value }) => ({ field, op, value: value.trim() }))
      await apply(conditions, conditions.length > 1 && either)
      save(conditions)
      set(undefined)
    })
  const details = saved.map(({ field, op, value }) => {
    const [name, kind] = fields[field] || [field, 'text']
    return (
      name +
      ' ' +
      (op === 'contains' ? '包含' : op) +
      ' ' +
      (typeof kind === 'object' ? (kind[value] ?? value) : value)
    )
  })
  const summary = details.join(matchAny ? ' 或 ' : ' · ')
  const trigger = (
    <div className="listFilter">
      <button
        type="button"
        aria-label="过滤器"
        title={summary || '过滤器'}
        aria-haspopup="dialog"
        disabled={disabled || busy}
        onClick={() => {
          choose(!!matchAny)
          set(saved.length ? saved.map((r) => ({ ...r, id: ++serial })) : [fresh()])
        }}
      >
        <Filter size={15} />
        过滤器{saved.length > 0 && <span>{saved.length}</span>}
      </button>
      {result && (
        <span className="filterResult" role="status">
          {result}
        </span>
      )}
      {saved.length > 0 && (
        <div className="currentFilters">
          <span title={summary}>{summary}</span>
          <button
            type="button"
            className="iconButton"
            title="清除筛选条件"
            aria-label="清除筛选条件"
            disabled={busy || disabled}
            onClick={() => commit([])}
          >
            <X size={14} />
          </button>
        </div>
      )}
    </div>
  )
  return (
    <>
      {slot ? createPortal(trigger, slot) : trigger}
      {draft && (
        <Modal title="过滤器" drawer locked={busy} close={() => set(undefined)}>
          <form
            className="conditionsForm"
            onSubmit={(e) => {
              e.preventDefault()
              commit(draft)
            }}
          >
            {matchAny === undefined ? (
              <small>仅显示同时满足所有条件的记录</small>
            ) : (
              <label>
                匹配方式
                <select
                  value={either ? 'any' : 'all'}
                  onChange={(e) => choose(e.target.value === 'any')}
                >
                  <option value="all">满足全部条件</option>
                  <option value="any">满足任一条件</option>
                </select>
              </label>
            )}
            {draft.map(({ id, field, op, value }, i) => {
              const kind = fields[field][1]
              return (
                <fieldset key={id} disabled={busy}>
                  <legend>
                    条件 {i + 1}
                    <button
                      type="button"
                      aria-label={'删除条件 ' + (i + 1)}
                      className="icon"
                      onClick={() => set(draft.filter((r) => r.id !== id))}
                    >
                      <Trash2 size={17} />
                    </button>
                  </legend>
                  <label>
                    字段名
                    <select value={field} onChange={(e) => change(id, { ...fresh(e.target.value), id })}>
                      {Object.entries(fields).map(([k, [label]]) => (
                        <option key={k} value={k}>
                          {label}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label>
                    条件
                    <select value={op} onChange={(e) => change(id, { op: e.target.value })}>
                      {ops(kind).map((x) => (
                        <option key={x} value={x}>
                          {x === 'contains' ? '模糊' : x}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label>
                    欲检索内容
                    {typeof kind === 'object' ? (
                      <select
                        required
                        value={value}
                        onChange={(e) => change(id, { value: e.target.value })}
                      >
                        <option value="" disabled>
                          请选择
                        </option>
                        {Object.entries(kind).map(([k, label]) => (
                          <option key={k} value={k}>
                            {label}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <input
                        required
                        maxLength={320}
                        type={kind}
                        min={kind === 'number' ? 0 : kind === 'date' ? '1970-01-02' : undefined}
                        step={kind === 'number' ? 'any' : undefined}
                        pattern={kind === 'text' ? '.*\\S.*' : undefined}
                        placeholder="值"
                        value={value}
                        onChange={(e) => change(id, { value: e.target.value })}
                      />
                    )}
                  </label>
                </fieldset>
              )
            })}
            <button
              type="button"
              disabled={busy || draft.length >= 20}
              onClick={() => set([...draft, fresh()])}
            >
              <Plus size={16} />
              添加条件
            </button>
            <div className="conditionFooter">
              <button type="button" disabled={busy} onClick={() => commit([])}>
                重置
              </button>
              <button type="button" disabled={busy} onClick={() => set(undefined)}>
                取消
              </button>
              <button disabled={busy} className="primary">
                检索
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  )
}
