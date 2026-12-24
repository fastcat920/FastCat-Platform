import { scopeText, discountText } from './marketing'
import { ListFilter } from './list-tools'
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
  const [tab, choose] = useState(target.filter === 'review' ? 1 : 0)
  return (
    <div className="stack">
      <div className="financeTabs" aria-label="财务操作">
        {tabs.map((title, i) => (
          <button key={title} aria-pressed={i === tab} onClick={() => choose(i)}>
            {title}
          </button>
        ))}
      </div>
      {tab === 0 ? <Check /> : <Reviews />}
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
  const { api } = useApp()
  const { busy, submit } = useTask()
  const [report, show] = useState<Reconciliation>()
  const channels = useLoad<{ channel: string; name: string }[]>('/v1/admin/reconcile/channels')
  const [reason, filter] = useState('')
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
            if (!Number.isSafeInteger(from) || rows.length > 10000) throw new Fault('invalid_input')
            const entries = rows.map((line) => {
              const cells = line.split(',').map((v) => v.trim())
              if (cells.length !== 4 || !/^[1-9]\d{0,8}$/.test(cells[3]))
                throw new Fault('invalid_input')
              const [kind, reference, order, total] = cells
              return { kind, reference, order, amount: Number(total) }
            })
            const statement: CashStatement = {
              channel: field(f, 'channel'),
              from,
              until: from + 86400,
              currency: 'CNY',
              entries,
            }
            show(await api.request<Reconciliation>('/v1/admin/reconcile', statement))
          })}
        >
          {channels.message}
          <fieldset disabled={busy} className="financeForm" onChange={() => show(undefined)}>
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
              账单日期
              <input name="day" type="date" defaultValue={day} required max={day} />
            </label>
            <label>
              渠道明细
              <textarea name="rows" rows={4} placeholder="payment,trade001,order001,1900" />
            </label>
            <p className="muted">
              每行依次填写 payment 或
              refund、渠道流水号、平台订单号、金额（分），用英文逗号分隔。留空可查看平台单边记录。按平台记账时间核对，跨日到账需分别检查。
            </p>
            <button className="primary">核对账单</button>
          </fieldset>
        </form>
      </Card>
      {report && (
        <Card title="核对结果" extra={<span className="pill">{report.matched} 笔匹配</span>}>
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
              <dd>{money(report.reported)}</dd>
            </div>
          </dl>
          <Line label="当日差异">{report.differences} 笔</Line>
          <Line label="全库钱包异常">{report.ledger_errors} 项</Line>
          <Line label="全部待复核退款">{report.pending_reviews} 笔</Line>
          <Line label="其中人工完成">{money(report.manual)}</Line>
          <select aria-label="差异类型" value={reason} onChange={(e) => filter(e.target.value)}>
            <option value="">全部差异</option>
            {Object.entries(reasons).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          {report.items
            .filter((v) => !reason || reason === v.reason)
            .map((v) => (
              <div className="booking" key={v.kind + v.reference}>
                <span>
                  <strong>
                    {v.kind === 'payment' ? '收款' : '退款'} · {reasons[v.reason]}
                  </strong>
                  <small>
                    渠道流水 {v.reference} · 订单 {v.order}
                  </small>
                </span>
                <span>
                  平台 {money(v.recorded)}
                  <small>渠道 {money(v.reported)}</small>
                </span>
              </div>
            ))}
          {report.differences > report.items.length && <p>仅列出前 200 笔差异。</p>}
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
        title={draft ? '发放前核对' : template ? '发放优惠券 · ' + template.offer.title : '快速发放'}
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
  const { data, message } = useLoad<RefundReview[]>('/v1/admin/refunds')
  const [item, open] = useState<RefundReview>()
  const [status, limit] = useState(''),
    [text, find] = useState('')
  const rows = data?.filter(
    (r) =>
      (!status || status === r.state) &&
      [r.reference, r.order_no, r.order].join(' ').toLowerCase().includes(text.trim().toLowerCase()),
  )
  const states: Record<string, string> = {
    review: '待复核',
    debited: '已冲减余额',
    preserved: '保留权益',
    absorbed: '已记损失',
  }
  return (
    <Card title="退款复核">
      <ListFilter>
        <div className="finder">
          <input
            type="search"
            aria-label="搜索退款"
            placeholder="退款流水或原订单号"
            onChange={(e) => find(e.target.value)}
          />
          <select aria-label="退款状态" onChange={(e) => limit(e.target.value)}>
            <option value="">全部状态</option>
            {Object.entries(states).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </div>
      </ListFilter>
      <small>显示最近 200 条，待复核优先。只登记渠道退款回执，不向支付渠道发起退款。</small>
      {message ??
        (rows?.length ? (
          rows.map((r) => (
            <div className="booking" key={r.reference}>
              <span>
                {r.action === 'deposit' ? '钱包充值' : r.action === 'reset' ? '流量重置' : '套餐'} ·{' '}
                {money(r.amount)}
                <small>
                  退款 {r.reference} · 订单 {r.order_no || r.order}
                </small>
                <small>
                  {at(r.created)} · 累计退款 {money(r.total)}
                </small>
                {r.review_note && <small>复核意见 · {r.review_note}</small>}
              </span>
              {r.state === 'review' && api.staff?.role === 'manager' ? (
                <button onClick={() => open(r)}>复核</button>
              ) : (
                <span>{states[r.state]}</span>
              )}
            </div>
          ))
        ) : (
          <Empty>未收到退款回执</Empty>
        ))}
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
  const history = useLoad<BatchReceipt[]>('/v1/admin/campaigns')

  const [keyword, find] = useState(''),
    [range, limit] = useState('')
  const batches = history.data?.filter(
    (b) =>
      (!range || b.scope === range) &&
      [b.key, b.title, b.author].some((v) => v?.toLowerCase().includes(keyword.toLowerCase().trim())),
  )
  return (
    <Card title="最近批次">
      <ListFilter>
        <div className="finder">
          <input
            aria-label="批次搜索"
            type="search"
            placeholder="批号、券名或发放人"
            onChange={(e) => find(e.target.value)}
          />
          <select aria-label="按发放范围筛选" onChange={(e) => limit(e.target.value)}>
            <option value="">全部范围</option>
            <option value="emails">指定邮箱</option>
            <option value="segment">筛选用户</option>
            <option value="all">全部用户</option>
          </select>
        </div>
      </ListFilter>
      {history.message ??
        (batches?.length ? (
          batches.map((v) => (
            <div className="booking" key={v.key}>
              <span>
                {v.title}
                <small>
                  {at(v.created)} · {v.author || '历史记录'} ·{' '}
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
          <Empty>暂无发放记录</Empty>
        ))}
    </Card>
  )
}
