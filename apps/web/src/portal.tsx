import { useState } from 'react'
import {
  ArrowRight,
  Headset,
  BookOpen,
  ChevronRight,
  CircleUserRound,
  Copy,
  Gift,
  House,
  KeyRound,
  Laptop,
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
import type { Device, Entry, WebOverview, Withdrawal } from './contracts'
import { Checkout, Coupons, Orders, Shop } from './commerce'
import type { Selection } from './commerce'
import {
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
  useTask,
} from './ui'
import type { Screen } from './ui'
import { Help, useUnread } from './chat'
import { Library } from './operators'
const menu: Screen[] = [
  ['首页', House],
  ['套餐商店', ShoppingBag],
  ['我的订单', ReceiptText],
  ['优惠券', Ticket],
  ['钱包', Wallet],
  ['邀请', UsersRound],
  ['设备与账户', MonitorSmartphone],
  ['在线客服', Headset],
  ['公告与指南', BookOpen],
]

export function Portal() {
  const { data: v, message, loading } = useLoad<WebOverview>('/v1/web/overview')
  const { reload, notify, signOut, api } = useApp()
  const { index, select } = useGo()
  const [selection, buy] = useState<Selection>()
  const [coupon, setCoupon] = useState<string>()
  const [advance, ask] = useState(false)
  const { busy, run } = useTask()
  const plan = v?.store.find((p) => p.plan === v.account.plan)
  const go = (i: number) => {
    select(i)
    setCoupon(undefined)
  }
  function purchased() {
    buy(undefined)
    setCoupon(undefined)
    reload()
    select(2)
    notify('订单已更新')
  }
  const account = v?.account
  const available = v?.coupons.filter((x) => x.state === 'available').length
  return (
    <Shell menu={useUnread(menu, 7, index === 7)} index={index} select={go} refreshing={loading}>
      {message}
      {v && account && (
        <>
          {index === 7 && <Help />}
          {index === 8 && <Library />}
          {index === 0 && (
            <div className="stack">
              <section className="membership">
                <header>
                  <span>当前套餐</span>
                  <span className="pill">
                    {account.expires > now() ? '使用中' : account.expires ? '已到期' : '未开通'}
                  </span>
                </header>
                <h2>{plan?.name || '选择你的套餐'}</h2>
                {account.expires > 0 && (
                  <>
                    <p>
                      到期日 {at(account.expires)}{' '}
                      {account.reset_at > now() && ' · ' + at(account.reset_at) + ' 重置流量'}
                    </p>
                    <progress
                      aria-label="流量使用情况"
                      value={Math.min(account.used, account.quota)}
                      max={account.quota}
                    />
                    <header>
                      <span>已用 {bytes(account.used)}</span>
                      <span>共 {bytes(account.quota)}</span>
                    </header>
                  </>
                )}
                <div className="actions">
                  {plan?.renewable ? (
                    <button onClick={() => buy({ product: plan })}>
                      <RotateCw />
                      续费套餐
                    </button>
                  ) : (
                    <button onClick={() => go(1)}>
                      <ShoppingBag />
                      购买套餐
                    </button>
                  )}
                  {plan?.prices.some((p) => p.months === 0) && account.expires > now() && (
                    <button
                      className="translucent"
                      onClick={() => buy({ product: plan, reset: true })}
                    >
                      重置流量
                    </button>
                  )}
                  {v.can_advance && (
                    <button className="translucent" onClick={() => ask(true)}>
                      提前开启新周期
                    </button>
                  )}
                </div>
              </section>
              <Card title="我的服务">
                <Line icon={MonitorSmartphone} label="设备管理" onClick={() => go(6)}>
                  {v.devices.length} / {account.devices} 台
                </Line>
                <Line icon={Wallet} label="钱包余额" onClick={() => go(4)}>
                  {money(v.wallet.balance)}
                </Line>
                <Line icon={Ticket} label="优惠券" onClick={() => go(3)}>
                  {available} 张可用
                </Line>
                <Line icon={ReceiptText} label="订单记录" onClick={() => go(2)} />
              </Card>
              <Card>
                <Line icon={CircleUserRound} label={account.email} onClick={() => go(6)} />
              </Card>
            </div>
          )}
          {index === 1 && <Shop items={v.store} buy={buy} selected={coupon} />}
          {index === 2 && <Orders />}
          {index === 3 && (
            <Coupons
              items={v.coupons}
              use={(item) => {
                const matches = v.store.filter(
                  (p) =>
                    (p.visible || (p.renewable && p.plan === v.account.plan)) &&
                    (!item.plan || item.plan === p.plan),
                )
                if (matches.length === 1) buy({ product: matches[0], coupon: item.id })
                else if (matches.length) {
                  setCoupon(item.id)
                  select(1)
                } else notify('暂无适用套餐', true)
              }}
            />
          )}
          {(index === 4 || index === 5) && (
            <Funds key={index} v={v} buy={buy} referral={index === 5} />
          )}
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
        {v.devices.length ? (
          v.devices.map((d) => (
            <Line key={d.id} label={d.name} icon={Laptop}>
              <button className="danger" onClick={() => remove(d)}>
                <Trash2 />
                移除
              </button>
            </Line>
          ))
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
      {identity === 'email' && (
        <VerifyIdentity purpose="email" close={() => setIdentity(undefined)} />
      )}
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
            <p>
              注销后无法恢复，剩余套餐权益失效。系统会移除登录邮箱和头像，保留交易、审计及服务记录。
            </p>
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
          <p>移除后，{target.name} 将失去连接权限。</p>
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
  redeem: '兑换礼品卡',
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
  const [op, change] = useState<Op>()
  const [id, next] = useState(key)
  const { submit, busy } = useTask()
  const { data: ledger, message } = useLoad<Entry[]>('/v1/wallet/history')
  const claims = useLoad<Withdrawal[]>('/v1/wallet/withdrawals')
  const entries = ledger?.filter((row) => row.pocket === (referral ? 'commission' : 'balance'))
  const open = (v: Op) => {
    next(key())
    change(v)
  }
  return (
    <div className="stack">
      <Card title={referral ? '可用佣金' : '可用余额'}>
        <strong className="value">{money(referral ? w.commission : w.balance)}</strong>
        <div className="actions">
          {referral ? (
            <>
              <button disabled={!w.commission} className="primary" onClick={() => open('transfer')}>
                划转到钱包
                <ArrowRight />
              </button>
              <button disabled={!w.commission} onClick={() => open('withdraw')}>
                申请提现
              </button>
            </>
          ) : (
            <>
              <button className="primary" onClick={() => open('deposit')}>
                充值
                <ChevronRight />
              </button>
              <button onClick={() => open('redeem')}>
                <Gift />
                兑换礼品卡
              </button>
            </>
          )}
        </div>
      </Card>
      {referral && (
        <Card title="我的邀请码">
          <header>
            <strong className="invite">{w.invite_code}</strong>
            <button
              onClick={() =>
                void navigator.clipboard
                  .writeText(w.invite_code)
                  .then(() => notify('已复制邀请码'))
                  .catch(() => notify('请手动复制', true))
              }
            >
              <Copy />
              复制
            </button>
          </header>
          <Line label="已邀请">{w.invited} 人</Line>
          <Line label="有效邀请">{w.valid} 人</Line>
          <Line label="佣金比例">{w.referral_bp / 100}%</Line>
        </Card>
      )}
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
      {op && (
        <Modal title={names[op]} close={() => change(undefined)} locked={busy}>
          <form
            className="stack"
            onChange={() => next(key())}
            onSubmit={submit(async (f) => {
              if (op === 'redeem')
                await api.request('/v1/wallet/redeem', { code: field(f, 'code') })
              else {
                const amount = cents(field(f, 'amount'))
                if (!amount) throw new Fault('invalid_input')
                if (op === 'deposit') {
                  change(undefined)
                  buy({ deposit: amount })
                  return
                }
                await api.request('/v1/wallet/' + op, {
                  key: id,
                  amount,
                  ...(op === 'withdraw'
                    ? { method: 'manual', destination: field(f, 'destination') }
                    : {}),
                })
              }
              change(undefined)
              reload()
              notify(op === 'withdraw' ? '申请已提交' : '钱包已更新')
            })}
          >
            {op === 'redeem' ? (
              <label>
                兑换码
                <input name="code" autoComplete="off" required />
              </label>
            ) : (
              <label>
                金额（元）
                <input
                  type="number"
                  min="0.01"
                  max="1000000"
                  step=".01"
                  name="amount"
                  inputMode="decimal"
                  required
                />
              </label>
            )}
            {op === 'withdraw' && (
              <>
                <Line label="提现方式">人工审核</Line>
                <label>
                  收款账号
                  <input name="destination" autoComplete="off" required maxLength={200} />
                </label>
              </>
            )}
            <button className="primary" disabled={busy}>
              {names[op]}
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
                if (
                  file.size > 10 * 1024 * 1024 ||
                  !['image/jpeg', 'image/png'].includes(file.type)
                ) {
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
