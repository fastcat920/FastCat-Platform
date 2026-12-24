import { useState } from 'react'
import { RefreshCw } from 'lucide-react'
import { useApp, useLoad, Empty, now } from './ui'
import { timestamp } from './operators'
import './announcement-stats.css'

const names = { inbox: '站内', push: '推送', telegram: 'Telegram', mail: '邮件' }
type Channel = keyof typeof names
type Data = {
  round: number
  starts: number
  issued: number
  cancelled: boolean
  targets: number
  pending: number
  received: number
  readers: number
  targetReaders: number
  opened: number
  targetOpens: number
  appOpens: number
  memberOpens: number
  banners: number
  prompts: number
  pageViews: number
  channels: {
    channel: Channel
    accounts: number
    total: number
    attempts: number
    accepted: number
    waiting: number
    skipped: number
    failed: number
    uncertain: number
  }[]
  reasons: { channel: Channel; state: 'failed' | 'unknown' | 'skipped'; code: string; total: number }[]
}
const hints: Record<string, string> = {
  CHECK_PROVIDER: '发送状态待确认',
  NO_DEVICE: '暂无可用设备',
  NOT_BOUND: '未绑定账号',
  WITHDRAWN: '公告已撤回或被替换',
  SHOWN: '已在前台展示',
  DEVICE_CHANGED: '设备或授权已变化',
  FALLBACK_NOT_NEEDED: '无需补发',
  STALE_EVENT: '消息已失效',
  ALREADY_SENT: '已通过其他渠道通知',
  READ: '账号已读',
  DISABLED: '渠道已停用',
  MUTED: '个人已关闭提醒',
  ALREADY_QUEUED: '已有待发提醒',
  EXPIRED: '已过期',
  PREFERENCES: '个人偏好已关闭',
  REVOKED: '授权已变更',
}
const pct = (n: number, total: number) =>
  total ? ((n * 100) / total).toLocaleString('zh-CN', { maximumFractionDigits: 1 }) + '%' : '—'
const num = (n?: number) => (n ?? 0).toLocaleString('zh-CN')
function Ratio({ text, count, outOf }: { text: string; count: number; outOf: number }) {
  return (
    <div className="annRate">
      <span>{text}</span>
      <progress aria-label={text} value={count || 0} max={outOf || 1} />
      <b>{pct(count ?? 0, outOf)}</b>
    </div>
  )
}
export function AnnouncementStats({
  id,
  title,
  published,
}: {
  id: string
  title: string
  published: boolean
}) {
  const { reload } = useApp()
  const { data, message, loading } = useLoad<Data[]>(
    '/v1/admin/announcements/' + id + '/stats',
    30000,
    true,
  )
  const [selected, select] = useState<number>()
  const d = data?.find((row) => row.round === selected) ?? data?.[0]
  if (!d) return message ?? <Empty>暂无数据</Empty>
  const stats = [
    ['目标账号', d.targets],
    ['已读账号', d.readers],
    ['打开正文', d.opened],
    ['官网浏览次数', d.pageViews],
  ] as const
  return (
    <div className="annReport">
      {message}
      <header>
        <strong>{title}</strong>
        <button onClick={reload} aria-label="刷新统计" disabled={loading}>
          <RefreshCw size={15} />
        </button>
      </header>
      <div className="annRun">
        {data && data.length > 1 ? (
          <select aria-label="发布轮次" value={d.round} onChange={(e) => select(Number(e.target.value))}>
            {data.map((r) => (
              <option key={r.round} value={r.round}>
                {r.round ? '第 ' + r.round + ' 轮' : '旧版公告'}
              </option>
            ))}
          </select>
        ) : (
          <b>{d.round ? '第 ' + d.round + ' 轮' : published ? '旧版公告' : '尚未发布'}</b>
        )}
        <span>
          {d.cancelled
            ? '已停止提醒'
            : d.issued
              ? '已生成通知'
              : d.starts > now()
                ? '等待定时发布'
                : d.round
                  ? '等待分发'
                  : '无历史发送统计'}
          {d.issued || d.starts ? ' · ' + timestamp(d.issued || d.starts) : ''}
        </span>
      </div>
      <dl className="annMeasures">
        {stats.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{num(value)}</dd>
          </div>
        ))}
      </dl>
      <section>
        <h3>阅读情况</h3>
        {d.targets > 0 ? (
          <>
            <Ratio text="目标已读率" count={d.targetReaders} outOf={d.targets} />
            <Ratio text="正文打开率" count={d.targetOpens} outOf={d.targets} />
            <p>
              目标账号中有 {num(d.targets - d.targetReaders)} 人未读
              {d.pending > 0 ? '，' + num(d.pending) + ' 人等待处理' : ''}。比率按分发时的目标账号计算。
            </p>
          </>
        ) : (
          <p>
            {d.round ? '当前没有目标账号，暂不计算比率。' : '从升级后开始统计阅读情况，旧公告不会补发。'}
          </p>
        )}
        <dl className="annBreakdown">
          <div>
            <dt>看过横幅</dt>
            <dd>{num(d.banners)}</dd>
          </div>
          <div>
            <dt>弹窗提醒</dt>
            <dd>{num(d.prompts)}</dd>
          </div>
          <div>
            <dt>首次在网页打开</dt>
            <dd>{num(d.memberOpens)}</dd>
          </div>
          <div>
            <dt>首次在客户端打开</dt>
            <dd>{num(d.appOpens)}</dd>
          </div>
        </dl>
        <p>同一账号跨设备只计一次。批量已读计入已读人数，打开正文单独统计。官网浏览可重复计次。</p>
      </section>
      <section>
        <h3>渠道发送</h3>
        {d.channels.length ? (
          <>
            <div className="annTable">
              <table aria-label="各渠道发送统计">
                <thead>
                  <tr>
                    {['渠道', '受理', '账号', '待发', '跳过', '失败', '待核实'].map((k) => (
                      <th key={k}>{k}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {d.channels.map((c) => (
                    <tr key={c.channel}>
                      <th scope="row">{names[c.channel]}</th>
                      <td data-metric="受理">{num(c.accepted)}</td>
                      <td data-metric="账号">{num(c.accounts)}</td>
                      <td data-metric="待发">{num(c.waiting)}</td>
                      <td data-metric="跳过">{num(c.skipped)}</td>
                      <td data-metric="失败">{num(c.failed)}</td>
                      <td data-metric="待核实">{num(c.uncertain)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <p>
              站内受理表示消息已入库。其他渠道按受理任务数统计。同一账号的多台设备收到推送，账号只计一次。
            </p>
          </>
        ) : (
          <p>暂无发送记录</p>
        )}
        {!!d.reasons.length && (
          <details>
            <summary>查看跳过、失败与待核实原因</summary>
            {d.reasons.map((x) => (
              <div key={[x.channel, x.state, x.code].join('/')} className="annReason">
                <span>
                  {names[x.channel]} · {hints[x.code] || x.code || '原因未记录'}
                </span>
                <b>{num(x.total)}</b>
              </div>
            ))}
          </details>
        )}
      </section>
    </div>
  )
}
