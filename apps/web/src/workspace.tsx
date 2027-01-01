import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  LayoutDashboard,
  Users,
  CreditCard,
  Gift,
  Network,
  Cloud,
  Bell,
  Headset,
  BookOpen,
  Settings2,
  ChevronLeft,
  ChevronRight,
} from 'lucide-react'
import { DetailReturn, SectionTitle, Shell, useApp, Modal, Empty } from './ui'
import type { Screen } from './ui'
import { describe } from './api'
import { PageState } from './page-state'
import { StaffBell } from './notification-desk'
import type { Staff } from './contracts'

export const titles = {
  overview: '工作概览',
  alerts: '告警中心',
  tasks: '任务中心',
  members: '用户管理',
  deviceStats: '设备统计',
  plans: '套餐管理',
  permissions: '权限组管理',
  orders: '订单记录',
  payments: '支付方式',
  ledger: '钱包流水',
  reconcile: '对账与退款',
  withdrawals: '提现审核',
  coupons: '优惠券',
  referrals: '邀请返佣',
  gifts: '礼品卡',
  campaigns: '优惠活动',
  servers: '服务器管理',
  lines: '节点管理',
  legacyNodes: '旧版节点',
  egress: '路由管理',
  migration: '数据迁移',
  cloud: '云账号',
  cloudHosts: '云主机',
  storage: '对象存储',
  dns: '云解析',
  gtm: '流量调度',
  cf: 'CF 解析',
  certificates: '证书监控',
  cloudConfig: '自定义文件分发',
  noticeRules: '通知规则',
  noticeTemplates: '消息模板',
  noticeBroadcast: '群发消息',
  noticeHistory: '发送记录',
  tgbot: '通知渠道',
  push: '推送',
  mail: '邮件通知',
  desk: '在线会话',
  seats: '坐席管理',
  reception: '接待设置',
  serviceStats: '接待统计',
  assistance: '远程协助',
  replies: '快捷回复',
  assistant: 'AI 助手',
  knowledge: '知识库',
  models: '模型管理',
  library: '公告',
  documents: '文档',
  versions: '版本发布',
  config: '客户端配置',

  audit: '操作审计',
  settings: '平台设置',
  backups: '数据库备份',
  systemJobs: '系统任务',
} as const
export type PageKey = keyof typeof titles
const areas: [Screen, PageKey[]][] = [
  [
    ['工作台', LayoutDashboard],
    ['overview', 'alerts', 'tasks'],
  ],
  [
    ['会员业务', Users],
    ['members', 'deviceStats', 'plans', 'permissions', 'orders'],
  ],
  [
    ['财务管理', CreditCard],
    ['payments', 'ledger', 'reconcile', 'withdrawals'],
  ],
  [
    ['营销推广', Gift],
    ['coupons', 'referrals', 'gifts', 'campaigns'],
  ],
  [
    ['网络管理', Network],
    ['servers', 'lines', 'legacyNodes', 'egress', 'migration'],
  ],
  [
    ['云资源', Cloud],
    ['cloud', 'cloudHosts', 'storage', 'dns', 'gtm', 'cf', 'certificates', 'cloudConfig'],
  ],
  [
    ['消息通知', Bell],
    ['noticeRules', 'tgbot', 'noticeTemplates', 'noticeBroadcast', 'noticeHistory', 'push', 'mail'],
  ],
  [
    ['在线客服', Headset],
    ['desk', 'assistance', 'replies', 'seats', 'reception', 'serviceStats', 'assistant', 'knowledge', 'models'],
  ],
  [
    ['内容与发布', BookOpen],
    ['library', 'documents', 'versions', 'config'],
  ],
  [
    ['系统设置', Settings2],
    ['audit', 'backups', 'systemJobs', 'settings'],
  ],
]
const legacy: Record<string, PageKey> = {
  forwards: 'lines',
  转发规则: 'lines',
  线路管理: 'lines',
  分流策略: 'egress',
  经营概览: 'overview',
  账户与优惠: 'members',
  套餐与定价: 'plans',
  客服会话: 'desk',
  agent: 'assistant',
  AI助手: 'assistant',
  model: 'models',
  site: 'library',
  内容管理: 'library',
  员工与审计: 'members',
  registration: 'members',
  注册设置: 'members',
  staff: 'members',
  员工与岗位: 'members',
  云资源: 'cloud',
  消息通知: 'noticeRules',
  'TG Bot': 'tgbot',
  结算与营销: 'reconcile',
  服务器管理: 'servers',
  线路状态: 'lines',
  云服务器: 'cloudHosts',
  服务器: 'cloudHosts',
  客户端设置: 'config',
  配置文件分发: 'cloudConfig',
  远程配置: 'config',
  客户端基础配置: 'config',
  域名与证书: 'cloud',
  domains: 'cloud',
  costs: 'cloud',
  资源台账: 'cloud',
  成本统计: 'cloud',
  CF解析: 'cf',
  运行监控: 'servers',
  serverGroups: 'servers',
  serverStatus: 'servers',
  服务器状态: 'servers',
  服务器分组: 'servers',
  服务器列表: 'servers',
  批量运维: 'tasks',
  网络管理: 'servers',
  管理后台: 'overview',
  网络诊断: 'lines',
}
type Navigation = { staff: Staff; pages: PageKey[] }
type Jump = {
  origin?: string
  trial?: { plan: string; months?: number; coupon?: string; title?: string }
  region?: string
  project?: string
  instance?: string
  page?: number
  channel?: string
  promotion?: number
  member?: number
  orderNo?: string
  account?: string
  email?: string
  id?: string
  filter?: string
  from?: number
  until?: number
  revision?: number
}
type Navigate = (key: PageKey, detail?: Jump) => void
type LeaveGuard = () => boolean | Promise<boolean>
type Workspace = {
  protect: (fn?: LeaveGuard) => void
  page: PageKey
  can: (page: PageKey) => boolean
  visit: Navigate
  target: Jump
}
const NavigationContext = createContext<Workspace | null>(null)
export function useSpace() {
  const value = useContext(NavigationContext)
  if (!value) throw Error('Missing workspace')
  return value
}
function resolve(raw: string, saved?: string): PageKey | undefined {
  let path = raw.replace(/^#\/console\/?/, '').split(/[?&]/)[0]
  try {
    path = decodeURIComponent(path)
  } catch {
    return undefined
  }
  if (path === '网络管理' && saved)
    return (
      (
        { routes: 'lines', monitor: 'lines', egress: 'egress', maintenance: 'tasks' } as Record<
          string,
          PageKey
        >
      )[saved] || 'servers'
    )
  return (Object.keys(titles) as PageKey[]).find((k) => k === path || titles[k] === path) || legacy[path]
}
function nodeView(): Jump {
  const [hash, query] = location.hash.split('?')
  if (hash === '#/console/registration' || hash === '#/console/' + encodeURIComponent('注册设置'))
    return { filter: 'registration' }
  if (hash === '#/console/serverGroups' || hash === '#/console/' + encodeURIComponent('服务器分组'))
    return { filter: 'groups' }
  return hash === '#/console/forwards' ||
    hash === '#/console/转发规则' ||
    (hash === '#/console/lines' && new URLSearchParams(query).get('view') === 'forwards')
    ? { filter: 'forwards' }
    : {}
}

export function WorkspaceFrame({ render }: { render: (page: PageKey) => ReactNode }) {
  const { api, revision, notify } = useApp()
  const [auth, allow] = useState<Navigation>()
  const [error, fail] = useState('')
  const [check, recheck] = useState(0)
  const [target, point] = useState<Jump>(nodeView)
  const [navigationKey, remount] = useState(0)
  const [page, move] = useState<PageKey>(() => {
    const saved = api.session.section('menu')
    return (
      resolve(
        location.hash === '#/console' ? saved || 'overview' : location.hash,
        api.session.section('servers'),
      ) || 'overview'
    )
  })
  const guard = useRef<LeaveGuard | undefined>(undefined)
  const protect = useCallback((fn?: LeaveGuard) => {
    guard.current = fn
  }, [])
  const last = useRef<Partial<Record<string, PageKey>>>({})
  useEffect(() => {
    let disposed = false,
      checking = false
    async function load() {
      if (checking || disposed) return
      checking = true
      try {
        const nav = await api.request<Navigation>('/v1/admin/navigation')
        if (disposed || !api.staff || nav.staff.id !== api.staff.id) return
        api.staff = nav.staff
        allow((prev) =>
          prev && prev.staff.revision === nav.staff.revision && prev.pages.join() === nav.pages.join()
            ? prev
            : nav,
        )
        fail('')
      } catch (e) {
        if (!disposed) fail(describe(e))
      } finally {
        checking = false
      }
    }
    const inspect = () => {
      if (!document.hidden) void load()
    }
    void load()
    const timer = window.setInterval(inspect, 15000)
    window.addEventListener('focus', inspect)
    window.addEventListener('fastcat-permission', inspect)
    document.addEventListener('visibilitychange', inspect)
    return () => {
      disposed = true
      clearInterval(timer)
      window.removeEventListener('focus', inspect)
      window.removeEventListener('fastcat-permission', inspect)
      document.removeEventListener('visibilitychange', inspect)
    }
  }, [api, revision, check])
  const visit = useCallback<Navigate>(
    async (key, detail = {}) => {
      if (!auth?.pages.includes(key)) {
        notify('当前账号无权访问该页面', true)
        return
      }
      if (guard.current && !(await guard.current())) return
      move(key)
      const source = document.querySelector<HTMLDialogElement>('.detailPanel[open]')
      if (source) {
        history.replaceState({ ...history.state, drawerScroll: source.scrollTop }, '')
        detail = { ...detail, origin: source.getAttribute('aria-label') || '详情' }
      }
      point(detail)
      const hash =
        '#/console/' + key + (key === 'lines' && detail.filter === 'forwards' ? '?view=forwards' : '')
      if (location.hash !== hash || Object.keys(detail).length)
        history.pushState({ ...history.state, drawerScroll: undefined, adminView: undefined }, '', hash)
      else
        history.replaceState(
          { ...history.state, drawerScroll: undefined, adminView: undefined },
          '',
          hash,
        )
      remount((x) => x + 1)
      api.session.remember('menu', titles[key])
      window.scrollTo(0, 0)
    },
    [auth, api, notify],
  )
  useEffect(() => {
    if (!auth) return
    async function back() {
      if (guard.current && !(await guard.current())) {
        history.replaceState(history.state, '', '#/console/' + page)
        return
      }
      const next = resolve(location.hash, api.session.section('servers'))
      move(next && auth?.pages.includes(next) ? next : 'overview')
      point(nodeView())
      remount((x) => x + 1)
    }
    window.addEventListener('popstate', back)
    return () => window.removeEventListener('popstate', back)
  }, [api, auth, page])
  useEffect(() => {
    if (!auth) return
    if (!auth.pages.includes(page)) {
      move('overview')
      point({})
      notify('该页面不在当前账号权限内，已返回工作概览', true)
      history.replaceState(history.state, '', '#/console/overview')
    } else api.session.remember('menu', titles[page])
  }, [page, auth, api, notify])
  useEffect(() => {
    // Migrate old bookmarks and remembered page names without carrying resource IDs forward.
    if (page === 'cloud' && auth?.pages.includes(page) && location.hash !== '#/console/cloud')
      history.replaceState(history.state, '', '#/console/cloud')
  }, [auth, page, target])
  if (!auth)
    return (
      <Empty>
        {error || '正在加载工作区…'}
        {error && <button onClick={() => recheck((i) => i + 1)}>重试</button>}
      </Empty>
    )
  const can = (key: PageKey) => auth.pages.includes(key)
  const available = areas.filter(([, ids]) => ids.some(can))
  const index = available.findIndex(([, ids]) => ids.includes(page))
  if (index < 0 || !can(page)) return <Empty>正在更新权限…</Empty>
  const [group, ids] = available[index]
  const tabs = ids.filter((key) => can(key) && key !== 'push' && key !== 'mail')
  const activeTab = page === 'push' || page === 'mail' ? 'tgbot' : page
  return (
    <NavigationContext.Provider key={auth.staff.revision} value={{ page, visit, target, can, protect }}>
      <Shell
        staffTools={auth.staff.id !== 'bootstrap' && can('desk') ? <StaffBell /> : undefined}
        menu={available.map(([name]) => name)}
        index={index}
        select={(i) => {
          const [[name], keys] = available[i]
          last.current[group[0]] = page
          const recent = last.current[name]
          visit((recent && can(recent) ? recent : keys.find(can)) || 'overview')
        }}
      >
        <div className="sectionBar" role="group" aria-label={group[0] + '页面'}>
          {tabs.map((item) => (
            <button
              key={item}
              aria-current={item === activeTab ? 'page' : undefined}
              onClick={() => {
                if (item !== page) visit(item)
              }}
            >
              {titles[item]}
            </button>
          ))}
        </div>
        {error && (
          <div role="alert" className="stale">
            权限同步失败 · {error} <button onClick={() => recheck((i) => i + 1)}>重新加载</button>
          </div>
        )}
        <section className="adminContent" aria-label={titles[activeTab]}>
          <PageState
            key={page + '-' + navigationKey + '-' + auth.staff.revision}
            scope={page + '/' + auth.staff.revision}
            initial={target}
            session={api.session}
          >
            {(restored) => (
              <NavigationContext.Provider value={{ page, visit, target: restored, can, protect }}>
                <DetailReturn.Provider value={restored.origin || ''}>
                  <SectionTitle.Provider value={titles[page]}>{render(page)}</SectionTitle.Provider>
                </DetailReturn.Provider>
              </NavigationContext.Provider>
            )}
          </PageState>
        </section>
      </Shell>
    </NavigationContext.Provider>
  )
}

export function RecordDrawer<T>({
  items,
  selected,
  id,
  title,
  choose,
  children,
  locked = false,
}: {
  items: T[]
  selected: T
  id: (item: T) => string
  title: string
  choose: (item?: T) => void
  children: ReactNode
  locked?: boolean
}) {
  const index = items.findIndex((x) => id(x) === id(selected))
  const key = id(selected)
  function close() {
    choose()
    requestAnimationFrame(() => {
      const link = document.querySelector<HTMLElement>('[data-record="' + CSS.escape(key) + '"]')
      if (link) {
        link.focus({ preventScroll: true })
        link.scrollIntoView({ block: 'nearest', inline: 'nearest' })
      }
    })
  }
  return (
    <Modal
      drawer
      detail="normal"
      title={title}
      locked={locked}
      close={close}
      actions={
        items.length > 1 && (
          <div className="recordStep">
            <button
              title="上一条"
              aria-label="上一条"
              disabled={locked || index <= 0}
              onClick={(e) => {
                e.currentTarget.closest('dialog')?.scrollTo(0, 0)
                choose(items[index - 1])
              }}
            >
              <ChevronLeft />
            </button>
            <span aria-live="polite">
              {index + 1} / {items.length}
            </span>
            <button
              title="下一条"
              aria-label="下一条"
              disabled={locked || index < 0 || index >= items.length - 1}
              onClick={(e) => {
                e.currentTarget.closest('dialog')?.scrollTo(0, 0)
                choose(items[index + 1])
              }}
            >
              <ChevronRight />
            </button>
          </div>
        )
      }
    >
      <div key={key} className="stack">
        {children}
      </div>
    </Modal>
  )
}

export { useQuery } from './ui'
