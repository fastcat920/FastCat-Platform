import { JobSummary } from './backup-admin'
import { CopyValue } from './detail'
import { MonitorButton } from './notification-monitor'
import { timestamp as at } from './operators'
import { useHistorySearch } from './history-search'
import type { Fields } from './field-filter'
import { usePageState } from './page-state'
import { dateConditions } from './field-filter'
import { ArrowUpRight, ChevronRight, ClipboardList, ShieldCheck } from 'lucide-react'
import { Card, Empty, Line, Modal, money, now, useApp, useLoad, useTask } from './ui'
import { useSpace, titles, useQuery } from './workspace'
import type { PageKey } from './workspace'
import type { CloudOverview } from './contracts'
import { topics } from './infra'
import { AdminTable } from './admin-table'
import { TaskCenter, useOperations } from './operations'

import { dateInput, dateValue } from './calendar'
type Issue = {
  total?: number
  id: string
  kind: string
  object: string
  level: string
  opened: number
  acknowledged: number
  resolved: number
  actor: string
  label: string
  observed: number
  recovering: number
  recovered: boolean
  active: boolean
  state: string
  legacy: boolean
  incident: number | null
  source: string
  subject: string
  nodes: { id: string; name: string }[]
  members: number
  notices: {
    state: string
    id: string
    created: number
    attempts: number
    recovery: boolean
    delivery: number
    channel: string
  }[]
}
type Task = {
  total?: number
  id: string
  actor: string
  action: string
  title: string
  page: PageKey
  operator: string
  reference: string
  result: string
  task?: {
    account?: number
    region?: string
    project?: string
    reference?: string
    steps?: { state: string; name: string }[]
  }
  items?: { id: string; label: string; object: string; state: string; reason: string }[]
  target: string
  outcome: string
  created: number
}
type Report = {
  finance?: { paid: number; receipts: number; pending: number; withdrawals: number; refunds: number }[]
  operator?: { registered: number; accounts: number; missing: number }[]
  support?: { waiting: number; active: number; unread: number }[]
  issues?: Issue[]
  tasks?: Task[]
}
const taskResults: Record<string, string> = {
  running: '处理中',
  submitted: '已提交',
  saved: '已保存',
  scheduled: '已安排',
  receipt: '已返回回执',
  verify: '待核实',
  partial: '部分完成',
  confirmed: '已验证',
  failed: '失败',
}
const stepNames: Record<string, string> = {
  ...taskResults,
  queued: '等待执行',
  succeeded: '成功',
  stopped: '已停止',
  pending: '待部署',
  active: '已部署',
  retired: '已替换',
  cancelled: '已取消',
}
const name = (x: Task) => x.title || x.action
export function Dashboard() {
  const { can, visit } = useSpace()
  const [when, change] = usePageState('period', 'today'),
    [start, from] = usePageState('from', dateInput(now())),
    [end, until] = usePageState('until', dateInput(now()))
  const range = { from: dateValue(start), until: dateValue(end, true) }
  const good = range.from && range.until > range.from
  const { data, message } = useQuery<Report>('/v1/admin/workbench', {
    ...(good ? range : { from: dateValue(dateInput(now())), until: dateValue(dateInput(now()), true) }),
    task_preview: true,
  })
  const f = data?.finance?.[0],
    m = data?.operator?.[0],
    s = data?.support?.[0]
  const stats: [string, string | number, PageKey, string?][] = []
  if (f)
    stats.push(
      ['完成订单金额', money(f.receipts), 'orders', 'paid'],
      ['完成订单', f.paid, 'orders', 'paid'],
    )
  if (m)
    stats.push(
      ['会员总数', m.accounts, 'members', 'open'],
      ['新增会员', m.registered, 'members', 'registered'],
    )
  if (s) stats.push(['当前接待', s.active, 'desk', 'mine'])
  if (data?.issues) stats.push(['近期操作', data.tasks?.[0]?.total ?? 0, 'tasks'])
  const pending: [string, number, PageKey, string?][] = []
  if (f)
    pending.push(
      ['待支付订单', f.pending, 'orders', 'pending'],
      ['待审核提现', f.withdrawals, 'withdrawals', 'requested'],
      ['待复核退款', f.refunds, 'reconcile', 'review'],
    )
  if (m) pending.push(['在售套餐缺少启用线路', m.missing, 'plans', 'unbound'])
  if (s)
    pending.push(
      ['我负责的未读会话', s.unread, 'desk', 'unread'],
      ['等待接待', s.waiting, 'desk', 'waiting'],
    )
  const actionable = pending.filter(([, count]) => count > 0)
  const shortcuts: PageKey[] = [
    'members',
    'plans',
    'orders',
    'ledger',
    'servers',
    'lines',
    'desk',
    'replies',
    'library',
    'documents',
    'config',
  ]
  return (
    <div className="stack">
      <div className="viewHeading">
        <h2>工作概览</h2>
        <JobSummary />
        <div className="actions">
          <select
            aria-label="统计日期"
            value={when}
            onChange={(e) => {
              const v = e.target.value
              change(v)
              if (v !== 'custom') {
                from(dateInput(now() - 86400 * (v === 'week' ? 6 : v === 'previous' ? 1 : 0)))
                until(dateInput(now() - (v === 'previous' ? 86400 : 0)))
              }
            }}
          >
            <option value="today">今天</option>
            <option value="previous">昨天</option>
            <option value="week">近 7 天</option>
            <option value="custom">自定义日期</option>
          </select>
          {when === 'custom' && (
            <>
              <input
                aria-label="开始日期"
                type="date"
                value={start}
                onChange={(e) => from(e.target.value)}
              />
              <input
                aria-label="结束日期"
                type="date"
                value={end}
                onChange={(e) => until(e.target.value)}
              />
            </>
          )}
        </div>
      </div>
      {!good ? <p role="alert">请检查统计日期</p> : message}
      {data && !!good && (
        <>
          <div className="dashboardGrid">
            <Card
              title="待办事项"
              extra={
                data.issues ? (
                  <button
                    className={data.issues.length ? 'danger' : undefined}
                    onClick={() => visit('alerts')}
                  >
                    业务告警 · 未恢复 {data.issues[0]?.total ?? 0}
                  </button>
                ) : (
                  <ClipboardList />
                )
              }
            >
              {actionable.map(([title, count, key, filter]) => (
                <Line key={title} label={title} onClick={() => visit(key, { filter })}>
                  <strong>{count}</strong>
                </Line>
              ))}
              {data.issues?.slice(0, 5).map((x) => (
                <Line
                  key={x.id}
                  label={(topics[x.kind] || x.kind) + ' · ' + (x.label || x.object)}
                  onClick={() => visit('alerts', { id: x.id })}
                >
                  {at(x.opened)}
                </Line>
              ))}
              {pending.some(([, count]) => !count) && (
                <div className="actions" style={{ flexWrap: 'wrap' }}>
                  {pending
                    .filter(([, count]) => !count)
                    .map(([title, , key, filter]) => (
                      <button className="itemName" key={title} onClick={() => visit(key, { filter })}>
                        <span>{title}</span> · 0
                      </button>
                    ))}
                </div>
              )}
              {!actionable.length && !data.issues?.length && <small>暂无待办事项</small>}
            </Card>
            <Card
              title={can('tasks') ? '任务进度' : '常用入口'}
              extra={
                can('tasks') ? (
                  <button className="itemName" onClick={() => visit('tasks', range)}>
                    查看全部
                  </button>
                ) : (
                  <ShieldCheck />
                )
              }
            >
              {can('tasks') ? (
                <>
                  {data.tasks?.slice(0, 5).map((x) => (
                    <Line key={x.id} label={name(x)} onClick={() => visit('tasks', { id: x.id })}>
                      <span
                        className={
                          ['failed', 'partial', 'verify'].includes(x.result) ? 'danger' : undefined
                        }
                      >
                        {taskResults[x.result] || x.result}
                      </span>
                      <small>{at(x.created)}</small>
                    </Line>
                  ))}
                  {!data.tasks?.length && <Empty>该时段暂无任务</Empty>}
                </>
              ) : (
                shortcuts
                  .filter(can)
                  .map((k) => <Line key={k} label={titles[k]} onClick={() => visit(k)} />)
              )}
            </Card>
          </div>
          <div className="statStrip">
            {stats.map(([label, value, key, filter]) => (
              <button
                className="statCell"
                key={label}
                onClick={() =>
                  visit(key, {
                    filter,
                    ...(filter === 'paid' || filter === 'registered' || key === 'tasks' ? range : {}),
                  })
                }
              >
                <span>
                  {label}
                  <ArrowUpRight />
                </span>
                <strong>{value}</strong>
              </button>
            ))}
          </div>
          {can('tasks') && (
            <Card title="常用入口">
              <div className="actions">
                {shortcuts.filter(can).map((k) => (
                  <button key={k} onClick={() => visit(k)}>
                    {titles[k]}
                    <ChevronRight />
                  </button>
                ))}
              </div>
            </Card>
          )}
        </>
      )}
    </div>
  )
}

const issueStates: Record<string, string> = {
  new: '待确认',
  ack: '已确认未恢复',
  resolved: '已恢复',
  closed: '已停止监控',
}
const issueFields: Fields = {
  active: ['是否跟踪中', { true: '未恢复', false: '已结束' }],
  state: ['处理状态', issueStates],
  label: ['对象名称', 'text'],
  object: ['对象编号', 'text'],
  kind: ['告警类型', topics],
  level: ['级别', { warning: '提醒', critical: '严重' }],
  actor: ['处理人', 'text'],
  opened: ['首次发生', 'date'],
  id: ['告警编号', 'text'],
}
const displayIssue = (x: Issue) =>
  x.active && x.recovering ? '恢复确认中' : issueStates[x.state] || x.state
const origin = (x: Issue) =>
  [x.legacy ? '运维巡检' : '', x.incident ? '通知监控' : ''].filter(Boolean).join(' + ')
const sentBy: Record<string, string> = {
  event: '通知事件',
  original: '原渠道',
  telegram: 'TG Bot',
  push: '客户端推送',
  mail: '邮件',
  inbox: '消息中心',
}
const deliveryState: Record<string, string> = {
  queued: '待发送',
  sending: '发送中',
  sent: '已发送',
  accepted: '已受理',
  failed: '失败',
  skipped: '已跳过',
  unknown: '结果未知',
  processed: '已处理',
  ignored: '已忽略',
  disabled: '已停用',
  routed: '已分配',
  empty: '无接收人',
}
export function Alerts() {
  const { can, visit, target } = useSpace()
  const { api, reload, notify } = useApp(),
    { busy, run } = useTask()
  const list = useHistorySearch<Issue>('/v1/admin/alerts/search', issueFields, [
    { field: 'active', op: '=', value: 'true' },
  ])
  const [selected, show] = usePageState('issue', target.id || '')
  const detail = useLoad<Issue>(selected ? '/v1/admin/alerts/' + encodeURIComponent(selected) : null)
  const issue = detail.data
  const destination: PageKey | undefined =
    issue &&
    (
      {
        agent: 'servers',
        resource: 'servers',
        configuration: 'config',
        gtm: 'gtm',
        certificate: 'certificates',
        cloud: issue.source.startsWith('cloud/') ? 'cloudHosts' : 'tasks',
        provision: 'tasks',
        stalled: 'tasks',
        delivery: 'noticeHistory',
      } as Record<string, PageKey>
    )[issue.kind]
  const place = issue?.source.split('/') || []
  return (
    <div className="stack">
      <Card
        title="告警中心"
        extra={
          <div className="actions">
            {can('noticeRules') && <MonitorButton initial={target.filter === 'monitor'} />}
          </div>
        }
      >
        {list.filter}
        {list.message}
        {list.data &&
          (list.data.length ? (
            <AdminTable
              label="告警记录"
              items={list.data}
              rowKey={(x) => x.id}
              columns={[
                [
                  '影响对象',
                  (x) => (
                    <button className="itemName" onClick={() => show(x.id)}>
                      {x.label}
                    </button>
                  ),
                ],
                ['告警类型', (x) => topics[x.kind] || x.kind],
                ['来源', origin],
                ['级别', (x) => (x.level === 'critical' ? '严重' : '提醒')],
                ['首次发生', (x) => <time>{at(x.opened)}</time>],
                ['状态', displayIssue],
                ['处理人', (x) => x.actor || '—'],
              ]}
            />
          ) : (
            <Empty>暂无符合条件的告警</Empty>
          ))}
        {list.pages}
        {selected && (
          <Modal drawer title="告警详情" locked={busy} close={() => show('')}>
            {detail.message}
            {issue && (
              <div className="stack">
                <div className="drawerLead">
                  <strong>
                    {issue.label} · {topics[issue.kind] || issue.kind}
                  </strong>
                  <small>{displayIssue(issue)}</small>
                </div>
                <Line label="观测来源">{origin(issue)}</Line>
                <Line label="首次发生">{at(issue.opened)}</Line>
                {!!issue.observed && <Line label="最近采样">{at(issue.observed)}</Line>}
                {!!issue.acknowledged && (
                  <Line label="已确认">
                    {at(issue.acknowledged)} · {issue.actor}
                  </Line>
                )}
                {!!issue.resolved && (
                  <Line label={issue.recovered ? '恢复时间' : '停止监控时间'}>{at(issue.resolved)}</Line>
                )}
                {issue.kind === 'entry' && <small>部分入口异常，其他可用入口仍可连接。</small>}
                {issue.nodes.length > 0 && (
                  <>
                    <Line label="相关节点 / 当前授权人数">
                      {issue.nodes.length} 个 / {issue.members} 人
                    </Line>
                    <small>按当前授权去重，排除停用及过期账号。实际连接受影响的人数可能更少。</small>
                    <div className="actions">
                      {issue.nodes.map((n) => (
                        <button
                          key={n.id}
                          disabled={!can('lines')}
                          onClick={() => visit('lines', { filter: 'node', id: n.id })}
                        >
                          {n.name}
                        </button>
                      ))}
                    </div>
                  </>
                )}
                {destination && can(destination) && (
                  <button
                    onClick={() =>
                      visit(
                        destination,
                        place[0] === 'cloud'
                          ? {
                              id: place[1],
                              region: place[3],
                              project: place[4],
                              instance: issue.subject === 'poll' ? undefined : issue.object,
                            }
                          : destination === 'servers'
                            ? { id: issue.object }
                            : undefined,
                      )
                    }
                  >
                    查看{titles[destination]}
                  </button>
                )}
                {issue.active && !issue.acknowledged && (
                  <button
                    className="primary"
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        await api.request('/v1/admin/alerts/' + issue.id + '/ack', {})
                        reload()
                        notify('已确认，将继续跟踪直至恢复')
                      })
                    }
                  >
                    确认收到
                  </button>
                )}
                <strong>关联通知</strong>
                {!issue.notices.length && <small>暂无发送记录</small>}
                {issue.notices.map((n) => (
                  <Line
                    key={n.id}
                    label={
                      (n.recovery ? '恢复 · ' : '') +
                      (sentBy[n.channel] || n.channel) +
                      ' · ' +
                      at(n.created)
                    }
                    onClick={
                      n.delivery && can('noticeHistory')
                        ? () => visit('noticeHistory', { id: String(n.delivery) })
                        : undefined
                    }
                  >
                    {deliveryState[n.state] || n.state}
                    {n.attempts > 0 ? ' · ' + n.attempts + ' 次' : ''}
                  </Line>
                ))}
              </div>
            )}
          </Modal>
        )}
      </Card>
      {can('servers') && <Notifications />}
    </div>
  )
}
function Notifications() {
  const { api, reload } = useApp()
  const { busy, run } = useTask()
  const { data: v, message } = useLoad<CloudOverview>('/v1/admin/cloud')
  return (
    <Card
      title="历史渠道队列"
      extra={
        v && (
          <span>
            {v.notices} 等待中 · {v.failed} 失败
          </span>
        )
      }
    >
      {message}
      {v?.backlog.map((n) => (
        <Line
          key={n.id}
          label={
            at(n.created) +
            ' · ' +
            (
              { alert: '资源告警', message: '客服消息', publication: '配置发布' } as Record<
                string,
                string
              >
            )[n.topic]
          }
        >
          <button
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/notices/' + n.id + '/retry', {})
                reload()
              })
            }
          >
            重新发送
          </button>
        </Line>
      ))}
      {v && !v.failed && <p>没有发送失败的通知</p>}
    </Card>
  )
}
function OperationalTasks() {
  const data = useOperations(),
    { visit } = useSpace()
  return (
    <Card title="维护与部署">
      <TaskCenter
        data={data}
        inspect={(job) => visit('lines', { id: job.id })}
        groups={(id) => visit('servers', { filter: 'groups', id })}
      />
    </Card>
  )
}
const taskFields: Fields = {
  title: ['任务类型', 'text'],
  id: ['请求编号', 'text'],
  object: ['对象或批次', 'text'],
  actor: ['操作人', 'text'],
  created: ['请求时间', 'date'],
  result: ['请求结果', taskResults],
}
export function Tasks() {
  const { can, visit, target } = useSpace()
  const [open, select] = usePageState('request', target.id || '')
  const list = useHistorySearch<Task>(
    '/v1/admin/tasks/search',
    taskFields,
    target.id
      ? [{ field: 'id', op: '=', value: target.id }]
      : dateConditions(
          'created',
          target.from || dateValue(dateInput(now() - 29 * 86400)),
          target.until || dateValue(dateInput(now()), true),
        ),
  )
  const { data: x, message } = useLoad<Task>(
    open ? '/v1/admin/tasks/' + encodeURIComponent(open) : null,
    5000,
  )
  const detail = x?.task
  const info = x?.items || []
  const failed = info.filter((i) => i.state === 'failed')
  const cloud = x?.action.includes('cloud-desk')
  const steps = detail?.steps || []
  const maintenance = x?.action.includes('maintenance')
  const completed = info.filter((i) => !['queued', 'running', 'pending'].includes(i.state)).length
  return (
    <div className="stack">
      {can('servers') && <OperationalTasks />}
      <Card
        title="任务记录"
        extra={can('systemJobs') && <button onClick={() => visit('systemJobs')}>查看定时任务</button>}
      >
        {list.filter}
        {list.message}
        {list.data &&
          (list.data.length ? (
            <AdminTable
              label="任务记录"
              items={list.data}
              rowKey={(v) => v.id}
              columns={[
                [
                  '任务类型',
                  (v) => (
                    <button className="itemName" onClick={() => select(v.id)}>
                      {name(v)}
                    </button>
                  ),
                ],
                ['操作人', (v) => v.operator],
                [
                  '对象或批次',
                  (v) => (
                    <span title={v.reference}>
                      {v.reference === v.target && v.action.includes('cloud-desk')
                        ? '—'
                        : v.reference || '—'}
                    </span>
                  ),
                ],
                ['请求时间', (v) => <time>{at(v.created)}</time>],
                ['请求结果', (v) => taskResults[v.result] || v.result],
              ]}
            />
          ) : (
            <Empty>没有符合条件的记录</Empty>
          ))}
        {list.pages}
        {open && (
          <Modal title="任务详情" drawer close={() => select('')}>
            {message}
            {x && (
              <div className="stack">
                <strong>
                  {name(x)} · {taskResults[x.result] || x.result}
                </strong>
                <Line label="请求编号">
                  <CopyValue label="请求编号" value={x.id} />
                </Line>
                <Line label="操作人">
                  {x.operator} · {at(x.created)}
                </Line>
                {detail?.reference && <Line label="对象或批次">{detail.reference}</Line>}
                {detail?.account && (
                  <Line label="云账号及地域">
                    {['#' + detail.account, detail.region, detail.project].filter(Boolean).join(' · ')}
                  </Line>
                )}
                {info.length > 0 && (
                  <>
                    <Line label="执行进度">
                      已结束 {completed} / {info.length} · 失败 {failed.length}
                    </Line>
                    {info.map((i) => (
                      <Line
                        key={i.id}
                        label={i.label || i.object}
                        onClick={
                          can(x.page)
                            ? () => visit(x.page, { id: maintenance ? i.object : i.id })
                            : undefined
                        }
                      >
                        {stepNames[i.state] || i.state}
                        {i.reason ? ' · ' + i.reason : ''}
                      </Line>
                    ))}
                    {maintenance && failed.length > 0 && can('servers') && (
                      <button onClick={() => visit('servers', { filter: 'retry', id: x.reference })}>
                        复核失败服务器（{failed.length} 台）
                      </button>
                    )}
                  </>
                )}
                {steps.map((i, k) => (
                  <Line key={k} label={i.name}>
                    {stepNames[i.state] || i.state}
                  </Line>
                ))}
                {x.result === 'saved' && (
                  <p>已保存到面板。实际可见范围和后续投递请在对应业务页面查看。</p>
                )}
                {x.result === 'scheduled' && (
                  <p>本次请求已安排定时发布。请在业务页面核对最新发布状态。</p>
                )}
                {cloud && (
                  <p>
                    {x.result === 'partial'
                      ? x.page === 'gtm'
                        ? '先回读云端记录，核对已完成步骤后只补做缺失变更。'
                        : '请在分发记录中核对各目标，仅重试失败项。'
                      : x.result === 'verify'
                        ? '结果待核实，请先在云端核对，不要重复提交。'
                        : x.result === 'confirmed'
                          ? ['dns', 'cf'].includes(x.page)
                            ? '厂商回读一致，公网解析仍受缓存和 TTL 影响。'
                            : '云端已返回验证结果。'
                          : '请求结果仅代表接口响应，实际状态请回到云端资源页核实。'}
                  </p>
                )}
                <div className="actions">
                  {can(x.page) && (
                    <button
                      onClick={() =>
                        visit(
                          x.page,
                          cloud
                            ? {
                                id: detail?.account ? String(detail.account) : undefined,
                                region: detail?.region,
                                project: detail?.project,
                                instance: detail?.reference,
                              }
                            : undefined,
                        )
                      }
                    >
                      查看{titles[x.page]}
                    </button>
                  )}
                  {can('audit') && (
                    <button onClick={() => visit('audit', { id: x.id })}>查看审计记录</button>
                  )}
                </div>
              </div>
            )}
          </Modal>
        )}
      </Card>
    </div>
  )
}
