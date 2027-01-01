import { useState, useEffect } from 'react'
import { Plus, RefreshCw, ArrowRight } from 'lucide-react'
import { AdminTable } from './admin-table'
import { Card, Modal, Empty, useTask, useLoad, useApp } from './ui'
import { FieldFilter, type Condition, type Fields, matches, yesNo } from './field-filter'
import { usePageState } from './page-state'
import { useSpace } from './workspace'
import { Handle } from './guide-order'
import { LegacyEditor } from './legacy-editor'
import {
  endpoint,
  nodeKind,
  protocols,
  modes,
  draft,
  type Catalog,
  type LegacyRecord,
  type Draft,
} from './legacy-model'
import './legacy-nodes.css'

const when = (sec: number) =>
  sec ? new Date(sec * 1000).toLocaleString('zh-CN', { hour12: false }) : '暂无'
const key = (r: LegacyRecord) => String(r.node.id)
const fields: Fields = {
  name: ['节点名称', 'text'],
  number: ['旧节点 ID', 'number'],
  protocol: ['协议', protocols],
  parent: ['父节点', 'text'],
  address: ['入口', 'text'],
  group: ['权限组', 'text'],
  tags: ['标签', 'text'],
  enabled: ['启用', yesNo],
  visible: ['展示', yesNo],
  linked: ['已配置接入', yesNo],
}
function ServiceStatus({ root, r }: { root?: LegacyRecord; r: LegacyRecord }) {
  if (!r.node.enabled) return <small>已停用</small>
  if (!root || !root.node.enabled) return <span className="lcWarn">父节点停用</span>
  if (!root.linked) return <span className="lcWarn">待配置接入</span>
  if (!root.meter) return <span className="lcWarn">待核验计量</span>
  const fresh =
    Math.floor(Date.now() / 1000) - Math.max(root.last_config, root.last_users) <
    Math.max(180, (root.node.options?.pull_interval || 60) * 3)
  const recent =
    Math.floor(Date.now() / 1000) - root.sampled <
    Math.max(180, (root.node.options?.push_interval || 60) * 3)
  return (
    <details className="lcStatus">
      <summary>
        {fresh ? '已同步' : root.last_users || root.last_config ? '同步超时' : '等待同步'}
        {recent ? ' · 在线 ' + root.online : ''}
      </summary>
      {r.node.parent > 0 && <small>统计来自父节点</small>}
      <small>配置 {when(root.last_config)}</small>
      <small>授权 {when(root.last_users)}</small>
      <small>流量 {when(root.last_push)}</small>
      <small>在线采样 {when(root.sampled)}</small>
    </details>
  )
}
export default function LegacyNodes() {
  const { data, message, loading, refresh } = useLoad<Catalog>(endpoint, 30000, true)
  const { visit, target } = useSpace()
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [source, select] = usePageState('legacySource', target.filter || '')
  const [criteria, filter] = usePageState<Condition[]>('legacyFilters', [])
  const [current, open] = useState<Draft>()
  const [confirm, ask] = useState<{ record: LegacyRecord; action: 'toggle' | 'remove' }>()
  const [jump, unpin] = useState(!!target.id)
  const sources = Array.from(
    new Set([...(data?.sources ?? []), ...(data?.nodes ?? []).map((r) => r.source)]),
  )
  const active = sources.includes(source) ? source : sources[0] || ''
  const rows = (data?.nodes ?? []).filter((r) => r.source === active)
  const byID = new Map(rows.map((r) => [r.node.id, r]))
  const groupNames = new Map(data?.groups.map((g) => [g.id, g.name]))
  const children = new Map<number, number>()
  for (const { node: n } of rows) if (n.parent) children.set(n.parent, (children.get(n.parent) || 0) + 1)
  const root = (r: LegacyRecord) => (r.node.parent ? byID.get(r.node.parent) : r)
  const groups = (r: LegacyRecord) => r.access.map((id) => groupNames.get(id) || id).join('、')
  useEffect(() => {
    if (!data || !jump) return
    const r = data.nodes.find((r) => r.source === target.filter && key(r) === target.id)
    if (r) {
      select(r.source)
      open(draft(r.source, r, 'edit'))
    } else notify('旧版节点已移除，请刷新权限组。', true)
    unpin(false)
  }, [jump, data, target, notify, select])
  if (!data) return message
  const shown = rows.filter((r) =>
    matches(criteria, {
      name: r.node.name,
      number: r.number,
      protocol: r.node.protocol,
      parent: r.node.parent ? root(r)?.node.name || '' : '',
      address: r.node.entries.map((e) => e.host + ':' + (e.ports || e.port)).join(' '),
      group: groups(r),
      tags: r.node.tags?.join(' ') || '',
      enabled: r.node.enabled,
      visible: !r.node.hidden,
      linked: !!root(r)?.linked,
    }),
  )
  const command = (r: LegacyRecord, action: 'remove' | 'toggle') =>
    run(async () => {
      try {
        await api.request(endpoint, {
          source: r.source,
          action,
          revision: r.revision,
          node: { id: r.node.id },
        })
        ask(undefined)
        notify(
          action === 'remove' ? '已删除旧版节点' : r.node.enabled ? '旧版节点已停用' : '旧版节点已启用',
        )
      } finally {
        reload()
      }
    })
  const order = rows.map(key)
  const affected = confirm ? children.get(confirm.record.node.id) || 0 : 0
  return (
    <Card
      title="旧版节点"
      extra={
        <div className="actions">
          <button onClick={() => visit('config', { filter: 'legacy' })}>旧版客户端兼容</button>
          <button onClick={refresh} aria-label="刷新节点状态" title="刷新节点状态" disabled={loading}>
            <RefreshCw size={16} />
          </button>
          <button className="primary" onClick={() => open(draft(active))}>
            <Plus size={17} />
            新建旧版节点
          </button>
        </div>
      }
    >
      <div className="stack lcPage">
        <div className="lcContext">
          <span className={data.active ? 'lcOn' : 'lcWarn'}>
            {data.active ? '旧版订阅已启用' : '旧版订阅未启用'}
          </span>
          <span>
            {!data.bridge
              ? '可先保存节点，启用前需配置旧版服务。'
              : '仅向旧版 FastCatAPP 下发，按权限组授权。'}
          </span>
          {sources.length > 1 ? (
            <label>
              数据来源
              <select value={active} onChange={(e) => select(e.target.value)}>
                {sources.map((k) => (
                  <option key={k}>{k}</option>
                ))}
              </select>
            </label>
          ) : (
            active && <small>来源 {active}</small>
          )}
        </div>
        {message}
        <FieldFilter
          fields={fields}
          initial={criteria}
          apply={filter}
          result={
            '共 ' + shown.length + ' 个 · 已启用 ' + shown.filter((r) => r.node.enabled).length + ' 个'
          }
        />
        {!shown.length ? (
          <Empty>
            {rows.length ? '没有符合条件的节点' : '暂无旧版节点。可新建节点，或从旧面板备份导入。'}
            {!rows.length && <button onClick={() => visit('migration')}>前往数据迁移</button>}
          </Empty>
        ) : (
          <AdminTable
            items={shown}
            label="旧版节点列表"
            rowKey={(r) => r.source + ':' + key(r)}
            secondary={['权限组', '倍率', '服务状态']}
            widths={{ 节点: 185, 入口: 185, 协议: 108, 启用: 70, ID: 95, 服务状态: 135 }}
            columns={[
              [
                '启用',
                (r) => (
                  <input
                    type="checkbox"
                    role="switch"
                    className="nodeToggle"
                    aria-label={r.node.name + ' 启用'}
                    disabled={busy || loading}
                    checked={r.node.enabled}
                    onChange={() =>
                      r.node.enabled && children.has(r.node.id)
                        ? ask({ record: r, action: 'toggle' })
                        : command(r, 'toggle')
                    }
                  />
                ),
              ],
              [
                'ID',
                (r) => (
                  <div className="lcInline">
                    <Handle
                      items={order}
                      id={key(r)}
                      disabled={busy || loading || criteria.length > 0}
                      onReorder={(_, after) =>
                        run(async () => {
                          try {
                            await api.request(endpoint, {
                              action: 'order',
                              source: active,
                              order: after.map((id) => ({
                                id: Number(id),
                                revision: byID.get(Number(id))!.revision,
                              })),
                            })
                            notify('排序已保存')
                          } finally {
                            reload()
                          }
                        })
                      }
                    />
                    {r.number}
                  </div>
                ),
              ],
              [
                '节点',
                (r) => (
                  <div className="lcCell">
                    <button className="itemName" onClick={() => open(draft(active, r, 'edit'))}>
                      {r.node.name}
                    </button>
                    <small>
                      {r.node.parent
                        ? '子节点 · ' + (root(r)?.node.name || '父节点缺失')
                        : children.has(r.node.id)
                          ? '父节点 · ' + children.get(r.node.id) + ' 个子节点'
                          : '独立节点'}
                      {r.node.hidden ? ' · 已隐藏' : ''}
                    </small>
                    {!!r.node.tags?.length && <small>{r.node.tags.join(' · ')}</small>}
                  </div>
                ),
              ],
              [
                '协议',
                (r) => (
                  <div className="lcCell">
                    {protocols[r.node.protocol]}
                    <small>{nodeKind(r.node) === 'v2node' ? 'V2node' : '独立表'}</small>
                  </div>
                ),
              ],
              [
                '入口',
                (r) => {
                  const main = r.node.entries.find((item) => item.primary)!
                  return (
                    <div className="lcCell">
                      <span>
                        {main.host}:{main.ports || main.port}
                      </span>
                      <small>
                        {r.node.entries.filter((e) => !e.disabled).length} 个 · {modes[r.node.mode]}
                      </small>
                      {!!r.node.policies.length && (
                        <small>客户端策略 {r.node.policies.filter((p) => !p.disabled).length} 条</small>
                      )}
                    </div>
                  )
                },
              ],
              ['倍率', (r) => <span>{(root(r)?.node.rate_bp ?? r.node.rate_bp) / 10000}×</span>],
              ['权限组', (r) => groups(r) || '未分配'],
              ['服务状态', (r) => <ServiceStatus r={r} root={root(r)} />],
              [
                '操作',
                (r) => (
                  <>
                    {!r.node.parent && (
                      <button onClick={() => open(draft(active, r, 'child'))}>新建子节点</button>
                    )}
                    <button onClick={() => open(draft(active, r, 'copy'))}>复制</button>
                    <button disabled={busy} onClick={() => ask({ record: r, action: 'remove' })}>
                      删除
                    </button>
                  </>
                ),
              ],
            ]}
          />
        )}
      </div>
      {current && (
        <LegacyEditor
          data={data}
          initial={current}
          close={() => open(undefined)}
          saved={(src) => {
            select(src)
            open(undefined)
            reload()
          }}
        />
      )}
      {confirm && (
        <Modal
          title={confirm.action === 'remove' ? '删除旧版节点' : '停用父节点'}
          close={() => ask(undefined)}
          locked={busy}
        >
          <div className="stack">
            <strong>{confirm.record.node.name}</strong>
            {affected && confirm.action === 'remove' ? (
              <p>仍有 {affected} 个子节点，请先转移或删除子节点。</p>
            ) : (
              <>
                <p>
                  {confirm.action === 'remove'
                    ? '节点将停止下发，并解除权限组关联。旧编号和计量历史会保留。'
                    : '关联的 ' + affected + ' 个子节点也将暂停下发，重新启用父节点后恢复。'}
                </p>
                <button
                  className="danger"
                  disabled={busy}
                  onClick={() => command(confirm.record, confirm.action)}
                >
                  {confirm.action === 'remove' ? '确认删除' : '确认停用'}
                </button>
              </>
            )}
            <button onClick={() => ask(undefined)} disabled={busy}>
              <ArrowRight size={15} />
              返回列表
            </button>
          </div>
        </Modal>
      )}
    </Card>
  )
}
