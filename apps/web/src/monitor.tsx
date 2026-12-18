import { useEffect, useState } from 'react'
import { Activity, Pause, Play, Network, CheckCircle2, TriangleAlert } from 'lucide-react'
import { Card, Empty, Modal, useApp, useLoad, useTask, bytes } from './ui'
import type {
  Machine,
  MachineSample,
  MachineService,
  ManagedLine,
  NetworkInventory,
  RouteJob,
  RouteReport,
} from './contracts'
import { Diagram } from './routes'
import { roles } from './enrollment'

const states: Record<string, string> = {
  ok: '正常',
  pending: '等待上报',
  offline: '服务心跳超时',
  host_offline: '服务器离线',
  disabled: '停用',
  config: '配置未通过',
  listen: '端口占用或无监听权限',
  probe: '探测失败',
  upstream: '独立出口握手失败',
  identity: '证书无效',
  rollback: '已回退',
  state: '无法保存配置',
  meter: '流量记录异常',
  dns: '域名解析失败',
  timeout: '握手超时',
  unreachable: '入口无法连接',
  certificate: '落地证书未通过',
  address: '未解析到公网地址',
  needs_review: '版本不一致',
}
export const stateLabel = (name: string) => states[name] || '等待检查'
export const stamp = (sec: number) =>
  sec ? new Date(sec * 1000).toLocaleString('zh-CN', { hour12: false }) : '暂无'
function useRefresh(enabled: boolean) {
  const { reload } = useApp()
  useEffect(() => {
    if (!enabled) return
    const update = () => {
      if (!document.hidden) reload()
    }
    const timer = setInterval(update, 10000)
    document.addEventListener('visibilitychange', update)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', update)
    }
  }, [enabled, reload])
}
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
export function Monitoring() {
  const machines = useLoad<Machine[]>('/v1/admin/machines')
  const jobs = useLoad<RouteJob[]>('/v1/admin/routes')
  const net = useLoad<NetworkInventory>('/v1/admin/network')
  const [live, toggle] = useState(true)
  const [id, choose] = useState('')
  const [query, search] = useState('')
  const [badOnly, filter] = useState(false)
  const [history, inspect] = useState('')
  useRefresh(live)
  if (!machines.data || !net.data || !jobs.data) return machines.message || jobs.message || net.message
  const hosts = machines.data.filter((m) => !m.legacy && !m.pending_until)
  const servers = new Map(hosts.map((m) => [m.id, m]))
  const services = new Map(hosts.flatMap((m) => m.services.map((s) => [s.id, s] as const)))
  const status = (host: string, agent: string) => {
    const m = servers.get(host),
      s = services.get(agent)
    if (!m || !m.online) return 'host_offline'
    if (!m.enabled || (s && !s.enabled)) return 'disabled'
    return s?.healthy ? 'ok' : s?.reason || 'pending'
  }
  const active = jobs.data.filter((j) => j.state === 'active')
  const lines = new Map(net.data.lines.map((l) => [l.id, l]))
  const weak = (j: RouteJob) =>
    !lines.get(j.plan.line)?.available || j.plan.nodes.some((n) => status(n.machine, n.id) !== 'ok')
  const shown = active.filter(
    (j) =>
      (!badOnly || weak(j)) &&
      (!id || j.plan.nodes.some((n) => n.machine === id)) &&
      [lines.get(j.plan.line)?.name, ...j.plan.nodes.map((n) => n.name + ' ' + n.address)]
        .join(' ')
        .toLowerCase()
        .includes(query.toLowerCase().trim()),
  )
  const stale = machines.message || jobs.message || net.message
  return (
    <div className="stack liveView">
      {stale && <div role="alert">刷新失败，以下为上次数据。{stale}</div>}
      <Card
        title="运行监控"
        extra={
          <button onClick={() => toggle(!live)}>
            {live ? <Pause /> : <Play />}
            {live ? '暂停刷新' : '继续刷新'}
          </button>
        }
      >
        <div className="summaryStrip">
          {[
            ['在线服务器', hosts.filter((h) => h.enabled && h.online).length + ' / ' + hosts.length],
            [
              '可用线路',
              active.filter((j) => lines.get(j.plan.line)?.available).length + ' / ' + active.length,
            ],
            ['需关注', active.filter(weak).length],
            [
              '已授权连接',
              hosts
                .filter((m) => m.enabled && m.online)
                .flatMap((m) => m.services)
                .reduce((n, s) => n + (s.role === 'exit' && s.healthy ? s.stats?.active || 0 : 0), 0),
            ],
          ].map(([text, value]) => (
            <div key={text}>
              <small>{text}</small>
              <strong>{value}</strong>
            </div>
          ))}
        </div>
        <small>
          {live ? '每 10 秒刷新，离开页面自动暂停。' : '已暂停刷新。'} 仅统计托管服务器与生效线路。
        </small>
      </Card>
      <Card title="线路拓扑">
        <div className="machineSearch">
          <input
            type="search"
            aria-label="搜索拓扑"
            placeholder="线路、服务器或地址"
            value={query}
            onChange={(e) => search(e.target.value)}
          />
          <select aria-label="经过服务器" value={id} onChange={(e) => choose(e.target.value)}>
            <option value="">全部服务器</option>
            {hosts.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </select>
        </div>
        <label className="check machineCount">
          <input type="checkbox" checked={badOnly} onChange={(e) => filter(e.target.checked)} />
          只看异常
        </label>
        {!shown.length && <Empty>{active.length ? '没有符合条件的线路' : '暂无已部署的托管线路'}</Empty>}
        {shown.map((j) => (
          <Topology
            key={j.id}
            job={j}
            line={lines.get(j.plan.line)}
            services={services}
            status={status}
            degraded={weak(j)}
          />
        ))}
      </Card>
      <Card title="服务器负载">
        {!hosts.length && <Empty>还没有已接入的服务器。</Empty>}
        {hosts.map((m) => (
          <div key={m.id} className="machineRow">
            <div>
              <strong>
                <Activity />
                {m.name}
              </strong>
              <small>
                {!m.enabled ? '停用' : m.online ? '在线' : '离线'} · {m.info.build || '等待上报'}
              </small>
            </div>
            <div>
              CPU {m.info.cpu}%
              <small>
                内存 {m.info.ram}% · 磁盘 {m.info.disk}%
              </small>
            </div>
            <div>
              收 {bytes(m.info.rx)}/s
              <small>
                发 {bytes(m.info.tx)}/s · TCP {m.info.connections}
              </small>
            </div>
            <button onClick={() => inspect(m.id)}>资源趋势</button>
          </div>
        ))}
      </Card>
      {history && servers.has(history) && (
        <History machine={servers.get(history)!} close={() => inspect('')} />
      )}
    </div>
  )
}
function Topology({
  job,
  line,
  services,
  status,
  degraded,
}: {
  job: RouteJob
  line?: ManagedLine
  services: Map<string, MachineService>
  status: (machine: string, id: string) => string
  degraded: boolean
}) {
  const { api } = useApp()
  const { busy, run } = useTask()
  const [report, save] = useState<RouteReport>()
  return (
    <article className="operatorRow" aria-label={line?.name}>
      <div className="routeHead">
        <strong>{line?.name || job.plan.input.name}</strong>
        <span className={degraded ? 'routeState warn' : 'routeState'}>
          {degraded ? <TriangleAlert /> : <CheckCircle2 />}
          {!line?.enabled ? '已停用' : !line.available ? '不可用' : degraded ? '部分故障' : '正常'}
        </span>
        <button
          className="routeCheck"
          disabled={busy || !line?.enabled}
          onClick={() =>
            run(async () => {
              save(undefined)
              save(await api.request<RouteReport>('/v1/admin/routes/' + job.id + '/diagnose', {}))
            })
          }
        >
          <Network />
          {busy ? '正在诊断' : '诊断线路'}
        </button>
      </div>
      <Diagram
        plan={job.plan}
        badge={(n) => {
          const s = services.get(n.id),
            code = status(n.machine, n.id)
          return (
            <span className={code === 'ok' ? 'routeState' : 'routeState warn'}>
              {stateLabel(code)}
              {code === 'ok' && s?.stats?.probe_ms ? ' · ' + s.stats.probe_ms + ' ms' : ''}
            </span>
          )
        }}
      />
      {report && (
        <div className="probeResult" role="status">
          <strong>诊断结果 · {stamp(report.at)}</strong>
          {report.entrances.map((r) => (
            <div key={r.id}>
              面板 → {job.plan.nodes.find((n) => n.id === r.id)?.name} · QUIC {stateLabel(r.state)} ·{' '}
              {r.ms} ms
            </div>
          ))}
          {report.hops.map((h) => (
            <div key={h.agent}>
              {roles[h.role]} · {job.plan.nodes.find((n) => n.id === h.agent)?.name} ·{' '}
              {stateLabel(h.state)} · {stamp(h.seen)}
            </div>
          ))}
          <small>
            {report.available ? '控制台当前可下发线路。' : '线路目前无法下发。'}{' '}
            面板验证入口和落地证书，各段状态来自最近一次自检。用户侧网络和目标网站需通过客户端另行确认。
          </small>
        </div>
      )}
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
    </article>
  )
}
function History({ machine, close }: { machine: Machine; close: () => void }) {
  const samples = useLoad<MachineSample[]>('/v1/admin/machines/' + machine.id + '/samples')
  const [metric, change] = useState<'cpu' | 'ram' | 'disk' | 'rx' | 'tx' | 'tcp'>('cpu')
  const points = samples.data || []
  const percent = ['ram', 'cpu', 'disk'].includes(metric)
  const format = (n: number) => (percent ? n + '%' : metric === 'tcp' ? String(n) : bytes(n) + '/s')
  const peak = Math.max(0, ...points.map((x) => x[metric]))
  const scale = percent ? 100 : Math.max(peak, 1)
  const latest = points.at(-1)
  const last = latest?.at || 0
  const coords = points.map((p) => ({
    x: 8 + 384 * (1 - (last - p.at) / (119 * 60)),
    y: 114 - (106 * p[metric]) / scale,
  }))
  return (
    <Modal title={machine.name + ' · 资源趋势'} close={close}>
      <div className="stack">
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
          (!latest ? (
            <Empty>暂无最近两小时的采样。</Empty>
          ) : (
            <>
              <strong>
                最近 {format(latest[metric])} · 峰值 {format(peak)}
              </strong>
              <svg
                viewBox="0 0 400 122"
                className="historyGraph"
                aria-label="最近两小时的采样"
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
                    {i > 0 && points[i].at - points[i - 1].at === 60 && (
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
              <small>截至 {stamp(last)} · 每分钟取样一次，最多显示 120 个点，空缺表示未收到采样。</small>
            </>
          ))}
      </div>
    </Modal>
  )
}
