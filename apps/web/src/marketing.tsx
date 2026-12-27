import { useState, type ReactNode } from 'react'
import { useSpace } from './workspace'
import { usePageState } from './page-state'
import { Calculator } from 'lucide-react'
import { AdminTable } from './admin-table'
import { FieldFilter, matches, type Condition, type Fields } from './field-filter'
import { Breakdown } from './commerce'
import { cents, Card, Empty, Modal, field, useTask, useLoad, useApp, cycle, bytes, money } from './ui'
import type { Bonus, OfferScope, CatalogItem, Discount, Quote } from './contracts'
import './marketing.css'

export const orderTypes = {
  first: '首购',
  new: '新购',
  renew: '续费',
  change: '变更',
  reset: '重置流量',
}
export const discountText = (d: Discount) =>
  d.type === 'percent'
    ? '减免 ' + d.value / 100 + '%'
    : d.type === 'amount'
      ? '立减 ' + money(d.value)
      : d.type === 'price'
        ? '活动价 ' + money(d.value)
        : ''
export const bonusText = (b?: Bonus) =>
  [b?.months && b.months + ' 个月', b?.days && b.days + ' 天', b?.bytes && bytes(b.bytes)]
    .filter(Boolean)
    .join('、')
export const localTime = (stamp: number) => {
  const d = new Date(stamp * 1000)
  return new Date(+d - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export const instant = (value: string) => Math.floor(new Date(value).getTime() / 1000)
export function MarketingList<T>({
  title,
  items,
  columns,
  rowKey,
  fields,
  values,
  extra,
  summary,
  empty,
  children,
}: {
  title: string
  items?: T[]
  columns: [string, (item: T) => ReactNode][]
  rowKey: (item: T) => string
  fields: Fields
  values: (item: T) => Record<string, number | boolean | string>
  extra: ReactNode
  summary?: (rows: T[]) => ReactNode
  empty: string
  children?: ReactNode
}) {
  const [filter, change] = useState<Condition[]>([])
  const rows = items?.filter((x) => matches(filter, values(x)))
  const [index, move] = useState(0)
  const size = 30
  const last = Math.max(0, Math.ceil((rows?.length || 0) / size) - 1)
  const page = Math.min(index, last)
  return (
    <Card title={title} extra={<div className="actions marketTools">{extra}</div>}>
      <FieldFilter
        result={rows && '共 ' + rows.length + ' 条'}
        fields={fields}
        apply={(x) => {
          change(x)
          move(0)
        }}
      />
      {children}
      {rows && rows.length > 0 ? (
        <>
          {summary && <div className="marketSummary">{summary(rows)}</div>}
          <AdminTable
            label={title + '列表'}
            items={rows.slice(page * size, (page + 1) * size)}
            columns={columns}
            rowKey={rowKey}
          />
          {last > 0 && (
            <div className="actions">
              <button disabled={!page} onClick={() => move(page - 1)}>
                上一页
              </button>
              第 {page + 1} / {last + 1} 页
              <button disabled={page === last} onClick={() => move(page + 1)}>
                下一页
              </button>
            </div>
          )}
        </>
      ) : (
        rows && <Empty>{filter.length ? '没有符合条件的记录' : empty}</Empty>
      )}
    </Card>
  )
}

export function TrialButton() {
  const { target } = useSpace()
  const [open, show] = usePageState('trial-open', !!target.trial)
  return (
    <>
      <button onClick={() => show(true)}>
        <Calculator size={16} />
        价格试算
      </button>
      {open && <Trial close={() => show(false)} />}
    </>
  )
}
type TrialChoice = { id: string; title: string; reason?: string; until: number }
type TrialPrice = { quote: Quote; options: TrialChoice[]; promotions: string[] }
function Trial({ close }: { close: () => void }) {
  const { api } = useApp(),
    { busy, submit } = useTask()
  const { data, message } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const { target, visit, can } = useSpace()
  const [plan, pick] = useState(target.trial?.plan || '')
  const [output, set] = useState<TrialPrice & { email: string; coupon: string }>()
  const [coupons, list] = useState<TrialChoice[]>([])
  const [choice, choose] = useState('')
  function clear() {
    list([])
    choose('')
    set(undefined)
  }
  const options = data?.filter((x) => x.prices?.length)
  const selected = options?.find((p) => p.plan === plan)
  return (
    <Modal title="价格试算" drawer close={close} locked={busy}>
      {message}
      <form
        className="stack"
        onChange={(e) => {
          if (e.target.getAttribute('name') !== 'coupon') clear()
          else set(undefined)
        }}
        onSubmit={submit(async (f) => {
          const months = Number(field(f, 'months')),
            email = field(f, 'email'),
            coupon = field(f, 'coupon')
          set(undefined)
          const result = await api
            .request<TrialPrice>('/v1/admin/marketing/trial', {
              email,
              cart: { plan, action: months ? 'purchase' : 'reset', months, coupon },
            })
            .catch((e) => {
              clear()
              throw e
            })
          list(result.options)
          set({ ...result, email, coupon })
        })}
      >
        <fieldset disabled={busy} className="marketFields">
          <label>
            用户邮箱
            <input
              required
              type="email"
              name="email"
              defaultValue={target.email}
              placeholder="输入完整邮箱"
            />
          </label>
          <label>
            套餐
            <select
              aria-label="套餐"
              required
              value={plan}
              key={String(!!data)}
              onChange={(e) => pick(e.target.value)}
            >
              <option value="">选择套餐</option>
              {options?.map((x) => (
                <option key={x.plan} value={x.plan}>
                  {x.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            购买周期
            <select
              name="months"
              required
              key={plan + String(!!selected)}
              defaultValue={plan === target.trial?.plan ? target.trial?.months : undefined}
              disabled={!selected}
            >
              {selected?.prices.map((x) => (
                <option key={x.months} value={x.months}>
                  {x.months ? cycle(x.months) : '重置流量'} · {money(x.amount)}
                </option>
              ))}
            </select>
          </label>
          <label>
            优惠券
            <select name="coupon" value={choice} onChange={(e) => choose(e.target.value)}>
              <option value="">自动选择最优组合</option>
              <option value="-">不使用优惠券</option>
              {coupons.map((c) => (
                <option key={c.id} value={c.id} disabled={!!c.reason}>
                  {c.title} · {new Date(c.until * 1000).toLocaleDateString()}{' '}
                  {c.reason ? ' · ' + c.reason : ''}
                </option>
              ))}
            </select>
          </label>
        </fieldset>
        <small>按当前权益和余额计算，试算后可指定优惠券。试算不会下单或占用优惠券。</small>
        <button className="primary" disabled={busy || !selected}>
          开始试算
        </button>
        {output && (
          <div aria-live="polite" className="stack">
            <Breakdown quote={output.quote} />
            <small>
              {output.promotions.length ? '当前可参与试算的活动' : '当前没有满足时间和参与次数的活动'}
            </small>
            {output.promotions.map((msg, i) => (
              <span key={i}>{msg}</span>
            ))}
            {coupons.length === 0 && <small>该用户没有未使用且未过期的优惠券。</small>}
            {coupons
              .filter((c) => c.reason)
              .map((c) => (
                <small key={c.id}>
                  {c.title} · {c.reason}
                </small>
              ))}
            {can('orders') && (
              <button
                type="button"
                onClick={() =>
                  visit('orders', {
                    email: output.email,
                    trial: {
                      plan,
                      months: output.quote.months,
                      coupon: output.coupon,
                      title: output.quote.coupon_title,
                    },
                  })
                }
              >
                带入代客下单
              </button>
            )}
          </div>
        )}
      </form>
    </Modal>
  )
}

export function readScope(f: FormData) {
  return {
    plans: f.getAll('plans').map(String),
    periods: f.getAll('periods').map(Number),
    kinds: f.getAll('kinds').map(String),
    minimum: cents(field(f, 'minimum')),
  }
}
export function ScopeFields({ value, reset = true }: { value?: OfferScope; reset?: boolean }) {
  const { data, message } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const cycles = [
    ...new Set([
      ...(value?.periods || []),
      ...(data || []).flatMap((p) => (p.prices || []).map((x) => x.months)),
    ]),
  ]
    .filter((n) => reset || n > 0)
    .sort((a, b) => a - b)
  const plans = new Map(data?.filter((p) => p.prices?.length).map((p) => [p.plan, p.name]))
  for (const id of value?.plans || []) {
    if (!plans.has(id)) plans.set(id, id)
  }
  return (
    <fieldset className="marketFields">
      <legend>使用范围</legend>
      <small>每项可多选。留空表示该项不限。</small>
      {message}
      <div>
        <strong>适用套餐</strong>
        <div className="marketChoices">
          {[...plans].map(([id, name]) => (
            <label className="check" key={id}>
              <input
                type="checkbox"
                name="plans"
                value={id}
                defaultChecked={value?.plans?.includes(id)}
              />
              {name}
            </label>
          ))}
        </div>
      </div>
      <div>
        <strong>适用周期</strong>
        <div className="marketChoices">
          {cycles.map((n) => (
            <label className="check" key={n}>
              <input
                type="checkbox"
                name="periods"
                value={n}
                defaultChecked={value?.periods?.includes(n)}
              />
              {n ? cycle(n) : '重置流量'}
            </label>
          ))}
        </div>
      </div>
      <div>
        <strong>订单类型</strong>
        <div className="marketChoices">
          {Object.entries(orderTypes)
            .filter(([k]) => reset || k !== 'reset')
            .map(([k, title]) => (
              <label className="check" key={k}>
                <input
                  type="checkbox"
                  name="kinds"
                  value={k}
                  defaultChecked={value?.kinds?.includes(k)}
                />
                {title}
              </label>
            ))}
        </div>
      </div>
      <label>
        最低消费（元）
        <input
          type="number"
          name="minimum"
          required
          min="0"
          max="1000000"
          step="0.01"
          defaultValue={(value?.minimum || 0) / 100}
        />
      </label>
    </fieldset>
  )
}
export function scopeText(v: OfferScope, plans?: CatalogItem[]) {
  return [
    v.plans?.length
      ? v.plans.map((id) => plans?.find((x) => x.plan === id)?.name || id).join('、')
      : '全部套餐',
    v.periods?.map((n) => (n ? cycle(n) : '重置流量')).join('、'),
    v.kinds?.map((k) => orderTypes[k as keyof typeof orderTypes]).join('、'),
  ]
    .filter(Boolean)
    .join(' · ')
}
export function readDiscount(f: FormData): Discount {
  const type = field(f, 'discount')
  return { type, value: type === 'gift' ? 0 : cents(field(f, 'discount_value')) }
}
export function DiscountFields({ value, extended = false }: { value?: Discount; extended?: boolean }) {
  const [type, pick] = useState(value?.type || 'amount')
  return (
    <div className="marketColumns">
      <label>
        优惠类型
        <select name="discount" value={type} onChange={(e) => pick(e.target.value)}>
          <option value="amount">减免金额</option>
          <option value="percent">减免比例</option>
          {extended && (
            <>
              <option value="price">指定售价</option>
              <option value="gift">仅赠送权益</option>
            </>
          )}
        </select>
      </label>
      {type !== 'gift' && (
        <label>
          {type === 'percent'
            ? '减免比例（%）'
            : type === 'amount'
              ? '减免金额（元）'
              : '指定售价（元）'}
          <input
            name="discount_value"
            type="number"
            key={type}
            min={type === 'price' ? 0 : 0.01}
            max={type === 'percent' ? 100 : 1000000}
            required
            step="0.01"
            placeholder={type === 'percent' ? '输入 20 即打八折' : '0.00'}
            defaultValue={value?.type === type ? value.value / 100 : undefined}
          />
        </label>
      )}
    </div>
  )
}

export function readBonus(f: FormData, prefix = ''): Bonus {
  return {
    days: Number(field(f, prefix + 'days')),
    months: Number(field(f, prefix + 'months')),
    bytes: Math.round(Number(field(f, prefix + 'gb')) * 2 ** 30),
  }
}
export function BonusFields({ value, prefix = '' }: { value?: Bonus; prefix?: string }) {
  return (
    <div className="marketColumns">
      <label>
        赠送月数
        <input
          type="number"
          name={prefix + 'months'}
          defaultValue={value?.months || 0}
          min={0}
          max={60}
        />
      </label>
      <label>
        赠送天数
        <input type="number" name={prefix + 'days'} defaultValue={value?.days || 0} min={0} max={3650} />
      </label>
      <label>
        赠送流量（GB）
        <input
          type="number"
          name={prefix + 'gb'}
          defaultValue={(value?.bytes || 0) / 2 ** 30}
          min={0}
          max={100000}
          step="any"
        />
      </label>
      <small>先使用套餐流量，赠送流量剩余部分可跨月使用。赠送时长不参与套餐变更折抵。</small>
    </div>
  )
}
