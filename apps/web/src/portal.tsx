import { copy } from './brand'
import {
  useMarketingUpdates,
  Inbox,
  CouponChoices,
  ReferralHistory,
  ReferralTerms,
} from './member-offers'
import { useMemberInbox, PersonalInbox, InboxPreferences, InboxBot } from './notification-inbox'
import { GiftHistory, RedeemGift } from './gift-view'
import { useState } from 'react'
import {
  ArrowRight,
  Headset,
  Download,
  CircleHelp,
  Link2,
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
  Trash2,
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
  useGo,
  useLoad,
  useQuery,
  useTask,
} from './ui'
import type { Screen } from './ui'
import { Help, useSupportUnread } from './chat'
import { MemberBulletins } from './bulletins'
import { timestamp, Library } from './operators'
import { Downloads } from './downloads'
const menu: Screen[] = [
  [copy.home, House],
  [copy.store, ShoppingBag],
  [copy.orders, ReceiptText],
  ['优惠券', Ticket],
  ['钱包', Wallet],
  [copy.invite, UsersRound],
  ['设备与账户', MonitorSmartphone],
  [copy.support, Headset],
  ['文档', BookOpen],
  ['客户端下载', Download],
  [copy.account, CircleUserRound],
]

export function Portal({ tab, planID, payment }: { tab: string; planID?: string; payment?: string }) {
  const [returnRef, clearReturn] = useState(payment)
  const { data: v, message, loading } = useLoad<WebOverview>('/v1/web/overview')
  const { reload, notify, signOut, api, features } = useApp()
  const website = features.entry?.website
  const initial: Record<string, string> = {
    account: '设备与账户',
    orders: copy.orders,
    shop: copy.store,
    help: copy.support,
    downloads: '客户端下载',
  }
  const { index, select } = useGo(menu, initial[tab])
  function navigate(i: number) {
    clearReturn(undefined)
    if (tab) history.replaceState(history.state, '', '#/member')
    select(i)
  }
  const [selection, buy] = useState<Selection>()
  const [coupon, setCoupon] = useState<WalletCoupon>()
  useMarketingUpdates(v?.marketing?.version)
  const [advance, ask] = useState(false)
  const { busy, run } = useTask()
  const plan = v?.store.find((p) => p.plan === v.account.plan)
  const go = (i: number) => {
    navigate(i)
    setCoupon(undefined)
  }
  function purchased() {
    buy(undefined)
    setCoupon(undefined)
    reload()
    navigate(2)
    notify('订单已更新')
  }
  const account = v?.account
  const renewable = plan && account && (v?.summary?.renew ?? (plan.renewable && account.expires > now()))
  const available = v?.coupons.filter((x) => x.state === 'available' && !x.blocked).length
  const chat = useSupportUnread()
  const inbox = useMemberInbox()
  const counts = inbox.summary?.unreadByTab
  const assigned = (counts?.store || 0) + (counts?.invite || 0) + (counts?.profile || 0)
  const home = Math.max(0, (inbox.summary?.unread || 0) - assigned) + (inbox.summary?.rewards ? 0 : v?.marketing?.unread || 0)
  const primary = [0, 1, 5, 10]
  const active = primary.includes(index) ? primary.indexOf(index) : 3
  const tabs = primary.map((i) => menu[i])
  return (
    <Shell
      menu={tabs}
      unread={[home, counts?.store || 0, counts?.invite || 0, (counts?.profile || 0) + chat]}
      index={active}
      select={(i) => go(primary[i])}
      refreshing={loading}
      staffTools={
        <button className="icon" aria-label="客户端下载" onClick={() => go(9)}>
          <Download />
        </button>
      }
    >
      {!primary.includes(index) && (
        <header className="memberSub">
          <button onClick={() => go(10)}>返回我的</button>
          <h2>{menu[index][0]}</h2>
        </header>
      )}
      {message}
      {v && account && (
        <>
          {index === 10 && (
            <div className="stack">
              <Card title="账号信息">
                <strong style={{ overflowWrap: 'anywhere' }}>{account.email}</strong>
                <Line icon={menu[6][1]} label={menu[6][0]} onClick={() => go(6)} />
              </Card>
              <Card title="我的服务">
                {[4, 2, 3, 8].map((i) => (
                  <Line key={i} icon={menu[i][1]} label={menu[i][0]} onClick={() => go(i)} />
                ))}
              </Card>
              <PersonalInbox go={go} {...inbox} />
              <Card title="帮助与支持">
                <Line icon={menu[7][1]} label={menu[7][0]} onClick={() => go(7)}>
                  <UnreadBadge count={chat} />
                </Line>
              </Card>
            </div>
          )}
          {index === 7 && <Help />}
          {index === 8 && <Library />}
          {index === 9 && <Downloads />}
          {index === 0 && (
            <div className="stack">
              <MemberBulletins />

              <section className="membership memberPlan">
                <header>
                  <span>当前套餐</span>
                  <span className="pill">
                    {account.expires > now() ? '使用中' : account.expires ? '已到期' : '未开通'}
                  </span>
                </header>
                <h2>{(account.expires > 0 && (account.plan_name || plan?.name)) || '选择你的套餐'}</h2>
                {v.summary?.soon && <p>套餐将在 {v.summary.days} 天内到期，可提前续费。</p>}
                {account.expires > 0 && (
                  <>
                    <p>
                      到期日 {at(account.expires)}{' '}
                      {account.reset_at > now() && ' · ' + at(account.reset_at) + ' 重置流量'}
                    </p>
                    <div className="remaining">
                      <strong>{bytes(Math.max(0, account.quota - account.used))}</strong> 剩余流量
                    </div>
                    <progress
                      aria-label="剩余流量"
                      value={Math.max(0, account.quota - account.used)}
                      max={Math.max(1, account.quota)}
                    />
                    <header>
                      <span>已用 {bytes(account.used)}</span>
                      <span>共 {bytes(account.quota)}</span>
                    </header>
                  </>
                )}
                {!renewable && (
                  <div className="actions">
                    <button onClick={() => go(1)}>
                      <ShoppingBag />
                      购买套餐
                    </button>
                  </div>
                )}
              </section>

              <div className="memberOverview">
                <Card title="我的设备" extra={<button onClick={() => go(6)}>管理设备</button>}>
                  {v.devices.slice(0, 2).map((d) => (
                    <Line key={d.id} label={d.name} icon={deviceMeta(d).Icon}>
                      {d.last_seen ? at(d.last_seen) : deviceMeta(d).platform}
                    </Line>
                  ))}
                  <p>
                    已用 {v.devices.length} / {account.devices} 个设备名额
                  </p>
                </Card>
                <Card title="最近订单" extra={<button onClick={() => go(2)}>全部订单</button>}>
                  <RecentOrders />
                </Card>
              </div>
              <Card title="我的服务">
                <Line icon={Wallet} label="钱包余额" onClick={() => go(4)}>
                  {money(v.wallet.balance)}
                </Line>
                <Inbox feed={v.marketing} go={go} />
                <Line icon={Ticket} label="优惠券" onClick={() => go(3)}>
                  {available} 张可用
                </Line>

                <Line icon={Download} label="下载与安装" onClick={() => go(9)} />
                <a
                  href={website && website !== location.origin ? website + '/#/site' : '#/site'}
                  className="visit-site"
                >
                  访问 FastCat 官网
                  <ArrowRight />
                </a>
              </Card>
              <PersonalInbox go={go} {...inbox} />
              <Highlight items={v.store} buy={buy} />
              <Card>
                <Line icon={CircleUserRound} label={account.email} onClick={() => go(6)} />
              </Card>
            </div>
          )}
          {index === 1 && (
            <div className="stack">
              <MemberBulletins store />
              <div className="shop-options">
                <p>预计优惠价已计入可用优惠，旧套餐折抵和钱包余额在结算时扣除。</p>
                <div className="actions">
                  {renewable && (
                    <button onClick={() => buy({ product: plan })}>
                      <RotateCw />
                      续费套餐
                    </button>
                  )}
                  {v.can_advance && <button onClick={() => ask(true)}>开启新周期</button>}
                  <button onClick={() => go(3)}>
                    <Ticket />
                    我的优惠券{available ? ' · ' + available : ''}
                  </button>
                  <button onClick={() => go(2)}>
                    <ReceiptText />
                    订单记录
                  </button>
                </div>
              </div>
              <Shop items={v.store} buy={buy} priority={planID} />
            </div>
          )}
          {index === 2 && <Orders payment={returnRef} />}
          {index === 3 && (
            <div className="stack">
              <Coupons
                items={v.coupons}
                use={(item) => {
                  if (item.blocked) {
                    notify('当前没有符合条件的套餐或周期', true)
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
          {(index === 4 || index === 5) && <Funds key={index} v={v} buy={buy} referral={index === 5} />}
          {index === 6 && <Devices v={v} exit={signOut} />}
          {selection && (
            <Modal
              title={selection.deposit ? '充值确认' : '确认订单'}
              close={() => {
                buy(undefined)
                reload()
              }}
            >
              <Checkout selection={selection} coupons={v.coupons} done={purchased} />
            </Modal>
          )}
          {advance && (
            <Modal title="提前开启新周期？" locked={busy} close={() => ask(false)}>
              <p>当前剩余时间将扣除，流量立即重置。</p>
              <button
                className="danger"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    await api.request('/v1/account/advance', { key: key(), period: account.period })
                    ask(false)
                    reload()
                  })
                }
              >
                确认开启
              </button>
            </Modal>
          )}
        </>
      )}
    </Shell>
  )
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
    d.session_state === 'active'
      ? '登录有效'
      : d.session_state === 'expired'
        ? '登录已过期'
        : d.session_state === 'signed_out'
          ? '未登录'
          : '已登记'
  return { Icon, platform: names[platform] || '未知平台', state }
}

function DeviceRow({ device: d, remove }: { device: Device; remove: () => void }) {
  const { Icon, platform, state } = deviceMeta(d)
  return (
    <div className="memberDevice">
      <span className="deviceIcon">
        <Icon aria-hidden="true" />
      </span>
      <div>
        <div className="memberDeviceHeading">
          <strong>{d.name || '未知设备'}</strong>
          <small className={d.session_state === 'active' ? 'active' : ''}>{state}</small>
        </div>
        <small>
          {platform}
          {d.version && ' · FastCat ' + d.version + (d.build ? ' (' + d.build + ')' : '')}
          {' · '}
          <code>#{d.id.slice(-8)}</code>
        </small>
        <small>最近活跃 {d.last_seen ? timestamp(d.last_seen) : '暂无记录'}</small>
      </div>
      <button className="danger" aria-label={'移除 ' + d.name + ' #' + d.id.slice(-8)} onClick={remove}>
        <Trash2 aria-hidden="true" />
        <span>移除</span>
      </button>
    </div>
  )
}

function Devices({ v, exit }: { v: WebOverview; exit: () => void }) {
  const { api, notify, reload } = useApp()
  const { busy, run, submit } = useTask()
  const [target, remove] = useState<Device>()
  const [edit, show] = useState(false)
  const [identity, setIdentity] = useState<'avatar' | 'email' | 'close'>()
  return (
    <div className="stack">
      <Card
        title="已登记设备"
        extra={
          <b>
            {v.devices.length} / {v.account.devices}
          </b>
        }
      >
        {v.account.devices > 0 && (
          <progress
            className="deviceUsage"
            aria-label="设备名额"
            value={Math.min(v.devices.length, v.account.devices)}
            max={v.account.devices}
          />
        )}
        {v.devices.length ? (
          <>
            <small className="deviceUsageNote">网页登录不占名额。客户端退出登录仍占用名额，移除设备后释放。</small>
            {v.devices.map((d) => (
              <DeviceRow key={d.id} device={d} remove={() => remove(d)} />
            ))}
          </>
        ) : (
          <Empty>暂无设备，登录客户端后即可管理</Empty>
        )}
      </Card>
      <Card title="账户安全">
        <Line label="更换头像" onClick={() => setIdentity('avatar')}>
          {v.account.avatar ? (
            <img
              alt="账户头像"
              className="accountPicture"
              src={'data:image/jpeg;base64,' + v.account.avatar}
            />
          ) : (
            '默认头像'
          )}
        </Line>
        <Line label="修改邮箱" onClick={() => setIdentity('email')}>
          {v.account.email}
        </Line>
        <Line label="修改密码" icon={KeyRound} onClick={() => show(true)} />
        <Line label="退出登录" icon={LogOut} onClick={exit} />
        <Line label="注销账户" onClick={() => setIdentity('close')} />
      </Card>
      <Card title="通知偏好">
        <InboxPreferences />
        <hr />
        <InboxBot />
      </Card>
      {identity === 'email' && <VerifyIdentity purpose="email" close={() => setIdentity(undefined)} />}
      {identity === 'avatar' && (
        <AvatarEditor current={v.account.avatar} close={() => setIdentity(undefined)} />
      )}
      {identity === 'close' && (
        <Modal title="注销账户" close={() => setIdentity(undefined)} locked={busy}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await api.request('/v1/account/close', {
                password: String(f.get('password')),
                confirm: f.has('confirm'),
              })
              api.clear()
              exit()
              notify('账户已注销')
            })}
          >
            <p>注销后无法恢复，剩余套餐权益失效。系统会移除登录邮箱和头像，保留交易、审计及服务记录。</p>
            <label>
              当前密码
              <input name="password" type="password" autoComplete="current-password" required />
            </label>
            <label className="check">
              <input name="confirm" type="checkbox" required />
              我已了解，确认永久注销
            </label>
            <button className="danger" disabled={busy}>
              确认注销
            </button>
          </form>
        </Modal>
      )}
      {target && (
        <Modal title="确认移除设备？" close={() => remove(undefined)} locked={busy}>
          <p>
            移除后，{target.name}（#{target.id.slice(-8)}）将退出登录并失去连接权限。
          </p>
          <button
            disabled={busy}
            className="danger"
            onClick={() =>
              run(async () => {
                await api.request('/v1/devices/' + target.id, undefined, 'DELETE')
                remove(undefined)
                reload()
                notify('已移除设备')
              })
            }
          >
            确认移除
          </button>
        </Modal>
      )}
      {edit && (
        <Modal title="修改密码" close={() => show(false)} locked={busy}>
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
                  notify('请检查当前密码', true)
                  return
                }
                throw e
              }
              api.clear()
              exit()
              notify('密码已更新，请重新登录')
            })}
          >
            <label>
              当前密码
              <input type="password" name="old" autoComplete="current-password" required />
            </label>
            <label>
              新密码
              <input
                type="password"
                name="next"
                autoComplete="new-password"
                placeholder="至少 10 个字符"
                minLength={10}
                required
              />
            </label>
            <p className="muted">修改密码后，所有设备都需要重新登录。</p>
            <button className="primary" disabled={busy}>
              修改密码
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
const names = {
  withdraw: '申请提现',
  transfer: '划转到钱包',
  deposit: '充值',
}
type Op = keyof typeof names
function Funds({
  v,
  buy,
  referral,
}: {
  v: WebOverview
  buy: (o: Selection) => void
  referral: boolean
}) {
  const { api, notify, reload } = useApp()
  const w = v.wallet
  const [review, check] = useState<{ amount: number; destination: string }>()
  const [op, change] = useState<Op>()
  const [redeeming, redeem] = useState(false)
  const [id, next] = useState(key)
  const { submit, busy } = useTask()
  const { data: ledger, message } = useLoad<Entry[]>('/v1/wallet/history')
  const claims = useLoad<Withdrawal[]>('/v1/wallet/withdrawals')
  const entries = ledger?.filter((row) => row.pocket === (referral ? 'commission' : 'balance'))
  const open = (v: Op) => {
    next(key())
    check(undefined)
    change(v)
  }
  return (
    <div className="stack">
      {referral && <InviteCard v={v} />}
      <Card title={referral ? '可用佣金' : '可用余额'}>
        <strong className="value">{money(referral ? w.commission : w.balance)}</strong>
        {referral && (
          <>
            <Line label="待结算">{money(w.pending_commission || 0)}</Line>
            {!!w.commission_debt && <Line label="退款待抵扣">{money(w.commission_debt)}</Line>}
            {!w.invitation?.no_withdrawal && !!w.invitation?.min_withdrawal && (
              <small>最低提现 {money(w.invitation.min_withdrawal)}</small>
            )}
          </>
        )}
        <div className="actions">
          {referral ? (
            <>
              {!w.invitation?.no_transfer && (
                <button disabled={!w.commission} className="primary" onClick={() => open('transfer')}>
                  划转到钱包
                  <ArrowRight />
                </button>
              )}
              {!w.invitation?.no_withdrawal && (
                <button
                  disabled={!w.commission || w.commission < (w.invitation?.min_withdrawal || 0)}
                  onClick={() => open('withdraw')}
                >
                  申请提现
                </button>
              )}
            </>
          ) : (
            <>
              <button className="primary" onClick={() => open('deposit')}>
                充值
                <ChevronRight />
              </button>
              <button onClick={() => redeem(true)}>
                <Gift />
                兑换礼品卡
              </button>
            </>
          )}
        </div>
      </Card>
      {referral && <Invitations />}
      {referral && <ReferralHistory />}
      {referral && (
        <Card title="提现记录">
          {claims.message ??
            (claims.data?.length ? (
              claims.data.map((x) => (
                <Line key={x.id} label={at(x.created)}>
                  {money(x.amount)} · {label(x.state)}
                </Line>
              ))
            ) : (
              <Empty>暂无提现记录</Empty>
            ))}
        </Card>
      )}
      <Card title={referral ? '佣金记录' : '收支明细'}>
        {message ??
          (entries?.length ? (
            entries.map((x, i) => (
              <Line key={i} label={label(x.event) + ' · ' + at(x.created)}>
                {money(x.change)}
              </Line>
            ))
          ) : (
            <Empty>暂无记录</Empty>
          ))}
      </Card>
      {!referral && <GiftHistory />}
      {redeeming && <RedeemGift close={() => redeem(false)} />}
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
              const destination = op === 'withdraw' ? field(f, 'destination') : '钱包余额'
              if (!destination || amount > w.commission) throw new Fault('invalid_input')
              if (!review || review.amount !== amount || review.destination !== destination) {
                check({ amount, destination })
                return
              }
              await api.request('/v1/wallet/' + op, {
                key: id,
                amount,
                ...(op === 'withdraw' ? { method: 'manual', destination: field(f, 'destination') } : {}),
              })
              change(undefined)
              reload()
              notify(op === 'withdraw' ? '申请已提交' : '钱包已更新')
            })}
          >
            <label>
              金额（元）
              <input
                type="number"
                min={op === 'withdraw' ? Math.max(1, w.invitation?.min_withdrawal || 0) / 100 : 0.01}
                max={referral ? w.commission / 100 : 1000000}
                step=".01"
                name="amount"
                inputMode="decimal"
                required
              />
            </label>
            {op === 'withdraw' && (
              <>
                <Line label="提现方式">人工审核</Line>
                <label>
                  收款账号
                  <input name="destination" autoComplete="off" required maxLength={200} />
                </label>
              </>
            )}
            {review && (
              <div role="status" className="transfer-check">
                <Line label="本次金额">{money(review.amount)}</Line>
                <Line label={op === 'withdraw' ? '收款账号' : '转入'}>{review.destination}</Line>
              </div>
            )}
            <button className="primary" disabled={busy}>
              {review ? (op === 'withdraw' ? '确认提现' : '确认划转') : names[op]}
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
      notify('头像已更新')
    })
  return (
    <Modal title="更换头像" close={close} locked={busy}>
      <div className="stack">
        <label>
          选择照片
          <input
            type="file"
            accept="image/png,image/jpeg"
            disabled={busy}
            onChange={(e) => {
              const file = e.target.files?.[0]
              set(undefined)
              if (!file) return
              run(async () => {
                if (file.size > 10 * 1024 * 1024 || !['image/jpeg', 'image/png'].includes(file.type)) {
                  notify('请选择 10 MB 以内的 JPG 或 PNG 图片', true)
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
                  ctx.drawImage(img, (img.width - n) / 2, (img.height - n) / 2, n, n, 0, 0, 320, 320)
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
            alt="头像预览"
            width={120}
            height={120}
            className="avatarDraft"
            src={'data:image/jpeg;base64,' + photo}
          />
        )}
        <button className="primary" disabled={busy || !photo} onClick={() => photo && save(photo)}>
          保存头像
        </button>
        {current && (
          <button disabled={busy} onClick={() => save('')}>
            恢复默认头像
          </button>
        )}
      </div>
    </Modal>
  )
}

function InviteCard({ v }: { v: WebOverview }) {
  const { notify } = useApp()
  const w = v.wallet
  const [show, explain] = useState(false)
  const [copyManually, fallback] = useState('')
  const link =
    v.invite_url || location.origin + '/#/register?invite=' + encodeURIComponent(w.invite_code)
  async function copy(text: string, message: string) {
    try {
      await navigator.clipboard.writeText(text)
      fallback('')
      notify(message)
    } catch {
      fallback(text)
    }
  }
  return (
    <Card title="我的邀请码">
      <div className="invite-tools">
        <strong className="invite">
          {w.invite_disabled ? '邀请已暂停' : w.invite_code || '暂未生成'}
        </strong>
        {w.invite_code && (
          <div className="actions">
            <button onClick={() => void copy(w.invite_code, '已复制邀请码')}>
              <Copy />
              复制邀请码
            </button>
            <button onClick={() => void copy(link, '已复制邀请链接')}>
              <Link2 />
              复制邀请链接
            </button>
          </div>
        )}
      </div>
      {copyManually && (
        <label>
          请手动复制
          <input readOnly value={copyManually} onFocus={(e) => e.target.select()} />
        </label>
      )}
      <Line label="已邀请">{w.invited} 人</Line>
      <div className="invite-valid line">
        <button onClick={() => explain(!show)} type="button" aria-expanded={show}>
          有效邀请 <CircleHelp />
        </button>
        <span className="right">{w.valid} 人</span>
      </div>
      {show && (
        <p className="invite-tip">
          好友有实际新增消费的已付套餐订单，且退款后仍有正额消费时，计为有效邀请。每人只计一次，实际到账金额请查看佣金记录。
        </p>
      )}
      <Line label="佣金比例">{w.referral_bp / 100}%</Line>
      <ReferralTerms w={w} />
    </Card>
  )
}
function Invitations() {
  const [page, select] = useState(1)
  const { data, loading, message } = useQuery<InvitePage>('/v1/wallet/invites', { page })
  return (
    <Card title="邀请记录">
      {message}
      {data && (
        <>
          {data.items.length === 0 && <Empty>暂无邀请记录</Empty>}
          {data.items.map((v, i) => (
            <div className="invite-line" key={page + '-' + i}>
              <div>
                {v.closed ? '已注销用户' : v.email}
                {!!v.registered && <small>{at(v.registered)}</small>}
              </div>
              <span className={v.valid ? 'success' : 'pending-invite'}>
                {v.valid ? '有效邀请' : '待首购'}
              </span>
            </div>
          ))}
          {(page > 1 || data.more) && (
            <footer>
              <button disabled={loading || page === 1} onClick={() => select(page - 1)}>
                上一页
              </button>
              <small>第 {page} 页</small>
              <button disabled={loading || !data.more} onClick={() => select(page + 1)}>
                下一页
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
  if (loading) return <p role="status">正在读取订单…</p>
  if (!data?.length) return <p>暂无订单</p>
  return (
    <>
      {data.slice(0, 2).map((o) => (
        <Line key={o.id} label={o.quote.plan_name || label(o.quote.action)} icon={ReceiptText}>
          {label(o.state)} · {money(o.quote.final)}
        </Line>
      ))}
    </>
  )
}
