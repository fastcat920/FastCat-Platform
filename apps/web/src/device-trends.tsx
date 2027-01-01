import { useLayoutEffect, useRef, useState } from 'react'
import type { DeviceTrendPoint, DeviceTrendQuery, DeviceTrends } from './contracts'

const beijing = (seconds: number) => new Date((seconds + 28800) * 1000).toISOString()
const date = (seconds: number) => beijing(seconds).slice(0, 10)
const ranges = { today: '今天', yesterday: '昨天', '7d': '近 7 天', '30d': '近 30 天', custom: '自定义' }
const onlinePeak = (p: DeviceTrendPoint) =>
  p.online_samples ? p.online_peak_users.toLocaleString('zh-CN') + ' 人' : '未采样'
const vpnPeak = (point: DeviceTrendPoint) =>
  !point.samples
    ? '未采样'
    : point.samples === point.incomplete && !point.peak_users
      ? '未知'
      : point.peak_users.toLocaleString('zh-CN') + ' 人'
const active = (p: DeviceTrendPoint) =>
  p.active_users || p.samples ? p.active_users.toLocaleString('zh-CN') + ' 人' : '暂无记录'

function ActivityBars({ data }: { data: DeviceTrends }) {
  const { points, total, hourly } = data
  const [index, setIndex] = useState<number>()
  const scroll = useRef<HTMLDivElement>(null)
  const selected = index === undefined || !points[index] ? points.length - 1 : index
  const current = points[selected]
  const maxValue = Math.max(
    1,
    ...points.map((p) => Math.max(p.active_users, p.online_peak_users, p.peak_users)),
  )
  const label = (p: DeviceTrendPoint) =>
    hourly ? beijing(p.at).slice(11, 16) : date(p.at).slice(5).replace('-', '/')
  useLayoutEffect(() => {
    const element = scroll.current
    if (element) element.scrollLeft = element.scrollWidth
  }, [points[0]?.at, hourly])
  if (!current || (!total.samples && !total.active_users))
    return <p className="caption">这段时间暂无活跃记录和在线采样。</p>
  const detail = (p: DeviceTrendPoint) =>
    label(p) + ' · 活跃 ' + active(p) + ' · 在线峰值 ' + onlinePeak(p) + ' · VPN 峰值 ' + vpnPeak(p)
  return (
    <>
      <div className="deviceTrendNumbers">
        <span>
          期间活跃用户 <strong>{active(total)}</strong>
        </span>
        <span>
          在线峰值 <strong>{onlinePeak(total)}</strong>
        </span>
        <span>
          VPN 连接峰值 <strong>{vpnPeak(total)}</strong>
        </span>
        <span className="deviceTrendReadout" aria-live="polite">
          {detail(current)}
        </span>
      </div>
      <div className="deviceBarScroll" ref={scroll}>
        <div
          className="deviceBars"
          role="group"
          aria-label={hourly ? '按小时查看' : '按天查看'}
          style={{ minWidth: points.length * 26 }}
        >
          {points.map((p, i) => {
            const caption =
              points.length < 11 ||
              i % (points.length <= 24 ? 3 : 5) === 0 ||
              (i === points.length - 1 && i % 5 > 2)
            return (
              <button
                type="button"
                key={p.at}
                aria-label={detail(p)}
                aria-pressed={i === selected}
                tabIndex={i === selected ? 0 : -1}
                onClick={() => setIndex(i)}
                onFocus={() => setIndex(i)}
                onPointerEnter={(e) => {
                  if (e.pointerType === 'mouse') setIndex(i)
                }}
                onKeyDown={(e) => {
                  const next =
                    e.key === 'ArrowLeft'
                      ? i - 1
                      : e.key === 'ArrowRight'
                        ? i + 1
                        : e.key === 'Home'
                          ? 0
                          : e.key === 'End'
                            ? points.length - 1
                            : null
                  if (next === null) return
                  e.preventDefault()
                  const target = e.currentTarget.parentElement?.children[next] as
                    | HTMLButtonElement
                    | undefined
                  target?.focus()
                }}
              >
                <span aria-hidden="true">
                  {!p.active_users && !p.samples ? (
                    '—'
                  ) : (
                    <>
                      <i style={{ height: (p.active_users / maxValue) * 100 + '%' }} />
                      <i style={{ height: (p.online_peak_users / maxValue) * 100 + '%' }} />
                      <i style={{ height: (p.peak_users / maxValue) * 100 + '%' }} />
                    </>
                  )}
                </span>
                <small aria-hidden="true">{caption ? label(p) : ''}</small>
              </button>
            )
          })}
        </div>
      </div>
      <div className="deviceCaption">
        <span>
          活跃按发起请求的客户端账号去重。每分钟采样一次，分别统计{hourly ? '每小时' : '每天'}
          最高在线人数和 VPN 连接人数。
        </span>
        {total.incomplete > 0 && <span>部分节点心跳缺失，仅计入已确认的连接和前台在线设备。</span>}
        {!total.online_samples && <span>该时段尚无设备在线采样。</span>}
      </div>
    </>
  )
}

export function DeviceTrendPanel({
  now,
  range,
  change,
  data,
  message,
}: {
  now: number
  range: DeviceTrendQuery
  change: (value: DeviceTrendQuery) => void
  data?: DeviceTrends
  message: React.ReactNode
}) {
  const today = date(now),
    earliest = date(now - 89 * 86400)
  const [custom, customize] = useState(range.period === 'custom')
  const [start, setStart] = useState(range.from || date(now - 6 * 86400))
  const [end, setEnd] = useState(range.until || today)
  const valid = start >= earliest && end <= today && start <= end
  return (
    <section className="deviceTrend" aria-label="活跃与在线趋势">
      <div className="deviceToolbar">
        <h3>
          活跃与在线趋势 <small>北京时间</small>
        </h3>
        <form
          className="deviceRange"
          onSubmit={(e) => {
            e.preventDefault()
            if (valid) change({ period: 'custom', from: start, until: end })
          }}
        >
          <select
            aria-label="趋势时间范围"
            value={custom ? 'custom' : range.period}
            onChange={(e) => {
              const period = e.target.value
              customize(period === 'custom')
              if (period !== 'custom') change({ period })
            }}
          >
            {Object.entries(ranges).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          {custom && (
            <>
              <input
                type="date"
                required
                min={earliest}
                max={today}
                aria-label="趋势开始日期"
                value={start}
                onChange={(e) => setStart(e.target.value)}
              />
              <input
                type="date"
                required
                min={start || earliest}
                max={today}
                aria-label="趋势结束日期"
                value={end}
                onChange={(e) => setEnd(e.target.value)}
              />
              <button disabled={!valid} type="submit">
                应用
              </button>
            </>
          )}
        </form>
      </div>
      {custom && !valid && (
        <p className="caption">请选择最近 90 天内的起止日期，结束日期不能早于开始日期。</p>
      )}
      {custom && valid && (range.period !== 'custom' || start !== range.from || end !== range.until) && (
        <p className="caption">
          应用后更新图表。当前显示
          {range.period === 'custom'
            ? range.from + ' 至 ' + range.until
            : ranges[range.period as keyof typeof ranges]}
          。
        </p>
      )}
      {message}
      {data && <ActivityBars key={range.period + range.from + range.until} data={data} />}
    </section>
  )
}
