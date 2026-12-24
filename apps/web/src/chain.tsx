import { ArrowRight, Network, Server, Terminal } from 'lucide-react'
import { RowActions } from './list-tools'
import type { RoutePlan, RouteNode } from './contracts'
import './chain.css'

type Stage = {
  role: 'front' | 'tunnel' | 'exit' | 'outlet'
  names: string[]
  note?: string
  link?: string
  hint?: string
  warn?: boolean
}
const captions = { front: '入口', tunnel: '中继', exit: '落地', outlet: '出口' }
export function Topology({ stages }: { stages: Stage[] }) {
  return (
    <span className="chainGraph" aria-label="链路拓扑">
      {stages.map((s, i) => (
        <span className="chainSegment" key={i}>
          {i > 0 && (
            <span className="chainLink">
              {s.link}
              <ArrowRight size={14} />
            </span>
          )}
          <span className="chainHost" data-role={s.role} title={s.hint || s.names.join('、')}>
            <span>
              {captions[s.role]}
              {s.names.length > 1 ? ' × ' + s.names.length : ''}
              {s.warn ? ' · 异常' : ''}
            </span>
            <strong>{s.names[0] || '待选择'}</strong>
            {s.note && <span>{s.note}</span>}
          </span>
        </span>
      ))}
    </span>
  )
}
export function ChainSummary({
  plan,
  status,
}: {
  plan: RoutePlan
  status?: (machine: string, id: string) => string
}) {
  const stages: Stage[] = []
  function add(role: Stage['role'], nodes: RouteNode[], link: string) {
    if (!nodes.length) return
    const ports = [...new Set(nodes.map((n) => n.port))]
    const names = [...new Map(nodes.map((n) => [n.machine, n.name])).values()]
    stages.push({
      role,
      names,
      link,
      note: ports.length === 1 ? ':' + ports[0] : ports.length + ' 个端口',
      hint: nodes.map((n) => n.name + ' · ' + n.address).join('\n'),
      warn: !!status && nodes.some((n) => status(n.machine, n.id) !== 'ok'),
    })
  }
  const nodes = (role: string) => plan.nodes.filter((n) => n.role === role)
  add('front', nodes('front'), '')
  const tunnels = nodes('tunnel')
  const first = tunnels[0]?.branch
  tunnels
    .filter((n) => n.branch === first)
    .forEach((n) =>
      add(
        'tunnel',
        tunnels.filter((x) => x.machine === n.machine),
        'TLS',
      ),
    )
  add('exit', nodes('exit'), '直转')
  add('outlet', nodes('outlet'), plan.policy ? '分流' : '出口')
  return <Topology stages={stages} />
}

export type StartMode = 'direct' | 'chain' | 'install'
export function CreateNode({
  choose,
  install,
}: {
  install: boolean
  choose: (mode: StartMode) => void
}) {
  return (
    <RowActions label="新建节点" width={292}>
      <button aria-label="链路节点" onClick={() => choose('chain')}>
        <Network />
        <span>
          <b>链路节点</b>
          <small>多入口 → 可选中继 → 落地</small>
        </span>
      </button>
      <button aria-label="直连节点" onClick={() => choose('direct')}>
        <Server />
        <span>
          <b>直连节点</b>
          <small>客户端直连已接入的落地服务器</small>
        </span>
      </button>
      {install && (
        <button aria-label="手动接入" onClick={() => choose('install')}>
          <Terminal />
          <span>
            <b>手动接入</b>
            <small>填写新服务器地址并生成安装命令</small>
          </span>
        </button>
      )}
    </RowActions>
  )
}
