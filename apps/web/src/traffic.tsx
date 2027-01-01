import { NoRecords, RecordFeed, ServiceIcon, trafficBytes } from './service-page'
import { webText } from './web-language'
import { AdminTable } from './admin-table'
import { useLoad, Line, Empty, bytes } from './ui'

export function Traffic({ id }: { id?: string }) {
  const { data, message } = useLoad<{
    quota: number
    used: number
    days: { day: string; up: number; down: number; billed: number }[]
  }>(
    id === undefined
      ? '/v1/account/traffic'
      : '/v1/admin/members/' + encodeURIComponent(id) + '/traffic',
  )
  if (!data) return message
  if (id === undefined) {
    const days = [...(data.days ?? [])].sort((a, b) => b.day.localeCompare(a.day))
    return (
      <div className="fcService">
        {message}
        {days.length ? (
          <RecordFeed
            items={days}
            footer={
              <small className="fcFoot">
                {webText(
                  '仅显示近一个月的流量明细',
                  'Only showing traffic data from the last 30 days',
                )}
              </small>
            }
          >
            {(day) => (
              <section className="fcCard fcDay" key={day.day}>
                <h2>
                  <ServiceIcon name="calendar_today_outlined" size={16} />
                  {day.day}
                </h2>
                <div className="fcStats">
                  {(
                    [
                      ['upload_outlined', webText('上传', 'Upload'), day.up],
                      ['download_outlined', webText('下载', 'Download'), day.down],
                      ['data_usage_outlined', webText('总计', 'Total'), day.up + day.down],
                    ] as const
                  ).map(([icon, name, value]) => (
                    <div key={icon}>
                      <span>
                        <ServiceIcon name={icon} size={14} />
                        {name}
                      </span>
                      <b>{trafficBytes(value)}</b>
                    </div>
                  ))}
                </div>
              </section>
            )}
          </RecordFeed>
        ) : (
          !message && (
            <NoRecords name="bar_chart_outlined">
              {webText('暂无流量记录', 'No traffic records')}
            </NoRecords>
          )
        )}
      </div>
    )
  }
  return (
    <>
      <Line label="已用 / 剩余">
        {bytes(data.used)} / {bytes(Math.max(0, data.quota - data.used))}
      </Line>
      <small>近 30 天 · 按上报日期（UTC）汇总，含重置前的记录</small>
      {data.days.length ? (
        <AdminTable
          label="流量记录"
          items={data.days}
          rowKey={(v) => v.day}
          columns={[
            ['日期', (v) => v.day],
            ['上传', (v) => bytes(v.up)],
            ['下载', (v) => bytes(v.down)],
            ['计费', (v) => bytes(v.billed)],
          ]}
        />
      ) : (
        <Empty>暂无流量记录</Empty>
      )}
    </>
  )
}
