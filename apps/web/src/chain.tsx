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
export function Topology({ stages, navigate }: { stages: Stage[]; navigate?: boolean }) {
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
          <span
            className="chainHost"
            data-role={s.role}
            data-empty={!s.names.length}
            data-warn={s.warn}
            title={s.hint || s.names.join('、')}
          >
            <span>
              {captions[s.role]}
              {s.names.length > 1 ? ' × ' + s.names.length : ''}
              {s.warn ? ' · 异常' : ''}
            </span>
            <strong>{s.names[0] || '待选择'}</strong>
            {navigate && (
              <button
                type="button"
                aria-label={'定位' + captions[s.role]}
                onClick={(e) => {
                  const target = e.currentTarget
                    .closest('form')
                    ?.querySelector<HTMLElement>('[data-stage="' + s.role + '"]')
                  if (!target) return
                  const details = target.querySelector('details')
                  if (details) details.open = true
                  const field =
                    s.role === 'tunnel'
                      ? target.querySelector<HTMLElement>(
                          '[name="relay' + (i > 1 ? '_' + (i - 1) : '') + '"]',
                        )
                      : target
                  field?.scrollIntoView({ block: 'center' })
                  field
                    ?.querySelector<HTMLElement>('select,button,input')
                    ?.focus({ preventScroll: true })
                  if (field?.matches('select')) field.focus({ preventScroll: true })
                }}
              />
            )}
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

export type StartMode = 'direct' | 'chain' | 'install' | 'batch'
export function CreateNode({
  choose,
  install,
}: {
  install: boolean
  choose: (mode: StartMode) => void
}) {
  return (
    <RowActions label="新建节点" width={292}>
      <button aria-label="单个节点" onClick={() => choose('direct')}>
        <Network />
        <span>
          <b>单个节点</b>
          <small>直连或链路，可选中继</small>
        </span>
      </button>
      <button aria-label="批量创建" onClick={() => choose('batch')}>
        <Server />
        <span>
          <b>批量创建</b>
          <small>按落地服务器分别创建节点</small>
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
