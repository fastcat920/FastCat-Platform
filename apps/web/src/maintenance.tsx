import { useEffect, useState } from 'react'
import { ClipboardCheck, RefreshCw } from 'lucide-react'
import { Card, Empty, Modal, useApp, useLoad, useTask } from './ui'
import { key } from './api'
import type { Machine, MaintenancePlan, MaintenanceRecord } from './contracts'
import { machineLabel } from './machines'
import { stamp } from './monitor'

const path = '/v1/admin/maintenance'
const names: Record<string, string> = {
  check: '运行自检',
  restart: '重启 Agent',
  upgrade: '升级 Agent',
  rollback: '回退 Agent',
  disable: '停用服务器',
  enable: '启用服务器',
}
const states: Record<string, string> = {
  queued: '排队中',
  running: '执行中',
  cancelled: '已取消',
  failed: '失败',
  succeeded: '已完成',
}
const reasons: Record<string, string> = {
  previous_failed: '同批上一个任务失败',
  operator: '管理员取消',
  version_changed: '服务器版本已变化',
  sequence: '任务顺序不一致',
  release: '安装失败',
  restart: '重启失败',
  rollback: '回退失败',
  download: '无法获取版本文件',
  verification: '版本或签名校验失败',
  self_test: '自检未通过',
  restored: '新版自检失败，已恢复原版',
  interrupted: '上次执行中断',
  expired: '指令已过期',
  health: '服务尚未恢复',
  timeout: '等待服务器超时',
}
const pending = (r: MaintenanceRecord) => r.state === 'queued' || r.state === 'running'
const version = (from: string, to: string) =>
  from && to !== from ? from + ' → ' + to : from || '版本未知'

function unavailable(m: Machine, action: string, occupied: Set<string>) {
  if (occupied.has(m.id)) return '已有运维任务'
  if (action === 'enable') return m.enabled ? '已启用' : ''
  if (action === 'disable') return m.enabled ? '' : '已停用'
  if (!m.online || !m.enabled) return machineLabel(m)
  const receipt = m.info.maintenance
  if (!receipt || receipt.current !== m.info.build) return '运维服务未就绪'
  if (receipt.state === 'running') return '正在执行'
  if (action === 'rollback' && !receipt.previous) return '暂无回退版本'
  return ''
}
export function Maintenance() {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const hosts = useLoad<Machine[]>('/v1/admin/machines')
  const history = useLoad<MaintenanceRecord[]>(path)
  const [action, choose] = useState('check')
  const [query, search] = useState('')
  const [selected, select] = useState<string[]>([])
  const [plan, preview] = useState<MaintenancePlan>()
  const [cancelling, cancel] = useState('')
  const active = history.data?.some(pending)
  useEffect(() => {
    if (!active) return
    const update = () => {
      if (!document.hidden) reload()
    }
    const timer = setInterval(update, 5000)
    document.addEventListener('visibilitychange', update)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', update)
    }
  }, [active, reload])
  if (hosts.message || history.message || !hosts.data || !history.data)
    return hosts.message || history.message
  const rows = history.data
  const occupied = new Set(rows.filter(pending).map((r) => r.target.id))
  const machines = hosts.data.filter((m) => !m.legacy && !m.pending_until)
  const visible = machines.filter((m) =>
    [m.name, m.address, m.region, m.id, m.note]
      .join(' ')
      .toLowerCase()
      .includes(query.trim().toLowerCase()),
  )
  const eligible = visible.filter((m) => !unavailable(m, action, occupied)).map((m) => m.id)
  const valid = selected.every((id) =>
    machines.some((m) => m.id === id && !unavailable(m, action, occupied)),
  )
  const immediate = action === 'disable' || action === 'enable'
  const batchGroups = new Map<string, MaintenanceRecord[]>()
  for (const row of rows) {
    const items = batchGroups.get(row.batch) ?? []
    items.push(row)
    batchGroups.set(row.batch, items)
  }
  const selectAll = () => {
    const next = Array.from(new Set([...selected, ...eligible]))
    if (next.length > 25) notify('单批最多 25 台，请筛选后再全选。', true)
    else select(next)
  }
  return (
    <div className="stack">
      <Card
        title="批量运维"
        extra={
          <button onClick={reload} disabled={busy || hosts.loading}>
            <RefreshCw />
            刷新
          </button>
        }
      >
        <div className="machineSearch">
          <input
            type="search"
            aria-label="筛选托管服务器"
            placeholder="搜索服务器名称、地址或地区"
            value={query}
            onChange={(e) => search(e.target.value)}
          />
          <select
            aria-label="运维操作"
            value={action}
            onChange={(e) => {
              choose(e.target.value)
              select([])
            }}
          >
            {Object.entries(names).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </div>
        <div className="taskBar">
          <small>
            已选 {selected.length} / 25 台 · {immediate ? '确认后同时生效' : '按选择顺序逐台执行'}
          </small>
          <button
            onClick={selectAll}
            disabled={!eligible.length || eligible.every((id) => selected.includes(id))}
          >
            全选可用
          </button>
          <button onClick={() => select([])} disabled={!selected.length}>
            清空
          </button>
        </div>
        {!visible.length && (
          <Empty>{machines.length ? '没有匹配的服务器' : '接入托管服务器后可创建任务。'}</Empty>
        )}
        {visible.map((m) => {
          const reason = unavailable(m, action, occupied)
          const index = selected.indexOf(m.id)
          return (
            <label className="taskHost" key={m.id}>
              <input
                type="checkbox"
                aria-label={m.name}
                checked={index >= 0}
                disabled={index < 0 && (!!reason || selected.length >= 25)}
                onChange={(e) =>
                  select(e.target.checked ? [...selected, m.id] : selected.filter((id) => id !== m.id))
                }
              />
              <span>
                <strong>{m.name}</strong>
                <small>{[m.region, m.address].filter(Boolean).join(' · ')}</small>
              </span>
              <span>
                {m.info.build || '版本未知'}
                <small>{m.services.length} 个服务</small>
              </span>
              <span className={reason ? '' : 'taskReady'}>
                {reason || (index >= 0 ? '顺序 ' + (index + 1) : machineLabel(m))}
              </span>
            </label>
          )
        })}
        {visible.some((m) => m.online && m.enabled && !m.info.maintenance) && !immediate && (
          <p className="caption">未就绪的服务器需检查 fastcat-maintenance.timer 或更新安装组件。</p>
        )}
        {!valid && (
          <p className="danger" role="alert">
            已选服务器状态发生变化，请重新选择。
          </p>
        )}
        <div className="taskBar end">
          <button
            className="primary"
            disabled={busy || !valid || !selected.length}
            onClick={() =>
              run(async () => {
                preview(
                  await api.request<MaintenancePlan>(path + '/preview', {
                    key: key(),
                    action,
                    machines: selected,
                  }),
                )
              })
            }
          >
            <ClipboardCheck />
            预览操作
          </button>
        </div>
      </Card>
      <Card title="运维记录" extra={<small>{active ? '每 5 秒刷新' : '最近的任务'}</small>}>
        {!rows.length && <Empty>还没有运维记录</Empty>}
        {Array.from(batchGroups.entries()).map(([id, list]) => (
          <section className="taskBatch" key={id}>
            <div className="taskBar">
              <strong>{names[list[0].action]}</strong>
              <small>{stamp(list[0].created)}</small>
              {list.some((r) => r.state === 'queued') && (
                <button disabled={busy} onClick={() => cancel(id)}>
                  取消等待任务
                </button>
              )}
            </div>
            {list.map((r) => (
              <div key={r.id} className="taskRecord">
                <span>{r.target.name}</span>
                <small>{version(r.target.from, r.target.to)}</small>
                <span
                  className={
                    r.state === 'failed' ? 'danger' : r.state === 'succeeded' ? 'taskReady' : ''
                  }
                >
                  {states[r.state]}
                  {r.reason && ' · ' + (reasons[r.reason] || r.reason)}
                </span>
              </div>
            ))}
          </section>
        ))}
      </Card>
      {plan && (
        <Modal title={'确认' + names[plan.input.action]} locked={busy} close={() => preview(undefined)}>
          <div className="stack">
            <p>
              {immediate
                ? action === 'disable'
                  ? '同时停用下列服务器，关联服务会停止，未配置备用入口的线路可能中断。'
                  : '下列服务器将在下次心跳时恢复已分配的服务。'
                : '按下列顺序执行，上一台成功后继续，失败则取消剩余任务。'}
            </p>
            {!immediate && action !== 'check' && (
              <small>操作会重启 Agent，当前服务器上的连接可能中断。</small>
            )}
            {plan.targets.map((t, i) => (
              <div className="machineSlot" key={t.id}>
                <strong>
                  {i + 1}. {t.name}
                </strong>
                <small>
                  {version(t.from, t.to)} · {t.services.length} 个服务
                </small>
                <small>关联线路 · {t.lines.join('、') || '无'}</small>
              </div>
            ))}
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request(path + '/apply', { input: plan.input, digest: plan.digest })
                  notify(immediate ? '已更新服务器状态' : '运维任务已提交')
                  preview(undefined)
                  select([])
                  reload()
                })
              }
            >
              {immediate ? '确认执行' : '开始执行'}
            </button>
          </div>
        </Modal>
      )}
      {cancelling && (
        <Modal title="取消等待任务" locked={busy} close={() => cancel('')}>
          <div className="stack">
            <p>只取消本批仍在排队的任务。已开始的操作会继续执行。</p>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request(path + '/' + cancelling + '/cancel', {})
                  cancel('')
                  reload()
                  notify('已取消等待任务')
                })
              }
            >
              确认取消
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}
