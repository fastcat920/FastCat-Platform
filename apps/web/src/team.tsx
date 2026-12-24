import { ListFilter } from './list-tools'
import { useState } from 'react'
import { UserRoundCheck } from 'lucide-react'
import type { Audit, Staff } from './contracts'
import { at, Card, Empty, Line, Modal, now, useApp, useLoad, useTask } from './ui'
import { AdminTable } from './admin-table'
import { useSpace } from './workspace'

const jobs: Record<string, [string, string]> = {
  manager: ['管理员', '全平台、员工授权、支付渠道和部署设置'],
  operator: ['运营', '会员管理、套餐定价、线路授权、发券与返佣'],
  finance: ['财务', '订单处理、钱包流水、对账及提现审核'],
  ops: ['运维', '服务器、线路、路由管理与云资源'],
  support: ['员工', '在线接待、快捷回复与经用户授权的诊断'],
  publisher: ['发布', '官网、公告文档、客户端版本和远程配置'],
}
const labels = (roles: string[]) => roles.map((k) => jobs[k]?.[0] || k).join('、')
export function AuditTrail() {
  const log = useLoad<Audit[]>('/v1/admin/audit')
  const staff = useLoad<Staff[]>('/v1/admin/staff')
  const [q, find] = useState(''),
    [state, set] = useState(''),
    [detail, show] = useState<Audit>()
  const name = (id: string) => staff.data?.find((s) => s.id === id)?.name || id
  const rows =
    log.data?.filter(
      (x) =>
        (!state || x.outcome === state) &&
        [x.action, name(x.actor), x.actor, x.target, x.id, labels(x.role.split(','))]
          .join(' ')
          .toLowerCase()
          .includes(q.toLowerCase()),
    ) || []
  const result: Record<string, string> = {
    ok: '成功',
    failed: '失败',
    denied: '拒绝',
    pending: '执行中',
  }
  return (
    <Card title="操作审计" extra={<span className="caption">最近 200 条 · 命中 {rows.length} 条</span>}>
      <ListFilter>
        <div className="finder">
          <input
            type="search"
            placeholder="员工、身份、操作、对象或请求编号"
            aria-label="审计搜索"
            onChange={(e) => find(e.target.value)}
          />
          <select aria-label="审计结果" onChange={(e) => set(e.target.value)}>
            <option value="">所有结果</option>
            {Object.entries(result).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </div>
      </ListFilter>
      {log.message || staff.message}
      {rows.length ? (
        <AdminTable
          label="审计日志"
          items={rows}
          rowKey={(x) => x.id}
          columns={[
            ['操作时间', (x) => at(x.at)],
            [
              '员工 / 当时身份',
              (x) => (
                <>
                  {name(x.actor)}
                  <small>{labels(x.role.split(','))}</small>
                </>
              ),
            ],
            ['操作', (x) => x.action.replace('/v1/admin/', ' ')],
            ['结果', (x) => result[x.outcome] || x.outcome],
            ['操作详情', (x) => <button onClick={() => show(x)}>详情</button>],
          ]}
        />
      ) : (
        log.data && <Empty>没有符合条件的审计记录</Empty>
      )}
      {detail && (
        <Modal drawer title="审计详情" close={() => show(undefined)}>
          <Line label="请求编号">{detail.id}</Line>
          <Line label="员工">{name(detail.actor)}</Line>
          <Line label="当时身份">{labels(detail.role.split(','))}</Line>
          <Line label="操作时间">{at(detail.at)}</Line>
          <Line label="操作">{detail.action}</Line>
          <Line label="操作对象">{detail.target || '—'}</Line>
          <Line label="结果">{result[detail.outcome] || detail.outcome}</Line>
          <p>{detail.reason}</p>
        </Modal>
      )}
    </Card>
  )
}
type Seat = {
  id: string
  name: string
  enabled: boolean
  desk_seen: number
  duty: boolean
  automatic: boolean
  chats: { id: string; latest: number }[]
  handled: number
}
export function Seats() {
  const { api, reload, notify } = useApp(),
    { visit } = useSpace()
  const { busy, run } = useTask()
  const { data, message } = useLoad<{ seats: Seat[]; waiting: number; oldest: number }>(
    '/v1/admin/seats',
  )
  const [owner, pick] = useState(''),
    [q, filter] = useState(''),
    [state, select] = useState('')
  const [returning, ask] = useState('')
  const label = (s: Seat) => (!s.enabled ? '停用' : s.desk_seen > now() - 60 ? '在线' : '离线')
  const rows = data?.seats.filter((x) => x.name.includes(q) && (!state || label(x) === state)) || []
  const person = data?.seats.find((x) => x.id === owner)
  return (
    <Card
      title="坐席管理"
      extra={
        <button onClick={() => visit('members')}>
          <UserRoundCheck />
          管理用户权限
        </button>
      }
    >
      {message}
      {data && (
        <>
          <p className="caption">
            等待接待 {data.waiting} · 当前接待 {data.seats.reduce((a, x) => a + x.chats.length, 0)} ·
            最早等待 {data.oldest ? at(data.oldest) : '—'}
          </p>
          <ListFilter>
            <div className="finder">
              <input
                aria-label="查找坐席"
                placeholder="坐席姓名"
                onChange={(e) => filter(e.target.value)}
              />
              <select aria-label="坐席状态" onChange={(e) => select(e.target.value)}>
                <option value="">全部坐席</option>
                <option>在线</option>
                <option>离线</option>
                <option>停用</option>
              </select>
            </div>
          </ListFilter>
          <AdminTable
            label="坐席列表"
            items={rows}
            rowKey={(s) => s.id}
            columns={[
              ['坐席', (s) => s.name],
              ['状态', label],
              ['值班', (s) => (s.duty ? (s.automatic ? '自动接待' : '手动接待') : '未值班')],
              ['当前会话', (s) => s.chats.length],
              ['近 24 小时接待', (s) => s.handled],
              ['最近活跃', (s) => (s.desk_seen ? at(s.desk_seen) : '—')],
              ['操作', (s) => <button onClick={() => pick(s.id)}>查看会话</button>],
            ]}
          />
        </>
      )}
      {person && (
        <Modal drawer title={person.name + ' · 当前会话'} close={() => pick('')}>
          {person.chats.map((t) => (
            <Line key={t.id} label={'会话 ' + t.id.slice(-6) + ' · ' + at(t.latest)}>
              <button onClick={() => ask(t.id)}>退回队列</button>
            </Line>
          ))}
          {!person.chats.length && <Empty>暂无会话</Empty>}
          {returning && (
            <Modal title="退回队列" locked={busy} close={() => ask('')}>
              <p>会话记录将保留，新的坐席需重新获得用户授权。</p>
              <button
                className="primary full"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    await api.request('/v1/admin/seats/' + returning + '/return', { owner: person.id })
                    ask('')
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
