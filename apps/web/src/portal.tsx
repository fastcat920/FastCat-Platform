import {
  webText,
  localized,
  otherSite,
  brandName,
  webLocale,
  LanguagePicker,
  navigationCopy as copy,
} from './web-language'
import { bandwidth } from './bandwidth'
import { destination, memberParent } from './member-navigation'
import { roots as primary, useMemberNavigation } from './use-member-navigation'
import { copyFeedback } from './interaction-spec'
import { useMemberCopy } from './use-member-copy'
import { GuideArticle, GuideDirectory, useGuides } from './guide-directory'
import {
  useMarketingUpdates,
  Inbox,
  CouponChoices,
  ReferralHistory,
  ReferralTerms,
} from './member-offers'
import { useMemberInbox, PersonalInbox, InboxPreferences, InboxBot } from './notification-inbox'
import { GiftHistory, RedeemGift } from './gift-view'
import { useEffect, useState, type ReactNode } from 'react'
import { LegalLinks, ThemePicker } from './member-preferences'
import {
  ArrowRight,
  ArrowUpFromLine,
  Bell,
  BookMarked,
  ChevronLeft,
  Info,
  List,
  Mail,
  MonitorCog,
  Settings,
  UserRound,
  UserRoundX,
  Headset,
  Download,
  CircleHelp,
  Link2,
  Share2,
  BookOpen,
  ChevronRight,
  CircleUserRound,
  Copy,
  Gift,
  House,
  KeyRound,
  Laptop,
  Monitor,
  Smartphone,
  Tv,
  LogOut,
  MonitorSmartphone,
  ReceiptText,
  RotateCw,
  ShoppingBag,
  Ticket,
  UsersRound,
  Wallet,
} from 'lucide-react'
import { Fault, key } from './api'
import type {
  Order,
  Device,
  Entry,
  WalletCoupon,
  WebOverview,
  Withdrawal,
  InvitePage,
} from './contracts'
import { Checkout, Coupons, Orders, Shop, Highlight } from './commerce'
import type { Selection } from './commerce'
import {
  Brand,
  UnreadBadge,
  at,
  bytes,
  Card,
  cents,
  Empty,
  field,
  label,
  Line,
  Modal,
  VerifyIdentity,
  money,
  now,
  Shell,
  useApp,
  useLoad,
  useQuery,
  useTask,
} from './ui'
import type { Screen } from './ui'
import { Help, useSupportUnread } from './chat'
import { BulletinDetail, MemberBulletins } from './bulletins'
import { timestamp } from './operators'
import { NoRecords, ServiceIcon, serviceDate } from './service-page'
import { Traffic } from './traffic'
import { ChartNoAxesCombined } from 'lucide-react'
import { Downloads } from './downloads'
const menu: Screen[] = [
  [copy.home, House],
  [copy.store, ShoppingBag],
  [webText('订单记录', 'Order records'), ReceiptText],
  [webText('优惠券', 'Coupons'), Ticket],
  [webText('钱包余额', 'Wallet balance'), Wallet],
  [copy.invite, UsersRound],
  [copy.devices, MonitorSmartphone],
  [copy.support, Headset],
  [webText('使用文档', 'User guide'), BookOpen],
  [webText('客户端下载', 'Downloads'), Download],
  [copy.account, CircleUserRound],
  [webText('流量明细', 'Traffic details'), ChartNoAxesCombined],
  [webText('兑换礼品卡', 'Gift Cards'), Gift],
  [webText('账号信息', 'Account information'), UserRound],
  [webText('工具设置', 'Tools & settings'), Settings],
  [webText('通知偏好', 'Notification settings'), Bell],
  [webText('关于', 'About'), Info],
  [webText('邀请奖励', 'Referral rewards'), Gift],
  [webText('邀请记录', 'Invitation history'), UsersRound],
  [webText('佣金明细', 'Commission history'), List],
  [webText('提现记录', 'Withdrawals'), ArrowUpFromLine],
  [webText('收支明细', 'Transactions'), List],
  [webText('礼品卡记录', 'Gift card history'), BookMarked],
]

export function Portal({
  tab,
  planID,
  payment,
}: {
  tab: string
  planID?: string
  payment?: string
}) {
  const [returnRef, clearReturn] = useState(payment)
  const { data: v, message, loading } = useLoad<WebOverview>('/v1/web/overview')
  const { reload, notify, signOut, api, features } = useApp()
  const website = features.entry?.website
  const nav = useMemberNavigation(
    Object.hasOwn(destination, tab)
      ? destination[tab]
      : Math.max(
          0,
          menu.findIndex(([name]) => name === api.session.section('menu')),
        ),
  )
  const { page, parent, subpage } = nav
  const { index, detail } = page
  const guides = useGuides(index === 8)
  const active = primary.indexOf(page.root)
  const selection = detail?.kind === 'checkout' ? detail.selection : undefined
  const title =
    detail?.kind === 'inbox'
      ? webText('消息中心', 'Messages')
      : detail?.kind === 'bulletin'
        ? webText('公告详情', 'Announcement')
        : detail?.kind === 'guide'
          ? webText('使用文档', 'User guide')
          : detail?.kind === 'order'
            ? webText('订单详情', 'Order details')
            : selection
              ? selection.deposit
                ? webText('充值确认', 'Confirm top-up')
                : webText('确认订单', 'Review order')
              : menu[index][0]
  const source =
    parent?.detail?.kind === 'inbox'
      ? webText('消息中心', 'Messages')
      : menu[parent?.index ?? (detail ? index : memberParent(index))][0]
  const article = (id: string) => nav.open({ kind: 'bulletin', id })
  useEffect(() => {
    api.session.remember('menu', menu[index][0])
  }, [api, index])
  const [coupon, setCoupon] = useState<WalletCoupon>()
  useMarketingUpdates(v?.marketing?.version)
  const [advance, ask] = useState<{
    period: number
    expires: number
    reset: number
    at: number
    key: string
  }>()
  const { busy, run } = useTask()
  const plan = v?.store.find((p) => p.plan === v.account.plan)
  const go = (i: number) => {
    clearReturn(undefined)
    setCoupon(undefined)
    nav.go(i)
  }
  function buy(selection: Selection) {
    setCoupon(undefined)
    nav.open({ kind: 'checkout', selection })
  }
  function purchased() {
    reload()
    if (!nav.active()) return
    clearReturn(undefined)
    nav.complete()
    notify(webText('订单已更新', 'Order updated'))
  }
  const account = v?.account
  const activeDevices = index === 0 && v ? activeMemberDevices(v.devices) : []
  const renewable =
    plan && account && (v?.summary?.renew ?? (plan.renewable && account.expires > now()))
  const available = v?.coupons.filter((x) => x.state === 'available' && !x.blocked).length
  const supportUnread = useSupportUnread()
  const chat = supportUnread ?? 0
  const inbox = useMemberInbox(v?.marketing?.unread, detail?.kind === 'inbox')
  const homeUnread = inbox.total + chat
  const badgeReady = !!inbox.summary && supportUnread != null
  useEffect(() => {
    // Avoid clearing a previous count between page loads, or publishing a
    // partial sum while one of the two independent requests is still pending.
    if (!badgeReady) return
    if (homeUnread > 0) void navigator.setAppBadge?.(homeUnread).catch(() => {})
    else void navigator.clearAppBadge?.().catch(() => {})
  }, [badgeReady, homeUnread])
  const tabs = primary.map((i) => menu[i])
  const link = (i: number, hint?: string) => (
    <Line key={i} icon={menu[i][1]} label={menu[i][0]} onClick={() => go(i)}>
      {hint}
    </Line>
  )
  const planActions = (
    <>
      {renewable && (
        <button className="primary" onClick={() => buy({ product: plan })}>
          <RotateCw />
          {webText('续费套餐', 'Renew plan')}
        </button>
      )}
      {v?.can_advance && account && (
        <button
          onClick={() =>
            ask({
              period: account.period,
              expires: account.expires,
              reset: account.reset_at,
              at: now(),
              key: key(),
            })
          }
        >
          {webText('开启新周期', 'Start next cycle')}
        </button>
      )}
    </>
  )
  return (
    <Shell
      menu={tabs}
      unread={[homeUnread, 0, 0, 0]}
      index={active}
      select={(i) => go(primary[i])}
      refreshing={loading}
      memberTitle={
        subpage ? (
          <div className="memberSub">
            <button
              type="button"
              className="icon"
              aria-label={webText('返回', 'Back') + source}
              onClick={() => {
                setCoupon(undefined)
                nav.back()
              }}
            >
              <ChevronLeft />
            </button>
            <h1 tabIndex={-1}>{title}</h1>
          </div>
        ) : undefined
      }
      staffTools={
        detail ? null : index === 0 ? (
          <>
            <button
              className="icon memberShortcut"
              aria-label={webText('查看消息', 'View message')}
              aria-description={
                inbox.total ? inbox.total + webText(' 条未读', ' unread') : undefined
              }
              onClick={() => {
                nav.open({ kind: 'inbox' })
                reload()
              }}
            >
              <Bell />
              <UnreadBadge count={inbox.total} />
            </button>
            <button
              className="icon memberShortcut"
              aria-label={copy.support}
              aria-description={chat ? chat + webText(' 条未读', ' unread') : undefined}
              onClick={() => go(7)}
            >
              <Headset />
              <UnreadBadge count={chat} />
            </button>
          </>
        ) : index === 1 ? (
          <button
            className="icon memberShortcut"
            aria-label={webText('优惠券', 'Coupons')}
            aria-description={available ? available + webText(' 张可用', ' available') : undefined}
            onClick={() => go(3)}
          >
            <Ticket />
            {available ? (
              <span className="memberUnread">{available > 99 ? '99+' : available}</span>
            ) : null}
          </button>
        ) : null
      }
    >
      {message}
      {v && account && (
        <>
          <div
            className="memberSurface"
            data-service={[2, 6, 8, 11].includes(index) && !detail ? '' : undefined}
            hidden={!!detail && detail.kind !== 'order'}
          >
            {index === 11 && <Traffic />}
            {index === 10 && (
              <div className="stack memberProfile">
                <button
                  className="memberIdentity"
                  onClick={() => go(13)}
                  aria-label={webText('账号信息', 'Account information')}
                >
                  {account.avatar ? (
                    <img
                      alt=""
                      className="accountPicture"
                      src={'data:image/jpeg;base64,' + account.avatar}
                    />
                  ) : (
                    <span className="memberInitial">{account.email.slice(0, 1).toUpperCase()}</span>
                  )}
                  <span>
                    <strong>{webText('账号信息', 'Account information')}</strong>
                    <small>{account.email}</small>
                  </span>
                  <ChevronRight />
                </button>
                <PlanSummary v={v} browse={() => go(1)}>
                  {planActions}
                </PlanSummary>
                <div className="memberServices">
                  <h2>{webText('我的服务', 'My services')}</h2>
                  <Card>
                    {link(2)}
                    {link(6)}
                    {link(11)}
                    {link(4, money(v.wallet.balance))}
                    {link(8)}
                    {link(12)}
                  </Card>
                </div>
                <div className="memberExtras">
                  <Card>{link(14)}</Card>
                  <button className="memberAbout ghost" onClick={() => go(16)}>
                    {webText('关于快猫', 'About FastCat')}{' '}
                  </button>
                </div>
              </div>
            )}
            {index === 12 && (
              <div className="stack">
                <Card>
                  <RedeemGift
                    done={(message) => {
                      if (!nav.active()) return
                      go(22)
                      notify(message)
                    }}
                  />
                </Card>
                <Card>{link(22)}</Card>
              </div>
            )}
            {index === 13 && <AccountInfo v={v} exit={signOut} />}
            {index === 14 && <MemberTools go={go} />}
            {index === 15 && (
              <div className="stack">
                <Card>
                  <InboxPreferences />
                </Card>
                <Card>
                  <InboxBot />
                </Card>
              </div>
            )}
            {index === 16 && <About go={go} />}
            {index === 17 && <ReferralHistory />}
            {index === 18 && <Invitations />}
            {index === 19 && <Ledger commission />}
            {index === 20 && <Withdrawals />}
            {index === 21 && <Ledger />}
            {index === 22 && <GiftHistory />}
            {index === 7 && <Help />}
            {index === 8 && (
              <>
                {guides.message}
                {guides.data && (
                  <GuideDirectory
                    items={guides.data}
                    readGuide={(id) => nav.open({ kind: 'guide', id })}
                  />
                )}
              </>
            )}
            {index === 9 && <Downloads />}
            {index === 0 && (
              <div className="stack memberHome">
                <MemberBulletins open={article} active={!detail} />
                <div className="memberOverview">
                  <PlanSummary v={v} browse={() => go(1)} history={() => go(11)} />
                  <Card
                    title={webText('我的设备', 'My devices')}
                    extra={<button onClick={() => go(6)}>{webText('设备管理', 'Devices')}</button>}
                  >
                    <p>
                      {account.devices === 0
                        ? webText('已用 ' + activeDevices.length + ' 台 · 不限设备', activeDevices.length + ' in use · Unlimited')
                        : webText('已用 ' + activeDevices.length + ' / ' + account.devices + ' 个设备名额', 'Using ' + activeDevices.length + ' / ' + account.devices + ' device slots')}
                    </p>
                    {memberDevices(activeDevices)
                      .slice(0, 2)
                      .map((d) => (
                        <Line
                          key={d.id}
                          label={d.name || webText('未知设备', 'Unknown device')}
                          icon={deviceMeta(d).Icon}
                        >
                          {deviceMeta(d).state} · {deviceMeta(d).platform}
                        </Line>
                      ))}
                    <button className="primary full" onClick={() => go(9)}>
                      <Download />
                      {webText('客户端下载', 'Downloads')}
                    </button>
                  </Card>
                </div>
                <div className="memberOverview">
                  <Card
                    title={webText('最近订单', 'Recent orders')}
                    extra={
                      <button onClick={() => go(2)}>{webText('订单记录', 'Order records')}</button>
                    }
                  >
                    <RecentOrders />
                  </Card>
                  <Card title={webText('常用服务', 'Quick links')}>
                    {link(8)}
                    <Inbox feed={v.marketing} go={go} />
                    <a
                      href={
                        website && website !== location.origin
                          ? otherSite(website) + '#/site'
                          : '#/site'
                      }
                      className="visit-site"
                    >
                      {webText('访问快猫官网', 'Visit FastCat')} <ArrowRight />
                    </a>
                  </Card>
                </div>
                <Highlight items={v.store} buy={buy} />
              </div>
            )}
            {index === 1 && (
              <div className="stack">
                <MemberBulletins store open={article} active={!detail} />
                <div className="shop-options">
                  <p>
                    {webText(
                      '优惠已计入预估价，旧套餐折抵和钱包余额在确认订单时扣除。',
                      'Estimated prices include discounts. Plan credit and wallet funds apply at checkout.',
                    )}
                  </p>
                  <div className="actions">
                    {planActions}
                    <button onClick={() => go(2)}>
                      <ReceiptText />
                      {webText('订单记录', 'Order records')}
                    </button>
                  </div>
                </div>
                <Shop items={v.store} buy={buy} priority={planID} />
              </div>
            )}
            {index === 2 && (
              <Orders
                payment={returnRef}
                open={(id) => nav.open({ kind: 'order', id })}
                detail={detail?.kind === 'order' ? detail.id : undefined}
              />
            )}
            {index === 3 && (
              <div className="stack">
                <Coupons
                  items={v.coupons}
                  use={(item) => {
                    if (item.blocked) {
                      notify(
                        webText(
                          '当前没有符合条件的套餐或周期',
                          'No plans or billing periods match.',
                        ),
                        true,
                      )
                      return
                    }
                    if (item.options?.length) {
                      const x = item.options[0]
                      const product = v.store.find((p) => p.plan === x.plan)
                      if (product && item.options.every((o) => o.plan === x.plan && o.months > 0))
                        buy({ product, months: x.months, coupon: item.id })
                      else setCoupon(item)
                      return
                    }
                    const product = v.store.find((p) => !item.plan || item.plan === p.plan)
                    if (product) buy({ product, coupon: item.id })
                  }}
                />
                {coupon && (
                  <CouponChoices
                    item={coupon}
                    items={v.store}
                    select={buy}
                    close={() => setCoupon(undefined)}
                  />
                )}
              </div>
            )}
            {(index === 4 || index === 5) && (
              <Funds key={index} v={v} buy={buy} go={go} referral={index === 5} />
            )}
            {index === 6 && <Devices v={v} />}
          </div>
          {nav.inboxKey !== undefined && (
            <section
              key={nav.inboxKey}
              hidden={detail?.kind !== 'inbox'}
              className="memberPage memberInbox"
              aria-label={webText('消息中心', 'Messages')}
            >
              <PersonalInbox go={go} {...inbox} openArticle={article} />
            </section>
          )}
          {detail?.kind === 'bulletin' && <BulletinDetail key={detail.id} id={detail.id} />}
          {detail?.kind === 'guide' && (
            <GuideArticle key={detail.id} id={detail.id} source={guides} />
          )}
          {selection && (
            <section className="card memberPage memberConfirmation" aria-label={title}>
              <Checkout
                key={page.key}
                selection={selection}
                coupons={v.coupons}
                resetAt={account.reset_at}
                submitted={nav.submitted}
                done={purchased}
              />
            </section>
          )}
          {advance && (
            <Modal
              title={webText('提前开启新周期？', 'Start the next cycle now?')}
              locked={busy}
              close={() => ask(undefined)}
            >
              <p>
                {webText(
                  '立即恢复新周期的套餐流量，无需额外付费。放弃本期剩余时间，套餐到期日同步提前。',
                  'Restore your full data allowance now at no extra charge. You give up the remaining days in this cycle, so your plan will expire earlier.',
                )}
              </p>
              <Line label={webText('原定重置时间', 'Original reset date')}>
                {timestamp(advance.reset)}
              </Line>
              <Line label={webText('原到期时间', 'Previous expiry date')}>
                {timestamp(advance.expires)}
              </Line>
              {v.can_advance &&
              advance.period === account.period &&
              advance.reset === account.reset_at &&
              advance.expires === account.expires &&
              advance.reset > now() ? (
                <>
                  <Line label={webText('预计提前至', 'New estimated expiry')}>
                    {timestamp(advance.expires - (advance.reset - advance.at))}
                  </Line>
                  <small>
                    {webText(
                      '根据当前时间估算，实际到期时间以确认时为准。',
                      'This estimate is based on the current time. The final date is calculated when you confirm.',
                    )}
                  </small>
                  <button
                    className="danger"
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        await api.request('/v1/account/advance', {
                          key: advance.key,
                          period: advance.period,
                        })
                        ask(undefined)
                        reload()
                        notify(
                          webText(
                            '已开启新周期，套餐到期时间已调整',
                            'New cycle started. Your expiry date has changed.',
                          ),
                        )
                      })
                    }
                  >
                    {webText('确认开启', 'Start cycle')}
                  </button>
                </>
              ) : (
                <p role="alert">
                  {webText(
                    '套餐或周期已变化，请关闭后重新确认。',
                    'Your plan or cycle changed. Close this window and review again.',
                  )}
                </p>
              )}
            </Modal>
          )}
        </>
      )}
    </Shell>
  )
}

function PlanSummary({
  v,
  browse,
  history,
  children,
}: {
  v: WebOverview
  browse: () => void
  history?: () => void
  children?: ReactNode
}) {
  const { account, summary } = v
  const plan = v.store.find((p) => p.plan === account.plan)
  const permanent = account.expires === 253402271999
  const active = summary?.active ?? account.expires > now()
  const used = Math.max(0, account.used)
  const remaining = Math.max(0, account.quota - used)
  const percent =
    account.quota > 0 ? Math.floor((100 * Math.min(used, account.quota)) / account.quota) : 0
  const reset = active && account.reset_at > now() && account.reset_at < account.expires
  const formatExpiry = new Date(account.expires * 1000).toLocaleString(webLocale, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
  const days = summary?.days ?? Math.max(0, Math.ceil((account.expires - now()) / 86400))
  return (
    <section
      className="card planSummary memberPlan"
      aria-label={webText('当前套餐', 'Current plan')}
    >
      {account.expires > 0 ? (
        <>
          <header>
            <h2>
              {localized(account.plan_name, account.plan_name_en) ||
                localized(plan?.name, plan?.name_en) ||
                webText('当前套餐', 'Current plan')}
            </h2>
            <span className={active && !summary?.soon ? 'success' : 'danger'}>
              {permanent ? webText('长期有效', 'No expiration') : active
                ? webText('剩余 ', 'Remaining ') + days + webText(' 天', ' days')
                : webText('套餐已到期', 'Plan expired')}
            </span>
          </header>
          <div className="planDates">
            {!permanent && <span>
              {formatExpiry} {webText('到期', ' expiry')}
            </span>}
            {reset && (
              <span>
                {at(account.reset_at)} {webText('重置流量', 'Reset data')}
              </span>
            )}
          </div>
          {account.quota > 0 && (
            <>
              <div
                className="meterBar"
                data-status={percent === 100 ? 'full' : percent >= 90 ? 'warn' : undefined}
              >
                <progress
                  aria-label={webText('已用流量', 'Data used')}
                  value={Math.min(account.quota, used)}
                  max={account.quota}
                />
                <b>{percent}%</b>
              </div>
              <div className="memberMeter">
                <span>
                  {webText('已用流量', 'Data used')} <strong>{bytes(used)}</strong>
                </span>
                <span>
                  {webText('总流量', 'Total data')} {bytes(account.quota)}
                </span>
              </div>
            </>
          )}
          {!history && (
            <div className="planDates">
              {account.quota > 0 && (
                <span>
                  {webText('剩余流量', 'Data remaining')} {bytes(remaining)}
                </span>
              )}
              <span>
                {webText('单设备带宽', 'Bandwidth per device')} {bandwidth(account.bandwidth_mbps)}
              </span>
            </div>
          )}
        </>
      ) : (
        <>
          <h2>{webText('尚未开通套餐', 'No active plan')}</h2>
          <p>{webText('选择你的套餐', 'Choose your plan')}</p>
        </>
      )}
      <div className="actions">
        {children}
        {!active && (history !== undefined || !summary?.renew || !plan) && (
          <button className="primary" onClick={browse}>
            <ShoppingBag />
            {copy.plans}
          </button>
        )}
        {history && (
          <button onClick={history}>
            <ChartNoAxesCombined />
            {webText('流量明细', 'Traffic details')}
          </button>
        )}
      </div>
    </section>
  )
}

function MemberTools({ go }: { go: (i: number) => void }) {
  return (
    <div className="stack">
      <Card title={webText('外观', 'Appearance')}>
        <ThemePicker />
        <Line label={webText('界面语言', 'Language')}>
          <LanguagePicker />
        </Line>
      </Card>
      <Card title={webText('其他', 'Other')}>
        <Line
          icon={Bell}
          label={webText('通知偏好', 'Notification settings')}
          onClick={() => go(15)}
        />
        <Line icon={MonitorCog} label={webText('客户端下载', 'Downloads')} onClick={() => go(9)} />
        <Line icon={Info} label={webText('关于', 'About')} onClick={() => go(16)} />
      </Card>
    </div>
  )
}

function About({ go }: { go: (i: number) => void }) {
  const { features } = useApp()
  return (
    <div className="stack">
      <div className="memberAboutBrand">
        <Brand />
        <h2>{brandName}</h2>
      </div>
      <Card>
        <Line
          icon={Download}
          label={webText('客户端版本与下载', 'App versions and downloads')}
          onClick={() => go(9)}
        />
        <Line icon={BookOpen} label={webText('使用文档', 'User guide')} onClick={() => go(8)} />
      </Card>
      <LegalLinks features={features} />
    </div>
  )
}

function Ledger({ commission = false }: { commission?: boolean }) {
  const { data, message } = useLoad<Entry[]>('/v1/wallet/history')
  const entries = data?.filter((row) => row.pocket === (commission ? 'commission' : 'balance'))
  return (
    <Card>
      {message ??
        (entries?.length ? (
          entries.map((x, i) => (
            <Line key={i} label={label(x.event) + ' · ' + at(x.created)}>
              {money(x.change)}
            </Line>
          ))
        ) : (
          <Empty>{webText('暂无记录', 'No records yet')}</Empty>
        ))}
    </Card>
  )
}

function Withdrawals() {
  const { data, message } = useLoad<Withdrawal[]>('/v1/wallet/withdrawals')
  return (
    <Card>
      {message ??
        (data?.length ? (
          data.map((x) => (
            <Line key={x.id} label={at(x.created)}>
              {money(x.amount)} · {label(x.state)}
            </Line>
          ))
        ) : (
          <Empty>{webText('暂无提现记录', 'No withdrawals yet')}</Empty>
        ))}
    </Card>
  )
}

function removedDevice(d: Device) {
  return d.state === 'removed' || d.session_state === 'expired' || d.session_state === 'signed_out'
}

function activeMemberDevices(devices: Device[]) {
  return devices.filter((d) => !removedDevice(d))
}

function onlineDevice(d: Device) {
  return d.state === 'online' || d.vpn_state === 'online'
}

function deviceMeta(d: Device) {
  const platform = d.platform || ''
  const Icon = ['ios', 'android'].includes(platform)
    ? Smartphone
    : platform === 'tvos'
      ? Tv
      : platform === 'macos'
        ? Laptop
        : Monitor
  const names: Record<string, string> = {
    ios: 'iOS',
    android: 'Android',
    tvos: 'tvOS',
    macos: 'macOS',
    windows: 'Windows',
    linux: 'Linux',
  }
  const state =
    removedDevice(d)
      ? webText('已移除', 'Removed')
      : onlineDevice(d)
        ? webText('在线', 'Online')
        : webText('离线', 'Offline')
  return { Icon, platform: names[platform] || webText('未知平台', 'Unknown platform'), state }
}

function removalSource(d: Device) {
  const labels: Record<string, string> = {
    idle: webText('自动移除', 'Automatic removal'),
    expired: webText('登录过期', 'Sign-in expired'),
    logout: webText('退出登录', 'Signed out'),
    member: webText('用户移除', 'Removed by user'),
    admin: webText('管理员移除', 'Removed by administrator'),
    account: webText('账号变更', 'Account change'),
  }
  return labels[d.removed_by || '']
}

function deviceName(d: Device) {
  const name = d.name?.trim()
  if (d.platform?.toLowerCase() === 'ios' && (!name || name.toLowerCase() === 'ios'))
    return webText('苹果移动设备', 'Apple mobile device')
  return name || webText('未知设备', 'Unknown device')
}

function DeviceRow({ device: d, remove }: { device: Device; remove?: () => void }) {
  const expired = d.session_state === 'expired' || d.removed_by === 'expired'
  const status = !remove
    ? expired
      ? webText('已过期', 'Expired')
      : webText('已移除', 'Removed')
    : onlineDevice(d)
      ? webText('在线', 'Online')
      : webText('离线占用', 'Offline, using slot')
  const region = [localized(d.location, d.location_en), localized(d.isp,d.isp_en)].filter(Boolean).join(' · ')
  return (
    <article className="fcCard memberDevice">
      <div className="memberDeviceHeading">
        <strong>{deviceName(d)}</strong>
        <span
          className={
            'fcPill ' +
            (!remove ? (expired ? 'info' : 'bad') : onlineDevice(d) ? 'good' : 'warn')
          }
        >
          {status}
        </span>
        {remove && (
          <button
            className="fcRemove"
            type="button"
            onClick={remove}
            aria-label={webText('移除 ', 'Remove ') + deviceName(d) + ' #' + d.id.slice(-8)}
          >
            <ServiceIcon name="delete_outline" />
          </button>
        )}
      </div>
      <div className="fcChips">
        <span>
          <ServiceIcon name="phone_android_outlined" size={14} />
          {d.platform?deviceMeta(d).platform:webText('未知', 'Unknown')}
        </span>
        <span>
          <ServiceIcon name="monitor_heart_outlined" size={14} />
          {d.version ? d.version+(d.build?' ('+d.build+')':'') :webText('未知版本', 'Unknown version')}
        </span>
      </div>
      <div className="fcChips">
        <span>
          <ServiceIcon name="schedule_outlined" size={14} />
          {webText('最后在线', 'Last online')} {serviceDate(d.last_online || d.last_seen)}
        </span>
      </div>
      {d.id && (
        <small>
          {webText('设备标识', 'Device ID')}: {d.id}
        </small>
      )}
      {d.os_version && (
        <small>
          {webText('系统版本', 'OS Version')}: {d.os_version}
        </small>
      )}
      {region && (
        <small>
          {webText('归属地', 'Location')}: {region}
        </small>
      )}
      {!!d.removed_at && (
        <small>
          {webText('移除时间', 'Revoked at')}: {serviceDate(d.removed_at)}
        </small>
      )}
      {removalSource(d) && (
        <small>
          {webText('移除来源', 'Revoked by')}: {removalSource(d)}
        </small>
      )}
      {d.current && <strong className="fcCurrent">{webText('当前设备', 'Current device')}</strong>}
    </article>
  )
}

function memberDevices(devices: Device[]) {
  return [...devices].sort(
    (a, b) =>
      Number(!!b.current) - Number(!!a.current) ||
      Number(onlineDevice(b)) - Number(onlineDevice(a)) ||
      (b.last_online || b.last_seen || 0) - (a.last_online || a.last_seen || 0) ||
      a.id.localeCompare(b.id),
  )
}

function Devices({ v }: { v: WebOverview }) {
  const { api, notify, reload, signOut } = useApp()
  const { busy, run } = useTask()
  const [target, remove] = useState<Device>()
  const rows = memberDevices(activeMemberDevices(v.devices))
  const removed = [...(v.removed_devices ?? []), ...v.devices.filter(removedDevice)]
    .sort((a, b) => (b.removed_at || 0) - (a.removed_at || 0))
  const limit = v.account.devices
  return (
    <div className="fcService fcDevices">
      <section className="fcCard fcDeviceIntro">
        <span>
          <ServiceIcon name="devices_outlined" />
        </span>
        <div>
          <strong>{webText('当前设备', 'Current device')}</strong>
          <small>
            {limit === 0
              ? webText('已用 ' + rows.length + ' 台 · 不限设备', rows.length + ' in use · Unlimited')
              : webText('活跃 ' + rows.length + ' 台 · 限额 ' + limit, rows.length + ' active · Limit ' + limit)}
          </small>
          <small>
            {webText(
              '离线超过30天的设备会被自动移除',
              'Devices offline for more than 30 days will be automatically removed.',
            )}
          </small>
        </div>
      </section>
      {rows.map((d) => (
        <DeviceRow key={d.id} device={d} remove={() => remove(d)} />
      ))}
      {!rows.length && !removed.length && (
        <NoRecords name="devices_other_outlined">
          <strong>{webText('暂无设备记录', 'No device records')}</strong>
          <span>
            {webText(
              '登录过的设备会显示在这里，方便你随时移除。',
              'Devices you sign in on appear here so you can remove them at any time.',
            )}
          </span>
        </NoRecords>
      )}
      {removed.length > 0 && (
        <details className="fcCard memberDeviceHistory">
          <summary>
            <span>
              <ServiceIcon name="history_outlined" size={20} />
              {webText('历史设备', 'History')} <b>{removed.length}</b>
            </span>
            <small>
              {webText(
                '仅保留 90 天内的移除记录，超期设备将自动清理',
                'Only removal records within 90 days are kept. Older records will be automatically cleaned up.',
              )}
            </small>
            <ServiceIcon name="chevron_right" />
          </summary>
          {removed.map((d) => (
            <DeviceRow key={d.id} device={d} />
          ))}
        </details>
      )}
      {[...rows,...removed].some(d=>d.located_at)&&
       <small className="fcFoot"><a href="https://db-ip.com/" target="_blank" rel="noreferrer">IP by DB-IP</a></small>}
      {target && (
        <Modal
          title={webText('移除设备', 'Remove device')}
          close={() => remove(undefined)}
          locked={busy}
        >
          <p>
            {target.current
              ? webText(
                  '这台设备是当前登录设备，移除后会立即退出登录。',
                  'This is your current device. Removing it will log you out immediately.',
                )
              : webText('移除', 'Remove') + ' "' + deviceName(target) + '"?'}
          </p>
          <div className="actions">
            <button disabled={busy} onClick={() => remove(undefined)}>
              {webText('取消', 'Cancel')}
            </button>
            <button
              disabled={busy || !target.id}
              className="danger"
              onClick={() =>
                run(async () => {
                  await api.request(
                    '/v1/devices/' + encodeURIComponent(target.id),
                    undefined,
                    'DELETE',
                  )
                  remove(undefined)
                  if (target.current) {
                    // DELETE has already revoked the device session.
                    api.clear()
                    signOut()
                    return
                  }
                  reload()
                  notify(webText('设备已移除', 'Device removed'))
                })
              }
            >
              {webText('移除', 'Remove')}
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}

function AccountInfo({ v, exit }: { v: WebOverview; exit: () => void }) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [edit, show] = useState(false)
  const [identity, setIdentity] = useState<'avatar' | 'email' | 'close'>()
  const [logout, confirmLogout] = useState(false)
  return (
    <div className="stack">
      <Card title={webText('账户安全', 'Account security')}>
        <Line
          label={webText('更换头像', 'Change profile picture')}
          icon={UserRound}
          onClick={() => setIdentity('avatar')}
        >
          {v.account.avatar ? (
            <img
              alt={webText('账户头像', 'Profile picture')}
              className="accountPicture"
              src={'data:image/jpeg;base64,' + v.account.avatar}
            />
          ) : (
            webText('默认头像', 'Default picture')
          )}
        </Line>
        <Line
          label={webText('修改邮箱', 'Change email')}
          icon={Mail}
          onClick={() => setIdentity('email')}
        >
          {v.account.email}
        </Line>
        <Line
          label={webText('修改密码', 'Change password')}
          icon={KeyRound}
          onClick={() => show(true)}
        />
      </Card>
      <div className="accountExit">
        <button onClick={() => confirmLogout(true)}>
          <LogOut />
          {webText('退出登录', 'Sign out')}
        </button>
        <button className="danger" onClick={() => setIdentity('close')}>
          <UserRoundX />
          {webText('注销账户', 'Close account')}
        </button>
      </div>
      {logout && (
        <Modal title={webText('退出登录？', 'Sign out?')} close={() => confirmLogout(false)}>
          <p>
            {webText(
              '仅退出当前网页，已登录的客户端不受影响。',
              'This only signs you out of the website. Your apps will stay signed in.',
            )}
          </p>
          <div className="actions">
            <button onClick={() => confirmLogout(false)}>{webText('取消', 'Cancel')}</button>
            <button className="danger" data-sign-out="" onClick={exit}>
              {webText('退出登录', 'Sign out')}
            </button>
          </div>
        </Modal>
      )}
      {identity === 'email' && (
        <VerifyIdentity purpose="email" close={() => setIdentity(undefined)} />
      )}
      {identity === 'avatar' && (
        <AvatarEditor current={v.account.avatar} close={() => setIdentity(undefined)} />
      )}
      {identity === 'close' && (
        <Modal
          title={webText('注销账户', 'Close account')}
          close={() => setIdentity(undefined)}
          locked={busy}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/account/close', {
                password: String(f.get('password')),
                confirm: f.has('confirm'),
              })
              api.clear()
              exit()
              notify(webText('账户已注销', 'Account closed'))
            })}
          >
            <p>
              {webText(
                '注销后无法恢复，剩余套餐权益失效。系统会移除登录邮箱和头像，保留交易、审计及服务记录。',
                'Closing your account is permanent. You will lose any remaining benefits. Your email and photo will be removed. Transaction, audit and service records will be retained.',
              )}
            </p>
            <label>
              {webText('当前密码', 'Current password')}{' '}
              <input name="password" type="password" autoComplete="current-password" required />
            </label>
            <label className="check">
              <input name="confirm" type="checkbox" required />
              {webText(
                '我已了解，确认永久注销',
                'I understand and want to close my account permanently.',
              )}
            </label>
            <button className="danger" disabled={busy}>
              {webText('确认注销', 'Close permanently')}
            </button>
          </form>
        </Modal>
      )}
      {edit && (
        <Modal
          title={webText('修改密码', 'Change password')}
          close={() => show(false)}
          locked={busy}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const old = String(f.get('old')),
                next = String(f.get('next'))
              if (old === next) throw new Fault('invalid_input')
              try {
                await api.request('/v1/auth/password', { old, new: next })
              } catch (e) {
                if (e instanceof Fault && e.code === 'unauthorized') {
                  notify(webText('请检查当前密码', 'Check your current password.'), true)
                  return
                }
                throw e
              }
              api.clear()
              exit()
              notify(webText('密码已更新，请重新登录', 'Password changed. Sign in again.'))
            })}
          >
            <label>
              {webText('当前密码', 'Current password')}{' '}
              <input type="password" name="old" autoComplete="current-password" required />
            </label>
            <label>
              {webText('新密码', 'New password')}{' '}
              <input
                type="password"
                name="next"
                autoComplete="new-password"
                placeholder={webText('至少 10 个字符', 'At least 10 characters')}
                minLength={10}
                required
              />
            </label>
            <p className="muted">
              {webText(
                '修改密码后，所有设备都需要重新登录。',
                'Changing your password signs you out on every device.',
              )}
            </p>
            <button className="primary" disabled={busy}>
              {webText('修改密码', 'Change password')}
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
const names = {
  withdraw: webText('申请提现', 'Withdraw'),
  transfer: webText('划转到钱包', 'Transfer to wallet'),
  deposit: webText('充值', 'Top up'),
}
type Op = keyof typeof names
function Funds({
  v,
  buy,
  referral,
  go,
}: {
  go: (i: number) => void
  v: WebOverview
  buy: (o: Selection) => void
  referral: boolean
}) {
  const { api, notify, reload } = useApp()
  const w = v.wallet
  const [review, check] = useState<{ amount: number; destination: string }>()
  const [op, change] = useState<Op>()
  const [id, next] = useState(key)
  const { submit, busy } = useTask()
  const open = (v: Op) => {
    next(key())
    check(undefined)
    change(v)
  }
  return (
    <div className={referral ? 'stack memberReferral' : 'stack'}>
      {referral && <InviteCard key={w.invite_code + String(w.invite_disabled)} v={v} />}
      <Card
        title={
          referral
            ? webText('可用佣金', 'Available commission')
            : webText('可用余额', 'Available balance')
        }
      >
        <strong className="value">{money(referral ? w.commission : w.balance)}</strong>
        {referral && (
          <>
            <ReferralTerms w={w} />
            <Line label={webText('待结算', 'Pending')}>{money(w.pending_commission || 0)}</Line>
            {!!w.commission_debt && (
              <Line label={webText('退款待抵扣', 'Refund offset due')}>
                {money(w.commission_debt)}
              </Line>
            )}
            {!w.invitation?.no_withdrawal && !!w.invitation?.min_withdrawal && (
              <small>
                {webText('最低提现', 'Minimum withdrawal')} {money(w.invitation.min_withdrawal)}
              </small>
            )}
          </>
        )}
        <div className="actions">
          {referral ? (
            <>
              {!w.invitation?.no_transfer && (
                <button
                  disabled={!w.commission}
                  className="primary"
                  onClick={() => open('transfer')}
                >
                  {webText('划转到钱包', 'Transfer to wallet')} <ArrowRight />
                </button>
              )}
              {!w.invitation?.no_withdrawal && (
                <button
                  disabled={!w.commission || w.commission < (w.invitation?.min_withdrawal || 0)}
                  onClick={() => open('withdraw')}
                >
                  {webText('申请提现', 'Withdraw')}
                </button>
              )}
            </>
          ) : (
            <>
              <button className="primary" onClick={() => open('deposit')}>
                {webText('充值', 'Top up')} <ChevronRight />
              </button>
            </>
          )}
        </div>
      </Card>
      <Card>
        {(referral ? [17, 18, 19, 20] : [21]).map((i) => (
          <Line key={i} icon={menu[i][1]} label={menu[i][0]} onClick={() => go(i)} />
        ))}
      </Card>
      {op && (
        <Modal title={names[op]} close={() => change(undefined)} locked={busy}>
          <form
            className="stack"
            onChange={() => {
              next(key())
              check(undefined)
            }}
            onSubmit={submit(async (f) => {
              const amount = cents(field(f, 'amount'))
              if (!amount) throw new Fault('invalid_input')
              if (op === 'deposit') {
                change(undefined)
                buy({ deposit: amount })
                return
              }
              const destination =
                op === 'withdraw' ? field(f, 'destination') : webText('钱包余额', 'Wallet balance')
              if (!destination || amount > w.commission) throw new Fault('invalid_input')
              if (!review || review.amount !== amount || review.destination !== destination) {
                check({ amount, destination })
                return
              }
              await api.request('/v1/wallet/' + op, {
                key: id,
                amount,
                ...(op === 'withdraw'
                  ? { method: 'manual', destination: field(f, 'destination') }
                  : {}),
              })
              change(undefined)
              reload()
              notify(
                op === 'withdraw'
                  ? webText('申请已提交', 'Request submitted')
                  : webText('钱包已更新', 'Wallet updated'),
              )
            })}
          >
            <label>
              {webText('金额（元）', 'Amount (CNY)')}{' '}
              <input
                type="number"
                min={
                  op === 'withdraw' ? Math.max(1, w.invitation?.min_withdrawal || 0) / 100 : 0.01
                }
                max={referral ? w.commission / 100 : 1000000}
                step=".01"
                name="amount"
                inputMode="decimal"
                required
              />
            </label>
            {op === 'withdraw' && (
              <>
                <Line label={webText('提现方式', 'Withdrawal method')}>
                  {webText('人工审核', 'Manual review')}
                </Line>
                <label>
                  {webText('收款账号', 'Payout account')}{' '}
                  <input name="destination" autoComplete="off" required maxLength={200} />
                </label>
              </>
            )}
            {review && (
              <div role="status" className="transfer-check">
                <Line label={webText('本次金额', 'Amount')}>{money(review.amount)}</Line>
                <Line
                  label={
                    op === 'withdraw'
                      ? webText('收款账号', 'Payout account')
                      : webText('转入', 'Transfer to')
                  }
                >
                  {review.destination}
                </Line>
              </div>
            )}
            <button className="primary" disabled={busy}>
              {review
                ? op === 'withdraw'
                  ? webText('确认提现', 'Confirm withdrawal')
                  : webText('确认划转', 'Confirm transfer')
                : names[op]}
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}

function AvatarEditor({ current, close }: { current?: string; close: () => void }) {
  const { api, reload, notify } = useApp()
  const { busy, run } = useTask()
  const [photo, set] = useState<string>()
  const save = (image: string) =>
    run(async () => {
      await api.request('/v1/account/avatar', { image })
      reload()
      close()
      notify(webText('头像已更新', 'Photo updated'))
    })
  return (
    <Modal title={webText('更换头像', 'Change profile picture')} close={close} locked={busy}>
      <div className="stack">
        <label>
          {webText('选择照片', 'Choose a photo')}{' '}
          <input
            type="file"
            accept="image/png,image/jpeg"
            disabled={busy}
            onChange={(e) => {
              const file = e.target.files?.[0]
              set(undefined)
              if (!file) return
              run(async () => {
                if (
                  file.size > 10 * 1024 * 1024 ||
                  !['image/jpeg', 'image/png'].includes(file.type)
                ) {
                  notify(
                    webText(
                      '请选择 10 MB 以内的 JPG 或 PNG 图片',
                      'Choose a JPG or PNG file up to 10 MB.',
                    ),
                    true,
                  )
                  return
                }
                const img = await createImageBitmap(file)
                try {
                  const canvas = document.createElement('canvas')
                  canvas.width = canvas.height = 320
                  const ctx = canvas.getContext('2d')!
                  ctx.fillStyle = '#fff'
                  ctx.fillRect(0, 0, 320, 320)
                  const n = Math.min(img.width, img.height)
                  ctx.drawImage(
                    img,
                    (img.width - n) / 2,
                    (img.height - n) / 2,
                    n,
                    n,
                    0,
                    0,
                    320,
                    320,
                  )
                  set(canvas.toDataURL('image/jpeg', 0.9).split(',')[1])
                } finally {
                  img.close()
                }
              })
            }}
          />
        </label>
        {photo && (
          <img
            alt={webText('头像预览', 'Preview photo')}
            width={120}
            height={120}
            className="avatarDraft"
            src={'data:image/jpeg;base64,' + photo}
          />
        )}
        <button className="primary" disabled={busy || !photo} onClick={() => photo && save(photo)}>
          {webText('保存头像', 'Save photo')}
        </button>
        {current && (
          <button disabled={busy} onClick={() => save('')}>
            {webText('恢复默认头像', 'Restore default picture')}
          </button>
        )}
      </div>
    </Modal>
  )
}

function InviteCard({ v }: { v: WebOverview }) {
  const w = v.wallet
  const requestCopy = useMemberCopy()
  const [copyManually, fallback] = useState('')
  const [shareUnavailable, disableShare] = useState(false)
  const canShare = !shareUnavailable && typeof navigator.share === 'function'
  const link =
    v.invite_url || location.origin + '/#/register?invite=' + encodeURIComponent(w.invite_code)
  async function shareLink() {
    try {
      await navigator.share({ title: brandName, url: link })
    } catch (error) {
      // Cancelling the system share sheet must not change the clipboard.
      if (error instanceof DOMException && error.name === 'AbortError') return
      disableShare(true)
      fallback(link)
    }
  }
  function copy(text: string, message: string) {
    return requestCopy(text, message, copyFeedback.failed, fallback)
  }
  return (
    <Card title={webText('我的邀请码', 'My invite code')}>
      <div className="invite-tools">
        <strong className="invite">
          {w.invite_disabled
            ? webText('邀请已暂停', 'Invitations paused')
            : w.invite_code || webText('暂未生成', 'Not generated')}
        </strong>
        {!!w.invite_code && !w.invite_disabled && (
          <div className="actions">
            <button onClick={() => void copy(w.invite_code, copyFeedback.code)}>
              <Copy />
              {webText('复制邀请码', 'Copy invite code')}
            </button>
            {canShare ? (
              <button onClick={() => void shareLink()}>
                <Share2 />
                {webText('分享邀请链接', 'Share invite link')}
              </button>
            ) : (
              <button onClick={() => void copy(link, copyFeedback.link)}>
                <Link2 />
                {webText('复制邀请链接', 'Copy invite link')}
              </button>
            )}
          </div>
        )}
      </div>
      {copyManually && (
        <label>
          {webText('请手动复制', 'Copy the link manually')}{' '}
          <input readOnly value={copyManually} onFocus={(e) => e.target.select()} />
        </label>
      )}
      <InvitationStats v={v} />
    </Card>
  )
}
function InvitationStats({ v }: { v: WebOverview }) {
  const w = v.wallet
  const [show, explain] = useState(false)
  return (
    <div className="invitationStats">
      <Line label={webText('已邀请', 'Invited')}>
        {w.invited} {webText('人', ' people')}
      </Line>
      <div className="invite-valid line">
        <button onClick={() => explain(!show)} type="button" aria-expanded={show}>
          {webText('有效邀请', 'Qualified referrals')} <CircleHelp />
        </button>
        <span className="right">
          {w.valid} {webText('人', ' people')}
        </span>
      </div>
      {show && (
        <p className="invite-tip">
          {webText(
            '好友有实际新增消费的已付套餐订单，且退款后仍有正额消费时，计为有效邀请。每人只计一次，实际到账金额请查看佣金明细。',
            'Each friend counts once after a paid plan purchase with a positive net payment after refunds. See your commission history for the amount credited.',
          )}
        </p>
      )}
      <Line label={webText('返佣比例', 'Commission rate')}>{w.referral_bp / 100}%</Line>
    </div>
  )
}
function Invitations() {
  const [page, select] = useState(1)
  const { data, loading, message } = useQuery<InvitePage>('/v1/wallet/invites', { page })
  return (
    <Card title={webText('邀请记录', 'Invitation history')}>
      {message}
      {data && (
        <>
          {data.items.length === 0 && (
            <Empty>{webText('暂无邀请记录', 'No invitations yet')}</Empty>
          )}
          {data.items.map((v, i) => (
            <div className="invite-line" key={page + '-' + i}>
              <div>
                {v.closed ? webText('已注销用户', 'Closed account') : v.email}
                {!!v.registered && <small>{at(v.registered)}</small>}
              </div>
              <span className={v.valid ? 'success' : 'pending-invite'}>
                {v.valid
                  ? webText('有效邀请', 'Qualified referrals')
                  : webText('待首购', 'Pending')}
              </span>
            </div>
          ))}
          {(page > 1 || data.more) && (
            <footer>
              <button disabled={loading || page === 1} onClick={() => select(page - 1)}>
                {webText('上一页', 'Previous')}
              </button>
              <small>
                {webText('第', 'Page ')} {page} {webText('页', '')}
              </small>
              <button disabled={loading || !data.more} onClick={() => select(page + 1)}>
                {webText('下一页', 'Next')}
              </button>
            </footer>
          )}
        </>
      )}
    </Card>
  )
}

function RecentOrders() {
  const { data, message, loading } = useLoad<Order[]>('/v1/orders')
  if (message) return message
  if (loading) return <p role="status">{webText('正在读取订单…', 'Loading order…')}</p>
  if (!data?.length) return <p>{webText('暂无订单', 'No orders')}</p>
  return (
    <>
      {data.slice(0, 2).map((o) => (
        <Line
          key={o.id}
          label={localized(o.quote.plan_name, o.quote.plan_name_en) || label(o.quote.action)}
          icon={ReceiptText}
        >
          {label(o.state)} · {money(o.quote.final)}
        </Line>
      ))}
    </>
  )
}
