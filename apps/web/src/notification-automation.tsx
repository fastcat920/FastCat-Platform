import { useState } from 'react'
import { CalendarClock } from 'lucide-react'
import { FormPanel } from './assistant-common'
import { Modal, useApp, useLoad } from './ui'
import { timestamp } from './operators'
const path = '/v1/admin/notifications/automation'
type Response = {
  settings: {
    revision: number
    offers: boolean
    daily: boolean
    minute: number
    offset: number
    largeAmount: number
  }
  preview: {
    date: string
    new_users: string
    payers: string
    amount: string
    refunds: string
    summary: string
  }
  lastReport: string
  lastScan: number
}
function minuteOfDay(minute: number) {
  return [Math.floor(minute / 60), minute % 60].map((n) => String(n).padStart(2, '0')).join(':')
}
export function AutomationButton() {
  const [show, open] = useState(false)
  return (
    <>
      <button onClick={() => open(true)}>
        <CalendarClock />
        自动化设置
      </button>
      {show && <AutomationSettings close={() => open(false)} />}
    </>
  )
}
function AutomationSettings({ close }: { close: () => void }) {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<Response>(path)
  if (!data)
    return (
      <Modal title="自动化设置" close={close}>
        {message}
      </Modal>
    )
  const { settings: s, preview: p } = data
  return (
    <FormPanel
      title="自动化设置"
      close={close}
      submit={async (f) => {
        const [h, m] = String(f.get('minute')).split(':').map(Number)
        await api.request(path, {
          revision: s.revision,
          offers: f.has('offers'),
          daily: f.has('daily'),
          minute: h * 60 + m,
          offset: Number(f.get('offset')),
          largeAmount: Math.round(Number(f.get('largeAmount')) * 100),
        })
        notify('自动化设置已保存')
        reload()
        close()
      }}
    >
      <strong>营销提醒</strong>
      <label className="noticeChoice">
        <input type="checkbox" name="offers" defaultChecked={s.offers} />
        用户离线时也检查优惠活动和即将到期的券
      </label>
      <small>
        仅推送已勾选通知且用户可购买的活动。有效期超过一天的可用优惠券会在到期前 24
        小时提醒一次。关闭后，访问商店时仍会按原有规则检查。
      </small>
      {data.lastScan > 0 && <small>上次检查 {timestamp(data.lastScan)}</small>}
      <strong>经营日报</strong>
      <label className="noticeChoice">
        <input type="checkbox" name="daily" defaultChecked={s.daily} />
        每天汇总前一天的经营数据
      </label>
      <label>
        生成时间
        <input type="time" required name="minute" defaultValue={minuteOfDay(s.minute)} />
      </label>
      <label>
        统计时区
        <select name="offset" defaultValue={s.offset}>
          {[...new Set([...Array.from({ length: 105 }, (_, i) => (i - 48) * 15), s.offset])]
            .sort((a, b) => a - b)
            .map((n) => (
              <option value={n} key={n}>
                UTC{n < 0 ? '−' : '+'}
                {minuteOfDay(Math.abs(n))}
                {n === 480 ? ' · 北京时间' : ''}
              </option>
            ))}
        </select>
      </label>
      <div className="stack noticePreview">
        <strong>上日预览 · {p.date}</strong>
        <span>
          新增 {p.new_users} 人 · 付费 {p.payers} 人
        </span>
        <span>
          实收 {p.amount} · 退款 {p.refunds}
        </span>
        <small>{p.summary}</small>
        <small>预览采用已保存时区。实收仅统计外部支付，退款按实际退款日单独计入。</small>
        {data.lastReport && <small>已生成至 {data.lastReport}</small>}
      </div>
      <strong>交易提醒</strong>
      <label>
        大额支付起点（元）
        <input
          type="number"
          name="largeAmount"
          min="0"
          max="10000000000"
          step="0.01"
          required
          defaultValue={(s.largeAmount / 100).toFixed(2)}
        />
      </label>
      <small>
        单笔实收达到此金额时提醒，填 0
        关闭。退款和提现申请由对应规则控制。所有提醒的收件人和渠道在通知规则中设置。
      </small>
    </FormPanel>
  )
}
