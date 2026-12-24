import { useState } from 'react'
import { ArrowUp, ArrowDown, X } from 'lucide-react'
import type { FrontMember, Machine, FrontPool } from './contracts'
import { modes } from './pools'

// Selection is explicit. Filtering, group changes and background polling never
// add or drop a previously selected server.
export function MemberPicker({
  hosts,
  combined = false,
  pools,
  value,
  change,
  limit,
  strategy,
  choose,
  role,
}: {
  combined?: boolean
  hosts: Machine[]
  pools: FrontPool[]
  value: FrontMember[]
  change: (v: FrontMember[]) => void
  limit: number
  role: string
  strategy?: string
  choose?: (v: string) => void
}) {
  const heading = role === '前置' ? '入口' : role
  const [group, filter] = useState('')
  const [query, search] = useState('')
  const source = pools.find((p) => p.id === group)
  const match = query.trim().toLowerCase()
  const available = hosts.filter(
    (h) =>
      (!group || source?.members.some((m) => m.machine === h.id)) &&
      [h.name, h.region, h.address].join(' ').toLowerCase().includes(match),
  )
  const move = (i: number, n: number) => {
    const updated = value.slice()
    updated.splice(n, 0, ...updated.splice(i, 1))
    change(updated)
  }
  const remove = (machine: string) => change(value.filter((m) => m.machine !== machine))
  return (
    <div className="poolEditor manualMembers">
      <div className="routeFields">
        <label>
          按服务器分组筛选
          <select value={group} onChange={(e) => filter(e.target.value)}>
            <option value="">全部服务器</option>
            {pools.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name} · {p.members.length} 台
              </option>
            ))}
          </select>
        </label>
        <label>
          搜索服务器
          <input
            type="search"
            value={query}
            onChange={(e) => search(e.target.value)}
            placeholder="名称、地区或地址"
          />
        </label>
      </div>
      <div className="memberChoices">
        {available.length === 0 && <small>没有匹配的在线服务器</small>}
        {available.map((h) => {
          const checked = value.some((m) => m.machine === h.id)
          return (
            <label className="check" key={h.id}>
              <input
                type="checkbox"
                checked={checked}
                aria-label={'选择' + role + ' ' + h.name}
                disabled={!checked && value.length >= limit}
                onChange={() =>
                  checked
                    ? remove(h.id)
                    : change([
                        ...value,
                        {
                          machine: h.id,
                          weight: source?.members.find((m) => m.machine === h.id)?.weight ?? 1,
                        },
                      ])
                }
              />
              <span>
                {h.name}{' '}
                <small>
                  {h.region} · {h.address}
                </small>
              </span>
            </label>
          )
        })}
      </div>
      <small>
        已选 {value.length} / {limit} 台，
        {combined
          ? '手动成员优先于分组，同一台只部署一次。'
          : '按下方顺序部署。只使用选中的服务器，不跟随分组变更。'}
      </small>
      {choose && (
        <label>
          {heading}调度
          <select value={strategy} onChange={(e) => choose(e.target.value)}>
            {(role === '前置'
              ? ['auto', 'failover', 'weighted', 'least']
              : ['auto', 'failover', 'weighted']
            ).map((s) => (
              <option key={s} value={s}>
                {modes[s]}
              </option>
            ))}
          </select>
        </label>
      )}
      {value.map((m, i) => {
        const h = hosts.find((h) => h.id === m.machine)
        return (
          <div key={m.machine} className="poolMember">
            <span>
              {i + 1}. {h?.name || m.machine + ' · 不可用'}
            </span>
            {(strategy === 'weighted' || strategy === 'least') && (
              <input
                aria-label={heading + '权重 ' + (i + 1)}
                type="number"
                min={1}
                max={100}
                required
                value={m.weight || ''}
                onChange={(e) =>
                  change(value.map((x) => (x === m ? { ...m, weight: Number(e.target.value) } : x)))
                }
              />
            )}
            <button
              type="button"
              aria-label={'上移' + role + (i + 1)}
              disabled={!i}
              onClick={() => move(i, i - 1)}
            >
              <ArrowUp />
            </button>
            <button
              type="button"
              aria-label={'下移' + role + (i + 1)}
              disabled={i === value.length - 1}
              onClick={() => move(i, i + 1)}
            >
              <ArrowDown />
            </button>
            <button type="button" aria-label={'移除' + role + (i + 1)} onClick={() => remove(m.machine)}>
              <X />
            </button>
          </div>
        )
      })}
    </div>
  )
}
