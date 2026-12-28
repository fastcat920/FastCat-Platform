const brandLogo = new URL('../../../design/brand/drawable-nodpi/fastcat_logo.png', import.meta.url).href
import { createPortal } from 'react-dom'
import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import {
  ArrowLeft,
  ArrowRight,
  PanelLeftClose,
  PanelLeftOpen,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  Eye,
  EyeOff,
  LockKeyhole,
  LogOut,
  RefreshCw,
  X,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { API, Fault, describe } from './api'
import { dismissOnBackdrop } from './dialog-backdrop'
import type { Features } from './api'

export const money = (cents: number) => '¥' + (cents / 100).toFixed(2)
export const bytes = (count: number) =>
  count >= 1 << 30
    ? (count / 2 ** 30).toLocaleString('zh-CN', { maximumFractionDigits: 2 }) + ' GB'
    : count >= 1048576
      ? (count / 1048576).toFixed(1) + ' MB'
      : count >= 1024
        ? (count / 1024).toFixed(1) + ' KB'
        : count + ' B'
export const at = (seconds: number) =>
  seconds ? new Date(seconds * 1000).toLocaleDateString('zh-CN') : '未开通'
export const now = () => Math.floor(Date.now() / 1000)
export const cycle = (m: number) =>
  (({ 0: '重置流量', 1: '月付', 3: '季付', 6: '半年付', 12: '年付' }) as Record<number, string>)[m] ??
  m + ' 个月'
export const label = (s: string) =>
  (
    ({
      paid: '已支付',
      pending: '待支付',
      reserved: '已锁定',
      expired: '已失效',
      available: '可使用',
      used: '已使用',
      cancelled: '已取消',
      requested: '待审核',
      declined: '已退回',
      approved: '已通过',
      withdraw: '申请提现',
      gift: '礼品卡兑入',
      referral: '邀请返佣',
      deposit: '充值',
      purchase: '购买套餐',
      transfer: '佣金划转',
      reset: '重置流量',
      reserve: '订单预扣',
      release: '取消预扣',
      change_return: '套餐变更差额返还',
      refund: '退款',
      reward: '佣金奖励',
      commission: '邀请返佣',
      withdraw_refund: '提现退回',
      withdrawal_return: '提现退回',
      void: '已作废',
      referral_refund: '返佣退款',
      commission_offset: '返佣抵扣',
    }) as Record<string, string>
  )[s] ?? s
export const cents = (raw: string) => {
  const parts = raw.split('.')
  if (!/^\d{1,7}(\.\d{1,2})?$/.test(raw)) throw new Fault('invalid_input')
  const value = Number(parts[0]) * 100 + Number((parts[1] ?? '').padEnd(2, '0'))
  if (value > 100000000) throw new Fault('invalid_input')
  return value
}
export const field = (f: FormData, k: string) => String(f.get(k) ?? '').trim()
type Scope = {
  api: API
  features: Features
  revision: number
  reload: () => void
  signOut: () => void
  notify: (message: string, error?: boolean) => void
}
export const AppScope = createContext<Scope | null>(null)
export function useApp() {
  const app = useContext(AppScope)
  if (!app) throw Error('context')
  return app
}
export function useTask() {
  const { notify } = useApp()
  const working = useRef(false)
  const [busy, set] = useState(false)
  function run(task: () => Promise<void>) {
    if (working.current) return
    working.current = true
    set(true)
    task()
      .catch((e) => notify(describe(e), true))
      .finally(() => {
        working.current = false
        set(false)
      })
  }
  return {
    busy,
    run,
    submit: (task: (f: FormData) => Promise<void>) => (e: FormEvent<HTMLFormElement>) => {
      e.preventDefault()
      const form = new FormData(e.currentTarget)
      run(() => task(form))
    },
  }
}
export function useLoad<T>(path: string | null, refreshMs = 0, wakeOnFocus = false) {
  const { api, revision } = useApp()
  const [cache, set] = useState<{ path: string; data: T }>()
  const data = cache?.path === path ? cache.data : undefined
  const [lastOK, remember] = useState(0)
  const [error, fail] = useState('')
  const [loading, waiting] = useState(true)
  const [retry, again] = useState(0)
  useEffect(() => {
    // Schedule from completion. Slow responses must not be discarded by a faster poll.
    if (!refreshMs || !path || loading) return
    let queued = false
    const refresh = () => {
      if (!queued && !document.hidden) {
        queued = true
        again((v) => v + 1)
      }
    }
    const timer = window.setTimeout(refresh, refreshMs)
    document.addEventListener('visibilitychange', refresh)
    if (wakeOnFocus) window.addEventListener('focus', refresh)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', refresh)
      if (wakeOnFocus) window.removeEventListener('focus', refresh)
    }
  }, [path, loading, refreshMs, wakeOnFocus, lastOK, retry])
  useEffect(() => {
    if (!path) return
    let current = true
    waiting(true)
    fail('')
    api
      .request<T>(path)
      .then((x) => {
        if (current) {
          set({ path, data: x })
          remember(Date.now())
        }
      })
      .catch((e) => {
        if (current) fail(describe(e))
      })
      .finally(() => {
        if (current) waiting(false)
      })
    return () => {
      current = false
    }
  }, [path, api, revision, retry])
  const message = !path ? null : error ? (
    <div className="empty" role="alert">
      <CircleAlert />
      {error}
      {lastOK && data ? ' · 上次成功 ' + new Date(lastOK).toLocaleTimeString() : ''}
      <button onClick={() => again((v) => v + 1)}>重试</button>
    </div>
  ) : !data && loading ? (
    <p className="empty" role="status">
      正在加载…
    </p>
  ) : null
  return { data, message, loading }
}
export const InsideOptions = createContext(false)
import './detail.css'
import './editor.css'
export const DetailReturn = createContext('')
export function EditorBar({ busy, children }: { busy: boolean; children: ReactNode }) {
  return (
    <footer className="editorBar">
      <button
        type="button"
        disabled={busy}
        onClick={(e) =>
          e.currentTarget.closest('dialog')?.dispatchEvent(new Event('cancel', { cancelable: true }))
        }
      >
        取消
      </button>
      {children}
    </footer>
  )
}
export function Modal({
  detail,
  title,
  close,
  children,
  drawer = false,
  editForm = false,
  actions,
  wide = false,
  locked = false,
}: {
  title: string
  close: () => void
  children: ReactNode
  detail?: 'normal' | 'compact' | 'large'
  drawer?: boolean
  editForm?: boolean
  actions?: ReactNode
  wide?: boolean
  locked?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current!
    const unbind = dismissOnBackdrop(d)
    d.showModal()
    const y = d.classList.contains('detailPanel') && history.state?.drawerScroll
    const observer = new ResizeObserver(() => {
      if (y && d.scrollHeight - d.clientHeight >= y) {
        d.scrollTop = y
        observer.disconnect()
      }
    })
    if (y) {
      history.replaceState({ ...history.state, drawerScroll: undefined }, '')
      observer.observe(d.firstElementChild!)
    }
    const timer = setTimeout(() => observer.disconnect(), 3000)
    return () => {
      clearTimeout(timer)
      observer.disconnect()
      unbind()
      d.close()
    }
  }, [])
  const inOptions = useContext(InsideOptions)
  const { api } = useApp()
  const origin = useContext(DetailReturn)
  const size =
    api.consoleMode &&
    (detail ||
      (/详情|明细|预览|核查|记录|投递|告警|接入进度/.test(title)
        ? wide
          ? 'large'
          : 'normal'
        : undefined))
  const panel = drawer || api.consoleMode
  const editor =
    api.consoleMode &&
    !size &&
    (editForm ||
      /新建|新增|编辑|添加|修改|调整|创建|复制节点|发布版本|调整路径|确认链路|确认批量创建|设置|消息模板|导入路由/.test(
        title,
      ))
  const dirty = useRef(false)
  const dismiss = () => {
    if (!locked && (!editor || !dirty.current || window.confirm('有未保存的修改，确定放弃并关闭？')))
      close()
  }
  const modal = (
    <dialog
      className={
        [
          panel && 'sidePanel',
          editor && 'formDrawer',
          editor && /权限组|分类/.test(title) && 'smallEditor',
          editor && /节点|链路|路径|路由|服务器|批量创建/.test(title) && 'networkDrawer',
          wide && 'wideModal',
          size && 'detailPanel',
          size === 'compact' && 'compactDetail',
          size === 'large' && 'largeDetail',
        ]
          .filter(Boolean)
          .join(' ') || undefined
      }
      aria-label={title}
      ref={ref}
      onScroll={(e) => {
        if (editor && e.target === ref.current)
          e.currentTarget.classList.toggle('compactPath', e.currentTarget.scrollTop > 100)
      }}
      onClickCapture={(e) => {
        const btn = (e.target as Element).closest('button')
        if (
          editor &&
          btn?.closest('dialog') === ref.current &&
          btn?.closest('.modeBar,.chainRelay,.chainAddHop') &&
          !btn.matches('[aria-pressed=true]')
        )
          dirty.current = true
      }}
      onChangeCapture={(e) => {
        if (editor && (e.target as Element).closest('dialog') === ref.current) dirty.current = true
      }}
      onSubmit={(event) => event.stopPropagation()}
      onCancel={(event) => {
        event.stopPropagation()
        event.preventDefault()
        dismiss()
      }}
    >
      <div className="modal">
        <header>
          {origin && size && (
            <button
              className="detailBack"
              disabled={locked}
              aria-label={'返回' + origin}
              title={'返回' + origin}
              onClick={() => history.back()}
            >
              <ArrowLeft />
            </button>
          )}
          <h2>{title}</h2>
          {!editor && actions}
          <button type="button" aria-label="关闭" className="icon" disabled={locked} onClick={dismiss}>
            <X />
          </button>
        </header>
        <FilterSlot.Provider value={null}>{children}</FilterSlot.Provider>
        {editor && actions && (
          <footer className="editorBar">
            <button type="button" disabled={locked} onClick={dismiss}>
              取消
            </button>
            {actions}
          </footer>
        )}
      </div>
    </dialog>
  )
  return inOptions || api.consoleMode
    ? createPortal(
        <InsideOptions.Provider value={false}>{modal}</InsideOptions.Provider>,
        document.querySelector('.adminShell main') || document.body,
      )
    : modal
}
export function Line({
  label,
  children,
  icon: Icon,
  onClick,
}: {
  label: string
  children?: ReactNode
  icon?: LucideIcon
  onClick?: () => void
}) {
  const inner = (
    <>
      {Icon && <Icon />}
      <span>{label}</span>
      <span className="right">{children}</span>
      {onClick && <ChevronRight />}
    </>
  )
  return onClick ? (
    <button type="button" onClick={onClick} className="line">
      {inner}
    </button>
  ) : (
    <div className="line">{inner}</div>
  )
}
export const SectionTitle = createContext('')
export const FilterSlot = createContext<HTMLDivElement | null>(null)

export function Card({
  children,
  title,
  extra,
}: {
  children: ReactNode
  title?: string
  extra?: ReactNode
}) {
  const page = useContext(SectionTitle)
  const [slot, setSlot] = useState<HTMLDivElement | null>(null)
  const duplicate =
    page &&
    (page === title ||
      (page === '套餐管理' && title === '套餐列表') ||
      (page === '订单记录' && title === '订单列表'))
  return (
    <section className="card">
      {duplicate ? (
        <>
          <h2 className="sectionLabel">{title}</h2>
          <div className="sectionTools">
            <div ref={setSlot} className="filterSlot" />
            {extra}
          </div>
        </>
      ) : (
        title && (
          <header>
            <h2>{title}</h2>
            {extra}
          </header>
        )
      )}
      <FilterSlot.Provider value={slot}>{children}</FilterSlot.Provider>
    </section>
  )
}
export function Empty({ children }: { children: ReactNode }) {
  return <div className="empty">{children}</div>
}
export function Feedback({ message, error }: { message: string; error: boolean }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el || typeof el.showPopover !== 'function') return
    el.showPopover()
    return () => el.hidePopover()
  }, [message, error])
  return (
    <div
      ref={ref}
      popover="manual"
      className={'toast ' + (error ? 'danger' : '')}
      role={error ? 'alert' : 'status'}
    >
      {error ? <CircleAlert /> : <CheckCircle2 />}
      {message}
    </div>
  )
}
export function Brand() {
  return (
    <div className="brand">
      <img src={brandLogo} height="36" width="36" alt="" />
      FastCat
    </div>
  )
}
export function UnreadBadge({ count = 0 }: { count?: number }) {
  if (count <= 0) return null
  return (
    <span className="memberUnread" aria-label={count + ' 条未读'}>
      {count > 99 ? '99+' : count}
    </span>
  )
}
export type Screen = [string, LucideIcon]
export function Shell({
  menu,
  unread,
  index,
  select,
  children,
  refreshing = false,
  staffTools,
}: {
  menu: Screen[]
  unread?: number[]
  index: number
  select: (i: number) => void
  children: ReactNode
  refreshing?: boolean
  staffTools?: ReactNode
}) {
  const { features, signOut, api, reload } = useApp()
  const [compact, setCompact] = useState(false)
  const admin = api.consoleMode
  const [choose, setChoose] = useState(false)
  const navigation = useRef<HTMLElement>(null)
  useEffect(() => {
    const nav = navigation.current
    if (!nav) return
    function reveal() {
      if (!nav || nav.scrollWidth <= nav.clientWidth) return
      const target = nav.querySelector<HTMLElement>('button[aria-current="page"]')
      if (!target) return
      const box = target.getBoundingClientRect(),
        limits = nav.getBoundingClientRect()
      if (box.right > limits.right - 8 || box.left < limits.left + 8)
        nav.scrollLeft += box.left - limits.left + (box.width - nav.clientWidth) / 2
    }
    const observer = new ResizeObserver(reveal)
    observer.observe(nav)
    reveal()
    return () => observer.disconnect()
  }, [index])
  return (
    <div className={admin ? 'layout adminShell' + (compact ? ' compactRail' : '') : 'layout'}>
      <aside>
        <Brand />
        {admin && (
          <header className="railTools">
            {admin && (
              <button
                className="icon railToggle"
                aria-label={compact ? '展开菜单' : '收起菜单'}
                onClick={() => setCompact(!compact)}
              >
                {compact ? <PanelLeftOpen /> : <PanelLeftClose />}
              </button>
            )}
            {admin && (
              <button className="icon mobileOnly" aria-label="全部分区" onClick={() => setChoose(true)}>
                <PanelLeftOpen />
              </button>
            )}

            {admin && choose && (
              <Modal title="业务分区" close={() => setChoose(false)}>
                <div className="two">
                  {menu.map(([name, Icon], i) => (
                    <button
                      key={name}
                      aria-current={i === index ? 'page' : undefined}
                      onClick={() => {
                        setChoose(false)
                        select(i)
                      }}
                    >
                      <Icon />
                      {name}
                    </button>
                  ))}
                </div>
              </Modal>
            )}
            <div className="actions">
              {features.simulation && <span className="pill warn">本地演练</span>}
              {staffTools}
              <button className="icon" disabled={refreshing} onClick={reload} aria-label="刷新">
                <RefreshCw />
              </button>
              <button
                className="icon mobileOnly"
                data-sign-out=""
                onClick={signOut}
                aria-label="退出登录"
              >
                <LogOut />
              </button>
            </div>
          </header>
        )}
        <p className="caption">{api.staff?.name || '用户中心'}</p>
        <nav ref={navigation}>
          {menu.map(([name, Icon], i) => (
            <button
              aria-current={i === index ? 'page' : undefined}
              key={name}
              onClick={() => select(i)}
              title={admin ? name : undefined}
              aria-label={admin || unread?.[i] ? name : undefined}
              aria-description={unread?.[i] ? unread[i] + ' 条未读' : undefined}
            >
              <Icon />
              {admin ? <span>{name}</span> : name}
              {!admin && <UnreadBadge count={unread?.[i]} />}
            </button>
          ))}
        </nav>
        <button
          className="exit"
          data-sign-out=""
          onClick={signOut}
          aria-label="退出登录"
          title="退出登录"
        >
          <LogOut />
          <span>退出登录</span>
        </button>
      </aside>
      <main>
        {!admin && (
          <header className="title">
            <h1>{menu[index][0]}</h1>
            <div className="actions">
              {features.simulation && <span className="pill warn">本地演练</span>}
              {staffTools}
              <button className="icon" disabled={refreshing} onClick={reload} aria-label="刷新">
                <RefreshCw />
              </button>
              <button
                className="icon mobileOnly"
                data-sign-out=""
                onClick={signOut}
                aria-label="退出登录"
              >
                <LogOut />
              </button>
            </div>
          </header>
        )}{' '}
        {children}
      </main>
    </div>
  )
}
export function LoginForm({
  api,
  features,
  enter,
  guest,
  signup = false,
  invite,
}: {
  signup?: boolean
  invite?: string
  api: API
  features: Features
  enter: () => void
  guest?: (busy: boolean) => ReactNode
}) {
  const { notify } = useApp()
  const [register, show] = useState(signup)
  const [wait, tick] = useState(0)
  useEffect(() => {
    if (wait > 0) {
      const id = setTimeout(() => tick(wait - 1), 1000)
      return () => clearTimeout(id)
    }
  }, [wait])
  const [recover, reset] = useState(false)
  const [visible, see] = useState(false)
  const [error, fail] = useState('')
  const [busy, send] = useState(false)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const data = new FormData(event.currentTarget)
    const email = field(data, 'email')
    const password = String(data.get('password') ?? '')
    send(true)
    fail('')
    try {
      const linked = await api.login(
        email,
        password,
        register ? field(data, 'invite') : undefined,
        register && features.verify_email ? field(data, 'code') : undefined,
        admin && data.has('remember'),
      )
      if (!linked) notify('已登录，访客记录合并未确认，请查看客服会话', true)
      else if (!api.session.id) notify('浏览器未能保存登录状态，刷新后需重新登录', true)
      enter()
    } catch (e) {
      fail(e instanceof Fault && e.code === 'unauthorized' ? '登录信息有误，请检查后重试' : describe(e))
    } finally {
      send(false)
    }
  }
  const admin = api.consoleMode
  return (
    <div className="access">
      <section className="intro">
        <Brand />
        <div className="orbital" aria-hidden="true">
          <svg viewBox="0 0 440 300" fill="none">
            {Array.from({ length: 20 }, (_, i) => (
              <path
                key={i}
                d={`M-30,${210 + i * 8} C88,${60 + i * 4} ${168 + i * 5},${32 + i * 16} 262,118 S378,${92 + i * 6} 490,${24 + 6 * i}`}
              />
            ))}
            <circle cx="262" cy="118" r="17" />
            <circle cx="262" cy="118" r="6" fill="white" />
          </svg>
        </div>
        <div>
          <p>{admin ? 'FASTCAT  /  OPERATIONS' : 'FASTCAT  /  ACCOUNT'}</p>
          <h1>{admin ? '运营工作台' : 'FastCat 会员中心'}</h1>
          <span>{admin ? '管理套餐、账务和线路运行状态。' : '管理设备、查看用量，为套餐续费。'}</span>
        </div>
      </section>
      <section className="signin">
        <form onSubmit={submit} className="stack">
          <Brand />
          <header>
            <h2>{admin ? '管理登录' : register ? '注册账号' : '欢迎回来'}</h2>
            {features.simulation && <span className="pill warn">本地演练</span>}
          </header>
          <label>
            邮箱
            <input
              type="email"
              autoComplete="username"
              name="email"
              placeholder="name@example.com"
              required
            />
          </label>
          <label>
            密码
            <span className="secret">
              <input
                name="password"
                required
                minLength={10}
                type={visible ? 'text' : 'password'}
                autoComplete={admin ? 'off' : register ? 'new-password' : 'current-password'}
                placeholder="至少 10 个字符"
              />
              <button
                type="button"
                className="icon"
                aria-label={visible ? '隐藏密码' : '显示密码'}
                onClick={() => see(!visible)}
              >
                {visible ? <EyeOff /> : <Eye />}
              </button>
            </span>
          </label>
          {register && features.verify_email && (
            <>
              <label>
                邮箱验证码
                <input
                  name="code"
                  autoComplete="one-time-code"
                  inputMode="numeric"
                  pattern="[0-9]{6}"
                  required
                />
              </label>
              <button
                type="button"
                disabled={busy || wait > 0}
                onClick={async (e) => {
                  const input = e.currentTarget.form?.elements.namedItem('email') as HTMLInputElement
                  if (!input.reportValidity()) return
                  send(true)
                  fail('')
                  try {
                    await api.request('/v1/auth/register/code', { email: input.value.trim() })
                    tick(60)
                    notify('验证码已发送，10 分钟内有效')
                  } catch (e) {
                    fail(describe(e))
                  } finally {
                    send(false)
                  }
                }}
              >
                {wait ? wait + ' 秒后重发' : '发送验证码'}
              </button>
            </>
          )}
          {register && (
            <label>
              {features.invite_required ? '邀请码（必填）' : '邀请码（选填）'}
              <input
                name="invite"
                defaultValue={invite}
                required={features.invite_required}
                autoComplete="off"
              />
            </label>
          )}
          {admin && (
            <label className="check">
              <input type="checkbox" name="remember" />
              在此设备上保持登录 7 天
            </label>
          )}
          {error && (
            <p className="danger" role="alert">
              {error}
            </p>
          )}
          <button className="primary" disabled={busy}>
            {busy ? '请稍候…' : register ? '注册并登录' : '登录'}
            <ArrowRight />
          </button>
          {!admin && (
            <div className="accountLinks">
              {features.signup && (
                <button
                  className="ghost"
                  type="button"
                  onClick={() => {
                    show(!register)
                    fail('')
                  }}
                >
                  {register ? (
                    <>
                      <ArrowLeft />
                      返回登录
                    </>
                  ) : (
                    '注册账号'
                  )}
                </button>
              )}
              {!register && (
                <button type="button" className="ghost" disabled={busy} onClick={() => reset(true)}>
                  忘记密码
                </button>
              )}
            </div>
          )}
          {!admin && guest?.(busy)}
          {!admin && (
            <a className="access-home" href="#/site">
              <ArrowLeft />
              返回官网
            </a>
          )}
          <p className="foot">
            <LockKeyhole />
            {admin ? '请勿在共享设备上登录' : '网页登录不占用设备名额'}
          </p>
        </form>
      </section>
      {recover && <VerifyIdentity purpose="reset" close={() => reset(false)} />}
    </div>
  )
}
export function useGo(menu: Screen[], initial?: string) {
  const { api } = useApp()
  const [index, set] = useState(() =>
    Math.max(
      0,
      menu.findIndex(([name]) => name === (initial ?? api.session.section('menu'))),
    ),
  )
  const name = menu[index]?.[0]
  useEffect(() => {
    if (name) api.session.remember('menu', name)
  }, [name, api])
  const select = useCallback((v: number) => {
    set(v)
    window.scrollTo(0, 0)
  }, [])
  return { index, select }
}

export function VerifyIdentity({ purpose, close }: { purpose: 'email' | 'reset'; close: () => void }) {
  const { api, notify, signOut } = useApp()
  const { busy, submit, run } = useTask()
  const reset = purpose === 'reset'
  const [email, update] = useState('')
  const [password, change] = useState('')
  const [sent, mark] = useState('')
  const [seconds, count] = useState(0)
  const [code, fill] = useState('')
  const path = reset ? '/v1/auth/recover' : '/v1/account/email'
  useEffect(() => {
    if (seconds > 0) {
      const id = window.setTimeout(() => count((s) => Math.max(0, s - 1)), 1000)
      return () => window.clearTimeout(id)
    }
  }, [seconds])
  return (
    <Modal title={reset ? '找回密码' : '修改邮箱'} close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async () => {
          await api.request(path, { email, password, code })
          if (!reset) {
            api.clear()
            signOut()
          }
          close()
          notify(reset ? '密码已重置，请重新登录' : '邮箱已修改，请重新登录')
        })}
      >
        <label>
          {reset ? '登录邮箱' : '新邮箱'}
          <input
            type="email"
            required
            autoComplete="email"
            value={email}
            maxLength={254}
            onChange={(e) => {
              update(e.target.value)
              fill('')
            }}
          />
        </label>
        {!reset && (
          <label>
            当前密码
            <input
              type="password"
              required
              autoComplete="current-password"
              value={password}
              onChange={(e) => change(e.target.value)}
            />
          </label>
        )}
        <div className="row">
          <input
            aria-label="六位验证码"
            type="text"
            inputMode="numeric"
            autoComplete="one-time-code"
            placeholder="六位验证码"
            value={code}
            onChange={(e) => fill(e.target.value.replace(/\D/g, '').slice(0, 6))}
            required
            pattern="[0-9]{6}"
          />
          <button
            type="button"
            disabled={busy || seconds > 0 || !email.trim() || (!reset && !password)}
            onClick={() =>
              run(async () => {
                await api.request(path + '/code', reset ? { email } : { email, password })
                mark(email)
                count(60)
                fill('')
              })
            }
          >
            {seconds > 0 ? seconds + ' 秒后重发' : '发送验证码'}
          </button>
        </div>
        {sent && sent === email && (
          <small role="status" className="caption">
            {reset
              ? '若该邮箱已注册，请查收验证码，10 分钟内有效。'
              : '请前往新邮箱查看验证码，10 分钟内有效。'}
          </small>
        )}
        {reset && (
          <label>
            新密码
            <input
              type="password"
              placeholder="至少 10 个字符"
              minLength={10}
              required
              autoComplete="new-password"
              value={password}
              onChange={(e) => change(e.target.value)}
            />
          </label>
        )}
        <small className="caption">更改后将退出所有设备，需要重新登录。</small>
        <button
          className="primary"
          disabled={
            busy || code.length !== 6 || !email.trim() || !password || (reset && password.length < 10)
          }
        >
          {reset ? '重置密码' : '确认修改邮箱'}
        </button>
      </form>
    </Modal>
  )
}

export function useQuery<T>(path: string, input: unknown) {
  const { api, revision } = useApp()
  const [cache, set] = useState<{ key: string; value: T }>()
  const [error, fail] = useState('')
  const [time, stamp] = useState(0)
  const [refresh, again] = useState(0)
  const [loading, wait] = useState(true)
  const raw = JSON.stringify(input),
    key = path + ' ' + raw
  const data = cache?.key === key ? cache.value : undefined
  useEffect(() => {
    let alive = true
    wait(true)
    fail('')
    api
      .request<T>(path, JSON.parse(raw))
      .then((res) => {
        if (alive) {
          set({ key, value: res })
          stamp(Date.now())
        }
      })
      .catch((e) => {
        if (alive) fail(describe(e))
      })
      .finally(() => {
        if (alive) wait(false)
      })
    return () => {
      alive = false
    }
  }, [api, path, raw, revision, refresh])
  const message = error ? (
    <div role="alert" className="stale">
      {error}
      {time > 0 && data ? ' · 上次成功 ' + new Date(time).toLocaleTimeString() : ''}{' '}
      <button onClick={() => again((i) => i + 1)}>重试</button>
    </div>
  ) : !data && loading ? (
    <p role="status" className="caption">
      正在加载…
    </p>
  ) : null
  return { data, loading, message }
}
