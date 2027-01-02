import { deviceStates, vpnStates } from './device-status'
import { Traffic } from './traffic'
import { MemberLimits, readLimits, sourceOf, type Limits } from './member-limits'
import { bandwidth } from './bandwidth'
import { EditorBar } from './ui'
import { Metrics, DetailTabs } from './detail'
import { usePageState } from './page-state'
import { RegistrationButton } from './registration'
import { RowActions, SecondaryActions } from './list-tools'
import { AddUser, csv, BatchMembers, GroupOptions } from './admin-actions'
import { cents } from './ui'
import { orderKinds } from './commerce'
import { AdminTable } from './admin-table'
import { useEffect, useState } from 'react'
import type { MemberInfo, MemberPage, MemberFilter, MemberAction, MemberActivity } from './contracts'
import {
  at,
  bytes,
  deviceTime,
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
  revoke: '移除单台设备',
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
  const { target, can, visit, page } = useSpace()
  const sending = page === 'noticeBroadcast'
  const [special, show] = useState<{ user: MemberInfo; kind: 'group' | 'balance' | 'reset' }>()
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
    access_no: ['指定权限组ID', 'number'],
    admin: ['管理员', yesNo],
    staff: ['员工', yesNo],
    user: ['普通用户', yesNo],
    quota: ['总流量（GB）', 'number'],
    used: ['已用流量（GB）', 'number'],
    remaining: ['剩余流量（GB）', 'number'],
    devices: ['设备数', 'number'],
    limit: ['设备限制', 'number'],
    bandwidth: ['单设备带宽（Mbps）', 'number'],
    balance: ['余额（元）', 'number'],
    commission: ['佣金（元）', 'number'],
    custom: ['有独立权益', yesNo],
    held: ['保留原套餐权益', yesNo],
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
  const [deleting, setDeleting] = useState<MemberInfo>()
  function deleteButton(v: MemberInfo) {
    if (
      sending ||
      api.staff?.role !== 'manager' ||
      v.is_admin ||
      v.is_staff ||
      v.email === api.staff.email
    )
      return null
    return (
      <button type="button" className="danger" onClick={() => setDeleting(v)}>
        删除用户
      </button>
    )
  }
  const [matchAny, setAny] = usePageState('matchAny', false)
  const [conditions, saveFilters] = usePageState<Condition[]>('filters', () => [
    ...(target.id && (target.filter === 'access_no' || target.filter === 'plan')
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
  const filter = {
    matchAny,
    query: '',
    state: '',
    after: '',
    conditions: encodeConditions(fields, conditions),
  }
  const [mode, switchTo] = useState<keyof typeof actions>('suspend')
  const load = async (
    f: MemberFilter & { matchAny?: boolean; conditions?: ReturnType<typeof encodeConditions> },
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
  const exportAction = (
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
            v.expires === 253402271999 ? '长期有效' : at(v.expires),
          ])
          csv('用户', [['ID', '邮箱', '套餐', '状态', '已用字节', '总字节', '到期时间'], ...rows])
        })
      }
    >
      导出筛选用户
    </button>
  )
  const batchAction = (
    <BatchMembers
      sending={sending}
      key={JSON.stringify([matchAny, conditions])}
      filter={filter}
      more={!!data?.next}
      allMatches={allMatches}
      users={data?.members || []}
      done={() => load({ ...filter, after: '' })}
    />
  )
  return (
    <>
      <Card
        title={sending ? '群发消息' : '用户管理'}
        extra={
          <div className="actions">
            {!sending && <RegistrationButton />}
            {sending ? (
              <>
                <RowActions label="更多" secondary>
                  {can('noticeHistory') && (
                    <button onClick={() => visit('noticeHistory')}>查看发送记录</button>
                  )}
                  {can('library') && <button onClick={() => visit('library')}>发布营销公告</button>}
                  {exportAction}
                </RowActions>
                {batchAction}
              </>
            ) : (
              <SecondaryActions>
                {exportAction}
                {batchAction}
              </SecondaryActions>
            )}
            {!sending && api.staff?.role === 'manager' && (
              <AddUser done={() => load({ ...filter, after: '' })} />
            )}
          </div>
        }
      >
        <FieldFilter
          result={data && (data.next ? '已加载 ' : '共 ') + data.members.length + ' 人'}
          fields={fields}
          initial={conditions}
          matchAny={matchAny}
          disabled={busy || (!data && !initialError)}
          apply={async (rows, either) => {
            await load(
              {
                query: '',
                state: '',
                after: '',
                matchAny: either,
                conditions: encodeConditions(fields, rows),
              },
              true,
            )
            saveFilters(rows)
            setAny(either)
            chooseRecord('')
          }}
        />
        {data?.next && <small>导出全部筛选结果 · 批量默认仅限已加载用户</small>}
        {!data ? (
          <p className="caption">{initialError ? '用户加载失败，请重新查询' : '正在加载…'}</p>
        ) : !data.members.length ? (
          <Empty>没有符合条件的账户</Empty>
        ) : (
          <AdminTable
            label="用户列表"
            secondary={['ID', '设备数']}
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
              [
                '套餐',
                (v) => (
                  <span>
                    {v.plan_name || v.plan || '—'}
                    {v.access && <small>指定权限组 · {v.access}</small>}
                  </span>
                ),
              ],
              [
                '剩余流量 / 总量',
                (v) => (
                  <span className={v.quota > 0 && v.usage >= v.quota ? 'danger' : undefined}>
                    {v.plan === '未开通'
                      ? '—'
                      : bytes(Math.max(0, v.quota - v.usage)) + ' / ' + bytes(v.quota)}
                  </span>
                ),
              ],
              ['设备数', (v) => v.devices + ' / ' + (v.limit === 0 ? '不限' : v.limit)],
              [
                '到期时间',
                (v) =>
                  v.expires ? (
                    <span className={v.expires <= now() ? 'danger' : undefined}>{v.expires === 253402271999 ? '长期有效' : at(v.expires)}</span>
                  ) : (
                    '尚未开通'
                  ),
              ],
              [
                '操作',
                (v) =>
                  v.closed ? (
                    deleteButton(v)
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
                          {deleteButton(v)}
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
      {deleting && (
        <Modal title="删除用户" locked={busy} close={() => setDeleting(undefined)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/members/' + deleting.id + '/delete', {
                revision: deleting.revision,
                confirm_id: field(f, 'confirm_id'),
                reason: field(f, 'reason'),
              })
              setDeleting(undefined)
              set(
                (page) => page && { ...page, members: page.members.filter((v) => v.id !== deleting.id) },
              )
              notify('已删除用户')
              await load(filter)
            })}
          >
            <strong>
              {deleting.closed ? '已注销用户' : deleting.email} · ID {deleting.member_no}
            </strong>
            <p className="danger">
              删除后无法恢复。{!deleting.closed && '所有设备将下线，账户资料将匿名化。'}
              用户将从列表移除，订单、资金流水和审计记录保留。
            </p>
            <label>
              输入用户 ID {deleting.member_no} 确认删除
              <input
                name="confirm_id"
                inputMode="numeric"
                autoComplete="off"
                pattern={String(deleting.member_no)}
                title="请输入上方显示的用户 ID"
                required
              />
            </label>
            <label>
              删除原因
              <textarea
                name="reason"
                placeholder="请勿填写密码或其他敏感信息"
                maxLength={100}
                required
              />
            </label>
            <button className="danger" disabled={busy}>
              确认删除用户
            </button>
          </form>
        </Modal>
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
                  ? '选中设备将退出登录并释放一个名额，其他设备不受影响。'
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
  const removed = v?.devices.filter((d) => d.revoked) ?? []
  return (
    <>
      {message ??
        (v && (
          <>
            {!choose && !orders && (
              <>
                <details open className="memberLog">
                  <summary>
                    有效设备 {live.length} / {v.limit === 0 ? '不限' : v.limit} · 在线{' '}
                    {live.filter((d) => d.state === 'online').length} · 网页会话 {v.web}
                  </summary>
                  {!live.length && <p className="caption">暂无有效设备</p>}
                  {live.map((d) => (
                    <div key={d.id} className="memberEntry">
                      <span>
                        <strong>{d.name}</strong> · #{d.id.slice(-8)}
                        <small>
                          {d.platform || '平台未记录'} {d.os_version}
                          {d.version && ' · ' + d.version + (d.build ? ' (' + d.build + ')' : '')}
                        </small>
                        {!!d.last_online && <small>最近在线 {deviceTime(d.last_online)}</small>}
                        {(d.location || d.isp) && (
                          <small>
                            最近网络 {[d.location, d.isp].filter(Boolean).join(' · ')}
                            {d.located_at ? ' · ' + deviceTime(d.located_at) : ''}
                          </small>
                        )}
                      </span>
                      <span>
                        <strong>{deviceStates[d.state || 'offline']}</strong>
                        <small>{vpnStates[d.vpn_state || 'unknown']}</small>
                        {d.session_until > 0 && <small>会话截至 {deviceTime(d.session_until)}</small>}
                      </span>
                    </div>
                  ))}
                  {live.some((d) => d.located_at) && (
                    <small className="caption">
                      归属地为 IP 估算结果 ·{' '}
                      <a href="https://db-ip.com/" target="_blank" rel="noreferrer">
                        IP by DB-IP
                      </a>
                    </small>
                  )}
                </details>
                {!!removed.length && (
                  <details className="memberLog">
                    <summary>已移除设备 {removed.length} · 近 90 天 · 不占名额</summary>
                    {removed.map((d) => (
                      <div key={d.id} className="memberEntry">
                        <span>
                          <strong>{d.name}</strong> · #{d.id.slice(-8)}
                        </span>
                        <small>{d.removed_at ? '移除于 ' + deviceTime(d.removed_at) : '已移除'}</small>
                      </div>
                    ))}
                  </details>
                )}
              </>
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
          移除设备
          <select required name="device" defaultValue="">
            <option value="" disabled>
              {live.length ? '选择一台设备' : '无可移除的设备'}
            </option>
            {live.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name} · #{d.id.slice(-8)} · {deviceStates[d.state || 'offline']}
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
      | 'bandwidth_mbps'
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
      Pick<MemberInfo, 'suspended' | 'revision' | 'member_no'> &
      Limits & {
        override: string
        groups_held?: boolean
        held_group_names?: string
        device_limit: number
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
                <small>到期时间　{data.expires === 253402271999 ? '长期有效' : data.expires ? at(data.expires) : '—'}</small>
              )}
            </span>
          </Line>
          {data.plan !== '未开通' && (
            <>
              <Line label="可用流量 / 总量">
                <span>
                  {bytes(Math.max(0, data.quota - data.used))} / {bytes(data.quota)}
                  <small>
                    {sourceOf(data, 'quota')} · 套餐基准 {bytes(data.base_quota)}
                  </small>
                </span>
              </Line>
              <Line label="设备上限">
                <span>
                  {data.device_limit} 台
                  <small>
                    {sourceOf(data, 'devices')} · 套餐基准 {data.base_devices} 台
                  </small>
                </span>
              </Line>
              <Line label="单设备带宽">
                <span>
                  {bandwidth(data.bandwidth_mbps)}
                  <small>
                    {sourceOf(data, 'bandwidth')} · 套餐基准 {bandwidth(data.base_bandwidth)}
                  </small>
                </span>
              </Line>
            </>
          )}
          <Line label="访问来源">
            {data.override
              ? '指定权限组 · ' + data.override
              : data.groups_held
                ? '保留原权限组 · ' + (data.held_group_names || '无')
                : data.plan === '未开通'
                  ? '未开通套餐'
                  : '跟随套餐'}
          </Line>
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
                移除单台设备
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

function AccountEdit({
  user,
  kind,
  close,
  done,
}: {
  user: MemberInfo
  kind: 'group' | 'balance' | 'reset'
  close: () => void
  done: () => Promise<void>
}) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const { data, message } = useLoad<
    MemberInfo &
      Limits & {
        balance: number
        used: number
        period: number
        override: string
        groups_held?: boolean
        held_group_names?: string
      }
  >('/v1/admin/members/' + encodeURIComponent(user.id) + '/entitlements')
  const [value, input] = useState(''),
    [sign, setSign] = useState(1)
  const amount =
    /^\d{1,7}(\.\d{1,2})?$/.test(value) && Number(value) <= 1000000 ? sign * cents(value) : 0
  const title = { group: '编辑用户', balance: '调整余额', reset: '重置流量' }[kind]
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
              if (kind === 'group') {
                const group = field(f, 'group')
                const limits = readLimits(f)
                if (!group && !limits) {
                  notify('请选择要修改的权限组或权益', true)
                  return
                }
                await api.request('/v1/admin/members/batch', {
                  action: group ? 'group' : 'limits',
                  limits,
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
                <Line label="当前权限组">
                  {data.override ||
                    (data.groups_held
                      ? '保留原权限组 · ' + (data.held_group_names || '无')
                      : '跟随套餐')}
                </Line>
                <label>
                  修改权限组
                  <select name="group" defaultValue="">
                    <option value="">不修改</option>
                    <option value=":default">跟随套餐</option>
                    <GroupOptions />
                  </select>
                </label>
                <small>指定权限组会覆盖套餐节点范围。后台身份请点击邮箱，在基本资料中设置。</small>
                {data.plan !== '未开通' && <MemberLimits data={data} />}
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
          ? '管理员可管理全部业务和用户权限，查看全部客服会话及客户资料。'
          : employee
            ? '员工可使用客服工作台和快捷回复，只能查看自己接待中的客户资料。'
            : '普通用户不能登录后台。'}
      </small>
      {(admin !== user.is_admin || employee !== user.is_staff) && (
        <button disabled={busy} className="primary">
          保存权限并结束该用户的后台会话
        </button>
      )}
    </form>
  )
}
