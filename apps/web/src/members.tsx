import { EditorBar } from './ui'
import { Metrics, DetailTabs } from './detail'
import { usePageState } from './page-state'
import { RegistrationButton } from './registration'
import { SecondaryActions } from './list-tools'
import { AddUser, csv, BatchMembers, GroupOptions } from './admin-actions'
import { cents } from './ui'
import { orderKinds } from './commerce'
import { AdminTable } from './admin-table'
import { useEffect, useState } from 'react'
import type { MemberInfo, MemberPage, MemberFilter, MemberAction, MemberActivity } from './contracts'
import {
  at,
  bytes,
  label,
  money,
  useLoad,
  Card,
  Empty,
  field,
  Line,
  Modal,
  now,
  useApp,
  useTask,
} from './ui'
import {
  FieldFilter,
  type Fields,
  type Condition,
  encodeConditions,
  dateConditions,
  yesNo,
} from './field-filter'
import { useSpace, RecordDrawer } from './workspace'
import type { AccountLookup } from './contracts'

const actions = {
  suspend: '停用账户',
  restore: '恢复账户',
  signout: '下线所有设备',
  revoke: '撤销单台设备',
}
const filters = {
  active: '有效',
  no_plan: '未开通',
  expired: '已到期',
  quota_exhausted: '流量耗尽',
  suspended: '已停用',
  closed: '已注销',
}
function memberState(v: MemberInfo): keyof typeof filters {
  if (v.closed) return 'closed'
  if (v.suspended) return 'suspended'
  if (v.plan === '未开通') return 'no_plan'
  if (v.expires <= now()) return 'expired'
  return v.usage >= v.quota ? 'quota_exhausted' : 'active'
}
const status = (v: MemberInfo) => filters[memberState(v)]
const badge = {
  active: 'good',
  no_plan: '',
  expired: 'expired',
  quota_exhausted: 'warn',
  suspended: 'expired',
  closed: '',
}
function MemberStatus({ user }: { user: MemberInfo }) {
  const state = memberState(user)
  return <span className={'recordBadge ' + badge[state]}>{filters[state]}</span>
}
export function Members() {
  const { target, can, visit } = useSpace()
  const [special, show] = useState<{ user: MemberInfo; kind: 'group' | 'balance' | 'reset' | 'close' }>()
  function manage(user: MemberInfo, action: keyof typeof actions) {
    inspect()
    pick(user)
    switchTo(action)
  }
  const [recordId, chooseRecord] = usePageState('record', '')
  const inspect = (v?: MemberInfo) => chooseRecord(v?.id || '')
  const plans = useLoad<{ plan: string; name: string }[]>('/v1/admin/catalog')
  const fields: Fields = {
    email: ['邮箱', 'text'],
    id: ['用户ID', 'number'],
    state: ['账户状态', filters],
    plan: ['所属套餐', Object.fromEntries((plans.data || []).map((p) => [p.plan, p.name]))],
    group: ['权限组', 'text'],
    access: ['指定权限组ID', 'text'],
    admin: ['管理员', yesNo],
    staff: ['员工', yesNo],
    user: ['普通用户', yesNo],
    quota: ['总流量（GB）', 'number'],
    used: ['已用流量（GB）', 'number'],
    remaining: ['剩余流量（GB）', 'number'],
    devices: ['设备数', 'number'],
    limit: ['设备限制', 'number'],
    registered: ['注册时间', 'date'],
    expires: ['到期时间', 'date'],
    account: ['账户标识', 'text'],
  }
  const initial = target.email || ''
  const narrowed = target.filter === 'registered' || target.filter === 'open'
  const { api, notify, revision } = useApp()
  const { busy, run, submit } = useTask()
  const [data, set] = useState<MemberPage>()
  const [selection, pick] = useState<MemberInfo>()
  const [conditions, saveFilters] = usePageState<Condition[]>('filters', () => [
    ...(target.id && (target.filter === 'access' || target.filter === 'plan')
      ? [{ field: target.filter, op: '=', value: target.id }]
      : []),
    ...(target.member
      ? [{ field: 'id', op: '=', value: String(target.member) }]
      : initial
        ? [{ field: 'email', op: '=', value: initial }]
        : []),
    ...(narrowed ? [{ field: 'state', op: '!=', value: 'closed' }] : []),
    ...dateConditions('registered', target.from, target.until),
  ])
  const [loaded, rememberLoaded] = usePageState('pageSize', 30)
  const detail = data?.members.find((x) => x.id === recordId && !x.closed)
  const filter = { query: '', state: '', after: '', conditions: encodeConditions(fields, conditions) }
  const [mode, switchTo] = useState<keyof typeof actions>('suspend')
  const load = async (
    f: MemberFilter & { conditions?: ReturnType<typeof encodeConditions> },
    reset = false,
  ) => {
    const page = await api.request<MemberPage>('/v1/admin/members/search', f)
    if (!f.after && !reset) {
      while (page.next && page.members.length < loaded) {
        const next = await api.request<MemberPage>('/v1/admin/members/search', {
          ...f,
          after: page.next,
        })
        page.members.push(...next.members)
        page.next = next.next
      }
    } else rememberLoaded(f.after ? loaded + 30 : 30)
    set((old) =>
      f.after && old ? { members: old.members.concat(page.members), next: page.next } : page,
    )
  }
  async function allMatches() {
    const all: MemberInfo[] = []
    let after = ''
    do {
      const part: MemberPage = await api.request('/v1/admin/members/search', { ...filter, after })
      all.push(...part.members)
      after = part.next
    } while (after)
    return all
  }
  const [initialError, fail] = useState(false)
  useEffect(() => {
    let live = true
    async function restore() {
      fail(false)
      let after = ''
      const members: MemberInfo[] = []
      do {
        const result = await api.request<MemberPage>('/v1/admin/members/search', { ...filter, after })
        if (!live) return
        members.push(...result.members)
        after = result.next
      } while (after && members.length < loaded)
      set({ members, next: after })
    }
    void restore().catch(() => {
      if (live) fail(true)
    })
    return () => {
      live = false
    }
  }, [api, revision])
  return (
    <>
      <Card
        title="用户管理"
        extra={
          <div className="actions">
            <RegistrationButton />
            <SecondaryActions>
              <button
                disabled={!data?.members.length || busy}
                title="导出全部符合条件的用户，包括尚未加载的记录"
                onClick={() =>
                  run(async () => {
                    const rows = (await allMatches()).map((v) => [
                      v.member_no,
                      v.email,
                      v.plan_name,
                      status(v),
                      v.usage,
                      v.quota,
                      at(v.expires),
                    ])
                    csv('用户', [
                      ['ID', '邮箱', '套餐', '状态', '已用字节', '总字节', '到期时间'],
                      ...rows,
                    ])
                  })
                }
              >
                导出筛选用户
              </button>
              <BatchMembers
                key={JSON.stringify(conditions)}
                more={!!data?.next}
                allMatches={allMatches}
                users={data?.members || []}
                done={() => load({ ...filter, after: '' })}
              />
            </SecondaryActions>
            {api.staff?.role === 'manager' && <AddUser done={() => load({ ...filter, after: '' })} />}
          </div>
        }
      >
        <FieldFilter
          fields={fields}
          initial={conditions}
          disabled={busy || (!data && !initialError)}
          apply={async (rows) => {
            await load(
              { query: '', state: '', after: '', conditions: encodeConditions(fields, rows) },
              true,
            )
            saveFilters(rows)
            chooseRecord('')
          }}
        />
        {data && (
          <div className="resultTotals">
            <span>
              {data.next ? '已加载' : '共'} {data.members.length} 人
            </span>
            {data.next && <span>导出全部筛选结果 · 批量默认仅限已加载用户</span>}
          </div>
        )}
        {!data ? (
          <p className="caption">{initialError ? '用户加载失败，请重新查询' : '正在加载…'}</p>
        ) : !data.members.length ? (
          <Empty>没有符合条件的账户</Empty>
        ) : (
          <AdminTable
            label="用户列表"
            items={data.members}
            rowKey={(v) => v.id}
            columns={[
              ['ID', (v) => v.member_no],
              [
                '邮箱',
                (v) => (
                  <div className="memberEmail">
                    <button
                      disabled={!!v.closed}
                      data-record={v.id}
                      title={v.email}
                      className="itemName"
                      onClick={() => inspect(v)}
                    >
                      {v.email}
                    </button>
                    {v.is_admin && <span className="recordBadge good">管理员</span>}
                    {v.is_staff && <span className="recordBadge">员工</span>}
                  </div>
                ),
              ],
              ['状态', (v) => <MemberStatus user={v} />],
              ['套餐', (v) => v.plan_name || v.plan || '—'],
              ['权限组', (v) => v.access || '跟随套餐'],
              [
                '流量用量',
                (v) => (
                  <span className={v.quota > 0 && v.usage >= v.quota ? 'danger' : undefined}>
                    {v.plan === '未开通' ? '—' : bytes(v.usage) + ' / ' + bytes(v.quota)}
                  </span>
                ),
              ],
              ['设备数', (v) => v.devices + ' / ' + v.limit],
              [
                '到期时间',
                (v) =>
                  v.expires ? (
                    <span className={v.expires <= now() ? 'danger' : undefined}>{at(v.expires)}</span>
                  ) : (
                    '尚未开通'
                  ),
              ],
              [
                '操作',
                (v) =>
                  v.closed ? (
                    '—'
                  ) : (
                    <div className="operatorActions">
                      {api.staff?.role === 'manager' && !v.is_admin && !v.is_staff && (
                        <button onClick={() => show({ user: v, kind: 'group' })}>编辑用户</button>
                      )}
                      {can('orders') && (
                        <button
                          onClick={() =>
                            visit('orders', {
                              member: v.member_no,
                              email: v.email,
                              trial: { plan: v.plan === '未开通' ? '' : v.plan },
                            })
                          }
                        >
                          分配订单
                        </button>
                      )}
                      {can('coupons') && (
                        <button onClick={() => visit('coupons', { email: v.email })}>发放优惠券</button>
                      )}
                      {!v.is_admin && !v.is_staff && (
                        <>
                          {api.staff?.role === 'manager' && (
                            <>
                              <button onClick={() => show({ user: v, kind: 'balance' })}>
                                调整余额
                              </button>
                              <button
                                disabled={!v.usage || v.expires <= now()}
                                onClick={() => show({ user: v, kind: 'reset' })}
                              >
                                重置流量
                              </button>
                            </>
                          )}
                          {!v.suspended && (
                            <button onClick={() => manage(v, 'signout')}>下线全部设备</button>
                          )}
                          <button onClick={() => manage(v, v.suspended ? 'restore' : 'suspend')}>
                            {v.suspended ? '恢复账户' : '停用账户'}
                          </button>
                          {api.staff?.role === 'manager' && (
                            <button className="danger" onClick={() => show({ user: v, kind: 'close' })}>
                              注销用户
                            </button>
                          )}
                        </>
                      )}
                    </div>
                  ),
              ],
            ]}
          />
        )}
        {data?.next && (
          <button
            className="full"
            disabled={busy}
            onClick={() => run(() => load({ ...filter, after: data.next }))}
          >
            加载更多
          </button>
        )}
      </Card>
      {detail && data && (
        <RecordDrawer
          items={data.members.filter((x) => !x.closed)}
          selected={detail}
          choose={inspect}
          id={(v) => v.id}
          title="用户详情"
        >
          <MemberDetails
            user={detail}
            manage={(mode) => manage(detail, mode)}
            key={detail.id + ':' + detail.revision}
            done={async () => {
              inspect(undefined)
              await load({ ...filter, after: '' })
            }}
          />
        </RecordDrawer>
      )}
      {special && (
        <AccountEdit
          {...special}
          close={() => show(undefined)}
          done={async () => {
            show(undefined)
            await load({ ...filter, after: '' })
          }}
        />
      )}
      {selection && (
        <Modal title={actions[mode]} locked={busy} close={() => pick(undefined)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const body: MemberAction = {
                action: mode,
                revision: selection.revision,
                reason: field(f, 'reason'),
                device: mode === 'revoke' ? field(f, 'device') : undefined,
              }
              await api.request('/v1/admin/members/' + selection.id + '/manage', body)
              pick(undefined)
              notify('账户状态已更新')
              await load({ ...filter, after: '' })
            })}
          >
            <strong>{selection.email}</strong>
            {mode === 'revoke' && <Activity key={selection.id} id={selection.id} choose />}
            <p className="caption">
              {selection.suspended
                ? '恢复后用户需要重新登录。'
                : mode === 'revoke'
                  ? '仅使所选设备下线，其他设备继续使用。'
                  : mode === 'signout'
                    ? '用户可立即重新登录，现有设备名额将全部释放。'
                    : '所有会话将失效，用户在恢复前无法登录。'}
            </p>
            <label>
              操作原因
              <textarea
                placeholder="请勿填写密码或其他敏感信息"
                name="reason"
                maxLength={100}
                required
              />
            </label>
            <button className={mode === 'restore' ? 'primary' : 'danger'} disabled={busy}>
              确认{actions[mode]}
            </button>
          </form>
        </Modal>
      )}
    </>
  )
}

function Activity({
  id,
  choose = false,
  orders = false,
}: {
  id: string
  choose?: boolean
  orders?: boolean
}) {
  const { data: v, message } = useLoad<MemberActivity>('/v1/admin/members/' + id + '/activity')
  const live = v?.devices.filter((d) => !d.revoked) ?? []
  return (
    <>
      {message ??
        (v && (
          <>
            {!choose && !orders && (
              <details open className="memberLog">
                <summary>
                  登记设备 {live.length} / {v.limit}　·　网页会话 {v.web}
                </summary>
                {v.devices.length === 0 && <p className="caption">无登记记录</p>}
                {v.devices.map((d) => (
                  <div key={d.id} className="memberEntry">
                    <span>
                      {d.name} · {d.platform || '平台未记录'} · {d.id.slice(-6)}
                      {d.last_seen ? ' · ' + at(d.last_seen) : ''}
                    </span>
                    <small>
                      {d.revoked
                        ? '已撤销'
                        : d.session_until > now()
                          ? '会话截至 ' + at(d.session_until)
                          : '无有效会话'}
                    </small>
                  </div>
                ))}
              </details>
            )}
            {orders && (
              <details open className="memberLog">
                <summary>近期订单（{v.orders.length}）</summary>
                {!v.orders.length && <p className="caption">近期无订单</p>}
                {v.orders.map((o) => (
                  <div key={o.id} className="memberEntry">
                    <span>
                      {orderKinds[o.kind || 'legacy']} · {label(o.state)} · {money(o.final ?? o.payable)}
                    </span>
                    <small>
                      {at(o.created)} · {o.order_no || o.id}
                    </small>
                  </div>
                ))}
              </details>
            )}
          </>
        ))}
      {choose && (
        <label>
          撤销设备
          <select required name="device" defaultValue="">
            <option value="" disabled>
              {live.length ? '选择一台设备' : '无可撤销的设备'}
            </option>
            {live.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name} · {d.id.slice(-6)}
              </option>
            ))}
          </select>
        </label>
      )}
    </>
  )
}

function MemberDetails({
  user,
  done,
  manage,
}: {
  user: MemberInfo
  done: () => Promise<void>
  manage: (mode: keyof typeof actions) => void
}) {
  const [tab, change] = useState('基本资料')
  const { visit, can } = useSpace()
  const { api, reload } = useApp()
  const { data, message } = useLoad<
    Pick<
      AccountLookup,
      | 'quota'
      | 'used'
      | 'member_bp'
      | 'referral_bp'
      | 'commission'
      | 'balance'
      | 'email'
      | 'plan'
      | 'plan_name'
      | 'expires'
    > &
      Pick<MemberInfo, 'suspended' | 'revision' | 'member_no'> & {
        override: string
        restriction: string
        nodes: {
          id: string
          name: string
          enabled: boolean
          available: boolean
          direct: boolean
          groups: string[]
        }[]
      }
  >('/v1/admin/members/' + encodeURIComponent(user.id) + '/entitlements')
  if (
    data &&
    (data.revision !== user.revision ||
      data.suspended !== user.suspended ||
      data.member_no !== user.member_no ||
      data.email !== user.email)
  )
    return <button onClick={reload}>用户已变化，刷新详情</button>
  return (
    <>
      <div className="drawerLead">
        <strong>{data?.email || user.email}</strong>
        <small>
          ID {user.member_no} ·{' '}
          <MemberStatus
            user={
              data
                ? {
                    ...user,
                    plan: data.plan,
                    expires: data.expires,
                    usage: data.used,
                    quota: data.quota,
                  }
                : user
            }
          />
        </small>
      </div>
      {message}
      {data && (
        <Metrics
          items={[
            ['套餐', data.plan_name || data.plan],
            ['剩余流量', data.plan === '未开通' ? '—' : bytes(Math.max(0, data.quota - data.used))],
            ['余额', money(data.balance)],
          ]}
        />
      )}
      <DetailTabs
        tabs={['基本资料', '套餐权益', '设备管理', '流量记录', '订单记录']}
        value={tab}
        select={change}
      />
      {data && tab === '套餐权益' && (
        <>
          <Line label="套餐">
            <span>
              {can('plans') && data.plan !== '未开通' ? (
                <button className="itemName" onClick={() => visit('plans', { id: data.plan })}>
                  {data.plan_name || data.plan}
                </button>
              ) : (
                data.plan_name || data.plan
              )}
              {data.plan !== '未开通' && (
                <small>到期时间　{data.expires ? at(data.expires) : '—'}</small>
              )}
            </span>
          </Line>
          {data.plan !== '未开通' && (
            <Line label="可用流量 / 总量">
              {bytes(Math.max(0, data.quota - data.used))} / {bytes(data.quota)}
            </Line>
          )}
          <Line label="访问来源">{data.override ? '指定权限组 · ' + data.override : '跟随套餐'}</Line>
          <details className="memberLog">
            <summary>
              实际可用节点 {data.restriction ? 0 : data.nodes.filter((l) => l.available).length} · 启用{' '}
              {data.nodes.filter((l) => l.enabled).length} · 授权 {data.nodes.length}
            </summary>
            {data.nodes.map((l) => (
              <div key={l.id} className="memberEntry">
                <span>
                  {can('lines') ? (
                    <button
                      className="itemName"
                      onClick={() => visit('lines', { filter: 'node', id: l.id })}
                    >
                      {l.name}
                    </button>
                  ) : (
                    l.name
                  )}
                  <small>
                    {data.override
                      ? '指定组 ' + data.override
                      : [l.direct ? '套餐直授' : '', ...l.groups].filter(Boolean).join(' · ')}
                  </small>
                </span>
                <span>
                  {data.restriction || (!l.enabled ? '未启用' : l.available ? '可下发' : '暂不可用')}
                </span>
              </div>
            ))}
          </details>
          {(data.restriction || !data.nodes.some((l) => l.available)) && (
            <p className="impact">
              {data.restriction ||
                (!data.nodes.length
                  ? '未授权节点'
                  : !data.nodes.some((l) => l.enabled)
                    ? '授权节点均未启用'
                    : '节点暂不可用，请检查入口与落地')}
            </p>
          )}
        </>
      )}
      {data && tab === '基本资料' && (
        <>
          <Line label="佣金">{money(data.commission)}</Line>
          <Line label="会员优惠 / 返佣">
            {data.member_bp / 100}% / {data.referral_bp / 100}%
          </Line>
          <h3>关联查询</h3>
          <div className="actions">
            {can('lines') && can('settings') && (
              <button onClick={() => visit('lines', { filter: 'delivery', member: user.member_no })}>
                下发预览
              </button>
            )}
            {can('campaigns') && (
              <button
                onClick={() =>
                  visit('campaigns', {
                    email: data.email,
                    trial: { plan: data.plan === '未开通' ? '' : data.plan },
                  })
                }
              >
                价格试算
              </button>
            )}
            {can('coupons') && (
              <button
                onClick={() =>
                  visit('coupons', { member: user.member_no, email: data.email, filter: 'records' })
                }
              >
                领用记录
              </button>
            )}

            {can('referrals') && (
              <button onClick={() => visit('referrals', { email: data.email })}>会员与邀请</button>
            )}

            {can('ledger') && (
              <button onClick={() => visit('ledger', { member: user.member_no, email: data.email })}>
                查询流水
              </button>
            )}
          </div>
        </>
      )}
      {data && tab === '基本资料' && api.staff?.role === 'manager' && !data.suspended && (
        <Rights user={user} done={done} />
      )}
      {data && tab === '设备管理' && (
        <>
          <Activity id={user.id} />
          {!user.is_staff && !user.is_admin && !data.suspended && (
            <div className="actions">
              <button disabled={!user.devices} onClick={() => manage('revoke')}>
                撤销单台设备
              </button>
              <button onClick={() => manage('signout')}>下线全部设备</button>
            </div>
          )}
        </>
      )}
      {data && tab === '流量记录' && <Traffic id={user.id} />}
      {data && tab === '订单记录' && (
        <>
          <Activity id={user.id} orders />
          {can('orders') && (
            <button onClick={() => visit('orders', { member: user.member_no, email: data.email })}>
              全部订单
            </button>
          )}
        </>
      )}
    </>
  )
}

function Traffic({ id }: { id: string }) {
  const { data, message } = useLoad<{
    quota: number
    used: number
    days: { day: string; up: number; down: number; billed: number }[]
  }>('/v1/admin/members/' + encodeURIComponent(id) + '/traffic')
  if (!data) return message
  return (
    <>
      <Line label="已用 / 剩余">
        {bytes(data.used)} / {bytes(Math.max(0, data.quota - data.used))}
      </Line>
      <small>近 30 天 · 按上报日期（UTC）汇总，含重置前的记录</small>
      {data.days.length ? (
        <AdminTable
          label="流量记录"
          items={data.days}
          rowKey={(v) => v.day}
          columns={[
            ['日期', (v) => v.day],
            ['上传', (v) => bytes(v.up)],
            ['下载', (v) => bytes(v.down)],
            ['计费', (v) => bytes(v.billed)],
          ]}
        />
      ) : (
        <Empty>暂无流量记录</Empty>
      )}
    </>
  )
}

function AccountEdit({
  user,
  kind,
  close,
  done,
}: {
  user: MemberInfo
  kind: 'group' | 'balance' | 'reset' | 'close'
  close: () => void
  done: () => Promise<void>
}) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const { data, message } = useLoad<
    MemberInfo & { balance: number; used: number; period: number; override: string }
  >('/v1/admin/members/' + encodeURIComponent(user.id) + '/entitlements')
  const [value, input] = useState(''),
    [sign, setSign] = useState(1)
  const amount =
    /^\d{1,7}(\.\d{1,2})?$/.test(value) && Number(value) <= 1000000 ? sign * cents(value) : 0
  const title = { group: '编辑用户', balance: '调整余额', reset: '重置流量', close: '注销用户' }[kind]
  return (
    <Modal title={title} locked={busy} close={close}>
      <strong>
        {user.email} · ID {user.member_no}
      </strong>
      {message}
      {data &&
        (data.revision !== user.revision || data.email !== user.email ? (
          <p>用户信息已变化，请刷新列表。</p>
        ) : (
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const reason = field(f, 'reason')
              if (kind === 'group' || kind === 'close') {
                if (kind === 'close' && field(f, 'confirm') !== user.email) {
                  notify('请准确输入用户邮箱', true)
                  return
                }
                const group = field(f, 'group')
                await api.request('/v1/admin/members/batch', {
                  action: kind,
                  group: group === ':default' ? '' : group,
                  reason,
                  members: [{ id: user.id, revision: user.revision }],
                })
              } else {
                await api.request('/v1/admin/members/' + encodeURIComponent(user.id) + '/adjust', {
                  action: kind,
                  reason,
                  revision: user.revision,
                  plan: data.plan,
                  period: data.period,
                  amount,
                  before: kind === 'balance' ? data.balance : data.used,
                })
              }
              notify(title + '成功')
              await done()
            })}
          >
            {kind === 'group' && (
              <>
                <Line label="当前权限组">{data.override || '跟随套餐'}</Line>
                <label>
                  修改权限组
                  <select name="group" defaultValue="" required>
                    <option disabled value="">
                      请选择
                    </option>
                    <option value=":default">跟随套餐</option>
                    <GroupOptions />
                  </select>
                </label>
                <small>指定权限组会覆盖套餐节点范围。后台身份请点击邮箱，在基本资料中设置。</small>
              </>
            )}
            {kind === 'balance' && (
              <>
                <label>
                  调整方式
                  <select value={sign} onChange={(e) => setSign(Number(e.target.value))}>
                    <option value="1">增加</option>
                    <option value="-1">扣减</option>
                  </select>
                </label>
                <label>
                  金额（元）
                  <input
                    required
                    type="number"
                    min="0.01"
                    max="1000000"
                    step="0.01"
                    value={value}
                    onChange={(e) => input(e.target.value)}
                  />
                </label>
                <Line label="余额变化">
                  {money(data.balance)} → {money(data.balance + amount)}
                </Line>
                <small>人工增加的余额不参与返佣，扣减时优先扣除此类余额。</small>
              </>
            )}
            {kind === 'reset' && (
              <>
                <Line label="已用流量">{bytes(data.used)} → 0 B</Line>
                <small>立即开启新的计量周期，原连接授权失效。历史计费记录与套餐到期时间保留。</small>
              </>
            )}
            {kind === 'close' && (
              <label>
                注销后无法恢复。请输入该用户的邮箱确认
                <input name="confirm" required autoComplete="off" />
              </label>
            )}
            <label>
              操作原因
              <input name="reason" required maxLength={100} />
            </label>
            {kind !== 'group' && (
              <label className="check" key={amount}>
                <input type="checkbox" required />
                已核对用户及变更内容
              </label>
            )}
            <EditorBar busy={busy}>
              <button
                className={kind === 'group' ? 'primary' : 'danger'}
                disabled={
                  busy ||
                  (kind === 'balance' && (!amount || data.balance + amount < 0)) ||
                  (kind === 'reset' && !data.used)
                }
              >
                确认{title}
              </button>
            </EditorBar>
          </form>
        ))}
    </Modal>
  )
}

function Rights({ user, done }: { user: MemberInfo; done: () => Promise<void> }) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [admin, setAdmin] = useState(user.is_admin)
  const [employee, setEmployee] = useState(user.is_staff)
  const own = api.staff?.email === user.email
  return (
    <form
      className="stack memberRights"
      onSubmit={submit(async () => {
        await api.request('/v1/admin/members/' + user.id + '/rights', {
          revision: user.revision,
          is_admin: admin,
          is_staff: employee,
        })
        notify(admin || employee ? '权限已保存，用户可使用原邮箱和密码登录后台' : '已取消后台登录权限')
        await done()
      })}
    >
      <h3>后台权限</h3>
      {user.pending_review && (
        <small role="status">
          {own || api.staff?.pending_review
            ? '该账号待复核，请由其他已审核管理员确认权限。'
            : '该账号待复核。请核对当前权限，确认后该用户需重新登录后台。'}
        </small>
      )}
      <label className="check">
        <input
          type="checkbox"
          role="switch"
          checked={admin}
          disabled={own || busy}
          onChange={(e) => setAdmin(e.target.checked)}
        />
        是否管理员
      </label>
      <label className="check">
        <input
          type="checkbox"
          role="switch"
          checked={employee}
          disabled={busy}
          onChange={(e) => setEmployee(e.target.checked)}
        />
        是否员工
      </label>
      <small>
        {admin
          ? '管理员可管理全部业务和用户权限。'
          : employee
            ? '员工可接待客服、管理普通用户、查看套餐和维护公告。'
            : '普通用户不能登录后台。'}
      </small>
      {(admin !== user.is_admin || employee !== user.is_staff || user.pending_review) && (
        <button
          disabled={
            busy || !!(user.pending_review && (admin || employee) && (own || api.staff?.pending_review))
          }
          className="primary"
        >
          {user.pending_review && admin === user.is_admin && employee === user.is_staff
            ? '确认现有权限并结束该用户的后台会话'
            : '保存权限并结束该用户的后台会话'}
        </button>
      )}
    </form>
  )
}
