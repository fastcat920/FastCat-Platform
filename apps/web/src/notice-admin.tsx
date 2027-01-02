import { useSpace } from './workspace'
import { usePageState } from './page-state'
import { HistoryPages, NoticeHistoryPanel, states } from './notice-archive'
import { AutomationButton } from './notification-automation'
import { useState } from 'react'
import { ArrowUp, ArrowDown, Check, RefreshCw } from 'lucide-react'
import { AdminTable } from './admin-table'
import { FormPanel } from './assistant-common'
import { Card, Empty, Modal, field, useApp, useLoad, useQuery, useTask } from './ui'
import {
  FieldFilter,
  type Fields,
  type Condition,
  encodeConditions,
  dateConditions,
  matches,
  yesNo,
} from './field-filter'
import { timestamp } from './operators'

const apiPath = '/v1/admin/notifications'
const channels = { inbox: '站内', telegram: 'Telegram', mail: '邮件', push: '客户端推送' }
const audiences = { user: '用户通知', support: '客服通知', admin: '管理员通知' }
const recipients = { user: '事件所属用户', support: '负责或值班客服', admin: '管理员' }
const modes = { parallel: '同时发送', priority: '按顺序尝试', unread: '未读再提醒' }
type Channel = keyof typeof channels
type Audience = keyof typeof audiences
type Rule = {
  enabled: boolean
  channels: Channel[]
  mode: keyof typeof modes
  delay: number
  cooldown: number
  quietStart: number
  quietEnd: number
  groups: number[]
  members: string[]
}
type Policy = { kind: string; rule: Rule; revision: number }
type Copy = { title: string; body: string }
type Template = Copy & { kind: string; language: 'zh' | 'en'; channel: Channel; revision: number }
type Spec = { name: string; audience: Audience; zh: Copy; en: Copy; fields: string[] }
type Config = {
  topics?: { label: string; kinds: string[] }[]
  triggers?: Record<string, string>
  examples: Record<string, string>
  policies: Policy[]
  specs: Record<string, Spec>
  copies: Template[]
  groups: { id: number; name: string; enabled: boolean }[]
  members: { uid: string; name: string; admin: boolean; support: boolean }[]
}
type EventGroup = {
  event: number
  kind: string
  id: number
  channels: Channel[]
  deliveries: number
  recipients: number
  readers: number
  unknown_count: number
  accepted: number
  failed: number
  skipped: number
  updated: number
  test: boolean
}
type Entry = {
  id: number
  kind: string
  recipient: string
  audience: Audience
  created: number
  updated: number
  due: number
  code: string
  state: keyof typeof states
  channel: Channel
  attempts: number
  received: number
  read: number
  test: boolean
  title: string
  body: string
  history: { attempt: number; state: keyof typeof states; code: string; started: number }[]
}
type Dialog = { action: 'simulate' | 'rule' | 'test' | 'template'; item: Policy }
const keys = Object.keys(channels) as Channel[]
const clock = (n: number) =>
  [Math.floor(n / 60), n % 60].map((x) => String(x).padStart(2, '0')).join(':')
const minutes = (value: string) => Number(value.slice(0, 2)) * 60 + Number(value.slice(-2))
function audienceName(s: Spec, r: Rule) {
  return (
    (r.members.length ? r.members.length + ' 名指定人员' : recipients[s.audience]) +
    (r.groups.length ? ' · ' + r.groups.length + ' 个群组' : '')
  )
}

export function NoticeAdmin({ page }: { page: 'noticeRules' | 'noticeTemplates' | 'noticeHistory' }) {
  const { data, message } = useLoad<Config>(apiPath)
  if (!data) return message
  return page === 'noticeHistory' ? (
    <NoticeHistoryPanel>
      <History config={data} />
    </NoticeHistoryPanel>
  ) : (
    <Rules key={page} templates={page === 'noticeTemplates'} config={data} />
  )
}
function Rules({ templates, config }: { templates: boolean; config: Config }) {
  const { api, notify, reload } = useApp()
  const { visit, can } = useSpace()
  const [audience, pick] = usePageState<Audience>('audience', 'user')
  const [filter, setFilter] = usePageState<Condition[]>('policyFilter', [])
  const [edit, show] = useState<Dialog>()
  const { busy, run } = useTask()
  const close = () => show(undefined)
  const [topic, setTopic] = useState('')
  const topics = config.topics || []
  const category = (p: Policy) => topics.find((g) => g.kinds.includes(p.kind))?.label || '其他'
  const spec = (p: Policy) => config.specs[p.kind]
  const items = config.policies.filter(
    (p) =>
      spec(p).audience === audience &&
      (audience !== 'user' || !topic || category(p) === topic) &&
      matches(filter, {
        name: spec(p).name,
        enabled: p.rule.enabled,
        mode: p.rule.mode,
        channel: p.rule.channels.map((x) => channels[x]).join(' '),
      }),
  )
  const fields: Fields = {
    name: ['通知事件', 'text'],
    enabled: ['启用', yesNo],
    mode: ['发送方式', modes],
    channel: ['渠道', 'text'],
  }
  const check = (p: Policy, key: Channel) =>
    p.rule.channels.includes(key) ? <Check aria-label="已选" size={16} className="noticeTick" /> : '—'
  const modified = (p: Policy) =>
    config.copies.filter((c) => c.kind === p.kind && c.channel !== 'push' && c.title).length
  return (
    <Card
      title={templates ? '消息模板' : '通知规则'}
      extra={
        <>
          {!templates && <AutomationButton />}
          {!templates && can('alerts') && (
            <button onClick={() => visit('alerts', { filter: 'monitor' })}>前往告警设置</button>
          )}
          <button onClick={reload}>
            <RefreshCw />
            刷新
          </button>
        </>
      }
    >
      <FieldFilter
        result={items && '共 ' + items.length + ' 条'}
        initial={filter}
        fields={fields}
        apply={setFilter}
      />
      <div className="noticeViews" aria-label="通知对象">
        {(Object.keys(audiences) as Audience[]).map((x) => (
          <button key={x} aria-pressed={audience === x} onClick={() => pick(x)}>
            {audiences[x]}
          </button>
        ))}
      </div>
      {audience === 'user' && topics.length > 0 && (
        <div className="operatorActions" role="group" aria-label="通知分类">
          {['', ...topics.map((g) => g.label)].map((name) => (
            <button
              key={name}
              className={topic === name ? 'primary' : ''}
              aria-pressed={topic === name}
              onClick={() => setTopic(name)}
            >
              {name || '全部'}
            </button>
          ))}
        </div>
      )}
      {!items.length ? (
        <Empty>没有匹配的事件</Empty>
      ) : audience === 'user' && !templates ? (
        <AdminTable<Policy>
          label="会员提醒"
          items={items}
          rowKey={(p) => p.kind}
          columns={[
            [
              '启用',
              (p) => (
                <input
                  type="checkbox"
                  role="switch"
                  className="nodeToggle"
                  disabled={busy}
                  checked={p.rule.enabled}
                  aria-label={spec(p).name + ' 启用'}
                  onChange={() =>
                    run(async () => {
                      await api.request(apiPath + '/rule', {
                        ...p,
                        rule: { ...p.rule, enabled: !p.rule.enabled },
                      })
                      reload()
                    })
                  }
                />
              ),
            ],
            [
              '通知事件',
              (p) => (
                <>
                  <strong>{spec(p).name}</strong>
                  <small className="noticeSummary">{category(p)}</small>
                </>
              ),
            ],
            ['触发条件', (p) => config.triggers?.[p.kind] || spec(p).name],
            [
              '提醒方式',
              (p) => (
                <>
                  {p.rule.channels.every((c) => c === 'inbox') ? '仅站内' : modes[p.rule.mode]}
                  <small className="noticeSummary">
                    {p.rule.channels.map((c) => channels[c]).join(' · ')} ·{' '}
                    {p.revision ? '已配置' : '默认'}
                  </small>
                </>
              ),
            ],
            [
              '操作',
              (p) => (
                <>
                  {(['rule', 'template', 'simulate', 'test'] as const).map((action, i) => (
                    <button
                      key={action}
                      disabled={action === 'test' && !p.rule.enabled}
                      onClick={() => show({ action, item: p })}
                    >
                      {['编辑规则', '消息模板', '模拟发送', '发送测试'][i]}
                    </button>
                  ))}
                </>
              ),
            ],
          ]}
        />
      ) : templates ? (
        <AdminTable
          label="消息模板"
          items={items}
          rowKey={(p) => p.kind}
          columns={[
            ['通知事件', (p) => <strong>{spec(p).name}</strong>],
            ['默认内容', (p) => spec(p).zh.body],
            ['自定义版本', (p) => (modified(p) ? modified(p) + ' 个' : '使用默认')],
            [
              '操作',
              (p) => <button onClick={() => show({ action: 'template', item: p })}>编辑与预览</button>,
            ],
          ]}
        />
      ) : (
        <AdminTable
          label="通知规则"
          secondary={['站内', 'Telegram', '邮件', '推送']}
          items={items}
          rowKey={(p) => p.kind}
          widths={{
            通知事件: 178,
            接收对象: 158,
            站内: 65,
            Telegram: 95,
            邮件: 65,
            推送: 65,
            启用: 66,
            操作: 96,
          }}
          columns={[
            [
              '通知事件',
              (p) => (
                <>
                  <strong>{spec(p).name}</strong>
                  <small className="noticeSummary">
                    {p.rule.channels.map((c) => channels[c]).join(' · ')}
                  </small>
                </>
              ),
            ],
            ['接收对象', (p) => audienceName(spec(p), p.rule)],
            ['站内', (p) => check(p, 'inbox')],
            ['Telegram', (p) => check(p, 'telegram')],
            ['邮件', (p) => check(p, 'mail')],
            ['推送', (p) => check(p, 'push')],
            ['发送方式', (p) => modes[p.rule.mode]],
            [
              '启用',
              (p) => (
                <input
                  type="checkbox"
                  role="switch"
                  className="nodeToggle"
                  aria-label={spec(p).name + ' 启用'}
                  disabled={busy}
                  checked={p.rule.enabled}
                  onChange={() =>
                    run(async () => {
                      await api.request(apiPath + '/rule', {
                        ...p,
                        rule: { ...p.rule, enabled: !p.rule.enabled },
                      })
                      reload()
                    })
                  }
                />
              ),
            ],
            [
              '操作',
              (p) => (
                <>
                  <button onClick={() => show({ action: 'rule', item: p })}>编辑规则</button>
                  <button onClick={() => show({ action: 'template', item: p })}>消息模板</button>
                  <button onClick={() => show({ action: 'simulate', item: p })}>模拟发送</button>
                  <button disabled={!p.rule.enabled} onClick={() => show({ action: 'test', item: p })}>
                    发送测试
                  </button>
                </>
              ),
            ],
          ]}
        />
      )}
      {edit?.action === 'rule' && <RuleEditor policy={edit.item} config={config} close={close} />}
      {edit?.action === 'template' && (
        <TemplateEditor policy={edit.item} config={config} close={close} />
      )}
      {edit?.action === 'simulate' && (
        <Simulation item={edit.item} spec={spec(edit.item)} close={close} />
      )}
      {edit?.action === 'test' && (
        <FormPanel
          title="发送测试"
          action="确认发送"
          close={close}
          submit={async () => {
            await api.request(apiPath + '/test', {
              kind: edit.item.kind,
              revision: edit.item.revision,
              confirmed: true,
            })
            notify('已排队，请到发送记录查看结果')
            close()
            reload()
          }}
        >
          <strong>{spec(edit.item).name}</strong>
          <p>
            仅发送示例给当前登录账号，按规则使用{' '}
            {edit.item.rule.channels.map((key) => channels[key]).join('、')}
            。不会发送到群。测试账号需要具备相应身份，每分钟可测试一次。
          </p>
        </FormPanel>
      )}
    </Card>
  )
}
type SimulationResult = {
  member: number
  mode: keyof typeof modes
  reason?: string
  groups: number
  group_total: number
  channels: { channel: Channel; count: number; due: number; condition?: string; reason?: string }[]
}
function Simulation({ item, spec, close }: { item: Policy; spec: Spec; close: () => void }) {
  const { api } = useApp()
  const { busy, submit } = useTask()
  const [data, show] = useState<SimulationResult>()
  return (
    <Modal title="模拟发送" close={close} locked={busy}>
      <form
        className="stack"
        onChange={() => show(undefined)}
        onSubmit={submit(async (f) => {
          show(undefined)
          show(
            await api.request<SimulationResult>(apiPath + '/simulate', {
              kind: item.kind,
              revision: item.revision,
              member: Number(field(f, 'member')),
              resource: field(f, 'resource'),
            }),
          )
        })}
      >
        <strong>
          {spec.name} · {audiences[spec.audience]}
        </strong>
        <small>只读模拟，不创建消息或发送通知。按当前时间和已保存规则计算。</small>
        <label>
          接收人用户 ID
          <input type="number" min="1" name="member" disabled={busy} placeholder="留空使用当前账号" />
        </label>
        {item.rule.cooldown > 0 && (
          <label>
            去重资源标识
            <input
              name="resource"
              maxLength={128}
              disabled={busy}
              placeholder="与实际事件的资源标识一致"
            />
          </label>
        )}
        <button className="primary" disabled={busy}>
          开始模拟
        </button>
        {data && (
          <div className="stack" role="status">
            <strong>
              {data.member ? '用户 #' + data.member + ' · ' : ''}
              {data.reason ? '跳过 · ' + data.reason : modes[data.mode]}
            </strong>
            {data.channels.map((c) => (
              <div key={c.channel} className="impact">
                <strong>
                  {channels[c.channel]} ·{' '}
                  {c.reason
                    ? '跳过'
                    : c.channel === 'inbox'
                      ? '预计入箱'
                      : '预计尝试 ' + c.count + ' 个目标'}
                </strong>
                <div>{c.reason || timestamp(c.due)}</div>
                {c.condition && <small>{c.condition}</small>}
              </div>
            ))}
            {!!data.group_total && (
              <small>
                管理员广播另有 {data.groups} / {data.group_total} 个有效 Telegram 群（已去重）。
              </small>
            )}
            <small>
              假设业务事件有效。实际投递还需核对接待归属、前台阅读、公告范围或版本灰度，以及渠道是否可用。
            </small>
          </div>
        )}
      </form>
    </Modal>
  )
}
function toggle<T>(values: T[], v: T) {
  return values.includes(v) ? values.filter((x) => x !== v) : [...values, v]
}
function RuleEditor({ config, policy, close }: { config: Config; policy: Policy; close: () => void }) {
  const { api, reload, notify } = useApp()
  const [rule, set] = useState(policy.rule)
  const spec = config.specs[policy.kind]
  const patch = (p: Partial<Rule>) => set((x) => ({ ...x, ...p }))
  const order = rule.channels.filter((x) => x !== 'inbox')
  function move(i: number, step: number) {
    const list: Channel[] = [...order]
    list.splice(i + step, 0, ...list.splice(i, 1))
    if (rule.channels.includes('inbox')) list.unshift('inbox')
    patch({ channels: list })
  }
  return (
    <FormPanel
      title={'编辑规则 · ' + spec.name}
      close={close}
      disabled={!rule.channels.length}
      submit={async () => {
        await api.request(apiPath + '/rule', { ...policy, rule })
        notify('通知规则已保存')
        reload()
        close()
      }}
    >
      <label className="noticeChoice">
        <input
          type="checkbox"
          role="switch"
          className="nodeToggle"
          checked={rule.enabled}
          onChange={(e) => patch({ enabled: e.target.checked })}
        />
        启用通知
      </label>
      {spec.audience === 'user' && (
        <>
          <strong>套用提醒策略</strong>
          <div className="operatorActions">
            <button type="button" onClick={() => patch({ channels: ['inbox'], mode: 'parallel' })}>
              仅站内
            </button>
            <button
              type="button"
              onClick={() =>
                patch({ channels: ['inbox', 'push', 'telegram', 'mail'], mode: 'priority' })
              }
            >
              智能提醒
            </button>
            <button
              type="button"
              onClick={() => patch({ channels: ['inbox', 'push', 'mail'], mode: 'unread', delay: 600 })}
            >
              未读补发
            </button>
          </div>
          {config.triggers?.[policy.kind] && <small>{config.triggers[policy.kind]}</small>}
          {!policy.revision &&
            ['plan.expiring', 'traffic.low', 'marketing.coupon', 'support.reply'].includes(
              policy.kind,
            ) && <small>首次保存后，此事件将使用本页渠道设置，请核对原邮件或推送渠道。</small>}
        </>
      )}
      <strong>接收对象</strong>
      {spec.audience === 'user' ? (
        <span>仅事件所属用户</span>
      ) : (
        <>
          <span className="caption">
            不勾选时通知{recipients[spec.audience]}。勾选后只通知其中符合条件的人。
          </span>
          <div className="noticeChoices">
            {config.members
              .filter((m) => (spec.audience === 'admin' ? m.admin : m.support))
              .map((m) => (
                <label className="noticeChoice" key={m.uid}>
                  <input
                    type="checkbox"
                    checked={rule.members.includes(m.uid)}
                    onChange={() => patch({ members: toggle(rule.members, m.uid) })}
                  />
                  {m.name}
                </label>
              ))}
          </div>
        </>
      )}
      <strong>发送渠道</strong>
      <div className="noticeChoices">
        {keys.map((k) => (
          <label className="noticeChoice" key={k}>
            <input
              type="checkbox"
              disabled={k === 'inbox' && rule.channels.includes('push')}
              checked={rule.channels.includes(k)}
              onChange={() =>
                patch({
                  channels:
                    k === 'push' && !rule.channels.includes('inbox')
                      ? ['inbox', ...toggle(rule.channels, k)]
                      : toggle(rule.channels, k),
                  groups: k === 'telegram' ? [] : rule.groups,
                  mode: k === 'inbox' && rule.mode === 'unread' ? 'parallel' : rule.mode,
                })
              }
            />
            {channels[k]}
          </label>
        ))}
      </div>
      {rule.channels.includes('push') && (
        <small>推送会同时保留站内消息。系统通知只显示通用提醒，登录后可查看正文。</small>
      )}
      {!rule.channels.length && <span role="alert">至少选择一种渠道</span>}
      {rule.channels.includes('telegram') && spec.audience === 'admin' && (
        <>
          <strong>同时通知 Telegram 群组</strong>
          {config.groups.map((g) => (
            <label key={g.id} className="noticeChoice">
              <input
                type="checkbox"
                checked={rule.groups.includes(g.id)}
                disabled={!g.enabled && !rule.groups.includes(g.id)}
                onChange={() => patch({ groups: toggle(rule.groups, g.id) })}
              />
              {g.name}
              {!g.enabled ? '（停用）' : ''}
            </label>
          ))}
          {!config.groups.length && <small>请先在通知渠道添加 TG Bot。</small>}
        </>
      )}
      <label>
        发送方式
        <select value={rule.mode} onChange={(e) => patch({ mode: e.target.value as Rule['mode'] })}>
          {(Object.keys(modes) as Rule['mode'][]).map((m) => (
            <option value={m} key={m} disabled={m === 'unread' && !rule.channels.includes('inbox')}>
              {modes[m]}
            </option>
          ))}
        </select>
      </label>
      {rule.mode !== 'parallel' && (
        <>
          <small>
            站内消息立即保存。
            {rule.mode === 'priority'
              ? '外部渠道按顺序发送，受理成功即停止。'
              : '仍未读时依次追加外部提醒。'}
          </small>
          {order.map((x, i) => (
            <div className="noticeOrder" key={x}>
              <span>
                {i + 1}. {channels[x]}
              </span>
              <button
                type="button"
                aria-label={'上移' + channels[x]}
                disabled={!i}
                onClick={() => move(i, -1)}
              >
                <ArrowUp />
              </button>
              <button
                type="button"
                aria-label={'下移' + channels[x]}
                disabled={i === order.length - 1}
                onClick={() => move(i, 1)}
              >
                <ArrowDown />
              </button>
            </div>
          ))}
        </>
      )}
      {rule.mode === 'unread' && (
        <label>
          未读提醒间隔（秒）
          <input
            required
            type="number"
            min={30}
            max={43200}
            value={rule.delay}
            onChange={(e) => patch({ delay: Number(e.target.value) })}
          />
        </label>
      )}
      <label>
        同一对象最短通知间隔（秒）
        <input
          required
          type="number"
          min={0}
          max={86400}
          value={rule.cooldown}
          onChange={(e) => patch({ cooldown: Number(e.target.value) })}
        />
      </label>
      <div className="noticePair">
        <label>
          免打扰开始
          <input
            type="time"
            required
            value={clock(rule.quietStart)}
            onChange={(e) => patch({ quietStart: minutes(e.target.value) })}
          />
        </label>
        <label>
          免打扰结束
          <input
            required
            type="time"
            value={clock(rule.quietEnd)}
            onChange={(e) => patch({ quietEnd: minutes(e.target.value) })}
          />
        </label>
      </div>
      <small>按北京时间推迟外部提醒。起止时间相同时关闭免打扰。</small>
    </FormPanel>
  )
}
function TemplateEditor({
  policy,
  config,
  close,
}: {
  policy: Policy
  config: Config
  close: () => void
}) {
  const [channel, select] = useState<Channel>('inbox')
  const [lang, change] = useState<'zh' | 'en'>('zh')
  const spec = config.specs[policy.kind]
  const [originals] = useState(() => config.copies.filter((t) => t.kind === policy.kind))
  const [drafts, set] = useState<Template[]>([])
  const defaults = spec[lang]
  const stored = (c: Channel, l: 'zh' | 'en') =>
    originals.find((t) => t.channel === c && t.language === l)
  const current = (c: Channel, l: 'zh' | 'en') => {
    const saved = stored(c, l)
    return saved?.title ? saved : spec[l]
  }
  const proposed = (c: Channel) =>
    drafts.find((t) => t.language === lang && t.channel === c) || current(c, lang)
  const value = proposed(channel)
  function edit(next: Copy) {
    const prev = current(channel, lang)
    set((old) => {
      const rows = old.filter((t) => t.channel !== channel || t.language !== lang)
      if (next.title === prev.title && next.body === prev.body) return rows
      return [
        ...rows,
        {
          kind: policy.kind,
          channel,
          language: lang,
          title: next.title,
          body: next.body,
          revision: stored(channel, lang)?.revision || 0,
        },
      ]
    })
  }
  const known = (k: string) => spec.fields.includes(k) && !!config.examples[k]
  const slots = /\{([a-z][a-z0-9_]*)\}/g
  function issue(v: Copy) {
    const raw = v.title + '\n' + v.body
    if (!v.title.trim() || !v.body.trim()) return '标题和正文都要填写'
    if ([...v.title].length > 80 || [...v.body].length > 1500) return '标题或正文超出长度限制'
    if (/[{}]/.test(raw.replace(slots, ''))) return '请检查变量名和花括号'
    const missing = Array.from(raw.matchAll(slots), (m) => m[1]).find((k) => !known(k))
    return missing ? '当前事件不支持变量 {' + missing + '}' : ''
  }
  const invalid = drafts.find((t) => issue(t))
  const preview = (v: string) => v.replace(slots, (s, k) => (known(k) ? config.examples[k] : s))
  const title = (c: Channel) =>
    channels[c] + ' · ' + (policy.rule.enabled && policy.rule.channels.includes(c) ? '已启用' : '未启用')
  const changeLabel = (v: Template) =>
    channels[v.channel] + ' ' + (v.language === 'zh' ? '中文' : 'English')
  const omitted = spec.fields.filter(
    (f) =>
      (defaults.title + defaults.body).includes('{' + f + '}') &&
      !(value.title + value.body).includes('{' + f + '}'),
  )
  const { api, reload, notify } = useApp()
  return (
    <FormPanel
      title={'消息模板 · ' + spec.name}
      close={close}
      disabled={!drafts.length || !!invalid}
      submit={async () => {
        if (!drafts.length || invalid) return
        const copies = drafts.map((t) => {
          const reset =
            t.title.trim() === spec[t.language].title && t.body.trim() === spec[t.language].body
          return { ...t, title: reset ? '' : t.title, body: reset ? '' : t.body }
        })
        await api.request(apiPath + '/templates', { copies })
        notify('模板已保存')
        reload()
        close()
      }}
    >
      <div className="noticePair">
        <label>
          渠道
          <select
            value={channel}
            onChange={(e) => {
              select(e.target.value as Channel)
            }}
          >
            {keys
              .filter((k) => k !== 'push')
              .map((k) => (
                <option value={k} key={k}>
                  {channels[k]}
                </option>
              ))}
          </select>
        </label>
        <label>
          语言
          <select
            value={lang}
            onChange={(e) => {
              change(e.target.value as 'zh' | 'en')
            }}
          >
            <option value="zh">简体中文</option>
            <option value="en">English</option>
          </select>
        </label>
      </div>
      <label>
        标题
        <input
          required
          maxLength={80}
          value={value.title}
          onChange={(e) => edit({ ...value, title: e.target.value })}
        />
      </label>
      <label>
        正文
        <textarea
          aria-label="正文"
          rows={5}
          required
          maxLength={1500}
          value={value.body}
          onChange={(e) => edit({ ...value, body: e.target.value })}
        />
      </label>
      <div className="actions">
        {spec.fields.map((f) => (
          <button
            type="button"
            key={f}
            onClick={() => edit({ ...value, body: value.body + '{' + f + '}' })}
          >
            {'{' + f + '}'}
          </button>
        ))}
        <button type="button" onClick={() => edit(defaults)}>
          恢复默认
        </button>
      </div>
      {invalid && (
        <div role="alert" className="stale">
          {changeLabel(invalid)} · {issue(invalid)}
        </div>
      )}
      {omitted.length > 0 && (
        <small>已省略默认变量 {omitted.map((f) => '{' + f + '}').join('、')}，可按需保留。</small>
      )}
      <strong>同一事件预览 · {audiences[spec.audience]}</strong>
      <small>
        {recipients[spec.audience]} · {modes[policy.rule.mode]} · 实际渠道取决于规则、偏好和设备授权。
      </small>
      <div className="templateSamples">
        {keys.map((c) => (
          <section key={c} className="noticeBody" data-active={c === channel}>
            <small>{title(c)}</small>
            {c === 'push' ? (
              <p>系统仅显示通用提醒，登录后查看站内消息。</p>
            ) : (
              <>
                <b>{preview(proposed(c).title)}</b>
                <p>{preview(proposed(c).body)}</p>
              </>
            )}
          </section>
        ))}
      </div>
      <details className="entry">
        <summary>查看默认内容与当前生效版本</summary>
        <strong>默认内容</strong>
        <p>{defaults.title}</p>
        <p>{defaults.body}</p>
        <strong>已保存 · 第 {stored(channel, lang)?.revision || 0} 版</strong>
        <p>{current(channel, lang).title}</p>
        <p>{current(channel, lang).body}</p>
      </details>
      {drafts.length > 0 && (
        <div className="stack">
          <strong>本次一并保存 {drafts.length} 项</strong>
          {drafts.map((d) => {
            const prev = current(d.channel, d.language)
            return (
              <details className="entry" key={changeLabel(d)}>
                <summary>
                  {changeLabel(d)} · {prev.title !== d.title ? '标题' : ''}
                  {prev.body !== d.body ? ' 正文' : ''}
                </summary>
                <p>
                  原文 · {prev.title} ｜ {prev.body}
                </p>
                <p>
                  改为 · {d.title} ｜ {d.body}
                </p>
                <button type="button" onClick={() => set((rows) => rows.filter((t) => t !== d))}>
                  放弃本项改动
                </button>
              </details>
            )
          })}
        </div>
      )}
    </FormPanel>
  )
}
const reasons: Record<string, string> = {
  PROVIDER_ACCEPTED: '服务商已受理',
  STORED: '已存入消息中心',
  STALE_DEVICE: '设备授权已失效',
  UNCONFIGURED: '渠道未配置或停用',
  NO_DEVICE: '没有已注册设备',
  READ: '已阅读，停止提醒',
  REVOKED: '授权已失效',
  NOT_BOUND: '未绑定 Telegram',
  MUTED: '已关闭该提醒',
  FALLBACK_NOT_NEEDED: '其他渠道已受理或等待核实，停止补发',
  LEASE_EXPIRED: '任务执行中断',
  ADDRESS_CHANGED: '接收地址发生变化',
  ALREADY_QUEUED: '原渠道已有相同提醒',
  CONVERSATION_CHANGED: '当前会话已处理或无需打扰',
  INCIDENT_CLOSED: '故障状态已变化',
  STALE_EVENT: '提醒条件已失效',
  WAIT_READ: '等待用户阅读',
  MANUAL: '人工确认重试',
  PREFLIGHT: '发送前检查',
  IN_FLIGHT: '等待渠道响应',
  CLIENT_OFFLINE: '客户端已离线',
  CLIENT_FETCHED: '客户端已拉取',
  BOT_UNAVAILABLE: 'Telegram 暂时不可用',
  BOT_REJECTED: 'Telegram 拒绝请求',
  PUSH_REJECTED: '推送请求被拒绝',
  PUSH_ERROR: '推送通道异常',
  DB: '读取通知数据失败',
  CONFIG: '读取渠道配置失败',
  INVALID_BINDING: '设备绑定无效',
  LEASE: '任务已重新分配',
  MAIL_ERROR: '邮件发送失败',
  CHECK_PROVIDER: '请先核对服务商记录',
  QUIET_HOURS: '处于免打扰时段',
  EXPIRED: '超过发送时限',
  RATE_LIMIT: '渠道限流',
  DISABLED: '规则已停用',
}
function History({ config }: { config: Config }) {
  const { api, reload, notify } = useApp()
  const { target } = useSpace()
  const [savedFilter, apply] = usePageState<Condition[]>(
    'deliveries',
    target.id
      ? [{ field: target.filter === 'article' ? 'article_no' : 'delivery', op: '=', value: target.id }]
      : target.channel
        ? [
            { field: 'channel', op: '=', value: target.channel },
            ...(target.from && target.until ? dateConditions('date', target.from, target.until) : []),
          ]
        : [],
  )
  const previousType = savedFilter.find((f) => f.field === 'test')
  const filter = savedFilter.filter((f) => f.field !== 'test')
  const [category, chooseCategory] = usePageState(
    'deliveryType',
    previousType
      ? (previousType.op === '=') === (previousType.value === 'true')
        ? 'tests'
        : 'business'
      : target.filter === 'tests'
        ? 'tests'
        : target.id || (target.channel && target.filter !== 'business')
          ? 'all'
          : 'business',
  )
  const [pages, set] = usePageState('deliveryPages', [0])
  const fields: Fields = {
    article_no: ['公告编号', 'number'],
    event: ['事件编号', 'number'],
    delivery: ['发送编号', 'number'],
    kind: ['通知事件', Object.fromEntries(Object.entries(config.specs).map(([k, v]) => [k, v.name]))],
    audience: ['接收对象', audiences],
    member: ['用户 ID', 'number'],
    channel: ['渠道', channels],
    state: ['结果', states],
    date: ['更新时间', 'date'],
    code: ['结果代码', 'text'],
  }
  const [mode, change] = usePageState(
    'deliveryMode',
    target.channel || (target.id && target.filter !== 'article') ? 'details' : 'group',
  )
  const [event, focus] = usePageState('event', 0)
  const [groups, move] = usePageState('groupPages', [0])
  const grouped = mode === 'group'
  const { data, message } = useQuery<(Entry | EventGroup)[]>(apiPath + '/history', {
    grouped,
    event,
    record_type: category,
    conditions: encodeConditions(fields, filter),
    before: (grouped ? groups : pages).at(-1),
  })
  const [selected, view] = useState<Entry>()
  const [retry, confirm] = useState<Entry>()
  const { busy, run } = useTask()
  const name = (p: Entry | EventGroup) =>
    (p.test ? '[测试] ' : '') + (config.specs[p.kind]?.name || p.kind)
  const result = (p: Entry) =>
    p.channel === 'inbox' && p.state === 'accepted' ? '已入箱' : states[p.state]
  return (
    <>
      <FieldFilter
        result={data && '本页 ' + Math.min(50, data.length) + ' 条'}
        fields={fields}
        initial={filter}
        apply={(c) => {
          set([0])
          move([0])
          focus(0)
          apply(c)
        }}
      />
      {message}
      <div className="noticeChannels">
        <select
          aria-label="记录类型"
          className="historyType"
          value={category}
          onChange={(e) => {
            set([0])
            move([0])
            focus(0)
            chooseCategory(e.target.value)
          }}
        >
          <option value="business">业务通知</option>
          <option value="tests">测试发送</option>
          <option value="all">全部记录</option>
        </select>
        <div className="noticeChannels noticeLogChoice" role="group" aria-label="记录视图">
          <button
            aria-pressed={grouped}
            onClick={() => {
              focus(0)
              change('group')
            }}
          >
            按事件汇总
          </button>
          <button
            aria-pressed={!grouped}
            onClick={() => {
              set([0])
              focus(0)
              change('details')
            }}
          >
            按渠道查看
          </button>
        </div>
        {event > 0 ? (
          <small>限本次事件的渠道记录</small>
        ) : (
          grouped && <small>统计符合过滤条件的记录。同一轮公告合并显示。</small>
        )}
      </div>
      {data &&
        (data.length ? (
          grouped ? (
            <AdminTable
              label="通知事件汇总"
              secondary={['渠道', '跳过']}
              items={(data as EventGroup[]).slice(0, 50)}
              rowKey={(p) => String(p.event)}
              columns={[
                [
                  '通知事件',
                  (p) => (
                    <button
                      className="itemName"
                      onClick={() => {
                        set([0])
                        change('details')
                        focus(p.event)
                      }}
                    >
                      {name(p)}
                    </button>
                  ),
                ],
                ['接收对象', (p) => p.recipients],
                ['渠道', (p) => p.channels.map((k) => channels[k]).join('、')],
                ['入箱或受理 / 总数', (p) => p.accepted + ' / ' + p.deliveries],
                [
                  '失败 / 未知',
                  (p) => (
                    <span className={p.failed || p.unknown_count ? 'needsAttention' : ''}>
                      {p.failed} / {p.unknown_count}
                    </span>
                  ),
                ],
                ['跳过', (p) => p.skipped],
                ['已读', (p) => p.readers],
                ['更新时间', (p) => <time className="noticeStatus">{timestamp(p.updated)}</time>],
                [
                  '操作',
                  (p) => (
                    <button
                      onClick={() => {
                        set([0])
                        change('details')
                        focus(p.event)
                      }}
                    >
                      查看渠道
                    </button>
                  ),
                ],
              ]}
            />
          ) : (
            <AdminTable
              label="发送记录"
              rowKey={(p) => String(p.id)}
              items={(data as Entry[]).slice(0, 50)}
              widths={{ 通知事件: 183, 接收人: 138, 渠道: 109, 更新时间: 185, 结果: 96, 操作: 96 }}
              columns={[
                ['通知事件', (p) => name(p)],
                ['接收人', (p) => p.recipient],
                ['渠道', (p) => channels[p.channel]],
                ['结果', (p) => <span className={'noticeResult ' + p.state}>{result(p)}</span>],
                ['站内状态', (p) => (p.read ? '已读' : p.received ? '已接收' : '—')],
                ['更新时间', (p) => <time className="noticeStatus">{timestamp(p.updated)}</time>],
                [
                  '操作',
                  (p) => (
                    <>
                      <button
                        disabled={busy}
                        onClick={() =>
                          run(async () => {
                            const [d] = await api.request<Entry[]>(apiPath + '/history', { id: p.id })
                            view(d)
                          })
                        }
                      >
                        查看详情
                      </button>
                      {['failed', 'unknown'].includes(p.state) && (
                        <button onClick={() => confirm(p)}>重新发送</button>
                      )}
                    </>
                  ),
                ],
              ]}
            />
          )
        ) : (
          <Empty>暂无匹配的发送记录</Empty>
        ))}
      <HistoryPages
        pages={grouped ? groups : pages}
        set={grouped ? move : set}
        next={data && data.length > 50 ? data[49].id : undefined}
      />
      {selected && (
        <Modal detail="normal" title={name(selected)} close={() => view(undefined)}>
          <div className="stack">
            <div className="noticeMeta">
              <span>接收人</span>
              <strong>{selected.recipient}</strong>
              <span>渠道</span>
              <strong>{channels[selected.channel]}</strong>
              <span>结果</span>
              <span>
                {result(selected)} · {reasons[selected.code] || selected.code}
              </span>
              <span>生成时间</span>
              <span>{timestamp(selected.created)}</span>
              {selected.state === 'queued' && (
                <>
                  <span>预计发送</span>
                  <span>{timestamp(selected.due)}</span>
                </>
              )}
            </div>
            <strong>站内内容</strong>
            <div className="noticeBody">
              <b>{selected.title}</b>
              <p>{selected.body}</p>
            </div>
            {!!selected.history?.length && <h3>投递历史</h3>}
            {selected.history?.map((h) => (
              <div key={h.attempt}>
                {timestamp(h.started)} · {states[h.state]} · {reasons[h.code] || h.code}
              </div>
            ))}
            <small>已受理仅代表服务商接受请求。接收和已读状态来自消息中心回执。</small>
          </div>
        </Modal>
      )}
      {retry && (
        <FormPanel
          title="重新发送"
          action="确认重试"
          close={() => confirm(undefined)}
          submit={async () => {
            await api.request(apiPath + '/retry', {
              id: retry.id,
              attempts: retry.attempts,
              confirmed: true,
            })
            confirm(undefined)
            reload()
            notify('已重新排队')
          }}
        >
          <p>
            {name(retry)} · {retry.recipient} · {channels[retry.channel]}
          </p>
          <p>请先确认服务商未成功发送。消息超过 24 小时或已有其他渠道处理时，系统会再次检查能否重试。</p>
        </FormPanel>
      )}
    </>
  )
}
