import type { ManagedLine } from './contracts'

type Target = { line_id: string; rate_bp: number }
export type Mapping = {
  group_id: number
  old_nodes: { node_id: number; rate_bp: number }[]
  lines: Target[]
  change_review: string
}
export type Summary = { group_id: number; name: string; assigned: number; eligible: number }
export type Snapshot = { source: string; captured: number; groups: Mapping[] }
export const label = (v: number) => String(v / 10000) + '×'
const identifier = (v: unknown): v is string =>
  typeof v === 'string' && /^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$/.test(v)
const integer = (v: number) => Number.isSafeInteger(v) && v > 0
const rate = (v: number) => integer(v) && v >= 100 && v <= 100000
function exact(v: unknown, fields: string) {
  if (!v || typeof v !== 'object' || Array.isArray(v) || Object.keys(v).sort().join(' ') !== fields)
    throw Error('文件格式不符，请导入脱敏的权限组清单')
}
export function parseMapping(text: string): { draft: Snapshot; summary: Summary[] } {
  const obj = JSON.parse(text)
  if (obj?.draft) exact(obj, 'draft summary')
  const draft: Snapshot = obj?.draft ?? obj
  const summary: Summary[] = obj?.draft ? obj.summary : []
  exact(draft, 'captured groups source')
  if (
    !identifier(draft.source) ||
    !integer(draft.captured) ||
    draft.captured > 8640000000000 ||
    !Array.isArray(draft.groups) ||
    !draft.groups.length ||
    !Array.isArray(summary)
  )
    throw Error('快照无效')
  const groups = new Set<number>()
  for (const g of draft.groups) {
    exact(g, 'change_review group_id lines old_nodes')
    if (
      !integer(g.group_id) ||
      groups.has(g.group_id) ||
      !Array.isArray(g.old_nodes) ||
      !Array.isArray(g.lines) ||
      !(g.change_review === '' || identifier(g.change_review))
    )
      throw Error('权限组无效')
    groups.add(g.group_id)
    const nodes = new Set<number>(),
      selected = new Set<string>()
    for (const n of g.old_nodes) {
      exact(n, 'node_id rate_bp')
      if (!integer(n.node_id) || nodes.has(n.node_id) || !rate(n.rate_bp)) throw Error('旧节点无效')
      nodes.add(n.node_id)
    }
    for (const l of g.lines) {
      exact(l, 'line_id rate_bp')
      if (!identifier(l.line_id) || selected.has(l.line_id) || !rate(l.rate_bp))
        throw Error('目标线路无效')
      selected.add(l.line_id)
    }
  }
  const ids = new Set<number>()
  for (const s of summary) {
    exact(s, 'assigned eligible group_id name')
    if (
      !groups.has(s.group_id) ||
      ids.has(s.group_id) ||
      typeof s.name !== 'string' ||
      !Number.isSafeInteger(s.assigned) ||
      !Number.isSafeInteger(s.eligible) ||
      s.eligible < 0 ||
      s.assigned < s.eligible
    )
      throw Error('人数摘要无效')
    ids.add(s.group_id)
  }
  if (obj?.draft && ids.size !== groups.size) throw Error('权限组摘要不完整')
  return { draft, summary }
}
export const selectable = (l: ManagedLine) =>
  l.enabled && l.available && rate(l.rate_bp) && identifier(l.id)
function rates(entries: { rate_bp: number }[]) {
  return entries
    .map((x) => x.rate_bp)
    .sort((a, b) => a - b)
    .join(',')
}
export const different = (g: Mapping) => rates(g.old_nodes) !== rates(g.lines)
export function issue(g: Mapping, inventory: Map<string, ManagedLine>) {
  if (!g.lines.length) return '待选择'
  for (const s of g.lines) {
    const l = inventory.get(s.line_id)
    if (!l || !selectable(l)) return '线路不可用'
    if (l.rate_bp !== s.rate_bp) return '倍率已变，请重新选择'
  }
  if (different(g) && !identifier(g.change_review)) return '待复核'
  if (g.change_review && !identifier(g.change_review)) return '复核编号无效'
  return ''
}
