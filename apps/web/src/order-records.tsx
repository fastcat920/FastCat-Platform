import { Metrics, CopyValue, DetailSections } from './detail'
import { usePageState } from './page-state'
import {
  FieldFilter,
  type Condition,
  type Fields,
  encodeConditions,
  dateConditions,
  yesNo,
} from './field-filter'
import { AssignOrder, csv } from './admin-actions'

import { RecordDrawer, useSpace } from './workspace'
import { AdminTable } from './admin-table'
import { useState, useEffect } from 'react'
import { Card, Empty, Line, Modal, label, cycle, money, useApp, useLoad } from './ui'
import { describe } from './api'
import { Breakdown, orderKind, orderKinds, quoteOriginal } from './commerce'
import type { Order } from './contracts'
import './order-records.css'

type RecordItem = Order & {
  record_no: number
  member_no: number
  commission: number
  email: string
  plan_name: string
  reference: string
  merchant: string
}
type Page = { items: RecordItem[]; more: boolean; total: number; paid: number }
const when = (n: number) => new Date(n * 1000).toLocaleString('zh-CN', { hour12: false })
function title(o: RecordItem) {
  const q = o.quote
  return q.action === 'deposit'
    ? '钱包充值'
    : (q.plan_name || o.plan_name || q.plan) +
        ' · ' +
        (q.action === 'reset' ? '重置流量' : cycle(q.months))
}
function state(o: RecordItem) {
  return o.refunded
    ? o.refunded >= o.quote.payable
      ? '已退款'
      : '部分退款'
    : o.state === 'paid'
      ? '已完成'
      : label(o.state)
}
interface History {
  channel_revision?: number
  state: string
  reference: string
  refunds: { amount: number; state: string; created: number; reviewed?: number; reference: string }[]
  reward?: {
    basis: number
    bp: number
    original: number
    net: number
    cancelled: boolean
    due: number
    settled: number
  }
}
function OrderTimeline({ order: o }: { order: RecordItem }) {
  const { data, message } = useLoad<History>('/v1/admin/orders/' + encodeURIComponent(o.id) + '/history')
  const { visit, can } = useSpace()
  const { reload } = useApp()
  const q = o.quote
  const settled = !!o.paid || o.state === 'paid'
  const reward = data?.reward
  const manual = o.reference.startsWith('internal-manual-')
  const refundStates: Record<string, string> = {
    review: '待复核',
    preserved: '保留权益',
    debited: '已冲减',
    absorbed: '已记损失',
  }
  const refunded = data?.refunds.reduce((v, r) => v + r.amount, 0) ?? o.refunded ?? 0
  if (
    data &&
    (data.state !== o.state || data.reference !== o.reference || refunded !== (o.refunded || 0))
  )
    return <button onClick={reload}>订单已变化，刷新详情</button>
  return (
    <section className="stack orderTimeline">
      <Line label="下单报价">
        <span>
          {quoteOriginal(q)} · {when(o.created)}
          <small>
            订单金额 {money(q.final)} · 应收 {money(q.payable)}
          </small>
        </span>
      </Line>
      <Line label={settled ? '支付完成' : '支付状态'}>
        <span>
          {settled
            ? manual
              ? '后台确认 ' + money(q.payable)
              : q.payable
                ? '渠道收款 ' + money(q.payable)
                : '无需渠道付款'
            : state(o)}
          {!!q.balance && (
            <small>
              钱包{settled ? '抵扣' : o.state === 'pending' ? '占用' : '已释放'} {money(q.balance)}
            </small>
          )}
          {!!data?.channel_revision && <small>渠道配置版本 {data.channel_revision}</small>}
          {!!o.paid && <small>{when(o.paid)}</small>}
        </span>
      </Line>
      <Line label="订单权益">
        <span>
          {settled
            ? q.action === 'deposit'
              ? '钱包充值'
              : q.action === 'reset'
                ? '重置流量'
                : title(o)
            : '未发放'}
          {!!q.previous_until && <small>原到期日 {when(q.previous_until)}</small>}
          {!!o.service_until && <small>本单生效至 {when(o.service_until)}</small>}
          {!!q.credit && <small>变更折抵 {money(q.credit)}</small>}
          {!!q.returned && <small>退回余额 {money(q.returned)}</small>}
        </span>
      </Line>
      {message}
      {data && (
        <Line label="邀请返佣">
          {reward ? (
            <span>
              {reward.cancelled ? '已撤销' : reward.settled ? '已入账' : '待结算'} · {money(reward.net)}
              <small>
                计佣基数 {money(reward.basis)} × {reward.bp / 100}% · 原奖励 {money(reward.original)}
              </small>
              {!!(reward.settled || reward.due) && !reward.cancelled && (
                <small>{when(reward.settled || reward.due)}</small>
              )}
            </span>
          ) : (
            '无返佣记录'
          )}
        </Line>
      )}
      {data?.refunds.map((r) => (
        <Line key={r.reference} label={'退款 · ' + refundStates[r.state]}>
          <span>
            {money(r.amount)} · {when(r.created)}
            <small>{r.reference}</small>
            {!!r.reviewed && <small>复核于 {when(r.reviewed)}</small>}
          </span>
        </Line>
      ))}
      {settled && (
        <Line label={manual ? '人工确认净额' : '渠道净收'}>{money(q.payable - refunded)}</Line>
      )}
      {can('reconcile') && !!refunded && (
        <button onClick={() => visit('reconcile', { id: String(o.record_no), filter: 'record_no' })}>
          查看本单退款
        </button>
      )}
    </section>
  )
}
export function OrderRecords() {
  const { api, revision, notify } = useApp()
  const { target: jump, can, visit } = useSpace()
  const fields: Fields = {
    number: ['订单号', 'text'],
    promotion: ['活动ID', 'number'],
    channel: ['支付渠道ID', 'text'],
    email: ['邮箱', 'text'],
    member: ['用户ID', 'number'],
    action: ['订单类型', orderKinds],
    state: [
      '订单状态',
      { pending: '待支付', paid: '已完成（含退款）', cancelled: '已取消', expired: '已失效' },
    ],
    refunded: ['有退款', yesNo],
    plan: ['套餐名称', 'text'],
    months: ['周期（月）', 'number'],
    amount: ['订单金额（元）', 'number'],
    payable: ['实际收款（元）', 'number'],
    commission: ['佣金（元）', 'number'],
    created: ['创建时间', 'date'],
    paid: ['支付时间', 'date'],
    merchant: ['易支付商户单号', 'text'],
    reference: ['支付流水号', 'text'],
    record_no: ['订单ID', 'number'],
    id: ['订单关联标识', 'text'],
  }
  const [conditions, set] = usePageState<Condition[]>('filters', () => [
    ...(jump.channel ? [{ field: 'channel', op: '=', value: jump.channel }] : []),
    ...(jump.promotion ? [{ field: 'promotion', op: '=', value: String(jump.promotion) }] : []),
    ...(jump.member
      ? [{ field: 'member', op: '=', value: String(jump.member) }]
      : jump.email
        ? [{ field: 'email', op: '=', value: jump.email }]
        : []),
    ...(jump.orderNo
      ? [{ field: 'number', op: '=', value: jump.orderNo }]
      : jump.id
        ? [{ field: 'id', op: '=', value: jump.id }]
        : []),
    ...(jump.filter
      ? [
          jump.filter === 'refunded'
            ? { field: 'refunded', op: '=', value: 'true' }
            : { field: 'state', op: '=', value: jump.filter },
        ]
      : []),
    ...dateConditions(jump.from ? 'paid' : 'created', jump.from, jump.until),
  ])
  const [pages, move] = usePageState<{ before: number; beforeID: string }[]>('pages', [])
  const [result, show] = useState<Page>()
  const [error, fail] = useState('')
  const [target, choose] = useState<RecordItem>()
  const [action, ask] = useState<'' | 'cancel' | 'complete'>('')
  const [busy, lock] = useState(false)
  const completing = action === 'complete'
  function closeAction() {
    choose(undefined)
    ask('')
  }
  async function confirmAction() {
    if (!target || !action || busy) return
    lock(true)
    try {
      await api.request('/v1/admin/orders/' + encodeURIComponent(target.id) + '/' + action, {
        payable: target.quote.payable,
      })
      notify(completing ? '订单已完成' : '订单已取消')
    } catch (e) {
      notify(describe(e), true)
    } finally {
      lock(false)
      closeAction()
      move([...pages])
    }
  }
  const [recordId, chooseRecord] = usePageState('record', '')
  const selected = result?.items.find((o) => o.id === recordId)
  const select = (o?: RecordItem) => chooseRecord(o?.id || '')
  useEffect(() => {
    let live = true
    show(undefined)
    fail('')
    api
      .request<Page>('/v1/admin/orders/search', {
        conditions: encodeConditions(fields, conditions),
        ...pages[pages.length - 1],
      })
      .then((v) => {
        if (live) show(v)
      })
      .catch((e) => {
        if (live) fail(describe(e))
      })
    return () => {
      live = false
    }
  }, [api, revision, conditions, pages])
  return (
    <div className="stack">
      <Card
        title="订单列表"
        extra={
          <div className="actions">
            <AssignOrder initial={jump.email} done={() => move([])} />
            <button
              disabled={!result?.items.length}
              onClick={() =>
                csv('订单', [
                  [
                    '订单ID',
                    '订单号',
                    '邮箱',
                    '商品',
                    '状态',
                    '订单金额（分）',
                    '余额抵扣（分）',
                    '应收（分）',
                    '实际收款（分）',
                    '已退款（分）',
                    '创建时间',
                  ],
                  ...(result?.items || []).map((o) => [
                    o.record_no,
                    o.order_no || o.id,
                    o.email,
                    title(o),
                    state(o),
                    o.quote.final,
                    o.state === 'paid' ? o.quote.balance || 0 : '',
                    o.quote.payable,
                    o.state === 'paid' ? o.quote.payable : '',
                    o.refunded || 0,
                    when(o.created),
                  ]),
                ])
              }
            >
              导出本页
            </button>
            <button onClick={() => move([])}>刷新</button>
          </div>
        }
      >
        <FieldFilter
          result={result && '共 ' + result.total + ' 笔'}
          fields={fields}
          initial={conditions}
          apply={(rows) => {
            set(rows)
            chooseRecord('')
            move([])
          }}
        />

        {error ? (
          <p role="alert">{error}</p>
        ) : !result ? (
          <p>正在加载…</p>
        ) : !result.items.length ? (
          <Empty>{conditions.length ? '没有符合条件的订单' : '暂无订单记录'}</Empty>
        ) : (
          <>
            <AdminTable
              label="订单记录"
              items={result.items}
              rowKey={(o) => o.id}
              columns={[
                ['ID', (o) => o.record_no],
                [
                  '订单号',
                  (o) => (
                    <button
                      className="orderNumber"
                      data-record={o.id}
                      title={o.order_no || o.id}
                      aria-label={'查看订单 ' + (o.order_no || o.id)}
                      onClick={() => select(o)}
                    >
                      {(o.order_no || o.id).slice(0, 3)}…{(o.order_no || o.id).slice(-3)}
                    </button>
                  ),
                ],
                ['邮箱', (o) => o.email],
                [
                  '类型',
                  (o) => (
                    <span className={'recordBadge kind-' + o.quote.kind}>{orderKind(o.quote)}</span>
                  ),
                ],
                ['套餐', (o) => o.quote.plan_name || o.plan_name || o.quote.plan || '—'],
                ['周期', (o) => (o.quote.action === 'purchase' ? cycle(o.quote.months) : '—')],
                ['订单金额', (o) => money(o.quote.final)],
                [
                  '实际收款',
                  (o) =>
                    o.state === 'paid' ? (
                      <>
                        <strong>{money(o.quote.payable)}</strong>
                        {!!o.quote.balance && <small>余额 {money(o.quote.balance)}</small>}
                      </>
                    ) : (
                      '—'
                    ),
                ],
                [
                  '状态',
                  (o) => (
                    <span
                      className={
                        'recordBadge ' +
                        (o.refunded
                          ? ''
                          : o.state === 'paid'
                            ? 'good'
                            : o.state === 'pending'
                              ? 'warn'
                              : '')
                      }
                    >
                      {state(o)}
                    </span>
                  ),
                ],
                ['创建时间', (o) => when(o.created)],
                [
                  '操作',
                  (o) =>
                    o.state !== 'pending' || o.expires * 1000 <= Date.now() ? (
                      '—'
                    ) : (
                      <>
                        <button
                          onClick={() => {
                            choose(o)
                            ask('cancel')
                          }}
                        >
                          取消
                        </button>
                        <button
                          onClick={() => {
                            choose(o)
                            ask('complete')
                          }}
                        >
                          完成
                        </button>
                      </>
                    ),
                ],
              ]}
            />
            <div className="actions recordPager">
              <button disabled={!pages.length} onClick={() => move(pages.slice(0, -1))}>
                上一页
              </button>
              <span>第 {pages.length + 1} 页</span>
              <button
                disabled={!result.more}
                onClick={() => {
                  const o = result.items[result.items.length - 1]!
                  move([...pages, { before: o.created, beforeID: o.id }])
                }}
              >
                下一页
              </button>
            </div>
          </>
        )}
      </Card>
      {target && (
        <Modal
          title={completing ? '确认完成订单？' : '确认取消订单？'}
          locked={busy}
          close={closeAction}
        >
          <div className="stack" style={{ overflowWrap: 'anywhere' }}>
            <strong>
              {title(target)} · {state(target)}
            </strong>
            <div>{target.email}</div>
            <div className="code">{target.order_no || target.id}</div>
            <Line label="应收金额">{money(target.quote.payable)}</Line>
            <Line label="钱包抵扣">{money(target.quote.balance)}</Line>
            {target.merchant && <Line label="渠道商户单号">{target.merchant}</Line>}
            {target.reference && <Line label="支付流水">{target.reference}</Line>}
            {completing && target.merchant && (
              <small>先核对商户单号和回调，支付平台未到账时请保留待支付状态。</small>
            )}
            <>
              {' '}
              <p>
                {completing
                  ? '请先核实款项已到账。确认后将立即发放订单权益，不会向支付平台发起扣款。'
                  : '请确认用户尚未付款。取消后将释放占用的余额和优惠券，订单无法继续支付。'}
              </p>
              <button disabled={busy} onClick={closeAction}>
                返回
              </button>
              <button className="primary" disabled={busy} onClick={confirmAction}>
                {busy ? '处理中…' : completing ? '确认完成' : '确认取消订单'}
              </button>
            </>
          </div>
        </Modal>
      )}
      {selected && (
        <RecordDrawer
          items={result?.items || []}
          id={(x) => x.id}
          title="订单详情"
          selected={selected}
          choose={select}
        >
          <div className="stack" style={{ overflowWrap: 'anywhere' }}>
            <div className="drawerLead">
              <strong>
                {title(selected)} · {state(selected)}
              </strong>
              <span className="muted">订单 ID {selected.record_no}</span>
              <CopyValue label="订单号" value={selected.order_no || selected.id} />
            </div>
            <Line label="用户">
              {can('members') ? (
                <button
                  className="itemName"
                  title="查看用户"
                  onClick={() => visit('members', { member: selected.member_no, email: selected.email })}
                >
                  {selected.email}
                </button>
              ) : (
                selected.email
              )}
            </Line>
            <Metrics
              items={[
                ['订单金额', money(selected.quote.final)],
                selected.state === 'paid'
                  ? ['实际收款', money(selected.quote.payable)]
                  : ['应收', selected.state === 'pending' ? money(selected.quote.payable) : '—'],
                ['已退款', money(selected.refunded || 0)],
              ]}
            />
            <DetailSections
              key={selected.id}
              sections={[
                ['订单进度', <OrderTimeline order={selected} />],
                ['费用明细', <Breakdown quote={selected.quote} order={selected} />],
                [
                  '交易与结算',
                  <>
                    {!selected.paid && <Line label="支付截止">{when(selected.expires)}</Line>}
                    {selected.merchant && (
                      <div>
                        易支付商户单号<div className="code">{selected.merchant}</div>
                      </div>
                    )}
                    {selected.reference &&
                      (selected.reference.startsWith('internal-') ? (
                        <Line label="结算方式">
                          {selected.reference.startsWith('internal-manual-')
                            ? '后台确认完成'
                            : selected.quote.balance > 0
                              ? '钱包余额结算'
                              : '无需支付'}
                        </Line>
                      ) : (
                        <div>
                          支付流水号<div className="code">{selected.reference}</div>
                        </div>
                      ))}
                    <Line label="已入账佣金">{money(selected.commission)}</Line>
                  </>,
                ],
              ]}
            />
            <div className="detailFoot">
              {can('campaigns') && selected.quote.action !== 'deposit' && (
                <button
                  onClick={() =>
                    visit('campaigns', {
                      email: selected.email,
                      trial: { plan: selected.quote.plan, months: selected.quote.months },
                    })
                  }
                >
                  按现价试算
                </button>
              )}
              {can('coupons') && !!(selected.quote.coupon || selected.quote.coupon_id) && (
                <button
                  onClick={() =>
                    visit('coupons', { id: selected.id, orderNo: selected.order_no, filter: 'records' })
                  }
                >
                  关联优惠券
                </button>
              )}
              {can('referrals') && selected.quote.action === 'purchase' && (
                <button
                  onClick={() => visit('referrals', { orderNo: selected.order_no || selected.id })}
                >
                  返佣明细
                </button>
              )}
              {can('ledger') && (
                <button
                  onClick={() =>
                    visit('ledger', { id: selected.id, orderNo: selected.order_no, filter: 'order' })
                  }
                >
                  关联流水
                </button>
              )}
            </div>
          </div>
        </RecordDrawer>
      )}
    </div>
  )
}
