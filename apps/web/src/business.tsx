import { ListFilter } from './list-tools'
import { useState } from 'react'
import { Search } from 'lucide-react'
import { AdminTable } from './admin-table'
import { at, Card, Empty, Line, Modal, useApp, useTask, money, cycle, now, field, cents } from './ui'
import type { Product, CatalogItem, Quote, Price, Campaign } from './contracts'
import { useQuery, useSpace } from './workspace'
import { dateValue } from './dashboard'
import { Fault } from './api'

const events: Record<string, string> = {
  order: '订单抵扣',
  deposit: '余额充值',
  referral: '订单返佣',
  referral_refund: '返佣退款',
  commission_offset: '返佣抵扣',
  change_return: '变更余款',
  release: '取消返还',
  transfer: '佣金划转',
  withdraw: '申请提现',
  gift: '礼品卡兑换',
  withdrawal_return: '提现退回',
}
const pockets: Record<string, string> = { commission: '佣金', balance: '钱包余额' }
const states: Record<string, string> = {
  redeemed: '已兑换',
  expired: '已失效',
  ready: '可使用',
  reserved: '已占用',
  future: '待生效',
  used: '已使用',
  void: '已作废',
  valid: '有效邀请',
  pending: '待首购',
  credited: '已入账',
}
type BookFilter = {
  search: string
  state: string
  kind: string
  from: number
  until: number
  offset: number
}
function initial(search = ''): BookFilter {
  return { search, state: '', kind: '', from: 0, until: 0, offset: 0 }
}
type FilterProps = {
  options: Record<string, string>
  filter: BookFilter
  change: (v: BookFilter) => void
  placeholder: string
  ledger?: boolean
  withdraw?: boolean
}
function Filters({ options, filter, change, placeholder, ledger, withdraw }: FilterProps) {
  const { notify } = useApp()
  return (
    <ListFilter>
      <form
        className="finder"
        onSubmit={(e) => {
          e.preventDefault()
          const f = new FormData(e.currentTarget),
            from = dateValue(field(f, 'start')),
            until = dateValue(field(f, 'end'), true)
          if (until && until <= from) {
            notify('请检查查询区间', true)
            return
          }
          change({
            search: field(f, 'query'),
            state: field(f, 'state'),
            kind: field(f, 'kind'),
            from,
            until,
            offset: 0,
          })
        }}
        onReset={(e) => {
          e.preventDefault()
          for (const item of e.currentTarget.querySelectorAll('input,select'))
            (item as HTMLInputElement | HTMLSelectElement).value = ''
          change(initial())
        }}
      >
        <input
          aria-label="查找记录"
          name="query"
          placeholder={placeholder}
          type="search"
          defaultValue={filter.search}
        />
        <select aria-label={ledger ? '账户类型' : '记录状态'} name="state" defaultValue={filter.state}>
          <option value="">{ledger ? '全部账户' : '全部状态'}</option>
          {Object.entries(options).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
        {withdraw && (
          <select aria-label="提现方式" name="kind">
            <option value="">全部方式</option>
            <option value="manual">人工转账</option>
          </select>
        )}
        {ledger && (
          <select aria-label="业务类型" name="kind">
            <option value="">全部业务</option>
            {Object.entries(events).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        )}
        <details className="moreOptions">
          <summary>时间范围</summary>
          <label>
            开始日期
            <input type="date" name="start" />
          </label>
          <label>
            结束日期
            <input type="date" name="end" />
          </label>
        </details>
        <button>
          <Search />
          查询
        </button>
        <button type="reset">重置</button>
      </form>
    </ListFilter>
  )
}
function Pager({
  total,
  filter,
  change,
}: {
  total: number
  filter: BookFilter
  change: (f: BookFilter) => void
}) {
  if (!filter.offset && total <= 50) return null
  return (
    <div className="recordStep">
      <button
        disabled={!filter.offset}
        onClick={() => change({ ...filter, offset: Math.max(0, filter.offset - 50) })}
      >
        上一页
      </button>
      第 {filter.offset / 50 + 1} 页 · 共 {total} 条
      <button
        disabled={filter.offset + 50 >= total}
        onClick={() => change({ ...filter, offset: filter.offset + 50 })}
      >
        下一页
      </button>
    </div>
  )
}
type Entry = {
  seq: number
  pocket: string
  delta: number
  after_value: number
  event: string
  created: number
  email: string
  reference: string
  peer?: { pocket: string; delta: number; balance: number }
}
type Statement = {
  total: number
  rows: Entry[]
  summary: { pocket: string; income: number; expense: number; net: number }[]
}
export function Ledger() {
  const { target, can, visit } = useSpace()
  const [filter, change] = useState(initial(target.email || target.id))
  const { data, message } = useQuery<Statement>('/v1/admin/ledger', filter)
  const [entry, show] = useState<Entry>()
  return (
    <Card title="钱包流水" extra={data && <small>{data.total} 笔</small>}>
      <Filters
        options={pockets}
        ledger
        placeholder="会员邮箱或关联订单号"
        filter={filter}
        change={change}
      />
      {message}
      {data && (
        <>
          <div className="statStrip">
            {data.summary.map((x) => (
              <div className="impact" key={x.pocket}>
                <strong>
                  {pockets[x.pocket]} · 净额 {money(x.net)}
                </strong>
                <p>
                  入账 {money(x.income)}　支出 {money(x.expense)}
                </p>
              </div>
            ))}
          </div>
          <p className="caption">统计各账户变动。佣金划转在两边各记一笔，不产生外部收入。</p>
          {data.rows.length ? (
            <AdminTable
              label="钱包记录"
              items={data.rows}
              rowKey={(e) => String(e.seq)}
              columns={[
                ['时间', (e) => at(e.created)],
                ['会员', (e) => e.email],
                ['账户', (e) => pockets[e.pocket]],
                ['业务', (e) => events[e.event] || e.event],
                [
                  '变动金额',
                  (e) => (
                    <strong className={e.delta > 0 ? 'success' : ''}>
                      {e.delta > 0 ? '+' : ''}
                      {money(e.delta)}
                    </strong>
                  ),
                ],
                ['变动后余额', (e) => money(e.after_value)],
                [
                  '关联单号',
                  (e) => (
                    <button className="itemName" onClick={() => show(e)}>
                      …{e.reference.slice(-8)}
                    </button>
                  ),
                ],
              ]}
            />
          ) : (
            <Empty>没有符合条件的流水</Empty>
          )}
          <Pager filter={filter} change={change} total={data.total} />
        </>
      )}
      {entry && (
        <Modal drawer title="流水详情" close={() => show(undefined)}>
          <strong>{entry.email}</strong>
          <Line label="业务">{events[entry.event] || entry.event}</Line>
          <Line label="变动">
            {pockets[entry.pocket]} · {money(entry.delta)}
          </Line>
          <Line label="关联编号">{entry.reference}</Line>
          <Line label="时间">{at(entry.created)}</Line>
          {entry.peer && (
            <div className="impact">
              对应{pockets[entry.peer.pocket]}变动 {money(entry.peer.delta)}，变动后{' '}
              {money(entry.peer.balance)}
            </div>
          )}
          {can('orders') &&
            ['order', 'deposit', 'referral', 'change_return', 'release'].includes(entry.event) && (
              <button onClick={() => visit('orders', { id: entry.reference })}>查看关联订单</button>
            )}
        </Modal>
      )}
    </Card>
  )
}

type Row = {
  suffix: string
  amount: number
  email: string
  created: number
  expires: number
  actor: string
  redeemed_at: number
  state: string
  invited: string
  bp?: number
  reference: string
  title: string
  use_default?: boolean
  base?: number
}
type View = 'gifts' | 'referrals' | 'commissions' | 'coupons'
const labels = {
  gifts: '礼品卡',
  referrals: '邀请关系',
  commissions: '佣金记录',
  coupons: '优惠券使用记录',
}
const searches = {
  gifts: '尾号或兑换账号',
  referrals: '邀请人或被邀请人',
  commissions: '账号或订单号',
  coupons: '券名、持有人或订单号',
}
const options: Record<View, string[]> = {
  gifts: ['ready', 'redeemed', 'expired'],
  referrals: ['pending', 'valid'],
  coupons: ['ready', 'future', 'used', 'reserved', 'expired', 'void'],
  commissions: ['credited'],
}
export function MarketingBook({ view: initialView, templateID }: { view: View; templateID?: number }) {
  const { target } = useSpace()
  const [view, select] = useState(initialView)
  const [filter, change] = useState(initial(target.email))
  const { data, message } = useQuery<{ data: Row; total: number }[]>('/v1/admin/marketing', {
    ...filter,
    view,
    kind: templateID ? String(templateID) : filter.kind,
  })
  const rows = data?.map((r) => r.data) || []
  const columns: [string, (x: Row) => React.ReactNode][] =
    view === 'gifts'
      ? [
          ['卡号尾号', (x) => (x.suffix ? '•••• ' + x.suffix : '未记录')],
          ['面值', (x) => money(x.amount)],
          ['创建人', (x) => x.actor || '未记录'],
          ['有效期', (x) => at(x.expires)],
          [
            '兑换账号',
            (x) => (
              <>
                {x.email || '—'}
                {x.redeemed_at > 0 && <small>{at(x.redeemed_at)}</small>}
              </>
            ),
          ],
        ]
      : view === 'coupons'
        ? [
            ['优惠券', (x) => x.title],
            ['会员', (x) => x.email],
            ['有效期', (x) => at(x.expires)],
            ['关联订单', (x) => x.reference || '—'],
          ]
        : view === 'commissions'
          ? [
              ['邀请人', (x) => x.email],
              ['被邀请人', (x) => x.invited || '未记录'],
              ['计佣基数', (x) => (x.base != null ? money(x.base) : '未记录')],
              ['历史比例', (x) => (x.bp != null ? x.bp / 100 + '%' : '未记录')],
              ['入账金额', (x) => money(x.amount)],
              ['订单号', (x) => x.reference],
            ]
          : [
              ['邀请人', (x) => x.email],
              ['被邀请人', (x) => x.invited],
              ['当前返佣', (x) => (x.bp ?? 0) / 100 + '% · ' + (x.use_default ? '默认' : '个人')],
            ]
  columns.push(
    [
      view === 'referrals'
        ? '邀请时间'
        : view === 'coupons'
          ? '发放时间'
          : view === 'gifts'
            ? '创建时间'
            : '入账时间',
      (x) => (x.created ? at(x.created) : '未记录'),
    ],
    ['状态', (x) => states[x.state] || x.state],
  )
  const list = ['referrals', 'commissions'] as const
  return (
    <Card
      title={labels[view]}
      extra={
        initialView === 'referrals' ? (
          <div className="networkTabs">
            {list.map((t) => (
              <button
                key={t}
                aria-pressed={view === t}
                onClick={() => {
                  select(t)
                  change(initial(target.email))
                }}
              >
                {labels[t]}
              </button>
            ))}
          </div>
        ) : null
      }
    >
      <Filters
        key={view}
        placeholder={searches[view]}
        options={Object.fromEntries(options[view].map((k) => [k, states[k]]))}
        filter={filter}
        change={change}
      />
      {message}
      {rows.length ? (
        <AdminTable
          columns={columns}
          label={labels[view]}
          rowKey={(x) => String(rows.indexOf(x))}
          items={rows}
        />
      ) : (
        data && <Empty>暂无符合条件的记录</Empty>
      )}
      <Pager filter={filter} change={change} total={data?.[0]?.total || 0} />
    </Card>
  )
}
type Offer = { plan: CatalogItem; price: Price }
function dateTime(v: number) {
  const d = new Date(v * 1000)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export function CampaignForm({
  item,
  plans,
  close,
}: {
  item: Offer | null
  plans: CatalogItem[]
  close: () => void
}) {
  const { api, reload, notify } = useApp(),
    { busy, submit, run } = useTask()
  const [id, pick] = useState(item?.plan.plan || plans[0]?.plan)
  const plan = plans.find((p) => p.plan === id)
  const [months, select] = useState(item?.price.months ?? plan?.prices[0]?.months)
  const [preview, stage] = useState<{ price: Price; quotes: Quote[] }>()
  const [remove, ask] = useState(false)
  const selected = plan?.prices.find((p) => p.months === months)
  const offer = selected?.campaign
  if (!plan || !selected)
    return (
      <Modal title="优惠活动" close={close}>
        <p>计价周期已变更，请重新选择。</p>
      </Modal>
    )
  function save(price: Price) {
    if (!plan) return
    const {
      plan: id,
      level,
      block_in,
      block_out,
      no_credit,
      visible,
      renewable,
      advance,
      description,
      prices,
    } = plan
    const p: Product = {
      plan: id,
      level,
      block_in,
      block_out,
      no_credit,
      visible,
      renewable,
      advance,
      description,
      prices: prices.map((x) => (x.months === months ? price : x)),
    }
    run(async () => {
      await api.request('/v1/admin/products', p)
      close()
      reload()
      notify('活动已保存')
    })
  }
  return (
    <Modal title={item ? '编辑活动' : '创建活动'} drawer locked={busy} close={close}>
      <form
        className="stack"
        onChange={() => stage(undefined)}
        onSubmit={submit(async (f) => {
          const campaign: Campaign = {
            name: field(f, 'name'),
            from: new Date(field(f, 'from')).getTime() / 1000,
            until: new Date(field(f, 'until')).getTime() / 1000,
            discount: { type: field(f, 'type'), value: cents(field(f, 'value')) },
            allow_member: f.has('member'),
            allow_coupon: f.has('coupon'),
          }
          if (campaign.from >= campaign.until) throw new Fault('invalid_input')
          const price = { ...selected, campaign }
          const quotes = await api.request<Quote[]>('/v1/admin/campaigns/price', {
            price,
            member: cents(field(f, 'rate')),
            coupon: cents(field(f, 'credit')),
            stack: f.has('stack'),
          })
          stage({ price, quotes })
        })}
      >
        <div className="two">
          <label>
            套餐
            <select
              value={id}
              disabled={!!item}
              onChange={(e) => {
                pick(e.target.value)
                select(plans.find((p) => p.plan === e.target.value)!.prices[0].months)
              }}
            >
              {plans.map((p) => (
                <option key={p.plan} value={p.plan}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            周期
            <select value={months} disabled={!!item} onChange={(e) => select(Number(e.target.value))}>
              {plan.prices.map((p) => (
                <option key={p.months} value={p.months}>
                  {p.months ? cycle(p.months) : '重置流量'} · {money(p.amount)}
                </option>
              ))}
            </select>
          </label>
        </div>
        {offer && !item && <p role="alert">此周期已有活动，修改前请核对原有规则。</p>}
        <div key={id + ':' + months} className="stack">
          <label>
            活动名称
            <input name="name" required defaultValue={offer?.name} maxLength={60} />
          </label>
          <div className="two">
            <label>
              优惠方式
              <select name="type" defaultValue={offer?.discount.type || 'percent'}>
                <option value="percent">减免百分比</option>
                <option value="amount">立减金额（元）</option>
                <option value="price">活动价（元）</option>
              </select>
            </label>
            <label>
              数值
              <input
                type="number"
                name="value"
                required
                min={0}
                step=".01"
                defaultValue={offer ? offer.discount.value / 100 : 10}
              />
            </label>
          </div>
          <label>
            开始时间
            <input
              name="from"
              type="datetime-local"
              required
              defaultValue={dateTime(offer?.from || now())}
            />
          </label>
          <label>
            结束时间
            <input
              name="until"
              type="datetime-local"
              required
              defaultValue={dateTime(offer?.until || now() + 7 * 86400)}
            />
          </label>
          <label className="check">
            <input name="member" type="checkbox" defaultChecked={offer?.allow_member} />
            允许叠加会员优惠
          </label>
          <label className="check">
            <input name="coupon" type="checkbox" defaultChecked={offer?.allow_coupon} />
            允许使用优惠券
          </label>
        </div>
        <h3>活动期试算</h3>
        <div className="two">
          <label>
            会员优惠（%）
            <input type="number" name="rate" defaultValue="10" min="0" max="100" step=".01" required />
          </label>
          <label>
            示例抵用券（元）
            <input type="number" name="credit" defaultValue="5" min="0" step=".01" required />
          </label>
        </div>
        <label className="check">
          <input name="stack" type="checkbox" defaultChecked />
          示例券允许与会员叠加
        </label>
        <button disabled={busy}>预览优惠组合</button>
        {preview && (
          <div className="impact">
            {preview.quotes.map((x, i) => (
              <div key={i}>
                <Line label={['无券', '仅会员', '仅用券', '会员与优惠券'][i]}>{money(x.final)}</Line>
                <small>
                  活动 −{money(x.activity)}　会员 −{money(x.member)}　券 −{money(x.coupon)}
                </small>
              </div>
            ))}
            <p>结算选择合规组合中总价最低的一项。互斥优惠不会同时计入，金额相同时优先保留优惠券。</p>
            <button
              className="primary full"
              type="button"
              disabled={busy}
              onClick={() => save(preview.price)}
            >
              确认保存活动
            </button>
          </div>
        )}
        {item && (
          <button type="button" className="danger" onClick={() => ask(true)}>
            移除活动
          </button>
        )}
      </form>
      {remove && (
        <Modal title="确认移除活动" close={() => ask(false)} locked={busy}>
          <p>
            {plan.name} · {cycle(selected.months)} · {offer?.name}。已生成的订单金额不会改变。
          </p>
          <button className="danger full" onClick={() => save({ ...selected, campaign: undefined })}>
            确认移除
          </button>
        </Modal>
      )}
    </Modal>
  )
}

type Payout = {
  id: string
  email: string
  amount: number
  method: string
  state: string
  created: number
  reviewer: string
  reason: string
  suffix: string
  decision_at: number
  total: number
}
const results: Record<string, string> = { requested: '待审核', approved: '审核通过', declined: '已退回' }
export function Approvals() {
  const { api, reload, notify } = useApp()
  const { target, visit } = useSpace()
  const [filter, change] = useState({ ...initial(target.email), state: target.filter || '' })
  const { message, data } = useQuery<Payout[]>('/v1/admin/withdrawals/search', filter)
  const [item, show] = useState<Payout & { destination?: string }>()
  const [action, choose] = useState('')
  const { busy, run, submit } = useTask()
  const stamp = (v: number) => new Date(v * 1000).toLocaleString()
  function clear() {
    show(undefined)
    choose('')
  }
  const check = (v: Payout) =>
    run(async () => {
      const info =
        v.state === 'requested'
          ? await api.request<{ destination: string }>('/v1/admin/withdrawals/' + v.id)
          : {}
      show({ ...v, ...info })
    })
  return (
    <Card title="提现审核" extra={<small>待审核优先 · 先申请先处理</small>}>
      <Filters
        filter={filter}
        options={results}
        withdraw
        change={change}
        placeholder="会员邮箱或提现编号"
      />
      {message}
      {data && (
        <>
          {data.length ? (
            <AdminTable
              label="提现申请"
              items={data}
              rowKey={(v) => v.id}
              columns={[
                ['会员', (v) => v.email],
                ['申请金额', (v) => money(v.amount)],
                [
                  '方式 / 收款账号',
                  (v) => (
                    <>
                      {v.method === 'manual' ? '人工转账' : v.method}
                      <small>••••{v.suffix}</small>
                    </>
                  ),
                ],
                ['申请时间', (v) => stamp(v.created)],
                ['状态', (v) => results[v.state]],
                ['处理人', (v) => v.reviewer || '—'],
                [
                  '操作',
                  (v) => (
                    <button disabled={busy} onClick={() => check(v)}>
                      {v.state === 'requested' ? '审核' : '详情'}
                    </button>
                  ),
                ],
              ]}
            />
          ) : (
            <Empty>暂无申请</Empty>
          )}
          <Pager filter={filter} change={change} total={data[0]?.total || 0} />
        </>
      )}
      {item && (
        <Modal drawer title="提现详情" locked={busy} close={clear}>
          <div className="stack">
            <div className="drawerLead">
              <strong>{item.email}</strong>
              <small>{item.id}</small>
            </div>
            <Line label="申请金额">{money(item.amount)}</Line>
            <Line label="申请时间">{stamp(item.created)}</Line>
            <Line label="收款账号">{item.destination || '••••' + item.suffix}</Line>
            <button onClick={() => visit('ledger', { id: item.id })}>查看佣金流水</button>
            {item.state === 'requested' ? (
              <>
                <p className="impact">通过仅登记审核结果，款项仍需单独支付。退回时，佣金会原路返还。</p>
                {!action ? (
                  <div className="actions">
                    <button className="danger" onClick={() => choose('declined')}>
                      退回
                    </button>
                    <button className="primary" onClick={() => choose('approved')}>
                      通过审核
                    </button>
                  </div>
                ) : (
                  <form
                    className="stack"
                    onSubmit={submit(async (f) => {
                      try {
                        await api.request('/v1/admin/withdrawals/' + item.id, {
                          approve: action === 'approved',
                          amount: item.amount,
                          reason: field(f, 'reason'),
                        })
                        notify(action === 'approved' ? '审核已通过，尚未打款' : '已退回佣金')
                        clear()
                      } catch (e) {
                        if (e instanceof Fault && e.code === 'conflict') clear()
                        throw e
                      } finally {
                        reload()
                      }
                    })}
                  >
                    <label>
                      复核金额（元）
                      <input
                        required
                        type="number"
                        step=".01"
                        min={item.amount / 100}
                        max={item.amount / 100}
                        placeholder="重新输入申请金额"
                      />
                    </label>
                    <label>
                      {action === 'approved' ? '审核备注（可选）' : '退回原因'}
                      <textarea name="reason" required={action === 'declined'} maxLength={150} />
                    </label>
                    <button className="primary" disabled={busy}>
                      {action === 'approved' ? '确认通过' : '确认退回'} · {money(item.amount)}
                    </button>
                    <button type="button" onClick={() => choose('')}>
                      返回修改
                    </button>
                  </form>
                )}
              </>
            ) : (
              <>
                <Line label="处理结果">{results[item.state]}</Line>
                <Line label="处理人">{item.reviewer || '历史记录'}</Line>
                {!!item.decision_at && <Line label="处理时间">{stamp(item.decision_at)}</Line>}
                <p>{item.reason}</p>
              </>
            )}
          </div>
        </Modal>
      )}
    </Card>
  )
}
