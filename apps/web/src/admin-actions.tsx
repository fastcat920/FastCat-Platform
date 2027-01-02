import { EditorBar, useQuery } from './ui'
import { useSpace } from './workspace'
import { FieldFilter, matches, type Condition, type Fields } from './field-filter'
import { AdminTable } from './admin-table'
import { usePageState } from './page-state'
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
  number?: number
  name: string
  revision: number
  plans: string[]
  lines: string[]
}
export type AccessData = {
  legacy?: { group: string; source: string; id: number; name: string }[]
  groups: Group[]
  lines: { id: string; name: string }[]
}
export function Permissions() {
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const { data, message } = useLoad<AccessData>('/v1/admin/access-groups')
  const plans = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [edit, pick] = useState<Group>()
  const { visit, can } = useSpace()
  const [criteria, filter] = usePageState<Condition[]>('filters', [])
  const fields: Fields = {
    id: ['权限组编号', 'number'],
    name: ['权限组', 'text'],
    plans: ['关联套餐', 'text'],
    lines: ['节点', 'text'],
    users: ['指定用户数', 'number'],
  }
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
  const oldByGroup = new Map<string, NonNullable<AccessData['legacy']>>()
  for (const item of data.legacy ?? []) {
    const members = oldByGroup.get(item.group)
    if (members) members.push(item)
    else oldByGroup.set(item.group, [item])
  }
  const legacy = (g: Group) => oldByGroup.get(g.id) ?? []
  const shown = data.groups.filter((g) =>
    matches(criteria, {
      id: g.number ?? 0,
      name: g.name,
      plans: names(g, 'plans'),
      lines: [names(g, 'lines'), ...legacy(g).map((n) => n.name)].filter(Boolean).join('、'),
      users: g.users || 0,
    }),
  )
  const links = (g: Group, k: keyof typeof items) => {
    if (!g[k].length) return '未关联'
    const list = (
      <div className="actions">
        {g[k].map((id) => {
          const name = items[k].find((v) => v.id === id)?.name || id
          return can(k) ? (
            <button key={id} className="itemName" onClick={() => visit(k, { id })}>
              {name}
            </button>
          ) : (
            <span key={id}>{name}</span>
          )
        })}
      </div>
    )
    return g[k].length > 2 ? (
      <details>
        <summary>
          {g[k].length} 个{k === 'plans' ? '套餐' : '节点'}
        </summary>
        {list}
      </details>
    ) : (
      list
    )
  }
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
        <FieldFilter
          result={shown && '共 ' + shown.length + ' 个'}
          fields={fields}
          initial={criteria}
          apply={filter}
        />
        {!shown.length ? (
          <Empty>暂无匹配的权限组</Empty>
        ) : (
          <AdminTable
            label="权限组列表"
            items={shown}
            rowKey={(g) => g.id}
            columns={[
              ['ID', (g) => g.number],
              ['权限组', (g) => <strong>{g.name}</strong>],
              ['关联套餐', (g) => links(g, 'plans')],
              [
                '授权节点',
                (g) =>
                  legacy(g).length ? (
                    <div className="stack">
                      {!!g.lines.length && <div>FCP {links(g, 'lines')}</div>}
                      <details>
                        <summary>旧版节点 · {legacy(g).length}</summary>
                        <div className="actions">
                          {legacy(g).map((n) =>
                            can('legacyNodes') ? (
                              <button
                                className="itemName"
                                key={n.source + '-' + n.id}
                                onClick={() =>
                                  visit('legacyNodes', { id: String(n.id), filter: n.source })
                                }
                              >
                                {n.name}
                              </button>
                            ) : (
                              <span key={n.source + '-' + n.id}>{n.name}</span>
                            ),
                          )}
                        </div>
                      </details>
                    </div>
                  ) : (
                    links(g, 'lines')
                  ),
              ],
              [
                '指定用户',
                (g) =>
                  g.users && can('members') ? (
                    <button
                      className="itemName"
                      onClick={() => visit('members', { id: String(g.number), filter: 'access_no' })}
                    >
                      {g.users} 人
                    </button>
                  ) : (
                    (g.users || 0) + ' 人'
                  ),
              ],
              [
                '操作',
                (g) => (
                  <>
                    <button onClick={() => open(g)}>编辑</button>
                    <button
                      disabled={!!(g.plans.length + g.lines.length + legacy(g).length + (g.users || 0))}
                      onClick={() => open(g, true)}
                    >
                      删除
                    </button>
                  </>
                ),
              ],
            ]}
          />
        )}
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
                <div className="two">
                  <label>
                    权限组编号
                    <input readOnly value={edit.number ?? '保存后自动分配'} />
                  </label>
                  <label>
                    权限组名称
                    <input name="name" required defaultValue={edit.name} />
                  </label>
                </div>
              </>
            )}
            <EditorBar busy={busy}>
              <button className="primary" disabled={busy}>
                {remove ? '确认删除' : '保存'}
              </button>
            </EditorBar>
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
            <EditorBar busy={busy}>
              <button disabled={busy} className="primary">
                创建用户
              </button>
            </EditorBar>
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
      <button
        className="danger"
        disabled={p.visible || p.renewable}
        title={p.visible || p.renewable ? '请先下架套餐并关闭续费' : undefined}
        onClick={() => ask(true)}
      >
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
  const {
    target: { trial },
  } = useSpace()
  const [visible, open] = useState(!!trial)
  const [plan, select] = useState(trial?.plan || '')
  const [carried, carry] = useState(!!trial)
  const [preview, set] = useState<{ cart: Cart; email: string; quote: Quote; key: string }>()
  const path = '/v1/admin/orders/assign'
  function close() {
    open(false)
    carry(false)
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
            onChange={() => carry(false)}
            style={preview ? { display: 'none' } : undefined}
            onSubmit={submit(async (f) => {
              const email = field(f, 'email'),
                months = Number(f.get('months'))
              const coupon =
                carried && email === initial && plan === trial?.plan && months === trial.months
                  ? trial.coupon || ''
                  : ''
              const cart = { plan, months, action: 'purchase', coupon }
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
              <select
                required
                key={plan + String(!!plans.data)}
                defaultValue={plan === trial?.plan ? trial.months : undefined}
                name="months"
              >
                <option value="">请选择</option>
                {plans.data
                  ?.find((p) => p.plan === plan)
                  ?.prices.map((x) => (
                    <option key={x.months} value={x.months}>
                      {cycle(x.months)}
                    </option>
                  ))}
              </select>
            </label>
            {trial && (
              <small>
                优惠券 ·{' '}
                {carried && trial.coupon
                  ? trial.coupon === '-'
                    ? '不使用优惠券'
                    : trial.title || '已指定'
                  : '自动选择'}
                。修改条件后自动重新选券，核对时以实时价格为准。
              </small>
            )}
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
                : kind === 'lines'
                  ? '调整默认顺序和未分组节点。分组内的顺序请在「编辑分组」中调整。'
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
import { MemberLimits, readLimits } from './member-limits'
// Count only when the batch drawer needs a scope larger than the loaded list.
function MatchCount({ filter }: { filter: object }) {
  const { data, message } = useQuery<{ total: number }>('/v1/admin/members/search', {
    ...filter,
    count_only: true,
  })
  return <span>{data ? '筛选匹配 ' + data.total + ' 人' : message || '正在统计匹配人数…'}</span>
}
export function BatchMembers({
  sending = false,
  filter,
  more,
  allMatches,
  users: loaded,
  done,
}: {
  more: boolean
  filter: object
  sending?: boolean
  allMatches: () => Promise<import('./contracts').MemberInfo[]>
  users: import('./contracts').MemberInfo[]
  done: () => Promise<void>
}) {
  const { api, notify } = useApp()
  const { busy, submit, run } = useTask()
  const [visible, open] = useState(false)
  const [snapshot, capture] = useState<typeof loaded>()
  const [start, move] = useState(0)
  const [processed, mark] = useState<string[]>([])
  const users = snapshot ?? loaded
  const manager = api.staff?.role === 'manager'

  const [action, change] = useState(sending ? 'broadcast' : 'suspend')
  const [batchKey, setKey] = useState('')
  const [ids, select] = useState<string[]>([])
  function exclusion(u: (typeof users)[number]) {
    if (u.closed) return '已注销'
    if (action === 'mail') return ''
    if (u.is_admin) return '管理员'
    if (u.is_staff) return '员工'
    if ((action === 'extend' || action === 'limits') && u.plan === '未开通') return '未开通套餐'
    if (action === 'extend' && u.expires <= Date.now() / 1000) return '已到期'
    if (action === 'broadcast' && u.suspended) return '已停用'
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
  const remaining = eligible.filter((u) => !processed.includes(u.id))
  const block = remaining.slice(start, start + 100)
  const chosen = block.filter((u) => ids.includes(u.id))
  const resetScope = (rows?: typeof loaded) => {
    capture(rows)
    select([])
    move(0)
  }
  return (
    <>
      <button
        className={sending ? 'primary' : undefined}
        onClick={() => {
          resetScope()
          setKey(crypto.randomUUID())
          mark([])
          open(true)
        }}
        disabled={!loaded.length}
      >
        {sending ? '新建群发' : '批量操作'}
      </button>
      {visible && (
        <Modal title={sending ? '群发服务消息' : '批量管理用户'} locked={busy} close={() => open(false)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              if (!chosen.length || chosen.length > 100) return
              const limits = readLimits(f)
              if (action === 'limits' && !limits) {
                notify('请至少修改一项权益', true)
                return
              }
              await api.request('/v1/admin/members/batch', {
                limits,
                days: action === 'extend' ? Number(f.get('days')) : undefined,
                batchKey: sending ? batchKey : undefined,
                action,
                reason: field(f, 'reason'),
                subject: field(f, 'subject'),
                body: field(f, 'body'),
                group: action === 'group' && f.get('group') !== ':default' ? String(f.get('group')) : '',
                members: chosen.map(({ id, revision }) => ({ id, revision })),
              })
              const handled = chosen.map((u) => u.id)
              if (remaining.length > 100 || processed.length) {
                capture(users)
                mark([...processed, ...handled])
                select([])
                move(0)
              } else open(false)
              notify(
                (sending
                  ? '群发已提交，实际投递请查看发送记录'
                  : action === 'mail'
                    ? '邮件已加入发送队列'
                    : '操作已完成') +
                  ' · ' +
                  handled.length +
                  ' 人',
              )
              await done()
            })}
          >
            {sending ? (
              <small>仅发送服务消息，按「服务群发」规则投递。推广请使用营销公告。</small>
            ) : (
              <select
                aria-label="批量操作类型"
                disabled={busy || !!processed.length}
                value={action}
                onChange={(e) => {
                  change(e.target.value)
                  select([])
                  move(0)
                }}
              >
                <option value="suspend">批量停用</option>
                <option value="restore">批量恢复</option>
                <option value="mail">发送邮件</option>
                {manager && (
                  <>
                    <option value="limits">调整独立权益</option>
                    <option value="extend">延长套餐有效期</option>
                    <option value="group">修改权限组</option>
                  </>
                )}
                <option value="signout">下线全部设备</option>
              </select>
            )}
            {sending && (
              <>
                <label>
                  消息标题
                  <input required maxLength={60} name="subject" />
                </label>
                <label>
                  正文
                  <textarea required maxLength={300} rows={5} name="body" />
                </label>
                <label>
                  <input type="checkbox" required key={ids.join()} />
                  已核对内容与接收范围
                </label>
              </>
            )}
            {action === 'limits' && <MemberLimits />}
            {action === 'extend' && (
              <label>
                从原到期时间延长（天）
                <input type="number" required min="1" max="3650" name="days" />
              </label>
            )}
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
              <div className="batchScope">
                {more && !snapshot && <MatchCount filter={filter} />}
                <div>
                  {snapshot ? '已固定范围' : more ? '当前已加载' : '筛选结果'} {users.length} 人 · 可操作{' '}
                  {eligible.length} 人 · 已排除 {users.length - eligible.length} 人 · 已选{' '}
                  {chosen.length} 人
                </div>
                <strong aria-live="polite">
                  本批 {block.length} 人，提交将处理 {chosen.length} 人
                </strong>
              </div>
              {excluded.size > 0 && (
                <small>
                  排除原因：{Array.from(excluded, ([label, n]) => label + ' ' + n + ' 人').join('、')}
                </small>
              )}
              {more && !processed.length && (
                <div className="actions">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() =>
                      snapshot ? resetScope() : run(async () => resetScope(await allMatches()))
                    }
                  >
                    {snapshot ? '仅用已加载用户' : '载入全部筛选结果'}
                  </button>
                  <small>切换范围会清空勾选，提交仅处理本批已选用户。</small>
                </div>
              )}
              {(remaining.length > 100 || processed.length > 0) && (
                <div className="recordStep">
                  <button
                    type="button"
                    disabled={busy || start === 0}
                    onClick={() => {
                      select([])
                      move(start - 100)
                    }}
                  >
                    上一批
                  </button>
                  <span>
                    已提交 {processed.length} 人 · 剩余 {remaining.length} 人
                    {block.length === 1
                      ? ' · 当前第 ' + (start + 1) + ' 人'
                      : block.length > 0 && ' · 当前 ' + (start + 1) + '–' + (start + block.length)}
                  </span>
                  <button
                    type="button"
                    disabled={busy || start + 100 >= remaining.length}
                    onClick={() => {
                      select([])
                      move(start + 100)
                    }}
                  >
                    下一批
                  </button>
                </div>
              )}
              {remaining.length > 100 && (
                <small>分批操作，每批最多 100 人。切换批次清空勾选，未选用户不会自动处理。</small>
              )}
            </div>
            <div className="actions">
              <button
                type="button"
                disabled={busy || !block.length}
                title="仅选中本批的可操作用户"
                onClick={() => select(block.map((u) => u.id))}
              >
                {remaining.length > 100 ? '全选本批' : '全选'}
              </button>
              <button type="button" disabled={busy || !chosen.length} onClick={() => select([])}>
                清空
              </button>
            </div>
            <div className="checkList lineChecks">
              {block.map((u) => (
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
            <button disabled={busy || !chosen.length || chosen.length > 100} className="primary">
              确认处理 {chosen.length} 人（最多 100 人）
            </button>
          </form>
        </Modal>
      )}
    </>
  )
}

export function GroupOptions() {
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
