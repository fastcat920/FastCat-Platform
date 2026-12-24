import type { Machine } from './contracts'

type Pool = { id: string; name: string; members: { machine: string }[] }

export function statusGroups(items: Machine[], pools: Pool[], visible: Machine[], selected: string) {
  const shown = new Set(visible.map((m) => m.id))
  const groups = [...pools, { id: '-', name: '未分组', members: [] }].map(({ id, name }) => ({
    id,
    name,
    rows: [] as Machine[],
    total: 0,
    online: 0,
    samples: 0,
    tx: 0,
    rx: 0,
  }))
  const byId = new Map(groups.map((g) => [g.id, g]))
  const memberships = new Map<string, Set<string>>()
  for (const pool of pools) {
    for (const { machine } of pool.members) {
      if (!memberships.has(machine)) memberships.set(machine, new Set())
      memberships.get(machine)!.add(pool.id)
    }
  }
  for (const m of items) {
    const ids = memberships.get(m.id) ?? new Set<string>()
    if (m.initial_pool && byId.has(m.initial_pool)) ids.add(m.initial_pool)
    if (!ids.size) ids.add('-')
    for (const id of ids) {
      if (selected && selected !== id) continue
      const g = byId.get(id)!
      g.total++
      if (m.enabled && !m.pending_until && m.online) g.online++
      if (shown.has(m.id)) g.rows.push(m)
      if (m.enabled && !m.pending_until && m.online && m.info.os) {
        g.samples++
        g.tx += m.info.tx
        g.rx += m.info.rx
      }
    }
  }
  return groups.filter((g) => g.rows.length)
}

export function groupSpeed(bytesPerSecond: number, samples: number) {
  return samples ? ((bytesPerSecond * 8) / 1_000_000).toFixed(2) + ' Mbps' : '—'
}
