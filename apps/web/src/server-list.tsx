import { ArrowDown, ArrowUp, ChevronDown, ChevronRight } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import type { Machine } from './contracts'
import { Modal, useApp } from './ui'
import { AdminTable } from './admin-table'
import { roles } from './enrollment'
import { stamp } from './monitor'
import { groupSpeed, type statusGroups } from './server-status'
import './server-list.css'

const widths: Record<string, number> = {
  名称: 132,
  启用: 46,
  状态: 75,
  公网地址: 126,
  CPU: 78,
  内存: 78,
  磁盘: 78,
  上传: 106,
  下载: 106,
  'TCP 连接': 75,
  服务器版本: 94,
  用途: 110,
  配置同步: 91,
  运行服务: 82,
  最近心跳: 169,
  操作: 84,
}
const optional = Object.keys(widths).filter((name) => !['名称', '状态', '操作'].includes(name))
const initialHidden = ['TCP 连接', '用途', '配置同步', '运行服务', '最近心跳']
type Preferences = { overview: boolean; folded: string[]; hidden: string[] }
const defaults: Preferences = { overview: true, folded: [], hidden: initialHidden }

function preferences(key: string): Preferences {
  try {
    const saved = JSON.parse(localStorage.getItem(key) || 'null')
    if (
      typeof saved?.overview === 'boolean' &&
      Array.isArray(saved?.folded) &&
      Array.isArray(saved?.hidden)
    ) {
      return {
        overview: saved.overview,
        folded: saved.folded.filter((id: unknown) => typeof id === 'string'),
        hidden: optional.filter((name) => saved.hidden.includes(name)),
      }
    }
  } catch {
    /* Storage is optional. */
  }
  return defaults
}

export function useFleetDisplay() {
  const { api } = useApp()
  const key = 'fcp.fleet.display.v1.' + api.staff?.id
  const [state, set] = useState(() => preferences(key))
  const update = (changes: Partial<Preferences>) => {
    const next = { ...state, ...changes }
    set(next)
    // Only layout choices and folded group IDs. Never persist selections or host data.
    try {
      localStorage.setItem(key, JSON.stringify(next))
    } catch {
      /* Keep the in-memory preferences. */
    }
  }
  return {
    ...state,
    fold: (folded: string[]) => update({ folded }),
    setOverview: (overview: boolean) => update({ overview }),
    setHidden: (hidden: string[]) => update({ hidden }),
  }
}
export function FleetColumns({
  hidden,
  save,
  close,
}: {
  hidden: string[]
  save: (names: string[]) => void
  close: () => void
}) {
  const [off, set] = useState(hidden)
  return (
    <Modal title="显示列" close={close}>
      <div className="stack">
        <small>名称、状态和操作始终显示。选择会保存在当前浏览器。</small>
        <div className="fleetColumns">
          {optional.map((name) => (
            <label className="check" key={name}>
              <input
                type="checkbox"
                checked={!off.includes(name)}
                onChange={(e) => set(e.target.checked ? off.filter((x) => x !== name) : [...off, name])}
              />
              {name}
            </label>
          ))}
        </div>
        <div className="operatorActions">
          <button onClick={() => set(initialHidden)}>恢复默认</button>
          <button
            className="primary"
            onClick={() => {
              save(off)
              close()
            }}
          >
            应用
          </button>
        </div>
      </div>
    </Modal>
  )
}

type Section = ReturnType<typeof statusGroups>[number]

function resource(m: Machine, label: string, value: number) {
  if (!m.enabled || !m.online || !m.info.os || !Number.isFinite(value)) return '—'
  return (
    <div className="resourceBars" data-level={value > 90 ? 'high' : value > 80 ? 'warn' : 'normal'}>
      <div>
        <meter aria-label={label} min={0} max={100} low={81} high={91} optimum={0} value={value} />
        <span>{value}%</span>
      </div>
    </div>
  )
}
export function FleetOverview({ items, issues }: { items: Machine[]; issues: number }) {
  const live = items.filter((m) => m.enabled && !m.pending_until)
  const online = live.filter((m) => m.online)
  const reporting = online.filter((m) => m.info.os)
  const total = (key: 'tx' | 'rx' | 'connections') => reporting.reduce((sum, m) => sum + m.info[key], 0)
  return (
    <dl className="fleetOverview" aria-label="全局运行概览">
      <div>
        <dt>服务器总数</dt>
        <dd>{items.length}</dd>
      </div>
      <div>
        <dt>在线 / 已启用</dt>
        <dd>
          {online.length} / {live.length}
          {issues > 0 && <small className="danger">{issues} 异常</small>}
        </dd>
      </div>
      <div>
        <dt>
          <ArrowUp />
          总上行速度
        </dt>
        <dd>{groupSpeed(total('tx'), reporting.length)}</dd>
      </div>
      <div>
        <dt>
          <ArrowDown />
          总下行速度
        </dt>
        <dd>{groupSpeed(total('rx'), reporting.length)}</dd>
      </div>
      <div>
        <dt>TCP 连接</dt>
        <dd>{reporting.length ? total('connections').toLocaleString() : '—'}</dd>
      </div>
      <div>
        <dt>运行服务</dt>
        <dd>
          {online.reduce((n, m) => n + m.services.filter((s) => s.enabled && s.healthy).length, 0)} /{' '}
          {live.reduce((n, m) => n + m.services.filter((s) => s.enabled).length, 0)}
        </dd>
      </div>
    </dl>
  )
}

function syncLabel(m: Machine) {
  const forwards = Object.values(m.info.forward_status || {})
  if (forwards.some((v) => v < 0)) return '转发异常'
  if (!m.services.length && !forwards.length) return '—'
  return m.services.every((s) => s.applied === s.desired) ? '已同步' : '待同步'
}

export function ServerSection({
  section,
  hidden,
  collapsed,
  fold,
  selection,
  locked,
  pick,
  view,
  toggle,
  association,
  actions,
  label,
  tools,
}: {
  section: Section
  hidden: string[]
  collapsed: boolean
  fold: () => void
  selection: string[]
  locked: boolean
  pick: (ids: string[]) => void
  view: (m: Machine) => void
  toggle: (m: Machine) => void
  association: (m: Machine) => ReactNode
  actions: (m: Machine) => ReactNode
  label: (m: Machine) => string
  tools: ReactNode
}) {
  const ids = section.rows.filter((m) => !m.legacy && !m.pending_until).map((m) => m.id)
  const picked = ids.filter((id) => selection.includes(id))
  const all = !!ids.length && picked.length === ids.length
  const speed = (m: Machine, key: 'tx' | 'rx') =>
    m.enabled && m.online && m.info.os ? groupSpeed(m.info[key], 1) : '—'
  const columns: [string, (m: Machine) => ReactNode][] = [
    [
      '名称',
      (m) => (
        <div className="fleetIdentity">
          <input
            type="checkbox"
            aria-label={m.name}
            disabled={locked || m.legacy || !!m.pending_until}
            checked={selection.includes(m.id)}
            onChange={() =>
              pick(
                selection.includes(m.id) ? selection.filter((id) => id !== m.id) : [...selection, m.id],
              )
            }
          />
          {m.pending_until ? (
            <strong>{m.name}</strong>
          ) : (
            <button className="itemName" onClick={() => view(m)}>
              {m.name}
            </button>
          )}
          {association(m)}
        </div>
      ),
    ],
    [
      '启用',
      (m) => (
        <input
          className="fleetSwitch"
          type="checkbox"
          role="switch"
          aria-label={'启用 ' + m.name}
          checked={m.pending_until ? !m.initially_disabled : m.enabled}
          disabled={m.legacy || !!m.pending_until}
          onChange={() => toggle(m)}
        />
      ),
    ],
    [
      '状态',
      (m) => (
        <span className="hostState" data-state={label(m)}>
          {label(m)}
        </span>
      ),
    ],
    ['上传', (m) => speed(m, 'tx')],
    ['下载', (m) => speed(m, 'rx')],
    ['公网地址', (m) => <span title={m.address}>{m.address || '未配置'}</span>],
    ['CPU', (m) => resource(m, 'CPU', m.info.cpu)],
    ['内存', (m) => resource(m, '内存', m.info.ram)],
    ['磁盘', (m) => resource(m, '磁盘', m.info.disk)],
    [
      'TCP 连接',
      (m) => (m.enabled && m.online && m.info.os ? m.info.connections.toLocaleString() : '—'),
    ],
    [
      '服务器版本',
      (m) => (
        <>
          {m.info.build || '—'}
          {m.update && <small>可升级至 {m.update}</small>}
        </>
      ),
    ],
    [
      '用途',
      (m) =>
        [
          ...new Set(
            m.services
              .map((s) => roles[s.role] || s.role)
              .concat(Object.keys(m.info.forward_status || {}).length ? ['转发'] : []),
          ),
        ].join('、') || '未分配',
    ],
    ['配置同步', syncLabel],
    [
      '运行服务',
      (m) =>
        m.services.filter((s) => s.enabled && s.healthy && m.online).length +
        ' / ' +
        m.services.filter((s) => s.enabled).length,
    ],
    ['最近心跳', (m) => (m.seen ? stamp(m.seen) : '—')],
    ['操作', actions],
  ]
  return (
    <section className="serverSection" aria-label={section.name}>
      <div className="fleetBand">
        <input
          type="checkbox"
          aria-label={'全选 ' + section.name}
          checked={all}
          ref={(el) => {
            if (el) el.indeterminate = !all && picked.length > 0
          }}
          disabled={locked || !ids.length}
          onChange={() =>
            pick(
              all ? selection.filter((id) => !ids.includes(id)) : [...new Set([...selection, ...ids])],
            )
          }
        />
        <button type="button" className="fleetFold" aria-expanded={!collapsed} onClick={fold}>
          <span>
            {collapsed ? <ChevronRight /> : <ChevronDown />}
            <strong>{section.name}</strong>
          </span>
          <span className="fleetOnline">
            {section.online} / {section.total} 在线
            {section.rows.length !== section.total ? ` · 筛选 ${section.rows.length} 台` : ''}
          </span>
        </button>
        <div className="fleetRates" title="按全组在线服务器的实时采样汇总，筛选仅影响列表">
          <span>
            <ArrowUp />
            全组上行 <b>{groupSpeed(section.tx, section.samples)}</b>
          </span>
          <span>
            <ArrowDown />
            全组下行 <b>{groupSpeed(section.rx, section.samples)}</b>
          </span>
        </div>
        <div className="fleetTools">{tools}</div>
      </div>
      {!collapsed && (
        <AdminTable<Machine>
          label={'服务器管理 · ' + section.name}
          items={section.rows}
          rowKey={(m) => m.id}
          widths={widths}
          columns={columns.filter(([name]) => !hidden.includes(name))}
        />
      )}
    </section>
  )
}
