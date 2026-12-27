import { useState, type ReactNode } from 'react'
import { RefreshCw } from 'lucide-react'
import { AdminTable } from './admin-table'
import { Card, Empty, useApp, useLoad, useQuery } from './ui'
import { FieldFilter, type Fields, type Condition, encodeConditions } from './field-filter'
import { timestamp } from './operators'

const root = '/v1/admin/notifications'
export const states = {
  queued: '待发送',
  sending: '发送中',
  accepted: '已受理',
  skipped: '已跳过',
  failed: '失败',
  unknown: '结果未知',
}
const sources = { mail: '邮件', push: '客服推送', telegram: 'TG Bot', webhook: 'Webhook' }
const topics = {
  message: '客服消息',
  alert: '运行告警',
  publication: '内容发布',
  manual: '批量邮件',
  coupon: '优惠券到账',
  traffic: '流量提醒',
  expire: '套餐到期',
  visitor: '新咨询',
  reply: '客服回复',
  test: '渠道测试',
  certificate: '证书提醒',
  external: '云告警',
  other: '其他通知',
}
type LegacyRecord = {
  id: number
  source: keyof typeof sources
  state: keyof typeof states
  kind: keyof typeof topics
  member?: number
  created: number
  updated: number
  attempts: number
}
type Status = {
  pending: number
  late: number
  unknown: number
  failed: number
  invalid: number
  archived: number
}
function Overview({ archive }: { archive: boolean }) {
  const { data, message } = useLoad<Status>(root + '/status')
  if (!data) return message
  if (archive)
    return (
      <p className="caption">
        原渠道继续处理旧任务。此处只读，缺少回执的历史提醒标为结果未知。已迁移 {data.archived}{' '}
        条会员权益消息。
      </p>
    )
  return (
    <dl className="noticeCounters" aria-label="通知中心运行情况">
      {(
        [
          ['待处理', data.pending, false],
          ['延迟超过 3 分钟', data.late, true],
          ['24 小时失败', data.failed, true],
          ['24 小时结果未知', data.unknown, true],
          ['24 小时事件异常', data.invalid, true],
        ] as const
      ).map(([label, count, warn]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd className={warn && count ? 'needsAttention' : ''}>{count}</dd>
        </div>
      ))}
    </dl>
  )
}
export function NoticeHistoryPanel({ children }: { children: ReactNode }) {
  const { reload } = useApp()
  const [archive, select] = useState(false)
  return (
    <Card
      title="发送记录"
      extra={
        <>
          <div className="noticeChannels noticeLogChoice" role="group" aria-label="记录来源">
            <button aria-pressed={!archive} onClick={() => select(false)}>
              通知中心
            </button>
            <button aria-pressed={archive} onClick={() => select(true)}>
              原渠道记录
            </button>
          </div>
          <button onClick={reload}>
            <RefreshCw />
            刷新
          </button>
        </>
      }
    >
      <Overview archive={archive} />
      {archive ? <LegacyHistory /> : children}
    </Card>
  )
}
export function HistoryPages({
  pages,
  set,
  next,
}: {
  pages: number[]
  set: (pages: number[]) => void
  next?: number
}) {
  if (pages.length === 1 && !next) return null
  return (
    <div className="actions">
      <button disabled={pages.length === 1} onClick={() => set(pages.slice(0, -1))}>
        上一页
      </button>
      第 {pages.length} 页
      <button disabled={!next} onClick={() => next && set([...pages, next])}>
        下一页
      </button>
    </div>
  )
}
const fields: Fields = {
  source: ['渠道', sources],
  kind: ['通知事件', topics],
  member: ['用户 ID', 'number'],
  state: ['结果', states],
  date: ['生成时间', 'date'],
}
function LegacyHistory() {
  const [filter, apply] = useState<Condition[]>([])
  const [pages, set] = useState([0])
  const { data, message } = useQuery<{ items: LegacyRecord[]; synced: boolean }>(root + '/legacy', {
    conditions: encodeConditions(fields, filter),
    before: pages.at(-1),
  })
  const items = data?.items || []
  return (
    <>
      <FieldFilter
        result={data && '本页 ' + Math.min(50, items.length) + ' 条'}
        fields={fields}
        apply={(conditions) => {
          set([0])
          apply(conditions)
        }}
      />
      {message}
      {data && !data.synced && <p role="alert">TG Bot 归档同步暂时失败，当前仅显示已保存的记录。</p>}
      {data &&
        (items.length ? (
          <AdminTable
            label="原渠道记录"
            rowKey={(r) => String(r.id)}
            items={items.slice(0, 50)}
            widths={{
              渠道: 115,
              通知事件: 126,
              '用户 ID': 97,
              结果: 96,
              尝试次数: 97,
              生成时间: 181,
              更新时间: 181,
            }}
            columns={[
              ['渠道', (r) => sources[r.source] || '其他'],
              ['通知事件', (r) => topics[r.kind] || topics.other],
              ['用户 ID', (r) => r.member ?? '—'],
              [
                '结果',
                (r) => (
                  <span className={'noticeResult ' + r.state}>{states[r.state] || states.unknown}</span>
                ),
              ],
              ['尝试次数', (r) => r.attempts],
              [
                '生成时间',
                (r) => (r.created ? <time className="noticeStatus">{timestamp(r.created)}</time> : '—'),
              ],
              [
                '更新时间',
                (r) => (r.updated ? <time className="noticeStatus">{timestamp(r.updated)}</time> : '—'),
              ],
            ]}
          />
        ) : (
          <Empty>暂无匹配的原渠道记录</Empty>
        ))}
      <HistoryPages pages={pages} set={set} next={items.length > 50 ? items[49].id : undefined} />
    </>
  )
}
