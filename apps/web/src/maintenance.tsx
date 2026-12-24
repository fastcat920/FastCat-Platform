import { useSpace } from './workspace'
import { useState } from 'react'
import { ClipboardCheck } from 'lucide-react'
import { Modal, useApp, useTask } from './ui'
import { key } from './api'
import type { Machine, MaintenancePlan, MaintenanceRecord } from './contracts'
import { machineLabel } from './machines'
import { stamp } from './route-diagnosis'

const path = '/v1/admin/maintenance'
const names: Record<string, string> = {
  check: '运行自检',
  restart: '重启 Agent',
  upgrade: '升级 Agent',
  rollback: '回退 Agent',
  disable: '停用服务器',
  enable: '启用服务器',
  archive: '删除服务器',
}
const states: Record<string, string> = {
  queued: '排队中',
  running: '执行中',
  cancelled: '已取消',
  failed: '失败',
  succeeded: '已完成',
}
const reasons: Record<string, string> = {
  permission_revoked: '操作权限已撤销',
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
export const pending = (r: MaintenanceRecord) => r.state === 'queued' || r.state === 'running'
const version = (from: string, to: string) =>
  from && to !== from ? from + ' → ' + to : from || '版本未知'

function unavailable(m: Machine, action: string, occupied: Set<string>) {
  if (occupied.has(m.id)) return '已有运维任务'
  if (action === 'enable') return m.enabled ? '已启用' : ''
  if (action === 'disable') return m.enabled ? '' : '已停用'
  if (action === 'archive') {
    if (m.enabled) return '请先停用'
    if (m.services.length) return '请先迁移关联服务'
    if (m.resource) return '请先解除云资源关联'
    return ''
  }
  if (!m.online || !m.enabled) return machineLabel(m)
  const receipt = m.info.maintenance
  if (!receipt || receipt.current !== m.info.build) return '运维服务未就绪'
  if (receipt.state === 'running') return '正在执行'
  if (action === 'upgrade' && !m.update) return '暂无可用升级包'
  if (action === 'rollback' && (!receipt.previous || receipt.previous === receipt.current))
    return '暂无回退版本'
  return ''
}
export function operationRequest(action: string, machines: string[]) {
  return { key: key(), action, machines }
}
export function Operations({
  initial,
  machines,
  rows,
  selected,
  retry = '',
  done,
  clear,
}: {
  initial?: MaintenancePlan
  machines: Machine[]
  rows: MaintenanceRecord[]
  selected: string[]
  retry?: string
  done: () => void
  clear: () => void
}) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [action, choose] = useState(initial?.input.action || retry || 'check')
  const [plan, preview] = useState<MaintenancePlan | undefined>(initial)
  const [confirmation, confirm] = useState('')
  const close = () => {
    confirm('')
    preview(undefined)
    if (initial) clear()
  }
  const occupied = new Set(rows.filter(pending).map((r) => r.target.id))
  const blocked = selected.flatMap((id) => {
    const m = machines.find((x) => x.id === id)
    if (!m || m.legacy || m.pending_until) return ['服务器列表已变化，请重新选择']
    const reason = unavailable(m, action, occupied)
    return reason ? [m.name + ' · ' + reason] : []
  })
  const expired =
    !!plan &&
    (!!blocked.length ||
      action !== plan.input.action ||
      selected.join('|') !== plan.input.machines.join('|') ||
      plan.targets.some((t) => {
        const h = machines.find((m) => m.id === t.id)
        return (
          !h ||
          h.version !== t.version ||
          t.from !== h.info.build ||
          [...new Set(h.services.flatMap((s) => s.lines || []))].sort().join('|') !==
            [...t.lines].sort().join('|')
        )
      }))
  const archive = action === 'archive'
  const immediate = archive || action === 'disable' || action === 'enable'
  const phrase = '解除托管 ' + selected.length + ' 台'
  return (
    <>
      {!initial && (
        <>
          <div className="taskBar selectedOps">
            <strong>批量操作 · 已选 {selected.length} 台</strong>
            <select
              disabled={!!retry}
              aria-label="运维操作"
              value={action}
              onChange={(e) => choose(e.target.value)}
            >
              {Object.entries(names).map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
            <button
              className="primary"
              disabled={busy || !!blocked.length || !selected.length}
              onClick={() =>
                run(async () =>
                  preview(
                    await api.request<MaintenancePlan>(
                      path + '/preview',
                      operationRequest(action, selected),
                    ),
                  ),
                )
              }
            >
              <ClipboardCheck />
              预览操作
            </button>
            <button onClick={clear}>清空</button>
          </div>
          {blocked.length > 0 && <small role="alert">{blocked.join('，')}</small>}
        </>
      )}
      {plan && (
        <Modal title={'确认' + names[plan.input.action]} locked={busy} close={close}>
          <div className="stack">
            <p>
              {archive
                ? '删除会解除托管并使主机和服务凭证失效。请确认流量已上报。历史数据、远端程序和云资源会保留。'
                : immediate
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
                  {t.address && ' · ' + t.address}
                </strong>
                <small>
                  {version(t.from, t.to)} · {t.services.length} 个服务
                </small>
                <small>关联线路 · {t.lines.join('、') || '无'}</small>
              </div>
            ))}
            {expired && <p role="alert">名单、版本或关联线路已变化，请关闭后重新核对。</p>}
            {archive && (
              <label>
                输入「{phrase}」确认
                <input
                  value={confirmation}
                  autoComplete="off"
                  onChange={(e) => confirm(e.target.value)}
                />
              </label>
            )}
            <button
              className={archive ? 'danger' : 'primary'}
              disabled={busy || expired || (archive && confirmation.trim() !== phrase)}
              onClick={() =>
                run(async () => {
                  await api.request(path + '/apply', { input: plan.input, digest: plan.digest })
                  notify(archive ? '已解除托管' : immediate ? '已更新服务器状态' : '运维任务已提交')
                  preview(undefined)
                  done()
                  reload()
                })
              }
            >
              {archive ? '确认删除' : immediate ? '确认执行' : '开始执行'}
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}

export function MaintenanceRecords({ rows }: { rows: MaintenanceRecord[] }) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const { visit } = useSpace()
  const [cancelling, cancel] = useState('')
  const batchGroups = new Map<string, MaintenanceRecord[]>()
  for (const row of rows) {
    const items = batchGroups.get(row.batch) ?? []
    items.push(row)
    batchGroups.set(row.batch, items)
  }
  return (
    <div className="taskList">
      {Array.from(batchGroups.entries()).map(([id, list]) => (
        <section className="taskBatch" key={id}>
          <div className="taskBar">
            <strong>{names[list[0].action]}</strong>
            <small>{stamp(list[0].created)}</small>
            {list.some((r) => r.state === 'failed') && (
              <button disabled={busy} onClick={() => visit('servers', { id, filter: 'retry' })}>
                仅重试失败项
              </button>
            )}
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
                className={r.state === 'failed' ? 'danger' : r.state === 'succeeded' ? 'taskReady' : ''}
              >
                {states[r.state]}
                {r.reason && ' · ' + (reasons[r.reason] || r.reason)}
              </span>
            </div>
          ))}
        </section>
      ))}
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

export function VersionCheck({
  machines,
  rows,
  upgrade,
  busy,
  close,
}: {
  machines: Machine[]
  rows: MaintenanceRecord[]
  upgrade: (ids: string[]) => void
  busy: boolean
  close: () => void
}) {
  const occupied = new Set(rows.filter(pending).map((r) => r.target.id))
  const ready = machines.filter((m) => !unavailable(m, 'upgrade', occupied))
  return (
    <Modal title="检查更新" close={close} locked={busy}>
      <div className="stack">
        <strong>
          已检查 {machines.length} 台 · 可升级 {ready.length} 台
        </strong>
        {machines.map((m) => (
          <div key={m.id} className="machineSlot">
            <strong>
              {m.name} · {m.address}
            </strong>
            <span>{version(m.info.build, m.update || m.info.build)}</span>
            <small>{unavailable(m, 'upgrade', occupied) || '可升级'}</small>
          </div>
        ))}
        {ready.length > 25 ? (
          <p>每批最多 25 台，请先缩小筛选范围。</p>
        ) : (
          !!ready.length && (
            <button disabled={busy} className="primary" onClick={() => upgrade(ready.map((m) => m.id))}>
              预览升级（{ready.length}）
            </button>
          )
        )}
        <button disabled={busy} onClick={close}>
          完成
        </button>
      </div>
    </Modal>
  )
}
