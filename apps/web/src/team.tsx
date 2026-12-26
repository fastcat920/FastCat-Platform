import { CopyValue } from './detail'
import { timestamp } from './operators'
import { usePageState } from './page-state'
import { useHistorySearch } from './history-search'
import { ListFilter } from './list-tools'
import { useEffect, useState } from 'react'
import { describe, Fault } from './api'
import { UserRoundPlus } from 'lucide-react'
import type { Audit, Staff } from './contracts'
import { Card, EditorBar, Empty, field, Line, Modal, useApp, useLoad, useTask } from './ui'
import { AdminTable } from './admin-table'
import { useSpace } from './workspace'

const jobs: Record<string, [string, string]> = {
  manager: ['管理员', '全平台、员工授权、支付渠道和部署设置'],
  operator: ['运营', '会员管理、套餐定价、线路授权、发券与返佣'],
  finance: ['财务', '订单处理、钱包流水、对账及提现审核'],
  ops: ['运维', '服务器、线路、路由管理与云资源'],
  support: ['员工', '在线接待、快捷回复与经用户授权的诊断'],
  publisher: ['发布', '官网、公告文档、客户端版本和客户端设置'],
}
const labels = (roles: string[]) => roles.map((k) => jobs[k]?.[0] || k).join('、')
type AuditEntry = Audit & {
  task_title?: string | null
  changes?: { field: string; before: string; after: string }[]
}
export function AuditTrail() {
  const staff = useLoad<Staff[]>('/v1/admin/staff')
  const [open, show] = usePageState('audit-entry', '')
  const name = (id: string) => staff.data?.find((s) => s.id === id)?.name || id
  const result: Record<string, string> = {
    ok: '成功',
    failed: '失败',
    denied: '拒绝',
    pending: '执行中',
    started: '执行中',
  }
  const { target, can, visit } = useSpace()
  const log = useHistorySearch<AuditEntry>(
    '/v1/admin/audit/search',
    {
      name: ['员工姓名', 'text'],
      actor: ['员工标识', 'text'],
      role: [
        '当时身份',
        Object.fromEntries(Object.entries(jobs).map(([key, value]) => [key, value[0]])),
      ],
      action: ['操作', 'text'],
      target: ['操作对象', 'text'],
      id: ['请求编号', 'text'],
      outcome: ['结果', result],
      at: ['操作时间', 'date'],
      reason: ['原因', 'text'],
    },
    target.id ? [{ field: 'id', op: '=', value: target.id }] : [],
  )
  const rows = log.data || []
  const detail = rows.find((x) => x.id === open)
  return (
    <Card title="操作审计" extra={<span className="caption">共 {log.total ?? '—'} 条</span>}>
      {log.filter}
      {log.message || staff.message}
      {rows.length ? (
        <AdminTable
          label="审计日志"
          items={rows}
          rowKey={(x) => x.id}
          columns={[
            ['操作时间', (x) => timestamp(x.at)],
            [
              '员工 / 当时身份',
              (x) => (
                <>
                  {name(x.actor)}
                  <small>{labels(x.role.split(','))}</small>
                </>
              ),
            ],
            [
              '请求动作',
              (x) => (
                <>
                  {x.task_title && (
                    <strong>
                      {x.task_title}
                      <br />
                    </strong>
                  )}
                  {x.action.replace('/v1/admin/', ' ')}
                </>
              ),
            ],
            ['操作对象', (x) => x.target || '—'],
            [
              '请求结果',
              (x) => (x.task_title && x.outcome === 'ok' ? '已受理' : result[x.outcome] || x.outcome),
            ],
            ['操作', (x) => <button onClick={() => show(x.id)}>详情</button>],
          ]}
        />
      ) : (
        log.data && <Empty>没有符合条件的审计记录</Empty>
      )}
      {log.pages}
      {detail && (
        <Modal drawer title="审计详情" close={() => show('')}>
          <div className="drawerLead">
            <strong>{detail.action}</strong>
            <CopyValue label="请求编号" value={detail.id} />
          </div>
          <Line label="员工">{name(detail.actor)}</Line>
          <Line label="当时身份">{labels(detail.role.split(','))}</Line>
          <Line label="操作时间">{timestamp(detail.at)}</Line>

          <Line label="操作对象">{detail.target || '—'}</Line>
          <Line label="请求结果">
            {detail.task_title && detail.outcome === 'ok'
              ? '已受理'
              : result[detail.outcome] || detail.outcome}
          </Line>
          {detail.reason && <p>{detail.reason}</p>}
          {detail.changes && detail.changes.length > 0 && (
            <section className="stack" aria-label="字段变更">
              <strong>字段变更</strong>
              {detail.changes.map((x) => (
                <div key={x.field} className="impact">
                  <strong>{x.field}</strong>
                  <p className="caption">变更前　{x.before}</p>
                  <p>变更后　{x.after}</p>
                </div>
              ))}
            </section>
          )}
          {detail.task_title && can('tasks') && (
            <div className="stack">
              <p className="caption">请求受理后，执行进度和验证结果请到任务详情查看。</p>
              <button onClick={() => visit('tasks', { id: detail.id })}>查看任务详情</button>
            </div>
          )}
        </Modal>
      )}
    </Card>
  )
}
type Seat = {
  id: string
  name: string
  email: string
  member_no: number
  self: boolean
  employee: boolean
  role: string
  seat_only: boolean
  supervisor: boolean
  revision: number
  enabled: boolean
  capabilities: string[]
  editable: boolean
  seat_enabled: boolean
  foreground: boolean
  pushable: boolean
  available: boolean
  desk_seen: number
  mode: 'auto' | 'on' | 'off' | 'schedule'
  capacity: number
  max_capacity: number
  eligible: boolean
  start_min: number
  end_min: number
  next_shift: number
  duty: boolean
  automatic: boolean
  dispatch_enabled: boolean
  chats: { id: string; latest: number; round: number }[]
  handled: number
}
type Candidate = Pick<Seat, 'id' | 'email' | 'member_no' | 'revision'>
const capabilityLabels = {
  profile: '会员摘要',
  orders: '订单摘要',
  ai: '使用 AI 辅助',
  diagnose: '授权诊断及刷新',
  transfer: '转交会话',
}
const modes = { auto: '按前台在线状态', on: '始终值班', schedule: '定时值班', off: '暂停接待' }
const clock = (m: number) =>
  String(Math.floor(m / 60)).padStart(2, '0') + ':' + String(m % 60).padStart(2, '0')
const minutes = (s: string) => {
  const [h, m] = s.split(':').map(Number)
  return h * 60 + m
}
const notJoined = (s: Seat) => s.role === 'manager' && !s.employee
const status = (s: Seat) => {
  if (!s.enabled) return '账号已停用'
  if (notJoined(s)) return s.self ? '未加入接待' : '待本人加入'
  if (!s.seat_enabled) return '坐席已停用'
  if (!s.eligible) return '账号不可接待'
  if (s.automatic && s.dispatch_enabled === false) return '全局派单暂停'
  if (s.available) return '可自动接待'
  if (!s.duty) return s.mode === 'off' ? '暂停接待' : s.mode === 'schedule' ? '未到班次' : '等待上线'
  if (s.chats.length >= s.capacity) return '接待已满'
  return '仅手动接待'
}
function SeatAccount({ pick }: { pick: (item?: Candidate) => void }) {
  const { api } = useApp()
  const [query, search] = useState('')
  const [result, set] = useState<Candidate[]>()
  const [error, fail] = useState('')
  const [retry, again] = useState(0)
  useEffect(() => {
    let current = true
    const timeout = setTimeout(() => {
      api
        .request<{ items: Candidate[] }>('/v1/admin/seats/candidates', { q: query.trim() })
        .then(({ items }) => {
          if (current) set(items)
        })
        .catch((e) => {
          if (current) fail(describe(e))
        })
    }, 250)
    return () => {
      current = false
      clearTimeout(timeout)
    }
  }, [api, query, retry])
  return (
    <>
      <label>
        查找用户
        <input
          type="search"
          placeholder="邮箱或用户 ID"
          value={query}
          maxLength={254}
          onChange={(e) => {
            search(e.target.value)
            pick()
            set(undefined)
            fail('')
          }}
        />
      </label>
      {error ? (
        <div role="alert">
          {error}{' '}
          <button
            type="button"
            onClick={() => {
              fail('')
              again(retry + 1)
            }}
          >
            重试
          </button>
        </div>
      ) : !result ? (
        <small role="status">正在查找用户…</small>
      ) : !result.length ? (
        <small role="status">没有可关联的用户。已有坐席请在列表中编辑，新用户请先到用户管理添加。</small>
      ) : (
        <label>
          关联用户
          <select
            required
            defaultValue=""
            onChange={(e) => pick(result.find((x) => x.id === e.target.value))}
          >
            <option value="">请选择用户</option>
            {result.map((x) => (
              <option key={x.id} value={x.id}>
                ID {x.member_no}　{x.email}
              </option>
            ))}
          </select>
        </label>
      )}
      <small>该用户将使用原邮箱和密码登录客服端。专职坐席仅获得客服权限。</small>
    </>
  )
}

function SeatEditor({ seat, close }: { seat?: Seat; close: () => void }) {
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const joining = !!seat && notJoined(seat)
  const [account, pick] = useState<Candidate>()
  const [enabled, enable] = useState(joining || (seat?.seat_enabled ?? true))
  const [mode, setMode] = useState<Seat['mode']>(seat?.mode ?? 'auto')
  const [start, setStart] = useState(clock(seat?.start_min ?? 540))
  const [end, setEnd] = useState(clock(seat?.end_min ?? 1080))
  const [error, fail] = useState('')
  const invalidTime = mode === 'schedule' && start === end
  const blocked = !enabled && !!seat?.chats.length
  const save = submit(async (fields) => {
    if ((!account && !seat) || blocked || invalidTime) return
    const name = field(fields, 'name')
    if (!name || new TextEncoder().encode(name).length > 90) {
      fail('请填写坐席名称，最多 30 个汉字或 90 个英文字母。')
      return
    }
    fail('')
    try {
      await api.request('/v1/admin/seats/settings', {
        ...(seat
          ? { id: seat.id, revision: seat.revision }
          : { account: account!.id, revision: account!.revision }),
        name,
        enabled,
        mode,
        start: minutes(start || clock(seat?.start_min ?? 540)),
        end: minutes(end || clock(seat?.end_min ?? 1080)),
        autoAssign: fields.has('autoAssign'),
        supervisor: fields.has('supervisor'),
        capabilities: fields.getAll('capabilities'),
        capacity: Number(fields.get('capacity')),
      })
      close()
      reload()
      notify(joining ? '已加入接待' : seat ? '坐席设置已保存' : '坐席已添加')
    } catch (e) {
      if (e instanceof Fault && e.code === 'conflict') {
        reload()
        fail('账号或值班设置已变化，请关闭后重新打开，核对最新内容。')
      } else
        fail(e instanceof Fault && e.code === 'seat_busy' ? '请先转交或退回进行中的会话。' : describe(e))
    }
  })
  return (
    <Modal
      drawer
      editForm
      title={joining ? '加入接待' : seat ? '编辑坐席' : '添加坐席'}
      close={close}
      locked={busy}
    >
      <form className="stack" onSubmit={save}>
        <fieldset className="stack" disabled={busy}>
          <legend>坐席信息</legend>
          {seat ? (
            <p className="caption">
              ID {seat.member_no}　{seat.email}
            </p>
          ) : (
            <SeatAccount pick={pick} />
          )}
          <label>
            坐席名称
            <input
              name="name"
              defaultValue={seat?.name}
              maxLength={90}
              required
              placeholder="向用户显示的客服名称"
            />
          </label>
          {joining ? (
            <small>加入后保留管理员权限，并可参与客服接待。</small>
          ) : (
            <label className="check">
              <input
                role="switch"
                type="checkbox"
                className="fleetSwitch"
                checked={enabled}
                onChange={(e) => enable(e.target.checked)}
              />
              启用坐席
            </label>
          )}
          {blocked ? (
            <small role="alert">请先转交或退回进行中的会话，再停用坐席。</small>
          ) : (
            !enabled && (
              <small>
                {!seat || seat.seat_only
                  ? '停用后将退出客服端，无法再以专职坐席身份登录。'
                  : '停用后暂停客服接待，保留其他后台权限。'}
              </small>
            )
          )}
          <label className="check">
            <input
              role="switch"
              className="fleetSwitch"
              type="checkbox"
              name="supervisor"
              defaultChecked={seat?.supervisor}
            />
            客服主管
          </label>
          <small>主管可查看团队会话并安排转交。</small>
        </fieldset>
        <fieldset className="stack" disabled={busy}>
          <legend>值班与接待</legend>
          <label>
            值班方式
            <select value={mode} onChange={(e) => setMode(e.target.value as Seat['mode'])}>
              {Object.entries(modes).map(([key, title]) => (
                <option key={key} value={key}>
                  {title}
                </option>
              ))}
            </select>
          </label>
          {mode === 'schedule' ? (
            <>
              <div className="two">
                <label>
                  开始时间
                  <input type="time" required value={start} onChange={(e) => setStart(e.target.value)} />
                </label>
                <label>
                  结束时间
                  <input type="time" required value={end} onChange={(e) => setEnd(e.target.value)} />
                </label>
              </div>
              <small role={invalidTime ? 'alert' : undefined}>
                {invalidTime
                  ? '开始时间和结束时间不能相同。'
                  : '按北京时间排班，' + (start > end ? '次日结束。' : '当天结束。')}
              </small>
            </>
          ) : (
            <small>
              {
                {
                  auto: '客服工作台在前台时值班，仅能收到推送时不自动派单。',
                  on: '离开工作台后仍在值班，请确保能收到接待提醒。',
                  off: '暂停期间不自动派单。',
                }[mode]
              }
            </small>
          )}
          <label className="check">
            <input
              role="switch"
              type="checkbox"
              className="fleetSwitch"
              name="autoAssign"
              defaultChecked={seat?.automatic}
            />
            自动接待
          </label>
          <label>
            接待上限
            <input
              type="number"
              name="capacity"
              required
              min={1}
              max={50}
              defaultValue={joining ? 5 : (seat?.max_capacity ?? 5)}
            />
          </label>
          <small>每人同时接待 1 至 50 个会话。修改上限时同步调整当前容量，坐席可自行调低。</small>
        </fieldset>
        <fieldset className="stack" disabled={busy}>
          <legend>接待权限</legend>
          <div className="two">
            {Object.entries(capabilityLabels).map(([key, label]) => (
              <label className="check" key={key}>
                <input
                  type="checkbox"
                  name="capabilities"
                  value={key}
                  defaultChecked={seat?.capabilities?.includes(key) ?? true}
                />
                {label}
              </label>
            ))}
          </div>
          <small>诊断和刷新线路仍需用户授权。</small>
        </fieldset>
        {error && <p role="alert">{error}</p>}
        <EditorBar busy={busy}>
          <button
            type="submit"
            className="primary"
            disabled={busy || (!seat && !account) || invalidTime || blocked}
          >
            {busy ? '保存中…' : joining ? '确认加入' : seat ? '保存' : '添加坐席'}
          </button>
        </EditorBar>
      </form>
    </Modal>
  )
}
export function Seats() {
  const { api, reload, notify } = useApp(),
    { visit, can } = useSpace()
  const { busy, run } = useTask()
  const { data, message } = useLoad<{ seats: Seat[]; waiting: number; oldest: number }>(
    '/v1/admin/seats',
    15000,
    true,
  )
  const [owner, pick] = useState(''),
    [q, filter] = useState(''),
    [state, select] = useState('')
  const [returning, ask] = useState<{ id: string; owner: string; round: number }>()
  // Keep the editor's original revision when a background refresh updates the table.
  const [editing, edit] = useState<Seat | 'add'>()
  const needle = q.trim().toLowerCase()
  const rows =
    data?.seats.filter((s) => {
      const matches =
        [s.name, s.email].some((value) => value.toLowerCase().includes(needle)) ||
        String(s.member_no) === needle
      if (!matches) return false
      switch (state) {
        case 'online':
          return s.foreground
        case 'offline':
          return !s.foreground
        case 'available':
          return s.available
        case 'duty':
          return s.duty
        case 'off':
          return !s.enabled || !s.seat_enabled
        default:
          return true
      }
    }) || []
  const person = data?.seats.find((x) => x.id === owner)
  return (
    <Card
      title="坐席管理"
      extra={
        <div className="actions">
          {can('members') && <button onClick={() => visit('members')}>管理用户权限</button>}
          <button className="primary" onClick={() => edit('add')}>
            <UserRoundPlus />
            添加坐席
          </button>
        </div>
      }
    >
      {message}
      {data && (
        <>
          <p className="caption">
            等待接待 {data.waiting} · 当前接待 {data.seats.reduce((a, x) => a + x.chats.length, 0)} ·
            可自动接待 {data.seats.filter((s) => s.available).length} 人 · 最早等待{' '}
            {data.oldest ? timestamp(data.oldest) : '—'}
          </p>
          <ListFilter>
            <div className="finder">
              <input
                aria-label="查找坐席"
                placeholder="姓名、邮箱或用户 ID"
                onChange={(e) => filter(e.target.value)}
              />
              <select aria-label="坐席状态" onChange={(e) => select(e.target.value)}>
                <option value="">全部坐席</option>
                <option value="online">前台在线</option>
                <option value="offline">离线</option>
                <option value="duty">值班中</option>
                <option value="available">可自动接待</option>
                <option value="off">停用</option>
              </select>
            </div>
          </ListFilter>
          {rows.length ? (
            <AdminTable
              label="坐席列表"
              items={rows}
              rowKey={(s) => s.id}
              widths={{ 坐席: 196, 值班: 154, 接待状态: 142, 操作: 96 }}
              columns={[
                [
                  '坐席',
                  (s) => (
                    <>
                      <strong>
                        {s.name}
                        {s.self && '（我）'}
                      </strong>
                      <small>{s.email}</small>
                      <small>
                        {s.role === 'manager' ? '管理员' : s.seat_only ? '专职坐席' : '员工'}
                        {s.supervisor && ' · 主管'}
                      </small>
                    </>
                  ),
                ],
                [
                  '在线状态',
                  (s) => (
                    <>
                      {s.foreground ? '前台在线' : '离线'}
                      <small>{s.pushable ? '可推送' : '无推送设备'}</small>
                    </>
                  ),
                ],
                [
                  '接待状态',
                  (s) => <span className={s.available ? 'recordBadge good' : ''}>{status(s)}</span>,
                ],
                [
                  '当前会话 / 上限',
                  (s) => (
                    <>
                      {s.chats.length} / {s.capacity}
                      {s.capacity !== s.max_capacity && <small>主管上限 {s.max_capacity}</small>}
                    </>
                  ),
                ],
                [
                  '值班',
                  (s) => (
                    <>
                      {s.duty ? '值班中' : '未值班'}
                      <small>
                        {s.mode === 'schedule'
                          ? '北京时间 ' + clock(s.start_min) + ' – ' + clock(s.end_min)
                          : modes[s.mode]}
                      </small>
                      {s.eligible && s.next_shift > 0 && (
                        <small>下次开始（本地）{timestamp(s.next_shift)}</small>
                      )}
                    </>
                  ),
                ],
                ['近 24 小时接待', (s) => s.handled],
                ['最近活跃', (s) => (s.desk_seen ? timestamp(s.desk_seen) : '—')],
                [
                  '操作',
                  (s) => (
                    <>
                      {s.editable && (
                        <button onClick={() => edit(s)}>{notJoined(s) ? '加入接待' : '编辑坐席'}</button>
                      )}
                      <button onClick={() => pick(s.id)}>查看会话</button>
                    </>
                  ),
                ],
              ]}
            />
          ) : (
            <Empty>{data.seats.length ? '没有符合条件的坐席' : '暂无坐席，请先添加坐席'}</Empty>
          )}
        </>
      )}
      {editing && (
        <SeatEditor seat={editing === 'add' ? undefined : editing} close={() => edit(undefined)} />
      )}
      {person && (
        <Modal
          detail="large"
          drawer
          title={person.name + ' · 当前会话'}
          close={() => {
            ask(undefined)
            pick('')
          }}
        >
          {person.chats.map((t) => (
            <Line key={t.id} label={'会话 ' + t.id.slice(-6) + ' · ' + timestamp(t.latest)}>
              <button onClick={() => ask({ id: t.id, owner: person.id, round: t.round })}>
                退回队列
              </button>
            </Line>
          ))}
          {!person.chats.length && <Empty>暂无会话</Empty>}
          {returning?.owner === person.id && (
            <Modal title="退回队列" locked={busy} close={() => ask(undefined)}>
              <p>会话记录将保留，新的坐席需重新获得用户授权。</p>
              <button
                className="primary full"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    await api.request('/v1/admin/seats/' + returning.id + '/return', {
                      owner: returning.owner,
                      round: returning.round,
                    })
                    ask(undefined)
                    reload()
                    notify('会话已退回队列')
                  })
                }
              >
                确认退回
              </button>
            </Modal>
          )}
        </Modal>
      )}
    </Card>
  )
}
