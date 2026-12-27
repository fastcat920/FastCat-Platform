import { useState } from 'react'
import { AdminTable } from './admin-table'
import { Card, Empty, useLoad } from './ui'
import './service-stats.css'

type Metrics = {
  requested?: number
  takeovers?: number
  failures?: number
  misses?: number
  limits?: number
  total: number
  closed: number
  open: number
  human: number
  ai: number
  handoff: number
  aiHandoff: number
  aiClosed: number
  aiOnly: number
  p90: number
  firstReplies: number
  firstResponseSeconds: number
  rated: number
  averageRating: number
  satisfied: number
}
type ServiceReport = {
  days: number
  start: number
  end: number
  summary: Metrics
  seats: (Metrics & { id: string; name: string })[]
}

const formatDate = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
})
const formatEnd = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})
const rating = (v: Metrics) => (v.rated ? v.averageRating.toFixed(1) + ' 分' : '—')
const satisfaction = (v: Metrics) => (v.rated ? ((100 * v.satisfied) / v.rated).toFixed(1) + '%' : '—')
const responseTime = (v: Metrics) =>
  !v.firstReplies
    ? '—'
    : v.firstResponseSeconds < 60
      ? v.firstResponseSeconds.toFixed(1) + ' 秒'
      : (v.firstResponseSeconds / 60).toFixed(1) + ' 分钟'

function Overview({ summary: s, start, end }: ServiceReport) {
  return (
    <>
      <p className="caption">
        按会话开始时间统计 · 北京时间 {formatDate.format(start * 1000)} 00:00 至{' '}
        {formatEnd.format(end * 1000)}
      </p>
      <dl className="serviceMetrics">
        <div>
          <dt>会话总数</dt>
          <dd>{s.total}</dd>
          <dd>
            进行中 {s.open} · 已结束 {s.closed}
          </dd>
        </div>
        <div>
          <dt>平均人工首响</dt>
          <dd>{responseTime(s)}</dd>
          <dd>{s.firstReplies} 次人工首次回复</dd>
        </div>
        <div>
          <dt>平均评分</dt>
          <dd>{rating(s)}</dd>
          <dd>{s.rated} 次评价 · 满分 5 分</dd>
        </div>
        <div>
          <dt>满意率</dt>
          <dd>{satisfaction(s)}</dd>
          <dd>{s.satisfied} 次 4 或 5 分评价</dd>
        </div>
      </dl>
      <dl className="serviceCounts">
        <div>
          <dt>有人工回复</dt>
          <dd>{s.human}</dd>
        </div>
        <div>
          <dt>有 AI 回复</dt>
          <dd>{s.ai}</dd>
        </div>
        <div>
          <dt>AI 独立结案率</dt>
          <dd>{s.aiClosed ? (100*s.aiOnly/s.aiClosed).toFixed(1)+'%' : '—'}</dd>
        </div>
        <div>
          <dt>人工首响 P90</dt>
          <dd>{s.firstReplies && s.p90 != null ? s.p90+' 秒' : '—'}</dd>
        </div>
        <div>
          <dt>转人工</dt>
          <dd>{s.handoff}</dd>
        </div>
        <div>
          <dt>其中 AI 已回复</dt>
          <dd>{s.aiHandoff}</dd>
        </div>
      </dl>
      {s.requested != null && s.handoff > 0 && (
        <details className="serviceDefinitions">
          <summary>转人工原因 · {s.handoff} 次</summary>
          <p>
            用户申请 {s.requested} · 人工接管 {s.takeovers} · 服务异常或超时 {s.failures} · 缺少资料{' '}
            {s.misses} · 达到轮数上限 {s.limits} · 其他{' '}
            {s.handoff -
              s.requested -
              (s.takeovers ?? 0) -
              (s.failures ?? 0) -
              (s.misses ?? 0) -
              (s.limits ?? 0)}
          </p>
        </details>
      )}
      <details className="serviceDefinitions">
        <summary>统计口径</summary>
        <p>AI 独立结案率按 AI 回复过的已结束会话中，无转交且无人工回复的比例计算，排除合并会话。人工首响 P90 表示有人工回复的会话中，至少 90% 从开始到首次人工回复的耗时不超过该值。</p>
        <p>
          每轮咨询计为一次会话。AI 和人工都回复过的会话会同时计入两项。转人工包括用户直接申请人工、AI
          转交及人工接管。
        </p>
        <p>
          人工首响从本轮会话开始算到首次人工回复，仅统计有人工回复的会话。满意率为 4 或 5
          分评价占全部评价的比例。没有样本时显示「—」。
        </p>
        <p>坐席明细按每轮最后接待的坐席归属。尚未分配坐席的会话仅计入概览。</p>
      </details>
    </>
  )
}

export function ServiceStats() {
  const [days, period] = useState(7)
  const { data, message } = useLoad<ServiceReport>('/v1/admin/support/stats/' + days, 60000, true)
  return (
    <div className="stack serviceStats">
      <Card
        title="接待概览"
        extra={
          <div className="servicePeriods" role="group" aria-label="统计周期">
            {[1, 7, 30].map((n) => (
              <button key={n} type="button" aria-pressed={days === n} onClick={() => period(n)}>
                {n === 1 ? '今天' : '近 ' + n + ' 天'}
              </button>
            ))}
          </div>
        }
      >
        {message}
        {data && <Overview {...data} />}
      </Card>
      {data && (
        <Card title="坐席明细" extra={<small>共 {data.seats?.length || 0} 人</small>}>
          {!data.seats?.length ? (
            <Empty>当前时段暂无坐席接待记录</Empty>
          ) : (
            <AdminTable
              label="坐席明细"
              items={data.seats}
              rowKey={(s) => s.id}
              columns={[
                ['坐席', (s) => <strong>{s.name || s.id}</strong>],
                [
                  '会话总数',
                  (s) => (
                    <>
                      {s.total}
                      <small>
                        已结束 {s.closed} · 进行中 {s.open}
                      </small>
                    </>
                  ),
                ],
                ['人工 / AI 回复', (s) => s.human + ' / ' + s.ai],
                [
                  '转人工',
                  (s) => (
                    <>
                      {s.handoff}
                      <small>其中 AI 已回复 {s.aiHandoff}</small>
                    </>
                  ),
                ],
                [
                  '平均人工首响',
                  (s) => (
                    <>
                      {responseTime(s)}
                      <small>{s.firstReplies} 次首响</small>
                    </>
                  ),
                ],
                [
                  '平均评分',
                  (s) => (
                    <>
                      {rating(s)}
                      <small>{s.rated} 次评价</small>
                    </>
                  ),
                ],
                [
                  '满意率',
                  (s) => (
                    <>
                      {satisfaction(s)}
                      <small>满意 {s.satisfied} 次</small>
                    </>
                  ),
                ],
              ]}
            />
          )}
        </Card>
      )}
    </div>
  )
}
