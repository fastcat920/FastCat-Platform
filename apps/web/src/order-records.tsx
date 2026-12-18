import { useState, useEffect } from 'react'
import { Card, Empty, Line, Modal, label, cycle, money, useApp } from './ui'
import { describe } from './api'
import { Breakdown } from './commerce'
import type { Order } from './contracts'
import './order-records.css'

type RecordItem = Order & { email: string; plan_name: string; reference: string; merchant: string }
type Page = { items: RecordItem[]; more: boolean }
const when = (n: number) => new Date(n * 1000).toLocaleString('zh-CN', { hour12: false })
function stamp(value: string, next = false) {
  if (!value) return 0
  const date = new Date(value + 'T00:00:00')
  if (next) date.setDate(date.getDate() + 1)
  return date.getTime() / 1000
}
function title(o: RecordItem) {
  const q = o.quote
  return q.action === 'deposit'
    ? '钱包充值'
    : (o.plan_name || q.plan) + ' · ' + (q.action === 'reset' ? '重置流量' : cycle(q.months))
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
  const [filter, set] = useState({})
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
      <Card title="查询订单">
        <form
          className="stack"
          onReset={() => {
            set({})
            move([])
          }}
          onSubmit={(e) => {
            e.preventDefault()
            const f = new FormData(e.currentTarget)
            const read = (key: string) => String(f.get(key) || '').trim()
            const from = stamp(read('start')),
              until = stamp(read('end'), true)
            if (until && until <= from) {
              notify('结束日期不能早于开始日期', true)
              return
            }
            set({ search: read('search'), action: read('action'), state: read('state'), from, until })
            move([])
          }}
        >
          <input
            type="search"
            aria-label="订单搜索"
            name="search"
            maxLength={320}
            placeholder="用户邮箱、订单号、易支付商户单号或支付流水号"
          />
          <div className="orderFilters">
            <label>
              订单类型
              <select name="action">
                <option value="">全部类型</option>
                <option value="purchase">购买与续费</option>
                <option value="reset">重置流量</option>
                <option value="deposit">钱包充值</option>
              </select>
            </label>
            <label>
              订单状态
              <select name="state">
                <option value="">全部状态</option>
                <option value="pending">待支付</option>
                <option value="paid">已完成（含退款）</option>
                <option value="cancelled">已取消</option>
                <option value="expired">已失效</option>
                <option value="refunded">有退款</option>
              </select>
            </label>
            <label>
              下单日期从
              <input type="date" name="start" />
            </label>
            <label>
              至<input type="date" name="end" />
            </label>
          </div>
          <div className="actions">
            <button className="primary">查询</button>
            <button type="reset">重置</button>
          </div>
        </form>
      </Card>
      <Card title="订单列表" extra={<button onClick={() => move([])}>刷新</button>}>
        {error ? (
          <p role="alert">{error}</p>
        ) : !result ? (
          <p>正在加载…</p>
        ) : !result.items.length ? (
          <Empty>{Object.keys(filter).length ? '没有符合条件的订单' : '暂无订单记录'}</Empty>
        ) : (
          <>
            {result.items.map((o) => (
              <article key={o.id} className="adminOrder">
                <div>
                  <strong>{title(o)}</strong>
                  <div>{o.email}</div>
                  <small className="caption">{when(o.created)}</small>
                </div>
                <div>
                  <small className="caption">订单号</small>
                  <div className="code">{o.id}</div>
                </div>
                <div>
                  <strong>{money(o.quote.final)}</strong>
                  <div className={o.state === 'paid' && !o.refunded ? 'success' : 'caption'}>
                    {state(o)}
                  </div>
                </div>
                <button aria-haspopup="dialog" onClick={() => choose(o)}>
                  操作
                </button>
              </article>
            ))}
            <div className="actions">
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
          title={!action ? '订单操作' : completing ? '确认完成订单？' : '确认取消订单？'}
          locked={busy}
          close={closeAction}
        >
          <div className="stack" style={{ overflowWrap: 'anywhere' }}>
            <strong>
              {title(target)} · {state(target)}
            </strong>
            <div>{target.email}</div>
            <div className="code">{target.id}</div>
            <Line label="应收金额">{money(target.quote.payable)}</Line>
            {!action ? (
              <>
                <button
                  onClick={() => {
                    select(target)
                    closeAction()
                  }}
                >
                  详情
                </button>
                <button
                  disabled={target.state !== 'pending' || target.expires * 1000 <= Date.now()}
                  onClick={() => ask('cancel')}
                >
                  取消
                </button>
                <button
                  className="primary"
                  disabled={target.state !== 'pending' || target.expires * 1000 <= Date.now()}
                  onClick={() => ask('complete')}
                >
                  完成
                </button>
              </>
            ) : (
              <>
                <p>
                  {completing
                    ? '请先核实款项已到账。确认后将立即发放订单权益，不会向支付平台发起扣款。'
                    : '请确认用户尚未付款。取消后将释放占用的余额和优惠券，订单无法继续支付。'}
                </p>
                <button disabled={busy} onClick={() => ask('')}>
                  返回
                </button>
                <button className="primary" disabled={busy} onClick={confirmAction}>
                  {busy ? '处理中…' : completing ? '确认完成' : '确认取消订单'}
                </button>
              </>
            )}
          </div>
        </Modal>
      )}
      {selected && (
        <Modal title="订单详情" close={() => select(undefined)}>
          <div className="stack" style={{ overflowWrap: 'anywhere' }}>
            <strong>
              {title(selected)} · {state(selected)}
            </strong>
            <div>{selected.email}</div>
            <div className="code">{selected.id}</div>
            <button
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(selected.id)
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
            {selected.reference && (
              <div>
                支付流水号<div className="code">{selected.reference}</div>
              </div>
            )}
            <Breakdown quote={selected.quote} />
            {!!selected.refunded && <Line label="已退款">{money(selected.refunded)}</Line>}
          </div>
        </Modal>
      )}
    </div>
  )
}
