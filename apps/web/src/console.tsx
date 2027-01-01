import { Handle as SortHandle } from './guide-order'
import { Backups, SystemJobs } from './backup-admin'
import { bandwidth } from './bandwidth'
import { CopyLanguage } from './copy-language'
import { RichEditor } from './rich-editor'
import { EditorBar } from './ui'
import { usePageState } from './page-state'
import { FieldFilter, type Fields, type Condition, matches, yesNo } from './field-filter'
import './chain.css'
import { ListFilter } from './list-tools'
import { RemovePlan, Permissions, SortRecords, type AccessData } from './admin-actions'
import { AdminTable } from './admin-table'
import { OrderSettings } from './order-policy'
import { OrderRecords } from './order-records'
import { Promotions } from './promotions'
import { GiftCenter } from './gift-center'
import { CouponCenter } from './coupon-center'
import { Finance } from './finance'
import { WorkspaceFrame, useSpace } from './workspace'
import type { PageKey } from './workspace'
import { PlanCoverageDrawer } from './plan-access'
import type { Plan } from './plan-access'
import { AuditTrail, Seats } from './team'
import { Reception } from './reception'
import { ServiceStats } from './service-stats'
import { Dashboard, Alerts, Tasks } from './dashboard'
import { Approvals, Ledger } from './business'
import { ReferralCenter } from './referrals'
import { PlatformSettings } from './site'
import { MachineConsole } from './machines'
import { Members } from './members'
import { DeviceStatsPage } from './device-stats'
import { lazy, Suspense, useEffect, useState } from 'react'
import { Plus } from 'lucide-react'
import type { Price, Product } from './contracts'
import { Fault } from './api'
import { bytes, Card, cents, cycle, Empty, field, Modal, money, useApp, useLoad, useTask } from './ui'

import { Desk } from './chat'
import { AssistanceCenter } from './remote-assistance'
import { Assistants } from './assistant'
import { Models } from './assistant-models'
import { KnowledgeBase } from './assistant-knowledge'
import { Releases } from './infra'
import { Library } from './operators'
import { Announcements } from './announcements'
const NotificationCenter = lazy(() => import('./notifications'))
const LegacyNodes = lazy(() => import('./legacy-nodes'))
const Migration = lazy(() => import('./migration'))
const CloudPage = lazy(() => import('./cloud/CloudPage'))

export function Console() {
  return <WorkspaceFrame render={(page) => <Content page={page} />} />
}
function Content({ page }: { page: PageKey }) {
  const { target } = useSpace()
  switch (page) {
    case 'backups':
      return <Backups />
    case 'systemJobs':
      return <SystemJobs />
    case 'overview':
      return <Dashboard />
    case 'alerts':
      return <Alerts />
    case 'tasks':
      return <Tasks />
    case 'noticeBroadcast':
    case 'members':
      return <Members />
    case 'deviceStats':
      return <DeviceStatsPage />
    case 'permissions':
      return <Permissions />
    case 'plans':
      return <PlanDirectory />
    case 'orders':
      return <OrderRecords />
    case 'payments':
      return <EPay />
    case 'ledger':
      return <Ledger />
    case 'reconcile':
      return <Finance />
    case 'withdrawals':
      return <Approvals />
    case 'coupons':
      return <CouponCenter email={target.email} key={target.email} />
    case 'referrals':
      return <ReferralCenter key={target.email} email={target.email} />
    case 'gifts':
      return <GiftCenter />
    case 'campaigns':
      return <Promotions />
    case 'legacyNodes':
      return (
        <Suspense fallback={<Empty>正在加载旧版节点…</Empty>}>
          <LegacyNodes />
        </Suspense>
      )
    case 'migration':
      return <Suspense fallback={<Empty>正在加载迁移状态…</Empty>}><Migration /></Suspense>
    case 'servers':
    case 'lines':
    case 'egress':
      return <MachineConsole />
    case 'cloud':
    case 'cloudHosts':
    case 'storage':
    case 'dns':
    case 'gtm':
    case 'cf':
    case 'certificates':
    case 'cloudConfig':
      return (
        <Suspense fallback={<Empty>正在加载云资源…</Empty>}>
          <CloudPage key={page} page={page} />
        </Suspense>
      )
    case 'noticeRules':
    case 'noticeHistory':
    case 'noticeTemplates':
    case 'tgbot':
    case 'mail':
    case 'push':
      return (
        <Suspense fallback={<Empty>正在加载消息通知…</Empty>}>
          <NotificationCenter page={page} />
        </Suspense>
      )
    case 'desk':
      return <Desk />
    case 'seats':
      return <Seats />
    case 'reception':
      return <Reception />
    case 'assistance':
      return <AssistanceCenter />
    case 'serviceStats':
      return <ServiceStats />
    case 'replies':
      return <Library section="reply" key="replies" />
    case 'assistant':
      return <Assistants />
    case 'models':
      return <Models />
    case 'knowledge':
      return <KnowledgeBase />
    case 'library':
      return <Announcements />
    case 'documents':
      return <Library section="guide" key="documents" />
    case 'versions':
    case 'config':
      return <Releases config={page === 'config'} />
    case 'audit':
      return <AuditTrail />
    case 'settings':
      return <PlatformSettings />
  }
}
function PlanDirectory() {
  const { api } = useApp()
  return api.staff?.role === 'support' ? <PlanReader /> : <Inventory />
}
function PlanReader() {
  const { data, message } = useLoad<Plan[]>('/v1/admin/catalog')
  return (
    <Card title="套餐列表">
      {message}
      {data && (
        <AdminTable
          label="套餐列表"
          items={data}
          rowKey={(p) => p.plan}
          columns={[
            ['ID', (p) => p.plan],
            ['套餐名称', (p) => p.name],
            ['流量', (p) => bytes(p.quota)],
            ['单设备带宽', (p) => bandwidth(p.bandwidth_mbps)],
            ['设备数', (p) => p.devices],
            ['价格', (p) => p.prices.map((x) => cycle(x.months) + ' ' + money(x.amount)).join('、')],
          ]}
        />
      )}
    </Card>
  )
}
function PlanBenefits({ editing }: { editing: Plan | null }) {
  const [gb, quota] = useState(editing ? String(editing.quota / 2 ** 30) : '')
  const [mbps, rate] = useState(String(editing?.bandwidth_mbps ?? 0))
  const [count, devices] = useState(String(editing?.devices ?? ''))
  const [sync, setSync] = useState(false)
  const changes = editing
    ? [
        gb &&
          Math.round(Number(gb) * 2 ** 30) !== editing.quota &&
          '流量 ' + bytes(editing.quota) + ' → ' + gb + ' GB',
        count && Number(count) !== editing.devices && '设备 ' + editing.devices + ' → ' + count + ' 台',
        mbps &&
          Number(mbps) !== (editing.bandwidth_mbps ?? 0) &&
          '带宽 ' + bandwidth(editing.bandwidth_mbps) + ' → ' + bandwidth(Number(mbps)),
      ].filter(Boolean)
    : []
  return (
    <fieldset className="planBenefits stack">
      <legend>套餐权益</legend>
      <div className="benefitFields">
        <label>
          流量（GB）
          <input
            name="quota"
            type="number"
            min="0.0000000001"
            step="any"
            required
            defaultValue={editing ? editing.quota / 2 ** 30 : ''}
            onChange={(e) => quota(e.target.value)}
          />
        </label>
        <label>
          单设备带宽（Mbps）
          <input
            name="bandwidth"
            type="number"
            min="0"
            max="100000"
            step="1"
            required
            defaultValue={editing?.bandwidth_mbps ?? 0}
            onChange={(e) => rate(e.target.value)}
          />
        </label>
        <label>
          设备数
          <input
            name="count"
            type="number"
            min="1"
            max="200"
            required
            defaultValue={editing?.devices}
            onChange={(e) => devices(e.target.value)}
          />
        </label>
      </div>
      {editing && (
        <>
          <label className="check">
            <input
              type="checkbox"
              name="syncExisting"
              checked={sync}
              onChange={(e) => setSync(e.target.checked)}
            />
            强制更新到用户（关联 {editing.users} 人，含已过期）
          </label>
          <div className="benefitPreview" aria-live="polite">
            {changes.length > 0 && <strong>{changes.join(' · ')}</strong>}
            <span>
              {sync
                ? '同步流量、设备数、带宽和权限组，之前保留的旧值也会更新。'
                : '已有用户保留原流量、设备数、带宽和权限组。'}
            </span>
            <small>个人独立设置、已用流量和赠送流量不变。</small>
          </div>
        </>
      )}
    </fieldset>
  )
}
function PlanCopy({ editing }: { editing: Plan | null }) {
  const [english, select] = useState(false)
  const [copy, set] = useState({
    name: editing?.name ?? '',
    name_en: editing?.name_en ?? '',
    description: editing?.description ?? '',
    description_en: editing?.description_en ?? '',
  })
  const name = english ? 'name_en' : 'name'
  const description = english ? 'description_en' : 'description'
  return (
    <>
      <CopyLanguage english={english} select={select} />
      <div className="two">
        <label>
          套餐编号
          <input
            name="id"
            required
            readOnly={!!editing}
            defaultValue={editing?.plan}
            maxLength={64}
            pattern="[a-zA-Z0-9_\-]+"
          />
        </label>

        <label>
          {english ? '英文套餐名称' : '套餐名称'}
          <input
            name={name}
            value={copy[name]}
            required={!english}
            maxLength={160}
            onChange={(e) => set({ ...copy, [name]: e.target.value })}
          />
        </label>
      </div>
      <RichEditor
        key={description}
        name={description}
        alignment
        label={english ? '英文套餐说明' : '套餐说明'}
        limit={1200}
        value={copy[description]}
        change={(value) => set((prev) => ({ ...prev, [description]: value }))}
      />
      {Object.entries(copy).map(
        ([key, value]) =>
          key !== name &&
          key !== description && <input type="hidden" key={key} name={key} value={value} />,
      )}
    </>
  )
}

function Inventory() {
  const { target, visit, can } = useSpace()
  const { api, notify, reload } = useApp()
  const { data: all, message, loading } = useLoad<Plan[]>('/v1/admin/catalog')
  const [coverage, setCoverage] = useState<Plan>()
  const [linkedPlan, clearLink] = usePageState('record', target.id || '')
  const fields: Fields = {
    name: ['套餐名称', 'text'],
    id: ['套餐编号', 'text'],
    visible: ['销售状态', { true: '已上架', false: '未上架' }],
    renewable: ['允许续费', yesNo],
    users: ['有效人数', 'number'],
    quota: ['流量（GB）', 'number'],
    bandwidth_mbps: ['单设备带宽（Mbps）', 'number'],
    devices: ['设备限制', 'number'],
    enabled: ['启用线路数', 'number'],
    signup: ['注册赠送', yesNo],
  }
  const defaults: Record<string, Condition> = {
    visible: { field: 'visible', op: '=', value: 'true' },
    hidden: { field: 'visible', op: '=', value: 'false' },
    renew: { field: 'renewable', op: '=', value: 'true' },
    unbound: { field: 'enabled', op: '=', value: '0' },
    signup: { field: 'signup', op: '=', value: 'true' },
  }
  const [criteria, setCriteria] = usePageState<Condition[]>('filters', () => {
    if (target.id) return [{ field: 'id', op: '=', value: target.id }]
    if (target.filter === 'unbound') return [defaults.visible, defaults.unbound]
    const x = defaults[target.filter || '']
    return x ? [x] : []
  })
  const data = all?.filter((p) =>
    matches(criteria, {
      name: p.name,
      id: p.plan,
      visible: !!p.visible,
      renewable: !!p.renewable,
      users: p.active_users,
      quota: p.quota / 2 ** 30,
      bandwidth_mbps: p.bandwidth_mbps ?? 0,
      devices: p.devices,
      enabled: p.enabled_lines,
      signup: !!p.signup,
    }),
  )
  const [editing, edit] = useState<Plan | null>()
  // Resolve a link from another screen once. Keep the original revision
  // throughout an edit, even if the list is refreshed behind the drawer.
  useEffect(() => {
    if (!linkedPlan || !all) return
    edit(all.find((p) => p.plan === linkedPlan))
    clearLink('')
  }, [all, linkedPlan, clearLink])
  const access = useLoad<AccessData>(editing === undefined ? null : '/v1/admin/access-groups')
  const { submit, busy, run } = useTask()
  const toggle = (p: Plan, key: 'visible' | 'renewable', label: string) => (
    <input
      className="nodeToggle"
      type="checkbox"
      role="switch"
      aria-label={p.name + ' ' + label}
      checked={!!p[key]}
      disabled={busy || loading}
      onChange={(e) => {
        const enabled = e.currentTarget.checked
        if (enabled && !p.prices.length) {
          notify('请先编辑套餐并填写周期价格', true)
          return
        }
        run(async () => {
          try {
            await api.request('/v1/admin/plans/switch', {
              plan: p.plan,
              version: p.version,
              field: key,
              enabled,
            })
            notify(
              p.name +
                ' · ' +
                (key === 'visible'
                  ? enabled
                    ? '已上架'
                    : '已下架'
                  : enabled
                    ? '已允许续费'
                    : '已关闭续费'),
            )
          } finally {
            reload()
          }
        })
      }}
    />
  )
  const periods = Array.from(
    new Set([1, 3, 6, 12, 24, 36, ...(editing?.prices ?? []).map((p) => p.months).filter((n) => n > 0)]),
  )
  return (
    <div className="stack">
      <Card
        title="套餐列表"
        extra={
          <div className="orderSettingsActions">
            <SortRecords kind="plans" items={(all || []).map((p) => ({ id: p.plan, name: p.name }))} />
            {api.staff?.role === 'manager' && <OrderSettings />}
            <button className="primary" onClick={() => edit(null)}>
              <Plus />
              新建套餐
            </button>
          </div>
        }
      >
        <FieldFilter
          result={data && '共 ' + data.length + ' 个'}
          fields={fields}
          initial={criteria}
          apply={setCriteria}
        />
        {message}
        {data?.length ? (
          <AdminTable
            label="套餐列表"
            items={data}
            rowKey={(p) => p.plan}
            pinFirst
            widths={{
              ID: 66,
              套餐名称: 106,
              销售状态: 76,
              允许续费: 76,
              用户数: 84,
              套餐权益: 112,
              授权节点: 116,
              起售价: 110,
              操作: 152,
            }}
            columns={[
              ['ID', (p) => p.plan],
              [
                '套餐名称',
                (p) => (
                  <>
                    <button
                      data-record={p.plan}
                      className="itemName"
                      disabled={busy || loading}
                      onClick={() => edit(p)}
                    >
                      {p.name}
                    </button>
                    {!!p.level && <small>等级 {p.level}</small>}
                    {(p.block_in || p.block_out || p.no_credit) && (
                      <small>
                        {[p.block_in && '禁转入', p.block_out && '禁转出', p.no_credit && '不折抵']
                          .filter(Boolean)
                          .join(' · ')}
                      </small>
                    )}
                  </>
                ),
              ],
              ['销售状态', (p) => toggle(p, 'visible', '销售状态')],
              ['允许续费', (p) => toggle(p, 'renewable', '允许续费')],
              [
                '用户数',
                (p) =>
                  can('members') && p.users > 0 ? (
                    <button
                      className="itemName"
                      title={'查看套餐用户，共 ' + p.users + ' 人'}
                      onClick={() => visit('members', { id: p.plan, filter: 'plan' })}
                    >
                      {p.active_users} 人有效
                    </button>
                  ) : (
                    <strong>{p.active_users} 人有效</strong>
                  ),
              ],
              [
                '套餐权益',
                (p) => (
                  <span>
                    {bytes(p.quota)} · {p.devices} 台<small>单设备 {bandwidth(p.bandwidth_mbps)}</small>
                  </span>
                ),
              ],
              [
                '授权节点',
                (p) => (
                  <button title="查看节点授权" onClick={() => setCoverage(p)}>
                    {p.enabled_lines} / {p.line_count} 条启用
                  </button>
                ),
              ],
              [
                '起售价',
                (p) => {
                  const first = p.prices
                    .filter((x) => x.months > 0)
                    .sort((a, b) => a.amount - b.amount || a.months - b.months)[0]
                  return first ? money(first.amount) + ' / ' + cycle(first.months) : '未定价'
                },
              ],
              [
                '操作',
                (p) => (
                  <>
                    <button disabled={busy || loading} onClick={() => edit(p)}>
                      编辑
                    </button>
                    <RemovePlan plan={p} />
                  </>
                ),
              ],
            ]}
          />
        ) : (
          data && <Empty>{all?.length ? '没有符合条件的套餐' : '暂无套餐'}</Empty>
        )}
        {coverage && data && <PlanCoverageDrawer items={data} current={coverage} choose={setCoverage} />}
      </Card>
      {editing !== undefined && (
        <Modal
          drawer
          title={editing ? '编辑套餐' : '新建套餐'}
          locked={busy}
          close={() => edit(undefined)}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              if (!access.data) return
              const id = editing?.plan ?? field(f, 'id')
              const prices: Price[] = []
              for (const months of periods) {
                const raw = field(f, 'period' + months)
                const previous = editing?.prices.find((p) => p.months === months)
                if (raw) prices.push({ ...previous, months, amount: cents(raw) })
                else if (previous?.campaign) throw new Fault('conflict')
              }
              const p: Product = {
                plan: id,
                name_en: field(f, 'name_en'),
                description: field(f, 'description'),
                description_en: field(f, 'description_en'),
                prices,
                renewable: editing?.renewable ?? false,
                visible: editing?.visible ?? false,
                advance: f.has('advance'),
                level: Number(f.get('level')),
                block_in: !f.has('allow_in'),
                block_out: !f.has('allow_out'),
                no_credit: !f.has('credit'),
              }
              if (!field(f, 'name')) return notify('请填写中文套餐名称', true)
              for (const value of [p.description, p.description_en]) {
                if (value && (value.length > 1200 || new TextEncoder().encode(value).length > 4096))
                  return notify('套餐说明过长，请检查中英文内容', true)
              }
              if (!prices.length && (p.visible || p.renewable)) {
                notify('上架或开放续费前请先填写周期价格', true)
                return
              }
              await api.request('/v1/admin/plans/save', {
                version: editing?.version || '',
                sync_existing: editing ? f.has('syncExisting') : undefined,
                plan: {
                  id,
                  name: field(f, 'name'),
                  bandwidth_mbps: Number(f.get('bandwidth')),
                  devices: Number(f.get('count')),
                  quota: Math.round(Number(f.get('quota')) * 2 ** 30),
                },
                product: p,
                groups: f.getAll('accessGroup'),
              })
              notify(
                !editing
                  ? '套餐已创建'
                  : f.has('syncExisting')
                    ? '套餐及关联权益已更新，个人设置已保留'
                    : '套餐已更新，已有用户保留原权益',
              )
              edit(undefined)
              reload()
            })}
          >
            <PlanCopy editing={editing} />
            <PlanBenefits editing={editing} />
            <fieldset className="options">
              <legend>权限组</legend>
              {access.message}
              {access.data?.groups.map((g) => (
                <label className="check" key={g.id}>
                  <input
                    type="checkbox"
                    name="accessGroup"
                    value={g.id}
                    defaultChecked={editing?.groups.includes(g.id)}
                  />
                  {g.name}（{g.lines.length} 个节点）
                </label>
              ))}
              {access.data && !access.data.groups.length && (
                <small>暂无权限组，请先在「权限组管理」中创建。</small>
              )}
              <small>可选择多个组，重复节点只下发一次。套餐上架前需有启用的节点。</small>
            </fieldset>
            <strong>周期定价</strong>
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
                    defaultValue={(editing?.prices.find((p) => p.months === n)?.amount ?? 0) / 100 || ''}
                  />
                </label>
              ))}
            </div>
            <label className="check">
              <input type="checkbox" name="advance" defaultChecked={editing?.advance} />
              允许提前开启新周期
            </label>
            <strong>套餐变更</strong>
            <label>
              套餐等级
              <input
                type="number"
                name="level"
                min="0"
                max="9999"
                defaultValue={editing?.level ?? 0}
                required
              />
            </label>
            <label className="check">
              <input type="checkbox" name="allow_in" defaultChecked={!editing?.block_in} />
              允许从其他套餐转入
            </label>
            <label className="check">
              <input type="checkbox" name="allow_out" defaultChecked={!editing?.block_out} />
              允许转到其他套餐
            </label>
            <label className="check">
              <input type="checkbox" name="credit" defaultChecked={!editing?.no_credit} />
              参与套餐折抵
            </label>
            <p className="muted">
              数值越大，等级越高。全局订单设置及转入、转出两款套餐都允许时才会折抵。
            </p>
            <EditorBar busy={busy}>
              <button className="primary" disabled={busy || !access.data}>
                保存
              </button>
            </EditorBar>
          </form>
        </Modal>
      )}
    </div>
  )
}

type PayMethod = {
  priority?: number
  updated_at?: number
  channel: string
  name: string
  url: string
  pid: string
  type: string
  origin: string
  revision: number
  enabled: boolean
}
function PaymentCheck({ method, close }: { method: PayMethod; close: () => void }) {
  const { visit } = useSpace()
  const { data, message } = useLoad<{
    revision: number
    valid: boolean
    last_paid?: number
    pending: number
    failure?: { time: number; revision: number; reason: string }
  }>('/v1/admin/epay/' + encodeURIComponent(method.channel) + '/health')
  return (
    <Modal drawer title="收款核查" close={close}>
      <div className="stack">
        <div className="drawerLead">
          <strong>{method.name}</strong>
          <small>收款渠道</small>
        </div>
        {message}
        {data && (
          <>
            <p>
              第 {data.revision} 版 · {data.valid ? '本地配置校验通过' : '配置不完整'}
            </p>
            <small>只读检查配置和历史记录，不会向网关发送测试付款。统计包含该渠道的旧版本。</small>
            <p>
              最近渠道入账　{data.last_paid ? new Date(data.last_paid * 1000).toLocaleString() : '暂无'}
            </p>
            <p>
              最近回调异常　
              {data.failure
                ? new Date(data.failure.time * 1000).toLocaleString() +
                  ' · 第 ' +
                  data.failure.revision +
                  ' 版 · ' +
                  data.failure.reason
                : '暂无记录'}
            </p>
            <button onClick={() => visit('orders', { channel: method.channel, filter: 'pending' })}>
              查看待支付订单（{data.pending}）
            </button>
            <button onClick={() => visit('orders', { channel: method.channel })}>全部关联订单</button>
          </>
        )}
      </div>
    </Modal>
  )
}
function EPay() {
  const { api, notify, reload } = useApp()
  const { data: settings, message } = useLoad<{ methods: PayMethod[]; external: boolean }>(
    '/v1/admin/epay',
  )
  const { submit, busy, run } = useTask()
  const [data, edit] = useState<PayMethod>()
  const [checking, check] = useState<PayMethod>()
  const [status, limit] = useState(''),
    [kind, type] = useState(''),
    [term, find] = useState('')
  const methods =
    settings?.methods.filter(
      (v) =>
        (!status || v.enabled === (status === 'on')) &&
        (!kind || v.type === kind) &&
        v.name.toLowerCase().includes(term.trim().toLowerCase()),
    ) || []
  if (message || !settings) return message
  const add = () =>
    edit({
      channel: 'new',
      name: '',
      url: '',
      pid: '',
      type: '',
      origin: settings.methods[0]?.origin || '',
      revision: 0,
      enabled: false,
    })
  const channels: Record<string, string> = { alipay: '支付宝', wxpay: '微信支付', qqpay: 'QQ 钱包' }
  return (
    <Card
      title="支付方式"
      extra={
        <div className="actions">
          <button onClick={reload}>刷新</button>
          <button className="primary" disabled={settings.external} onClick={add}>
            <Plus />
            添加支付方式
          </button>
        </div>
      }
    >
      <ListFilter result={methods && '共 ' + methods.length + ' 个'}>
        <div className="finder">
          <input
            aria-label="查找支付渠道"
            type="search"
            placeholder="输入渠道名称"
            onChange={(e) => find(e.target.value)}
          />
          <select aria-label="支付类型" onChange={(e) => type(e.target.value)}>
            <option value="">全部类型</option>
            {Object.entries(channels).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          <select aria-label="启用状态" onChange={(e) => limit(e.target.value)}>
            <option value="">全部状态</option>
            <option value="on">已启用</option>
            <option value="off">未启用</option>
          </select>
        </div>
      </ListFilter>
      {methods.length === 0 ? (
        <Empty>暂无易支付方式</Empty>
      ) : (
        <AdminTable
          label="支付方式列表"
          items={methods}
          rowKey={(v) => v.channel}
          widths={{ 排序: 56 }}
          columns={[
            ...(!settings.external && settings.methods.length > 1
              ? [
                  [
                    '排序',
                    (v: PayMethod) => (
                      <SortHandle
                        items={settings.methods.map((m) => m.channel)}
                        id={v.channel}
                        disabled={busy || !!(status || kind || term.trim())}
                        onReorder={(before, after) =>
                          run(async () => {
                            try {
                              await api.request('/v1/admin/epay/sort', { before, after })
                              notify('排序已保存')
                            } finally {
                              reload()
                            }
                          })
                        }
                      />
                    ),
                  ] as [string, (v: PayMethod) => React.ReactNode],
                ]
              : []),
            [
              '显示名称',
              (v) => (
                <>
                  <button className="itemName" title="收款核查" onClick={() => check(v)}>
                    {v.name}
                  </button>
                </>
              ),
            ],
            [
              '状态',
              (v) => (
                <span className={'recordBadge ' + (v.enabled ? 'good' : '')}>
                  {v.enabled ? '已启用' : '未启用'}
                </span>
              ),
            ],
            ['支付接口', () => '易支付'],
            ['支付渠道', (v) => channels[v.type] || '收银台选择'],
            [
              '商户号尾号',
              (v) =>
                v.pid ? '••••' + v.pid.slice(-Math.min(4, Math.ceil(v.pid.length / 2))) : '未配置',
            ],
            ['最近修改', (v) => (v.updated_at ? new Date(v.updated_at * 1000).toLocaleString() : '—')],
            [
              '操作',
              (v) => (
                <>
                  <button disabled={settings.external} onClick={() => edit(v)}>
                    编辑
                  </button>
                </>
              ),
            ],
          ]}
        />
      )}
      {settings.external ? (
        <p>当前服务已配置其他收银台。切换前请先停用该服务的收款配置。</p>
      ) : (
        <p className="caption">已启用的支付方式按列表顺序展示，用户付款时自行选择。</p>
      )}
      {checking && <PaymentCheck method={checking} close={() => check(undefined)} />}
      {data && (
        <Modal
          title={data.revision ? '编辑易支付' : '添加易支付'}
          locked={busy}
          close={() => edit(undefined)}
        >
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
              const name = field(f, 'name')
              if (
                !name ||
                settings.methods.some(
                  (v) => v.channel !== data.channel && v.name.toLowerCase() === name.toLowerCase(),
                )
              ) {
                notify('请填写不重复的显示名称', true)
                return
              }
              await api.request('/v1/admin/epay', {
                channel: data.channel,
                name,
                url,
                pid,
                key: secret,
                origin: field(f, 'origin'),
                type: field(f, 'type'),
                enabled: f.has('enabled'),
                revision: data.revision,
              })
              edit(undefined)
              notify('易支付配置已保存')
              reload()
            })}
          >
            <label>
              显示名称
              <input
                name="name"
                required
                maxLength={40}
                defaultValue={data.name}
                placeholder="例如：微信支付"
              />
            </label>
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
            <EditorBar busy={busy}>
              <button className="primary" disabled={busy}>
                保存配置
              </button>
            </EditorBar>
          </form>
        </Modal>
      )}
    </Card>
  )
}
