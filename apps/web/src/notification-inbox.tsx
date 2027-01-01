import { webText, localized } from './web-language'
import { useState, useEffect } from 'react'
import { destination } from './member-navigation'
import { Empty, useApp, useLoad, useQuery, useTask } from './ui'
import { timestamp } from './operators'
import './notification-inbox.css'
import { MemberBulletins } from './bulletins'

const root = '/v1/account/notifications'
type Message = {
  id: number
  title: string
  title_en?: string
  body_en?: string
  kind: string
  body: string
  destination: string
  resource: string
  read: number
  received: number
  created: number
}
type Feed = {
  unread: number
  rewards?: boolean
  unreadByTab?: { store: number; invite: number; profile: number }
  items: Message[]
}
type Preferences = {
  announcementMarketing?: boolean
  messageSound?: boolean
  supportSound?: boolean
  disabled: string[]
  muted: string[]
  quietStart: number
  quietEnd: number
  language: string
  offset: number
}
const choices = {
  mail: webText('邮件', 'Email'),
  telegram: 'Telegram',
  push: webText('客户端推送', 'App notifications'),
}
export function InboxPreferences({ path = root }: { path?: string }) {
  const { data, message } = useLoad<{
    preferences: Preferences
    revision: number
    topics?: { label: string; kinds: string[] }[]
  }>(path + '/preferences')
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  if (!data) return message
  const { preferences: p, revision } = data
  const clock = (v: number) =>
    [Math.floor(v / 60), v % 60].map((x) => String(x).padStart(2, '0')).join(':')
  function minute(v: FormDataEntryValue | null) {
    const [h, m] = String(v).split(':').map(Number)
    return h * 60 + m
  }
  const topics: Record<string, string[]> =
    path === root
      ? Object.fromEntries(
          (data.topics || []).map((g) => [
            (
              {
                账号与安全: webText('账号与安全', 'Account and security'),
                套餐与流量: webText('套餐与流量', 'Plan and data'),
                订单与支付: webText('订单与支付', 'Orders and payments'),
                奖励与权益: webText('奖励与权益', 'Rewards and benefits'),
                系统与公告: webText('系统与公告', 'System and announcements'),
                营销推广: webText('营销推广', 'Promotions'),
              } as Record<string, string>
            )[g.label] ?? g.label,
            g.kinds.filter((k) => k !== 'announcement.marketing'),
          ]),
        )
      : {}
  return (
    <form
      className="stack"
      onSubmit={submit(async (f) => {
        const disabled = Object.keys(choices).filter((k) => !f.has(k))
        const muted = new Set(p.muted)
        for (const [label, keys] of Object.entries(topics))
          if (keys && f.has(label) !== keys.some((k) => !p.muted.includes(k)))
            for (const k of keys) {
              if (f.has(label)) muted.delete(k)
              else muted.add(k)
            }
        await api.request(path + '/preferences', {
          revision,
          preferences: {
            ...p,
            messageSound: f.has('messageSound'),
            supportSound: f.has('supportSound'),
            ...(path === root ? { announcementMarketing: f.has('announcementMarketing') } : {}),
            disabled,
            muted: [...muted],
            offset: -new Date().getTimezoneOffset(),
            language: f.get('language'),
            quietStart: minute(f.get('start')),
            quietEnd: minute(f.get('end')),
          },
        })
        notify(webText('通知偏好已保存', 'Notification settings saved'))
        reload()
      })}
    >
      <strong>{path === root ? webText('客户端提示音', 'App sounds') : '提示音'}</strong>
      <div className="inboxOptions">
        <label>
          <input type="checkbox" name="messageSound" defaultChecked={p.messageSound !== false} />
          {webText('消息提示音', 'Notification sound')}
        </label>
        <label>
          <input type="checkbox" name="supportSound" defaultChecked={p.supportSound !== false} />
          {path === root ? webText('客服消息提示音', 'Support chat sound') : '客户消息提示音'}
        </label>
      </div>
      <small>
        {webText(
          '关闭声音后仍会收到消息和未读提醒。',
          'Muting sounds keeps messages and unread badges on.',
        )}
      </small>
      <strong>{webText('外部提醒', 'Delivery channels')}</strong>
      <div className="inboxOptions">
        {Object.entries(choices).map(([k, label]) => (
          <label key={k}>
            <input type="checkbox" name={k} defaultChecked={!p.disabled.includes(k)} />
            {label}
          </label>
        ))}
      </div>
      <small>
        {webText(
          '选择允许接收的渠道。实际发送还需后台开启、绑定账号或授权设备。',
          'Choose which channels you allow. Delivery also depends on service availability, linked accounts and device permissions.',
        )}
      </small>
      {path === root && (
        <>
          <label className="annSubscription">
            <input
              type="checkbox"
              name="announcementMarketing"
              defaultChecked={!!p.announcementMarketing}
            />
            {webText('接收营销公告提醒', 'Receive promotional announcements')}
          </label>
          <strong>{webText('通知主题', 'Topics')}</strong>
          <div className="inboxOptions">
            {Object.entries(topics).map(([label, keys]) => (
              <label key={label}>
                <input
                  type="checkbox"
                  name={label}
                  defaultChecked={keys.some((k) => !p.muted.includes(k))}
                />
                {label}
                {keys.some((k) => p.muted.includes(k)) && keys.some((k) => !p.muted.includes(k))
                  ? webText('（部分开启）', ' (partially enabled)')
                  : ''}
              </label>
            ))}
          </div>
        </>
      )}
      <label>
        {webText('通知语言', 'Notification language')}{' '}
        <select name="language" defaultValue={p.language}>
          <option value="zh">{webText('简体中文', 'Chinese')}</option>
          <option value="en">English</option>
        </select>
      </label>
      <div className="inboxOptions">
        <label>
          {webText('免打扰开始', 'Quiet hours start')}{' '}
          <input name="start" required type="time" defaultValue={clock(p.quietStart)} />
        </label>
        <label>
          {webText('免打扰结束', 'Quiet hours end')}{' '}
          <input required name="end" type="time" defaultValue={clock(p.quietEnd)} />
        </label>
      </div>
      <small>
        {webText(
          '按当前设备时区保存。起止时间相同时关闭免打扰，验证码照常发送。',
          'Uses this device’s time zone. Set both times to the same value to disable quiet hours. Verification codes are always sent.',
        )}
      </small>
      <button className="primary" disabled={busy}>
        {webText('保存偏好', 'Save settings')}
      </button>
    </form>
  )
}
export function InboxBot({ path = '/v1/account/telegram' }: { path?: string }) {
  const { api, notify, reload } = useApp()
  const [link, setLink] = useState<{ url: string; expires: number }>()
  const { busy, run } = useTask()
  const { data, message } = useLoad<{
    enabled: boolean
    linked: boolean
    active: boolean
    username: string
  }>(path, link ? 4000 : 0, true)
  if (!data) return message
  return (
    <div className="stack">
      <strong>{webText('Telegram 私聊', 'Telegram direct messages')}</strong>
      <span>
        {data.active
          ? webText('已绑定 @', 'Linked to @') + data.username
          : data.linked
            ? webText('原机器人已停用，请先解绑', 'Previous bot disabled. Unlink it first.')
            : data.enabled
              ? webText('仅通过 @', 'Link in a private chat with @') +
                data.username +
                webText(' 的私聊绑定', ' only')
              : webText('平台暂未开启个人绑定', 'Account linking is currently unavailable.')}
      </span>
      {data.active && (
        <small>
          {webText(
            '私聊发送 /help 查看自助服务。可查套餐、流量、设备数、订单和未读数。请勿发送密码或验证码。',
            'Send /help in a private chat to check your plan, data, devices, orders and unread messages. Never send passwords or verification codes.',
          )}
        </small>
      )}
      {data.linked ? (
        <button
          disabled={busy}
          onClick={() =>
            run(async () => {
              await api.request(path + '/unlink', { confirmed: true })
              setLink(undefined)
              notify(webText('已解除绑定', 'Account unlinked'))
              reload()
            })
          }
        >
          {webText('解除绑定', 'Unlink')}
        </button>
      ) : (
        data.enabled && (
          <>
            <button
              disabled={busy}
              onClick={() =>
                run(async () => {
                  setLink(
                    await api.request<{ url: string; expires: number }>(path + '/link', {
                      confirmed: true,
                    }),
                  )
                })
              }
            >
              {link
                ? webText('重新生成绑定链接', 'Regenerate link')
                : webText('生成绑定链接', 'Create link')}
            </button>
            {link && (
              <>
                <a href={link.url} target="_blank" rel="noreferrer">
                  {webText('在 Telegram 中完成绑定', 'Finish linking in Telegram')}
                </a>
                <small>
                  {webText('请在', 'Before')} {timestamp(link.expires)}{' '}
                  {webText(
                    '前于私聊点击开始，切勿转发此链接。',
                    'tap Start in the private chat. Do not share this link.',
                  )}
                </small>
              </>
            )}
          </>
        )
      )}
    </div>
  )
}
export function useMemberInbox(legacyRewards = 0, open = false) {
  const { data: summary, message: summaryStatus } = useLoad<Feed>(root, open ? 3000 : 15000, true)
  // Per-tab badges are subsets of the inbox. Older servers report rewards separately.
  const total = (summary?.unread ?? 0) + (summary?.rewards ? 0 : legacyRewards)
  return { open, summary, summaryStatus, total }
}
export function PersonalInbox({
  go,
  open,
  openArticle,
  summary,
  summaryStatus,
}: { go: (i: number) => void; openArticle: (id: string) => void } & ReturnType<typeof useMemberInbox>) {
  const [page, setPage] = useState([0])
  const [category, select] = useState<'all' | 'message' | 'announcement'>('all')
  const announcements = category === 'announcement'
  const firstPage = category === 'all' && page.length === 1
  const { data, message } = useQuery<Feed>(
    open && !announcements && !firstPage ? root + '/list' : null,
    {
      before: page.at(-1),
      messagesOnly: category === 'message',
    },
  )
  const { api, reload } = useApp()
  const { busy, run } = useTask()
  // The first unfiltered page is already refreshed by useMemberInbox.
  const inbox = firstPage ? summary : data
  const unread = inbox?.items.filter((i) => !i.read).map((x) => x.id) || []
  useEffect(() => {
    if (!open || announcements || !inbox) return
    const ids = inbox.items.filter((i) => !i.received).map((i) => i.id)
    if (ids.length) void api.request(root + '/receipt', { ids, read: false }).catch(() => {})
  }, [api, inbox, open, announcements])
  const mark = (ids: number[], move?: number) =>
    run(async () => {
      if (ids.length) await api.request(root + '/receipt', { ids, read: true })
      reload()
      if (move !== undefined) {
        go(move)
      }
    })
  return (
    <div className="stack">
      <div className="actions" role="group" aria-label={webText('消息分类', 'Message categories')}>
        {(['all', 'message', 'announcement'] as const).map((name) => (
          <button
            key={name}
            aria-pressed={category === name}
            className={category === name ? 'primary' : ''}
            onClick={() => {
              if (category === name) return
              select(name)
              setPage([0])
            }}
          >
            {
              {
                all: webText('全部', 'All'),
                message: webText('消息', 'Messages'),
                announcement: webText('公告', 'Announcement'),
              }[name]
            }
          </button>
        ))}
      </div>
      {announcements ? (
        <MemberBulletins list active={open} open={openArticle} />
      ) : (
        <>
          <div className="actions">
            <button disabled={!unread.length || busy} onClick={() => mark(unread)}>
              {webText('本页标为已读', 'Mark this page as read')}
            </button>
            <button disabled={page.length < 2} onClick={() => setPage(page.slice(0, -1))}>
              {webText('上一页', 'Previous')}
            </button>
            <button
              disabled={inbox?.items.length !== 50}
              onClick={() => inbox && setPage([...page, inbox.items[49].id])}
            >
              {webText('下一页', 'Next')}
            </button>
          </div>
          {firstPage ? summaryStatus : message}
          {inbox && !inbox.items.length && <Empty>{webText('暂无通知', 'No notifications')}</Empty>}
          {inbox?.items.map((item) => (
            <button
              key={item.id}
              className="inboxMessage"
              disabled={busy}
              onClick={() =>
                item.destination === 'announcement' && item.resource
                  ? openArticle(item.resource)
                  : mark(
                      item.read || item.destination === 'support' ? [] : [item.id],
                      item.kind === 'client.update'
                        ? destination.releases
                        : Object.hasOwn(destination, item.destination)
                          ? destination[item.destination]
                          : undefined,
                    )
              }
            >
              <b>
                {!item.read && (
                  <span className="memberUnreadDot" role="img" aria-label={webText('未读', 'Unread')} />
                )}
                {item.destination === 'announcement' && webText('公告 · ', 'Announcement · ')}
                {localized(item.title, item.title_en)}
              </b>
              <span>{localized(item.body, item.body_en)}</span>
              <small>{timestamp(item.created)}</small>
            </button>
          ))}
        </>
      )}
    </div>
  )
}
