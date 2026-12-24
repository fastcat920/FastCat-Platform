import { RowActions, ListFilter } from './list-tools'
import { useState } from 'react'
import { Card, Modal, Empty, useApp, useLoad, useTask, field, cycle } from './ui'
import { Breakdown } from './commerce'
import type { CatalogItem, Cart, Quote, Order } from './contracts'

export function csv(name: string, rows: (string | number)[][]) {
  const body = rows
    .map((row) =>
      row
        .map((value) => {
          let text = String(value)
          if (/^\s*[=+@-]/.test(text)) text = "'" + text
          return '"' + text.replaceAll('"', '""') + '"'
        })
        .join(','),
    )
    .join('\r\n')
  const url = URL.createObjectURL(new Blob(['\ufeff', body], { type: 'text/csv;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = name + '.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
type Group = {
  users?: number
  id: string
  name: string
  revision: number
  plans: string[]
  lines: string[]
}
export type AccessData = { groups: Group[]; lines: { id: string; name: string }[] }
export function Permissions() {
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const { data, message } = useLoad<AccessData>('/v1/admin/access-groups')
  const plans = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [edit, pick] = useState<Group>()
  const [term, filter] = useState('')
  const [remove, setRemove] = useState(false)
  function open(g: Group, del = false) {
    pick(g)
    setRemove(del)
  }
  if (!data || !plans.data) return message || plans.message
  const items = { plans: plans.data.map((p) => ({ id: p.plan, name: p.name })), lines: data.lines }
  const names = (g: Group, k: keyof typeof items) =>
    items[k]
      .filter((x) => g[k].includes(x.id))
      .map((x) => x.name)
      .join('、')
  const shown = data.groups.filter((g) =>
    [g.name, names(g, 'plans'), names(g, 'lines')]
      .join(' ')
      .toLowerCase()
      .includes(term.toLowerCase().trim()),
  )
  return (
    <Card
      title="权限组管理"
      extra={
        <button
          className="primary"
          onClick={() => open({ id: '', name: '', revision: 0, plans: [], lines: [] })}
        >
          新增权限组
        </button>
      }
    >
      <div className="stack">
        <small>
          在套餐和节点的编辑界面选择权限组。同组套餐共享该组节点，解除所有关联后可删除权限组。
        </small>
        <ListFilter>
          <input
            type="search"
            placeholder="搜索权限组、套餐或节点"
            onChange={(e) => filter(e.target.value)}
          />
        </ListFilter>
        {!shown.length && <Empty>暂无匹配的权限组</Empty>}
        {shown.map((g) => (
          <section className="stack" key={g.id}>
            <div className="actions">
              <strong>{g.name}</strong>
              <small>单独授权 {g.users || 0} 人</small>
              <RowActions>
                {' '}
                <button onClick={() => open(g)}>编辑</button>
                <button
                  disabled={!!(g.plans.length + g.lines.length + (g.users || 0))}
                  onClick={() => open(g, true)}
                >
                  删除
                </button>
              </RowActions>{' '}
            </div>
            <div>
              订阅套餐（{g.plans.length}）　{names(g, 'plans') || '未关联'}
            </div>
            <div>
              授权节点（{g.lines.length}）　{names(g, 'lines') || '未关联'}
            </div>
            <hr />
          </section>
        ))}
      </div>
      {edit && (
        <Modal
          title={remove ? '删除权限组' : edit.id ? '编辑权限组' : '新增权限组'}
          locked={busy}
          close={() => pick(undefined)}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/access-groups', {
                id: edit.id,
                revision: edit.revision,
                name: remove ? edit.name : field(f, 'name'),
                remove,
              })
              pick(undefined)
              reload()
              notify(remove ? '权限组已删除' : '权限组已保存')
            })}
          >
            {remove ? (
              <p>确认删除「{edit.name}」？</p>
            ) : (
              <>
                <label>
                  权限组名称
                  <input name="name" required defaultValue={edit.name} />
                </label>
              </>
            )}
            <button className="primary" disabled={busy}>
              {remove ? '确认删除' : '保存'}
            </button>
          </form>
        </Modal>
      )}
    </Card>
  )
}
export function AddUser({ done }: { done: () => Promise<void> }) {
  const [visible, open] = useState(false)
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const plans = useLoad<CatalogItem[]>('/v1/admin/catalog')
  return (
    <>
      <button className="primary" onClick={() => open(true)}>
        新增用户
      </button>
      {visible && (
        <Modal title="新增用户" locked={busy} close={() => open(false)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/accounts', {
                email: field(f, 'email'),
                password: String(f.get('password')),
                plan: field(f, 'plan'),
                expires: Math.floor(new Date(field(f, 'expires')).getTime() / 1000),
              })
              open(false)
              notify('用户已创建')
              await done()
            })}
          >
            <label>
              邮箱
              <input required type="email" name="email" />
            </label>
            <label>
              初始密码
              <input
                required
                type="password"
                autoComplete="new-password"
                name="password"
                minLength={10}
                maxLength={72}
              />
            </label>
            <label>
              套餐
              <select name="plan" required>
                <option value="">请选择</option>
                {plans.data?.map((p) => (
                  <option key={p.plan} value={p.plan}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              到期时间
              <input required type="datetime-local" name="expires" />
            </label>
            <button disabled={busy} className="primary">
              创建用户
            </button>
          </form>
        </Modal>
      )}
    </>
  )
}
export function RemovePlan({ plan: p }: { plan: CatalogItem }) {
  const [remove, ask] = useState(false)
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const before = { id: p.plan, name: p.name, devices: p.devices, quota: p.quota }
  return (
    <>
      <button disabled={p.visible || p.renewable} onClick={() => ask(true)}>
        删除
      </button>
      {remove && (
        <Modal locked={busy} title="删除套餐" close={() => ask(false)}>
          <form
            className="stack"
            onSubmit={submit(async () => {
              await api.request('/v1/admin/plans/remove', before)
              ask(false)
              reload()
              notify('已删除套餐')
            })}
          >
            <p>
              确认删除「{p.name}
              」及定价？仅可删除已下架、未开放续费、没有用户、订单、优惠券或授权关联的套餐。
            </p>
            <button disabled={busy}>确认删除</button>
          </form>
        </Modal>
      )}
    </>
  )
}
export function AssignOrder({ done, initial }: { done: () => void; initial?: string }) {
  const { api, notify } = useApp()
  const { busy, submit, run } = useTask()
  const plans = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [visible, open] = useState(false)
  const [plan, select] = useState('')
  const [preview, set] = useState<{ cart: Cart; email: string; quote: Quote; key: string }>()
  const path = '/v1/admin/orders/assign'
  function close() {
    open(false)
    select('')
    set(undefined)
  }
  return (
    <>
      <button className="primary" onClick={() => open(true)}>
        代客下单
      </button>
      {visible && (
        <Modal title="代客下单" locked={busy} close={close}>
          <form
            className="stack"
            hidden={!!preview}
            style={preview ? { display: 'none' } : undefined}
            onSubmit={submit(async (f) => {
              const email = field(f, 'email'),
                months = Number(f.get('months'))
              const cart = { plan, months, action: months ? 'purchase' : 'reset' }
              const quote = await api.request<Quote>(path, { email, cart })
              set({ email, cart, quote, key: crypto.randomUUID() })
            })}
          >
            <label>
              用户邮箱
              <input type="email" name="email" required defaultValue={initial} />
            </label>
            <label>
              订阅套餐
              <select required value={plan} onChange={(e) => select(e.target.value)}>
                <option value="">请选择</option>
                {plans.data
                  ?.filter((p) => p.prices.length)
                  .map((p) => (
                    <option key={p.plan} value={p.plan}>
                      {p.name}
                    </option>
                  ))}
              </select>
            </label>
            <label>
              购买周期
              <select required key={plan} name="months">
                <option value="">请选择</option>
                {plans.data
                  ?.find((p) => p.plan === plan)
                  ?.prices.map((x) => (
                    <option key={x.months} value={x.months}>
                      {x.months ? cycle(x.months) : '重置流量'}
                    </option>
                  ))}
              </select>
            </label>
            <button className="primary" disabled={busy}>
              核对金额
            </button>
          </form>
          {preview && (
            <div className="stack">
              <strong>
                {preview.email} · {preview.quote.plan_name || plan}
              </strong>
              <Breakdown quote={preview.quote} />
              <small>沿用用户结算规则，可能使用优惠券和钱包余额。应付为零时将直接完成订单。</small>
              <div className="actions">
                <button disabled={busy} onClick={() => set(undefined)}>
                  返回修改
                </button>
                <button
                  disabled={busy}
                  className="primary"
                  onClick={() =>
                    run(async () => {
                      const { email, quote, cart, key } = preview
                      const order = await api.request<Order>(path, {
                        email,
                        cart,
                        key,
                        expected: quote.version,
                        expires: quote.valid_until,
                      })
                      notify('已创建订单 ' + (order.order_no || order.id))
                      close()
                      done()
                    })
                  }
                >
                  确认下单
                </button>
              </div>
            </div>
          )}
        </Modal>
      )}
    </>
  )
}

export function SortRecords({
  kind,
  items,
}: {
  kind: 'plans' | 'lines' | 'front-pools'
  items: { id: string; name: string }[]
}) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [draft, set] = useState<{ before: string[]; after: string[] }>()
  const title = kind === 'plans' ? '套餐排序' : kind === 'lines' ? '节点排序' : '分组排序'
  function move(i: number, j: number) {
    if (!draft || i === j || i < 0 || j < 0 || j >= draft.after.length) return
    const after = draft.after.slice()
    after.splice(j, 0, ...after.splice(i, 1))
    set({ ...draft, after })
  }
  return (
    <>
      <button
        disabled={items.length < 2}
        onClick={() => {
          const ids = items.map((x) => x.id)
          set({ before: ids, after: ids })
        }}
      >
        {title}
      </button>
      {draft && (
        <Modal title={title} close={() => set(undefined)} locked={busy}>
          <div className="stack">
            <small>
              {kind === 'front-pools'
                ? '拖动或使用上下按钮调整显示顺序。组内成员顺序和节点调度保持不变。'
                : '拖动调整顺序，保存后同步到客户端。'}
            </small>
            {draft.after.map((id, i) => (
              <div
                key={id}
                className="actions"
                draggable={!busy}
                onDragStart={(e) => e.dataTransfer.setData('text/plain', id)}
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault()
                  move(draft.after.indexOf(e.dataTransfer.getData('text/plain')), i)
                }}
              >
                <span style={{ flex: 1, cursor: 'grab' }}>
                  {i + 1}　{items.find((x) => x.id === id)?.name || id}
                </span>
                <button disabled={busy || !i} onClick={() => move(i, i - 1)}>
                  上移
                </button>
                <button disabled={busy || i === items.length - 1} onClick={() => move(i, i + 1)}>
                  下移
                </button>
              </div>
            ))}
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/' + kind + '/sort', draft)
                  set(undefined)
                  reload()
                  notify('排序已保存')
                })
              }
            >
              保存排序
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}
export function BatchMembers({
  more,
  users,
  done,
}: {
  more: boolean
  users: import('./contracts').MemberInfo[]
  done: () => Promise<void>
}) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [visible, open] = useState(false)
  const manager = api.staff?.role === 'manager'

  const [action, change] = useState('suspend')
  const [ids, select] = useState<string[]>([])
  function exclusion(u: (typeof users)[number]) {
    if (u.closed) return '已注销'
    if (action === 'mail') return ''
    if (u.is_admin) return '管理员'
    if (u.is_staff) return '员工'
    if (action === 'restore' && !u.suspended) return '未停用'
    if ((action === 'suspend' || action === 'signout') && u.suspended) return '已停用'
    return ''
  }
  const excluded = new Map<string, number>()
  const eligible = users.filter((u) => {
    const reason = exclusion(u)
    if (!reason) return true
    excluded.set(reason, (excluded.get(reason) || 0) + 1)
    return false
  })
  const chosen = eligible.filter((u) => ids.includes(u.id))
  return (
    <>
      <button
        onClick={() => {
          select([])
          open(true)
        }}
      >
        批量操作
      </button>
      {visible && (
        <Modal title="批量管理用户" locked={busy} close={() => open(false)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              if (!chosen.length || chosen.length > 100) return
              await api.request('/v1/admin/members/batch', {
                action,
                reason: field(f, 'reason'),
                subject: field(f, 'subject'),
                body: field(f, 'body'),
                group: action === 'group' && f.get('group') !== ':default' ? String(f.get('group')) : '',
                members: chosen.map(({ id, revision }) => ({ id, revision })),
              })
              open(false)
              notify(action === 'mail' ? '邮件已加入发送队列' : '操作已完成')
              await done()
            })}
          >
            <select
              aria-label="批量操作类型"
              disabled={busy}
              value={action}
              onChange={(e) => {
                change(e.target.value)
                select([])
              }}
            >
              <option value="suspend">批量停用</option>
              <option value="restore">批量恢复</option>
              <option value="mail">发送邮件</option>
              {manager && <option value="group">修改权限组</option>}
              <option value="signout">下线全部设备</option>
              {api.staff?.role === 'manager' && <option value="close">注销用户</option>}
            </select>
            {action === 'group' && (
              <label>
                目标权限组
                <select name="group" required defaultValue="">
                  <option value="" disabled>
                    请选择
                  </option>
                  <option value=":default">恢复套餐权限</option>
                  <GroupOptions />
                </select>
                <small>个人授权会替代套餐节点范围，套餐、用量和有效期保持不变。</small>
              </label>
            )}
            <div aria-live="polite">
              <div>
                {more ? '当前已加载' : '筛选结果'} {users.length} 人 · 可操作 {eligible.length} 人 ·
                已排除 {users.length - eligible.length} 人 · 已选 {chosen.length} 人
              </div>
              {excluded.size > 0 && (
                <small>
                  排除原因：{Array.from(excluded, ([label, n]) => label + ' ' + n + ' 人').join('、')}
                </small>
              )}
              {more && (
                <p className="caption">仅处理已加载的用户。可返回列表加载更多，或缩小筛选范围。</p>
              )}
              {eligible.length > 100 && <p className="caption">每次最多选择 100 人，请分批处理。</p>}
            </div>
            <div className="actions">
              <button
                type="button"
                disabled={busy || !eligible.length || eligible.length > 100}
                onClick={() => select(eligible.map((u) => u.id))}
              >
                全选
              </button>
              <button type="button" disabled={busy || !chosen.length} onClick={() => select([])}>
                清空
              </button>
            </div>
            <div className="checkList lineChecks">
              {eligible.map((u) => (
                <label key={u.id}>
                  <input
                    type="checkbox"
                    disabled={busy || (!ids.includes(u.id) && chosen.length >= 100)}
                    checked={ids.includes(u.id)}
                    onChange={(e) =>
                      select(e.target.checked ? [...ids, u.id] : ids.filter((x) => x !== u.id))
                    }
                  />
                  {u.email}
                </label>
              ))}
            </div>
            <label>
              操作原因
              <input required name="reason" />
            </label>
            {action === 'mail' && (
              <>
                <label>
                  邮件主题
                  <input required name="subject" />
                </label>
                <label>
                  正文
                  <textarea name="body" required rows={5} />
                </label>
                <small>可选择所有未注销账号，包括管理员、员工和已停用用户。提交后邮件将排队发送。</small>
              </>
            )}
            {action === 'close' && (
              <label className="check">
                <input key={ids.join()} type="checkbox" required />
                确认永久注销所选账号，保留历史账务。存在余额或未结算业务时整批取消。
              </label>
            )}
            <button disabled={busy || !chosen.length || chosen.length > 100} className="primary">
              确认处理 {chosen.length} 人（最多 100 人）
            </button>
          </form>
        </Modal>
      )}
    </>
  )
}

function GroupOptions() {
  const groups = useLoad<AccessData>('/v1/admin/access-groups')
  return (
    <>
      {groups.data?.groups
        .filter((g) => g.lines.length)
        .map((g) => (
          <option key={g.id} value={g.id}>
            {g.name} · {g.lines.length} 个节点
          </option>
        ))}
    </>
  )
}
