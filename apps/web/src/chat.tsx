import { lazy, Suspense, useState, useRef, useEffect, useLayoutEffect, useCallback } from 'react'
import { createPortal } from 'react-dom'
import { Headset, Send, ImagePlus, CheckCheck, X, ArrowLeft, ShieldCheck, RefreshCw } from 'lucide-react'
import { describe, Fault, key } from './api'
import { at, bytes, label, now, Card, Empty, Line, Modal, useApp, useTask } from './ui'
import type { Screen } from './ui'
import { DutySettings } from './notification-desk'
import { useSpace } from './workspace'
import { timestamp } from './operators'
import type {
  Article,
  Thread,
  ChatMessage,
  ChatPhoto,
  ChatPage,
  ServiceReport,
  Suggestion,
} from './contracts'

// Never overlap refreshes. Only the current view can publish an async result.
function useSync<T>(fetcher: () => Promise<T>, ms: number, enabled = true) {
  const { revision } = useApp()
  const [value, set] = useState<T>()
  const [error, fail] = useState('')
  const [tick, bump] = useState(0)
  const refetch = useCallback(() => bump((v) => v + 1), [])
  useEffect(() => {
    if (!enabled) return
    let live = true,
      loading = false,
      timer = 0
    async function poll() {
      if (!live || loading) return
      window.clearTimeout(timer)
      if (!document.hidden) {
        loading = true
        try {
          const v = await fetcher()
          if (live) {
            set(v)
            fail('')
          }
        } catch (e) {
          if (live) fail(describe(e))
        } finally {
          loading = false
        }
      }
      if (live && ms) timer = window.setTimeout(poll, ms)
    }
    void poll()
    document.addEventListener('visibilitychange', poll)
    return () => {
      live = false
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', poll)
    }
  }, [revision, tick, fetcher, enabled, ms])
  return { value, error, refetch }
}
export function useUnread(menu: Screen[], tab: number, active: boolean) {
  const { api } = useApp()
  const { value } = useSync(
    useCallback(() => api.request<Thread>('/v1/support/status'), [api]),
    15000,
    !active,
  )
  const n = active ? 0 : value?.unread
  return !n
    ? menu
    : menu.map<Screen>((s, i) => (i === tab ? [s[0] + ' · ' + (n > 99 ? '99+' : n), s[1]] : s))
}
export function Visitor({ locked, autoOpen = false }: { locked: boolean; autoOpen?: boolean }) {
  const { features } = useApp()
  const member = features.entry?.member
  const [open, toggle] = useState(autoOpen)
  function start() {
    // Start guest chat on the member origin so login can prove ownership
    // using the same tab-local key, without URL or cross-site storage tokens.
    if (member && member !== location.origin) {
      location.assign(member + '/#/login?chat=1&tab=help')
      return
    }
    toggle(true)
  }
  return (
    <>
      <button type="button" disabled={locked} onClick={start}>
        <Headset />
        访客咨询
      </button>
      {open &&
        createPortal(
          <div onSubmit={(e) => e.stopPropagation()}>
            <Modal title="访客咨询" close={() => toggle(false)}>
              <Help guest />
            </Modal>
          </div>,
          document.body,
        )}
    </>
  )
}
function Issue({ error, retry }: { error: string; retry: () => void }) {
  return (
    <header role="alert">
      <span className="danger">{error}</span>
      <button type="button" onClick={retry}>
        重试
      </button>
    </header>
  )
}
export function Help({ guest = false }: { guest?: boolean }) {
  const { api } = useApp()
  const { value, error, refetch } = useSync(
    useCallback(async () => {
      if (guest) await api.visitor()
      return api.request<Thread>('/v1/support/open', {})
    }, [api, guest]),
    0,
  )
  if (error) return <Issue error={error} retry={refetch} />
  if (!value) return <Empty>正在打开会话…</Empty>
  return <Conversation id={value.id} key={value.id} />
}
type DraftBook = Map<string, { text: string; serial: string }>
export function Desk() {
  const { api } = useApp()
  const { target } = useSpace()
  const [mode, filter] = useState(target.filter || '')
  const [chat, show] = useState('')
  const drafts = useRef<DraftBook>(new Map())
  const { value, error, refetch } = useSync(
    useCallback(() => api.request<Thread[]>('/v1/admin/support'), [api]),
    4000,
  )
  const { busy, run } = useTask()
  const queue = value?.filter((x) =>
    mode === 'waiting'
      ? !x.assigned
      : mode === 'mine'
        ? x.mine
        : mode === 'unread'
          ? x.unread > 0
          : mode === 'guest'
            ? !x.member
            : mode === 'member'
              ? x.member
              : true,
  )
  const first = value?.find((x) => !x.assigned)
  const jumped = useRef('')
  useEffect(() => {
    if (!target.id || !value || jumped.current === target.id) return
    const match = value.find((x) => x.id === target.id)
    if (match) {
      jumped.current = target.id
      if (match.mine) show(match.id)
      else filter('waiting')
    }
  }, [target.id, value])
  function enter(x: Thread) {
    run(async () => {
      if (!x.mine) await api.request('/v1/admin/support/' + x.id + '/claim', {})
      show(x.id)
      refetch()
    })
  }
  useEffect(() => {
    if (!value) return
    for (const id of drafts.current.keys()) {
      if (!value.some((x) => x.id === id && x.mine) && chat !== id) drafts.current.delete(id)
    }
  }, [value])
  return (
    <div className={'deskLayout' + (chat ? ' hasChat' : '')}>
      <div className="deskList">
        <Card
          title="接待队列"
          extra={
            <button type="button" className="ghost" aria-label="同步会话" onClick={refetch}>
              <RefreshCw />
            </button>
          }
        >
          <div className="stack">
            <DutySettings />
            <button
              className="primary"
              disabled={busy || !first || !!error}
              onClick={() => first && enter(first)}
            >
              接待下一位
            </button>
            <select aria-label="会话分类" value={mode} onChange={(e) => filter(e.target.value)}>
              <option value="">全部会话</option>
              <option value="waiting">待接待</option>
              <option value="mine">我的会话</option>
              <option value="unread">未读</option>
              <option value="guest">访客</option>
              <option value="member">会员</option>
            </select>
            {error ? (
              <Issue error={error} retry={refetch} />
            ) : queue?.length === 0 ? (
              <Empty>当前没有待处理的会话</Empty>
            ) : (
              queue?.map((x) => (
                <div key={x.id} className="deskItem" aria-current={x.id === chat}>
                  <strong>{x.label}</strong>
                  <small>
                    {timestamp(x.latest)}
                    {x.unread > 0 ? ' · ' + x.unread + ' 未读' : ''}
                  </small>
                  <button disabled={busy || chat === x.id} onClick={() => enter(x)}>
                    {chat === x.id ? '接待中' : x.mine ? '继续接待' : '接单'}
                  </button>
                </div>
              ))
            )}
          </div>
        </Card>
      </div>
      {chat ? (
        <Conversation
          key={chat}
          id={chat}
          drafts={drafts.current}
          exit={(ended) => {
            if (ended) drafts.current.delete(chat)
            show('')
            refetch()
          }}
        />
      ) : (
        <div className="deskHint">
          <Empty>选择左侧会话，或按等待时间接待下一位</Empty>
        </div>
      )}
    </div>
  )
}

function ReplyPicker({ onDraft, close }: { onDraft: (text: string) => void; close: () => void }) {
  const { api } = useApp()
  const [q, find] = useState('')
  const { value, error, refetch } = useSync(
    useCallback(async () => {
      const [replies, guides] = await Promise.all([
        api.request<Article[]>('/v1/admin/support/replies'),
        api.request<Article[]>('/v1/public/articles/web'),
      ])
      return [...replies, ...guides.filter((x) => x.kind === 'guide')].filter(
        (x) => x.published && (!x.starts || x.starts <= now()),
      )
    }, [api]),
    0,
  )
  const rows = value?.filter((x) =>
    [x.title, x.category, x.body].join(' ').toLowerCase().includes(q.trim().toLowerCase()),
  )
  return (
    <Modal title="插入回复" close={close}>
      <div className="stack">
        <input
          type="search"
          placeholder="搜索话术或已发布的指南"
          aria-label="搜索回复"
          value={q}
          onChange={(e) => find(e.target.value)}
        />
        {error ? (
          <Issue error={error} retry={refetch} />
        ) : rows?.length === 0 ? (
          <Empty>没有匹配的回复</Empty>
        ) : (
          rows?.map((x) => (
            <div key={x.id}>
              <small>
                {x.kind === 'guide' ? '使用指南' : x.personal ? '个人回复' : '共享回复'} {x.category}
              </small>
              <Line
                label={x.title}
                onClick={() => {
                  onDraft(x.body)
                  close()
                }}
              >
                填入草稿
              </Line>
            </div>
          ))
        )}
      </div>
    </Modal>
  )
}

function Picture({ file, base }: { file: string; base: string }) {
  const { api } = useApp()
  const [data, view] = useState('')
  const { busy, run } = useTask()
  if (data) return <img loading="lazy" className="photo" alt="会话图片" src={data} />
  return (
    <button
      type="button"
      disabled={busy}
      onClick={() =>
        run(async () => {
          const v = await api.request<ChatPhoto>(base + 'files/' + file)
          if (!['image/png', 'image/jpeg'].includes(v.type)) throw new Fault('invalid_input')
          view('data:' + v.type + ';base64,' + v.image)
        })
      }
    >
      查看图片
    </button>
  )
}
function encode(file: File): Promise<string> {
  if (file.size > 524288 || !['image/png', 'image/jpeg'].includes(file.type))
    throw new Fault('invalid_input')
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result).split(',')[1])
    reader.onerror = () => reject(new Fault('invalid_input'))
    reader.readAsDataURL(file)
  })
}
const AssistantDraft = lazy(() =>
  import('./assistant-draft').then((m) => ({ default: m.AssistantDraft })),
)
function Assist({
  current,
  t,
  base,
  changed,
  exit,
  onDraft,
}: {
  current: string
  t: Thread
  base: string
  changed: () => void
  exit?: (ended?: boolean) => void
  onDraft: (text: string) => void
}) {
  const { api, notify } = useApp()
  const [draftOpen, openDraft] = useState(false)
  const [report, display] = useState<ServiceReport>()
  const [suggestions, pick] = useState<Suggestion[]>()
  const [confirm, ask] = useState(false)
  const { busy, run } = useTask()
  const canRead = t.diagnose_until > now(),
    canRefresh = t.refresh_until > now()
  useEffect(() => {
    display(undefined)
  }, [t.diagnose_until, t.owner_id])
  function consent(scope: string, seconds: number) {
    run(async () => {
      await api.request('/v1/support/consent', { thread: t.id, owner: t.owner_id, scope, seconds })
      ask(false)
      changed()
      notify(seconds ? '已授权 5 分钟' : '已撤销授权')
    })
  }
  if (!exit)
    return (
      <>
        <small>
          {t.closed
            ? '会话已结束，发送新消息可重新咨询'
            : t.assigned
              ? '正在接待 · ' + t.owner
              : t.latest
                ? '等待客服接待'
                : '发送消息后，客服会在这里回复。'}
        </small>
        {!t.member && <small>本页登录后将关联访客记录。请勿发送密码或验证码。</small>}
        {t.assigned && t.member && (
          <div className="actions">
            <button
              type="button"
              disabled={busy}
              onClick={() => (canRead ? consent('diagnose', 0) : ask(true))}
            >
              <ShieldCheck />
              {canRead ? '撤销诊断授权' : '授权客服诊断'}
            </button>
            {canRefresh && (
              <button type="button" disabled={busy} onClick={() => consent('refresh', 0)}>
                撤销线路刷新授权
              </button>
            )}
          </div>
        )}
        {confirm && (
          <Modal title="授权客服诊断" locked={busy} close={() => ask(false)}>
            <p>
              允许 {t.owner} 查看套餐、用量、设备数、可用线路数及最近订单状态。有效期 5
              分钟，随时可撤销。
            </p>
            <button
              type="button"
              disabled={busy}
              className="primary full"
              onClick={() => consent('diagnose', 300)}
            >
              允许查看 5 分钟
            </button>
          </Modal>
        )}
      </>
    )
  function operation(op: string) {
    run(async () => {
      const v = await api.request<ServiceReport>(base + t.id + '/' + op, {})
      if (op === 'diagnose') display(v)
      else if (op === 'refresh') {
        notify('刷新请求已交给授权设备')
        changed()
      } else exit?.(true)
    })
  }
  return (
    <>
      <header>
        <button type="button" className="ghost" aria-label="返回接待队列" onClick={() => exit()}>
          <ArrowLeft />
          {t.label}
        </button>
        <div className="actions">
          <button type="button" disabled={busy} onClick={() => operation('release')}>
            退回队列
          </button>
          <button type="button" disabled={busy} onClick={() => operation('close')}>
            结束会话
          </button>
        </div>
      </header>
      <div className="actions">
        <button
          type="button"
          disabled={busy}
          onClick={() =>
            run(async () => pick(await api.request<Suggestion[]>(base + 'suggest', { thread: t.id })))
          }
        >
          推荐回复
        </button>
        <button type="button" disabled={busy} onClick={() => openDraft(true)}>
          AI 草稿
        </button>
        {draftOpen && (
          <Suspense fallback={<small>正在加载…</small>}>
            <AssistantDraft
              thread={t.id}
              onDraft={onDraft}
              current={current}
              close={() => openDraft(false)}
            />
          </Suspense>
        )}
        {t.member && (
          <>
            <button type="button" disabled={!canRead || busy} onClick={() => operation('diagnose')}>
              查看诊断
            </button>
            <button
              type="button"
              disabled={!canRefresh || busy || !!t.refresh_id}
              onClick={() => operation('refresh')}
            >
              {t.refresh_id ? '等待设备确认' : '请求刷新线路'}
            </button>
          </>
        )}
      </div>
      {canRead && report && (
        <p className="summaryInfo">
          {report.plan} · {at(report.expires)} · 已用 {bytes(report.used)} / {bytes(report.quota)} · 设备{' '}
          {report.devices} / {report.limit} · 可用线路 {report.available} / {report.lines} · 最近订单{' '}
          {report.last_order === 'none' ? '无' : label(report.last_order)}
        </p>
      )}
      {suggestions && (
        <Modal title="推荐回复" locked={busy} close={() => pick(undefined)}>
          {suggestions.length === 0 ? (
            <Empty>没有匹配到已发布的内容</Empty>
          ) : (
            suggestions.map((x) => (
              <div key={x.id}>
                <Line
                  label={x.title}
                  onClick={() => {
                    onDraft(x.body)
                    pick(undefined)
                  }}
                >
                  填入草稿
                </Line>
                {x.can_draft && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        const reply = await api.request<{ text: string }>(base + 'draft', {
                          thread: t.id,
                          article: x.id,
                          revision: x.revision,
                        })
                        onDraft(reply.text)
                        pick(undefined)
                        notify('草稿已生成，请核对后发送')
                      })
                    }
                  >
                    生成回复草稿
                  </button>
                )}
              </div>
            ))
          )}
        </Modal>
      )}
    </>
  )
}
function Conversation({
  id,
  exit,
  drafts,
}: {
  id: string
  drafts?: DraftBook
  exit?: (ended?: boolean) => void
}) {
  const { api } = useApp()
  const base = exit ? '/v1/admin/support/' : '/v1/support/'
  const log = useRef<HTMLDivElement>(null)
  const seen = useRef(0)
  const saved = useRef<ChatMessage[]>([])
  const [draft, type] = useState(() => drafts?.get(id)?.text || '')
  const [picker, pick] = useState(false)
  const [media, choose] = useState<File>()
  const [serial, next] = useState(() => drafts?.get(id)?.serial || key())
  const [more, older] = useState(false)
  const [scroll, follow] = useState(true)
  const [past, history] = useState<ChatMessage[]>([])
  const { busy, run, submit } = useTask()
  const { value, error, refetch } = useSync(
    useCallback(async () => {
      const after = saved.current.at(-1)?.seq || 0
      const page = await api.request<ChatPage>(base + 'messages', { thread: id, after })
      if (!after) older(page.more)
      if (page.messages.length) {
        const last = saved.current.at(-1)?.seq || 0
        saved.current = saved.current.concat(page.messages.filter((m) => m.seq > last))
      }
      return { ...page, messages: saved.current }
    }, [id, base, api]),
    2600,
  )
  const length = value?.messages.length
  const ready = !!value && !error
  useEffect(() => {
    if (!ready) return
    let alive = true
    const send = (visible: boolean) => {
      void api.request(base + 'presence', { thread: id, visible }).catch(() => {})
    }
    const sync = () => {
      if (alive) send(!document.hidden && document.hasFocus() && scroll)
    }
    sync()
    const timer = window.setInterval(sync, 20000)
    document.addEventListener('visibilitychange', sync)
    window.addEventListener('blur', sync)
    window.addEventListener('focus', sync)
    return () => {
      alive = false
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', sync)
      window.removeEventListener('blur', sync)
      window.removeEventListener('focus', sync)
      send(false)
    }
  }, [ready, base, api, id, scroll])
  useLayoutEffect(() => {
    const e = log.current
    if (e && scroll) e.scrollTop = e.scrollHeight
  }, [length, scroll])
  useEffect(() => {
    if (error || !value || !scroll || document.hidden || !document.hasFocus()) return
    const last = value.messages.at(-1)?.seq || 0
    if (!value.thread.unread || last <= seen.current) return
    seen.current = last
    api.request(base + 'read', { thread: id, seq: last }).catch(() => {
      seen.current = 0
    })
  }, [error, value, scroll, id, base, api])
  function write(x: string) {
    const serial = key()
    if (x) drafts?.set(id, { text: x, serial })
    else drafts?.delete(id)
    type(x)
    next(serial)
  }
  function attach(x?: File) {
    choose(x)
    const serial = key()
    if (draft) drafts?.set(id, { text: draft, serial })
    next(serial)
  }
  if (!value || (exit && error))
    return error ? (
      <div className="stack">
        {exit && (
          <button type="button" onClick={() => exit()}>
            返回队列
          </button>
        )}
        <Issue error={error} retry={refetch} />
      </div>
    ) : (
      <Empty>正在同步消息…</Empty>
    )
  return (
    <div className="talk">
      {error && <Issue error={error} retry={refetch} />}
      <section className="deskAssist">
        <Assist
          current={draft}
          t={value.thread}
          base={base}
          changed={refetch}
          onDraft={write}
          exit={exit}
        />
        {exit && value.thread.member && value.thread.diagnose_until <= now() && (
          <>
            <small>会员同意后可查看诊断摘要。</small>
            <button
              onClick={() =>
                write('为排查问题，请在会话中点击「授权客服诊断」。授权 5 分钟，可随时撤销。')
              }
            >
              填入授权请求
            </button>
          </>
        )}
      </section>
      <div className="deskChat">
        {exit && (
          <header>
            <strong>{value.thread.label}</strong>
            <button onClick={() => pick(true)}>插入回复</button>
          </header>
        )}
        {picker && <ReplyPicker onDraft={write} close={() => pick(false)} />}
        <div
          ref={log}
          className="feed"
          role="log"
          aria-label="聊天消息"
          onScroll={(e) => {
            const v = e.currentTarget
            follow(v.scrollHeight - v.clientHeight - v.scrollTop < 30)
          }}
        >
          {more && (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  const before = (past[0] || value.messages[0])?.seq
                  const result = await api.request<ChatPage>(base + 'messages', {
                    thread: id,
                    before,
                  })
                  const old = log.current?.scrollHeight || 0
                  history((current) => result.messages.concat(current))
                  older(result.more)
                  requestAnimationFrame(() => {
                    const e = log.current
                    if (e) e.scrollTop += e.scrollHeight - old
                  })
                })
              }
            >
              加载更早消息
            </button>
          )}
          {past.length === 0 && length === 0 && <Empty>请描述遇到的问题</Empty>}
          {[...past, ...value.messages].map((m) => {
            const own = m.staff === !!exit
            return (
              <article key={m.seq} className={own ? 'sent' : ''}>
                <small>
                  {own ? '我' : m.name} · {timestamp(m.at)}
                  {own && m.seq <= value.thread.peer_seen && <CheckCheck aria-label="已读" />}
                </small>
                <div className="bubble">
                  {m.text}
                  {m.file && <Picture file={m.file} base={base} />}
                </div>
              </article>
            )
          })}
        </div>
        {!scroll && (
          <button type="button" onClick={() => follow(true)}>
            查看最新消息
          </button>
        )}
        <form
          className="compose"
          onSubmit={submit(async () => {
            const image = media ? await encode(media) : undefined
            await api.request(base + 'send', { thread: id, text: draft.trim(), key: serial, image })
            if (!drafts || drafts.get(id)?.serial === serial) write('')
            choose(undefined)
            follow(true)
            refetch()
          })}
        >
          <textarea
            aria-label="消息"
            rows={2}
            placeholder="输入消息…"
            value={draft}
            maxLength={2000}
            disabled={busy}
            required={!media}
            onChange={(e) => write(e.target.value)}
          />
          <footer>
            {media ? (
              <button type="button" className="ghost" onClick={() => attach()}>
                <X />
                移除图片
              </button>
            ) : (
              <label className="uploader">
                <ImagePlus />
                添加图片
                <input
                  aria-label="添加图片"
                  type="file"
                  accept="image/jpeg,image/png"
                  disabled={busy}
                  onChange={(e) => attach(e.target.files?.[0])}
                />
              </label>
            )}
            <button className="primary" disabled={busy || (!draft.trim() && !media)}>
              <Send />
              发送
            </button>
          </footer>
          <small>
            {media && media.size > 524288 ? '图片太大，请重新选择。' : 'PNG 或 JPEG，最大 512 KB'}
          </small>
        </form>
      </div>
    </div>
  )
}
