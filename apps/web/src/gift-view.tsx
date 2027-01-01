import { webText, localized } from './web-language'
import { useState } from 'react'
import { at, bytes, Card, Empty, field, Line, money, now, useApp, useLoad, useTask } from './ui'
import type { GiftOffer, GiftPreview, GiftCardRecord } from './contracts'
import { Fault } from './api'
export const giftKinds: Record<string, string> = {
  plan: webText('套餐卡', 'Plan card'),
  duration: webText('时长卡', 'Time card'),
  traffic: webText('流量卡', 'Data card'),
  balance: webText('余额卡', 'Wallet card'),
}
export const giftStates: Record<string, string> = {
  ready: webText('可兑换', 'Redeemable'),
  expired: webText('已过期', 'Expired'),
  redeemed: webText('已兑换', 'Redeemed'),
  waiting: webText('预约中', 'Scheduled'),
  paused: webText('已暂停', 'Paused'),
  void: webText('已作废', 'Voided'),
}
const modes: Record<string, string> = {
  balance: webText('转入余额', 'Add to wallet'),
  duration: webText('延长时长', 'Extend duration'),
  traffic: webText('增加流量', 'Add data'),
  activate: webText('开通套餐', 'Activate plan'),
  renew: webText('延长当前套餐', 'Extend current plan'),
  defer: webText('到期后切换套餐', 'Switch at expiry'),
}
export function giftText(v: GiftOffer, plan?: string) {
  const b = v.benefit
  if (v.kind === 'balance') return money(v.amount || 0)
  if (v.kind === 'legacy_reset') return webText('历史流量重置', 'Past data reset')
  return [
    plan || v.plan,
    b.months && b.months + webText(' 个月', ' months'),
    b.days && b.days + webText(' 天', ' days'),
    b.bytes && bytes(b.bytes),
  ]
    .filter(Boolean)
    .join(' · ')
}
export function RedeemGift({ done }: { done: (message: string) => void }) {
  const { api, reload } = useApp(),
    { busy, submit } = useTask()
  const [review, set] = useState<GiftPreview>()
  return (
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
        reload()
        done(
          review.mode === 'defer'
            ? webText(
                '已预约，当前套餐到期后自动生效',
                'Scheduled to start when your current plan expires',
              )
            : webText('礼品卡已兑换', 'Gift card redeemed'),
        )
      })}
    >
      <label>
        {webText('兑换码', 'Gift card code')}{' '}
        <input
          type="password"
          name="code"
          autoComplete="off"
          readOnly={busy}
          minLength={16}
          pattern="[A-Za-z0-9]{16}|.{20,64}"
          maxLength={64}
          required
          onChange={() => set(undefined)}
          placeholder={webText('粘贴完整兑换码', 'Paste the entire code')}
        />
      </label>
      {review && (
        <>
          <div role="status" className="transfer-check">
            <Line label={giftKinds[review.offer.kind]}>
              {review.name} · ••••{review.suffix}
            </Line>
            <Line label={webText('卡内权益', 'Benefits')}>
              {giftText(review.offer, localized(review.plan_name, review.plan_name_en))}
            </Line>
            <Line label={webText('兑换方式', 'Redemption')}>{modes[review.mode]}</Line>
            {review.mode !== 'balance' && (
              <>
                <Line label={webText('当前到期时间', 'Current expiry')}>
                  {review.previous ? at(review.previous) : webText('未开通', 'Inactive')}
                </Line>
                <Line label={webText('预计到期时间', 'Estimated expiry date')}>{at(review.until)}</Line>
              </>
            )}
          </div>
          {review.mode === 'defer' && (
            <label className="check">
              <input type="checkbox" required name="confirm" />
              {webText(
                '确认预约。当前套餐继续使用，续费后会顺延，兑换码将立即核销。',
                'Redeem this code now and keep your current plan until it expires. Renewing it will delay the switch.',
              )}
            </label>
          )}
          {review.mode === 'traffic' && (
            <small>
              {webText(
                '套餐流量用完后使用，剩余额度可跨周期保留。',
                'This data is used after your plan allowance runs out. Any unused balance carries over.',
              )}
            </small>
          )}
        </>
      )}
      <button disabled={busy} className="primary">
        {!review
          ? webText('预览权益', 'Preview benefits')
          : review.mode === 'defer'
            ? webText('确认预约', 'Confirm switch')
            : webText('确认兑换', 'Confirm redemption')}
      </button>
    </form>
  )
}
export function GiftHistory() {
  const { data, message } = useLoad<GiftCardRecord[]>('/v1/wallet/gifts')
  return (
    <Card title={webText('礼品卡记录', 'Gift card history')}>
      {message}
      {data?.length
        ? data.map((v, i) => (
            <Line key={v.id || i + '-' + v.suffix} label={v.name + ' · ••••' + v.suffix}>
              <span>
                {giftText(v.offer)} · {giftStates[v.state]}
                <small>
                  {v.state === 'waiting'
                    ? v.scheduled > now()
                      ? webText('预计 ', 'Expected ') + at(v.scheduled) + webText(' 生效', ' activation')
                      : webText(
                          '等待生效，请检查设备数和待支付订单',
                          'Waiting to activate. Check your device count and pending orders.',
                        )
                    : v.redeemed
                      ? at(v.redeemed)
                      : ''}
                </small>
              </span>
            </Line>
          ))
        : data && <Empty>{webText('暂无兑换记录', 'No redemptions yet')}</Empty>}
    </Card>
  )
}
