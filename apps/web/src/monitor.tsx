import { useState } from 'react'
import { TriangleAlert } from 'lucide-react'
import { Empty, Modal, useLoad, bytes } from './ui'
import type {
  Machine,
  MachineSample,
  PathWatch,
  EntryTraffic,
  OperationalCounts,
  MachineService,
  RouteJob,
  ManagedLine,
} from './contracts'
import { roles } from './enrollment'
import { stamp } from './route-diagnosis'
export { stateLabel, stamp } from './route-diagnosis'
export function ServiceDetails({ service: s }: { service: MachineService }) {
  if (!s.stats) return null
  const info = [
    s.stats.probe_ms > 0 ? '自检 ' + s.stats.probe_ms + ' ms' : '',
    s.role === 'front'
      ? '活跃映射 ' + s.stats.active
      : s.role === 'exit'
        ? '已授权连接 ' + s.stats.active
        : '',
    s.role === 'front' ? '丢包 ' + s.stats.dropped + ' · 失败 ' + s.stats.failed : '',
  ].filter(Boolean)
  return info.length ? <small>{info.join(' · ')}</small> : null
}
function MonitorSummary({ label, items }: { label: string; items: [string, string | number][] }) {
  return (
    <div className="summaryStrip" role="group" aria-label={label}>
      {items.map(([text, value]) => (
        <div key={text}>
          <small>{text}</small>
          <strong>{value}</strong>
        </div>
      ))}
    </div>
  )
}

export function liveIndex(machines: Machine[], watches: PathWatch[] = []) {
  const hosts = machines.filter((m) => !m.legacy && !m.pending_until)
  const servers = new Map(hosts.map((m) => [m.id, m]))
  const services = new Map(hosts.flatMap((m) => m.services.map((s) => [s.id, s] as const)))
  const status = (host: string, id: string) => {
    const m = servers.get(host),
      s = services.get(id)
    if (!m || !m.online) return 'host_offline'
    if (!m.enabled || (s && !s.enabled)) return 'disabled'
    return s?.healthy ? 'ok' : s?.reason || 'pending'
  }
  const byJob = new Map(watches.map((w) => [w.job, w]))
  const degraded = (j: RouteJob) =>
    !!byJob.get(j.id)?.failures ||
    j.plan.nodes.some((n) => status(n.machine, n.id) !== 'ok') ||
    !!j.plan.alternates?.some((a) => a.nodes.some((n) => status(n.machine, n.id) !== 'ok'))
  return { hosts, services, status, degraded, byJob }
}
export function NetworkSummary({
  machines,
  jobs,
  lines,
  watches,
}: {
  machines: Machine[]
  jobs: RouteJob[]
  lines: ManagedLine[]
  watches?: PathWatch[]
}) {
  const counts = useLoad<OperationalCounts>('/v1/admin/operational-counts')
  const usage = counts.data
  const { hosts, degraded } = liveIndex(machines, watches)
  const enabledHosts = hosts.filter((m) => m.enabled)
  const online = enabledHosts.filter((m) => m.online)
  const inventory = new Map(lines.map((l) => [l.id, l]))
  const enabled = jobs.filter((j) => j.state === 'active' && inventory.get(j.plan.line)?.enabled)
  const weak = (j: RouteJob) => !inventory.get(j.plan.line)?.available || degraded(j)
  return (
    <div className="liveView">
      <MonitorSummary
        label="托管服务器与线路"
        items={[
          ['在线托管服务器', online.length + ' / ' + enabledHosts.length],
          [
            '可用托管线路',
            enabled.filter((j) => inventory.get(j.plan.line)?.available).length + ' / ' + enabled.length,
          ],
          ['需关注线路', enabled.filter(weak).length],
          [
            '已授权连接',
            online
              .flatMap((m) => m.services)
              .reduce((n, s) => n + (s.role === 'exit' && s.healthy ? s.stats?.active || 0 : 0), 0),
          ],
        ]}
      />
      {usage ? (
        <MonitorSummary
          label="全平台会话与流量"
          items={[
            ['有效设备会话', usage.active_sessions],
            ['有效线路授权', usage.active_grants],
            ['24 小时传输', bytes(usage.traffic)],
            ['24 小时计费', bytes(usage.metered)],
          ]}
        />
      ) : (
        counts.message
      )}
      {usage && usage.unhealthy > 0 && (
        <small className="routeState warn">
          <TriangleAlert />
          全平台 {usage.hosts} 台服务器中有 {usage.unhealthy} 台需检查
          {machines.some((m) => m.legacy) && '（含原单实例）'}
        </small>
      )}
      <small>会话、授权与近 24 小时流量按全平台统计。</small>
    </div>
  )
}

// New agents report sessions per logical line. Earlier agents cannot
// share a landing and their one-line counters remain valid.
export function lineStats(service: MachineService | undefined, line: string) {
  const stats = service?.stats
  if (!stats?.shared_landing) return stats
  const sessions = stats.sessions?.filter((s) => s.line === line)
  return sessions
    ? { ...stats, sessions, active: sessions.reduce((sum, s) => sum + s.active, 0) }
    : undefined
}

export function RouteMetrics({
  job,
  live,
  traffic,
}: {
  job: RouteJob
  live: ReturnType<typeof liveIndex>
  traffic?: EntryTraffic[]
}) {
  const n = job.plan.nodes.find((x) => x.role === 'exit')
  const stats =
    n && live.status(n.machine, n.id) === 'ok'
      ? lineStats(live.services.get(n.id), job.plan.line)
      : undefined
  const active = stats?.sessions?.filter((s) => s.rtt_ms && s.active) || []
  const count = active.reduce((a, s) => a + s.active, 0)
  const rtt = count ? Math.round(active.reduce((a, s) => a + s.active * s.rtt_ms, 0) / count) : undefined
  return (
    <div className="lineMetrics">
      <small>连接 {stats?.active ?? '—'}</small>
      <small>平均往返 {rtt ? rtt + ' ms' : '—'}</small>
      <small>24 小时传输 {traffic ? bytes(traffic.reduce((a, t) => a + t.up + t.down, 0)) : '—'}</small>
    </div>
  )
}

export function ServiceVersions({
  job,
  services,
}: {
  job: RouteJob
  services: Map<string, MachineService>
}) {
  return (
    <details className="hopInfo">
      <summary>查看各段连接和版本</summary>
      {job.plan.nodes.map((n) => {
        const s = services.get(n.id)
        return (
          <div key={n.id} className="machineSlot">
            <strong>
              {roles[n.role]} · {n.name}
            </strong>
            {s && (
              <>
                <small>
                  已应用 {s.applied} / 目标 {s.desired} · {stamp(s.seen)}
                </small>
                <ServiceDetails service={s} />
              </>
            )}
          </div>
        )
      })}
    </details>
  )
}
export function EntranceMetrics({
  plan,
  services,
  traffic,
  status,
}: {
  plan: RouteJob['plan']
  services: Map<string, MachineService>
  traffic?: EntryTraffic[]
  status: (machine: string, id: string) => string
}) {
  const exit = plan.nodes.find((n) => n.role === 'exit')
  if (!exit) return null
  const entries = plan.input.mode === 'direct' ? [exit] : plan.nodes.filter((n) => n.role === 'front')
  const node = services.get(exit.id)
  const fresh = status(exit.machine, exit.id) === 'ok' && node?.healthy
  const sessions = fresh ? lineStats(node, plan.line)?.sessions : undefined
  const byHost = new Map(traffic?.map((t) => [t.machine, t]))
  const unlabelled = sessions?.find((s) => !s.id)
  const other = traffic?.filter((t) => t.machine && !entries.some((n) => n.machine === t.machine))
  const standbys = new Map(
    plan.alternates?.flatMap((p) =>
      p.nodes.filter((n) => n.role === 'exit').map((n) => [n.machine, n.name] as const),
    ),
  )
  const previous = other?.filter((t) => !standbys.has(t.machine))
  const rows = entries.map((n) => ({ id: n.id, name: n.name, totals: byHost.get(n.machine) }))
  if (unlabelled || byHost.has('')) rows.push({ id: '', name: '未标记入口', totals: byHost.get('') })
  return (
    <section className="entryMetrics" aria-label="入口实况">
      <div className="entryCaption">
        <strong>入口实况</strong>
        <small>
          {sessions
            ? '落地采样 · ' + stamp(node!.seen)
            : fresh
              ? '落地暂未上报入口数据'
              : '等待落地恢复上报'}
        </small>
      </div>
      <div className="entryGrid entryLabels" aria-hidden="true">
        <span>入口</span>
        <span>连接数</span>
        <span>往返延迟</span>
        <span>24 小时上行</span>
        <span>24 小时下行</span>
      </div>
      {rows.map((r) => {
        const s = sessions?.find((x) => x.id === r.id)
        return (
          <div key={r.id} className="entryGrid entryValues">
            <strong>{r.name}</strong>
            <span>
              <small>连接数</small>
              {sessions ? s?.active || 0 : '—'}
            </span>
            <span>
              <small>往返延迟</small>
              {s?.rtt_ms ? s.rtt_ms + ' ms' : '—'}
            </span>
            <span>
              <small>24 小时上行</small>
              {traffic ? bytes(r.totals?.up || 0) : '—'}
            </span>
            <span>
              <small>24 小时下行</small>
              {traffic ? bytes(r.totals?.down || 0) : '—'}
            </span>
          </div>
        )
      })}
      {other
        ?.filter((t) => standbys.has(t.machine))
        .map((t) => (
          <small key={t.machine}>
            备用落地 {standbys.get(t.machine)} · 近 24 小时上行 {bytes(t.up)}，下行 {bytes(t.down)}
          </small>
        ))}
      {previous && previous.length > 0 && (
        <small>
          已移除入口在近 24 小时内还有 {bytes(previous.reduce((v, r) => v + r.up + r.down, 0))} 流量。
        </small>
      )}
      <small>连接数按已授权的 QUIC 会话统计。延迟为活跃连接的平均往返时间，流量未乘计费倍率。</small>
    </section>
  )
}
export function History({ machine, close }: { machine: Machine; close: () => void }) {
  const [span, range] = useState('2h')
  const windows: Record<string, [string, number, number]> = {
    '1h': ['近一小时', 60, 1],
    '2h': ['最近两小时', 120, 1],
    '24h': ['近 24 小时', 1440, 10],
    '7d': ['近 7 天', 10080, 60],
    '30d': ['近 30 天', 43200, 240],
  }
  const [label, minutes, step] = windows[span]
  const samples = useLoad<MachineSample[]>(
    '/v1/admin/machines/' + machine.id + '/samples' + (span === '2h' ? '' : '/' + span),
  )
  const [metric, change] = useState<'cpu' | 'ram' | 'disk' | 'rx' | 'tx' | 'tcp'>('cpu')
  const points = samples.loading ? [] : samples.data || []
  const percent = ['ram', 'cpu', 'disk'].includes(metric)
  const format = (n: number) => (percent ? n + '%' : metric === 'tcp' ? String(n) : bytes(n) + '/s')
  const peak = Math.max(0, ...points.map((x) => x[metric]))
  const scale = percent ? 100 : Math.max(peak, 1)
  const latest = points.at(-1)
  const last = latest?.at || 0
  const coords = points.map((p) => ({
    x: 8 + 384 * (1 - (last - p.at) / ((minutes - 1) * 60)),
    y: 114 - (106 * p[metric]) / scale,
  }))
  return (
    <Modal title={machine.name + ' · 资源趋势'} close={close}>
      <div className="stack">
        <label>
          时间范围
          <select value={span} onChange={(e) => range(e.target.value)}>
            {Object.entries(windows).map(([id, v]) => (
              <option key={id} value={id}>
                {v[0]}
              </option>
            ))}
          </select>
        </label>
        <label>
          指标
          <select value={metric} onChange={(e) => change(e.target.value as typeof metric)}>
            {Object.entries({
              cpu: 'CPU',
              ram: '内存',
              disk: '磁盘',
              rx: '接收速率',
              tx: '发送速率',
              tcp: 'TCP 连接',
            }).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
        </label>
        {samples.message ||
          (samples.loading ? (
            <small>正在加载采样…</small>
          ) : !latest ? (
            <Empty>暂无该时间段的采样。</Empty>
          ) : (
            <>
              <strong>
                {step === 1 ? '最近' : '最近一段峰值'} {format(latest[metric])} · 峰值 {format(peak)}
              </strong>
              <svg
                viewBox="0 0 400 122"
                className="historyGraph"
                aria-label={label + '的采样'}
                role="img"
              >
                {[8, 61, 114].map((y) => (
                  <line
                    key={y}
                    x1="8"
                    x2="392"
                    y1={y}
                    y2={y}
                    stroke="var(--border)"
                    strokeDasharray="4 4"
                  />
                ))}
                {coords.map((p, i) => (
                  <g key={points[i].at}>
                    {i > 0 && points[i].at - points[i - 1].at === step * 60 && (
                      <line
                        x1={coords[i - 1].x}
                        y1={coords[i - 1].y}
                        x2={p.x}
                        y2={p.y}
                        stroke="currentColor"
                        strokeWidth="2"
                      />
                    )}
                    <circle cx={p.x} cy={p.y} fill="currentColor" r={i === coords.length - 1 ? 4 : 1.8}>
                      <title>{stamp(points[i].at) + ' · ' + format(points[i][metric])}</title>
                    </circle>
                  </g>
                ))}
              </svg>
              <small>
                截至 {stamp(last)} · {step === 1 ? '每分钟取样一次' : '每 ' + step + ' 分钟显示峰值'}
                ，空缺表示未收到采样。
              </small>
            </>
          ))}
      </div>
    </Modal>
  )
}
