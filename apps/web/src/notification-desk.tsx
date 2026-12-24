import { useState, useCallback, useEffect, useRef } from 'react'
import { Bell } from 'lucide-react'
import { useApp, useLoad, useTask, Modal } from './ui'
import { useSpace, type PageKey } from './workspace'
import { InboxBot, InboxPreferences } from './notification-inbox'
import { describe } from './api'
import './notification-desk.css'

type Item = {
  title: string
  body: string
  created: number
  read: number
  received: number
  id: number
  destination: string
  resource: string
}
type Feed = { unread: number; items: Item[] }
const inbox = '/v1/admin/inbox'
const links: PageKey[] = [
  'orders',
  'desk',
  'seats',
  'servers',
  'lines',
  'alerts',
  'gtm',
  'certificates',
  'tasks',
  'cloudHosts',
  'overview',
  'withdrawals',
  'reconcile',
]
export function StaffBell() {
  const { api, revision } = useApp()
  const { can, visit } = useSpace()
  const [open, show] = useState(false)
  const [page, select] = useState<'messages' | 'prefs'>('messages')
  const [data, set] = useState<Feed>()
  const [past, setPast] = useState<Item[]>([])
  const [error, fail] = useState('')
  const [complete, done] = useState(false)
  const [desktop, permit] = useState(
    () =>
      typeof Notification !== 'undefined' &&
      Notification.permission === 'granted' &&
      localStorage.getItem('notify:' + api.staff?.id) === 'yes',
  )
  const { run, busy } = useTask()
  const latest = useRef<number | null>(null)
  const serial = useRef(0)
  const refresh = useCallback(async () => {
    const n = ++serial.current
    try {
      const feed = await api.request<Feed>(inbox)
      if (n !== serial.current) return
      set(feed)
      fail('')
      const first = feed.items[0]
      if (
        first &&
        latest.current !== null &&
        first.id > latest.current &&
        document.hidden &&
        desktop &&
        !first.read
      ) {
        try {
          const alert = new Notification('FastCat', {
            body: '后台有新的待处理消息',
            tag: 'fastcat-inbox',
          })
          alert.onclick = () => {
            window.focus()
            select('messages')
            show(true)
            alert.close()
          }
        } catch {
          permit(false)
        }
      }
      latest.current = first?.id || 0
    } catch (err) {
      if (n === serial.current) fail(describe(err))
    }
  }, [api, desktop])
  useEffect(() => {
    let stopped = false
    let timer: number
    async function poll() {
      await refresh()
      if (!stopped) timer = window.setTimeout(poll, 15000)
    }
    void poll()
    const wake = () => {
      if (!document.hidden) void refresh()
    }
    document.addEventListener('visibilitychange', wake)
    return () => {
      stopped = true
      serial.current++
      document.removeEventListener('visibilitychange', wake)
      clearTimeout(timer)
    }
  }, [refresh, revision])
  useEffect(() => {
    if (!open || page !== 'messages') return
    const ids = data?.items.filter((x) => !x.received).map((x) => x.id)
    if (ids?.length) void api.request(inbox + '/receipt', { ids, read: false }).catch(() => {})
  }, [open, api, data, page])
  const rows = [...(data?.items || []), ...past.filter((i) => !data?.items.find((x) => x.id === i.id))]
  function read(ids: number[], item?: Item) {
    run(async () => {
      if (ids.length) {
        await api.request(inbox + '/receipt', { ids, read: true })
        setPast((past) => past.map((i) => (ids.includes(i.id) ? { ...i, read: 1 } : i)))
        await refresh()
      }
      const dest = links.find((k) => k === item?.destination)
      if (dest && can(dest)) {
        show(false)
        visit(dest, item?.resource ? { id: item.resource } : {})
      }
    })
  }
  return (
    <>
      <button
        className="icon staffBell"
        aria-label="后台收件箱"
        title="后台收件箱"
        onClick={() => {
          setPast([])
          done(false)
          select('messages')
          show(true)
          void refresh()
        }}
      >
        <Bell />
        {!!data?.unread && <b>{data.unread > 99 ? '99+' : data.unread}</b>}
      </button>
      {open && (
        <Modal title="后台收件箱" close={() => show(false)}>
          <div className="stack">
            <div className="actions">
              <button onClick={() => select('messages')} aria-pressed={page === 'messages'}>
                消息 {data?.unread || 0}
              </button>
              <button onClick={() => select('prefs')} aria-pressed={page === 'prefs'}>
                接收设置
              </button>
            </div>
            {error && (
              <div role="alert">
                {error}
                <button onClick={() => void refresh()}>重试</button>
              </div>
            )}
            {page === 'prefs' ? (
              <>
                <InboxPreferences path={inbox} />
                <InboxBot path={inbox + '/telegram'} />
                {'Notification' in window && (
                  <button
                    type="button"
                    onClick={() =>
                      run(async () => {
                        const yes = !desktop && (await Notification.requestPermission()) === 'granted'
                        localStorage.setItem('notify:' + api.staff?.id, yes ? 'yes' : 'no')
                        permit(yes)
                      })
                    }
                  >
                    {desktop ? '关闭浏览器通知' : '开启浏览器通知'}
                  </button>
                )}
              </>
            ) : (
              <>
                {data && (
                  <button
                    disabled={busy || data.items.every((x) => x.read)}
                    onClick={() => read(data.items.filter((x) => !x.read).map((x) => x.id))}
                  >
                    最近 50 条标为已读
                  </button>
                )}
                {!rows.length && !error && <p>{data ? '暂无消息' : '正在加载…'}</p>}
                {rows.map((item) => (
                  <button
                    className="inboxMessage"
                    key={item.id}
                    disabled={busy}
                    onClick={() => read(item.read ? [] : [item.id], item)}
                  >
                    <b>
                      {!item.read && '● '}
                      {item.title}
                    </b>
                    <span>{item.body}</span>
                    <small>{new Date(item.created * 1000).toLocaleString()}</small>
                  </button>
                ))}
                {rows.length >= 50 && !complete && (
                  <button
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        const next = await api.request<Feed>(inbox + '/list', {
                          before: rows.at(-1)?.id,
                        })
                        setPast([...past, ...next.items])
                        done(next.items.length < 50)
                      })
                    }
                  >
                    更早的消息
                  </button>
                )}
              </>
            )}
          </div>
        </Modal>
      )}
    </>
  )
}

type Duty = {
  mode: string
  start: number
  end: number
  capacity: number
  autoAssign: boolean
  revision: number
}
const dutyPath = '/v1/admin/support/duty'
export function DutySettings() {
  const { api, notify, reload } = useApp()
  const [edit, set] = useState<Duty>()
  const { busy, submit } = useTask()
  const { data } = useLoad<{ allowed: boolean; settings: Duty; active: boolean }>(dutyPath, 30000)
  if (!data?.allowed) return null
  const hhmm = (v: number) =>
    [Math.floor(v / 60), v % 60].map((n) => String(n).padStart(2, '0')).join(':')
  const minutes = (v: string) => Number(v.slice(0, 2)) * 60 + Number(v.slice(3))
  return (
    <>
      <button aria-label="值班设置" onClick={() => set(data.settings)}>
        {data.active ? '值班中' : '未值班'} · {data.settings.autoAssign ? '自动接待' : '手动接待'}
      </button>
      {edit && (
        <Modal title="值班设置" close={() => set(undefined)} locked={busy}>
          <form
            className="stack"
            onSubmit={submit(async () => {
              await api.request(dutyPath, edit)
              reload()
              set(undefined)
              notify('值班设置已保存')
            })}
          >
            <label>
              接收时间
              <select value={edit.mode} onChange={(e) => set({ ...edit, mode: e.target.value })}>
                <option value="auto">坐席在线时</option>
                <option value="on">始终值班</option>
                <option value="schedule">每天固定时段</option>
                <option value="off">暂停接待提醒</option>
              </select>
            </label>
            {edit.mode === 'schedule' && (
              <>
                <label>
                  开始时间（北京时间）
                  <input
                    type="time"
                    required
                    value={hhmm(edit.start)}
                    onChange={(e) => set({ ...edit, start: minutes(e.target.value) })}
                  />
                </label>
                <label>
                  结束时间（可跨夜）
                  <input
                    type="time"
                    required
                    value={hhmm(edit.end)}
                    onChange={(e) => set({ ...edit, end: minutes(e.target.value) })}
                  />
                </label>
              </>
            )}
            <label className="noticeChoice">
              <input
                type="checkbox"
                checked={edit.autoAssign}
                onChange={(e) => set({ ...edit, autoAssign: e.target.checked })}
              />
              值班期间自动接待
            </label>
            {edit.autoAssign && (
              <label>
                最多同时接待（人）
                <input
                  type="number"
                  required
                  min={1}
                  max={50}
                  value={edit.capacity}
                  onChange={(e) => set({ ...edit, capacity: Number(e.target.value) })}
                />
              </label>
            )}
            <small>
              自动分配优先选择会话较少的值班客服。暂停接待后，已接手的会话仍需你处理或退回队列。
            </small>
            <button disabled={busy} className="primary">
              保存值班设置
            </button>
          </form>
        </Modal>
      )}
    </>
  )
}
