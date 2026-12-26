import { useState, type ReactNode } from 'react'
import { ChevronDown, ChevronRight, Folder, FolderOpen } from 'lucide-react'
import type { RouteJob, LineGroup, GroupChange } from './contracts'
import { AdminTable } from './admin-table'
import './node-directory.css'

export function pendingGroups(groups: LineGroup[]): GroupChange[] {
  return groups.flatMap((g) => {
    const withdraw = !g.client_name || !g.lines.length
    if (g.published?.version === g.version || (withdraw && !g.published)) return []
    return [{ id: g.id, version: g.version, withdraw }]
  })
}

export function groupState(g: LineGroup) {
  if (g.published?.version === g.version) return '已发布'
  if (g.published && (!g.client_name || !g.lines.length)) return '待撤下'
  return g.published || (g.client_name && g.lines.length) ? '待发布' : '仅后台'
}

// The same precedence as Network.DisplayGroups. Do not change legacy
// secondary memberships just to deduplicate the visible table.
export function mainGroups(groups: LineGroup[]) {
  const owners = new Map<string, LineGroup>()
  for (const group of groups) for (const id of group.lines) if (!owners.has(id)) owners.set(id, group)
  for (const group of groups) for (const id of group.primary || []) owners.set(id, group)
  return owners
}

export function pendingFolder(job: RouteJob, groups: LineGroup[]) {
  return job.state === 'pending' && groups.some((g) => g.id === job.plan.input.folder)
    ? job.plan.input.folder
    : ''
}
export function NodeDirectory({
  groups,
  filter,
  jobs,
  columns,
  usable,
  edit,
}: {
  groups: LineGroup[]
  filter: string
  jobs: RouteJob[]
  columns: [string, (job: RouteJob) => ReactNode][]
  usable: (job: RouteJob) => boolean
  edit: (group: LineGroup) => void
}) {
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set())
  const owners = mainGroups(groups)
  const sections = new Map<string, RouteJob[]>()
  for (const job of jobs) {
    // A filtered secondary group should include all its associated members.
    const key = filter || owners.get(job.plan.line)?.id || pendingFolder(job, groups) || '-'
    if (!sections.has(key)) sections.set(key, [])
    sections.get(key)!.push(job)
  }
  return (
    <div className="nodeDirectory">
      {[...groups, undefined].map((g) => {
        const key = g?.id || '-'
        const rows = sections.get(key)
        if (!rows?.length) return null
        const label = g?.name || '未分组'
        const rank = new Map(g?.lines.map((id, i) => [id, i]))
        if (g) rows.sort((a, b) => (rank.get(a.plan.line) ?? -1) - (rank.get(b.plan.line) ?? -1))
        const unique = new Set(rows.map((j) => j.plan.line))
        const available = new Set(
          rows.filter((j) => j.state === 'active' && usable(j)).map((j) => j.plan.line),
        )
        const open = !collapsed.has(key)
        const state = g && groupState(g)
        return (
          <section key={key} aria-label={label + ' 节点'} className="nodeSection">
            <div className="nodeHeading">
              <button
                type="button"
                className="directoryFold"
                aria-expanded={open}
                aria-label={(open ? '收起' : '展开') + label}
                onClick={() => {
                  const next = new Set(collapsed)
                  if (open) next.add(key)
                  else next.delete(key)
                  setCollapsed(next)
                }}
              >
                {open ? <ChevronDown aria-hidden="true" /> : <ChevronRight aria-hidden="true" />}
                {g?.icon ? (
                  <span className="groupSymbol" aria-hidden="true">
                    {g.icon}
                  </span>
                ) : open ? (
                  <FolderOpen aria-hidden="true" />
                ) : (
                  <Folder aria-hidden="true" />
                )}
                <strong>{label}</strong>
                <span className="directoryCount">
                  {unique.size} 个节点 · {available.size} 可用
                </span>
              </button>
              {g && (
                <div className="directoryEdit">
                  {state !== '已发布' && (
                    <span className={'recordBadge ' + (state === '仅后台' ? '' : 'warn')}>{state}</span>
                  )}
                  <button className="itemName" aria-label={'编辑分组 ' + g.name} onClick={() => edit(g)}>
                    编辑分组
                  </button>
                </div>
              )}
            </div>
            {open && <AdminTable label="节点列表" items={rows} rowKey={(j) => j.id} columns={columns} />}
          </section>
        )
      })}
    </div>
  )
}
