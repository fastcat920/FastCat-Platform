import { CopyLanguage } from './copy-language'
import { RichEditor } from './rich-editor'
import { useSpace } from './workspace'
import { usePageState } from './page-state'
import { useState } from 'react'
import { ChevronDown, Plus, Megaphone, AlertTriangle, Siren, Tag, Wrench } from 'lucide-react'
import { AdminTable } from './admin-table'
import { key } from './api'
import { Card, Modal, Empty, useApp, useLoad, useQuery, useTask, now } from './ui'
import { FieldFilter, type Condition, type Fields, matches, yesNo } from './field-filter'
import { Preview, RichText } from './site'
import { timestamp } from './operators'
import { AnnouncementStats } from './announcement-stats'
import './announcement.css'

const root = '/v1/admin/announcements'
export const levels = {
  normal: '普通',
  important: '重要',
  urgent: '紧急',
  maintenance: '节点维护',
  marketing: '优惠活动',
}
const icons = {
  normal: Megaphone,
  important: AlertTriangle,
  urgent: Siren,
  maintenance: Wrench,
  marketing: Tag,
}
const screens = { site: '官网', member: '会员中心', app: '客户端' }
const systems = {
  ios: 'iOS',
  android: 'Android',
  macos: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
  tvos: 'tvOS',
}
const states = { draft: '草稿', planned: '待发布', live: '已发布', expired: '已到期', hidden: '已下架' }
const languages = { zh: '仅中文', en: '含英文' }
type Level = keyof typeof levels
type Policy = Target & {
  level: Level
  site: boolean
  member: boolean
  app: boolean
  platforms: string[]
  device?: keyof typeof deviceModes
  channels?: Channel[]
  wait?: number
  silent?: boolean
}
type Article = {
  id: string
  number: number
  title: string
  body: string
  title_en?: string
  body_en?: string
  revision: number
  locale: 'zh' | 'en'
  published: boolean
  pinned: boolean
  starts: number
  ends: number
  updated: number
  round: number
  policy: Policy
}
type Panel = 'stats' | 'edit' | 'preview' | 'hide' | 'remove' | 'again'
type Action = 'publish' | 'draft' | 'pin' | 'hide' | 'remove' | 'again'
const titles = {
  edit: '编辑公告',
  preview: '预览公告',
  stats: '效果分析',
  hide: '下架公告',
  remove: '删除公告',
  again: '再次提醒',
}
const fields: Fields = {
  title: ['标题', 'text'],
  number: ['ID', 'number'],
  level: ['类型', levels],
  state: ['发布状态', states],
  pinned: ['置顶', yesNo],
  locale: ['语言', languages],
  area: ['展示范围', 'text'],
}
const keys = <T extends object>(o: T) => Object.keys(o) as (keyof T)[]
const defaults = (level: Level): Policy => ({
  level,
  device: level === 'marketing' ? 'inbox' : undefined,
  site: level !== 'marketing',
  member: true,
  app: true,
  platforms: [],
})
const deviceModes = {
  smart: '最近活跃的 1 台设备',
  mobile: '最近活跃的 1 台手机',
  all: '全部可用设备',
  inbox: '仅站内展示',
}
const channels = { push: '客户端推送', telegram: 'Telegram', mail: '邮件' }
type Channel = keyof typeof channels
const preferred: Record<Level, Channel[]> = {
  maintenance: [],
  normal: [],
  important: ['push', 'telegram'],
  urgent: ['push', 'telegram', 'mail'],
  marketing: ['push'],
}
function enabledChannels(p: Policy) {
  if ((!p.member && !p.app) || p.device === 'inbox') return []
  return (p.channels?.length ? p.channels : preferred[p.level]).filter((k) => p.app || k !== 'push')
}
type Distribution = {
  saved: boolean
  enabled: boolean
  channels: (Channel | 'inbox')[]
  mode: string
  delay: number
}
function hint(p: Policy, pinned: boolean, actual?: Distribution) {
  if (!p.member && !p.app) return '仅官网展示'
  const out = actual ? actual.channels.filter((k): k is Channel => k !== 'inbox') : enabledChannels(p)
  const prompt = p.level === 'urgent' && !p.silent && p.device !== 'inbox'
  const wait =
    (actual?.delay || p.wait || (p.level === 'urgent' ? 900 : p.level === 'important' ? 600 : 300)) / 60
  const primary = out.filter((k) => p.level !== 'urgent' || k !== 'mail')
  const text = (items: Channel[]) =>
    items
      .map((k) =>
        k === 'push'
          ? channels.push +
            '（' +
            deviceModes[p.device || (p.level === 'urgent' ? 'all' : 'smart')] +
            '）'
          : channels[k],
      )
      .join('、')
  const desc =
    actual?.saved && actual.mode === 'priority'
      ? text(out) + '（按顺序尝试）'
      : actual?.saved && actual.mode === 'parallel' && p.level !== 'urgent'
        ? text(out)
        : p.level === 'urgent' && actual?.mode !== 'unread'
          ? [text(primary), out.includes('mail') ? wait + ' 分钟未读再发邮件' : '']
              .filter(Boolean)
              .join('，')
          : out.map((k, i) => (i ? wait + ' 分钟未读再发' + channels[k] : text([k]))).join('，')
  return [
    p.level === 'normal'
      ? '消息中心 · 公告'
      : p.level === 'marketing'
        ? '商店横幅及公告列表'
        : '首页套餐上方横幅及公告列表',
    pinned ? '列表置顶' : '',
    prompt ? '前台提醒一次' : '',
    desc,
    p.level === 'marketing' && out.length ? '仅提醒已订阅用户，每人 24 小时最多一次' : '',
  ]
    .filter(Boolean)
    .join(' · ')
}
const audiences = { plans: '指定套餐', groups: '指定权限组', nodes: '指定节点' }
const segments = { active: '套餐有效', expired: '套餐已过期', new: '尚未开通' }
type Scope = keyof typeof audiences
type Option = { id: string; name: string }
type Catalog = Record<Scope, Option[]>
type Target = {
  plans?: string[]
  groups?: string[]
  nodes?: string[]
  segment?: keyof typeof segments
  minVersion?: string
  maxVersion?: string
  minBuild?: number
  maxBuild?: number
}
const versioned = (p: Policy) => !!(p.minVersion || p.maxVersion || p.minBuild || p.maxBuild)
const privatePolicy = (p: Policy) =>
  !!(versioned(p) || p.segment || keys(audiences).some((k) => p[k]?.length))
function targetError(p: Policy) {
  const valid = /^(0|[1-9]\d{0,7})(\.(0|[1-9]\d{0,7})){2}$/
  if ([p.minVersion, p.maxVersion].some((v) => v && !valid.test(v)))
    return '请输入三段版本号，例如 1.2.0'
  if (
    p.minVersion &&
    p.maxVersion &&
    p.minVersion.localeCompare(p.maxVersion, 'en', { numeric: true }) > 0
  )
    return '最低版本不能超过最高版本'
  if (
    [p.minBuild, p.maxBuild].some(
      (n) => n !== undefined && (n <= 0 || n > 2100000000 || !Number.isInteger(n)),
    )
  )
    return '构建号必须是 1 至 2100000000 的整数'
  if (p.minBuild && p.maxBuild && p.minBuild > p.maxBuild) return '最低构建号不能超过最高构建号'
  return ''
}
function targetLabel(p: Policy) {
  return [
    p.segment && segments[p.segment],
    ...keys(audiences).map((k) => (p[k]?.length ? audiences[k] + ' ' + p[k]?.length : '')),
    p.minVersion && '≥ ' + p.minVersion,
    p.maxVersion && '≤ ' + p.maxVersion,
    p.minBuild && '构建 ≥ ' + p.minBuild,
    p.maxBuild && '构建 ≤ ' + p.maxBuild,
  ]
    .filter(Boolean)
    .join(' · ')
}
function TargetPick({
  options,
  selected,
  scope,
  toggle,
}: {
  options: Option[]
  selected: string[]
  scope: Scope
  toggle: (ids: string[]) => void
}) {
  const [filter, search] = useState('')
  const names = new Map(options.map((o) => [o.id, o.name]))
  const all = [
    ...selected.filter((id) => !names.has(id)).map((id) => ({ id, name: '已移除 · ' + id })),
    ...options,
  ]
  const rows = all.filter((o) =>
    (o.name + ' ' + o.id).toLowerCase().includes(filter.trim().toLowerCase()),
  )
  return (
    <details className="annPick">
      <summary>
        {audiences[scope]}
        <span>{selected.length ? '已选 ' + selected.length : '不限'}</span>
        <ChevronDown size={15} />
      </summary>
      <div className="annPickBody">
        {all.length > 7 && (
          <input
            type="search"
            placeholder="按名称或 ID 筛选"
            aria-label={'搜索' + audiences[scope]}
            value={filter}
            onChange={(e) => search(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') e.preventDefault()
            }}
          />
        )}
        <div className="annChoices annTargetList">
          {rows.map((o) => (
            <label key={o.id}>
              <input
                type="checkbox"
                checked={selected.includes(o.id)}
                disabled={!selected.includes(o.id) && selected.length >= 100}
                onChange={(e) =>
                  toggle(e.target.checked ? [...selected, o.id] : selected.filter((x) => x !== o.id))
                }
              />
              <span>
                {o.name}
                <small>{o.id}</small>
              </span>
            </label>
          ))}
          {rows.length === 0 && <small>暂无匹配项</small>}
        </div>
        {!!selected.length && (
          <button type="button" className="link" onClick={() => toggle([])}>
            清空选择
          </button>
        )}
      </div>
    </details>
  )
}
type Estimate = { accounts: number; devices: number; endpoints: number }
function AudienceSettings({
  p,
  configure,
  invalid,
}: {
  p: Policy
  configure: (o: Partial<Policy>) => void
  invalid: string
}) {
  const { api } = useApp()
  const { data, message } = useLoad<Catalog>(root + '/options')
  const [estimating, setBusy] = useState(false)
  const [result, update] = useState<{ stamp: string; value?: Estimate }>()
  const stamp = JSON.stringify(p)
  const estimate = async () => {
    setBusy(true)
    try {
      update({ stamp, value: await api.request<Estimate>(root + '/preview', p) })
    } catch {
      update({ stamp })
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="annTargets">
      <label>
        接收对象
        <select
          value={p.segment || ''}
          onChange={(e) => configure({ segment: (e.target.value || undefined) as Target['segment'] })}
        >
          <option value="">全部账号</option>
          {keys(segments).map((k) => (
            <option key={k} value={k}>
              {segments[k]}
            </option>
          ))}
        </select>
      </label>
      <small>同一项可多选，跨项须同时满足。节点按账号授权范围匹配，个人权限组优先。</small>
      {message}
      {data &&
        keys(audiences).map((k) => (
          <TargetPick
            key={k}
            options={data[k]}
            selected={p[k] || []}
            scope={k}
            toggle={(ids) => configure({ [k]: ids.length ? ids : undefined })}
          />
        ))}
      {p.app && (
        <details className="annPick">
          <summary>
            客户端版本<span>{versioned(p) ? '已限制' : '不限'}</span>
            <ChevronDown size={15} />
          </summary>
          <div className="annPickBody">
            <small>指定版本后仅在匹配的客户端展示。未上报版本的设备不参与对应筛选。</small>
            <div className="annRange">
              {(['minVersion', 'maxVersion'] as const).map((k) => (
                <label key={k}>
                  {k === 'minVersion' ? '最低版本' : '最高版本'}
                  <input
                    value={p[k] || ''}
                    placeholder="1.2.0"
                    onChange={(e) => configure({ [k]: e.target.value.trim() || undefined })}
                  />
                </label>
              ))}
              {(['minBuild', 'maxBuild'] as const).map((k) => (
                <label key={k}>
                  {k === 'minBuild' ? '最低构建号' : '最高构建号'}
                  <input
                    type="number"
                    min="1"
                    max="2100000000"
                    placeholder="不限"
                    value={p[k] ?? ''}
                    onChange={(e) =>
                      configure({ [k]: e.target.value ? Number(e.target.value) : undefined })
                    }
                  />
                </label>
              ))}
            </div>
          </div>
        </details>
      )}
      {privatePolicy(p) && (
        <small>
          {versioned(p) ? '已关闭官网和会员中心展示。' : '已关闭官网公开展示。'}清空条件后可重新开启。
        </small>
      )}
      {(p.member || p.app) && (
        <div className="annEstimate">
          <button type="button" disabled={!!invalid || estimating} onClick={estimate}>
            {estimating ? '正在统计…' : '预估覆盖'}
          </button>
          {result?.stamp === stamp &&
            (result.value ? (
              <div role="status">
                匹配 {result.value.accounts} 个账号 · {result.value.devices} 台设备
                <small>
                  其中 {result.value.endpoints}{' '}
                  个账号有可用的客户端提醒设备。实际发送还受个人偏好和渠道状态影响。
                </small>
              </div>
            ) : (
              <small role="alert">暂时无法统计，请检查已选对象是否仍存在。</small>
            ))}
        </div>
      )}
    </section>
  )
}
function DistributionPreview({ article: a }: { article: Article }) {
  const p = a.policy
  return (
    <div className="annDistribution">
      {keys(screens).map((k) => (
        <div key={k}>
          <strong>{screens[k]}</strong>
          <span>
            {p[k]
              ? k === 'app'
                ? p.platforms.length
                  ? p.platforms.map((x) => systems[x as keyof typeof systems]).join('、')
                  : '六端'
                : '展示'
              : k === 'site' && privatePolicy(p)
                ? '定向公告不公开'
                : k === 'member' && versioned(p)
                  ? '仅目标版本'
                  : '不展示'}
          </span>
        </div>
      ))}
    </div>
  )
}
function ChannelPlan({ article: a }: { article: Article }) {
  const p = a.policy
  const { data, message } = useQuery<Distribution>(root + '/distribution', p)
  const blocked = data ? enabledChannels(p).filter((c) => !data.channels.includes(c)) : []
  return (
    <div className="stack">
      <DistributionPreview article={a} />
      {message}
      {(p.member || p.app) && (
        <>
          <small className="annDeliveryHint">
            {data && !data.enabled ? '对应通知规则已停用，不发送提醒。' : hint(p, a.pinned, data)}
          </small>
          {data && (
            <small>
              外部通知 ·{' '}
              {data.channels
                .filter((k): k is Channel => k !== 'inbox')
                .map((k) => channels[k])
                .join('、') || '无'}
              {blocked.length > 0 && '。通知规则已排除 ' + blocked.map((k) => channels[k]).join('、')}
              {p.device === 'inbox'
                ? '。仅站内展示'
                : '。实际发送还会排除未绑定、已退订或不符合设备条件的接收人。'}
            </small>
          )}
        </>
      )}
    </div>
  )
}
function DeliverySettings({ p, configure }: { p: Policy; configure: (o: Partial<Policy>) => void }) {
  const active = enabledChannels(p)
  if (!p.member && !p.app) return null
  return (
    <>
      <label>
        提醒设备
        <select
          value={p.device || ''}
          onChange={(e) =>
            configure({ device: e.target.value as Policy['device'], channels: undefined })
          }
        >
          <option value="">跟随类型</option>
          {keys(deviceModes).map((k) => (
            <option key={k} value={k}>
              {deviceModes[k]}
            </option>
          ))}
        </select>
      </label>
      {p.device !== 'inbox' && (
        <>
          <div>
            <label>外部提醒渠道</label>
            <div className="annChoices">
              {keys(channels)
                .filter((k) => p.app || k !== 'push')
                .map((k) => (
                  <label key={k}>
                    <input
                      type="checkbox"
                      checked={active.includes(k)}
                      onChange={(e) => {
                        const picked = keys(channels).filter((key) =>
                          key === k ? e.target.checked : active.includes(key),
                        )
                        configure(
                          picked.length
                            ? { channels: picked }
                            : { device: 'inbox', channels: undefined },
                        )
                      }}
                    />
                    {channels[k]}
                  </label>
                ))}
            </div>
          </div>
          {(p.level === 'urgent' ? active.includes('mail') : active.length > 1) && (
            <label>
              未读补发间隔
              <select value={p.wait || 0} onChange={(e) => configure({ wait: Number(e.target.value) })}>
                <option value={0}>跟随类型</option>
                {[5, 10, 15, 30, 60, 180, 360].map((n) => (
                  <option key={n} value={n * 60}>
                    {n} 分钟
                  </option>
                ))}
              </select>
            </label>
          )}
          {p.level === 'urgent' && (
            <div className="annChoices">
              <label>
                <input
                  className="nodeToggle"
                  type="checkbox"
                  role="switch"
                  checked={!p.silent}
                  onChange={(e) => configure({ silent: !e.target.checked })}
                />
                每个账号前台提醒一次
              </label>
            </div>
          )}
        </>
      )}
      <small>通知规则和个人偏好优先。免打扰期间仅站内展示，已读后停止补发。</small>
    </>
  )
}
const fresh = (): Article => ({
  id: key(),
  number: 0,
  title: '',
  body: '',
  revision: 0,
  locale: 'zh',
  published: false,
  pinned: false,
  starts: 0,
  ends: 0,
  updated: 0,
  round: 0,
  policy: defaults('normal'),
})
function state(a: Article): keyof typeof states {
  if (!a.published) return a.round ? 'hidden' : 'draft'
  if (a.starts > now()) return 'planned'
  return a.ends && a.ends <= now() ? 'expired' : 'live'
}
const area = (p: Policy) =>
  keys(screens)
    .filter((k) => p[k])
    .map((k) =>
      k === 'app' && p.platforms.length
        ? p.platforms.map((s) => systems[s as keyof typeof systems]).join('、')
        : screens[k],
    )
    .join('、')
const local = (stamp: number) =>
  stamp
    ? new Date((stamp - new Date(stamp * 1000).getTimezoneOffset() * 60) * 1000)
        .toISOString()
        .slice(0, 16)
    : ''
const epoch = (value: string) => (value ? Math.floor(new Date(value).valueOf() / 1000) : 0)

export function Announcements() {
  const { api, notify, reload } = useApp()
  const { data, message, loading } = useLoad<Article[]>(root, 30000, true)
  const { can, visit } = useSpace()
  const [filter, filterBy] = usePageState<Condition[]>('filters', [])
  const [dialog, open] = useState<{ kind: Panel; article: Article }>()
  const [page, turn] = usePageState('page', 0)
  const { busy, run } = useTask()
  const show = (kind: Panel, article: Article) => open({ kind, article })
  const close = () => open(undefined)
  const save = (article: Article, action: Action) =>
    run(async () => {
      await api.request(root, { article, action })
      close()
      reload()
      notify(
        action === 'draft'
          ? '已保存草稿'
          : action === 'publish'
            ? article.starts > now()
              ? '已安排定时发布'
              : '公告已发布'
            : action === 'pin'
              ? '置顶状态已更新'
              : action === 'hide'
                ? '已下架'
                : action === 'again'
                  ? '已安排再次提醒'
                  : '公告已删除',
      )
    })
  const items =
    data?.filter((a) =>
      matches(filter, {
        title: a.title,
        number: a.number,
        level: a.policy.level,
        state: state(a),
        pinned: a.pinned,
        locale: a.title_en || a.body_en || a.locale === 'en' ? 'en' : 'zh',
        area: area(a.policy),
      }),
    ) || []
  const index = Math.min(page, Math.max(0, Math.ceil(items.length / 30) - 1))
  const toggle = (a: Article) => (
    <input
      className="nodeToggle"
      type="checkbox"
      role="switch"
      aria-label={a.title + ' 置顶'}
      checked={a.pinned}
      disabled={busy || loading}
      onChange={() => save(a, 'pin')}
    />
  )
  const ad = dialog?.article
  return (
    <Card
      title="公告"
      extra={
        <button className="primary" onClick={() => show('edit', fresh())}>
          <Plus />
          新建公告
        </button>
      }
    >
      {message}
      <FieldFilter
        result={items && '共 ' + items.length + ' 条'}
        fields={fields}
        initial={filter}
        apply={(v) => {
          turn(0)
          filterBy(v)
        }}
      />
      <AdminTable
        label="公告列表"
        rowKey={(a) => a.id}
        widths={{
          ID: 60,
          发布状态: 96,
          置顶: 66,
          公告标题: 218,
          类型: 75,
          展示范围: 158,
          发布时间: 166,
          操作: 97,
        }}
        items={items.slice(index * 30, index * 30 + 30)}
        columns={[
          ['ID', (a) => a.number],
          ['发布状态', (a) => states[state(a)]],
          ['置顶', (a) => toggle(a)],
          [
            '公告标题',
            (a) => (
              <button className="annLink" onClick={() => show('preview', a)}>
                {a.title}
              </button>
            ),
          ],
          ['类型', (a) => <span className={'annType ' + a.policy.level}>{levels[a.policy.level]}</span>],
          [
            '展示范围',
            (a) => (
              <div className="annStamp">
                {area(a.policy)}
                {targetLabel(a.policy) && <small>{targetLabel(a.policy)}</small>}
              </div>
            ),
          ],
          [
            '发布时间',
            (a) => (
              <div className="annStamp">
                {!a.published && '—'}
                {a.published && timestamp(a.starts || a.updated)}
              </div>
            ),
          ],
          [
            '操作',
            (a) => (
              <>
                <button onClick={() => show('edit', a)}>编辑公告</button>
                <button
                  disabled={busy || loading}
                  onClick={() =>
                    a.published && state(a) !== 'expired'
                      ? show('hide', a)
                      : show('edit', {
                          ...a,
                          published: false,
                          starts: 0,
                          ends: a.ends > now() ? a.ends : 0,
                        })
                  }
                >
                  {state(a) === 'planned' ? '取消定时' : state(a) === 'live' ? '下架公告' : '发布公告'}
                </button>
                <button onClick={() => show('stats', a)}>效果分析</button>
                {can('noticeHistory') && a.round > 0 && (
                  <button onClick={() => visit('noticeHistory', { filter: 'article', id: String(a.number) })}>
                    发送记录
                  </button>
                )}
                {state(a) === 'live' && (a.policy.member || a.policy.app) && (
                  <button onClick={() => show('again', a)}>再次提醒</button>
                )}
                <button
                  onClick={() =>
                    show('edit', {
                      ...a,
                      id: key(),
                      number: 0,
                      published: false,
                      revision: 0,
                      round: 0,
                      starts: 0,
                      ends: 0,
                      pinned: false,
                    })
                  }
                >
                  复制公告
                </button>
                <button className="danger" onClick={() => show('remove', a)}>
                  删除公告
                </button>
              </>
            ),
          ],
        ]}
      />
      {data && !items.length && <Empty>{filter.length ? '没有符合条件的公告' : '暂无公告'}</Empty>}
      {items.length > 30 && (
        <div className="actions">
          <button disabled={!index} onClick={() => turn(index - 1)}>
            上一页
          </button>
          {index + 1} / {Math.ceil(items.length / 30)}
          <button disabled={(index + 1) * 30 >= items.length} onClick={() => turn(index + 1)}>
            下一页
          </button>
        </div>
      )}
      {dialog && ad && (
        <Modal
          locked={busy}
          close={close}
          detail={dialog.kind === 'stats' ? 'large' : dialog.kind === 'preview' ? 'normal' : undefined}
          title={
            dialog.kind === 'edit' && !ad.revision
              ? '新建公告'
              : dialog.kind === 'hide' && state(ad) === 'planned'
                ? '取消定时'
                : titles[dialog.kind]
          }
        >
          {dialog.kind === 'edit' ? (
            <Editor article={ad} save={save} busy={busy} />
          ) : dialog.kind === 'stats' ? (
            <AnnouncementStats id={ad.id} title={ad.title} published={ad.published} />
          ) : dialog.kind === 'preview' ? (
            <div className="stack">
              <ChannelPlan article={ad} />
              <AnnouncementPreview a={ad} />
            </div>
          ) : (
            <div className="stack">
              <strong>{ad.title}</strong>
              <p>
                {dialog.kind === 'again'
                  ? '将开始新一轮提醒，已阅读的用户也可能再次收到消息。'
                  : dialog.kind === 'hide'
                    ? '公告将停止展示，尚未发送的提醒将取消。'
                    : '从列表移除公告并停止展示，保留历史记录。'}
              </p>
              <button
                disabled={busy}
                className={dialog.kind === 'again' ? 'primary' : 'danger'}
                onClick={() => save(ad, dialog.kind as Action)}
              >
                确认
                {dialog.kind === 'hide' && state(ad) === 'planned' ? '取消定时' : titles[dialog.kind]}
              </button>
            </div>
          )}
        </Modal>
      )}
    </Card>
  )
}
function Editor({
  article,
  save,
  busy,
}: {
  article: Article
  save: (a: Article, action: Action) => void
  busy: boolean
}) {
  const [a, set] = useState(article)
  const [english, select] = useState(false)
  const p = a.policy
  const [advanced, expand] = useState(false)
  const [custom, customize] = useState(!!article.revision)
  const patch = (d: Partial<Article>) => set({ ...a, ...d })
  const configure = (d: Partial<Policy>) => {
    customize(true)
    const next = { ...p, ...d }
    if (privatePolicy(next)) {
      next.site = false
      if (!next.app && !next.member) next.member = true
    }
    if (versioned(next)) {
      next.member = false
      next.app = true
    }
    if (!next.app && next.channels?.includes('push')) {
      next.channels = next.channels.filter((k) => k !== 'push')
      if (!next.channels.length) {
        next.device = 'inbox'
        next.channels = undefined
      }
    }
    if (!next.app && !next.member) {
      next.channels = undefined
      next.device = undefined
    }
    patch({ policy: next })
  }
  const invalid =
    targetError(p) ||
    (new TextEncoder().encode(a.title_en?.trim() ?? '').length > 180
      ? '英文标题过长，请控制在 180 字节内'
      : '') ||
    (new TextEncoder().encode(a.body_en?.trim() ?? '').length > 4800
      ? '英文正文过长，请控制在 4800 字节内'
      : '') ||
    (english && (!a.title.trim() || !a.body.trim()) ? '请在「中文」中填写标题和正文' : '') ||
    (!area(p)
      ? '请至少选择一个展示位置'
      : a.ends && a.ends <= Math.max(a.starts, now())
        ? '下架时间须晚于发布时间和当前时间'
        : new TextEncoder().encode(a.title.trim()).length > 180
          ? '标题过长，中文建议不超过 60 字'
          : new TextEncoder().encode(a.body.trim()).length > 4800
            ? '正文过长，中文建议不超过 1600 字'
            : '')
  const ready = !!a.title.trim() && !!a.body.trim() && !invalid && !busy
  return (
    <form
      className="stack annEdit"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) save(a, 'publish')
      }}
    >
      <CopyLanguage english={english} select={select} />
      <label>
        {english ? '英文标题' : '标题'}
        <input
          required={!english}
          name={english ? 'title_en' : 'title'}
          autoFocus
          placeholder={english ? '填写英文公告标题' : '填写公告标题'}
          value={english ? (a.title_en ?? '') : a.title}
          onChange={(e) => patch(english ? { title_en: e.target.value } : { title: e.target.value })}
        />
      </label>
      <RichEditor
        key={english ? 'en' : 'zh'}
        name={english ? 'body_en' : 'body'}
        label={english ? '英文正文' : '正文'}
        preview={RichText}
        value={english ? (a.body_en ?? '') : a.body}
        change={(body) => patch(english ? { body_en: body } : { body })}
      />
      <div>
        <label>公告类型</label>
        <div className="annKinds" role="group" aria-label="公告类型">
          {keys(levels).map((level) => {
            const Icon = icons[level]
            return (
              <button
                type="button"
                key={level}
                aria-pressed={p.level === level}
                onClick={() =>
                  patch({
                    policy: custom ? { ...p, level } : defaults(level),
                    pinned: !article.revision ? level === 'urgent' : a.pinned,
                  })
                }
              >
                <Icon />
                {levels[level]}
              </button>
            )
          })}
        </div>
      </div>
      <div className="annSummary">
        <span>{area(p) || '未选择展示位置'}</span> ·{' '}
        {a.starts > now() ? timestamp(a.starts) : a.published ? '已发布' : '立即发布'}
        {a.ends > 0 && ' · ' + timestamp(a.ends) + ' 下架'}
      </div>
      {privatePolicy(p) && <small>{targetLabel(p)}</small>}
      {!invalid && <ChannelPlan article={a} />}
      <details className="annAdvanced" onToggle={(e) => expand(e.currentTarget.open)}>
        <summary>
          高级设置
          <ChevronDown size={16} />
        </summary>
        <div className="stack">
          <div>
            <label>展示位置</label>
            <div className="annChoices">
              {keys(screens).map((k) => (
                <label key={k}>
                  <input
                    type="checkbox"
                    checked={p[k]}
                    disabled={k === 'site' ? privatePolicy(p) : versioned(p)}
                    onChange={(e) =>
                      configure({
                        [k]: e.target.checked,
                        ...(k === 'app' && !e.target.checked ? { platforms: [] } : {}),
                      })
                    }
                  />
                  {screens[k]}
                </label>
              ))}
            </div>
          </div>
          {p.app && (
            <div>
              <label>客户端平台（留空为全部）</label>
              <div className="annChoices">
                {keys(systems).map((k) => (
                  <label key={k}>
                    <input
                      type="checkbox"
                      checked={p.platforms.includes(k)}
                      onChange={(e) =>
                        configure({
                          platforms: e.target.checked
                            ? [...p.platforms, k]
                            : p.platforms.filter((os) => os !== k),
                        })
                      }
                    />
                    {systems[k]}
                  </label>
                ))}
              </div>
            </div>
          )}
          {advanced && <AudienceSettings p={p} configure={configure} invalid={invalid} />}
          <DeliverySettings p={p} configure={configure} />
          <div className="annChoices">
            <label>
              <input
                className="nodeToggle"
                type="checkbox"
                role="switch"
                checked={a.pinned}
                onChange={(e) => patch({ pinned: e.target.checked })}
              />
              置顶公告
            </label>
          </div>
          <label>
            定时发布（留空立即发布）
            <input
              type="datetime-local"
              value={local(a.starts)}
              onChange={(e) => patch({ starts: epoch(e.target.value) })}
            />
          </label>
          <label>
            自动下架（留空永久有效）
            <input
              type="datetime-local"
              value={local(a.ends)}
              onChange={(e) => patch({ ends: epoch(e.target.value) })}
            />
          </label>
          <small>以上时间使用本机时区 · {Intl.DateTimeFormat().resolvedOptions().timeZone}</small>
        </div>
      </details>
      {!!invalid && <span role="alert">{invalid}</span>}
      <div className="annFooter editorBar">
        {!a.published && (
          <button type="button" disabled={!ready} onClick={() => save(a, 'draft')}>
            保存草稿
          </button>
        )}
        <button className="primary" type="submit" disabled={!ready}>
          {a.starts > now() ? '定时发布' : a.published ? '保存修改' : '发布'}
        </button>
      </div>
    </form>
  )
}

function AnnouncementPreview({ a }: { a: Article }) {
  const [english, select] = useState(false)
  return (
    <>
      <CopyLanguage english={english} select={select} preview />
      <Preview
        title={(english && a.title_en?.trim()) || a.title}
        body={(english && a.body_en?.trim()) || a.body}
      />
    </>
  )
}
