import { useState } from 'react'
import { Card, useApp, useLoad } from './ui'

type Report = {
  users: number
  groups?: number
  plans?: number
  orders?: number
  legacy_devices?: number
  replaced?: number
  replaced_plans?: number
  replaced_groups?: number
  replaced_articles?: number
  max_member_id?: number
  invite_codes?: number
  avatar_files?: number
  avatars?: number
  retired_staff?: number
  managers?: number
  login_managers?: number
  settlements?: number
  settlement_cents?: number
  commission_cents?: number
  archived_entries?: number
  legacy_nodes?: number
  issues?: { code: string; legacy_id: number }[]
}
type Pending = { id: string; expires: number; checks: number; report: Report }
type Status = {
  data_only?: boolean
  enabled: boolean
  legacy: boolean
  events?: { action: string; at: string; outcome: string }[]
  converter: boolean
  pending?: Pending
  history?: { source: string; at: string; report: Report }[]
}
type Result = Partial<Pending> & {
  review?: Record<string, string>
  missing?: string[]
  counts?: Record<string, number>
  blocked?: string
}
const fields = [
  ['面板数据库', 'MySQL · mysqldump'],
  ['设备数据库', 'PostgreSQL · pg_dump 纯文本 COPY'],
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
      {!!r.max_member_id && <span>旧库最大用户 ID {r.max_member_id}</span>}
      <span>套餐 {r.plans ?? 0}</span>
      <span>权限组 {r.groups ?? 0}</span>
      <span>设备 {r.legacy_devices ?? 0}</span>
      <span>订单 {r.orders ?? 0}</span>
      {!!r.invite_codes && <span>保留最新可用邀请码 {r.invite_codes} 个</span>}
      {!!r.avatar_files && (
        <span>
          自定义头像 {r.avatars ?? 0} / {r.avatar_files} 张
        </span>
      )}
      {!!r.replaced && <span>覆盖同编号或同邮箱账号 {r.replaced} 个</span>}
      {!!r.replaced_plans && <span>覆盖同编号套餐 {r.replaced_plans} 个</span>}
      {!!r.replaced_groups && <span>覆盖同编号权限组 {r.replaced_groups} 个</span>}
      {!!r.replaced_articles && <span>覆盖同编号公告或文档 {r.replaced_articles} 篇</span>}
      {!!r.retired_staff && <span>撤销原后台身份 {r.retired_staff} 个</span>}
      {!!r.managers && (
        <span>
          导入管理员 {r.managers} 人（可直接登录 {r.login_managers ?? 0} 人）
        </span>
      )}
      {!!r.settlements && (
        <span>
          直接邀请人佣金补发 {r.settlements} 笔 · ¥{((r.settlement_cents ?? 0) / 100).toFixed(2)} ·
          补发后佣金合计 ¥{((r.commission_cents ?? 0) / 100).toFixed(2)}
        </span>
      )}
      {!!r.archived_entries && <span>已归档流水 {r.archived_entries} 笔</span>}
      {!!r.legacy_nodes && <span>旧节点 {r.legacy_nodes}</span>}
    </div>
  )
}
const checks = {
  frozen: '两库在同一时点停写，旧面板、网关和定时任务已停止写入',
  settled: '已核实流量队列清空、节点无待报或未知批次、返佣全部结清',
  no_replay: '旧节点不会重传已计费批次，否则需用高级设置提供批次明细',
  checked: '已用旧系统独立核对以上数据，并确认人民币结算、上海时区及下方策略',
}
function Review({
  counts,
  enabled,
  busy,
  submit,
}: {
  counts: Record<string, string>
  enabled: boolean
  busy: boolean
  submit: (file: File) => void
}) {
  const [error, setError] = useState('')
  const only = counts.data_only === '1'
  const money = (n: string) => n.padStart(3, '0').replace(/(..)$/, '.$1')
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault()
        const form = new FormData(e.currentTarget)
        const review = {
          counts,
          captured: Math.floor(new Date(String(form.get('cut'))).getTime() / 1000),
          reset: Number(form.get('reset')),
          rate: Number(form.get('rate')),
          all_orders: form.get('orders') === 'all',
          ...Object.fromEntries(Object.keys(checks).map((k) => [k, form.has(k)])),
        }
        const file = form.get('addresses')
        let addresses
        setError('')
        if (Number(counts.missing_hosts) > 0) {
          try {
            if (!(file instanceof File) || file.size > 64 * 1024 * 1024) throw Error()
            addresses = JSON.parse(await file.text())
            if (
              Object.keys(addresses).length !== 1 ||
              !addresses.entry_hosts ||
              typeof addresses.entry_hosts !== 'object' ||
              Array.isArray(addresses.entry_hosts)
            )
              throw Error()
          } catch {
            setError('请选择导出脚本生成的 entry-hosts.json（最大 64 MiB）。')
            return
          }
        }
        submit(
          new File([JSON.stringify({ review: { ...review, addresses } })], 'review.json', {
            type: 'application/json',
          }),
        )
      }}
    >
      <h3>{only ? '数据初检' : '双库初检'} · 尚未写入</h3>
      <div className="migrationSummary">
        <span>用户 {counts.v2_user}</span>
        {counts.max_member_id && <span>最大用户 ID {counts.max_member_id}</span>}
        {Number(counts.avatars) > 0 && <span>自定义头像 {counts.avatars} 张</span>}
        <span>设备 {counts.dg_devices}</span>
        <span>套餐 {counts.v2_plan}</span>
        <span>权限组 {counts.v2_server_group}</span>
        {!only && <span>节点 {counts.nodes}</span>}
        <span>订单 {counts.v2_order}</span>
        <span>余额 ¥{money(counts.balance)}</span>
        <span>佣金 ¥{money(counts.commission_balance)}</span>
        <span>上传 {counts.u} B</span>
        <span>下载 {counts.d} B</span>
      </div>
      <p>
        以上统计来自上传文件。请与旧系统对账。
        {only
          ? '不迁入旧登录状态，用户需在新客户端重新登录。'
          : '双库模式不导入未验证的业务会话，部分用户需重新登录。'}
      </p>
      {Number(counts.missing_hosts) > 0 && (
        <div>
          <p>
            有 {counts.missing_hosts}{' '}
            个入口缺少明文地址。初检已完成，正式预览前请补充入口地址清单，无需完整冻结资料。
          </p>
          <p>
            在旧面板根目录使用 tools/fcboard/export-entry-hosts.php 导出同一停写时点的清单。请勿上传 .env
            或 APP_KEY。
          </p>
          <label>
            入口地址清单（entry-hosts.json）{' '}
            <input name="addresses" type="file" accept=".json" required disabled={busy} />
          </label>
        </div>
      )}
      {error && <p role="alert">{error}</p>}
      {only && <p>以停写时账户余额和佣金为期初。历史流水单独归档，不再计入余额。</p>}
      {Number(counts.pending_postings) > 0 && (
        <p role="alert">
          有 {counts.pending_postings} 笔未结清流水，其中提现 {counts.pending_withdrawals}{' '}
          笔。请在旧系统核实并结清，再重新导出面板库。
        </p>
      )}
      <fieldset disabled={busy || !enabled || Number(counts.pending_postings) > 0}>
        <legend>确认旧系统设置</legend>
        <div className="migrationFiles">
          <label>
            停写时间（本机时区）
            <input type="datetime-local" name="cut" step="1" required />
          </label>
          <label>
            默认流量重置
            <select name="reset" required defaultValue="">
              <option value="">请选择</option>
              <option value="0">每月 1 日</option>
              <option value="1">每月到期对应日</option>
              <option value="2">不重置</option>
              <option value="4">每年到期对应日</option>
            </select>
          </label>
          <label>
            默认返佣范围
            <select name="orders" required defaultValue="">
              <option value="">请选择</option>
              <option value="first">仅首次订单</option>
              <option value="all">所有订单</option>
            </select>
          </label>
          <label>
            兜底返佣比例（%）
            <input name="rate" type="number" required min="0" max="100" step="1" />
          </label>
        </div>
        {Object.entries(checks)
          .filter(([k]) => !only || k !== 'no_replay')
          .map(([key, text]) => (
            <p key={key}>
              <label>
                <input type="checkbox" required name={key} />{' '}
                {only && key === 'settled'
                  ? '已核实流量队列清空、节点无待报或未知批次。未结返佣按订单记录全额补至直接邀请人佣金账户，不按多级拆分'
                  : only && key === 'frozen'
                    ? '已确认备份时间和源库停写状态'
                    : text}
              </label>
            </p>
          ))}
        <button type="submit" className="primary">
          核对并生成迁移预览
        </button>
      </fieldset>
    </form>
  )
}

export function MigrationUpload({ done }: { done: () => void }) {
  const { api } = useApp()
  const { data, message, refresh } = useLoad<Status>('/v1/admin/migration/status', 15000, true)
  const [files, set] = useState<(File | undefined)[]>([])
  const [result, show] = useState<Result>()
  const [review, setReview] = useState<Record<string, string>>()
  const [note, tell] = useState('')
  const [busy, wait] = useState(false)
  const [confirm, accept] = useState(false)
  const pending = data?.pending
  const staged = !!pending?.checks
  const size = files.reduce((n, f) => n + (f?.size ?? 0), 0)
  const large = size > 256 * 1024 * 1024
  function selectFile(i: number, file?: File) {
    const next = files.slice()
    next[i] = file
    set(next)
    show(undefined)
    setReview(undefined)
    tell('')
  }
  async function run(action: string, supplement?: File) {
    if (busy) return
    tell('')
    wait(true)
    show(undefined)
    try {
      const reply =
        action === 'preview'
          ? await api.previewMigration<Result>(files[0]!, files[1], supplement ?? files[2], files[3])
          : await api.request<Result>('/v1/admin/migration/' + action, { id: pending?.id })
      show(reply)
      if (reply.review) {
        setReview(reply.review)
        return
      }
      if (!reply.blocked && !reply.missing) {
        accept(false)
        if (action === 'preview') {
          set([])
          setReview(undefined)
        }
        if (action === 'commit') {
          tell(
            data?.data_only
              ? '迁移已提交。请用导入的管理员账号和密码重新登录。'
              : '迁移已提交。请核对权限组及节点状态。',
          )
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
              {data.data_only
                ? '只需上传面板库。设备库可选，用于迁入历史设备及独立设备限制。旧节点、入口和登录会话不导入，无需提供旧网关密钥或入口清单。'
                : '从同一停写时间点导出两份备份。'}
              支持 .sql、.sql.gz 或分库 JSON，上传合计不超过 256 MiB，解压后每份 SQL 上限 2 GiB，JSON
              上限 64 MiB。
            </p>
            <div className="migrationFiles">
              {fields.map(([title, description], i) => (
                <label key={title}>
                  {title}
                  {data.data_only && i === 1 ? '（可选）' : ''}
                  <small>{description}</small>
                  <input
                    type="file"
                    disabled={busy}
                    accept=".sql,.gz,.json"
                    onChange={(e) => selectFile(i, e.target.files?.[0])}
                  />
                </label>
              ))}
              <label>
                头像文件（可选）
                <small>旧站 storage/app/avatars 的 ZIP，上限 64 MiB</small>
                <input
                  type="file"
                  accept=".zip"
                  disabled={busy}
                  onChange={(e) => selectFile(3, e.target.files?.[0])}
                />
              </label>
            </div>
            {Number(review?.avatars) > 0 && !files[3] && (
              <p role="alert">
                数据库只包含头像文件名。未选头像包，{review?.avatars} 个自定义头像将保留为默认头像。
              </p>
            )}
            {!data.data_only && (
              <details>
                <summary>高级设置 · 冻结资料 JSON{files[2] ? '（已选择）' : ''}</summary>
                <p>有独立对账文件、已验证会话或历史批次时，上传完整冻结资料并按原流程校验。</p>
                <label>
                  冻结资料{' '}
                  <input
                    type="file"
                    disabled={busy}
                    accept=".json"
                    onChange={(e) => selectFile(2, e.target.files?.[0])}
                  />
                </label>
              </details>
            )}
            {!data.data_only && data.enabled && (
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
            {(!files[0] || (!data.data_only && !files[1])) && (
              <p role="status">
                请选择
                {data.data_only
                  ? '面板数据库'
                  : !files[0] && !files[1]
                    ? '面板和设备数据库'
                    : !files[0]
                      ? '面板数据库'
                      : '设备数据库'}
                备份。
              </p>
            )}
            {large && <p role="alert">上传合计超过 256 MiB，请压缩 SQL 后重试。</p>}
            {review ? (
              <Review
                counts={review}
                busy={busy}
                enabled={data.enabled}
                submit={(f) => run('preview', f)}
              />
            ) : (
              <button
                className="primary"
                disabled={
                  busy || !files[0] || (!data.data_only && !files[1]) || large || !data.converter
                }
                onClick={() => run('preview')}
              >
                {busy ? '正在解析备份…' : '检查兼容性并预览'}
              </button>
            )}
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
              .map((i) =>
                i.code === 'commission_needs_review'
                  ? '订单已有返佣证据或收款信息异常，请核对订单 #' + i.legacy_id
                  : i.code === 'no_login_manager'
                    ? '未找到可直接登录的管理员，请核对旧库管理员状态和密码格式'
                    : i.code + ' #' + i.legacy_id,
              )
              .join('、')}
          </p>
        )}
        {pending && (
          <>
            <h3>{staged ? '一致性核验通过 · ' + pending.checks + ' 项' : '迁移预览 · 尚未写入'}</h3>
            <Summary r={pending.report} />
            {data?.data_only && (
              <p>
                提交后，用户、套餐、权限组、订单、公告和文档沿用旧编号。同编号记录以备份为准，同邮箱账号也会被覆盖，原会话失效。每人只保留最新可用邀请码。原管理员权限全部撤销，按备份重新分配。请确认能使用导入的管理员账号登录。
              </p>
            )}
            <p>
              {staged
                ? '数据尚未提交，逾期自动回退。提交后需要用备份恢复。请在以下时间前确认 '
                : '执行后先在事务中核验，通过后再确认提交。预览有效至 '}
              {new Date(pending.expires * 1000).toLocaleTimeString()}
            </p>
            <label>
              <input type="checkbox" checked={confirm} onChange={(e) => accept(e.target.checked)} />{' '}
              {staged ? '已核对结果，确认提交到当前数据库' : '已备份目标库，并暂停源库写入'}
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
