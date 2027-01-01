import { useEffect, useRef, useState } from 'react'
import { ShieldCheck, RefreshCw } from 'lucide-react'
import { describe, key } from './api'
import type { Thread, AssistEvent as Event, AssistGrant as Grant, AssistState as Snapshot } from './contracts'
import { Card, Empty, Modal, useApp, useTask } from './ui'
import { timestamp } from './operators'
import { webText as tr } from './web-language'
import './remote-assistance.css'

type Titled = { title: string; title_en: string }
const active = (g: Grant) => ['pending', 'later', 'granted'].includes(g.state)
const title = (x: Titled) => tr(x.title, x.title_en)
const scopes = [
  ['basic', '基础诊断', '核对套餐、配置和连接状态', ''],
  ['deep', '深入诊断', '增加 DNS、线路握手与最近 30 分钟的脱敏事件', ''],
  ['repair', '刷新线路列表', '仅刷新列表，保留当前选择', 'refresh_routes'],
  ['repair', '恢复自动选线', '仅清除失效的手动选择，下次连接生效', 'reset_selection'],
] as const

function Events({ events = [] }: { events?: Event[] }) {
  return (
    <ol className="assistTimeline">
      {events.map((e, i) => (
        <li key={i}>
          <span>{title(e)}</span>
          <small>{timestamp(e.at)}</small>
        </li>
      ))}
    </ol>
  )
}

export function AssistanceButton({
  t,
  member = false,
  revision = 0,
}: {
  t: Thread
  member?: boolean
  revision?: number
}) {
  const { api, notify } = useApp()
  const [open, setOpen] = useState(false)
  const [data, set] = useState<Snapshot>()
  const [target, select] = useState('')
  const [issue, fail] = useState('')
  const [serial, reload] = useState(0)
  const { busy, run } = useTask()
  const generation = useRef(0)
  const base = member ? '/v1/support/assist' : '/v1/admin/support/' + t.id + '/assist'
  const request = (input: Record<string, unknown>) =>
    api.request<Snapshot>(base, { ...(member ? { thread: t.id } : {}), round: t.round, ...input })
  useEffect(() => {
    if ((!open && !member) || busy) return
    const current = ++generation.current
    let loading = false
    async function read() {
      if (loading || document.hidden) return
      loading = true
      try {
        const next = await request({ action: 'state' })
        if (generation.current !== current) return
        set(next)
        fail('')
        const devices = next.devices ?? []
        select((previous) =>
          devices.some((d) => d.target === previous)
            ? previous
            : devices.length === 1
              ? devices[0].target
              : '',
        )
      } catch (e) {
        if (generation.current === current) {
          set(undefined)
          fail(describe(e))
        }
      } finally {
        loading = false
      }
    }
    void read()
    const timer = open ? window.setInterval(read, 6500) : undefined
    document.addEventListener('visibilitychange', read)
    return () => {
      generation.current++
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', read)
    }
  }, [api, base, t.id, t.round, member, open, revision, serial, busy])
  if (member && !open && !data?.grants?.length) return null
  const grants = data?.grants?.filter(active) ?? []
  const devices = data?.devices ?? []
  const tasks = data?.tasks ?? []
  const mutate = (action: string, fields: Record<string, unknown>) =>
    run(async () => {
      generation.current++
      const next = await request({ action, ...fields })
      set(next)
      fail('')
      if (action === 'request') notify('请求已发送，请等待用户在目标设备上确认。')
    })
  const label = tr('远程协助', 'Remote assistance')
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        <ShieldCheck />
        {label}
      </button>
      {open && (
        <Modal title={label} drawer locked={busy} close={() => setOpen(false)}>
          <div className="assistPane stack">
            <div className="actions">
              <button type="button" disabled={busy} onClick={() => reload((n) => n + 1)}>
                <RefreshCw />
                {tr('刷新', 'Refresh')}
              </button>
              {data && <small>{timestamp(data.now)}</small>}
            </div>
            {issue && <p role="alert">{issue}</p>}
            {!data && !issue && <small role="status">{tr('正在同步…', 'Syncing…')}</small>}
            {!member &&
              data &&
              (devices.length ? (
                <section className="stack">
                  <label>
                    协助设备
                    <select
                      value={target}
                      disabled={busy}
                      onChange={(event) => select(event.currentTarget.value)}
                    >
                      <option value="">选择需要排查的设备</option>
                      {devices.map((d) => (
                        <option value={d.target} key={d.target}>
                          {d.platform} · {d.target.slice(0, 6)}　最近在线 {timestamp(d.seen)}
                        </option>
                      ))}
                    </select>
                  </label>
                  <small>
                    {!data.scopes?.length
                      ? '管理员已暂停远程协助。'
                      : '接手后需重新授权。每次修复均需单独确认，只在所选设备上执行。'}
                  </small>
                  {scopes.map(([scope, label, hint, operation]) => (
                    <div className="assistRow" key={operation || scope}>
                      <div>
                        <strong>{label}</strong>
                        <small>{hint}</small>
                      </div>
                      <button
                        type="button"
                        disabled={
                          !target ||
                          !data.scopes?.includes(scope) ||
                          busy ||
                          grants.some(
                            (g) => g.target === target && (g.state !== 'granted' || g.scope === scope),
                          )
                        }
                        onClick={() =>
                          mutate('request', {
                            key: key(),
                            scope,
                            target,
                            ...(operation ? { operation } : {}),
                          })
                        }
                      >
                        请求授权
                      </button>
                    </div>
                  ))}
                </section>
              ) : (
                <Empty>请用户在需要排查的设备上打开在线客服，使用支持远程协助的新版客户端。</Empty>
              ))}
            {member && grants.length > 0 && (
              <small>
                {tr(
                  '请在目标设备上确认请求，您也可以在这里撤销。',
                  'Confirm in the selected app. You can revoke access here.',
                )}
              </small>
            )}
            {grants.map((g) => (
              <section className="stack" key={g.id}>
                <strong>
                  {g.name} · {g.target.slice(0, 6)} · {title(g)}
                </strong>
                <small>{tr(g.explanation, g.explanation_en)}</small>
                <small>
                  {tr('有效期至', 'Expires')} {timestamp(g.expires)}
                </small>
                <div className="actions">
                  {!member && g.state === 'granted' && g.scope !== 'repair' && (
                    <button
                      type="button"
                      disabled={
                        busy ||
                        tasks.some(
                          (j) =>
                            j.request === g.id &&
                            (['queued', 'running'].includes(j.state) || data!.now - j.created < 15),
                        )
                      }
                      onClick={() => mutate('run', { request: g.id, key: key() })}
                    >
                      重新诊断
                    </button>
                  )}
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => mutate(member ? 'revoke' : 'cancel', { request: g.id })}
                  >
                    {tr('停止协助', 'Stop assistance')}
                  </button>
                </div>
              </section>
            ))}
            {tasks.map((j, i) => (
              <details key={j.id} open={i === 0}>
                <summary>
                  {j.source && <>{j.source} · </>}
                  {title(j)} · {timestamp(j.created)}
                </summary>
                {j.detail && <p className="assistResult">{tr(j.detail, j.detail_en || j.detail)}</p>}
              </details>
            ))}
            {!!data?.events?.length && (
              <section>
                <strong>{tr('协助记录', 'Activity')}</strong>
                <Events events={data.events} />
              </section>
            )}
          </div>
        </Modal>
      )}
    </>
  )
}

type Policy = {
  revision: number
  enabled: boolean
  ai: boolean
  deep: boolean
  repair: boolean
  log_days: number
  report_days: number
  audit_days: number
}
type Center = {
  policy: Policy
  events?: Event[]
  incidents?: { issue: string; server?: string; affected: number; latest: number }[]
}
const problems: Record<string, string> = {
  dns: '域名解析失败',
  panel: '业务接口异常',
  service: '线路服务异常',
  handshake: '线路握手失败',
}
const center = '/v1/admin/assistance'
const limits = [
  ['log_days', '脱敏事件', 7],
  ['report_days', '诊断报告', 30],
  ['audit_days', '操作记录', 180],
] as const
const switches = [
  ['enabled', '开启设备协助'],
  ['ai', '允许智能客服主动申请授权'],
  ['deep', '允许深入诊断'],
  ['repair', '允许单次修复'],
] as const

export function AssistanceCenter() {
  const { api, notify } = useApp()
  const [snapshot, set] = useState<Center>()
  const [editing, edit] = useState<Policy>()
  const [filter, choose] = useState('')
  const [issue, fail] = useState('')
  const [reload, again] = useState(0)
  const { busy, run } = useTask()
  useEffect(() => {
    let alive = true
    api
      .request<Center>(center)
      .then((v) => {
        if (alive) {
          set(v)
          fail('')
        }
      })
      .catch((e) => {
        if (alive) fail(describe(e))
      })
    return () => {
      alive = false
    }
  }, [api, reload])
  const p = snapshot?.policy
  const rows = (snapshot?.events ?? []).filter((e) => !filter || (e.operation || e.scope) === filter)
  return (
    <div className="stack assistCenter">
      <Card
        title="远程协助"
        extra={
          <div className="actions">
            <button type="button" onClick={() => again((n) => n + 1)} disabled={busy}>
              刷新
            </button>
            <button type="button" className="primary" onClick={() => edit(p)} disabled={!p}>
              协助设置
            </button>
          </div>
        }
      >
        {issue && <p role="alert">{issue}</p>}
        {p && (
          <dl className="assistPolicy">
            {switches.map(([k, name]) => (
              <div key={k}>
                <dt>{name.replace(/^(开启|允许)/, '')}</dt>
                <dd data-on={p.enabled && p[k]}>{p.enabled && p[k] ? '开启' : '关闭'}</dd>
              </div>
            ))}
          </dl>
        )}
        <small>请在接待会话或客户资料中发起协助。只有获准接待的客服可以查看诊断明细。</small>
      </Card>
      {!!snapshot?.incidents?.length && (
        <Card title="集中异常">
          <p className="assistHint">
            近 15 分钟内，至少 3 个账号的最近一次检查出现相同异常。请结合节点状态复核。
          </p>
          {snapshot.incidents.map((v, i) => (
            <div className="assistRow" key={i}>
              <div>
                <strong>
                  {v.server || '服务整体'} · {problems[v.issue] || v.issue}
                </strong>
                <small>{timestamp(v.latest)}</small>
              </div>
              <strong>{v.affected} 个账号</strong>
            </div>
          ))}
        </Card>
      )}
      <Card
        title="最近协助记录"
        extra={
          <select aria-label="操作类型" value={filter} onChange={(e) => choose(e.currentTarget.value)}>
            <option value="">全部操作</option>
            {scopes.map(([id, name, , op]) => (
              <option key={op || id} value={op || id}>
                {name}
              </option>
            ))}
          </select>
        }
      >
        {!rows.length ? (
          <Empty>暂无协助记录</Empty>
        ) : (
          <div className="tableWrap">
            <table className="assistAudit">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>请求编号</th>
                  <th>操作记录</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((e, i) => (
                  <tr key={i}>
                    <td>{timestamp(e.at)}</td>
                    <td>
                      <span className="assistRequestLabel">请求编号 </span>
                      {e.request}
                    </td>
                    <td>{e.title}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {editing && (
        <Modal title="协助设置" drawer locked={busy} close={() => edit(undefined)}>
          <form
            className="stack"
            onSubmit={(e) => {
              e.preventDefault()
              run(async () => {
                const updated = await api.request<Center>(center, editing)
                set(updated)
                edit(undefined)
                notify('协助设置已更新')
              })
            }}
          >
            {switches.map(([k, label]) => (
              <label className="assistRow" key={k}>
                {label}
                <input
                  type="checkbox"
                  role="switch"
                  checked={editing[k]}
                  disabled={k !== 'enabled' && !editing.enabled}
                  onChange={(e) => edit({ ...editing, [k]: e.currentTarget.checked })}
                />
              </label>
            ))}
            <small>关闭功能会停止对应的待确认请求和未完成任务。重新开启后需要重新授权。</small>
            {limits.map(([k, label, max]) => (
              <label key={k}>
                {label}保留天数
                <input
                  type="number"
                  min="1"
                  max={max}
                  required
                  value={editing[k] || ''}
                  onChange={(e) => edit({ ...editing, [k]: Number(e.currentTarget.value) })}
                />
              </label>
            ))}
            <small>
              操作记录的保留期应覆盖诊断报告，报告应覆盖脱敏事件。过期内容停止展示，调长期限也不会重新显示。数据仍按定期清理策略处理。
            </small>
            <button
              className="primary"
              disabled={
                busy || editing.report_days < editing.log_days || editing.audit_days < editing.report_days
              }
            >
              保存
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
