import { escape as e } from './ui.js'
import { dnsFullName } from './dns.js'

export function references(impact) {
  const items = (impact.links || []).map(
    (row) =>
      '<li><strong>' +
      e(row.name) +
      '</strong> · ' +
      e(row.usage) +
      (row.enabled ? '' : ' · 未启用') +
      '<small>' +
      e(row.domain) +
      '</small></li>',
  )
  for (const name of new Set(impact.certificates || []))
    items.push('<li>证书监控 · ' + e(name) + '</li>')
  return (
    '<section class="resource-summary"><strong>面板关联 · ' +
    items.length +
    ' 处</strong>' +
    (items.length ? '<ul>' + items.join('') + '</ul>' : '<p>未找到同名引用</p>') +
    '<small>按可见配置中的完整域名或 IP 匹配。泛域名、别名链和外部使用情况需另行核对。</small></section>'
  )
}

export function recordName(record, root) {
  return record.RR != null ? dnsFullName(record.RR, root) : record.name
}

function describeRecord(record, root) {
  if (!record) return '—'
  const cf = record.RR == null
  const ttl = cf ? record.ttl : record.TTL
  const mode = cf ? (record.proxied ? ' · 已开启代理' : ' · 仅 DNS') : ''
  const priority = record.Priority ?? record.priority
  const type = cf ? record.type : record.Type
  const value = cf ? (record.content ?? JSON.stringify(record.data || {})) : record.Value
  return (
    '<strong>' +
    e(recordName(record, root)) +
    '</strong> · ' +
    e(type) +
    '<code>' +
    e(value) +
    '</code>' +
    '<small>TTL ' +
    (cf && ttl === 1 ? '自动' : e(ttl) + ' 秒') +
    mode +
    (['MX', 'SRV'].includes(type) && priority != null ? ' · 优先级 ' + e(priority) : '') +
    '</small>'
  )
}

export function recordSummary(impact, old, next, root, extra) {
  return (
    '<section class="resource-summary dns-impact" tabindex="-1" role="status">' +
    (old ? '<div><small>当前记录</small>' + describeRecord(old, root) + '</div>' : '') +
    (next
      ? '<div><small>' +
        (old ? '变更后' : '新增记录') +
        '</small>' +
        describeRecord(next, root) +
        '</div>'
      : '<p>将删除这条记录</p>') +
    (extra && Object.keys(extra).length
      ? '<details><summary>附加参数</summary><code>' + e(JSON.stringify(extra)) + '</code></details>'
      : '') +
    (next?.proxied
      ? '<p class="notice warn">已开启 Cloudflare 代理。用于节点入口时，请先核实目标端口和传输协议是否受支持。</p>'
      : '') +
    '</section>' +
    references(impact)
  )
}

export function receiptView(c) {
  const a = c.dnsReceipt
  if (!a || a.account !== c.account || a.domain !== c.domain || a.zone !== c.zone) return ''
  return (
    '<div role="status" class="notice ' +
    (a.ok ? '' : 'warn') +
    '">' +
    '上次提交 · ' +
    e(new Date(a.when).toLocaleTimeString('zh-CN')) +
    ' · ' +
    e(a.name) +
    ' · ' +
    (a.ok
      ? '厂商回读一致。公网解析仍受缓存和 TTL 影响。'
      : '厂商已受理，回读待核实。请在云端核对记录，避免重复提交。') +
    '</div>'
  )
}

export function recordFilter(count) {
  if (!count) return ''
  return (
    '<div class="dns-filter"><input type="search" aria-label="筛选本页" placeholder="筛选本页的域名、记录值或类型"><output aria-live="polite">本页 ' +
    count +
    ' 条</output></div>'
  )
}

export function filterRows(input) {
  const panel = input.closest('.panel')
  const rows = panel.querySelectorAll('tbody tr')
  const text = input.value.trim().toLowerCase()
  let shown = 0
  for (const row of rows) {
    const visible = Array.from(row.cells)
      .slice(0, -1)
      .some((cell) => cell.textContent.toLowerCase().includes(text))
    row.hidden = !visible
    if (visible) shown++
  }
  panel.querySelector('output').textContent = text
    ? '本页匹配 ' + shown + ' / ' + rows.length + ' 条'
    : '本页 ' + rows.length + ' 条'
}
