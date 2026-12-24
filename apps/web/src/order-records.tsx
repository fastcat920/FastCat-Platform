import { FieldFilter, type Fields, encodeConditions, dateConditions, yesNo } from './field-filter'
import { AssignOrder, csv } from './admin-actions'

import { RecordDrawer, useSpace } from './workspace'
import { AdminTable } from './admin-table'
import { useState, useEffect } from 'react'
import { Card, Empty, Line, Modal, label, cycle, money, useApp } from './ui'
import { describe } from './api'
import { Breakdown, orderKind, orderKinds } from './commerce'
import type { Order } from './contracts'
import './order-records.css'

type RecordItem = Order & {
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
export function OrderRecords() {
  const { api, revision, notify } = useApp()
  const { target: jump, can, visit } = useSpace()
  const fields: Fields = {
    number: ['订单号', 'text'],
    promotion: ['活动ID', 'number'],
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
    amount: ['应付（元）', 'number'],
    payable: ['实付（元）', 'number'],
    commission: ['佣金（元）', 'number'],
    created: ['创建时间', 'date'],
    paid: ['支付时间', 'date'],
    merchant: ['易支付商户单号', 'text'],
    reference: ['支付流水号', 'text'],
    id: ['内部订单ID', 'text'],
  }
  const [filter, set] = useState({
    search: jump.email || jump.id || '',
    conditions: jump.promotion
      ? [{ field: 'promotion', op: '=', value: String(jump.promotion) }]
      : undefined,
    state: jump.filter || '',
    from: jump.from,
    until: jump.until,
    completed: !!jump.from,
  } as Record<string, unknown>)
  const [pages, move] = useState<{ before: number; beforeID: string }[]>([])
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
  const [selected, select] = useState<RecordItem>()
  useEffect(() => {
    let live = true
    show(undefined)
    fail('')
    api
      .request<Page>('/v1/admin/orders/search', { ...filter, ...pages[pages.length - 1] })
      .then((v) => {
        if (live) show(v)
      })
      .catch((e) => {
        if (live) fail(describe(e))
      })
    return () => {
      live = false
    }
  }, [api, revision, filter, pages])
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
                  ['订单号', '邮箱', '商品', '状态', '应付分', '创建时间'],
                  ...(result?.items || []).map((o) => [
                    o.order_no || o.id,
                    o.email,
                    title(o),
                    state(o),
                    o.quote.payable,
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
        {result && (
          <div className="resultTotals">
            <span>
              共 <strong>{result.total}</strong> 笔
            </span>
            <span>
              已完成订单实付 <strong>{money(result.paid)}</strong>
            </span>
          </div>
        )}
        <FieldFilter
          fields={fields}
          initial={[
            ...(jump.promotion ? [{ field: 'promotion', op: '=', value: String(jump.promotion) }] : []),
            ...(jump.email ? [{ field: 'email', op: 'contains', value: jump.email }] : []),
            ...(jump.id ? [{ field: 'id', op: '=', value: jump.id }] : []),
            ...(jump.filter
              ? [
                  jump.filter === 'refunded'
                    ? { field: 'refunded', op: '=', value: 'true' }
                    : { field: 'state', op: '=', value: jump.filter },
                ]
              : []),
            ...dateConditions(jump.from ? 'paid' : 'created', jump.from, jump.until),
          ]}
          apply={(rows) => {
            set({ conditions: encodeConditions(fields, rows) })
            move([])
          }}
        />

        {error ? (
          <p role="alert">{error}</p>
        ) : !result ? (
          <p>正在加载…</p>
        ) : !result.items.length ? (
          <Empty>{Object.keys(filter).length ? '没有符合条件的订单' : '暂无订单记录'}</Empty>
        ) : (
          <>
            <AdminTable
              label="订单记录"
              items={result.items}
              rowKey={(o) => o.id}
              columns={[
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
                ['应付', (o) => money(o.quote.final)],
                [
                  '实付',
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
                  (o) => (
                    <>
                      <button onClick={() => select(o)}>详情</button>
                      <button
                        disabled={o.state !== 'pending' || o.expires * 1000 <= Date.now()}
                        onClick={() => {
                          choose(o)
                          ask('cancel')
                        }}
                      >
                        取消
                      </button>
                      <button
                        disabled={o.state !== 'pending' || o.expires * 1000 <= Date.now()}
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
            <strong>
              {title(selected)} · {state(selected)}
            </strong>
            <div className="actions">
              {selected.email}
              {can('members') && (
                <button onClick={() => visit('members', { email: selected.email })}>查看用户</button>
              )}
              {can('ledger') && (
                <button onClick={() => visit('ledger', { id: selected.order_no || selected.id })}>
                  关联流水
                </button>
              )}
            </div>
            <div className="code">{selected.order_no || selected.id}</div>
            <button
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(selected.order_no || selected.id)
                  notify('已复制订单号')
                } catch {
                  notify('请手动复制订单号', true)
                }
              }}
            >
              复制订单号
            </button>
            <Line label="创建时间">{when(selected.created)}</Line>
            {selected.paid ? (
              <Line label="支付时间">{when(selected.paid)}</Line>
            ) : (
              <Line label="支付截止">{when(selected.expires)}</Line>
            )}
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
            <Breakdown quote={selected.quote} order={selected} />
            {!!selected.refunded && <Line label="已退款">{money(selected.refunded)}</Line>}
          </div>
        </RecordDrawer>
      )}
    </div>
  )
}
