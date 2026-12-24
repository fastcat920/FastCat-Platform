import { useState } from 'react'
import { at, bytes, Card, Empty, field, Line, Modal, money, now, useApp, useLoad, useTask } from './ui'
import type { GiftOffer, GiftPreview, GiftCardRecord } from './contracts'
import { Fault } from './api'
export const giftKinds: Record<string, string> = {
  plan: '套餐卡',
  duration: '时长卡',
  traffic: '流量卡',
  balance: '余额卡',
}
export const giftStates: Record<string, string> = {
  ready: '可兑换',
  expired: '已过期',
  redeemed: '已兑换',
  waiting: '预约中',
  paused: '已暂停',
  void: '已作废',
}
const modes: Record<string, string> = {
  balance: '转入余额',
  duration: '延长时长',
  traffic: '增加流量',
  activate: '开通套餐',
  renew: '延长当前套餐',
  defer: '到期后切换套餐',
}
export function giftText(v: GiftOffer, plan?: string) {
  const b = v.benefit
  if (v.kind === 'balance') return money(v.amount || 0)
  return [
    plan || v.plan,
    b.months && b.months + ' 个月',
    b.days && b.days + ' 天',
    b.bytes && bytes(b.bytes),
  ]
    .filter(Boolean)
    .join(' · ')
}
export function RedeemGift({ close }: { close: () => void }) {
  const { api, notify, reload } = useApp(),
    { busy, submit } = useTask()
  const [review, set] = useState<GiftPreview>()
  return (
    <Modal title="兑换礼品卡" close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const code = field(f, 'code')
          if (!review) {
            set(await api.request<GiftPreview>('/v1/wallet/gifts/preview', { code }))
            return
          }
          try {
            await api.request('/v1/wallet/redeem', {
              code,
              expected: review.version,
              expires: review.expires,
              defer: review.mode === 'defer',
            })
          } catch (e) {
            if (e instanceof Fault) set(undefined)
            throw e
          }
          notify(review.mode === 'defer' ? '已预约，当前套餐到期后自动生效' : '礼品卡已兑换')
          reload()
          close()
        })}
      >
        <label>
          兑换码
          <input
            type="password"
            name="code"
            autoComplete="off"
            minLength={20}
            maxLength={64}
            required
            onChange={() => set(undefined)}
            placeholder="粘贴完整兑换码"
          />
        </label>
        {review && (
          <>
            <div role="status" className="transfer-check">
              <Line label={giftKinds[review.offer.kind]}>
                {review.name} · ••••{review.suffix}
              </Line>
              <Line label="卡内权益">{giftText(review.offer, review.plan_name)}</Line>
              <Line label="兑换方式">{modes[review.mode]}</Line>
              {review.mode !== 'balance' && (
                <>
                  <Line label="当前到期时间">{review.previous ? at(review.previous) : '未开通'}</Line>
                  <Line label="预计到期时间">{at(review.until)}</Line>
                </>
              )}
            </div>
            {review.mode === 'defer' && (
              <label className="check">
                <input type="checkbox" required name="confirm" />
                确认预约。当前套餐继续使用，续费后会顺延，兑换码将立即核销。
              </label>
            )}
            {review.mode === 'traffic' && <small>套餐流量用完后使用，剩余额度可跨周期保留。</small>}
          </>
        )}
        <button disabled={busy} className="primary">
          {!review ? '预览权益' : review.mode === 'defer' ? '确认预约' : '确认兑换'}
        </button>
      </form>
    </Modal>
  )
}
export function GiftHistory() {
  const { data, message } = useLoad<GiftCardRecord[]>('/v1/wallet/gifts')
  return (
    <Card title="礼品卡记录">
      {message}
      {data?.length
        ? data.map((v, i) => (
            <Line key={v.id || i + '-' + v.suffix} label={v.name + ' · ••••' + v.suffix}>
              <span>
                {giftText(v.offer)} · {giftStates[v.state]}
                <small>
                  {v.state === 'waiting'
                    ? v.scheduled > now()
                      ? '预计 ' + at(v.scheduled) + ' 生效'
                      : '等待生效，请检查设备数和待支付订单'
                    : v.redeemed
                      ? at(v.redeemed)
                      : ''}
                </small>
              </span>
            </Line>
          ))
        : data && <Empty>暂无兑换记录</Empty>}
    </Card>
  )
}
