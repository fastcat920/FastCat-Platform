import { RowActions } from './list-tools'
import { useState } from 'react'
import type { GroupPreview, LineGroup, ManagedLine } from './contracts'
import { Empty, Modal, useApp, useTask, field } from './ui'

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

export function LineGroups({
  groups,
  lines,
  close,
}: {
  groups: LineGroup[]
  lines: ManagedLine[]
  close: () => void
}) {
  const { api, notify, reload } = useApp()
  const [edit, open] = useState<LineGroup>()
  const [drop, remove] = useState<LineGroup>()
  const [impact, review] = useState<GroupPreview>()
  const display = (ids: string[]) =>
    ids.map((id) => lines.find((l) => l.id === id)?.name || '已归档线路').join('、') || '无'
  const [query, search] = useState('')
  const { busy, submit, run } = useTask()
  const start = (g: LineGroup) => {
    search('')
    open(g)
  }
  const done = () => {
    reload()
    open(undefined)
    remove(undefined)
    review(undefined)
  }
  function preview(g: LineGroup, withdraw: boolean) {
    run(async () => {
      review(
        await api.request<GroupPreview>(`/v1/admin/line-groups/${g.id}/preview`, {
          version: g.version,
          withdraw,
        }),
      )
    })
  }
  return (
    <Modal title="线路分组" drawer close={close}>
      <div className="stack">
        <div className="taskBar">
          <small>保存只更新后台分类。发布后，用户仅能在组内优选套餐已授权且可用的线路。</small>
          <button className="primary" onClick={() => start({ name: '', id: '', version: 0, lines: [] })}>
            新建线路分组
          </button>
        </div>
        {!groups.length && <Empty>暂无线路分组</Empty>}
        {groups.map((g) => (
          <div className="taskBar" key={g.id}>
            <div>
              <strong>{g.name}</strong>
              <small>
                {g.published
                  ? g.published.version === g.version
                    ? '已发布'
                    : '有待发布的变更'
                  : '仅后台'}
                {g.published ? ' · ' + g.published.name + ' · ' + g.published.lines.length + ' 条' : ''}
              </small>
              <small>
                {g.lines.length
                  ? lines
                      .filter((l) => g.lines.includes(l.id))
                      .map((l) => l.name)
                      .join('、')
                  : '暂无成员'}
              </small>
            </div>
            <RowActions>
              <button onClick={() => start(g)}>编辑</button>
              {g.published?.version !== g.version && (
                <button
                  disabled={busy || !g.client_name || !g.lines.length}
                  onClick={() => preview(g, false)}
                >
                  预览发布
                </button>
              )}
              {g.published && (
                <button className="danger" disabled={busy} onClick={() => preview(g, true)}>
                  撤下分组
                </button>
              )}
              <button className="danger" disabled={!!g.published} onClick={() => remove(g)}>
                删除
              </button>
            </RowActions>
          </div>
        ))}
      </div>
      {edit && (
        <Modal
          title={edit.id ? '编辑线路分组' : '新建线路分组'}
          locked={busy}
          close={() => open(undefined)}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/line-groups/save', {
                ...edit,
                published: undefined,
                name: field(f, 'name'),
                client_name: field(f, 'client_name'),
                position: Number(field(f, 'position')),
              })
              notify('已保存线路分组')
              done()
            })}
          >
            <label>
              分组名称
              <input name="name" defaultValue={edit.name} required maxLength={52} />
            </label>
            <label>
              客户端显示名称
              <input
                name="client_name"
                defaultValue={edit.client_name || ''}
                placeholder="例如 新加坡优选"
                maxLength={52}
              />
            </label>
            <label>
              客户端排序
              <input
                type="number"
                name="position"
                min={0}
                max={99999}
                step={1}
                defaultValue={edit.position || 0}
                required
              />
            </label>
            <small>公开名称仅在发布时必填。排序数值越小越靠前。</small>
            <input
              type="search"
              aria-label="筛选线路成员"
              placeholder="查找线路"
              value={query}
              onChange={(e) => search(e.target.value)}
            />
            <div className="memberChoices">
              {lines
                .filter((l) => l.name.toLowerCase().includes(query.trim().toLowerCase()))
                .map((l) => (
                  <label key={l.id} className="check">
                    <input
                      type="checkbox"
                      checked={edit.lines.includes(l.id)}
                      onChange={(e) =>
                        open({
                          ...edit,
                          lines: e.target.checked
                            ? [...edit.lines, l.id]
                            : edit.lines.filter((id) => id !== l.id),
                        })
                      }
                    />
                    {l.name}
                  </label>
                ))}
            </div>
            <small>已选 {edit.lines.length} 条</small>
            <button className="primary" disabled={busy}>
              保存线路分组
            </button>
          </form>
        </Modal>
      )}
      {impact && (
        <Modal
          title={impact.withdraw ? '确认撤下分组' : '核对客户端变更'}
          locked={busy}
          close={() => review(undefined)}
        >
          <div className="stack">
            <strong>{impact.group.name}</strong>
            <small>
              当前上线 ·{' '}
              {impact.group.published
                ? impact.group.published.name + ' · 排序 ' + impact.group.published.position
                : '未上线'}
            </small>
            <small>
              本次操作 ·{' '}
              {impact.withdraw
                ? '从客户端撤下'
                : impact.group.client_name + ' · 排序 ' + (impact.group.position || 0)}
            </small>
            {!impact.withdraw && (
              <div>
                新增 ·{' '}
                {display(impact.group.lines.filter((x) => !impact.group.published?.lines.includes(x)))}
              </div>
            )}
            <div>
              移除 ·{' '}
              {display(
                (impact.group.published?.lines || []).filter(
                  (x) => impact.withdraw || !impact.group.lines.includes(x),
                ),
              )}
            </div>
            <strong>套餐可见范围</strong>
            {impact.plans.map((p) => (
              <div className="taskBar" key={p.plan}>
                <div>
                  {p.name}
                  <small>
                    {display(p.before)} → {display(p.after)}
                  </small>
                </div>
              </div>
            ))}
            <small>
              按当前授权和线路健康状态预览。固定线路与全局自动选择不受分组调整影响。用户将在下次刷新后看到变更。
            </small>
            <button
              disabled={busy}
              className={impact.withdraw ? 'danger' : 'primary'}
              onClick={() =>
                run(async () => {
                  await api.request(`/v1/admin/line-groups/${impact.group.id}/publish`, {
                    token: impact.token,
                    withdraw: impact.withdraw,
                    version: impact.group.version,
                  })
                  notify(impact.withdraw ? '已从客户端撤下' : '已发布到客户端')
                  done()
                })
              }
            >
              {impact.withdraw ? '确认撤下' : '发布到客户端'}
            </button>
          </div>
        </Modal>
      )}
      {drop && (
        <Modal title="删除线路分组" locked={busy} close={() => remove(undefined)}>
          <div className="stack">
            <p>
              删除「{drop.name}」后，组内 {drop.lines.length} 条线路继续运行。
            </p>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/line-groups/' + drop.id + '/remove', {
                    version: drop.version,
                  })
                  done()
                  notify('已删除分组')
                })
              }
            >
              确认删除分组
            </button>
          </div>
        </Modal>
      )}
    </Modal>
  )
}
