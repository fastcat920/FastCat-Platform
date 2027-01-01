import { webText, localized } from './web-language'
import { destination } from './member-navigation'
import { useEffect, useState } from 'react'
import { Bell } from 'lucide-react'
import { at, Card, cycle, Empty, Line, Modal, money, bytes, useLoad, useTask, useApp } from './ui'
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
        go(Object.hasOwn(destination, target) ? destination[target] : 0)
      }
    })
  return (
    <>
      <Line icon={Bell} label={webText('权益消息', 'Benefit updates')} onClick={() => show(true)}>
        {webText('查看记录', 'View history')}
      </Line>
      {open && (
        <Modal
          title={webText('权益消息', 'Benefit updates')}
          close={() => show(false)}
          drawer
          locked={busy}
        >
          <div className="stack">
            {feed.unread > 0 && (
              <button disabled={busy} onClick={() => read(feed.items)}>
                {webText('本页标为已读', 'Mark this page as read')}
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
                  {!x.read && <small className="pill">{webText('未读', 'Unread')}</small>}{' '}
                  <strong>{x.title}</strong>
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
  const options = item.options?.filter((o) => o.months > 0) || []
  return (
    <Modal title={webText('选择适用套餐', 'Select an eligible plan')} drawer close={close}>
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
                  select({ product: p, months: o.months, coupon: item.id })
                }}
              >
                {localized(p.name, p.name_en)} · {cycle(o.months)}
              </button>
            )),
        )}
      </div>
    </Modal>
  )
}
function perk(b?: Bonus) {
  return [
    b?.months && b.months + webText(' 个月', ' months'),
    b?.days && b.days + webText(' 天', ' days'),
    b?.bytes && bytes(b.bytes),
  ]
    .filter(Boolean)
    .join('、')
}
const kinds: Record<string, string> = {
  first: webText('首购', 'First purchase'),
  new: webText('新购', 'New purchase'),
  renew: webText('续费', 'Renewal'),
  change: webText('变更', 'Plan change'),
}
export function ReferralTerms({ w }: { w: Wallet }) {
  const o = w.invitation
  if (!o || w.invite_disabled) return null
  return (
    <>
      <Line label={webText('计佣范围', 'Qualifying orders')}>
        {o.kinds?.length
          ? o.kinds.map((x) => kinds[x]).join('、')
          : w.all_orders
            ? webText('每次付费购买', 'All paid purchases')
            : webText('首次付费', 'First paid purchase')}
      </Line>
      <Line label={webText('结算时间', 'Settlement')}>
        {o.delay_days
          ? o.delay_days + webText(' 天后', ' days later')
          : webText('即时结算', 'Immediate settlement')}
      </Line>
      {perk(o.inviter) && (
        <Line label={webText('好友首次付费，你获得', 'Your bonus on a friend’s first purchase')}>
          {perk(o.inviter)}
        </Line>
      )}
      {perk(o.invitee) && (
        <Line label={webText('好友首次付费，好友获得', 'Your friend’s first purchase bonus')}>
          {perk(o.invitee)}
        </Line>
      )}
      <details className="moreOptions">
        <summary>{webText('查看奖励条件', 'View reward terms')}</summary>
        {!!o.minimum && (
          <Line label={webText('最低计佣金额', 'Minimum eligible amount')}>{money(o.minimum)}</Line>
        )}
        {!!o.monthly_cap && (
          <Line label={webText('月度上限（UTC）', 'Monthly limit (UTC)')}>{money(o.monthly_cap)}</Line>
        )}
        {!!o.months && (
          <Line label={webText('计佣期限', 'Referral period')}>
            {webText('好友注册后', 'After signup')} {o.months} {webText('个月', ' months')}
          </Line>
        )}
        {!!o.max_orders && (
          <Line label={webText('每位好友计佣上限', 'Commissionable orders per friend')}>
            {o.max_orders} {webText('笔', ' orders')}
          </Line>
        )}
        <p>
          {webText(
            '按套餐新增消费计佣，不含充值、流量重置、已抵扣的套餐价值及重复计佣的余额。退款会冲减奖励。赠送时长及流量在套餐有效时生效。',
            'Commission is based on new plan spending. Top-ups, data resets, existing plan credit and previously rewarded balances are excluded. Refunds reduce rewards. Bonus time and data require an active plan.',
          )}
        </p>
      </details>
    </>
  )
}
export function ReferralHistory() {
  const { data, message } = useLoad<RewardRecord[]>('/v1/wallet/rewards')
  const labels: Record<string, string> = {
    pending: webText('待结算', 'Pending'),
    settled: webText('已结算', 'Settled'),
    adjusted: webText('已调整', 'Adjusted'),
    cancelled: webText('已撤销', 'Reversed'),
  }
  return (
    <Card title={webText('邀请奖励', 'Referral rewards')}>
      {message ??
        (data?.length ? (
          data.map((x, i) => (
            <div key={i} className="rewardRow">
              <Line label={x.invited + ' · ' + (kinds[x.kind] || webText('套餐订单', 'Plan order'))}>
                {money(x.net)} · {labels[x.state]}
              </Line>
              <small>
                {at(x.created)}
                {x.state === 'pending'
                  ? webText(' · 预计 ', ' · Expected ') + at(x.due) + webText(' 结算', ' settlement')
                  : ''}
                {x.state !== 'cancelled' && perk(x.bonus)
                  ? webText(' · 赠 ', ' · Bonus ') + perk(x.bonus)
                  : ''}
                {x.original > x.net
                  ? webText(' · 已冲减 ', ' · Reversed ') + money(x.original - x.net)
                  : ''}
              </small>
            </div>
          ))
        ) : (
          <Empty>{webText('暂无邀请奖励', 'No referral rewards yet')}</Empty>
        ))}
    </Card>
  )
}
