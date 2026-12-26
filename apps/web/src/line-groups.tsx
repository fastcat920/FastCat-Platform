import { RowActions } from './list-tools'
import { useEffect, useState, type ReactNode } from 'react'
import { ArrowDown, ArrowUp, GripVertical, Plus } from 'lucide-react'
import type { GroupBatchPreview, GroupChange, LineGroup, ManagedLine } from './contracts'
import { Empty, Modal, useApp, useTask, field } from './ui'
import { describe } from './api'
import { groupState, mainGroups, pendingGroups } from './node-directory'

export function GroupFilter({
  groups,
  value,
  onChange,
  kind,
}: {
  groups: { id: string; name: string }[]
  value: string
  onChange: (id: string) => void
  kind: string
}) {
  return (
    <select aria-label={'筛选' + kind + '分组'} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">全部分组</option>
      <option value="-">未分组</option>
      {groups.map((g) => (
        <option key={g.id} value={g.id}>
          {g.name}
        </option>
      ))}
    </select>
  )
}

export type GroupPanel =
  | { kind: 'list' }
  | { kind: 'edit'; group: LineGroup }
  | { kind: 'move'; lines: string[] }
  | { kind: 'sort' }
  | { kind: 'release'; changes: GroupChange[] }
  | { kind: 'delete'; group: LineGroup }

type Props = { groups: LineGroup[]; lines: ManagedLine[]; close: () => void }

function OrderedList({
  ids,
  onChange,
  title,
}: {
  ids: string[]
  onChange: (ids: string[]) => void
  title: (id: string) => string
}) {
  const move = (i: number, j: number) => {
    if (i === j || i < 0 || j < 0 || j >= ids.length) return
    const next = ids.slice()
    next.splice(j, 0, ...next.splice(i, 1))
    onChange(next)
  }
  return (
    <ol className="groupRank">
      {ids.map((id, i) => (
        <li
          key={id}
          draggable
          onDragStart={(e) => {
            e.dataTransfer.effectAllowed = 'move'
            e.dataTransfer.setData('application/fastcat-group-item', id)
          }}
          onDragOver={(e) => e.preventDefault()}
          onDrop={(e) => {
            e.preventDefault()
            move(ids.indexOf(e.dataTransfer.getData('application/fastcat-group-item')), i)
          }}
        >
          <GripVertical size={16} aria-hidden="true" />
          <span>{title(id)}</span>
          <button
            type="button"
            aria-label={'上移 ' + title(id)}
            disabled={!i}
            onClick={() => move(i, i - 1)}
          >
            <ArrowUp size={16} />
          </button>
          <button
            type="button"
            aria-label={'下移 ' + title(id)}
            disabled={i === ids.length - 1}
            onClick={() => move(i, i + 1)}
          >
            <ArrowDown size={16} />
          </button>
        </li>
      ))}
    </ol>
  )
}

function LineChoices({
  groups,
  lines,
  selected,
  change,
}: Omit<Props, 'close'> & { selected: string[]; change: (ids: string[]) => void }) {
  const [search, set] = useState('')
  const [filter, by] = useState('')
  const owners = mainGroups(groups)
  const current = lines.filter(
    (l) =>
      (!filter || (owners.get(l.id)?.id || '-') === filter) &&
      l.name.toLowerCase().includes(search.trim().toLowerCase()),
  )
  const ids = new Set(current.map((l) => l.id))
  const all = current.length > 0 && current.every((l) => selected.includes(l.id))
  return (
    <div className="directoryChoices">
      <div className="directorySearch">
        <select aria-label="按主分组筛选" value={filter} onChange={(e) => by(e.target.value)}>
          <option value="">全部分组</option>
          <option value="-">未分组</option>
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </select>
        <input
          type="search"
          aria-label="筛选节点成员"
          placeholder="查找节点"
          value={search}
          onChange={(e) => set(e.target.value)}
        />
      </div>
      <div className="taskBar">
        <strong>已选 {selected.length} 个节点</strong>
        <button
          type="button"
          disabled={!current.length}
          onClick={() =>
            change(all ? selected.filter((id) => !ids.has(id)) : [...new Set([...selected, ...ids])])
          }
        >
          {all ? '取消全选当前' : '全选当前'}
        </button>
      </div>
      <div className="memberChoices">
        {current.map((l) => (
          <label key={l.id} className="check">
            <input
              type="checkbox"
              aria-label={l.name}
              checked={selected.includes(l.id)}
              onChange={(e) =>
                change(e.target.checked ? [...selected, l.id] : selected.filter((id) => id !== l.id))
              }
            />
            <span>{l.name}</span>
            <small>{owners.get(l.id)?.name || '未分组'}</small>
          </label>
        ))}
        {!current.length && <Empty>没有匹配的节点</Empty>}
      </div>
    </div>
  )
}

function GroupEditor({
  groups,
  lines,
  group,
  close,
  done,
}: Props & { group: LineGroup; done: () => void }) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [selected, set] = useState(group.lines)
  const [visible, toggle] = useState(!group.id || !!group.client_name)
  const [label, setLabel] = useState(group.client_name || '')
  const [auto, allow] = useState(!group.manual_only)
  const names = new Map(lines.map((l) => [l.id, l.name]))
  return (
    <Modal drawer title={group.id ? '编辑节点分组' : '新建节点分组'} close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const name = field(f, 'name').trim()
          if (!name) {
            notify('请填写分组名称', true)
            return
          }
          await api.request('/v1/admin/line-groups/save', {
            id: group.id,
            version: group.version,
            name,
            lines: selected,
            icon: field(f, 'icon'),
            description: field(f, 'description'),
            client_name: visible ? label.trim() || name : '',
            manual_only: !auto,
            position: Number(field(f, 'position')),
          })
          notify('已保存分组草稿')
          done()
        })}
      >
        <div className="directoryFields">
          <label>
            分组图标
            <input name="icon" placeholder="🇭🇰" defaultValue={group.icon} maxLength={8} />
          </label>
          <label>
            分组名称
            <input name="name" defaultValue={group.name} required maxLength={52} placeholder="香港" />
          </label>
          <label>
            排序
            <input
              type="number"
              name="position"
              min={0}
              max={99999}
              step={1}
              defaultValue={group.position ?? 0}
              required
            />
          </label>
        </div>
        <label>
          分组描述
          <input
            name="description"
            placeholder="选填，客户端分组下方显示"
            defaultValue={group.description}
            maxLength={120}
          />
        </label>
        <label className="noticeChoice directoryToggle">
          客户端展示
          <input
            type="checkbox"
            role="switch"
            className="nodeToggle"
            checked={visible}
            onChange={(e) => toggle(e.target.checked)}
          />
        </label>
        {visible ? (
          <>
            <label>
              客户端显示名称
              <input
                value={label}
                onChange={(e) => setLabel(e.target.value)}
                maxLength={52}
                placeholder="留空使用分组名称"
              />
            </label>
            <label className="noticeChoice directoryToggle">
              允许自动优选
              <input
                type="checkbox"
                role="switch"
                className="nodeToggle"
                checked={auto}
                onChange={(e) => allow(e.target.checked)}
              />
            </label>
            <small>
              {auto
                ? '组内优选只会选择本组已授权且可用的节点。'
                : '以此组为主分组的节点仅可手动选择，不参加全局或分组优选。'}
            </small>
          </>
        ) : (
          <small>只保留后台分类。发布后客户端仍可使用已授权的单个节点。</small>
        )}
        <LineChoices groups={groups} lines={lines} selected={selected} change={set} />
        {selected.length > 1 && (
          <details className="directorySort">
            <summary>组内排序</summary>
            <small>拖动节点或使用上下按钮。一个节点只在主分组展示，其他关联用于组内优选。</small>
            <OrderedList ids={selected} onChange={set} title={(id) => names.get(id) || '已归档节点'} />
          </details>
        )}
        {visible && !selected.length && (
          <small>
            {group.published ? '分组已清空，发布时将撤下该组。' : '添加成员后即可发布到客户端。'}
          </small>
        )}
        <button className="primary" disabled={busy}>
          保存分组
        </button>
      </form>
    </Modal>
  )
}

function LayoutEditor({
  groups,
  lines,
  close,
  done,
  panel,
}: Props & { done: () => void; panel: Extract<GroupPanel, { kind: 'move' | 'sort' }> }) {
  const { api, notify } = useApp()
  const { busy, run } = useTask()
  // Freeze source revisions while the operator is choosing members.
  const [snapshot] = useState(groups)
  const [order, sort] = useState(() => snapshot.map((g) => g.id))
  const [ids, choose] = useState(panel.kind === 'move' ? panel.lines : [])
  const [target, set] = useState('')
  const [preserve, retain] = useState(false)
  const moving = panel.kind === 'move'
  const map = new Map(snapshot.map((g) => [g.id, g]))
  return (
    <Modal title={moving ? '批量移动节点' : '分组排序'} close={close} locked={busy}>
      <div className="stack">
        {moving ? (
          <>
            <LineChoices groups={snapshot} lines={lines} selected={ids} change={choose} />
            <label>
              目标主分组
              <select value={target} onChange={(e) => set(e.target.value)}>
                <option value="" disabled>
                  请选择分组
                </option>
                {snapshot.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
                <option value="-">未分组</option>
              </select>
            </label>
            {target === '-' ? (
              <small className="danger">将从所有节点分组移除所选节点，保留节点、权限和计费设置。</small>
            ) : (
              <>
                <label className="check">
                  <input type="checkbox" checked={preserve} onChange={(e) => retain(e.target.checked)} />
                  保留原主分组关联
                </label>
                <small>每个节点只在一个主分组展示。其他已有分组关联会保留，修改后需发布变更。</small>
              </>
            )}
          </>
        ) : (
          <>
            <small>拖动或点击上下箭头排序。发布变更后同步到客户端。</small>
            <OrderedList ids={order} onChange={sort} title={(id) => map.get(id)!.name} />
          </>
        )}
        <button
          className="primary"
          disabled={busy || (moving && (!target || !ids.length))}
          onClick={() =>
            run(async () => {
              await api.request('/v1/admin/line-groups/layout', {
                groups: order.map((id) => ({ id, version: map.get(id)!.version })),
                action: moving ? (preserve && target !== '-' ? 'primary' : 'move') : 'sort',
                target: target === '-' ? '' : target,
                lines: ids,
              })
              notify('已保存分组草稿')
              done()
            })
          }
        >
          {moving ? '确认移动 ' + ids.length + ' 个节点' : '保存排序'}
        </button>
      </div>
    </Modal>
  )
}

// If a requested name or main member is still held by a published
// group, include its pending change in the same confirmation. Unrelated
// drafts must stay drafts.
function releaseFor(target: LineGroup, groups: LineGroup[]) {
  const pending = pendingGroups(groups)
  const drafts = new Map(groups.map((g) => [g.id, g]))
  const byName = new Map<string, string>()
  const byNode = new Map<string, string>()
  for (const { id } of pending) {
    const live = drafts.get(id)?.published
    if (!live) continue
    byName.set(live.name, id)
    for (const line of live.primary || []) byNode.set(line, id)
  }
  const included = new Set([target.id])
  for (const id of included) {
    const group = drafts.get(id)
    if (!group?.client_name || !group.lines.length) continue
    const owner = byName.get(group.client_name)
    if (owner) included.add(owner)
    for (const line of group.primary || []) {
      const current = byNode.get(line)
      if (current) included.add(current)
    }
  }
  return pending.filter((c) => included.has(c.id))
}

function Publication({
  lines,
  changes,
  done,
  close,
}: {
  lines: ManagedLine[]
  changes: GroupChange[]
  done: () => void
  close: () => void
}) {
  const { api, notify } = useApp()
  const { busy, run } = useTask()
  const [preview, show] = useState<GroupBatchPreview>()
  const [failure, fail] = useState('')
  const withdraw = changes.every((g) => g.withdraw)
  useEffect(() => {
    let current = true
    api
      .request<GroupBatchPreview>('/v1/admin/line-groups/batch/preview', { changes })
      .then((p) => {
        if (current) show(p)
      })
      .catch((e) => {
        if (current) fail(describe(e))
      })
    return () => {
      current = false
    }
  }, [api, changes])
  const labels = new Map(lines.map((l) => [l.id, l.name]))
  const display = (ids: string[]) => ids.map((id) => labels.get(id) || '已归档节点').join('、') || '无'
  return (
    <Modal title={withdraw ? '确认撤下分组' : '核对客户端变更'} close={close} locked={busy}>
      <div className="stack">
        {failure ? (
          <p className="danger" role="alert">
            {failure}
          </p>
        ) : !preview ? (
          <p>正在核对分组和授权…</p>
        ) : (
          <>
            {preview.changes.map(({ group: g, withdraw: remove, plans }) => (
              <div key={g.id} className="stack groupImpact">
                <strong>
                  {g.icon} {g.name}
                </strong>
                <small>
                  当前上线 ·{' '}
                  {g.published ? g.published.name + ' · 排序 ' + g.published.position : '未上线'}
                </small>
                <div>
                  本次操作 ·{' '}
                  {remove
                    ? '从客户端撤下'
                    : g.client_name +
                      ' · 排序 ' +
                      (g.position || 0) +
                      ' · ' +
                      (g.manual_only ? '仅手动选择' : '允许自动优选')}
                </div>
                {!remove && <div>成员顺序 · {display(g.lines)}</div>}
                {!remove && !!g.primary?.length && <div>指定本组为主分组 · {display(g.primary)}</div>}
                {g.description && !remove && <small>{g.description}</small>}
                <div>
                  移除 ·{' '}
                  {display((g.published?.lines || []).filter((id) => remove || !g.lines.includes(id)))}
                </div>
                <details>
                  <summary>套餐可见范围</summary>
                  {plans.map((p) => (
                    <div className="taskBar" key={p.plan}>
                      <div>
                        {p.name}
                        <small>
                          {display(p.before)} → {display(p.after)}
                        </small>
                      </div>
                    </div>
                  ))}
                </details>
              </div>
            ))}
            <small>
              按当前授权和健康状态预览。所列变更同时生效，客户端下次刷新后可见。撤下分组不会撤销节点权限。
            </small>
            <button
              disabled={busy}
              className={withdraw ? 'danger' : 'primary'}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/line-groups/batch/publish', {
                    token: preview.token,
                    changes,
                  })
                  notify(withdraw ? '已从客户端撤下' : '已发布到客户端')
                  done()
                })
              }
            >
              {withdraw ? '确认撤下' : '发布到客户端'}
            </button>
          </>
        )}
      </div>
    </Modal>
  )
}

export function LineGroups({ groups, lines, close, initial }: Props & { initial: GroupPanel }) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [panel, open] = useState(initial)
  const pending = pendingGroups(groups)
  const back = () => (initial.kind === 'list' ? open({ kind: 'list' }) : close())
  const done = () => {
    reload()
    back()
  }
  const common = { groups, lines, close: back, done }
  let action: ReactNode
  switch (panel.kind) {
    case 'edit':
      action = <GroupEditor group={panel.group} {...common} />
      break
    case 'move':
    case 'sort':
      action = <LayoutEditor panel={panel} {...common} />
      break
    case 'release':
      action = <Publication changes={panel.changes} {...common} />
      break
    case 'delete': {
      const g = panel.group
      action = (
        <Modal title="删除节点分组" locked={busy} close={back}>
          <div className="stack">
            <p>
              删除「{g.name}」后，组内 {g.lines.length} 个节点继续运行。
            </p>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/line-groups/' + g.id + '/remove', { version: g.version })
                  done()
                  notify('已删除分组')
                })
              }
            >
              确认删除分组
            </button>
          </div>
        </Modal>
      )
      break
    }
  }
  if (initial.kind !== 'list') return action
  return (
    <Modal title="节点分组" drawer close={close}>
      <div className="stack">
        <div className="actions">
          <button disabled={groups.length < 2} onClick={() => open({ kind: 'sort' })}>
            分组排序
          </button>
          <button
            disabled={!groups.length || !lines.length}
            onClick={() => open({ kind: 'move', lines: [] })}
          >
            批量移动
          </button>
          <button
            className="primary"
            onClick={() =>
              open({
                kind: 'edit',
                group: {
                  id: '',
                  name: '',
                  lines: [],
                  version: 0,
                  position: Math.min(99999, 1 + (groups.at(-1)?.position || 0)),
                },
              })
            }
          >
            <Plus size={16} />
            新建节点分组
          </button>
        </div>
        <small>保存只更新后台。客户端仅显示已发布且有可用节点的分组。</small>
        {!groups.length && <Empty>暂无节点分组</Empty>}
        {groups.map((g) => (
          <div key={g.id} className="taskBar directoryEntry">
            <div>
              <strong>
                {g.icon && <span className="groupSymbol">{g.icon} </span>}
                <span>{g.name}</span>
              </strong>
              <small>
                {groupState(g)}
                {g.published ? ' · ' + g.published.name : ''} · {g.lines.length} 个节点
                {g.manual_only ? ' · 仅手动选择' : ''}
              </small>
            </div>
            <RowActions>
              <button onClick={() => open({ kind: 'edit', group: g })}>编辑</button>
              {g.published?.version !== g.version && !!g.client_name && g.lines.length > 0 && (
                <button onClick={() => open({ kind: 'release', changes: releaseFor(g, groups) })}>
                  预览发布
                </button>
              )}
              {g.published && (
                <button
                  className="danger"
                  onClick={() =>
                    open({
                      kind: 'release',
                      changes: [{ id: g.id, version: g.version, withdraw: true }],
                    })
                  }
                >
                  撤下分组
                </button>
              )}
              <button
                disabled={!!g.published}
                className="danger"
                onClick={() => open({ kind: 'delete', group: g })}
              >
                删除
              </button>
            </RowActions>
          </div>
        ))}
        {!!pending.length && (
          <button className="primary" onClick={() => open({ kind: 'release', changes: pending })}>
            发布变更（{pending.length}）
          </button>
        )}
      </div>
      {action}
    </Modal>
  )
}
