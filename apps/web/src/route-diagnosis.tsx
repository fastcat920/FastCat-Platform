import { useState } from 'react'
import { createPortal } from 'react-dom'
import { CircleCheck, CircleAlert, MinusCircle, Network } from 'lucide-react'
import type { RouteCheck, RouteJob, RouteReport } from './contracts'
import { roles } from './enrollment'
import { bytes, Modal, useApp, useTask } from './ui'
import './route-diagnosis.css'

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
  timeout: '检测超时',
  unreachable: '无法连接',
  certificate: '证书校验失败',
  address: '未解析到公网地址',
  authorization: '授权未通过',
  transfer: '数据往返失败',
  not_configured: '未配置目标',
  unsupported: '需更新落地 Agent',
  missing: '未上报',
  skipped: '未执行',
  policy: '出口策略拒绝',
  http: '目标响应异常',
  needs_review: '版本不一致',
}
export const stateLabel = (name: string) => states[name] || '等待检查'
export const stamp = (sec: number) =>
  sec ? new Date(sec * 1000).toLocaleString('zh-CN', { hour12: false }) : '暂无'

const kindLabel: Record<string, string> = {
  authorization: '临时设备授权',
  transfer: '端到端数据往返',
  internet: '落地 HTTPS 访问',
  meter: '流量计量回执',
}
const skipped = (state: string) =>
  ['missing', 'not_configured', 'unsupported', 'skipped', 'pending'].includes(state)

function ResultRow({
  name,
  state,
  ms,
  detail,
  quic = false,
}: {
  name: string
  state: string
  ms?: number
  detail?: string
  quic?: boolean
}) {
  const tone = state === 'ok' ? 'pass' : skipped(state) ? 'muted' : 'fail'
  const Icon = tone === 'pass' ? CircleCheck : tone === 'muted' ? MinusCircle : CircleAlert
  return (
    <div className="resultLine" data-tone={tone}>
      <div>
        {name}
        {detail && <small>{detail}</small>}
      </div>
      <span>
        <Icon aria-hidden="true" />
        {quic ? 'QUIC ' : ''}
        {stateLabel(state)}
      </span>
      <span>{ms ? ms + ' ms' : ''}</span>
    </div>
  )
}
function detail(c: RouteCheck, path: RouteJob['plan']['nodes']) {
  if (c.kind === 'internet') {
    if (c.state === 'not_configured') return '未检测公网访问'
    const outlet = path.find((n) => n.role === 'outlet' && c.via === 'exit:' + n.machine)
    const via = c.via === 'direct' ? '落地直出' : outlet ? '独立出口 ' + outlet.name : ''
    return [via, c.target, c.status && 'HTTP ' + c.status].filter(Boolean).join(' · ')
  }
  if (c.kind === 'transfer' && c.up) return '上传 ' + bytes(c.up) + ' · 下载 ' + bytes(c.down || 0)
  if (c.kind === 'meter' && c.state === 'ok')
    return '已核对 ' + bytes((c.up || 0) + (c.down || 0)) + '，不计入套餐'
  if (c.kind === 'authorization' && c.state === 'ok') return '仅本次诊断有效'
}
function guidance(report: RouteReport, node: (id: string) => string) {
  const service = report.hops.find((h) =>
    ['host_offline', 'disabled', 'listen', 'identity', 'config', 'state', 'offline'].includes(h.state),
  )
  if (service)
    return node(service.agent) + ' · ' + stateLabel(service.state) + '。请先在服务器列表中检查该服务。'
  const link = report.links?.find((l) => l.state !== 'ok' && !skipped(l.state))
  if (link)
    return '先检查 ' + node(link.from) + ' → ' + node(link.to) + ' 的监听端口、服务身份和防火墙。'
  if (report.domain && report.domain.state !== 'ok')
    return 'GTM 域名握手失败，请核对解析、入口端口和证书，并对照下方各入口的单独检测结果。'
  const entry = report.entrances.find((e) => e.state !== 'ok')
  if (entry) return node(entry.id) + ' 的公网握手失败。请检查入口域名、UDP 端口、转发路径和落地证书。'
  const checks = [...report.entrances, ...(report.domain ? [report.domain] : [])].flatMap(
    (r) => r.checks || [],
  )
  const error = checks.find((c) => c.state !== 'ok' && !skipped(c.state))
  if (error)
    return (
      {
        authorization: '请核对落地的线路配置、授权公钥和系统时间。',
        transfer: '授权已通过，请检查双向数据传输、丢包和超时。',
        meter: '请检查落地的计量目录、磁盘及回传面板的连接。',
        internet: '请检查出口分流、DNS 和检测目标。单个目标失败不能代表所有站点不可达。',
      } as Record<string, string>
    )[error.kind]
  if (checks.some((c) => c.state === 'unsupported'))
    return '当前落地 Agent 仅支持握手检查，更新后可验证授权、数据和计量。'
  if (checks.some((c) => c.state === 'not_configured'))
    return '尚未配置可用的 HTTPS 检测目标，公网访问未验证。'
  if (checks.some((c) => c.kind === 'internet' && c.state === 'missing'))
    return '未收到落地的 HTTPS 检测结果。请检查落地状态后重新诊断。'
  if (report.links?.some((l) => l.state === 'missing'))
    return '部分分段数据未上报。请确认相关 Agent 已更新并等待下一次自检。'
}
export function CheckReport({
  job,
  report,
  snapshot = false,
}: {
  job: RouteJob
  report: RouteReport
  snapshot?: boolean
}) {
  const variant = job.plan.alternates?.find((a) => a.nodes.some((n) => n.id === report.hops[0]?.agent))
  const path = variant?.nodes || job.plan.nodes
  const nodes = new Map(path.map((n) => [n.id, n]))
  const node = (id: string) => {
    const n = nodes.get(id)
    return n ? roles[n.role] + ' · ' + n.name : '未知服务'
  }
  const hint = guidance(report, node)
  const handshakes = report.entrances.filter((e) => e.state === 'ok')
  const transfers = handshakes.filter((e) =>
    ['authorization', 'transfer', 'meter'].every((kind) =>
      e.checks?.some((c) => c.kind === kind && c.state === 'ok'),
    ),
  )
  const total = report.entrances.length
  const domainOnly = job.plan.input.delivery === 'gtm'
  const nameFailed = report.domain && report.domain.state !== 'ok'
  const insight =
    nameFailed && transfers.length
      ? domainOnly
        ? '可用入口已通过实测，但客户端仅收到域名。请修复解析或改用域名优先、地址备用。'
        : '域名未通过检查。客户端仍可尝试已下发的备用地址。'
      : total > 1 && transfers.length > 0 && transfers.length < total
        ? '部分入口未通过完整检查，请按下方结果排查对应分支。'
        : ''
  return (
    <div className="probeResult routeResults" role="status">
      <strong>
        {snapshot ? '部署检查' : '诊断结果'} · {stamp(report.at)}
        {!!job.plan.alternates?.length && ' · 路径 ' + ((variant?.rank ?? job.plan.rank ?? 0) + 1)}
      </strong>
      {!snapshot && (
        <small>
          {report.standby
            ? '正在检查备用路径，未切换主用路径。'
            : report.available
              ? '控制台当前可下发节点。'
              : '节点目前无法下发。'}
          以下实测结果仅代表本次检查。
        </small>
      )}
      {!!total && (
        <div className="probeTotals" aria-label="入口检查汇总">
          <span>
            入口握手{' '}
            <b>
              {handshakes.length} / {total}
            </b>
          </span>
          <span>
            授权、传输与计量{' '}
            <b>
              {transfers.length} / {total}
            </b>
          </span>
          {report.domain && (
            <span>
              GTM 握手 <b>{stateLabel(report.domain.state)}</b>
            </span>
          )}
        </div>
      )}
      {(hint || insight) && (
        <div className="resultHint">
          {insight} {hint}
        </div>
      )}
      <section>
        <h4>服务与监听</h4>
        {report.hops.map((h) => (
          <ResultRow
            key={h.agent}
            name={node(h.agent)}
            state={h.state}
            detail={nodes.get(h.agent)?.address + ' · ' + stamp(h.seen)}
          />
        ))}
      </section>
      {!!report.links?.length && (
        <section>
          <h4>
            分段连接 <small>来自各服务器最近一次自检</small>
          </h4>
          {report.links.map((l) => (
            <ResultRow
              key={l.from + l.to}
              name={node(l.from) + ' → ' + node(l.to)}
              state={l.state}
              ms={l.ms}
              detail={
                (nodes.get(l.to)?.role === 'exit' ? 'QUIC' : 'TLS') +
                ' · ' +
                nodes.get(l.to)?.address +
                ' · ' +
                stamp(l.seen)
              }
            />
          ))}
        </section>
      )}
      {[...(report.domain ? [report.domain] : []), ...report.entrances].map((e) => (
        <section key={e.id}>
          <h4>
            {e.id === 'gtm'
              ? 'GTM 域名 · '
              : report.entrances.length > 1 || report.domain
                ? node(e.id) + ' · '
                : ''}
            端到端检查
          </h4>
          <ResultRow
            name="落地协议握手"
            detail={
              '经 ' +
              (e.id === 'gtm'
                ? job.plan.input.gtm_domain + ':' + path[0]?.port
                : nodes.get(e.id)?.address) +
              ' · FCP/1'
            }
            ms={e.ms}
            state={e.state}
            quic
          />
          {e.checks?.map((c) => (
            <ResultRow
              key={c.kind}
              name={kindLabel[c.kind]}
              state={c.state}
              ms={c.ms}
              detail={detail(c, path)}
            />
          ))}
        </section>
      ))}
      {!!report.entrances.length && (
        <small>面板使用临时设备验证所选线路。实际用户的网络和套餐权限仍以客户端为准。</small>
      )}
    </div>
  )
}

export function Diagnose({ job, enabled, name }: { job: RouteJob; enabled: boolean; name?: string }) {
  const { api } = useApp()
  const { run, busy } = useTask()
  const [report, save] = useState<RouteReport>()
  const test = (rank?: number) =>
    run(async () =>
      save(await api.request<RouteReport>('/v1/admin/routes/' + job.id + '/diagnose', { rank })),
    )
  const checked = job.plan.alternates?.find((v) => v.nodes.some((n) => n.id === report?.hops[0]?.agent))
  const rank = checked?.rank ?? job.plan.rank ?? 0
  return (
    <>
      <button disabled={!enabled || busy} onClick={() => test()}>
        <Network />
        {busy ? '正在诊断' : '诊断线路'}
      </button>
      {report &&
        createPortal(
          <Modal
            title={(name || job.plan.input.name) + ' · 线路诊断'}
            close={() => save(undefined)}
            locked={busy}
          >
            <div className="stack">
              {!!job.plan.alternates?.length && (
                <label>
                  检查路径
                  <select
                    value={rank}
                    disabled={busy || !enabled}
                    onChange={(e) => test(Number(e.target.value))}
                  >
                    <option value={job.plan.rank ?? 0}>主用路径 {(job.plan.rank ?? 0) + 1}</option>
                    {job.plan.alternates.map((v) => (
                      <option value={v.rank} key={v.rank}>
                        备用路径 {v.rank + 1} · {v.nodes.find((n) => n.role === 'exit')?.name}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {busy && <small>正在验证所选路径，请稍候。</small>}
              <CheckReport job={job} report={report} />
              <button className="primary" disabled={busy || !enabled} onClick={() => test(rank)}>
                {busy ? '正在诊断' : '重新诊断'}
              </button>
            </div>
          </Modal>,
          document.body,
        )}
    </>
  )
}
