import { OrderRecords } from './order-records'
import { Finance } from './finance'
import { MachineConsole } from './machines'
import { Fleet } from './network'
import { Members } from './members'
import { useState } from 'react'
import {
  Activity,
  Cloud,
  CloudUpload,
  Headset,
  LibraryBig,
  Shield,
  Box,
  ChevronRight,
  CreditCard,
  ReceiptText,
  Gift,
  Network,
  Server,
  Plus,
  Search,
  Ticket,
  UserRound,
} from 'lucide-react'
import type {
  AccountLookup,
  Benefits,
  CatalogItem,
  Price,
  Product,
  Summary,
  Withdrawal,
} from './contracts'
import { Fault, key } from './api'
import {
  at,
  bytes,
  Card,
  cents,
  cycle,
  Empty,
  field,
  label,
  Line,
  Modal,
  money,
  now,
  Shell,
  useApp,
  useGo,
  useLoad,
  useTask,
} from './ui'
import type { Screen } from './ui'

import { Desk } from './chat'
import { Assets, Releases } from './infra'
import { Library, Directory } from './operators'
const menu: Screen[] = [
  ['经营概览', Activity],
  ['账户与优惠', UserRound],
  ['套餐与定价', Box],
  ['提现审核', CreditCard],
  ['线路状态', Network],
  ['客服会话', Headset],
  ['内容管理', LibraryBig],
  ['员工与审计', Shield],
  ['云资源', Cloud],
  ['版本发布', CloudUpload],
  ['结算与营销', ReceiptText],
  ['支付方式', CreditCard],
  ['注册设置', UserRound],
  ['订单记录', ReceiptText],
  ['服务器管理', Server],
]
export function Console() {
  const role = useApp().api.staff!.role
  const pages: Record<string, number[]> = {
    manager: [0, 13, 1, 2, 3, 14, 4, 5, 6, 7, 8, 9, 10, 11, 12],
    finance: [0, 13, 1, 3, 10],
    ops: [14, 4, 8],
    support: [5],
    publisher: [6, 9],
  }
  const tabs = pages[role] || []
  const entries = tabs.map((i) => menu[i])
  const { index, select } = useGo(entries)
  const page = tabs[index]
  if (page === undefined) return <Empty>没有可用的工作区</Empty>
  return (
    <Shell menu={entries} index={index} select={select}>
      {page === 0 && <Stats choose={(i) => select(tabs.indexOf(i))} />}
      {page === 1 && <Accounts />}
      {page === 2 && <Inventory />}
      {page === 3 && <Approvals />}
      {page === 4 && <Fleet />}
      {page === 14 && <MachineConsole />}
      {page === 5 && <Desk />}
      {page === 6 && <Library edit />}
      {page === 7 && <Directory />}
      {page === 8 && <Assets />}
      {page === 9 && <Releases />}
      {page === 10 && <Finance />}
      {page === 11 && <EPay />}
      {page === 12 && <Registration />}
      {page === 13 && <OrderRecords />}
    </Shell>
  )
}
function Stats({ choose }: { choose: (i: number) => void }) {
  const manager = useApp().api.staff?.role === 'manager'
  const { data: s, message } = useLoad<Summary>('/v1/admin/summary')
  if (message || !s) return message
  return (
    <div className="stack">
      <section className="membership">
        <header>
          <span>累计实收 · 人民币</span>
          <span className="pill">支付流水</span>
        </header>
        <h2>{money(s.receipts - s.refunds)}</h2>
        {!!s.refunds && (
          <p>
            收款 {money(s.receipts)} · 已退款 {money(s.refunds)}
          </p>
        )}
        <p>
          已支付 {s.paid} 笔 · 待支付 {s.pending} 笔
        </p>
      </section>
      <Card title="服务数据">
        <Line label="账户总数" onClick={() => choose(1)}>
          {s.accounts}
        </Line>
        <Line label="有效套餐">{s.active}</Line>
        <Line label="登记设备">{s.devices} 台</Line>
        <Line label="待审核提现" onClick={() => choose(3)}>
          {s.withdrawals} 笔
        </Line>
      </Card>
      {manager && (
        <Card title="运营">
          <Line icon={Box} label="管理套餐" onClick={() => choose(2)} />
          <Line icon={Network} label="检查线路" onClick={() => choose(4)} />
        </Card>
      )}
    </div>
  )
}
function Accounts() {
  const { api, notify } = useApp()
  const [target, set] = useState<AccountLookup>()
  const [dialog, show] = useState<'benefits' | 'coupon' | 'gift'>()
  const [gift, issued] = useState('')
  const [code, renew] = useState(key)
  const { submit, busy } = useTask()
  const lookup = async (email: string) =>
    set(await api.request<AccountLookup>('/v1/admin/lookup', { email }))
  const close = () => {
    show(undefined)
    issued('')
  }
  return (
    <div className="stack">
      <Card
        title="查找账户"
        extra={
          <button onClick={() => show('gift')}>
            <Gift />
            创建礼品卡
          </button>
        }
      >
        <form
          className="row"
          onSubmit={submit(async (f) => {
            set(undefined)
            await lookup(field(f, 'email'))
          })}
        >
          <input
            onChange={() => set(undefined)}
            aria-label="用户邮箱"
            name="email"
            type="email"
            placeholder="输入完整邮箱"
            required
            disabled={busy}
          />
          <button className="primary" disabled={busy}>
            <Search />
            查找
          </button>
        </form>
      </Card>
      {target && (
        <Card title={target.email}>
          <Line label="当前套餐">
            {target.plan} · {at(target.expires)}
          </Line>
          <Line label="已用流量">
            {bytes(target.used)} / {bytes(target.quota)}
          </Line>
          <Line label="登记设备">
            {target.registered} / {target.devices}
          </Line>
          <Line label="余额 / 佣金">
            {money(target.balance)} / {money(target.commission)}
          </Line>
          <Line label="会员优惠 / 返佣">
            {target.member_bp / 100}% / {target.referral_bp / 100}%
          </Line>
          <div className="actions">
            <button
              onClick={() => {
                renew(key())
                show('coupon')
              }}
              className="primary"
            >
              <Ticket />
              发放优惠券
            </button>
            <button onClick={() => show('benefits')}>会员与邀请</button>
          </div>
        </Card>
      )}
      {api.staff?.role === 'manager' && (
        <Members
          inspect={async (email) => {
            await lookup(email)
            window.scrollTo(0, 0)
          }}
        />
      )}
      {dialog && (
        <Modal
          title={{ gift: '创建礼品卡', benefits: '会员与邀请', coupon: '发放优惠券' }[dialog]}
          locked={busy}
          close={close}
        >
          {gift ? (
            <>
              <p>兑换码只显示一次，请安全保存。</p>
              <p className="code">{gift}</p>
            </>
          ) : (
            <form
              className="stack"
              onSubmit={submit(async (f) => {
                const until = now() + Number(field(f, 'days')) * 86400
                if (dialog === 'gift') {
                  const result = await api.request<{ code: string }>('/v1/admin/gifts', {
                    amount: cents(field(f, 'amount')),
                    until,
                  })
                  issued(result.code)
                  return
                }
                const email = target!.email
                if (dialog === 'coupon') {
                  const type = field(f, 'type')
                  await api.request('/v1/admin/coupons', {
                    email,
                    coupon: {
                      id: code,
                      title: field(f, 'name'),
                      discount: { type, value: cents(field(f, 'value')) },
                      minimum: cents(field(f, 'minimum')),
                      until,
                      first_only: f.has('first'),
                      stackable: f.has('stack'),
                    },
                  })
                  notify('已发放给 1 个账户')
                } else {
                  const values: Benefits = {
                    email,
                    member_bp: cents(field(f, 'member')),
                    referral_bp: cents(field(f, 'referral')),
                    all_orders: f.has('all'),
                  }
                  await api.request('/v1/admin/benefits', values)
                  notify('已保存权益')
                }
                close()
                await lookup(email)
              })}
            >
              {dialog !== 'gift' && <Line label="指定账户">{target?.email}</Line>}
              {dialog === 'benefits' && (
                <>
                  <label>
                    会员优惠（%）
                    <input
                      type="number"
                      min="0"
                      max="100"
                      step=".01"
                      name="member"
                      defaultValue={(target?.member_bp ?? 0) / 100}
                      required
                    />
                  </label>
                  <label>
                    邀请返佣（%）
                    <input
                      type="number"
                      min="0"
                      max="100"
                      step=".01"
                      name="referral"
                      defaultValue={(target?.referral_bp ?? 0) / 100}
                      required
                    />
                  </label>
                  <label className="check">
                    <input type="checkbox" defaultChecked={target?.all_orders} name="all" />
                    续费订单也返佣
                  </label>
                </>
              )}
              {dialog === 'coupon' && (
                <>
                  <Line label="发放人数">1 人</Line>
                  <label>
                    优惠券名称
                    <input name="name" required />
                  </label>
                  <label>
                    优惠类型
                    <select name="type">
                      <option value="percent">折扣比例（%）</option>
                      <option value="amount">立减金额（元）</option>
                    </select>
                  </label>
                  <label>
                    优惠值
                    <input type="number" min="0.01" step=".01" name="value" required />
                  </label>
                  <label>
                    起用金额（元）
                    <input type="number" min="0" step=".01" name="minimum" defaultValue="0" required />
                  </label>
                  <label className="check">
                    <input type="checkbox" name="first" />
                    仅限首单
                  </label>
                  <label className="check">
                    <input type="checkbox" name="stack" />
                    可叠加会员优惠
                  </label>
                </>
              )}
              {dialog === 'gift' && (
                <label>
                  面额（元）
                  <input name="amount" type="number" min="0.01" step=".01" required />
                </label>
              )}
              {dialog !== 'benefits' && (
                <label>
                  有效天数
                  <input name="days" type="number" min="1" max="3650" defaultValue="30" required />
                </label>
              )}
              <button className="primary" disabled={busy}>
                {dialog === 'coupon' ? '确认发放' : dialog === 'gift' ? '生成兑换码' : '保存'}
              </button>
            </form>
          )}
        </Modal>
      )}
    </div>
  )
}

function Inventory() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [editing, edit] = useState<CatalogItem | null>()
  const { submit, busy } = useTask()
  const periods = Array.from(new Set([1, 3, 6, 12, 0, ...(editing?.prices ?? []).map((p) => p.months)]))
  return (
    <div className="stack">
      <Card
        title="全部套餐"
        extra={
          <button onClick={() => edit(null)}>
            <Plus />
            新建套餐
          </button>
        }
      >
        {message ??
          data?.map((p) => (
            <Line key={p.plan} label={p.name} onClick={() => edit(p)}>
              {bytes(p.quota)} · {p.visible ? '已上架' : p.renewable ? '仅续费' : '隐藏'}
            </Line>
          ))}
      </Card>
      {editing !== undefined && (
        <Modal
          title={editing ? editing.name + ' · 定价' : '新建套餐'}
          locked={busy}
          close={() => edit(undefined)}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              if (editing) {
                const prices: Price[] = []
                for (const months of periods) {
                  const raw = field(f, 'period' + months)
                  const previous = editing.prices.find((p) => p.months === months)
                  if (raw) prices.push({ ...previous, months, amount: cents(raw) })
                  else if (previous?.campaign) throw new Fault('conflict')
                }
                const p: Product = {
                  plan: editing.plan,
                  description: field(f, 'description'),
                  prices,
                  renewable: f.has('renewable'),
                  visible: f.has('visible'),
                  advance: f.has('advance'),
                }
                await api.request('/v1/admin/products', p)
                notify('定价已更新')
              } else {
                await api.request('/v1/admin/plans', {
                  id: field(f, 'id'),
                  name: field(f, 'name'),
                  devices: Number(f.get('count')),
                  quota: Number(f.get('quota')) * 2 ** 30,
                })
                notify('已新建套餐，请配置价格后上架')
              }
              edit(undefined)
              reload()
            })}
          >
            {editing ? (
              <>
                <label>
                  套餐说明
                  <textarea name="description" defaultValue={editing.description} maxLength={1200} />
                </label>
                <div className="two">
                  {periods.map((n) => (
                    <label key={n}>
                      {cycle(n)}（元）
                      <input
                        type="number"
                        min="0.01"
                        step=".01"
                        name={'period' + n}
                        placeholder="不提供"
                        defaultValue={
                          (editing.prices.find((p) => p.months === n)?.amount ?? 0) / 100 || ''
                        }
                      />
                    </label>
                  ))}
                </div>
                <label className="check">
                  <input type="checkbox" name="visible" defaultChecked={editing.visible} />
                  商店上架
                </label>
                <label className="check">
                  <input type="checkbox" name="renewable" defaultChecked={editing.renewable} />
                  允许续费
                </label>
                <label className="check">
                  <input type="checkbox" name="advance" defaultChecked={editing.advance} />
                  允许提前开启新周期
                </label>
              </>
            ) : (
              <>
                <label>
                  套餐编号
                  <input name="id" required maxLength={64} pattern="[a-zA-Z0-9_\-]+" />
                </label>
                <label>
                  套餐名称
                  <input name="name" required />
                </label>
                <label>
                  流量（GB）
                  <input name="quota" type="number" min="1" max="1000000" required />
                </label>
                <label>
                  设备数
                  <input name="count" type="number" min="1" max="200" required />
                </label>
              </>
            )}
            <button className="primary" disabled={busy}>
              保存
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}

function Approvals() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<Withdrawal[]>('/v1/admin/withdrawals')
  const [selection, choose] = useState<{ v: Withdrawal; destination: string }>()
  const { busy, run } = useTask()
  const decide = (approve: boolean) =>
    run(async () => {
      await api.request('/v1/admin/withdrawals/' + selection!.v.id, { approve })
      choose(undefined)
      reload()
      notify(approve ? '已通过审核' : '已退回佣金')
    })
  return (
    <Card title="最近申请">
      {message ??
        (data?.length ? (
          data.map((v) => (
            <Line key={v.id} label={at(v.created) + ' · ' + money(v.amount)}>
              {v.state !== 'requested' ? (
                label(v.state)
              ) : (
                <button
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      const result = await api.request<{ destination: string }>(
                        '/v1/admin/withdrawals/' + v.id,
                      )
                      choose({ v, ...result })
                    })
                  }
                >
                  审核
                  <ChevronRight />
                </button>
              )}
            </Line>
          ))
        ) : (
          <Empty>暂无申请</Empty>
        ))}
      {selection && (
        <Modal title="审核提现" close={() => choose(undefined)} locked={busy}>
          <Line label="申请金额">{money(selection.v.amount)}</Line>
          <Line label="收款账号">{selection.destination}</Line>
          <p className="muted">通过仅登记审核结果。退回将释放冻结的佣金。</p>
          <div className="actions">
            <button disabled={busy} className="danger" onClick={() => decide(false)}>
              退回
            </button>
            <button disabled={busy} className="primary" onClick={() => decide(true)}>
              通过审核
            </button>
          </div>
        </Modal>
      )}
    </Card>
  )
}

function Registration() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<{
    revision: number
    enabled: boolean
    invite: boolean
    verify: boolean
    plan: string
    days: number
    mail: boolean
  }>('/v1/admin/registration')
  const plans = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const { submit, busy } = useTask()
  const [chosen, choose] = useState<string>()
  if (!data || !plans.data) return message || plans.message
  const gift = chosen ?? data.plan
  return (
    <Card title="注册设置" extra={<span>{data.enabled ? '已开放' : '已关闭'}</span>}>
      <form
        key={data.revision}
        className="stack"
        onSubmit={submit(async (f) => {
          await api.request('/v1/admin/registration', {
            revision: data.revision,
            enabled: f.has('enabled'),
            invite: f.has('invite'),
            verify: f.has('verify'),
            plan: gift,
            days: gift ? Number(field(f, 'days')) : 0,
          })
          choose(undefined)
          reload()
          notify('注册设置已保存')
        })}
      >
        <label className="check">
          <input type="checkbox" name="enabled" defaultChecked={data.enabled} />
          开放用户注册
        </label>
        <label className="check">
          <input type="checkbox" name="invite" defaultChecked={data.invite} />
          注册必须填写邀请码
        </label>
        <label className="check">
          <input
            type="checkbox"
            name="verify"
            disabled={!data.mail && !data.verify}
            defaultChecked={data.verify}
          />
          注册时验证邮箱
        </label>
        {!data.mail && <p className="caption">尚未配置邮件服务，暂时无法发送验证码。</p>}
        <label>
          注册赠送套餐
          <select value={gift} onChange={(e) => choose(e.target.value)}>
            <option value="">不赠送套餐</option>
            {plans.data.map((p) => (
              <option key={p.plan} value={p.plan}>
                {p.name}（{p.plan}）
              </option>
            ))}
          </select>
        </label>
        {gift ? (
          <label>
            赠送有效期（天）
            <input name="days" type="number" min={1} max={3650} required defaultValue={data.days || 7} />
          </label>
        ) : (
          <p className="caption">新用户可以登录和购买套餐，开通前无法连接线路。</p>
        )}
        <p className="caption">仅对新注册的用户生效。关闭注册不会影响已有账号登录。</p>
        <button disabled={busy} className="primary">
          保存设置
        </button>
      </form>
    </Card>
  )
}
function EPay() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<{
    url: string
    pid: string
    type: string
    origin: string
    revision: number
    enabled: boolean
    external: boolean
  }>('/v1/admin/epay')
  const { submit, busy } = useTask()
  if (message || !data) return message
  return (
    <Card title="易支付" extra={<span>{data.enabled ? '已启用' : '未启用'}</span>}>
      {data.external ? (
        <p>当前服务已配置其他收银台。切换前请先停用该服务的收款配置。</p>
      ) : (
        <form
          className="stack"
          key={data.revision}
          onSubmit={submit(async (f) => {
            const url = field(f, 'url')
              .replace(/\/+$/, '')
              .replace(/\/submit\.php$/, '')
            const pid = field(f, 'pid')
            const secret = field(f, 'key')
            if (!secret && (url !== data.url || pid !== data.pid)) {
              notify('修改网关或商户号需要重新填写密钥', true)
              return
            }
            await api.request('/v1/admin/epay', {
              url,
              pid,
              key: secret,
              origin: field(f, 'origin'),
              type: field(f, 'type'),
              enabled: f.has('enabled'),
              revision: data.revision,
            })
            notify('易支付配置已保存')
            reload()
          })}
        >
          <label>
            易支付网关地址
            <input
              type="url"
              required
              name="url"
              pattern="https://.+"
              defaultValue={data.url}
              placeholder="https://pay.example.com"
            />
          </label>
          <div className="two">
            <label>
              商户号 PID
              <input
                name="pid"
                inputMode="numeric"
                required
                pattern="[0-9]{1,32}"
                defaultValue={data.pid}
              />
            </label>
            <label>
              商户密钥 KEY
              <input
                type="password"
                autoComplete="new-password"
                name="key"
                required={!data.revision}
                maxLength={256}
                placeholder={data.revision ? '已保存，留空保持不变' : '输入商户密钥'}
              />
            </label>
          </div>
          <label>
            支付类型
            <select name="type" defaultValue={data.type}>
              <option value="">由用户在收银台选择</option>
              <option value="alipay">支付宝</option>
              <option value="wxpay">微信支付</option>
              <option value="qqpay">QQ 钱包</option>
            </select>
          </label>
          <label>
            平台公网地址
            <input
              type="url"
              required
              name="origin"
              pattern="https://[^/?#]+/?"
              defaultValue={data.origin}
              placeholder="https://board.example.com"
            />
          </label>
          <p className="caption">
            填写可从公网访问的 HTTPS 站点根地址。系统会自动生成回调地址，本机地址无法接收真实付款通知。
          </p>
          <label className="check">
            <input type="checkbox" name="enabled" defaultChecked={data.enabled} />
            启用易支付
          </label>
          <button disabled={busy}>保存配置</button>
        </form>
      )}
    </Card>
  )
}
