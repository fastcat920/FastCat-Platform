import { ServiceIcon, NoRecords, RecordFeed, serviceDate, trafficBytes } from './service-page'
import { localized, webText } from './web-language'
import { copyFeedback } from './interaction-spec'
import { useMemberCopy } from './use-member-copy'
import { bandwidth } from './bandwidth'
import { RichText } from './site'
import { useEffect, useState } from 'react'
import {
  Check,
  CircleCheck,
  CircleX,
  Clock,
  Cloud,
  Gauge,
  Monitor,
  ShoppingBag,
  Tag,
  Ticket,
} from 'lucide-react'
import { Fault, describe, key } from './api'
import type {
  Cart,
  CatalogItem,
  Order,
  Quote,
  WalletCoupon,
  PeriodEstimate,
  StoreOffer,
} from './contracts'
import { now, at, bytes, Card, cycle, Empty, label, Line, money, useApp, useLoad, useTask } from './ui'

export type Selection = {
  months?: number
  product?: CatalogItem
  coupon?: string
  deposit?: number
}
type Buy = (options: Selection) => void

export function OfferPrice({
  offer,
  listPrice,
}: {
  offer?: StoreOffer
  listPrice?: { months: number; amount: number }
}) {
  const price = offer?.periods[0],
    low = offer?.lowest
  if (!price)
    return (
      <div className="cost">
        {listPrice && (
          <>
            {webText('标价', 'List price')} <strong>{money(listPrice.amount)}</strong> /{' '}
            {cycle(listPrice.months)}
          </>
        )}
        <small>
          {offer?.blocked && offer.blocked !== 'unavailable'
            ? describe(new Fault(offer.blocked))
            : webText('暂时无法报价，请稍后刷新', 'No quote available. Refresh in a moment.')}
        </small>
      </div>
    )
  const details = [
    price.activity > 0 && webText('活动', 'Offer'),
    price.member > 0 && webText('会员折扣', 'Member discount'),
    price.coupon > 0 && webText('券优惠', 'Coupon discount'),
  ].filter(Boolean)
  return (
    <div className="cost">
      <strong>{money(price.total)}</strong> / {cycle(price.months)}{' '}
      {price.total < price.original && <del>{money(price.original)}</del>}
      {price.bonus && (
        <small className="success">
          {webText('赠', 'Bonus ')} {extraBenefits(price)}
        </small>
      )}
      {price.until && (
        <small>
          <CampaignTime until={price.until} />
        </small>
      )}
      {details.length > 0 && (
        <small className="success">
          {webText('已含', 'Includes ')}
          {details.join('、')}
        </small>
      )}
      {low && (
        <small>
          {low.months !== price.months && cycle(low.months) + ' ' + money(low.total) + '，'}
          {webText('折合', 'Equivalent to ')} {money(low.monthly)} {webText('/ 月', '/ month')}
        </small>
      )}
    </div>
  )
}
export function PlanFeatures({
  plan,
}: {
  plan: Pick<CatalogItem, 'quota' | 'bandwidth_mbps' | 'devices'>
}) {
  const metrics = [
    { label: webText('套餐流量', 'Plan data'), Icon: Cloud, value: bytes(plan.quota) },
    {
      label: webText('单设备带宽', 'Bandwidth per device'),
      Icon: Gauge,
      value: bandwidth(plan.bandwidth_mbps),
    },
    {
      label: webText('设备数量', 'Device limit'),
      Icon: Monitor,
      value: plan.devices + webText(' 台', ' devices'),
    },
  ]
  return (
    <ul className="planFeatures" aria-label={webText('套餐权益', 'Plan benefits')}>
      {metrics.map(({ label, Icon, value }) => (
        <li key={label} title={label} aria-label={label + ' ' + value}>
          <Icon aria-hidden="true" />
          <span>{value}</span>
        </li>
      ))}
    </ul>
  )
}

export function Shop({
  items,
  buy,
  selected,
  priority,
}: {
  items: CatalogItem[]
  buy: Buy
  selected?: string
  priority?: string
}) {
  const visible = items.filter((p) => p.visible && p.prices.some((x) => x.months > 0))
  if (priority) visible.sort((a, b) => Number(b.plan === priority) - Number(a.plan === priority))
  if (!visible.length) return <Empty>{webText('暂无可购买的套餐', 'No plans available')}</Empty>
  return (
    <>
      {priority && !visible.some((x) => x.plan === priority) && (
        <p role="status" className="muted">
          {webText(
            '所选套餐已下架，请查看其他套餐。',
            'This plan is no longer available. Choose another plan.',
          )}
        </p>
      )}
      <div className="grid member-products">
        {visible.map((p) => {
          const periods = p.prices.filter((x) => x.months > 0).sort((a, b) => a.months - b.months)
          const price = periods[0]
          const offer = p.offer?.periods[0]?.campaign
          const alternative = p.offer?.periods.find(
            (period) => period.months > 0 && period.campaign && period.campaign !== offer,
          )
          return (
            <Card
              title={localized(p.name, p.name_en)}
              key={p.plan}
              extra={offer ? <span className="pill red">{offer}</span> : null}
            >
              <OfferPrice offer={p.offer} listPrice={price} />
              <PlanFeatures plan={p} />
              <div className="details">
                <RichText body={localized(p.description, p.description_en)} />
              </div>
              <div className="planActions">
                {!p.offer?.blocked && alternative?.campaign && (
                  <Line
                    icon={Tag}
                    label={alternative.campaign}
                    onClick={() => buy({ product: p, months: alternative.months, coupon: selected })}
                  >
                    {cycle(alternative.months)} · {money(alternative.total)}
                  </Line>
                )}
                <button
                  className="primary full"
                  disabled={!!p.offer?.blocked}
                  onClick={() => buy({ product: p, coupon: selected })}
                >
                  <ShoppingBag />
                  {webText('立即购买', 'Buy now')}
                </button>
              </div>
            </Card>
          )
        })}
      </div>
    </>
  )
}
export function Coupons({ items, use }: { items: WalletCoupon[]; use: (c: WalletCoupon) => void }) {
  return items.length === 0 ? (
    <Empty>{webText('暂无优惠券', 'No coupons yet')}</Empty>
  ) : (
    <div className="grid">
      {items.map((v) => {
        const usable = v.state === 'available' && !v.blocked
        return (
          <section key={v.id} className={'coupon ' + (usable || v.state === 'pending' ? '' : 'spent')}>
            <header>
              <span>
                <Ticket />
                {v.discount.type === 'amount'
                  ? money(v.discount.value)
                  : '−' + v.discount.value / 100 + '%'}
              </span>
              <small>
                {v.blocked
                  ? webText('暂不适用', 'Not applicable')
                  : v.state === 'pending'
                    ? webText('待生效', 'Upcoming')
                    : label(v.state)}
              </small>
            </header>
            <div>
              <h2>{v.title}</h2>
              <p>
                {v.first_only && webText('仅限首单 · ', 'First order only · ')}
                {v.kinds
                  ?.map(
                    (k) =>
                      (
                        ({
                          first: webText('首购', 'First purchase'),
                          renew: webText('续费', 'Renewal'),
                          new: webText('新购', 'New purchase'),
                          change: webText('变更', 'Plan change'),
                          reset: webText('重置流量', 'Reset data'),
                        }) as Record<string, string>
                      )[k] || k,
                  )
                  .join('、')}
                {v.kinds?.length ? ' · ' : ''}
                {v.no_campaign ? webText('不叠加活动 · ', 'Cannot combine with promotions · ') : ''}
                {v.stackable
                  ? webText('可叠加会员优惠', 'Can combine with member discounts')
                  : webText('不可叠加会员优惠', 'Cannot combine with member discounts')}
              </p>
              {v.minimum > 0 && (
                <p>
                  {webText('满', 'Minimum ')} {money(v.minimum)} {webText('可用', ' to redeem')}
                </p>
              )}
              <p>{v.periods?.map(cycle).join('、') || webText('不限周期', 'Any billing period')}</p>
              {v.blocked && (
                <p>{webText('当前没有符合限制的套餐或周期', 'No plans or billing periods qualify')}</p>
              )}
              <footer>
                <span>
                  {webText('有效期至', 'Valid until ')} {at(v.until)}
                </span>
                {usable && <button onClick={() => use(v)}>{webText('去使用', 'Use now')}</button>}
              </footer>
            </div>
          </section>
        )
      })}
    </div>
  )
}

export function Checkout({
  selection,
  coupons,
  done,
  submitted,
  resetAt,
}: {
  selection: Selection
  resetAt?: number
  submitted: (id?: string) => void
  coupons: WalletCoupon[]
  done: () => void
}) {
  const { api } = useApp()
  const { busy, run } = useTask()
  const { product: p, deposit } = selection
  const [coupon, choose] = useState(selection.coupon ?? '')
  const [period, change] = useState(selection.months ?? p?.offer?.periods[0]?.months ?? 0)
  const [quotes, update] = useState<{ cart: Cart; q: Quote; key: string }[]>()
  const [error, setError] = useState('')
  const [reload, again] = useState(0)
  const [reconfirm, setReconfirm] = useState(false)
  const [pending, setOrder] = useState<Order>()
  useEffect(() => {
    let valid = true
    setError('')
    update(undefined)
    const periods = p
      ? (p.offer?.periods.length ? p.offer.periods : p.prices)
          .map((x) => x.months)
          .filter((n) => n > 0)
          .sort((a, b) => a - b)
      : [0]
    Promise.all(
      periods.map(async (months) => {
        const cart: Cart = deposit
          ? { action: 'deposit', amount: deposit, months: 0, plan: '' }
          : { action: 'purchase', plan: p!.plan, months, coupon }
        try {
          return { q: await api.request<Quote>('/v1/store/quote', cart), cart, key: key() }
        } catch (e) {
          if (e instanceof Fault && e.code === 'coupon_ineligible') return null
          throw e
        }
      }),
    )
      .then((results) => {
        if (!valid) return
        const options = results.filter((x) => x !== null)
        update(options)
        change((n) => (options.some((o) => o.cart.months === n) ? n : (options[0]?.cart.months ?? 0)))
      })
      .catch((e) => {
        if (valid) setError(describe(e))
      })
    return () => {
      valid = false
    }
  }, [p, coupon, deposit, api, reload])
  const current = quotes?.find((x) => x.cart.months === period)
  const q = current?.q
  const available = coupons.filter(
    (x) =>
      x.state === 'available' &&
      !x.blocked &&
      (!x.options || x.options.some((o) => o.plan === p?.plan && o.months > 0)),
  )
  function submit() {
    if (!current) return
    run(async () => {
      const { cart, q, key } = current
      try {
        submitted()
        const created = await api.request<Order>('/v1/orders', {
          cart,
          expected: q.version,
          expires: q.valid_until,
          key,
        })
        submitted(created.id)
        if (created.state === 'paid') done()
        else setOrder(created)
      } catch (e) {
        if (e instanceof Fault && ['reconfirm', 'coupon_ineligible'].includes(e.code)) {
          update(undefined)
          setReconfirm(true)
          again((n) => n + 1)
        }
        throw e
      }
    })
  }
  if (pending) return <OrderItem order={pending} done={done} />
  return (
    <div className="stack memberCheckout">
      {p && (
        <header>
          <b>{localized(p.name, p.name_en)}</b>
          <span className="muted">
            {bytes(p.quota)} {webText('/ 月 · 单设备带宽', '/ month · Bandwidth per device')}{' '}
            {bandwidth(p.bandwidth_mbps)}
          </span>
        </header>
      )}
      {p && (
        <>
          <span className="muted">{webText('选择周期', 'Billing cycle')}</span>
          <div className="periods">
            {quotes?.map(({ q: x }) => (
              <button
                aria-pressed={period === x.months}
                key={x.months}
                disabled={busy}
                onClick={() => change(x.months)}
              >
                <span className="periodRadio" aria-hidden="true">
                  {period === x.months && <Check />}
                </span>
                <span className="periodBody">
                  <strong>{cycle(x.months)}</strong>
                  {x.months === 1 && x.discount_bp > 0 ? (
                    <del aria-label={webText('套餐原价 ', 'List price ') + money(x.original)}>
                      {money(x.original)}
                    </del>
                  ) : (
                    <small>
                      {money(x.monthly)} {webText('/ 月', '/ month')}
                    </small>
                  )}
                  {x.campaign && <small className="success">{x.campaign}</small>}
                </span>
                <span className="periodPrice">
                  <b>{money(x.final + (x.credit || 0))}</b>
                  {x.discount_bp > 0 && <small className="periodOffer">−{x.discount_bp / 100}%</small>}
                </span>
              </button>
            ))}
          </div>
        </>
      )}
      {!deposit && available.length > 0 && (
        <label>
          {webText('优惠券', 'Coupons')}{' '}
          <select
            value={coupon}
            disabled={busy}
            onChange={(e) => {
              update(undefined)
              choose(e.target.value)
            }}
          >
            <option value="">{webText('自动选择最优优惠', 'Best available discount')}</option>
            <option value="-">{webText('不使用优惠券', 'No coupon')}</option>
            {available.map((v) => (
              <option key={v.id} value={v.id}>
                {v.title}
              </option>
            ))}
          </select>
        </label>
      )}
      {error ? (
        <p role="alert" className="danger">
          {error}{' '}
          <button onClick={() => again((n) => n + 1)}>{webText('刷新报价', 'Refresh price')}</button>
        </p>
      ) : !quotes ? (
        <p role="status">{webText('正在计算优惠…', 'Calculating discounts…')}</p>
      ) : q ? (
        <>
          {reconfirm && (
            <p role="alert" className="warning">
              {webText(
                '价格或权益有变化，请核对新的订单明细后再提交。',
                'Prices or benefits changed. Review the new details before placing your order.',
              )}
            </p>
          )}
          <Breakdown quote={q} checkout resetAt={resetAt} />
          <div className="checkoutSubmit">
            <button
              type="button"
              onClick={submit}
              disabled={busy || q.change?.method === 'unverified'}
              className="primary full"
              aria-label={webText('提交订单', 'Submit order')}
              aria-description={webText('应付金额 ', 'Amount due ') + money(q.payable)}
            >
              {busy ? webText('正在提交…', 'Submitting…') : webText('提交订单', 'Submit order')}{' '}
              <span>{money(q.payable)}</span>
            </button>
          </div>
        </>
      ) : (
        <p role="alert">
          {webText(
            '该优惠券不适用于当前周期，请重新选择。',
            'This coupon does not apply to this billing period. Choose another one.',
          )}
        </p>
      )}
    </div>
  )
}
export const orderKinds: Record<string, string> = {
  first: webText('首购', 'First purchase'),
  new: webText('新购', 'New purchase'),
  renew: webText('续费', 'Renewal'),
  change: webText('变更', 'Plan change'),
  reset: webText('流量重置', 'Traffic reset'),
  deposit: webText('钱包充值', 'Top up wallet'),
  free: webText('免费开通', 'Free activation'),
  legacy: webText('历史购买', 'Previous purchase'),
}
export const orderKind = (q: Quote) => orderKinds[q.kind || q.action] || orderKinds.legacy
// Some imported paid orders have a total but no original-price snapshot.
// Keep genuine zero-price orders distinct and never infer a list price.
export function quoteOriginal(q: Quote) {
  return q.original == null || (q.original === 0 && (q.final > 0 || q.payable > 0 || q.balance > 0))
    ? webText('原价未记录', 'List price unavailable')
    : money(q.original)
}
export function Breakdown({
  quote: q,
  order,
  checkout,
  resetAt,
}: {
  quote: Quote
  order?: Order
  checkout?: boolean
  resetAt?: number
}) {
  const d = q.change
  const paid = order?.state === 'paid'
  const active = !order || order.state === 'pending'
  const cost = q.final + (q.credit || 0)
  const savings = q.activity + q.member + q.coupon
  const priceRows = (
    <>
      <Line
        label={
          q.action === 'deposit'
            ? webText('充值金额', 'Top-up amount')
            : q.action === 'reset'
              ? webText('重置费用', 'Reset fee')
              : webText('套餐原价', 'Plan price')
        }
      >
        {quoteOriginal(q)}
      </Line>
      {q.activity > 0 && (
        <Line label={q.campaign ?? webText('活动优惠', 'Promotion')}>
          <span className="success">−{money(q.activity)}</span>
        </Line>
      )}
      {q.member > 0 && (
        <Line label={webText('会员优惠', 'Member discount')}>
          <span className="success">−{money(q.member)}</span>
        </Line>
      )}
      {q.coupon > 0 && (
        <Line label={q.coupon_title || webText('优惠券抵扣', 'Coupon')}>
          <span className="success">−{money(q.coupon)}</span>
        </Line>
      )}
      {d && <Line label={webText('优惠后金额', 'Discounted price')}>{money(cost)}</Line>}
    </>
  )
  return (
    <div className="bill">
      <Line label={webText('订单类型', 'Order type')}>{orderKind(q)}</Line>
      {d && (
        <section className="changeSummary">
          <strong>
            {localized(d.name, d.name_en) || d.plan} → {localized(q.plan_name, q.plan_name_en) || q.plan}
          </strong>
          <p>
            {webText('原套餐到期时间 ·', 'Previous expiry ·')} {at(d.expires)}
          </p>
          {active && (
            <p>
              {webText(
                '完成后立即切换套餐，按新周期重新计算有效期和流量。',
                'Your new plan and data cycle start immediately after checkout.',
              )}
            </p>
          )}
          {d.method === 'unverified' ? (
            <p>
              {webText(
                '原套餐缺少可核对的付费记录，未计算折抵。请先联系客服核对。',
                'Some previous payment records are missing. Contact support to review your credit before paying.',
              )}
            </p>
          ) : d.method === 'none' ? (
            <p>{webText('本次变更不参与折抵。', 'This change is not eligible for credit.')}</p>
          ) : (
            <details>
              <summary>
                {webText('折抵明细 ·', 'Credit breakdown ·')} {money(d.current + d.future)}
              </summary>
              {d.period_end > 0 && (
                <>
                  <p>
                    {at(d.period_start)} {webText('至', ' to ')} {at(d.period_end)}
                  </p>
                  <Line label={webText('本期分摊金额', 'Current cycle value')}>
                    {money(d.current_cost)}
                  </Line>
                  {!checkout && d.method === 'combined' && (
                    <Line label={webText('折抵可用流量', 'Data eligible for credit')}>
                      {bytes(d.remaining)} / {bytes(d.quota)}
                    </Line>
                  )}
                  {!checkout && (
                    <Line
                      label={
                        d.method === 'time'
                          ? webText('本期按剩余时间', 'Based on remaining time')
                          : webText(
                              '本期按时间和流量较低比例',
                              'Based on the smaller of remaining time and data',
                            )
                      }
                    >
                      {money(d.current)}
                    </Line>
                  )}
                </>
              )}
              <Line
                label={
                  webText('未开始的周期 · ', 'Future cycles · ') +
                  d.future_months +
                  webText(' 个月', ' months')
                }
              >
                {money(d.future)}
              </Line>
              {d.sources?.length > 0 && <p>{webText('原订单号', 'Original order number')}</p>}
              {d.sources?.map((n) => (
                <div className="code" key={n}>
                  {n}
                </div>
              ))}
            </details>
          )}
          {!!q.returned && (
            <p className="success">
              {paid
                ? webText('已退回钱包', 'Credited to wallet')
                : active
                  ? webText('完成后退回钱包', 'Wallet credit upon completion')
                  : webText('未退回钱包', 'Not returned to wallet')}{' '}
              · {money(q.returned)}
            </p>
          )}
          {!!d.forfeited && (
            <p className="danger">
              {webText('超出部分不退还 ·', 'Excess credit is nonrefundable ·')} {money(d.forfeited)}
            </p>
          )}
        </section>
      )}
      {q.kind === 'renew' && active && (
        <>
          <p className="muted">
            {q.reset_on_renew
              ? webText(
                  '支付后从原到期日顺延，本期流量立即恢复满额。之后仍按原重置日恢复。',
                  'Your plan extends from the current expiry date. Your data resets immediately, then on the usual reset day.',
                )
              : webText(
                  '支付后从原到期日顺延。本期剩余流量不变，下个重置日恢复满额，此后每月按期恢复。',
                  'Your plan extends from the current expiry date. Your remaining data stays the same until the next reset, then renews in full each month.',
                )}
          </p>
          {checkout && resetAt && resetAt > now() && resetAt < (q.estimated_until || 0) ? (
            <Line label={webText('下次按期重置', 'Next scheduled reset')}>{at(resetAt)}</Line>
          ) : null}
        </>
      )}
      {checkout && q.action === 'purchase' && !d && ['first', 'new'].includes(q.kind || '') && (
        <p className="muted">
          {webText(
            '支付成功后立即开通，套餐有效期和本期流量从开通时开始计算。',
            'Your plan and first data cycle start as soon as payment succeeds.',
          )}
        </p>
      )}
      {!!q.previous_until && (
        <Line
          label={
            q.action === 'reset'
              ? webText('套餐到期时间', 'Plan expires')
              : webText('原到期时间', 'Previous expiry date')
          }
        >
          {at(q.previous_until)}
        </Line>
      )}
      {!!order?.service_until ? (
        <Line label={webText('完成后到期时间', 'New expiry date')}>{at(order.service_until)}</Line>
      ) : (
        active &&
        !!q.estimated_until && (
          <Line label={webText('预计到期时间', 'Estimated expiry date')}>{at(q.estimated_until)}</Line>
        )
      )}
      {q.bonus && (
        <Line label={webText('活动赠送', 'Promotional bonus')}>
          {[
            q.bonus.months && q.bonus.months + webText(' 个月', ' months'),
            q.bonus.days && q.bonus.days + webText(' 天', ' days'),
            q.bonus.bytes && bytes(q.bonus.bytes),
          ]
            .filter(Boolean)
            .join('、')}
        </Line>
      )}
      {checkout && q.action === 'purchase' ? (
        <details className="priceBreakdown">
          <summary>
            {webText('费用明细', 'Price breakdown')}
            {savings > 0 ? webText(' · 已优惠 ', ' · Saved ') + money(savings) : ''}
          </summary>
          {priceRows}
        </details>
      ) : (
        priceRows
      )}
      {!!q.credit && (
        <Line label={webText('旧套餐折抵', 'Previous plan credit')}>
          <span className="success">−{money(q.credit)}</span>
        </Line>
      )}
      {q.balance > 0 && (
        <Line label={webText('余额抵扣', 'Wallet credit')}>
          <span className="success">−{money(q.balance)}</span>
        </Line>
      )}
      {paid && <Line label={webText('实付合计', 'Total paid')}>{money(q.final)}</Line>}
      <Line label={paid ? webText('在线支付', 'Online payment') : webText('应付金额', 'Amount due')}>
        <b>{money(q.payable)}</b>
      </Line>
    </div>
  )
}
type PaymentOption = { channel: string; name: string; revision: number }

function orderSummary({ quote: q, state, order_no, id }: Order) {
  const plan =
    q.action === 'deposit'
      ? webText('余额充值', 'Recharge balance')
      : localized(q.plan_name, q.plan_name_en) || webText('未知套餐', 'Unknown plan')
  const period =
    q.action === 'deposit'
      ? webText('充值', 'Recharge')
      : q.months === 24
        ? webText('两年付', 'Two-year')
        : q.months === 36
          ? webText('三年付', 'Three-year')
          : q.months === 6
            ? webText('半年付', 'Half-yearly')
            : cycle(q.months)
  const [status, tone, hint] =
    state === 'pending'
      ? [webText('待支付', 'Pending payment'), 'warn', webText('选择支付方式', 'Select payment method')]
      : state === 'paid'
        ? [webText('已完成', 'Completed'), 'good', webText('支付完成！', 'Payment completed!')]
        : state === 'cancelled'
          ? [webText('已取消', 'Cancelled'), 'bad', webText('支付已取消', 'Payment cancelled')]
          : state === 'expired'
            ? [webText('已过期', 'Expired'), 'bad', webText('订单已过期', 'Order expired')]
            : [label(state), 'info', '']
  return { plan, period, status, tone, hint, number: order_no || id }
}

function OrderItem({ order, done }: { order: Order; done: () => void }) {
  const { api, features } = useApp()
  const copy = useMemberCopy()
  const { busy, run } = useTask()
  const [confirm, ask] = useState(false)
  const [checkout, open] = useState('')
  const q = order.quote
  const { plan, period, status, tone, hint, number } = orderSummary(order)
  const pending = order.state === 'pending'
  const deposit = q.action === 'deposit'
  const path = '/v1/orders/' + encodeURIComponent(order.id) + '/'
  const showMethods = pending && q.payable > 0 && features.payments && !features.simulation
  const { data: options, message } = useLoad<PaymentOption[]>(showMethods ? path + 'methods' : null)
  const [selected, select] = useState<PaymentOption>()
  const method =
    options?.find((item) => item.channel === selected?.channel && item.revision === selected.revision) ??
    options?.[0]
  const Status = order.state === 'paid' ? CircleCheck : pending ? Clock : CircleX
  function action(op: 'pay' | 'cancel') {
    run(async () => {
      const result = await api.request<Order>(
        path + op,
        op === 'pay' && method ? { channel: method.channel, revision: method.revision } : {},
      )
      if (
        op === 'pay' &&
        result.checkout_url &&
        result.state === 'pending' &&
        new URL(result.checkout_url).protocol === 'https:'
      ) {
        open(result.checkout_url)
        return
      }
      done()
    })
  }
  const deductions = [
    [webText('限时优惠', 'Limited-time offer'), q.activity],
    [webText('旧套餐抵扣', 'Previous package credit'), q.credit],
    [webText('优惠券优惠', 'Coupon discount'), q.coupon],
    [webText('会员等级优惠', 'Member discount'), q.member],
  ] as const
  return (
    <div className="fcService fcOrderDetail">
      <section className="fcGroup">
        <h3>{webText('商品信息', 'Product info')}</h3>
        <div className="fcCard">
          <Line label={webText('套餐名称', 'Plan name')}>{plan}</Line>
          <Line label={webText('周期', 'Period')}>{period}</Line>
          {!deposit && (
            <Line label={webText('流量', 'Traffic')}>
              {q.plan_quota && q.plan_quota > 0
                ? q.plan_quota % 2 ** 30 === 0
                  ? q.plan_quota / 2 ** 30 + ' GB'
                  : trafficBytes(q.plan_quota)
                : '—'}
            </Line>
          )}
        </div>
      </section>
      <section className="fcGroup">
        <h3>{webText('订单信息', 'Order info')}</h3>
        <div className="fcCard">
          <Line label={webText('订单号', 'Order number')}>
            <span className="fcNumber">
              {number}
              <button
                type="button"
                aria-label={webText('复制订单号', 'Copy order number')}
                onClick={() =>
                  void copy(
                    number,
                    copyFeedback.order,
                    webText('请手动复制订单号', 'Copy the order number manually'),
                  )
                }
              >
                <ServiceIcon name="copy" size={15} />
              </button>
            </span>
          </Line>
          <Line label={webText('创建时间', 'Created at')}>{serviceDate(order.created)}</Line>
          <Line
            label={
              deposit
                ? webText('充值金额', 'Recharge amount')
                : webText('套餐原价', 'Original package price')
            }
          >
            <b>{quoteOriginal(q)}</b>
          </Line>
          {deposit && (
            <Line label={webText('到账金额', 'Amount credited')}>
              <b className="good">{money(q.final)}</b>
            </Line>
          )}
          {deductions.map(([k, v]) =>
            v && v > 0 ? (
              <Line key={k} label={k}>
                <span className="good">−{money(v)}</span>
              </Line>
            ) : null,
          )}
          {!!order.refunded && (
            <Line label={webText('退款金额', 'Refund amount')}>
              <span className="fcRefund">+{money(order.refunded)}</span>
            </Line>
          )}
          {!!q.returned && (
            <Line label={webText('退回余额', 'Balance refund')}>
              <span className="fcRefund">+{money(q.returned)}</span>
            </Line>
          )}
          {q.balance > 0 && (
            <Line label={webText('余额抵扣', 'Balance deduction')}>
              <b>−{money(q.balance)}</b>
            </Line>
          )}
          <div className="fcTotal">
            <Line
              label={
                pending
                  ? webText('还需支付', 'Amount due')
                  : order.state === 'paid'
                    ? webText('实际支付', 'Actual payment')
                    : webText('应付金额', 'Payable amount')
              }
            >
              <b>{money(q.payable)}</b>
            </Line>
          </div>
        </div>
      </section>
      <section className="fcGroup">
        <h3>{webText('订单状态', 'Order status')}</h3>
        <div className={'fcCard fcPayStatus ' + tone}>
          <Status size={34} aria-hidden="true" />
          <div>
            <strong>{status}</strong>
            {hint && <span>{hint}</span>}
          </div>
        </div>
      </section>
      {pending && (
        <>
          {message}
          {showMethods && options && (
            <section className="fcGroup">
              <h3>{webText('支付方式', 'Payment methods')}</h3>
              <div className="fcCard">
                {!options.length && <span>{webText('暂无可用支付方式', 'No payment methods')}</span>}
                {options.map((option) => (
                  <label key={option.channel} className="fcPayMethod">
                    <input
                      type="radio"
                      name="method"
                      disabled={busy || !!checkout}
                      checked={method === option}
                      onChange={() => select(option)}
                    />
                    {option.name}
                  </label>
                ))}
              </div>
            </section>
          )}
          <div className="fcPayActions">
            {confirm ? (
              <>
                <button onClick={() => ask(false)} disabled={busy}>
                  {webText('保留订单', 'Keep order')}
                </button>
                <button className="danger" disabled={busy} onClick={() => action('cancel')}>
                  {webText('确认取消', 'Confirm cancellation')}
                </button>
              </>
            ) : (
              <>
                {checkout ? (
                  <a className="primary" href={checkout} rel="noreferrer noopener" target="_blank">
                    {webText('前往收银台', 'Continue to payment')}
                  </a>
                ) : (
                  <button
                    className="primary"
                    disabled={busy || !features.payments || (showMethods && !method)}
                    onClick={() => action('pay')}
                  >
                    {features.simulation
                      ? webText('模拟支付', 'Simulate payment')
                      : q.payable > 0
                        ? webText('立即支付', 'Pay now')
                        : webText('余额支付', 'Pay with balance')}
                  </button>
                )}
                <button
                  disabled={busy}
                  onClick={() => {
                    open('')
                    done()
                  }}
                >
                  {webText('我已支付，检查结果', 'I have paid · Check status')}
                </button>
                {checkout && <button onClick={() => open('')}>{webText('返回', 'Back')}</button>}
                <button disabled={busy} onClick={() => ask(true)}>
                  {webText('取消订单', 'Cancel order')}
                </button>
              </>
            )}
          </div>
        </>
      )}
    </div>
  )
}
function ReturnedOrder({ number, dismiss }: { number: string; dismiss: () => void }) {
  const [poll, change] = useState(true)
  const { data, message } = useLoad<Order>('/v1/web/payment/' + number, poll ? 6000 : 0)
  const { reload } = useApp()
  useEffect(() => {
    if (data && data.state !== 'pending' && poll) {
      change(false)
      reload()
    }
  }, [data, poll, reload])
  useEffect(() => {
    const timer = window.setTimeout(() => change(false), 90000)
    return () => window.clearTimeout(timer)
  }, [])
  return (
    <Card
      title={webText('本次支付订单', 'Current order')}
      extra={<button onClick={dismiss}>{webText('查看全部订单', 'View all orders')}</button>}
    >
      {message}
      {data && (
        <>
          {data.state === 'pending' && (
            <p className="caption">
              {webText(
                '尚未收到支付确认。若已付款，请勿重复付款。',
                'Payment has not been confirmed. If you have paid, do not pay again.',
              )}
              <button onClick={reload}>{webText('刷新状态', 'Refresh status')}</button>
            </p>
          )}
          <OrderItem order={data} done={reload} />
        </>
      )}
    </Card>
  )
}
type OrderNavigation = { open: (id: string) => void; detail?: string }
export function Orders({ payment, ...navigation }: { payment?: string } & OrderNavigation) {
  const [current, set] = useState(payment)
  if (current)
    return (
      <ReturnedOrder
        number={current}
        dismiss={() => {
          history.replaceState(history.state, '', '#/member?tab=orders')
          set('')
        }}
      />
    )
  return <OrderList {...navigation} />
}
function OrderList({ open, detail }: OrderNavigation) {
  const { reload, notify } = useApp()
  const list = useLoad<Order[]>('/v1/orders')
  const current = useLoad<Order>(detail ? '/v1/orders/' + encodeURIComponent(detail) : null)
  return (
    <>
      <div className="fcService" hidden={!!detail}>
        {list.message}
        {list.data &&
          (list.data.length ? (
            <OrderFeed key={list.data[list.data.length - 1].id} first={list.data} open={open} />
          ) : (
            <NoRecords name="receipt_long_outlined">
              {webText('暂无订单记录', 'No order records')}
            </NoRecords>
          ))}
      </div>
      {detail && (
        <>
          {current.message}
          {current.data && (
            <OrderItem
              key={detail}
              order={current.data}
              done={() => {
                reload()
                notify(webText('订单已更新', 'Order updated'))
              }}
            />
          )}
        </>
      )}
    </>
  )
}
function OrderFeed({ first, open }: { first: Order[]; open: (id: string) => void }) {
  const { api } = useApp()
  const [older, append] = useState<Order[]>([])
  const [end, finish] = useState(first.length < 100)
  const items = first.concat(older)
  async function more() {
    const batch = await api.request<Order[]>(
      '/v1/orders/' + encodeURIComponent(items[items.length - 1].id) + '/older',
    )
    append((old) => old.concat(batch))
    finish(batch.length < 100)
  }
  return (
    <RecordFeed items={items} more={end ? undefined : more}>
      {(item) => {
        const { plan, period, number, status, tone } = orderSummary(item)
        return (
          <button type="button" className="fcCard viewOrder" key={item.id} onClick={() => open(item.id)}>
            <span className="fcOrderText">
              <strong>{plan}</strong>
              <span>
                <ServiceIcon name="access_time_outlined" size={14} />
                {period}
              </span>
              <span>{serviceDate(item.created)}</span>
              <span>
                {webText('订单号', 'Order number')}: {number}
              </span>
            </span>
            <span className="fcOrderStatus">
              <span className={'fcPill ' + tone}>{status}</span>
              <b>{money(item.quote.payable)}</b>
            </span>
            <ServiceIcon name="chevron_right" />
          </button>
        )
      }}
    </RecordFeed>
  )
}
export function CampaignTime({ until }: { until?: number }) {
  const [stamp, set] = useState(now)
  const { reload } = useApp()
  useEffect(() => {
    if (!until || until <= now()) return
    const id = setInterval(() => {
      const current = now()
      set(current)
      if (current >= until) {
        clearInterval(id)
        reload()
      }
    }, 1000)
    return () => clearInterval(id)
  }, [until, reload])
  if (!until) return null
  const left = until - stamp
  return (
    <time dateTime={new Date(until * 1000).toISOString()} title={at(until)}>
      {left <= 0
        ? webText('已结束', 'Closed')
        : left >= 86400
          ? webText('剩 ', 'Remaining ') +
            Math.floor(left / 86400) +
            webText(' 天 ', ' days ') +
            Math.floor((left % 86400) / 3600) +
            webText(' 小时', ' hours')
          : webText('剩 ', 'Remaining ') +
            [Math.floor(left / 3600), Math.floor((left % 3600) / 60), left % 60]
              .map((n) => String(n).padStart(2, '0'))
              .join(':')}
    </time>
  )
}
function extraBenefits(x: PeriodEstimate) {
  const v = x.bonus
  return v
    ? [
        v.months && v.months + webText(' 个月', ' months'),
        v.days && v.days + webText(' 天', ' days'),
        v.bytes && bytes(v.bytes),
      ]
        .filter(Boolean)
        .join('、')
    : ''
}
export function Highlight({ items, buy }: { items: CatalogItem[]; buy: Buy }) {
  const item = items
    .flatMap((product) => (product.offer?.periods || []).map((period) => ({ product, period })))
    .find(({ period }) => period.show_home && period.campaign && period.until && period.until > now())
  if (!item) return null
  const { period: x, product: p } = item
  return (
    <section className="card memberPromotion">
      <div>
        <strong>{x.campaign}</strong>{' '}
        <small>
          <CampaignTime until={x.until} />
        </small>
        {x.banner && <p>{x.banner}</p>}
        <p>
          {localized(p.name, p.name_en)} · {cycle(x.months)} · {money(x.total)}
          {x.bonus ? webText(' · 赠 ', ' · Bonus ') + extraBenefits(x) : ''}
        </p>
      </div>
      <button className="primary" onClick={() => buy({ product: p, months: x.months })}>
        {webText('查看优惠', 'View offer')}
      </button>
    </section>
  )
}
