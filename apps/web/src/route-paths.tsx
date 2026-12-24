import type { ManagedLine, PathEvent, PathWatch, RouteJob, RouteNode, RouteVariant } from './contracts'
import { stamp } from './route-diagnosis'
import { Modal, useApp, useTask } from './ui'

const reasons: Record<string, string> = {
  manual: '手动切换',
  public_probe: '入口握手失败',
  service_failed: '关联服务异常',
  probe_authorization: '落地授权异常',
  probe_transfer: '往返传输异常',
  probe_meter: '计量回执异常',
  no_backup: '暂无可用路径，正在重试',
  cooldown: '短时间内多次切换，稍后复查',
}
export function PathStatus({ watch }: { watch?: PathWatch }) {
  if (!watch) return null
  return (
    <small className={watch.failures ? 'danger' : 'caption'}>
      {watch.failures
        ? (reasons[watch.reason] || '正在复查') + (watch.failures === 1 ? '，等待复查' : '')
        : '路径检查通过'}
      {' · '}
      {stamp(watch.checked)}
    </small>
  )
}

export function PathHistory({ events }: { events: PathEvent[] }) {
  return (
    <section>
      <h3>路径切换</h3>
      {events.map((e, i) => (
        <div className="taskBar" key={e.job + '-' + e.at + '-' + i}>
          <div>
            <strong>{e.name}</strong>
            <small>
              {stamp(e.at)} · {reasons[e.reason] || '自动切换'}
            </small>
          </div>
          <span>
            路径 {e.from + 1} → 路径 {e.to + 1}
          </span>
        </div>
      ))}
    </section>
  )
}

// Parallel fronts are alternatives, not consecutive hops.
export function pathNames(nodes: RouteNode[]) {
  return ['front', 'tunnel', 'exit', 'outlet']
    .map((role) =>
      role === 'tunnel'
        ? nodes
            .filter((n) => n.role === 'tunnel' && n.branch === 0)
            .map((n) => n.name)
            .join(' → ')
        : [...new Set(nodes.filter((n) => n.role === role).map((n) => n.name))].join(' / '),
    )
    .filter(Boolean)
    .join(' → ')
}

export function pathReady(nodes: RouteNode[], status: (host: string, id: string) => string) {
  const up = (n: RouteNode) => status(n.machine, n.id) === 'ok'
  if (!nodes.filter((n) => n.role === 'exit' || n.role === 'outlet').every(up)) return false
  const fronts = nodes.filter((n) => n.role === 'front')
  return (
    fronts.length === 0 ||
    fronts.some(
      (n) => up(n) && nodes.filter((t) => t.role === 'tunnel' && n.branch === t.branch).every(up),
    )
  )
}
export type SwitchSelection = { job: RouteJob; line: ManagedLine; path: RouteVariant }
export function SwitchPath({ target, close }: { target: SwitchSelection; close: () => void }) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const { job, line, path } = target
  return (
    <Modal title="切换主用路径" close={close} locked={busy}>
      <div className="stack">
        <strong>{line.name}</strong>
        <div className="pathChoice">
          当前路径 {(job.plan.rank || 0) + 1}
          <small>{pathNames(job.plan.nodes)}</small>
        </div>
        <div className="pathChoice">
          目标路径 {path.rank + 1}
          <small>{pathNames(path.nodes)}</small>
        </div>
        <p>将先验证目标路径。通过后再切换，已连接的设备可能短暂重连。线路名称、套餐和计费倍率不变。</p>
        <button
          className="primary"
          disabled={busy}
          onClick={() =>
            run(async () => {
              await api.request('/v1/admin/routes/' + job.id + '/switch', {
                revision: line.revision,
                rank: path.rank,
              })
              close()
              reload()
              notify('已切换到路径 ' + (path.rank + 1))
            })
          }
        >
          {busy ? '正在验证目标路径' : '验证并切换'}
        </button>
        <button disabled={busy} onClick={close}>
          取消
        </button>
      </div>
    </Modal>
  )
}
