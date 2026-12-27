import { RichText } from './site'
import { useEffect, useState } from 'react'
import { CircleCheck, Clock, ShoppingBag, Ticket } from 'lucide-react'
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
  reset?: boolean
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
            标价 <strong>{money(listPrice.amount)}</strong> / {cycle(listPrice.months)}
          </>
        )}
        <small>
          {offer?.blocked && offer.blocked !== 'unavailable'
            ? describe(new Fault(offer.blocked))
            : '暂时无法报价，请稍后刷新'}
        </small>
      </div>
    )
  const details = [
    price.activity > 0 && '活动',
    price.member > 0 && '会员折扣',
    price.coupon > 0 && '券优惠',
  ].filter(Boolean)
  return (
    <div className="cost">
      <strong>{money(price.total)}</strong> / {cycle(price.months)}{' '}
      {price.total < price.original && <del>{money(price.original)}</del>}
      {price.bonus && <small className="success">赠 {extraBenefits(price)}</small>}
      {price.until && (
        <small>
          <CampaignTime until={price.until} />
        </small>
      )}
      {details.length > 0 && <small className="success">已含{details.join('、')}</small>}
      {low && (
        <small>
          {low.months !== price.months && cycle(low.months) + ' ' + money(low.total) + '，'}折合{' '}
          {money(low.monthly)} / 月
        </small>
      )}
    </div>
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
  if (!visible.length) return <Empty>暂无上架套餐</Empty>
  return (
    <>
      {priority && !visible.some((x) => x.plan === priority) && (
        <p role="status" className="muted">
          所选套餐已下架，请查看其他套餐。
        </p>
      )}
      <div className="grid member-products">
        {visible.map((p) => {
          const periods = p.prices.filter((x) => x.months > 0).sort((a, b) => a.months - b.months)
          const price = periods[0]
          const offer = p.offer?.periods[0]?.campaign
          return (
            <Card
              title={p.name}
              key={p.plan}
              extra={offer ? <span className="pill red">{offer}</span> : null}
            >
              <OfferPrice offer={p.offer} listPrice={price} />
              <Line label="每月流量">{bytes(p.quota)}</Line>
              <Line label="授权设备">{p.devices} 台</Line>
              <div className="details">
                <RichText body={p.description || ''} />
              </div>
              <button
                className="primary full"
                disabled={!!p.offer?.blocked}
                onClick={() => buy({ product: p, coupon: selected })}
              >
                <ShoppingBag />
                立即购买
              </button>
            </Card>
          )
        })}
      </div>
    </>
  )
}
export function Coupons({ items, use }: { items: WalletCoupon[]; use: (c: WalletCoupon) => void }) {
  return items.length === 0 ? (
    <Empty>暂无优惠券</Empty>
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
              <small>{v.blocked ? '暂不适用' : v.state === 'pending' ? '待生效' : label(v.state)}</small>
            </header>
            <div>
              <h2>{v.title}</h2>
              <p>
                {v.first_only && '仅限首单 · '}
                {v.kinds
                  ?.map(
                    (k) =>
                      (
                        ({
                          first: '首购',
                          renew: '续费',
                          new: '新购',
                          change: '变更',
                          reset: '重置流量',
                        }) as Record<string, string>
                      )[k] || k,
                  )
                  .join('、')}
                {v.kinds?.length ? ' · ' : ''}
                {v.no_campaign ? '不叠加活动 · ' : ''}
                {v.stackable ? '可叠加会员优惠' : '不可叠加会员优惠'}
              </p>
              {v.minimum > 0 && <p>满 {money(v.minimum)} 可用</p>}
              <p>{v.periods?.map(cycle).join('、') || '不限周期'}</p>
              {v.blocked && <p>当前没有符合限制的套餐或周期</p>}
              <footer>
                <span>有效期至 {at(v.until)}</span>
                {usable && <button onClick={() => use(v)}>去使用</button>}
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
}: {
  selection: Selection
  coupons: WalletCoupon[]
  done: () => void
}) {
  const { api } = useApp()
  const { busy, run } = useTask()
  const { product: p, reset, deposit } = selection
  const [coupon, choose] = useState(selection.coupon ?? '')
  const [period, change] = useState(reset ? 0 : (selection.months ?? p?.offer?.periods[0]?.months ?? 0))
  const [quotes, update] = useState<{ cart: Cart; q: Quote; key: string }[]>()
  const [error, setError] = useState('')
  const [reload, again] = useState(0)
  const [reconfirm, setReconfirm] = useState(false)
  const [pending, setOrder] = useState<Order>()
  useEffect(() => {
    let valid = true
    setError('')
    update(undefined)
    const periods =
      p && !reset
        ? (p.offer?.periods.length ? p.offer.periods : p.prices)
            .map((x) => x.months)
            .filter((n) => n > 0)
            .sort((a, b) => a - b)
        : [0]
    Promise.all(
      periods.map(async (months) => {
        const cart: Cart = deposit
          ? { action: 'deposit', amount: deposit, months: 0, plan: '' }
          : { action: reset ? 'reset' : 'purchase', plan: p!.plan, months, coupon }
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
  }, [p, coupon, reset, deposit, api, reload])
  const current = quotes?.find((x) => x.cart.months === period)
  const q = current?.q
  const available = coupons.filter(
    (x) =>
      x.state === 'available' &&
      !x.blocked &&
      (!x.options || x.options.some((o) => o.plan === p?.plan && (o.months === 0) === !!reset)),
  )
  function submit() {
    if (!current) return
    run(async () => {
      const { cart, q, key } = current
      try {
        const created = await api.request<Order>('/v1/orders', {
          cart,
          expected: q.version,
          expires: q.valid_until,
          key,
        })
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
    <div className="stack">
      {p && (
        <header>
          <b>{p.name}</b>
          <span className="muted">{bytes(p.quota)} / 月</span>
        </header>
      )}
      {reset ? (
        <p>仅重置当前流量，套餐到期日不变。</p>
      ) : (
        p && (
          <>
            <span className="muted">选择周期</span>
            <div className="periods">
              {quotes?.map(({ q: x }) => (
                <button
                  aria-pressed={period === x.months}
                  key={x.months}
                  disabled={busy}
                  onClick={() => change(x.months)}
                >
                  <header>
                    {cycle(x.months)}
                    {x.discount_bp > 0 && <small className="success">−{x.discount_bp / 100}%</small>}
                  </header>
                  <b>{money(x.final + (x.credit || 0))}</b>
                  {x.campaign && <small className="success">{x.campaign}</small>}
                  {x.months === quotes?.[0]?.q.months && x.final + (x.credit || 0) < x.original ? (
                    <del>{money(x.original)}</del>
                  ) : (
                    <small>{money(x.monthly)} / 月</small>
                  )}
                </button>
              ))}
            </div>
          </>
        )
      )}
      {!deposit && available.length > 0 && (
        <label>
          优惠券
          <select
            value={coupon}
            disabled={busy}
            onChange={(e) => {
              update(undefined)
              choose(e.target.value)
            }}
          >
            <option value="">自动选择最优优惠</option>
            <option value="-">不使用优惠券</option>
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
          {error} <button onClick={() => again((n) => n + 1)}>刷新报价</button>
        </p>
      ) : !quotes ? (
        <p role="status">正在计算优惠…</p>
      ) : q ? (
        <>
          {reconfirm && (
            <p role="alert" className="warning">
              价格或权益有变化，请核对新的订单明细后再提交。
            </p>
          )}
          <Breakdown quote={q} />
          <button
            onClick={submit}
            disabled={busy || q.change?.method === 'unverified'}
            className="primary full"
          >
            提交订单
          </button>
        </>
      ) : (
        <p role="alert">该优惠券不适用于当前周期，请重新选择。</p>
      )}
    </div>
  )
}
export const orderKinds: Record<string, string> = {
  first: '首购',
  new: '新购',
  renew: '续费',
  change: '变更',
  reset: '流量重置',
  deposit: '钱包充值',
  free: '免费开通',
  legacy: '历史购买',
}
export const orderKind = (q: Quote) => orderKinds[q.kind || q.action] || orderKinds.legacy
// Some imported paid orders have a total but no original-price snapshot.
// Keep genuine zero-price orders distinct and never infer a list price.
export function quoteOriginal(q: Quote) {
  return q.original == null || (q.original === 0 && (q.final > 0 || q.payable > 0 || q.balance > 0))
    ? '原价未记录'
    : money(q.original)
}
export function Breakdown({ quote: q, order }: { quote: Quote; order?: Order }) {
  const d = q.change
  const paid = order?.state === 'paid'
  const active = !order || order.state === 'pending'
  const cost = q.final + (q.credit || 0)
  return (
    <div className="bill">
      <Line label="订单类型">{orderKind(q)}</Line>
      {d && (
        <section className="changeSummary">
          <strong>
            {d.name || d.plan} → {q.plan_name || q.plan}
          </strong>
          <p>原套餐到期时间 · {at(d.expires)}</p>
          {active && <p>完成后立即切换套餐，按新周期重新计算有效期和流量。</p>}
          {d.method === 'unverified' ? (
            <p>原套餐缺少可核对的付费记录，未计算折抵。请先联系客服核对。</p>
          ) : d.method === 'none' ? (
            <p>本次变更不参与折抵。</p>
          ) : (
            <details>
              <summary>折抵明细 · {money(d.current + d.future)}</summary>
              {d.period_end > 0 && (
                <>
                  <p>
                    {at(d.period_start)} 至 {at(d.period_end)}
                  </p>
                  <Line label="本期分摊金额">{money(d.current_cost)}</Line>
                  {d.method === 'combined' && (
                    <Line label="折抵可用流量">
                      {bytes(d.remaining)} / {bytes(d.quota)}
                    </Line>
                  )}
                  <Line label={d.method === 'time' ? '本期按剩余时间' : '本期按时间和流量较低比例'}>
                    {money(d.current)}
                  </Line>
                </>
              )}
              <Line label={'未开始的周期 · ' + d.future_months + ' 个月'}>{money(d.future)}</Line>
              {d.sources?.length > 0 && <p>原订单号</p>}
              {d.sources?.map((n) => (
                <div className="code" key={n}>
                  {n}
                </div>
              ))}
            </details>
          )}
          {!!q.returned && (
            <p className="success">
              {paid ? '已退回钱包' : active ? '完成后退回钱包' : '未退回钱包'} · {money(q.returned)}
            </p>
          )}
          {!!d.forfeited && <p className="danger">超出部分不退还 · {money(d.forfeited)}</p>}
        </section>
      )}
      {q.kind === 'renew' && active && (
        <p className="muted">
          {q.reset_on_renew
            ? '续费后，有效期从原到期日顺延，本期流量立即恢复满额。之后每月仍按原重置日恢复满额。'
            : '续费后，有效期从原到期日顺延，每月仍享有全额套餐流量。本期剩余流量不变，到下个重置日自动恢复满额。'}
        </p>
      )}
      {!!q.previous_until && (
        <Line label={q.action === 'reset' ? '套餐到期时间' : '原到期时间'}>{at(q.previous_until)}</Line>
      )}
      {!!order?.service_until ? (
        <Line label="完成后到期时间">{at(order.service_until)}</Line>
      ) : (
        active && !!q.estimated_until && <Line label="预计到期时间">{at(q.estimated_until)}</Line>
      )}
      <Line label={q.action === 'deposit' ? '充值金额' : q.action === 'reset' ? '重置费用' : '套餐原价'}>
        {quoteOriginal(q)}
      </Line>
      {q.bonus && (
        <Line label="活动赠送">
          {[
            q.bonus.months && q.bonus.months + ' 个月',
            q.bonus.days && q.bonus.days + ' 天',
            q.bonus.bytes && bytes(q.bonus.bytes),
          ]
            .filter(Boolean)
            .join('、')}
        </Line>
      )}
      {q.activity > 0 && (
        <Line label={q.campaign ?? '活动优惠'}>
          <span className="success">−{money(q.activity)}</span>
        </Line>
      )}
      {q.member > 0 && (
        <Line label="会员优惠">
          <span className="success">−{money(q.member)}</span>
        </Line>
      )}
      {q.coupon > 0 && (
        <Line label={q.coupon_title || '优惠券抵扣'}>
          <span className="success">−{money(q.coupon)}</span>
        </Line>
      )}
      {d && <Line label="优惠后金额">{money(cost)}</Line>}
      {!!q.credit && (
        <Line label="旧套餐折抵">
          <span className="success">−{money(q.credit)}</span>
        </Line>
      )}
      {q.balance > 0 && (
        <Line label="余额抵扣">
          <span className="success">−{money(q.balance)}</span>
        </Line>
      )}
      {paid && <Line label="实付合计">{money(q.final)}</Line>}
      <Line label={paid ? '在线支付' : '应付金额'}>
        <b>{money(q.payable)}</b>
      </Line>
    </div>
  )
}
type PaymentOption = { channel: string; name: string; revision: number }
function OrderItem({
  order,
  done,
  expand = false,
}: {
  order: Order
  done: () => void
  expand?: boolean
}) {
  const { api, features, notify } = useApp()
  const { busy, run } = useTask()
  const [confirm, ask] = useState(false)
  const [checkout, open] = useState('')
  const q = order.quote
  const paid = order.state === 'paid'
  const pending = order.state === 'pending'
  const [options, select] = useState<PaymentOption[]>([])
  function action(op: string, method?: PaymentOption) {
    run(async () => {
      const path = '/v1/orders/' + order.id + '/'
      if (op === 'pay' && !method && !features.simulation) {
        const available = await api.request<PaymentOption[]>(path + 'methods')
        if (available.length > 1) {
          select(available)
          return
        }
        method = available[0]
      }
      select([])
      const result = await api.request<Order>(
        path + op,
        method ? { channel: method.channel, revision: method.revision } : {},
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
  return (
    <div className="order">
      <header>
        <strong>
          {orderKind(q)}
          {q.plan_name && ' · ' + q.plan_name}
          {q.action === 'purchase' ? ' · ' + cycle(q.months) : ''}
        </strong>
        <span className={'pill ' + (paid ? 'green' : '')}>
          {paid ? <CircleCheck /> : <Clock />}
          {label(order.state)}
        </span>
      </header>
      <p className="muted">{at(order.created)}</p>
      {!!order.refunded && <p>已退款 · {money(order.refunded)}</p>}
      <details open={pending || expand}>
        <summary>订单明细 · {money(q.final)}</summary>
        <p className="code">{order.order_no || order.id}</p>
        <button
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(order.order_no || order.id)
              notify('已复制订单号')
            } catch {
              notify('请手动复制订单号', true)
            }
          }}
        >
          复制订单号
        </button>
        <Breakdown quote={q} order={order} />
      </details>
      {pending && (
        <div className="actions">
          {options.length ? (
            <>
              <span>选择支付方式</span>
              {options.map((v) => (
                <button
                  key={v.channel}
                  className="primary"
                  disabled={busy}
                  onClick={() => action('pay', v)}
                >
                  {v.name}
                </button>
              ))}
              <button disabled={busy} onClick={() => select([])}>
                返回
              </button>
            </>
          ) : checkout ? (
            <>
              <a href={checkout} rel="noreferrer noopener" target="_blank">
                前往收银台
              </a>
              <button
                onClick={() => {
                  open('')
                  done()
                }}
              >
                我已支付，刷新订单
              </button>
              <button onClick={() => open('')}>返回</button>
            </>
          ) : confirm ? (
            <>
              <button onClick={() => ask(false)}>保留订单</button>
              <button className="danger" disabled={busy} onClick={() => action('cancel')}>
                确认取消
              </button>
            </>
          ) : (
            <>
              <button
                className="primary"
                disabled={busy || !features.payments}
                onClick={() => action('pay')}
              >
                {features.simulation ? '模拟支付' : '继续支付'}
              </button>
              <button disabled={busy} onClick={() => ask(true)}>
                取消订单
              </button>
            </>
          )}
        </div>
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
    <Card title="本次支付订单" extra={<button onClick={dismiss}>查看全部订单</button>}>
      {message}
      {data && (
        <>
          {data.state === 'pending' && (
            <p className="caption">
              尚未收到支付确认。若已付款，请勿重复付款。<button onClick={reload}>刷新状态</button>
            </p>
          )}
          <OrderItem order={data} done={reload} expand />
        </>
      )}
    </Card>
  )
}
export function Orders({ payment }: { payment?: string }) {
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
  return <OrderList />
}
function OrderList() {
  const { data, message } = useLoad<Order[]>('/v1/orders')
  const { reload, notify } = useApp()
  if (message) return message
  return (
    <Card title="最近订单">
      {data?.length ? (
        data.map((o) => (
          <OrderItem
            key={o.id}
            order={o}
            done={() => {
              reload()
              notify('订单已更新')
            }}
          />
        ))
      ) : (
        <Empty>暂无订单</Empty>
      )}
    </Card>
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
        ? '已结束'
        : left >= 86400
          ? '剩 ' + Math.floor(left / 86400) + ' 天 ' + Math.floor((left % 86400) / 3600) + ' 小时'
          : '剩 ' +
            [Math.floor(left / 3600), Math.floor((left % 3600) / 60), left % 60]
              .map((n) => String(n).padStart(2, '0'))
              .join(':')}
    </time>
  )
}
function extraBenefits(x: PeriodEstimate) {
  const v = x.bonus
  return v
    ? [v.months && v.months + ' 个月', v.days && v.days + ' 天', v.bytes && bytes(v.bytes)]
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
          {p.name} · {cycle(x.months)} · {money(x.total)}
          {x.bonus ? ' · 赠 ' + extraBenefits(x) : ''}
        </p>
      </div>
      <button className="primary" onClick={() => buy({ product: p, months: x.months })}>
        查看优惠
      </button>
    </section>
  )
}
