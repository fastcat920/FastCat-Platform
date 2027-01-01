import { EditorBar } from './ui'
import { CopyValue } from './detail'
import { ClientFeatures } from './client-features'
import { timestamp } from './operators'
import { useState, type ReactNode } from 'react'
import { Settings2 } from 'lucide-react'
import { AdminTable } from './admin-table'
import { FieldFilter, encodeConditions, yesNo, type Fields, type Condition } from './field-filter'
import { BonusFields, readBonus, bonusText, orderTypes } from './marketing'
import { Card, Empty, Line, Modal, money, cents, field, useTask, useLoad, useApp, useQuery } from './ui'
import { usePageState } from './page-state'
import { useSpace } from './workspace'
import type {
  ReferralPolicy,
  ReferralOverview,
  Promoter,
  CouponTemplateRow,
  RewardRecord,
  InvitationLink,
} from './contracts'

const status = { pending: '待结算', settled: '已结算', adjusted: '已调整', cancelled: '已撤销' }
const tabs = { promoters: '推广员', 'invitation-links': '邀请关系', 'referral-rewards': '奖励明细' }
type View = keyof typeof tabs
type Dialog = { kind: 'enable' | 'disable' | 'rotate' | 'rate'; member: Promoter }
const actionLabels = {
  enable: '启用邀请',
  disable: '停用邀请',
  rotate: '重置邀请码',
  rate: '会员与邀请',
}
const filters: Record<View, Fields> = {
  promoters: {
    email: ['推广员邮箱', 'text'],
    id: ['用户 ID', 'number'],
    code: ['邀请码', 'text'],
    disabled: ['已停用', yesNo],
    custom: ['独立规则', yesNo],
    invited: ['邀请人数', 'number'],
    commission: ['可用佣金（元）', 'number'],
    debt: ['待抵扣（元）', 'number'],
  },
  'invitation-links': {
    email: ['邀请人邮箱', 'text'],
    invited: ['被邀请人邮箱', 'text'],
    valid: ['有效邀请', yesNo],
    created: ['邀请日期', 'date'],
  },
  'referral-rewards': {
    email: ['邀请人邮箱', 'text'],
    invited: ['被邀请人邮箱', 'text'],
    order: ['订单号', 'text'],
    kind: ['订单类型', { first: '首购', new: '新购', renew: '续费', change: '变更' }],
    state: ['状态', status],
    net: ['奖励金额（元）', 'number'],
    base: ['计佣基数（元）', 'number'],
    created: ['成交日期', 'date'],
    due: ['结算日期', 'date'],
  },
}
const kindName = (k: string) => orderTypes[k as keyof typeof orderTypes] || '历史订单'
const modeText = (all: boolean, kinds?: string[]) =>
  kinds?.length ? kinds.map(kindName).join('、') : all ? '全部购买' : '首次付费'
export function ReferralCenter({ email = '' }: { email?: string }) {
  const { data: summary, message } = useLoad<ReferralOverview>('/v1/admin/referral-overview')
  const policy = useLoad<ReferralPolicy>('/v1/admin/referral-policy')
  const { target: jump, can, visit } = useSpace()
  const [target, pick] = usePageState<{ view: View; email: string; order?: string }>('referralTarget', {
    view: jump.orderNo ? 'referral-rewards' : 'promoters',
    email,
    order: jump.orderNo,
  })
  const [settings, show] = useState<ReferralPolicy>()
  const [dialog, edit] = useState<Dialog>()
  const [reward, inspect] = useState<RewardRecord>()
  const view = target.view
  const go = (view: View, email = '') => pick({ view, email })
  const columns: [string, (x: Promoter) => ReactNode][] = [
    ['推广员', (x) => <strong>{x.email}</strong>],
    ['邀请码', (x) => (x.disabled ? <span className="muted">已停用</span> : x.code)],
    [
      '返佣比例',
      (x) => (
        <>
          {x.bp / 100}%
          <small>
            {x.custom ? '个人' : '默认'} ·{' '}
            {modeText(x.all_orders, x.custom ? undefined : policy.data?.options?.kinds)}
          </small>
        </>
      ),
    ],
    [
      '有效 / 邀请',
      (x) => (
        <button className="marketLink" onClick={() => go('invitation-links', x.email)}>
          {x.valid} / {x.invited}
        </button>
      ),
    ],
    ['待结算', (x) => money(x.pending)],
    [
      '累计结算',
      (x) => (
        <button className="marketLink" onClick={() => go('referral-rewards', x.email)}>
          {money(x.earned)}
        </button>
      ),
    ],
    [
      '可用佣金',
      (x) => (
        <>
          {money(x.commission)}
          {x.debt > 0 && <small className="danger">待抵扣 {money(x.debt)}</small>}
        </>
      ),
    ],
    [
      '操作',
      (x) => (
        <>
          <button onClick={() => edit({ kind: 'rate', member: x })}>会员与邀请</button>
          <button onClick={() => go('invitation-links', x.email)}>查看邀请</button>
          <button onClick={() => go('referral-rewards', x.email)}>查看奖励</button>
          <button onClick={() => edit({ kind: 'rotate', member: x })}>重置邀请码</button>
          <button onClick={() => edit({ kind: x.disabled ? 'enable' : 'disable', member: x })}>
            {x.disabled ? '启用邀请' : '停用邀请'}
          </button>
        </>
      ),
    ],
  ]
  const initial: Condition[] = target.order
    ? [{ field: 'order', op: '=', value: target.order }]
    : target.email
      ? [{ field: 'email', op: '=', value: target.email }]
      : []
  const tools = (
    <>
      <ClientFeatures marketing />
      {policy.data && (
        <button className="primary" onClick={() => show(policy.data)}>
          <Settings2 size={16} />
          设置返佣规则
        </button>
      )}
    </>
  )
  const overview = (
    <>
      {message}
      {policy.message}
      {summary && (
        <div className="marketSummary">
          {policy.data && (
            <span>
              默认 {modeText(policy.data.all_orders, policy.data.options?.kinds)} {policy.data.bp / 100}%
              ·{' '}
              {policy.data.options?.delay_days
                ? policy.data.options.delay_days + ' 天后结算'
                : '即时结算'}
            </span>
          )}
          <span>
            待结算<strong>{money(summary.pending)}</strong>
          </span>
          <span>
            有效 / 总邀请
            <strong>
              {summary.valid} / {summary.linked}
            </strong>
          </span>
          <span>
            累计已结算<strong>{money(summary.earned)}</strong>
          </span>
          {summary.debt > 0 && (
            <span>
              退款待抵扣<strong>{money(summary.debt)}</strong>
            </span>
          )}
        </div>
      )}
    </>
  )
  const props = {
    view,
    initial,
    tools,
    overview: (
      <>
        <small>全站概览</small>
        {overview}
        <div className="networkTabs" aria-label="邀请记录分类">
          {(Object.keys(tabs) as View[]).map((v) => (
            <button key={v} aria-pressed={v === view} onClick={() => go(v, target.email)}>
              {tabs[v]}
            </button>
          ))}
        </div>
      </>
    ),
  }
  const key = view + ':' + target.email + ':' + (target.order || '')
  return (
    <>
      {view === 'promoters' ? (
        <RemoteTable<Promoter> key={key} {...props} columns={columns} rowKey={(v) => String(v.id)} />
      ) : view === 'invitation-links' ? (
        <RemoteTable<InvitationLink>
          key={key}
          {...props}
          columns={[
            [
              '邀请人',
              (x) => (
                <button className="marketLink" onClick={() => go('promoters', x.email)}>
                  {x.email}
                </button>
              ),
            ],
            ['被邀请人', (x) => x.invited || '已注销'],
            ['邀请时间', (x) => (x.created ? timestamp(x.created) : '历史记录')],
            ['状态', (x) => (x.valid ? '有效邀请' : '未有效付费')],
            ['已结算', (x) => money(x.earned)],
          ]}
          rowKey={(v, i) => v.email + v.invited + i}
        />
      ) : (
        <RemoteTable<RewardRecord>
          key={key}
          {...props}
          columns={[
            [
              '订单号',
              (x) => (
                <button className="marketLink" onClick={() => inspect(x)}>
                  {x.order}
                </button>
              ),
            ],
            [
              '邀请人',
              (x) => (
                <button className="marketLink" onClick={() => go('promoters', x.email)}>
                  {x.email}
                </button>
              ),
            ],
            ['被邀请人', (x) => x.invited || '已注销'],
            ['类型', (x) => kindName(x.kind)],
            ['计佣基数', (x) => money(x.base)],
            [
              '奖励',
              (x) => (
                <>
                  {money(x.net)}
                  <small>{x.state !== 'cancelled' && bonusText(x.bonus)}</small>
                </>
              ),
            ],
            ['状态', (x) => status[x.state as keyof typeof status]],
            [
              '结算时间',
              (x) =>
                x.state === 'cancelled' && !x.settled
                  ? '—'
                  : (x.settled ? '' : '预计 ') + timestamp(x.settled || x.due),
            ],
          ]}
          rowKey={(v) => v.order}
        />
      )}
      {settings && <PolicyEditor value={settings} close={() => show(undefined)} />}
      {dialog && <PromoterEditor dialog={dialog} close={() => edit(undefined)} />}
      {reward && (
        <Modal title="奖励明细" drawer close={() => inspect(undefined)}>
          <div className="stack">
            <Line label="订单号">
              <CopyValue label="订单号" value={reward.order} />
            </Line>
            <Line label="邀请人">{reward.email}</Line>
            <Line label="被邀请人">{reward.invited || '已注销'}</Line>
            <Line label="成交时间">{timestamp(reward.created)}</Line>
            <Line label="计佣基数 / 返佣比例">
              {money(reward.base)} / {reward.bp / 100}%
            </Line>
            <Line label="成交规则">
              按下单记录计算，结算等待 {Math.max(0, Math.round((reward.due - reward.created) / 86400))}{' '}
              天
            </Line>
            <Line label="原始奖励">{money(reward.original)}</Line>
            <Line label="退款扣减">{money(reward.original - reward.net)}</Line>
            <Line label="实际奖励">
              {money(reward.net)} · {status[reward.state as keyof typeof status]}
            </Line>
            {bonusText(reward.bonus) && <Line label="原定加赠">{bonusText(reward.bonus)}</Line>}
            <small>佣金入账后合并结算。提现记录仅按邀请人查询，无法逐笔对应奖励。</small>
            {can('withdrawals') && (
              <button onClick={() => visit('withdrawals', { email: reward.email })}>
                邀请人提现记录
              </button>
            )}
            {can('orders') && (
              <button onClick={() => visit('orders', { orderNo: reward.order })}>查看订单</button>
            )}
          </div>
        </Modal>
      )}
    </>
  )
}

function RemoteTable<T>({
  view,
  initial,
  tools,
  overview,
  columns,
  rowKey,
}: {
  view: View
  initial: Condition[]
  tools: ReactNode
  overview: ReactNode
  columns: [string, (x: T) => ReactNode][]
  rowKey: (v: T, i: number) => string
}) {
  const context = view + JSON.stringify(initial)
  const [conditions, change] = usePageState(context + 'filters', initial),
    [offset, move] = usePageState(context + 'offset', 0)
  const fields = filters[view]
  const { data, message } = useQuery<T[]>('/v1/admin/' + view, {
    conditions: encodeConditions(fields, conditions),
    offset,
  })
  const rows = data?.slice(0, 50) || []
  return (
    <Card title="邀请返佣" extra={<div className="actions marketTools">{tools}</div>}>
      {overview}
      <FieldFilter
        result={rows && '本页 ' + rows.length + ' 条'}
        fields={fields}
        initial={conditions}
        apply={(next) => {
          change(next)
          move(0)
        }}
      />
      <strong>
        {tabs[view]} · {conditions.length ? '当前筛选' : '全站'}
      </strong>
      {message}
      {rows.length ? (
        <AdminTable
          label={tabs[view]}
          secondary={view === 'promoters' ? ['邀请码', '累计结算', '有效 / 邀请'] : []}
          columns={columns}
          items={rows}
          rowKey={(x) => rowKey(x, rows.indexOf(x))}
        />
      ) : (
        data && (
          <Empty>{conditions.length ? '没有符合筛选条件的记录' : '暂无' + tabs[view] + '记录'}</Empty>
        )
      )}
      {(offset > 0 || (data?.length || 0) > 50) && (
        <div className="recordStep">
          <button disabled={!offset} onClick={() => move(offset - 50)}>
            上一页
          </button>
          第 {offset / 50 + 1} 页
          <button disabled={(data?.length || 0) <= 50} onClick={() => move(offset + 50)}>
            下一页
          </button>
        </div>
      )}
    </Card>
  )
}

function PolicyEditor({ value: v, close }: { value: ReferralPolicy; close: () => void }) {
  const { api, notify, reload } = useApp(),
    { submit, busy } = useTask()
  const { data: coupons, message } = useLoad<CouponTemplateRow[]>('/v1/admin/coupon-templates')
  const options = v.options
  const list = coupons?.filter((x) => x.trigger === 'referral' && x.enabled) || []
  const [mode, setMode] = useState(options?.kinds?.length ? 'custom' : v.all_orders ? 'all' : 'first')
  const [rate, setRate] = useState(v.bp / 100)
  const [limit, setLimit] = useState((options?.monthly_cap || 0) / 100)
  const [minimum, setMinimum] = useState((options?.minimum || 0) / 100)
  const [delay, setDelay] = useState(options?.delay_days || 0)
  const sample = Math.max(30, minimum)
  const commission = Math.min(limit || Infinity, Math.round(sample * rate) / 100)
  const coupon = options?.coupon_id || 0
  return (
    <Modal title="设置返佣规则" drawer wide close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const kinds = f.getAll('kinds') as string[]
          if (mode === 'custom' && !kinds.length) {
            notify('请选择至少一个订单类型', true)
            return
          }
          const policy: ReferralPolicy = {
            revision: v.revision,
            bp: cents(field(f, 'bp')),
            all_orders: mode === 'all',
            options: {
              kinds: mode === 'custom' ? kinds : [],
              minimum: cents(field(f, 'minimum')),
              monthly_cap: cents(field(f, 'cap')),
              months: Number(field(f, 'window')),
              max_orders: Number(field(f, 'count')),
              delay_days: Number(field(f, 'delay')),
              no_transfer: !f.has('transfer'),
              no_withdrawal: !f.has('withdrawal'),
              min_withdrawal: cents(field(f, 'payout')),
              coupon_id: Number(field(f, 'coupon') || coupon),
              inviter: readBonus(f, 'a_'),
              invitee: readBonus(f, 'b_'),
            },
          }
          await api.request('/v1/admin/referral-policy', policy)
          close()
          reload()
          notify('返佣规则已保存')
        })}
      >
        <fieldset className="marketFields">
          <legend>计佣方式</legend>
          <div className="marketColumns">
            <label>
              默认返佣比例（%）
              <input
                type="number"
                name="bp"
                min="0"
                max="100"
                step=".01"
                required
                defaultValue={rate}
                onChange={(e) => setRate(+e.target.value)}
              />
            </label>
            <label>
              计佣订单
              <select value={mode} onChange={(e) => setMode(e.target.value)} name="mode">
                <option value="first">仅首次付费</option>
                <option value="all">每次付费购买</option>
                <option value="custom">指定订单类型</option>
              </select>
            </label>
          </div>
          {mode === 'custom' && (
            <div className="marketChoices">
              {['first', 'new', 'renew', 'change'].map((k) => (
                <label key={k} className="check">
                  <input
                    type="checkbox"
                    name="kinds"
                    value={k}
                    defaultChecked={options?.kinds?.includes(k)}
                  />
                  {kindName(k)}
                </label>
              ))}
            </div>
          )}
          <div className="marketColumns">
            <label>
              最低计佣金额（元）
              <input
                type="number"
                name="minimum"
                min="0"
                max="1000000"
                step=".01"
                required
                defaultValue={minimum}
                onChange={(e) => setMinimum(+e.target.value)}
              />
            </label>
            <label>
              结算等待天数
              <input
                type="number"
                name="delay"
                min="0"
                max="365"
                required
                defaultValue={delay}
                onChange={(e) => setDelay(+e.target.value)}
              />
            </label>
          </div>
          <p className="hint">
            示例 · 符合条件的订单计佣金额为 {money(Math.round(sample * 100))}，预计返佣{' '}
            {money(Math.round(commission * 100))}，{delay ? delay + ' 天后结算' : '即时结算'}
            。已使用的月度额度会减少本次奖励。
          </p>
          <small>
            仅计算实际新增消费，扣除优惠、变更折抵和已计过佣的余额。充值和重置流量不计佣。个人规则仅覆盖比例和订单类型。
          </small>
          <details className="moreOptions">
            <summary>返佣限制（0 表示不限）</summary>
            <div className="marketColumns">
              <label>
                每位推广员每月上限（元）
                <input
                  type="number"
                  min="0"
                  max="1000000"
                  step=".01"
                  name="cap"
                  required
                  defaultValue={limit}
                  onChange={(e) => setLimit(+e.target.value)}
                />
              </label>
              <label>
                每位好友最多计佣订单数
                <input
                  type="number"
                  name="count"
                  min="0"
                  max="10000"
                  required
                  defaultValue={options?.max_orders || 0}
                />
              </label>
              <label>
                从好友注册起有效月数
                <input
                  type="number"
                  name="window"
                  min="0"
                  max="120"
                  required
                  defaultValue={options?.months || 0}
                />
              </label>
              <small>
                月度上限按 UTC 自然月计算，含待结算奖励。启用注册期限后，缺少注册时间的旧账号无法参与。
              </small>
            </div>
          </details>
        </fieldset>
        <fieldset className="marketFields">
          <legend>好友注册赠券</legend>
          {message}
          <label>
            注册时自动发放
            {coupons ? (
              <select key={coupon} name="coupon" defaultValue={coupon}>
                <option value="0">不发放</option>
                {coupon > 0 && !list.some((c) => c.id === coupon) && (
                  <option value={coupon}>原模板已停用 · 当前暂停发放</option>
                )}
                {list.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.offer.title}（ID {c.id}）
                  </option>
                ))}
              </select>
            ) : (
              <span>保留当前配置</span>
            )}
          </label>
          <small>在优惠券中创建邀请注册模板。领完或暂停后，好友仍可注册。</small>
        </fieldset>
        <fieldset className="marketFields">
          <legend>好友首次付费加赠</legend>
          <small>
            满足最低计佣金额与注册期限时，随首笔有效付费结算一次。可只送时长或流量。没有有效套餐时保留至开通。
          </small>
          <strong>邀请人</strong>
          <BonusFields value={options?.inviter} prefix="a_" />
          <strong>被邀请人</strong>
          <BonusFields value={options?.invitee} prefix="b_" />
        </fieldset>
        <fieldset className="marketFields">
          <legend>佣金使用</legend>
          <div className="marketChoices">
            <label className="check">
              <input type="checkbox" name="transfer" defaultChecked={!options?.no_transfer} />
              允许转入余额
            </label>
            <label className="check">
              <input type="checkbox" name="withdrawal" defaultChecked={!options?.no_withdrawal} />
              允许提现
            </label>
          </div>
          <label>
            最低提现金额（元）
            <input
              type="number"
              name="payout"
              min="0"
              step=".01"
              max="1000000"
              required
              defaultValue={(options?.min_withdrawal || 0) / 100}
            />
          </label>
          <small>修改不会重算已有订单。退款先冲减相关奖励，可用佣金不足的部分从后续佣金抵扣。</small>
        </fieldset>
        <EditorBar busy={busy}>
          <button disabled={busy} className="primary">
            保存返佣规则
          </button>
        </EditorBar>
      </form>
    </Modal>
  )
}
function PromoterEditor({ dialog: { kind, member: x }, close }: { dialog: Dialog; close: () => void }) {
  const { api, notify, reload } = useApp(),
    { submit, busy } = useTask()
  const [custom, override] = useState(x.custom)
  return (
    <Modal title={actionLabels[kind]} drawer close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          await api.request('/v1/admin/promoters/update', {
            id: x.id,
            revision: x.revision,
            action: kind,
            ...(kind === 'rate'
              ? {
                  member_bp: cents(field(f, 'member')),
                  custom,
                  bp: custom ? cents(field(f, 'bp')) : 0,
                  all_orders: f.has('all'),
                }
              : {}),
          })
          close()
          reload()
          notify('推广员信息已更新')
        })}
      >
        <strong>{x.email}</strong>
        {kind === 'rate' ? (
          <>
            <label>
              会员优惠（%）
              <input
                type="number"
                name="member"
                required
                min="0"
                max="100"
                step=".01"
                defaultValue={x.member_bp / 100}
              />
            </label>
            <label className="check">
              <input
                type="checkbox"
                name="custom"
                checked={custom}
                onChange={(e) => override(e.target.checked)}
              />
              独立设置返佣规则
            </label>
            {custom ? (
              <>
                <label>
                  个人返佣比例（%）
                  <input
                    type="number"
                    name="bp"
                    min="0"
                    max="100"
                    step=".01"
                    required
                    defaultValue={x.bp / 100}
                  />
                </label>
                <label className="check">
                  <input type="checkbox" name="all" defaultChecked={x.all_orders} />
                  每次购买都返佣
                </label>
              </>
            ) : (
              <p>返佣比例和计佣订单跟随默认设置。</p>
            )}
          </>
        ) : (
          <p>
            {kind === 'disable'
              ? '停用后，邀请码无法注册，已邀请的好友后续订单暂停产生奖励。已有的待结算奖励仍按原规则处理。'
              : kind === 'rotate'
                ? '原邀请码和分享链接将立即失效。已经建立的邀请关系不受影响。'
                : '恢复邀请码注册和后续奖励。停用期间的订单不补发。'}
          </p>
        )}
        <button className="primary" disabled={busy}>
          {kind === 'rate' ? '保存' : '确认' + actionLabels[kind]}
        </button>
      </form>
    </Modal>
  )
}
