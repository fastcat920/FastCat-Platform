import { usePageState } from './page-state'
import { useHistorySearch } from './history-search'
import { scopeText, discountText } from './marketing'
import { timestamp } from './operators'
import { useState } from 'react'
import type {
  BatchReview,
  BatchReceipt,
  BatchApproval,
  CouponBatch,
  CouponTemplate,
  Reconciliation,
  RefundReview,
  CashStatement,
  CatalogItem,
} from './contracts'
import { useSpace } from './workspace'
import { Fault, key } from './api'
import { at, cents, Card, Empty, field, Line, Modal, money, now, useApp, useLoad, useTask } from './ui'
import './finance.css'

const tabs = ['账单核对', '退款复核']
export function Finance() {
  const { target } = useSpace()
  const [tab, choose] = usePageState(
    'tab',
    target.filter === 'review' || target.filter === 'receipt' || target.id ? 1 : 0,
  )
  return (
    <div className="stack">
      <div className="financeTabs" aria-label="财务操作">
        {tabs.map((title, i) => (
          <button key={title} aria-pressed={i === tab} onClick={() => choose(i)}>
            {title}
          </button>
        ))}
      </div>
      <div hidden={tab !== 0}>
        <Check />
      </div>
      {tab !== 0 && <Reviews />}
    </div>
  )
}

const reasons: Record<string, string> = {
  merchant_missing: '商户缺少',
  platform_missing: '平台缺少',
  order: '订单不一致',
  amount: '金额不一致',
}
function Check() {
  const { can, visit } = useSpace()
  const [page, move] = useState(0)
  const { api } = useApp()
  const { busy, submit } = useTask()
  const [importing, setImporting] = useState(false)
  const [raw, setRaw] = useState('')
  const single = !importing || !raw.trim()
  const [invalid, setInvalid] = useState('')
  const [report, show] = useState<Reconciliation>()
  const channels = useLoad<{ channel: string; name: string }[]>('/v1/admin/reconcile/channels')
  const [reason, filter] = useState('')
  const visible = report?.items.filter((x) => !reason || reason === x.reason) || []
  const day = new Date().toISOString().slice(0, 10)
  return (
    <>
      <Card title="渠道日账单" extra={<span className="pill">CNY · UTC</span>}>
        <form
          className="stack"
          onChange={() => show(undefined)}
          onSubmit={submit(async (f) => {
            const from = Date.parse(field(f, 'day') + 'T00:00:00Z') / 1000
            const rows = field(f, 'rows')
              .split(/\r?\n/)
              .map((v) => v.trim())
              .filter(Boolean)
            if (!Number.isSafeInteger(from)) throw new Fault('invalid_input')
            if (rows.length > 10000) return setInvalid('每次最多核对 10,000 条明细，请分批处理。')
            const entries: CashStatement['entries'] = []
            const references = new Set<string>()
            const id = /^[a-zA-Z0-9_-]{1,64}$/
            for (const [index, line] of rows.entries()) {
              const cells = line.split(',').map((v) => v.trim())
              const [kind, reference, order, total] = cells
              if (
                cells.length !== 4 ||
                !['payment', 'refund'].includes(kind) ||
                !id.test(reference) ||
                !id.test(order) ||
                !/^\d+$/.test(total) ||
                Number(total) < 1 ||
                Number(total) > 100_000_000
              )
                return setInvalid(
                  '第 ' + (index + 1) + ' 条明细格式有误，请检查类型、流水号、订单号和金额（整数分）。',
                )
              const key = kind + '/' + reference
              if (references.has(key))
                return setInvalid('第 ' + (index + 1) + ' 条明细的流水号与前面的同类记录重复。')
              references.add(key)
              entries.push({ kind, reference, order, amount: Number(total) })
            }
            const statement: CashStatement = {
              channel: field(f, 'channel'),
              from,
              until: from + 86400,
              currency: 'CNY',
              entries,
            }
            move(0)
            filter('')
            show(await api.request<Reconciliation>('/v1/admin/reconcile', { ...statement, full: true }))
          })}
        >
          {channels.message}
          <fieldset disabled={busy} className="financeForm">
            <label>
              核对渠道
              <select name="channel">
                <option value="">全部渠道</option>
                <option value="@manual">人工完成</option>
                <option value="@external">其他收款</option>
                {channels.data?.map((v) => (
                  <option key={v.channel} value={v.channel}>
                    {v.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              账单日期（UTC）
              <input name="day" type="date" defaultValue={day} required max={day} />
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={importing}
                onChange={(e) => {
                  setImporting(e.target.checked)
                  setInvalid('')
                }}
              />
              对比渠道明细
            </label>
            <div hidden={!importing}>
              <label>
                渠道明细（金额单位为分）
                <textarea
                  disabled={!importing}
                  value={raw}
                  onChange={(e) => {
                    setRaw(e.target.value)
                    setInvalid('')
                  }}
                  name="rows"
                  rows={4}
                  placeholder="payment,trade001,order001,1900"
                />
              </label>
              <p className="muted">
                每行填写 payment 或 refund、渠道流水号、平台订单号、金额，用英文逗号分隔。19 元填
                1900。跨日到账按 UTC 分日核对。
              </p>
              {invalid && <p role="alert">{invalid}</p>}
            </div>
            <button className="primary">{single ? '查看平台账单' : '核对账单'}</button>
          </fieldset>
        </form>
      </Card>
      {report && (
        <Card
          title={single ? '平台账单' : '核对结果'}
          extra={
            single ? (
              <span>未提供渠道明细，未核对</span>
            ) : (
              <span className="pill">{report.matched} 笔匹配</span>
            )
          }
        >
          <dl className="fleetStats">
            <div>
              <dt>平台收款</dt>
              <dd>{money(report.payments)}</dd>
            </div>
            <div>
              <dt>平台退款</dt>
              <dd>{money(report.refunds)}</dd>
            </div>
            <div>
              <dt>平台净收款</dt>
              <dd>{money(report.payments - report.refunds)}</dd>
            </div>
            <div>
              <dt>渠道净收款</dt>
              <dd>{single ? '—' : money(report.reported)}</dd>
            </div>
          </dl>
          {!single && <Line label="当日差异">{report.differences} 笔</Line>}
          <Line label="全库钱包异常">{report.ledger_errors} 项</Line>
          <Line label="全部待复核退款">{report.pending_reviews} 笔</Line>
          <Line label="其中人工完成">{money(report.manual)}</Line>
          {!single && (
            <select
              aria-label="差异类型"
              value={reason}
              onChange={(e) => {
                move(0)
                filter(e.target.value)
              }}
            >
              <option value="">全部差异</option>
              {Object.entries(reasons).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          )}
          {visible.slice(page * 50, (page + 1) * 50).map((v) => (
            <div className="booking" key={v.kind + v.reference}>
              <span>
                <strong>
                  {v.kind === 'payment' ? '收款' : '退款'} · {single ? '未核对' : reasons[v.reason]}
                </strong>
                <small>
                  渠道流水 {v.reference} · 订单 {v.order}
                </small>
              </span>
              <span>
                平台 {money(v.recorded)}
                {!single && <small>渠道 {money(v.reported)}</small>}
              </span>
              {can('orders') && v.reason !== 'platform_missing' && (
                <button onClick={() => visit('orders', { orderNo: v.order })}>原订单</button>
              )}
              {can('reconcile') && v.kind === 'refund' && v.reason !== 'platform_missing' && (
                <button onClick={() => visit('reconcile', { account: v.reference, filter: 'receipt' })}>
                  退款回执
                </button>
              )}
            </div>
          ))}
          {visible.length > 50 && (
            <div className="recordStep">
              <button disabled={!page} onClick={() => move(page - 1)}>
                上一页
              </button>
              <span>
                第 {page + 1} 页 · 共 {visible.length} 笔{single ? '记录' : '差异'}
              </span>
              <button disabled={(page + 1) * 50 >= visible.length} onClick={() => move(page + 1)}>
                下一页
              </button>
            </div>
          )}
          {report.differences > report.items.length && (
            <p role="alert">当前服务返回了部分记录，请更新后端再核对。</p>
          )}
        </Card>
      )}
    </>
  )
}

export function Coupons({
  email = '',
  template,
  close,
}: {
  email?: string
  template?: CouponTemplate
  close: () => void
}) {
  const { api, notify, reload } = useApp()
  const { busy, submit, run } = useTask()
  const { data: plans } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [scope, set] = useState('emails')
  const [draft, review] = useState<BatchApproval>()
  const [confirmed, confirm] = useState(false)
  const [batchId] = useState(key)
  const ok =
    draft &&
    draft.review.count > 0 &&
    (draft.review.requested === 0 || draft.review.count === draft.review.requested)
  return (
    <>
      <Modal
        drawer
        locked={busy}
        close={close}
        title={draft ? '发放前核对' : template ? '发放优惠券 · ' + template.offer.title : '直接发放'}
      >
        <form
          hidden={!!draft}
          key={batchId}
          onChange={() => {
            review(undefined)
            confirm(false)
          }}
          onSubmit={submit(async (f) => {
            const from = now()
            const b: CouponBatch = {
              key: batchId,
              scope,
              state: field(f, 'state'),
              plan: field(f, 'plan'),
              buyers: field(f, 'buyers'),
              emails:
                scope === 'emails'
                  ? field(f, 'emails')
                      .split(/[\s,，;；]+/)
                      .filter(Boolean)
                  : [],
              template_id: template?.id,
              revision: template?.revision,
              offer: template?.offer ?? {
                id: '',
                title: field(f, 'title'),
                from,
                until: from + Number(field(f, 'days')) * 86400,
                minimum: cents(field(f, 'minimum')),
                discount: { type: field(f, 'type'), value: cents(field(f, 'value')) },
                stackable: f.has('stack'),
                first_only: f.has('first'),
                plan: field(f, 'target'),
              },
            }
            const res = await api.request<BatchReview>('/v1/admin/campaigns/preview', b)
            confirm(false)
            review({ batch: b, review: res })
          })}
        >
          <fieldset className="financeForm" disabled={busy}>
            <label>
              发放范围
              <select value={scope} onChange={(e) => set(e.target.value)}>
                <option value="emails">指定邮箱</option>
                <option value="segment">筛选用户</option>
                <option value="all">全部可用账户</option>
              </select>
            </label>
            {scope === 'emails' && (
              <label>
                收件邮箱
                <textarea
                  defaultValue={email}
                  name="emails"
                  rows={3}
                  required
                  placeholder="一行一个，最多 500 个邮箱"
                />
              </label>
            )}
            {scope !== 'all' && (
              <div className="policyFields">
                <label>
                  当前套餐
                  <select name="plan">
                    <option value="">不限</option>
                    {plans?.map((p) => (
                      <option key={p.plan} value={p.plan}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  套餐状态
                  <select name="state">
                    <option value="">不限</option>
                    <option value="active">生效中</option>
                    <option value="expired">已过期</option>
                  </select>
                </label>
                <label>
                  购买记录
                  <select name="buyers">
                    <option value="">不限</option>
                    <option value="new">未购买</option>
                    <option value="repeat">已购买</option>
                  </select>
                </label>
              </div>
            )}
            {scope === 'all' && <strong>将覆盖全部未停用、未注销的账户。</strong>}
            {template ? (
              <small>
                使用模板「{template.offer.title}」，每人限领 {template.per_user} 张。
                {template.days
                  ? '领取后 ' + template.days + ' 天有效'
                  : at(template.offer.until) + ' 截止'}
              </small>
            ) : (
              <>
                <label>
                  券名
                  <input name="title" required maxLength={64} />
                </label>
                <div className="policyFields">
                  <label>
                    优惠类型
                    <select name="type">
                      <option value="percent">减免比例（%）</option>
                      <option value="amount">减免金额（元）</option>
                    </select>
                  </label>
                  <label>
                    减免数值
                    <input name="value" type="number" defaultValue="10" min=".01" step=".01" required />
                  </label>
                  <label>
                    有效天数
                    <input name="days" type="number" min="1" max="3650" defaultValue="30" required />
                  </label>
                  <label>
                    最低消费（元）
                    <input
                      name="minimum"
                      type="number"
                      min="0"
                      max="1000000"
                      step=".01"
                      defaultValue="0"
                      required
                    />
                  </label>
                  <label>
                    使用套餐
                    <select name="target">
                      <option value="">不限</option>
                      {plans?.map((p) => (
                        <option key={p.plan} value={p.plan}>
                          {p.name}
                        </option>
                      ))}
                    </select>
                  </label>
                </div>
                <div className="batchFlags">
                  <label>
                    <input type="checkbox" name="first" />
                    仅限首单
                  </label>
                  <label>
                    <input type="checkbox" name="stack" />
                    可叠加会员折扣
                  </label>
                </div>
              </>
            )}
            <button className="primary">预估人数</button>
          </fieldset>
        </form>
        {draft && (
          <div>
            <button disabled={busy} onClick={() => review(undefined)}>
              返回修改
            </button>
            <div className="stack">
              <Line label="优惠券">{draft.batch.offer.title}</Line>
              <Line label="优惠">
                {draft.batch.offer.discount.type === 'percent'
                  ? '减免 ' + draft.batch.offer.discount.value / 100 + '%'
                  : money(draft.batch.offer.discount.value)}
              </Line>
              <Line label="预估人数">{draft.review.count} 人</Line>
              {!!draft.review.requested && <Line label="去重邮箱">{draft.review.requested} 个</Line>}
              {ok ? (
                <>
                  <label className="batchConfirm">
                    <input
                      type="checkbox"
                      checked={confirmed}
                      onChange={(e) => confirm(e.target.checked)}
                    />
                    确认向以上范围发放
                  </label>
                  <button
                    className="primary"
                    disabled={!confirmed || busy}
                    onClick={() =>
                      run(async () => {
                        await api.request('/v1/admin/campaigns/issue', draft)
                        notify('已发放 ' + draft.review.count + ' 张优惠券')
                        review(undefined)
                        close()
                        reload()
                      })
                    }
                  >
                    确认发放
                  </button>
                </>
              ) : (
                <p role="alert">无匹配账户或有未匹配邮箱。请返回核对，整批尚未发放。</p>
              )}
            </div>
          </div>
        )}
      </Modal>
    </>
  )
}

function Reviews() {
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const { target, visit, can } = useSpace()
  const [item, open] = useState<RefundReview>()
  const states: Record<string, string> = {
    review: '待复核',
    debited: '已冲减余额',
    preserved: '保留权益',
    absorbed: '已记损失',
  }
  const {
    data: rows,
    message,
    filter,
    pages,
    filtered,
  } = useHistorySearch<RefundReview & { record_no: number }>(
    '/v1/admin/refunds/search',
    {
      reference: ['退款流水', 'text'],
      order_no: ['原订单号', 'text'],
      record_no: ['订单ID', 'number'],
      state: ['退款状态', states],
      amount: ['退款金额（元）', 'number'],
      created: ['退款时间', 'date'],
    },
    [
      ...(target.filter === 'receipt' && target.account
        ? [{ field: 'reference', op: '=', value: target.account }]
        : []),
      ...(target.filter === 'review' ? [{ field: 'state', op: '=', value: 'review' }] : []),
      ...(target.filter === 'record_no' && target.id
        ? [{ field: 'record_no', op: '=', value: target.id }]
        : []),
    ],
    target.id && target.filter !== 'record_no' ? [{ field: 'id', op: '=', value: target.id }] : [],
  )
  return (
    <Card title="退款复核">
      {filter}
      <small>待复核优先。只登记渠道退款回执，不向支付渠道发起退款。</small>
      {message ??
        (rows?.length ? (
          rows.map((r) => (
            <div className="booking" key={r.reference}>
              <span>
                {r.action === 'deposit' ? '钱包充值' : r.action === 'reset' ? '流量重置' : '套餐'} ·{' '}
                {money(r.amount)}
                <small>
                  退款 {r.reference} · 订单 ID {r.record_no} · 订单号 {r.order_no || r.order}
                </small>
                <small>
                  {at(r.created)} · 累计退款 {money(r.total)}
                </small>
                {r.review_note && <small>复核意见 · {r.review_note}</small>}
              </span>
              {can('orders') && <button onClick={() => visit('orders', { id: r.order })}>原订单</button>}
              {can('ledger') && (
                <button
                  onClick={() => visit('ledger', { id: r.order, orderNo: r.order_no, filter: 'order' })}
                >
                  关联流水
                </button>
              )}
              {r.state === 'review' && api.staff?.role === 'manager' ? (
                <button onClick={() => open(r)}>复核</button>
              ) : (
                <span>{states[r.state]}</span>
              )}
            </div>
          ))
        ) : (
          <Empty>{filtered ? '没有符合条件的退款回执' : '未收到退款回执'}</Empty>
        ))}
      {pages}
      {item && (
        <Modal title="处理已到账退款" locked={busy} close={() => open(undefined)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/admin/refunds/' + item.reference, {
                reason: field(f, 'reason'),
                disposition: field(f, 'outcome'),
              })
              notify('已记录复核结果')
              reload()
              open(undefined)
            })}
          >
            <Line label="原订单号">{item.order_no || item.order}</Line>
            <Line label="已退金额">{money(item.amount)}</Line>
            {item.applied_to && (
              <p role="alert">
                原套餐已用于变更订单 {item.applied_to}，请先核查已折抵金额和钱包返还记录，避免重复补偿。
              </p>
            )}
            <p className="muted">
              这里只处理渠道已确认的退款，操作将写入审计记录。请先核对订单、权益和关联佣金。
            </p>
            <label>
              处理结果
              <select required name="outcome" defaultValue="">
                <option value="" disabled>
                  请选择
                </option>
                {item.action === 'deposit' ? (
                  <>
                    <option value="debited">从余额冲减</option>
                    <option value="absorbed">确认损失，不扣款</option>
                  </>
                ) : (
                  <option value="preserved">确认保留现有权益与佣金</option>
                )}
              </select>
            </label>
            <label>
              复核意见
              <input name="reason" maxLength={100} required />
            </label>
            <button className="primary" disabled={busy}>
              确认复核
            </button>
          </form>
        </Modal>
      )}
    </Card>
  )
}

export function BatchHistory() {
  const { data: plans } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const history = useHistorySearch<BatchReceipt>('/v1/admin/campaigns/search', {
    title: ['券名', 'text'],
    key: ['批次号', 'text'],
    author: ['发放人', 'text'],
    scope: ['发放范围', { emails: '指定邮箱', segment: '筛选用户', all: '全部用户' }],
    created: ['发放时间', 'date'],
    count: ['发放张数', 'number'],
    redeemed: ['核销张数', 'number'],
  })
  const batches = history.data
  return (
    <Card title="发放批次">
      {history.filter}
      {history.message ??
        (batches?.length ? (
          batches.map((v) => (
            <div className="booking" key={v.key}>
              <span>
                {v.title}
                <small>
                  {timestamp(v.created)} · {v.author || '历史记录'} ·{' '}
                  {(
                    { emails: '指定邮箱', segment: '筛选用户', all: '全部用户' } as Record<
                      string,
                      string
                    >
                  )[v.scope] || v.scope}{' '}
                  · {v.key}
                  {v.offer && (
                    <>
                      <br />
                      {discountText(v.offer.discount)} ·{' '}
                      {scopeText(
                        {
                          ...v.offer,
                          plans: v.offer.plan ? [v.offer.plan] : v.offer.plans,
                          kinds: v.offer.first_only ? ['first'] : v.offer.kinds,
                        },
                        plans,
                      )}{' '}
                      · {at(v.offer.until)} 到期
                    </>
                  )}
                </small>
              </span>
              <span>
                发放 {v.count} 张<small>核销 {v.redeemed} 张</small>
              </span>
            </div>
          ))
        ) : (
          <Empty>{history.filtered ? '暂无符合条件的批次' : '暂无发放记录'}</Empty>
        ))}
      {history.pages}
    </Card>
  )
}
