import { useEffect, useState } from 'react'
import { Activity, Pause, Play } from 'lucide-react'
import { Empty, Modal, useApp, useLoad } from './ui'
import type { Machine, RouteJob, MaintenanceRecord, PoolSync, PathSummary, FrontPool } from './contracts'
import { MaintenanceRecords, pending } from './maintenance'
import { PathHistory, PathStatus } from './route-paths'
import { stamp } from './route-diagnosis'

export function useOperations(fleet = false) {
  const [paused, pause] = useState(false)
  const live = fleet && !paused
  // A single machine response contains the latest counters, health and Agent build.
  // Fetch the slower changing configuration separately without refreshing the whole console.
  const pools = useLoad<FrontPool[]>('/v1/admin/front-pools', live ? 10000 : 0, live)
  const hosts = useLoad<Machine[]>('/v1/admin/machines', live ? 3000 : 0, live)
  const jobs = useLoad<RouteJob[]>('/v1/admin/routes', live ? 10000 : 0, live)
  const tasks = useLoad<MaintenanceRecord[]>('/v1/admin/maintenance', live ? 5000 : 0, live)
  const sync = useLoad<PoolSync[]>('/v1/admin/front-pools/sync', live ? 10000 : 0, live)
  const paths = useLoad<PathSummary>('/v1/admin/routes/paths', live ? 10000 : 0, live)
  const { reload } = useApp()
  const pendingHosts =
    hosts.data?.filter((m) => m.pending_until && m.pending_until > Date.now() / 1000) || []
  const queue = sync.data?.filter((s) => ['waiting', 'queued'].includes(s.state)) || []
  const checking = paths.data?.watches.filter((w) => w.failures === 1).length || 0
  const running =
    checking +
    (tasks.data?.filter(pending).length || 0) +
    (jobs.data?.filter((j) => j.state === 'pending').length || 0) +
    pendingHosts.length +
    queue.length
  const ms = running ? 5000 : 10000
  useEffect(() => {
    if (paused || fleet) return
    function refresh() {
      if (!document.hidden) reload()
    }
    const t = setInterval(refresh, ms)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      clearInterval(t)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [paused, fleet, ms, reload])
  function setPaused(next: boolean) {
    if (paused && !next) reload()
    pause(next)
  }
  return { pools, hosts, jobs, tasks, sync, paths, paused, pause: setPaused, pendingHosts, running }
}
export type OperationsData = ReturnType<typeof useOperations>
export function OperationButtons({ data, show }: { data: OperationsData; show: () => void }) {
  const { paused, pause, running } = data
  return (
    <div className="networkTools">
      <button onClick={show} aria-label="任务中心">
        <Activity />
        任务中心{!!running && <span className="countDot">{running}</span>}
      </button>
      <button
        className="icon"
        onClick={() => pause(!paused)}
        title={paused ? '继续刷新' : '暂停刷新'}
        aria-label={paused ? '继续刷新' : '暂停刷新'}
      >
        {paused ? <Play /> : <Pause />}
      </button>
    </div>
  )
}
const human: Record<string, string> = {
  active: '已部署',
  pending: '部署中',
  failed: '失败',
  cancelled: '已取消',
  retired: '已替换',
  queued: '排队中',
  paused: '等待线路启用',
  waiting: '等待上次任务',
  deploying: '验证中',
}
export function TaskCenter({
  data,
  close,
  inspect,
  groups,
}: {
  data: OperationsData
  close?: () => void
  inspect: (j: RouteJob) => void
  groups: (id: string) => void
}) {
  const [view, select] = useState('all')
  const accepts = (busy: boolean, failed: boolean) =>
    view === 'all' || view === (busy ? 'busy' : failed ? 'failed' : 'done')
  const events = accepts(false, false) ? data.paths.data?.events || [] : []
  const alerts =
    data.paths.data?.watches.filter(
      (w) => w.failures > 0 && accepts(w.failures === 1, w.failures > 1),
    ) || []
  const hosts = accepts(true, false) ? data.pendingHosts : []
  const tasks = data.tasks.data?.filter((t) => accepts(pending(t), t.state === 'failed')) || []
  const sync =
    data.sync.data?.filter(
      (s) => s.state !== 'deploying' && accepts(s.state !== 'failed', s.state === 'failed'),
    ) || []
  const jobs = data.jobs.data?.filter((j) => accepts(j.state === 'pending', j.state === 'failed')) || []
  if (
    !close &&
    view === 'all' &&
    ![hosts, tasks, jobs, sync, events, alerts].some((list) => list.length) &&
    [data.tasks, data.sync, data.jobs, data.hosts, data.paths].every(
      (item) => item.data && !item.message,
    )
  )
    return <small>暂无维护与部署任务</small>
  const body = (
    <div className="stack">
      <div className="networkTabs" role="group" aria-label="任务状态">
        {Object.entries({ all: '全部', busy: '进行中', failed: '失败', done: '已结束' }).map(
          ([id, name]) => (
            <button key={id} aria-pressed={view === id} onClick={() => select(id)}>
              {name}
            </button>
          ),
        )}
      </div>
      <small>
        {data.paused ? '已暂停刷新' : data.running ? '每 5 秒刷新' : '每 10 秒刷新'} ·
        关闭后后台任务继续执行
      </small>
      {data.tasks.message ||
        data.sync.message ||
        data.jobs.message ||
        data.hosts.message ||
        data.paths.message}
      {!hosts.length &&
        !tasks.length &&
        !jobs.length &&
        !sync.length &&
        !events.length &&
        !alerts.length && <Empty>没有符合条件的任务</Empty>}
      {!!alerts.length && (
        <section>
          <h3>路径待恢复</h3>
          {alerts.map((w) => {
            const job = data.jobs.data?.find((j) => j.id === w.job)
            return (
              <div className="taskBar" key={w.job}>
                <div>
                  <strong>{job?.plan.input.name || '线路检查'}</strong>
                  <PathStatus watch={w} />
                </div>
                {job && <button onClick={() => inspect(job)}>查看路径</button>}
              </div>
            )
          })}
        </section>
      )}
      {hosts.length > 0 && (
        <section>
          <h3>等待接入</h3>
          {hosts.map((m) => (
            <div className="taskBar" key={m.id}>
              {m.name}
              <small>凭证有效至 {stamp(m.pending_until!)}</small>
            </div>
          ))}
        </section>
      )}
      {!!tasks.length && (
        <section>
          <h3>服务器运维</h3>
          <MaintenanceRecords rows={tasks} />
        </section>
      )}
      {!!sync.length && (
        <section>
          <h3>分组同步</h3>
          {sync.map((s) => (
            <div className="taskBar" key={s.pool + s.line}>
              <span>
                {s.name} · {human[s.state] || s.state}
              </span>
              <button onClick={() => groups(s.pool)}>查看分组</button>
            </div>
          ))}
        </section>
      )}
      {!!events.length && <PathHistory events={events} />}
      {!!jobs.length && (
        <section>
          <h3>线路部署</h3>
          {jobs.map((j) => (
            <div key={j.id} className="taskBar">
              <div>
                <strong>{j.plan.input.name}</strong>
                <small>
                  {j.plan.entry_update
                    ? '入口调整 · '
                    : j.plan.sync_of || j.plan.rollout
                      ? '分组同步 · '
                      : ''}
                  {stamp(j.created)}
                </small>
              </div>
              <span className={j.state === 'failed' ? 'danger' : 'caption'}>
                {j.reason === 'archived' ? '已归档' : human[j.state]}
              </span>
              <button onClick={() => inspect(j)}>
                {j.state === 'pending' ? '查看进度' : '查看记录'}
              </button>
            </div>
          ))}
        </section>
      )}
    </div>
  )
  return close ? (
    <Modal title="任务中心" close={close} drawer>
      {body}
    </Modal>
  ) : (
    body
  )
}
