import { useState } from 'react'
import type {
  MemberInfo,
  MemberPage,
  MemberFilter,
  MemberAction,
  MemberActivity,
} from './contracts'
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
import { Search } from 'lucide-react'
const actions = {
  suspend: '停用账户',
  restore: '恢复账户',
  signout: '下线所有设备',
  revoke: '撤销单台设备',
}
const status = (v: MemberInfo) =>
  v.closed ? '已注销' : v.suspended ? '已停用' : v.expires <= now() ? '未生效或过期' : '有效'
const filters = { active: '有效', expired: '未生效或过期', suspended: '已停用', closed: '已注销' }
export function Members({ inspect }: { inspect: (email: string) => Promise<void> }) {
  const { api, notify } = useApp()
  const { busy, run, submit } = useTask()
  const [data, set] = useState<MemberPage>()
  const [selection, pick] = useState<MemberInfo>()
  const [filter, search] = useState<MemberFilter>({ query: '', state: '', after: '' })
  const [mode, switchTo] = useState<keyof typeof actions>('suspend')
  const load = async (f: MemberFilter) => {
    const page = await api.request<MemberPage>('/v1/admin/members/search', f)
    search(f)
    set((old) =>
      f.after && old ? { members: old.members.concat(page.members), next: page.next } : page,
    )
  }
  return (
    <>
      <Card title="账户目录">
        <form
          className="memberSearch"
          onSubmit={submit((f) =>
            load({ query: field(f, 'keyword'), state: field(f, 'state'), after: '' }),
          )}
          onChange={() => set(undefined)}
        >
          <input
            aria-label="搜索邮箱或编号"
            name="keyword"
            placeholder="邮箱关键字或账户编号"
            disabled={busy}
          />
          <select aria-label="账户状态" name="state" disabled={busy}>
            <option value="">所有状态</option>
            {Object.entries(filters).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          <button disabled={busy}>
            <Search />
            查询目录
          </button>
        </form>
        {data &&
          (!data.members.length ? (
            <Empty>没有符合条件的账户</Empty>
          ) : (
            data.members.map((v) => (
              <article className="operatorRow personRow" key={v.id}>
                <div>
                  <strong>{v.email}</strong>
                  <div className="caption">
                    {status(v)} · {v.plan} · {v.devices} 台设备
                  </div>
                </div>
                {!v.closed && (
                  <div className="operatorActions">
                    <button
                      className="ghost"
                      disabled={busy}
                      onClick={() => run(() => inspect(v.email))}
                    >
                      详情
                    </button>
                    <button
                      disabled={busy}
                      onClick={() => {
                        switchTo(v.suspended ? 'restore' : 'suspend')
                        pick(v)
                      }}
                    >
                      管理账户
                    </button>
                  </div>
                )}
              </article>
            ))
          ))}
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
              set(undefined)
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
              <select
                value={mode}
                onChange={(e) => switchTo(e.target.value as keyof typeof actions)}
              >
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
                    {d.name} · {d.id.slice(-6)}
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
                    {label(o.state)} · {money(o.payable)}
                  </span>
                  <small>
                    {at(o.created)} · {o.id}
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
