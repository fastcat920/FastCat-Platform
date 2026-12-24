import { ListFilter } from './list-tools'
import { useState } from 'react'
import { ArrowUpRight, ChevronRight, ClipboardList, ShieldCheck } from 'lucide-react'
import { Card, Empty, Line, Modal, at, money, now, useApp, useLoad, useTask } from './ui'
import { useSpace, titles, useQuery } from './workspace'
import type { PageKey } from './workspace'
import type { CloudOverview } from './contracts'
import { topics } from './infra'
import { AdminTable } from './admin-table'
import { TaskCenter, useOperations } from './operations'

export function dateInput(stamp: number) {
  const d = new Date(stamp * 1000)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10)
}
export function dateValue(day: string, end = false) {
  if (!day) return 0
  const d = new Date(day + 'T00:00:00')
  if (end) d.setDate(d.getDate() + 1)
  return d.getTime() / 1000
}
type Issue = {
  id: string
  kind: string
  object: string
  level: string
  opened: number
  acknowledged: number
  resolved: number
  actor: string
  label: string
  notices: { state: string; id: string; created: number; attempts: number }[]
}
type Task = {
  id: string
  actor: string
  action: string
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
const actions: Record<string, string> = {
  maintenance: '服务器维护',
  routes: '部署线路',
  cloud: '资源变更',
  content: '编辑内容',
  releases: '版本发布',
  site: '官网更新',
}
const name = (x: Task) => actions[x.action.split('/')[3]] || x.action
export function Dashboard() {
  const { can, visit } = useSpace()
  const [when, change] = useState('today'),
    [start, from] = useState(dateInput(now())),
    [end, until] = useState(dateInput(now()))
  const range = { from: dateValue(start), until: dateValue(end, true) }
  const good = range.from && range.until > range.from
  const { data, message } = useQuery<Report>(
    '/v1/admin/workbench',
    good ? range : { from: dateValue(dateInput(now())), until: dateValue(dateInput(now()), true) },
  )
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
  if (s) stats.push(['等待接待', s.waiting, 'desk', 'waiting'], ['当前接待', s.active, 'desk', 'mine'])
  if (data?.issues)
    stats.push(
      ['未恢复告警', data.issues.length, 'alerts'],
      ['近期操作', data.tasks?.length ?? '—', 'tasks'],
    )
  const pending: [string, number, PageKey, string?][] = []
  if (f)
    pending.push(
      ['待支付订单', f.pending, 'orders', 'pending'],
      ['待审核提现', f.withdrawals, 'withdrawals', 'requested'],
      ['待复核退款', f.refunds, 'reconcile', 'review'],
    )
  if (m) pending.push(['在售套餐缺少启用线路', m.missing, 'plans', 'unbound'])
  if (s)
    pending.push(['未读会话', s.unread, 'desk', 'unread'], ['等待接待', s.waiting, 'desk', 'waiting'])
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
          <div className="statStrip">
            {stats.slice(0, 4).map(([label, value, key, filter]) => (
              <button
                className="statCell"
                key={label}
                onClick={() =>
                  visit(key, { filter, ...(filter === 'paid' || filter === 'registered' ? range : {}) })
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
          <div className="dashboardGrid">
            <Card title="待办事项" extra={<ClipboardList />}>
              {pending.map(([title, count, key, filter]) => (
                <Line key={title} label={title} onClick={() => visit(key, { filter })}>
                  <strong>{count}</strong>
                </Line>
              ))}
              {data.issues?.slice(0, 5).map((x) => (
                <Line
                  key={x.id}
                  label={topics[x.kind] || x.kind}
                  onClick={() => visit('alerts', { id: x.id })}
                >
                  {at(x.opened)}
                </Line>
              ))}
              {!pending.length && !data.issues?.length && <Empty>暂无待办事项</Empty>}
            </Card>
            <Card title={can('tasks') ? '最近任务' : '常用入口'} extra={<ShieldCheck />}>
              {can('tasks') ? (
                <>
                  {data.tasks?.slice(0, 5).map((x) => (
                    <Line key={x.id} label={name(x)} onClick={() => visit('tasks', { id: x.id })}>
                      {x.outcome === 'failed' ? '失败' : at(x.created)}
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

export function Alerts() {
  const { can, visit, target } = useSpace()
  const { api, reload, notify } = useApp(),
    { busy, run } = useTask()
  const { data, message } = useLoad<Issue[]>('/v1/admin/alerts')
  const [selected, show] = useState(target.id || ''),
    [query, filter] = useState(''),
    [status, change] = useState('active'),
    [level, severity] = useState(''),
    [kind, type] = useState(''),
    [since, date] = useState('')
  const issue = data?.find((x) => x.id === selected)
  const rows =
    data?.filter(
      (x) =>
        (status === 'all' ||
          (status === 'resolved' ? x.resolved : !x.resolved && (status !== 'new' || !x.acknowledged))) &&
        (!level || level === x.level) &&
        (!kind || kind === x.kind) &&
        x.opened >= dateValue(since) &&
        (x.label + x.object).toLowerCase().includes(query.toLowerCase()),
    ) || []
  const destination =
    issue?.kind === 'line'
      ? 'lines'
      : issue?.kind === 'agent'
        ? 'servers'
        : issue?.kind === 'configuration'
          ? 'config'
          : undefined
  return (
    <div className="stack">
      <Card
        title="告警中心"
        extra={
          data && (
            <span className="caption">
              未恢复 {data.filter((x) => !x.resolved).length} · 已确认未恢复{' '}
              {data.filter((x) => x.acknowledged && !x.resolved).length}
            </span>
          )
        }
      >
        <ListFilter>
          <div className="finder">
            <input
              type="search"
              aria-label="查找告警"
              placeholder="对象名称或编号"
              onChange={(e) => filter(e.target.value)}
            />
            <select aria-label="来源" onChange={(e) => type(e.target.value)}>
              <option value="">全部来源</option>
              {[...new Set(data?.map((x) => x.kind))].map((k) => (
                <option key={k} value={k}>
                  {topics[k] || k}
                </option>
              ))}
            </select>
            <select aria-label="严重程度" onChange={(e) => severity(e.target.value)}>
              <option value="">全部级别</option>
              <option value="critical">严重</option>
              <option value="warning">提醒</option>
            </select>
            <select aria-label="告警状态" onChange={(e) => change(e.target.value)}>
              <option value="active">未恢复</option>
              <option value="new">未确认</option>
              <option value="resolved">已恢复</option>
              <option value="all">全部状态</option>
            </select>
            <input type="date" aria-label="发生日期从" onChange={(e) => date(e.target.value)} />
          </div>
        </ListFilter>
        {message}
        {rows.length ? (
          <AdminTable
            label="告警记录"
            items={rows}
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
              ['来源', (x) => topics[x.kind] || x.kind],
              ['级别', (x) => (x.level === 'critical' ? '严重' : '提醒')],
              ['首次发生', (x) => at(x.opened)],
              ['状态', (x) => (x.resolved ? '已恢复' : x.acknowledged ? '已确认未恢复' : '待确认')],
              ['处理人', (x) => x.actor || '—'],
              ['操作', (x) => <button onClick={() => show(x.id)}>详情</button>],
            ]}
          />
        ) : (
          data && <Empty>暂无符合条件的告警</Empty>
        )}
        {issue && (
          <Modal title="告警详情" drawer close={() => show('')} locked={busy}>
            <div className="stack">
              <strong>
                {issue.label} · {topics[issue.kind]}
              </strong>
              <Line label="首次发生">{at(issue.opened)}</Line>
              {!!issue.acknowledged && (
                <Line label="确认时间">
                  {at(issue.acknowledged)} · {issue.actor}
                </Line>
              )}
              <Line label="恢复时间">{issue.resolved ? at(issue.resolved) : '未恢复'}</Line>
              {issue.notices.map((n) => (
                <Line key={n.id} label={'通知 · ' + at(n.created)}>
                  {n.state} · {n.attempts} 次
                </Line>
              ))}
              {destination && can(destination) && (
                <button onClick={() => visit(destination, { id: issue.object })}>
                  查看{titles[destination]}
                </button>
              )}
              {!issue.resolved && !issue.acknowledged && (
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
            </div>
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
      title="通知队列"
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
        groups={() => visit('servers', { filter: 'pools' })}
      />
    </Card>
  )
}
export function Tasks() {
  const { can, visit, target } = useSpace()
  const { data, message } = useQuery<Report>('/v1/admin/workbench', {
    from: dateValue(dateInput(now() - 29 * 86400)),
    until: dateValue(dateInput(now()), true),
  })
  const [q, filter] = useState(target.id || '')
  const rows = data?.tasks?.filter((x) => [x.actor, x.id, x.target, name(x)].join(' ').includes(q))
  return (
    <div className="stack">
      {can('servers') && <OperationalTasks />}
      <Card
        title="最近 30 天操作"
        extra={
          <ListFilter>
            <input
              type="search"
              placeholder="操作人、对象或批次"
              aria-label="任务筛选"
              value={q}
              onChange={(e) => filter(e.target.value)}
            />
          </ListFilter>
        }
      >
        {message}
        {rows?.length ? (
          <AdminTable
            label="任务记录"
            items={rows}
            rowKey={(x) => x.id}
            columns={[
              ['类型', name],
              ['操作人', (x) => x.actor],
              ['对象', (x) => x.target || '—'],
              ['时间', (x) => at(x.created)],
              [
                '请求结果',
                (x) => (x.outcome === 'ok' ? '已提交' : x.outcome === 'failed' ? '失败' : '处理中'),
              ],
              [
                '操作',
                (x) => {
                  if (x.action.includes('/cloud')) return null
                  if (x.action.includes('/content'))
                    return (
                      <>
                        {(['library', 'documents'] as const).filter(can).map((k) => (
                          <button key={k} onClick={() => visit(k)}>
                            查看{titles[k]}
                          </button>
                        ))}
                      </>
                    )
                  const key: PageKey = x.action.includes('/releases')
                    ? 'versions'
                    : x.action.includes('/site')
                      ? 'site'
                      : x.action.includes('/maintenance')
                        ? 'servers'
                        : 'lines'
                  return can(key) ? (
                    <button onClick={() => visit(key, { id: x.target })}>查看{titles[key]}</button>
                  ) : null
                },
              ],
            ]}
          />
        ) : (
          data && <Empty>没有符合条件的记录</Empty>
        )}
      </Card>
    </div>
  )
}
