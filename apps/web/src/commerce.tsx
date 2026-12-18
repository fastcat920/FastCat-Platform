import { useEffect, useState } from 'react'
import { CircleCheck, Clock, ShoppingBag, Ticket } from 'lucide-react'
import { Fault, describe, key } from './api'
import type { Cart, CatalogItem, Order, Quote, WalletCoupon } from './contracts'
import { at, bytes, Card, cycle, Empty, label, Line, money, now, useApp, useLoad, useTask } from './ui'

export type Selection = { product?: CatalogItem; reset?: boolean; coupon?: string; deposit?: number }
type Buy = (options: Selection) => void

export function Shop({ items, buy, selected }: { items: CatalogItem[]; buy: Buy; selected?: string }) {
  const visible = items.filter((p) => p.visible && p.prices.some((x) => x.months > 0))
  if (!visible.length) return <Empty>暂无上架套餐</Empty>
  return (
    <div className="grid">
      {visible.map((p) => {
        const periods = p.prices.filter((x) => x.months > 0).sort((a, b) => a.months - b.months)
        const price = periods[0]
        const offer = periods.map((x) => x.campaign).find((x) => x && x.from <= now() && x.until > now())
        const low = periods.reduce((a, b) => (a.amount / a.months <= b.amount / b.months ? a : b))
        return (
          <Card
            title={p.name}
            key={p.plan}
            extra={offer ? <span className="pill red">{offer.name}</span> : null}
          >
            <div className="cost">
              <strong>{money(price.amount)}</strong> / {cycle(price.months)}
              {low.months !== price.months && (
                <small>
                  {cycle(low.months)} {money(Math.round(low.amount / low.months))} / 月
                </small>
              )}
            </div>
            <Line label="每月流量">{bytes(p.quota)}</Line>
            <Line label="授权设备">{p.devices} 台</Line>
            <p className="details">{p.description}</p>
            <button className="primary full" onClick={() => buy({ product: p, coupon: selected })}>
              <ShoppingBag />
              立即购买
            </button>
          </Card>
        )
      })}
    </div>
  )
}
export function Coupons({ items, use }: { items: WalletCoupon[]; use: (c: WalletCoupon) => void }) {
  return items.length === 0 ? (
    <Empty>暂无优惠券</Empty>
  ) : (
    <div className="grid">
      {items.map((v) => {
        const usable = v.state === 'available'
        return (
          <section key={v.id} className={'coupon ' + (usable || v.state === 'pending' ? '' : 'spent')}>
            <header>
              <span>
                <Ticket />
                {v.discount.type === 'amount'
                  ? money(v.discount.value)
                  : '−' + v.discount.value / 100 + '%'}
              </span>
              <small>{v.state === 'pending' ? '待生效' : label(v.state)}</small>
            </header>
            <div>
              <h2>{v.title}</h2>
              <p>
                {v.first_only && '仅限首单 · '}
                {v.stackable ? '可叠加会员优惠' : '不可叠加会员优惠'}
              </p>
              {v.minimum > 0 && <p>满 {money(v.minimum)} 可用</p>}
              <p>{v.periods?.map(cycle).join('、') || '不限周期'}</p>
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
  const [period, change] = useState(0)
  const [quotes, update] = useState<{ cart: Cart; q: Quote; key: string }[]>()
  const [error, setError] = useState('')
  const [reload, again] = useState(0)
  const [pending, setOrder] = useState<Order>()
  useEffect(() => {
    let valid = true
    setError('')
    update(undefined)
    const periods =
      p && !reset
        ? p.prices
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
  const available = coupons.filter((x) => x.state === 'available')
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
        if (e instanceof Fault && e.code === 'reconfirm') again((n) => n + 1)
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
                  <b>{money(x.final)}</b>
                  {x.months === 1 && x.final < x.original ? (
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
          <Breakdown quote={q} />
          <button onClick={submit} disabled={busy} className="primary full">
            提交订单
          </button>
        </>
      ) : (
        <p role="alert">该优惠券不适用于当前周期，请重新选择。</p>
      )}
    </div>
  )
}
export function Breakdown({ quote: q }: { quote: Quote }) {
  return (
    <div className="bill">
      <Line label={q.action === 'deposit' ? '充值金额' : '套餐原价'}>{money(q.original)}</Line>
      {q.activity > 0 && (
        <Line label={q.campaign ?? '活动优惠'}>
          <span className="success">−{money(q.activity)}</span>
        </Line>
      )}
      {q.coupon > 0 && (
        <Line label="优惠券抵扣">
          <span className="success">−{money(q.coupon)}</span>
        </Line>
      )}
      {q.member > 0 && (
        <Line label="会员优惠">
          <span className="success">−{money(q.member)}</span>
        </Line>
      )}
      {q.balance > 0 && (
        <Line label="余额抵扣">
          <span className="success">−{money(q.balance)}</span>
        </Line>
      )}
      <Line label="应付金额">
        <b>{money(q.payable)}</b>
      </Line>
    </div>
  )
}
function OrderItem({ order, done }: { order: Order; done: () => void }) {
  const { api, features } = useApp()
  const { busy, run } = useTask()
  const [confirm, ask] = useState(false)
  const [checkout, open] = useState('')
  const q = order.quote
  const paid = order.state === 'paid'
  const pending = order.state === 'pending'
  function action(op: string) {
    run(async () => {
      const result = await api.request<Order>('/v1/orders/' + order.id + '/' + op, {})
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
        <strong>{q.action === 'purchase' ? '套餐 · ' + cycle(q.months) : label(q.action)}</strong>
        <span className={'pill ' + (paid ? 'green' : '')}>
          {paid ? <CircleCheck /> : <Clock />}
          {label(order.state)}
        </span>
      </header>
      <p className="muted">{at(order.created)}</p>
      {!!order.refunded && <p>已退款 · {money(order.refunded)}</p>}
      <details open={pending}>
        <summary>订单明细 · {money(q.final)}</summary>
        <p className="code">{order.id}</p>
        <Breakdown quote={q} />
      </details>
      {pending && (
        <div className="actions">
          {checkout ? (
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
export function Orders() {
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
