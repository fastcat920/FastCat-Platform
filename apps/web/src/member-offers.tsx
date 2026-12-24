import { useEffect, useState } from 'react'
import { Bell, Ticket } from 'lucide-react'
import { key } from './api'
import { at, Card, cycle, Empty, field, Line, Modal, money, bytes, useLoad, useTask, useApp } from './ui'
import type {
  Bonus,
  Wallet,
  MarketingInbox,
  RewardRecord,
  WalletCoupon,
  CatalogItem,
  MarketingMessage,
} from './contracts'
import type { Selection } from './commerce'
import './member-offers.css'

export function useMarketingUpdates(version?: string) {
  const { api, reload } = useApp()
  useEffect(() => {
    if (!version) return
    let active = true,
      checking = false
    async function verify() {
      if (document.hidden || checking || document.querySelector('dialog[open]')) return
      checking = true
      try {
        const next = await api.request<{ version: string }>('/v1/marketing/version')
        if (
          active &&
          next.version &&
          version !== next.version &&
          !document.querySelector('dialog[open]')
        )
          reload()
      } catch {
        // A lost background check does not invalidate a quote or disrupt a form.
      } finally {
        checking = false
      }
    }
    const timer = window.setInterval(verify, 60000)
    document.addEventListener('visibilitychange', verify)
    window.addEventListener('focus', verify)
    return () => {
      active = false
      clearInterval(timer)
      window.removeEventListener('focus', verify)
      document.removeEventListener('visibilitychange', verify)
    }
  }, [api, reload, version])
}

export function Inbox({ feed, go }: { feed?: MarketingInbox; go: (n: number) => void }) {
  const { api, reload } = useApp()
  const [open, show] = useState(false)
  const { busy, run } = useTask()
  if (!feed?.items?.length) return null
  const read = (items: MarketingMessage[], target?: string) =>
    run(async () => {
      const ids = items.filter((x) => !x.read).map((x) => x.id)
      if (ids.length) {
        await api.request('/v1/marketing/read', { ids })
        reload()
      }
      if (target) {
        show(false)
        const pages: Record<string, number> = { store: 1, coupons: 3, invite: 5, gifts: 4 }
        go(pages[target] || 0)
      }
    })
  return (
    <>
      <Line icon={Bell} label="权益消息" onClick={() => show(true)}>
        查看记录
      </Line>
      {open && (
        <Modal title="权益消息" close={() => show(false)} drawer locked={busy}>
          <div className="stack">
            {feed.unread > 0 && (
              <button disabled={busy} onClick={() => read(feed.items)}>
                本页标为已读
              </button>
            )}
            {feed.items.map((x) => (
              <button
                className="benefitNotice"
                key={x.id}
                onClick={() => read([x], x.target)}
                disabled={busy}
              >
                <span>
                  {!x.read && <small className="pill">未读</small>} <strong>{x.title}</strong>
                </span>
                {x.body && <span>{x.body}</span>}
                <small>{new Date(x.time * 1000).toLocaleString()}</small>
              </button>
            ))}
          </div>
        </Modal>
      )}
    </>
  )
}
export function ClaimCode() {
  const { api, notify, reload } = useApp(),
    { busy, submit } = useTask()
  const [code, set] = useState(''),
    [token, next] = useState(key)
  return (
    <form
      className="card claimCode"
      onSubmit={submit(async (f) => {
        await api.request('/v1/coupons/claim', { code: field(f, 'code'), key: token })
        set('')
        next(key())
        reload()
        notify('已领取优惠券')
      })}
    >
      <label>
        领取优惠券
        <input
          name="code"
          value={code}
          placeholder="输入优惠码"
          autoCapitalize="characters"
          autoComplete="off"
          maxLength={64}
          onChange={(e) => {
            set(e.target.value)
            next(key())
          }}
          disabled={busy}
          required
        />
      </label>
      <button disabled={!code.trim() || busy} className="primary">
        <Ticket />
        领取
      </button>
    </form>
  )
}
export function CouponChoices({
  item,
  items,
  select,
  close,
}: {
  item: WalletCoupon
  items: CatalogItem[]
  select: (s: Selection) => void
  close: () => void
}) {
  const options = item.options || []
  return (
    <Modal title="选择适用套餐" drawer close={close}>
      <div className="stack">
        <strong>{item.title}</strong>
        {items.flatMap((p) =>
          options
            .filter((o) => p.plan === o.plan)
            .map((o) => (
              <button
                key={p.plan + '-' + o.months}
                onClick={() => {
                  close()
                  select({ product: p, months: o.months, reset: o.months === 0, coupon: item.id })
                }}
              >
                {p.name} · {cycle(o.months)}
              </button>
            )),
        )}
      </div>
    </Modal>
  )
}
function perk(b?: Bonus) {
  return [b?.months && b.months + ' 个月', b?.days && b.days + ' 天', b?.bytes && bytes(b.bytes)]
    .filter(Boolean)
    .join('、')
}
const kinds: Record<string, string> = { first: '首购', new: '新购', renew: '续费', change: '变更' }
export function ReferralTerms({ w }: { w: Wallet }) {
  const o = w.invitation
  if (!o || w.invite_disabled) return null
  return (
    <>
      <Line label="计佣范围">
        {o.kinds?.length
          ? o.kinds.map((x) => kinds[x]).join('、')
          : w.all_orders
            ? '每次付费购买'
            : '首次付费'}
      </Line>
      <Line label="结算时间">{o.delay_days ? o.delay_days + ' 天后' : '即时结算'}</Line>
      {perk(o.inviter) && <Line label="好友首次付费，你获得">{perk(o.inviter)}</Line>}
      {perk(o.invitee) && <Line label="好友首次付费，好友获得">{perk(o.invitee)}</Line>}
      <details className="moreOptions">
        <summary>查看奖励条件</summary>
        {!!o.minimum && <Line label="最低计佣金额">{money(o.minimum)}</Line>}
        {!!o.monthly_cap && <Line label="月度上限（UTC）">{money(o.monthly_cap)}</Line>}
        {!!o.months && <Line label="计佣期限">好友注册后 {o.months} 个月</Line>}
        {!!o.max_orders && <Line label="每位好友计佣上限">{o.max_orders} 笔</Line>}
        <p>
          按套餐新增消费计佣，不含充值、流量重置、已抵扣的套餐价值及重复计佣的余额。退款会冲减奖励。赠送时长及流量在套餐有效时生效。
        </p>
      </details>
    </>
  )
}
export function ReferralHistory() {
  const { data, message } = useLoad<RewardRecord[]>('/v1/wallet/rewards')
  const labels: Record<string, string> = {
    pending: '待结算',
    settled: '已结算',
    adjusted: '已调整',
    cancelled: '已撤销',
  }
  return (
    <Card title="邀请奖励">
      {message ??
        (data?.length ? (
          data.map((x, i) => (
            <div key={i} className="rewardRow">
              <Line label={x.invited + ' · ' + (kinds[x.kind] || '套餐订单')}>
                {money(x.net)} · {labels[x.state]}
              </Line>
              <small>
                {at(x.created)}
                {x.state === 'pending' ? ' · 预计 ' + at(x.due) + ' 结算' : ''}
                {x.state !== 'cancelled' && perk(x.bonus) ? ' · 赠 ' + perk(x.bonus) : ''}
                {x.original > x.net ? ' · 已冲减 ' + money(x.original - x.net) : ''}
              </small>
            </div>
          ))
        ) : (
          <Empty>暂无邀请奖励</Empty>
        ))}
    </Card>
  )
}
