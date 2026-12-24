import { RegistrationButton } from './registration'
import { SecondaryActions } from './list-tools'
import { AddUser, csv, BatchMembers } from './admin-actions'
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
import { FieldFilter, type Fields, encodeConditions, dateConditions, yesNo } from './field-filter'
import { useQuery, useSpace, RecordDrawer } from './workspace'
import type { AccountLookup } from './contracts'

const actions = {
  suspend: '停用账户',
  restore: '恢复账户',
  signout: '下线所有设备',
  revoke: '撤销单台设备',
}
const status = (v: MemberInfo) =>
  v.closed ? '已注销' : v.suspended ? '已停用' : v.expires <= now() ? '未生效或过期' : '有效'
const filters = { active: '有效', expired: '未生效或过期', suspended: '已停用', closed: '已注销' }
export function Members() {
  const { target } = useSpace()
  const [detail, inspect] = useState<MemberInfo>()
  const plans = useLoad<{ plan: string; name: string }[]>('/v1/admin/catalog')
  const fields: Fields = {
    email: ['邮箱', 'text'],
    id: ['用户ID', 'number'],
    state: ['账户状态', filters],
    plan: ['所属套餐', Object.fromEntries((plans.data || []).map((p) => [p.plan, p.name]))],
    group: ['权限组', 'text'],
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
  const { api, notify } = useApp()
  const { busy, run, submit } = useTask()
  const [data, set] = useState<MemberPage>()
  const [selection, pick] = useState<MemberInfo>()
  const [filter, search] = useState<MemberFilter>({
    query: initial,
    state: '',
    after: '',
    since: target.from,
    before: target.until,
    open: narrowed,
  })
  const [mode, switchTo] = useState<keyof typeof actions>('suspend')
  const load = async (f: MemberFilter & { conditions?: ReturnType<typeof encodeConditions> }) => {
    const page = await api.request<MemberPage>('/v1/admin/members/search', f)
    search(f)
    set((old) =>
      f.after && old ? { members: old.members.concat(page.members), next: page.next } : page,
    )
  }
  const [initialError, fail] = useState(false)
  useEffect(() => {
    let live = true
    api
      .request<MemberPage>('/v1/admin/members/search', {
        query: initial,
        state: '',
        after: '',
        since: target.from,
        before: target.until,
        open: narrowed,
      })
      .then((page) => {
        if (live) set(page)
      })
      .catch(() => {
        if (live) fail(true)
      })
    return () => {
      live = false
    }
  }, [api, initial, target, narrowed])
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
                onClick={() =>
                  run(async () => {
                    const rows = []
                    let after = ''
                    do {
                      const p: MemberPage = await api.request('/v1/admin/members/search', {
                        ...filter,
                        after,
                      })
                      rows.push(
                        ...p.members.map((v) => [
                          v.member_no,
                          v.email,
                          v.plan_name,
                          status(v),
                          v.usage,
                          v.quota,
                          at(v.expires),
                        ]),
                      )
                      after = p.next || ''
                    } while (after)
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
                more={!!data?.next}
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
          initial={[
            ...(initial ? [{ field: 'email', op: 'contains', value: initial }] : []),
            ...(narrowed ? [{ field: 'state', op: '!=', value: 'closed' }] : []),
            ...dateConditions('registered', target.from, target.until),
          ]}
          disabled={busy || (!data && !initialError)}
          apply={(rows) =>
            load({ query: '', state: '', after: '', conditions: encodeConditions(fields, rows) })
          }
        />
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
              [
                '状态',
                (v) => (
                  <span
                    className={
                      'recordBadge ' +
                      (v.closed ? '' : v.suspended ? 'warn' : v.expires > now() ? 'good' : '')
                    }
                  >
                    {status(v)}
                  </span>
                ),
              ],
              ['套餐', (v) => v.plan_name || v.plan || '—'],
              ['权限组', (v) => v.access || '跟随套餐'],
              [
                '流量用量',
                (v) => (
                  <span className={v.quota > 0 && v.usage >= v.quota ? 'danger' : undefined}>
                    {bytes(v.usage)} / {bytes(v.quota)}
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
                      <button className="ghost" disabled={busy} onClick={() => inspect(v)}>
                        详情
                      </button>
                      <button
                        disabled={busy || v.is_admin || v.is_staff}
                        onClick={() => {
                          switchTo(v.suspended ? 'restore' : 'suspend')
                          pick(v)
                        }}
                      >
                        管理账户
                      </button>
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
          {api.staff?.role === 'manager' && !detail.suspended && (
            <Rights
              key={detail.id + detail.revision}
              user={detail}
              done={async () => {
                inspect(undefined)
                await load({ ...filter, after: '' })
              }}
            />
          )}
          <MemberDetails user={detail} key={detail.id} />
        </RecordDrawer>
      )}
      {selection && (
        <Modal title="管理账户" locked={busy} close={() => pick(undefined)}>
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
            <Line label="当前状态">{status(selection)}</Line>
            <Line label="到期时间">{selection.expires ? at(selection.expires) : '尚未开通'}</Line>
            <Activity key={selection.id} id={selection.id} choose={mode === 'revoke'} />
            <label>
              操作
              <select value={mode} onChange={(e) => switchTo(e.target.value as keyof typeof actions)}>
                {Object.entries(actions)
                  .filter(([k]) => selection.suspended === (k === 'restore'))
                  .map(([k, v]) => (
                    <option key={k} value={k}>
                      {v}
                    </option>
                  ))}
              </select>
            </label>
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

function Activity({ id, choose }: { id: string; choose: boolean }) {
  const { data: v, message } = useLoad<MemberActivity>('/v1/admin/members/' + id + '/activity')
  const live = v?.devices.filter((d) => !d.revoked) ?? []
  return (
    <>
      {message ??
        (v && (
          <>
            <Line label="已用流量">
              {bytes(v.usage)} / {bytes(v.quota)}
            </Line>
            <details className="memberLog">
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
            <details className="memberLog">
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

function MemberDetails({ user }: { user: MemberInfo }) {
  const { visit, can } = useSpace()
  const { data, message } = useQuery<AccountLookup>('/v1/admin/lookup', { email: user.email })
  return (
    <>
      <div className="drawerLead">
        <strong>{user.email}</strong>
        <small>ID {user.member_no}</small>
      </div>
      <Line label="当前状态">{status(user)}</Line>
      <Line label="套餐">
        {user.plan || '未开通'} · {user.expires ? at(user.expires) : '—'}
      </Line>
      {message}
      {data && (
        <>
          <Line label="余额 / 佣金">
            {money(data.balance)} / {money(data.commission)}
          </Line>
          <Line label="会员优惠 / 返佣">
            {data.member_bp / 100}% / {data.referral_bp / 100}%
          </Line>
          <div className="actions">
            {can('coupons') && (
              <button className="primary" onClick={() => visit('coupons', { email: user.email })}>
                发放优惠券
              </button>
            )}
            {can('referrals') && (
              <button onClick={() => visit('referrals', { email: user.email })}>会员与邀请</button>
            )}
            {can('orders') && (
              <button onClick={() => visit('orders', { email: user.email })}>全部订单</button>
            )}
            {can('ledger') && (
              <button onClick={() => visit('ledger', { email: user.email })}>查询流水</button>
            )}
          </div>
        </>
      )}
      <Activity id={user.id} choose={false} />
    </>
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
          ? '管理员可管理全部业务和用户权限。'
          : employee
            ? '员工可接待客服、管理普通用户、查看套餐和维护公告。'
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
