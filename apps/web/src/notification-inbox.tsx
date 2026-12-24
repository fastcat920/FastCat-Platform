import { useState, useEffect } from 'react'
import { Bell } from 'lucide-react'
import { Card, Empty, Modal, useApp, useLoad, useQuery, useTask } from './ui'
import { timestamp } from './operators'
import './notification-inbox.css'
import { BulletinDetail } from './bulletins'

const root = '/v1/account/notifications'
type Message = {
  id: number
  title: string
  kind: string
  body: string
  destination: string
  resource: string
  read: number
  received: number
  created: number
}
type Feed = { unread: number; items: Message[] }
type Preferences = {
  announcementMarketing?: boolean
  disabled: string[]
  muted: string[]
  quietStart: number
  quietEnd: number
  language: string
  offset: number
}
const choices = { mail: '邮件', telegram: 'Telegram', push: '客户端推送' }
export function InboxPreferences({ path = root }: { path?: string }) {
  const { data, message } = useLoad<{ preferences: Preferences; revision: number }>(
    path + '/preferences',
  )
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
      ? {
          公告提醒: ['announcement.normal', 'announcement.important', 'announcement.urgent'],
          套餐到期: ['plan.expiring', 'plan.expired'],
          流量提醒: ['traffic.low', 'traffic.empty', 'traffic.reset'],
          订单动态: ['order.paid', 'order.refund', 'plan.changed'],
          客服回复: ['support.reply'],
          营销推广: [
            'marketing.coupon',
            'marketing.expiry',
            'marketing.promotion',
            'marketing.referral',
            'marketing.gift',
            'marketing.update',
          ],
        }
      : {}
  return (
    <form
      className="stack"
      onSubmit={submit(async (f) => {
        const disabled = Object.keys(choices).filter((k) => !f.has(k))
        const muted = new Set(p.muted)
        for (const [label, keys] of Object.entries(topics))
          if (keys)
            for (const k of keys) {
              if (f.has(label)) muted.delete(k)
              else muted.add(k)
            }
        await api.request(path + '/preferences', {
          revision,
          preferences: {
            ...p,
            ...(path === root ? { announcementMarketing: f.has('announcementMarketing') } : {}),
            disabled,
            muted: [...muted],
            offset: -new Date().getTimezoneOffset(),
            language: f.get('language'),
            quietStart: minute(f.get('start')),
            quietEnd: minute(f.get('end')),
          },
        })
        notify('通知偏好已保存')
        reload()
      })}
    >
      <strong>外部提醒</strong>
      <div className="inboxOptions">
        {Object.entries(choices).map(([k, label]) => (
          <label key={k}>
            <input type="checkbox" name={k} defaultChecked={!p.disabled.includes(k)} />
            {label}
          </label>
        ))}
      </div>
      <small>选择允许接收的渠道。实际发送还需后台开启、绑定账号或授权设备。</small>
      {path === root && (
        <>
          <label className="annSubscription">
            <input
              type="checkbox"
              name="announcementMarketing"
              defaultChecked={!!p.announcementMarketing}
            />
            接收营销公告提醒
          </label>
          <strong>通知主题</strong>
          <div className="inboxOptions">
            {Object.entries(topics).map(([label, keys]) => (
              <label key={label}>
                <input
                  type="checkbox"
                  name={label}
                  defaultChecked={!keys?.some((k: string) => p.muted.includes(k))}
                />
                {label}
              </label>
            ))}
          </div>
        </>
      )}
      <label>
        通知语言
        <select name="language" defaultValue={p.language}>
          <option value="zh">简体中文</option>
          <option value="en">English</option>
        </select>
      </label>
      <div className="inboxOptions">
        <label>
          免打扰开始
          <input name="start" required type="time" defaultValue={clock(p.quietStart)} />
        </label>
        <label>
          免打扰结束
          <input required name="end" type="time" defaultValue={clock(p.quietEnd)} />
        </label>
      </div>
      <small>按当前设备时区保存。起止时间相同时关闭免打扰，验证码照常发送。</small>
      <button className="primary" disabled={busy}>
        保存偏好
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
      <strong>Telegram 私聊</strong>
      <span>
        {data.active
          ? '已绑定 @' + data.username
          : data.linked
            ? '原机器人已停用，请先解绑'
            : data.enabled
              ? '仅通过 @' + data.username + ' 的私聊绑定'
              : '平台暂未开启个人绑定'}
      </span>
      {data.active && (
        <small>
          私聊发送 /help 查看自助服务。可查套餐、流量、设备数、订单和未读数。请勿发送密码或验证码。
        </small>
      )}
      {data.linked ? (
        <button
          disabled={busy}
          onClick={() =>
            run(async () => {
              await api.request(path + '/unlink', { confirmed: true })
              setLink(undefined)
              notify('已解除绑定')
              reload()
            })
          }
        >
          解除绑定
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
              {link ? '重新生成绑定链接' : '生成绑定链接'}
            </button>
            {link && (
              <>
                <a href={link.url} target="_blank" rel="noreferrer">
                  在 Telegram 中完成绑定
                </a>
                <small>请在 {timestamp(link.expires)} 前于私聊点击开始，切勿转发此链接。</small>
              </>
            )}
          </>
        )
      )}
    </div>
  )
}
const pages: Record<string, number> = {
  home: 0,
  store: 1,
  orders: 2,
  coupons: 3,
  gifts: 4,
  invite: 5,
  devices: 6,
  support: 7,
  releases: 9,
}
export function PersonalInbox({ go }: { go: (i: number) => void }) {
  const [open, show] = useState(false)
  const [page, setPage] = useState([0])
  const [article, view] = useState('')
  const { data, message } = useQuery<Feed>(root + '/list', { before: page.at(-1) })
  const { data: summary } = useLoad<Feed>(root, open ? 3000 : 15000, true)
  const { api, reload } = useApp()
  const { busy, run } = useTask()
  const inbox = page.length === 1 ? summary || data : data
  const unread = inbox?.items.filter((i) => !i.read).map((x) => x.id) || []
  useEffect(() => {
    if (!open || !inbox) return
    const ids = inbox.items.filter((i) => !i.received).map((i) => i.id)
    if (ids.length) void api.request(root + '/receipt', { ids, read: false }).catch(() => {})
  }, [api, inbox, open])
  const mark = (ids: number[], move?: number) =>
    run(async () => {
      if (ids.length) await api.request(root + '/receipt', { ids, read: true })
      reload()
      if (move !== undefined) {
        show(false)
        go(move)
      }
    })
  return (
    <Card
      title="消息中心"
      extra={
        <button
          onClick={() => {
            show(true)
            reload()
          }}
        >
          <Bell />
          查看消息{summary?.unread ? ' · ' + summary.unread : ''}
        </button>
      }
    >
      {inbox?.items.length ? (
        <span>
          {inbox.items[0].title} · {timestamp(inbox.items[0].created)}
        </span>
      ) : (
        message || <small>暂无新通知</small>
      )}
      {article && <BulletinDetail id={article} close={() => view('')} />}
      {open && !article && (
        <Modal title="消息中心" close={() => show(false)}>
          <div className="stack">
            <div className="actions">
              <button disabled={!unread.length || busy} onClick={() => mark(unread)}>
                本页标为已读
              </button>
              <button disabled={page.length < 2} onClick={() => setPage(page.slice(0, -1))}>
                上一页
              </button>
              <button
                disabled={inbox?.items.length !== 50}
                onClick={() => inbox && setPage([...page, inbox.items[49].id])}
              >
                下一页
              </button>
            </div>
            {message}
            {inbox && !inbox.items.length && <Empty>暂无通知</Empty>}
            {inbox?.items.map((item) => (
              <button
                key={item.id}
                className="inboxMessage"
                disabled={busy}
                onClick={() =>
                  item.destination === 'announcement' && item.resource
                    ? view(item.resource)
                    : mark(item.read ? [] : [item.id], pages[item.destination])
                }
              >
                <b>
                  {item.read ? '' : '● '}
                  {item.title}
                </b>
                <span>{item.body}</span>
                <small>{timestamp(item.created)}</small>
              </button>
            ))}
          </div>
        </Modal>
      )}
    </Card>
  )
}
