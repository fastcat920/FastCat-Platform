import { useState } from 'react'
import { Card, useApp, useLoad } from './ui'

type Report = {
  users: number
  groups?: number
  plans?: number
  orders?: number
  legacy_devices?: number
  legacy_nodes?: number
  issues?: { code: string; legacy_id: number }[]
}
type Pending = { id: string; expires: number; checks: number; report: Report }
type Status = {
  enabled: boolean
  legacy: boolean
  events?: { action: string; at: string; outcome: string }[]
  converter: boolean
  pending?: Pending
  history?: { source: string; at: string; report: Report }[]
}
type Result = Partial<Pending> & {
  missing?: string[]
  counts?: Record<string, number>
  blocked?: string
}
const fields = [
  ['面板数据库', 'MySQL · mysqldump'],
  ['设备数据库', 'PostgreSQL · pg_dump 纯文本 COPY'],
  ['冻结资料', 'JSON · 可在初检后补充'],
]
const names: Record<string, string> = {
  source: '来源标识',
  captured: '冻结时间',
  controls: '独立对账数',
  verified_sessions: '已核实会话',
  opening_balances: '期初余额',
  traffic_barriers: '流量结算记录',
  referral_terms: '返佣权益',
  policy: '套餐策略',
}
function Summary({ r }: { r: Report }) {
  return (
    <div className="migrationSummary">
      <span>用户 {r.users}</span>
      <span>套餐 {r.plans ?? 0}</span>
      <span>权限组 {r.groups ?? 0}</span>
      <span>设备 {r.legacy_devices ?? 0}</span>
      <span>订单 {r.orders ?? 0}</span>
      <span>旧节点 {r.legacy_nodes ?? 0}</span>
    </div>
  )
}
export function MigrationUpload({ done }: { done: () => void }) {
  const { api } = useApp()
  const { data, message, refresh } = useLoad<Status>('/v1/admin/migration/status', 15000, true)
  const [files, set] = useState<(File | undefined)[]>([])
  const [result, show] = useState<Result>()
  const [note, tell] = useState('')
  const [busy, wait] = useState(false)
  const [confirm, accept] = useState(false)
  const pending = data?.pending
  const staged = !!pending?.checks
  const size = files.reduce((n, f) => n + (f?.size ?? 0), 0)
  const large = size > 256 * 1024 * 1024
  async function run(action: string) {
    if (busy) return
    tell('')
    wait(true)
    show(undefined)
    try {
      const reply =
        action === 'preview'
          ? await api.previewMigration<Result>(files[0]!, files[1]!, files[2])
          : await api.request<Result>('/v1/admin/migration/' + action, { id: pending?.id })
      show(reply)
      if (!reply.blocked && !reply.missing) {
        accept(false)
        if (action === 'preview') set([])
        if (action === 'commit') {
          tell('迁移已提交。请核对权限组及节点状态。')
          done()
        }
        if (action === 'rollback') tell(staged ? '迁移事务已回退。' : '预览已取消。')
      }
    } catch {
      tell('请求未完成，请刷新迁移记录确认结果，再决定是否重试。')
    } finally {
      refresh()
      wait(false)
    }
  }
  return (
    <>
      <Card
        title="数据库迁移"
        extra={
          <button disabled={busy} onClick={refresh}>
            刷新记录
          </button>
        }
      >
        {message}
        {data && !pending && (
          <>
            <p className="caption">
              从同一停写时间点导出两份备份。支持 .sql、.sql.gz 或分库 JSON，上传合计不超过 256
              MiB，解压后每份 SQL 上限 2 GiB，JSON 上限 64 MiB。旧设备服务暂时保留。
            </p>
            <div className="migrationFiles">
              {fields.map(([title, description], i) => (
                <label key={title}>
                  {title}
                  <small>{description}</small>
                  <input
                    type="file"
                    disabled={busy}
                    accept={i === 2 ? '.json' : '.sql,.gz,.json'}
                    onChange={(e) => {
                      const next = files.slice()
                      next[i] = e.target.files?.[0]
                      set(next)
                      show(undefined)
                      tell('')
                    }}
                  />
                </label>
              ))}
            </div>
            {data.enabled && (
              <p>
                {data.legacy
                  ? '旧客户端兼容接口已启用，请确保只有一套设备服务在写入。'
                  : '当前仅允许迁移，尚未接管旧客户端请求。'}
              </p>
            )}
            {!data.enabled && (
              <p>迁移尚未启用，可初检备份。执行迁移前需在服务端配置迁移密钥、旧网关密钥和兼容期限。</p>
            )}
            {!data.converter && <p role="alert">服务器缺少 Python 3，无法解析备份。</p>}
            {(!files[0] || !files[1]) && (
              <p role="status">
                请选择
                {!files[0] && !files[1] ? '面板和设备数据库' : !files[0] ? '面板数据库' : '设备数据库'}
                备份。
              </p>
            )}
            {large && <p role="alert">上传合计超过 256 MiB，请压缩 SQL 后重试。</p>}
            <button
              className="primary"
              disabled={busy || !files[0] || !files[1] || large || !data.converter}
              onClick={() => run('preview')}
            >
              检查兼容性并预览
            </button>
          </>
        )}
        {result?.missing && (
          <div role="alert">
            <p>
              已读取用户 {result.counts?.v2_user ?? 0} 人、设备 {result.counts?.dg_devices ?? 0}{' '}
              台。请补齐以下资料后重新检查。
            </p>
            {result.missing.map((k) => names[k] || k).join('、')}
          </div>
        )}
        {result?.blocked && (
          <p role="alert">
            {result.blocked}{' '}
            {result.report?.issues
              ?.slice(0, 5)
              .map((i) => i.code + ' #' + i.legacy_id)
              .join('、')}
          </p>
        )}
        {pending && (
          <>
            <h3>{staged ? '一致性核验通过 · ' + pending.checks + ' 项' : '迁移预览 · 尚未写入'}</h3>
            <Summary r={pending.report} />
            <p>
              {staged
                ? '数据尚未提交，逾期自动回退。提交后需要用备份恢复。请在以下时间前确认 '
                : '执行后先在事务中核验，通过后再确认提交。预览有效至 '}
              {new Date(pending.expires * 1000).toLocaleTimeString()}
            </p>
            <label>
              <input type="checkbox" checked={confirm} onChange={(e) => accept(e.target.checked)} />{' '}
              {staged ? '已核对结果，确认提交到当前数据库' : '已备份目标库，并暂停旧面板和设备网关写入'}
            </label>
            <div className="migrationSummary">
              <button disabled={busy} onClick={() => run('rollback')}>
                {staged ? '回退本次迁移' : '取消预览'}
              </button>
              <button
                className="primary"
                disabled={busy || !confirm}
                onClick={() => run(staged ? 'commit' : 'stage')}
              >
                {staged ? '确认提交' : '执行迁移并核验'}
              </button>
            </div>
          </>
        )}
        {busy && <p role="status">处理中，请稍候…</p>}
        {note && <p role="status">{note}</p>}
      </Card>
      {!!data?.events?.length && (
        <details>
          <summary>迁移操作记录</summary>
          {data.events.map((e) => (
            <p key={e.at + e.action}>
              {new Date(e.at).toLocaleString()} ·{' '}
              {e.action.endsWith('/commit')
                ? '提交'
                : e.action.endsWith('/rollback')
                  ? '取消或回退'
                  : '执行核验'}{' '}
              · {e.outcome === 'ok' ? '成功' : e.outcome === 'started' ? '待确认' : '失败'}
            </p>
          ))}
        </details>
      )}
      {!!data?.history?.length && (
        <Card title="迁移记录">
          {data.history.map((row) => (
            <div key={row.source}>
              {row.source} · {new Date(row.at).toLocaleString()} · 已提交
              <Summary r={row.report} />
            </div>
          ))}
        </Card>
      )}
    </>
  )
}
