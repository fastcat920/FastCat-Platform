import { CaseEditor, priorities, progressLabels } from './desk-case'
import { streamFor } from './chat-events'
import {
  lazy,
  Suspense,
  useMemo,
  type ReactNode,
  useState,
  useRef,
  useEffect,
  useLayoutEffect,
  useCallback,
} from 'react'
import { ChatRating } from './chat-rating'
import { DeskContext } from './desk-context'
import './desk.css'
import { createPortal } from 'react-dom'
import {
  Headset,
  Search,
  ChevronLeft,
  ChevronRight,
  Send,
  ImagePlus,
  Check,
  Reply,
  CheckCheck,
  Smile,
  Keyboard,
  CircleUserRound,
  Sparkles,
  CircleAlert,
  Clock,
  X,
  ArrowLeft,
  ShieldCheck,
  RefreshCw,
} from 'lucide-react'
import { describe, Fault, key } from './api'
import { bytes, label, now, Card, Empty, Line, Modal, useApp, useTask } from './ui'
import { DutySettings, useDeskShift } from './notification-desk'
import { useSpace } from './workspace'
import { timestamp } from './operators'
import { useReplyFill, internalLink, MessageText, Snippets } from './content-links'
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
function useSync<T>(fetcher: () => Promise<T>, ms: number, enabled = true, admin?: boolean) {
  const { revision, api } = useApp()
  const [value, set] = useState<T>()
  const [error, fail] = useState('')
  const [tick, bump] = useState(0)
  const refetch = useCallback(() => bump((v) => v + 1), [])
  useEffect(() => {
    if (!enabled) return
    const stream = admin === undefined ? undefined : streamFor(api, admin)
    let dirty = false
    let live = true,
      loading = false,
      timer = 0
    async function poll() {
      if (!live) return
      if (loading) {
        dirty = true
        return
      }
      dirty = false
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
      if (live && ms) timer = window.setTimeout(poll, dirty ? 80 : stream?.active ? 30000 : ms)
    }
    const off = stream?.subscribe(() => {
      if (dirty) return
      dirty = true
      if (loading) return
      clearTimeout(timer)
      timer = window.setTimeout(poll, 80)
    })
    void poll()
    document.addEventListener('visibilitychange', poll)
    return () => {
      off?.()
      live = false
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', poll)
    }
  }, [revision, tick, fetcher, enabled, ms, api, admin])
  return { value, error, refetch }
}
export function useSupportUnread() {
  const { api } = useApp()
  const { value } = useSync(
    useCallback(() => api.request<Thread>('/v1/support/status'), [api]),
    15000,
    true,
    false,
  )
  return value?.unread || 0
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
type ReplyRef = Pick<Article, 'id' | 'revision'>
type DraftBook = Map<string, { text: string; serial: string; source?: ReplyRef; media?: File; quote?: ChatMessage }>
const scopes = { mine: '我负责', waiting: '待接待', ai: 'AI 接待', all: '全部' }
const facets: Record<string, Record<string, string>> = {
  回复: { awaiting: '待回复', replied: '已回复' },
  处理进度: progressLabels,
  优先级: { low: '低', normal: '普通', important: '重要', urgent: '紧急' },
  客户身份: { guest: '访客', member: '会员' },
  来源: { web: '官网', account: '会员中心', client: '客户端' },
}
function deskTime(seconds: number) {
  const d = new Date(seconds * 1000),
    today = new Date()
  if (d.toDateString() === today.toDateString()) return d.toTimeString().slice(0, 5)
  today.setDate(today.getDate() - 1)
  return d.toDateString() === today.toDateString() ? '昨天' : d.toLocaleDateString()
}
const pageSize = 20
type QueuePage = { items: Thread[]; total: number; counts: Record<string, number> }
type Selection = Pick<Thread, 'id' | 'mine' | 'round'>
function waiting(x: Thread) {
  return !x.closed && !x.assigned && x.state === 'waiting'
}
function threadState(x: Thread) {
  return x.closed
    ? '已结束'
    : x.mine
      ? '我在接待'
      : x.assigned
        ? (x.owner || '其他坐席') + ' 接待中'
        : x.state === 'ai'
          ? 'AI 接待中'
          : waiting(x)
            ? '待接待'
            : '新会话'
}
function draftID(t: Selection) {
  return t.id + ':' + t.round
}
export function Desk() {
  const { api, notify } = useApp()
  const shift = useDeskShift()
  const supervisor = !!shift.data?.supervisor
  const canFindMember = !!shift.data?.capabilities?.includes('profile')
  const { target } = useSpace()
  const [mode, filter] = useState(
    target.filter && Object.hasOwn(scopes, target.filter) ? target.filter : 'mine',
  )
  const scope = mode === 'all' && !supervisor ? 'mine' : mode
  const [status, setStatus] = useState(target.filter === 'closed' ? 'closed' : 'open')
  const [more, expand] = useState(false)
  const [criteria, setCriteria] = useState<Record<string, string>>(() => {
    const key = target.filter || ''
    const group = Object.keys(facets).find((k) => Object.hasOwn(facets[k], key))
    const init: Record<string, string> = {}
    if (group) init[group] = key
    else if (['overdue', 'unread', 'handoff'].includes(key)) init[key] = key
    return init
  })
  const [dates, range] = useState({ since: 0, until: 0, owner: '' })
  const applied =
    Object.values(criteria).filter(Boolean).length + Object.values(dates).filter(Boolean).length
  const state = scope === 'waiting' || scope === 'ai' ? 'open' : status
  const [input, type] = useState('')
  const [q, search] = useState('')
  const [offset, page] = useState(0)
  const [chat, show] = useState<Selection>()
  const drafts = useRef<DraftBook>(new Map())
  const request = useMemo(
    () => ({
      scope,
      status: state,
      filters: Object.values(criteria).filter(Boolean),
      ...dates,
      owner: supervisor ? dates.owner : '',
      q,
      offset,
      limit: pageSize,
    }),
    [scope, state, criteria, dates, supervisor, q, offset],
  )
  const { value, error, refetch } = useSync(
    useCallback(
      async () => ({
        request,
        data: await api.request<QueuePage>('/v1/admin/support/queue', request),
      }),
      [api, request],
    ),
    4000,
    true,
    true,
  )
  const queue = value?.request === request ? value.data : undefined
  const { busy, run } = useTask()
  const first = queue?.items.find(waiting)
  const nextAvailable = first || queue?.counts.waiting
  function nextWaiting() {
    if (first && !offset) return claim(first)
    run(async () => {
      const next = await api.request<QueuePage>('/v1/admin/support/queue', {
        ...request,
        scope: 'waiting',
        offset: 0,
        limit: 1,
      })
      const t = next.items[0]
      if (t) {
        await api.request('/v1/admin/support/' + t.id + '/claim', { round: t.round })
        show({ ...t, mine: true })
        if (scope !== 'all') {
          filter('mine')
          page(0)
          setStatus('open')
        }
      }
      refetch()
    })
  }
  const locked = busy || shift.data?.seat_enabled === false
  useEffect(() => {
    if (target.id) show({ id: target.id, mine: false, round: 0 })
  }, [target.id])
  useEffect(() => {
    if (!queue) return
    if (offset > 0 && queue.total <= offset)
      page(Math.floor(Math.max(0, queue.total - 1) / pageSize) * pageSize)
    // A paginated or filtered page says nothing about conversations outside this page.
    for (const x of queue.items) {
      if (!x.mine || x.closed) drafts.current.delete(draftID(x))
    }
    show((current) => {
      if (!current) return current
      const row = queue.items.find((x) => x.id === current.id)
      return row && (row.mine !== current.mine || row.round !== current.round) ? row : current
    })
  }, [queue, offset])
  function claim(x: Thread) {
    run(async () => {
      try {
        await api.request('/v1/admin/support/' + x.id + '/claim', { round: x.round })
        show((current) => (current === chat ? { id: x.id, mine: true, round: x.round } : current))
        if (scope !== 'all') {
          filter('mine')
          page(0)
          setStatus('open')
        }
      } finally {
        refetch()
      }
    })
  }
  function exit(ended?: boolean) {
    if (ended && chat) drafts.current.delete(draftID(chat))
    show((current) => (current === chat ? undefined : current))
    refetch()
  }
  function find(text: string) {
    page(0)
    search(text.trim())
    if (q === text.trim() && offset === 0) refetch()
  }
  return (
    <div
      className={
        'deskWorkspace' +
        (chat ? ' hasSelection' : '') +
        (chat && (chat.mine || api.staff?.role === 'manager') ? ' hasContext' : '')
      }
    >
      <div className="deskQueue">
        <Card
          title="接待队列"
          extra={
            <button type="button" className="ghost" aria-label="同步会话" onClick={refetch}>
              <RefreshCw />
            </button>
          }
        >
          <DutySettings {...shift} />
          <button
            className="primary"
            disabled={locked || !nextAvailable || !!error}
            onClick={nextWaiting}
          >
            接待下一位
          </button>
          <div className="deskScopes" aria-label="会话范围">
            {Object.entries(scopes)
              .filter(([k]) => k !== 'all' || supervisor)
              .map(([k, title]) => (
                <button
                  key={k}
                  aria-label={title}
                  aria-pressed={scope === k}
                  onClick={() => {
                    filter(k)
                    page(0)
                  }}
                >
                  {title}
                  <small>{queue?.counts[k] || ''}</small>
                </button>
              ))}
          </div>
          <div className="deskSearch">
            <select
              aria-label="会话状态"
              value={state}
              disabled={scope === 'waiting' || scope === 'ai'}
              onChange={(e) => {
                setStatus(e.target.value)
                page(0)
              }}
            >
              <option value="open">进行中</option>
              <option value="closed">已结束</option>
              <option value="any">全部状态</option>
            </select>
            <button onClick={() => expand(true)}>过滤器{applied ? ' · ' + applied : ''}</button>
          </div>
          {more && (
            <Modal drawer title="筛选会话" close={() => expand(false)}>
              <form
                className="stack"
                onSubmit={(e) => {
                  e.preventDefault()
                  const data = new FormData(e.currentTarget)
                  const value = (k: string) => String(data.get(k) || '')
                  const date = (k: string) => Date.parse(value(k)) / 1000 || 0
                  const fields: Record<string, string> = {}
                  for (const k of [...Object.keys(facets), 'unread', 'overdue', 'handoff'])
                    fields[k] = value(k)
                  if (date('until') && date('since') >= date('until'))
                    return notify('结束时间应晚于起始时间', true)
                  setCriteria(fields)
                  range({ since: date('since'), until: date('until'), owner: value('owner').trim() })
                  page(0)
                  expand(false)
                }}
              >
                {Object.entries(facets).map(([name, options]) => (
                  <label key={name}>
                    {name}
                    <select name={name} defaultValue={criteria[name]}>
                      <option value="">不限</option>
                      {Object.entries(options).map(([key, title]) => (
                        <option key={key} value={key}>
                          {title}
                        </option>
                      ))}
                    </select>
                  </label>
                ))}
                {Object.entries({ unread: '仅未读', overdue: '超时未回复', handoff: '等待转人工' }).map(
                  ([k, v]) => (
                    <label key={k}>
                      <input type="checkbox" name={k} value={k} defaultChecked={!!criteria[k]} />
                      {v}
                    </label>
                  ),
                )}
                {supervisor && (
                  <label>
                    负责人 ID
                    <input name="owner" defaultValue={dates.owner} />
                  </label>
                )}
                {(['since', 'until'] as const).map((k) => (
                  <label key={k}>
                    {k === 'since' ? '最后消息起始时间' : '结束时间（不含）'}
                    <input
                      type="datetime-local"
                      name={k}
                      defaultValue={
                        dates[k]
                          ? new Date(
                              dates[k] * 1000 - new Date(dates[k] * 1000).getTimezoneOffset() * 60000,
                            )
                              .toISOString()
                              .slice(0, 16)
                          : ''
                      }
                    />
                  </label>
                ))}
                <button
                  type="button"
                  onClick={() => {
                    range({ since: 0, until: 0, owner: '' })
                    setCriteria({})
                    page(0)
                    expand(false)
                  }}
                >
                  重置筛选
                </button>
                <button className="primary">应用筛选</button>
              </form>
            </Modal>
          )}
          <form
            className="deskSearch"
            onSubmit={(e) => {
              e.preventDefault()
              find(input)
            }}
          >
            <input
              aria-label="查找会话"
              placeholder={canFindMember ? 'ID、会员号、邮箱、主题或消息' : '会话 ID 或前 6 位'}
              maxLength={254}
              value={input}
              onChange={(e) => type(e.target.value)}
            />
            {(q || input) && (
              <button
                type="button"
                aria-label="清除搜索"
                onClick={() => {
                  type('')
                  find('')
                }}
              >
                <X />
              </button>
            )}
            <button aria-label="搜索会话">
              <Search />
            </button>
          </form>
          <div className="deskRows" key={JSON.stringify(request)} aria-busy={!queue && !error}>
            {error ? (
              <Issue error={error} retry={refetch} />
            ) : !queue ? (
              <Empty>正在同步会话…</Empty>
            ) : !queue.items.length ? (
              <Empty>{q ? '此分类下没有匹配的会话。' : '当前没有待处理的会话'}</Empty>
            ) : (
              queue.items.map((x) => (
                <button
                  type="button"
                  key={x.id}
                  className="deskRow"
                  data-tone={
                    x.closed
                      ? 'closed'
                      : x.overdue
                        ? 'overdue'
                        : x.state === 'ai'
                          ? 'ai'
                          : x.state === 'waiting'
                            ? 'waiting'
                            : x.awaiting
                              ? 'awaiting'
                              : 'replied'
                  }
                  aria-label={x.mine ? '继续接待' : '预览会话'}
                  aria-describedby={'desk-thread-' + x.id}
                  aria-current={chat?.id === x.id}
                  disabled={busy}
                  onClick={() => show(x)}
                >
                  <i aria-hidden="true">
                    {x.avatar ? (
                      <img className="deskPortrait" src={'data:image/jpeg;base64,' + x.avatar} alt="" />
                    ) : x.member ? (
                      '会'
                    ) : (
                      '访'
                    )}
                  </i>
                  <span>
                    <strong id={'desk-thread-' + x.id}>{x.label}</strong>
                    <time>{deskTime(x.latest)}</time>
                  </span>
                  <span>
                    <em>{x.preview || x.subject || threadState(x)}</em>
                    {!x.closed && x.unread > 0 && (
                      <b>
                        {Math.min(99, x.unread)}
                        {x.unread > 99 ? '+' : ''}
                      </b>
                    )}
                  </span>
                  <small>
                    {[
                      x.closed
                        ? '已结束'
                        : x.overdue
                          ? '超时未回复'
                          : x.state === 'waiting'
                            ? '待接待'
                            : x.awaiting
                              ? '待回复'
                              : x.state === 'ai'
                                ? 'AI 接待'
                                : x.progress && x.progress !== 'active'
                                  ? progressLabels[x.progress]
                                  : '已回复',
                      x.assigned && !x.mine && x.owner,
                      x.priority > 1 && priorities[x.priority],
                      x.due && !x.closed && (x.due <= now() ? '跟进已到期' : timestamp(x.due)),
                      x.waiting_since &&
                        !x.closed &&
                        '等待 ' + Math.max(0, Math.floor((now() - x.waiting_since) / 60)) + ' 分钟',
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </small>
                </button>
              ))
            )}
          </div>
          {queue && (
            <footer className="deskPaging">
              <button
                aria-label="上一页"
                disabled={!offset}
                onClick={() => page(Math.max(0, offset - pageSize))}
              >
                <ChevronLeft />
              </button>
              <small>
                第 {1 + offset / pageSize} 页 · 共 {queue.total} 条
              </small>
              <button
                aria-label="下一页"
                disabled={offset + pageSize >= queue.total}
                onClick={() => page(offset + pageSize)}
              >
                <ChevronRight />
              </button>
            </footer>
          )}
        </Card>
      </div>
      {!chat ? (
        <div className="deskPrompt">
          <Empty>选择会话预览消息，接单后即可回复。</Empty>
        </div>
      ) : chat.mine ? (
        <Conversation
          key={draftID(chat)}
          id={chat.id}
          round={chat.round}
          drafts={drafts.current}
          capabilities={shift.data?.capabilities}
          exit={exit}
        />
      ) : (
        <>
          {' '}
          <ThreadPreview
            key={chat.id}
            id={chat.id}
            exit={exit}
            claim={claim}
            locked={locked}
            canTransfer={supervisor && !!shift.data?.capabilities?.includes('transfer')}
            owned={(thread) => show((current) => (current === chat ? thread : current))}
          />
          {api.staff?.role === 'manager' && (
            <aside className="deskContextPane">
              <DeskContext
                key={chat.id}
                thread={chat.id}
                canViewHistory
                readOnly
                draft=""
                onDraft={() => {}}
              />
            </aside>
          )}
        </>
      )}
    </div>
  )
}

function ThreadPreview({
  id,
  exit,
  claim,
  locked,
  canTransfer,
  owned,
}: {
  id: string
  exit: (ended?: boolean) => void
  claim: (thread: Thread) => void
  locked: boolean
  canTransfer: boolean
  owned: (thread: Thread) => void
}) {
  const { api } = useApp()
  const [transfer, setTransfer] = useState<Thread>()
  const { value, error, refetch } = useSync(
    useCallback(
      () => api.request<ChatPage>('/v1/admin/support/' + encodeURIComponent(id) + '/preview', {}),
      [api, id],
    ),
    6000,
    true,
    true,
  )
  const thread = value?.thread
  useEffect(() => {
    if (!error && thread?.mine && !thread.closed) owned(thread)
    if (
      error ||
      transfer?.owner_id !== thread?.owner_id ||
      transfer?.round !== thread?.round ||
      thread?.closed ||
      !canTransfer
    )
      setTransfer(undefined)
  }, [thread, error, canTransfer])
  const canMove = canTransfer && thread?.assigned && !thread.mine && !thread.closed && thread.owner_id
  return (
    <section className="talk deskPreview" aria-label="会话预览">
      <header>
        <button type="button" className="ghost" aria-label="返回接待队列" onClick={() => exit()}>
          <ArrowLeft />
          {thread?.avatar && (
            <img className="deskPortrait" src={'data:image/jpeg;base64,' + thread.avatar} alt="" />
          )}
          <span className="deskEmail">{thread?.label || '会话预览'}</span>
        </button>
        {thread && <strong>{threadState(thread)}</strong>}
      </header>
      {error ? (
        <Issue error={error} retry={refetch} />
      ) : !value || !thread ? (
        <Empty>正在加载会话…</Empty>
      ) : (
        <>
          <small>只读预览 · 本轮最近 8 条消息，预览不会标为已读。</small>
          <div className="feed" role="log" aria-label="预览消息">
            {!value.messages.length && <Empty>本轮暂无消息</Empty>}
            {value.messages.map((m) => (
              <article key={m.seq} data-source={m.source}>
                <small>
                  {m.source === 'system'
                    ? '系统'
                    : m.source === 'ai'
                      ? 'AI 助手'
                      : m.source === 'human'
                        ? m.name || '客服'
                        : '用户'}{' '}
                  · {timestamp(m.at)}
                </small>
                <div className="bubble">{m.text || '图片消息'}</div>
              </article>
            ))}
          </div>
          {!thread.closed && !thread.assigned && (waiting(thread) || thread.state === 'ai') && (
            <button className="primary" type="button" disabled={locked} onClick={() => claim(thread)}>
              {thread.state === 'ai' ? '人工接管' : '接单'}
            </button>
          )}
          {canMove && (
            <button type="button" onClick={() => setTransfer(thread)}>
              转交会话
            </button>
          )}
          {canMove && transfer && (
            <TransferChat
              thread={transfer}
              close={() => setTransfer(undefined)}
              done={() => exit(true)}
            />
          )}
        </>
      )}
    </section>
  )
}

function useDeskPane() {
  const [query] = useState(() => window.matchMedia('(min-width: 1240px)'))
  const [wide, resize] = useState(query.matches)
  const [open, show] = useState(false)
  useEffect(() => {
    const change = () => {
      resize(query.matches)
      show(false)
    }
    query.addEventListener('change', change)
    return () => query.removeEventListener('change', change)
  }, [query])
  return { wide, open, show }
}

function Picture({ file, base }: { file: string; base: string }) {
  const { api } = useApp()
  const [data, view] = useState('')
  const { busy, run } = useTask()
  if (data.startsWith('txt:'))
    return (
      <pre style={{ whiteSpace: 'pre-wrap', overflow: 'auto', maxHeight: 300 }}>{data.slice(4)}</pre>
    )
  if (data) return <img loading="lazy" className="photo" alt="会话图片" src={data} />
  return (
    <button
      type="button"
      disabled={busy}
      onClick={() =>
        run(async () => {
          const v = await api.request<ChatPhoto>(base + 'files/' + file)
          if (v.type === 'text/plain') {
            view(
              'txt:' + new TextDecoder().decode(Uint8Array.from(atob(v.image), (c) => c.charCodeAt(0))),
            )
            return
          }
          if (!['image/png', 'image/jpeg'].includes(v.type)) throw new Fault('invalid_input')
          view('data:' + v.type + ';base64,' + v.image)
        })
      }
    >
      查看图片或文本
    </button>
  )
}
function encode(file: File): Promise<string> {
  if (file.size > 524288 || !['image/png', 'image/jpeg', 'text/plain'].includes(file.type))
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
function Diagnosis({
  report: r,
  orders,
  current,
  onDraft,
  close,
}: {
  report: ServiceReport
  orders: boolean
  current: string
  onDraft: (next: string) => void
  close: () => void
}) {
  const next = current.trim() ? current + '\n' + r.reply : r.reply
  const tooLong = next.length > 2000 || new TextEncoder().encode(next).length > 6000
  return (
    <Modal drawer title="VPN 排查" close={close}>
      <div className="stack">
        <div className="summaryInfo stack">
          <strong>{r.finding}</strong>
          {r.refresh_state && <span>节点刷新 · {r.refresh_state}</span>}
          <span>套餐 · {r.issue === 'no_plan' ? '未开通' : r.plan}</span>
          <span>{r.advice}</span>
          <small>仅供坐席参考 · 检查于 {timestamp(r.checked_at)}</small>
        </div>
        <section>
          {r.issue !== 'no_plan' && (
            <>
              <Line label="有效期至">{timestamp(r.expires)}</Line>
              <Line label="剩余流量 / 总量">
                {bytes(r.remaining)} / {bytes(r.quota)}
              </Line>
              {r.reset_at > 0 && <Line label="下次重置">{timestamp(r.reset_at)}</Line>}
              <Line label="设备数 / 上限">
                {r.devices} / {r.limit || '不限'}
              </Line>
              <Line label="可用 / 启用 / 授权节点">
                {r.available} / {r.enabled} / {r.lines}
              </Line>
            </>
          )}
          {orders && r.last_order && (
            <Line label="最近订单">{r.last_order === 'none' ? '无' : label(r.last_order)}</Line>
          )}
        </section>
        <small>只读授权至 {timestamp(r.authorized_until)}。退款、补单及资产调整请转管理员核实。</small>
        <strong>建议回复</strong>
        <p>{r.reply}</p>
        {tooLong && <small role="alert">草稿过长，请先精简内容。</small>}
        <button
          type="button"
          className="primary full"
          disabled={tooLong || !r.reply}
          onClick={() => {
            if (r.authorized_until > now()) onDraft(next)
            close()
          }}
        >
          {current.trim() ? '追加到草稿' : '填入回复草稿'}
        </button>
      </div>
    </Modal>
  )
}
type TransferTarget = {
  id: string
  name: string
  active: number
  capacity: number
  foreground: boolean
}
function TransferChat({ thread, close, done }: { thread: Thread; close: () => void; done: () => void }) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [selected, pick] = useState('')
  const [failure, fail] = useState('')
  const { value, error, refetch } = useSync(
    useCallback(() => api.request<TransferTarget[]>('/v1/admin/support/targets'), [api]),
    15000,
  )
  const targets = value?.filter((x) => x.id !== thread.owner_id)
  const target = targets?.find((x) => x.id === selected)
  return (
    <Modal drawer title="转交会话" close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async () => {
          if (!thread.owner_id || !target || error) return
          fail('')
          try {
            await api.request('/v1/admin/support/' + thread.id + '/transfer', {
              target: target.id,
              owner: thread.owner_id,
              round: thread.round,
            })
            done()
            notify('会话已转交给' + target.name)
          } catch (e) {
            fail(
              e instanceof Fault && e.code === 'conflict'
                ? '会话归属或坐席状态已变化，请重新选择。'
                : describe(e),
            )
            pick('')
            refetch()
          }
        })}
      >
        <Line label="当前会话">{thread.label}</Line>
        <p className="caption">
          转交后保留会话记录，清除未发送的草稿。新坐席需要重新获得用户的诊断和刷新授权。
        </p>
        {error ? (
          <Issue error={error} retry={refetch} />
        ) : !targets ? (
          <p role="status">正在获取在班坐席…</p>
        ) : !targets.length ? (
          <div className="stack">
            <p role="status">暂无其他在班且未满员的坐席。</p>
            <button type="button" onClick={refetch}>
              刷新坐席
            </button>
          </div>
        ) : (
          <label>
            接收坐席
            <select
              value={target?.id || ''}
              onChange={(e) => {
                pick(e.target.value)
                fail('')
              }}
              required
              disabled={busy}
            >
              <option value="">请选择接收坐席</option>
              {targets.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}　{x.foreground ? '前台在线' : '后台值班'}　{x.active} / {x.capacity}
                </option>
              ))}
            </select>
          </label>
        )}
        {failure && (
          <p className="stale" role="alert">
            {failure}
          </p>
        )}
        <div className="actions">
          <button type="button" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="primary" disabled={busy || !!error || !target}>
            确认转交
          </button>
        </div>
      </form>
    </Modal>
  )
}
function SessionAI({ thread, done }: { thread: Thread; done: () => void }) {
  const { api, notify } = useApp()
  const { run, busy } = useTask()
  const [summary, remember] = useState('')
  const [text, edit] = useState<string>()
  const [handback, ask] = useState(false)
  const [failure, fail] = useState('')
  function open() {
    if (summary) return edit(summary)
    run(async () => {
      const result = await api.request<{ text: string }>(
        '/v1/admin/support/' + thread.id + '/summary',
        {},
      )
      edit(result.text)
    })
  }
  return (
    <>
      <button type="button" disabled={busy} onClick={open}>
        会话摘要
      </button>
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          fail('')
          ask(true)
        }}
      >
        交回 AI
      </button>
      {text !== undefined && (
        <Modal
          title="会话摘要"
          drawer
          editForm
          close={() => edit(undefined)}
          actions={
            <button
              type="button"
              className="primary"
              onClick={() => {
                remember(text.trim())
                edit(undefined)
              }}
            >
              暂存摘要
            </button>
          }
        >
          <p className="caption">摘要只在当前接待页暂存，不发送给用户。离开会话或转交后清除。</p>
          <label>
            摘要内容
            <textarea rows={10} value={text} onChange={(e) => edit(e.target.value)} />
          </label>
        </Modal>
      )}
      {handback && (
        <Modal drawer title="交回 AI" locked={busy} close={() => ask(false)}>
          <p>交回后结束本次人工接待，清除未发送的草稿和本页摘要。AI 从用户下一条消息开始回复。</p>
          {!!thread.waiting_since ? (
            <p role="alert">请先回复用户的待处理消息。</p>
          ) : (
            failure && (
              <p className="stale" role="alert">
                {failure}
              </p>
            )
          )}
          <div className="actions">
            <button type="button" disabled={busy} onClick={() => ask(false)}>
              取消
            </button>
            <button
              type="button"
              disabled={busy || !!thread.waiting_since}
              className="primary"
              onClick={() =>
                run(async () => {
                  fail('')
                  try {
                    await api.request('/v1/admin/support/' + thread.id + '/handback', {
                      round: thread.round,
                    })
                    done()
                    notify('已交回 AI，将从用户下一条消息开始回复')
                  } catch (e) {
                    if (e instanceof Fault && e.code === 'ai_disabled')
                      fail('当前接待策略仅允许人工，或关联的智能体不可用。请联系管理员检查接待设置。')
                    else if (e instanceof Fault && e.code === 'conflict')
                      fail('会话已变化，请确认当前归属并先回复待处理的消息。')
                    else fail(describe(e))
                  }
                })
              }
            >
              确认交回
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}

function RequestHuman({ id, round, changed }: { id: string; round: number; changed: () => void }) {
  const { api } = useApp()
  const { run, busy } = useTask()
  const [humanKey] = useState(key)
  const [humanRequested, requested] = useState(false)
  return (
    <button
      type="button"
      disabled={busy || humanRequested}
      onClick={() =>
        run(async () => {
          try {
            await api.request('/v1/support/send', { thread: id, text: '转人工', key: humanKey, round })
            requested(true)
          } catch (error) {
            if (!(error instanceof Fault && error.code === 'conflict')) throw error
          } finally {
            changed()
          }
        })
      }
    >
      {humanRequested ? '已申请人工接待' : '转人工'}
    </button>
  )
}
function Assist({
  tools,
  capabilities,
  current,
  t,
  base,
  changed,
  exit,
  onDraft,
}: {
  tools?: ReactNode
  capabilities: string[]
  current: string
  t: Thread
  base: string
  changed: () => void
  exit?: (ended?: boolean) => void
  onDraft: (text: string) => void
}) {
  const { api, notify } = useApp()
  const fill = useReplyFill()
  const [editingCase, editCase] = useState(false)
  const [draftOpen, openDraft] = useState(false)
  const [report, display] = useState<ServiceReport>()
  const [suggestions, pick] = useState<Suggestion[]>()
  const [confirm, ask] = useState(false)
  const { busy, run } = useTask()
  const [transferring, transfer] = useState(false)
  const canTransfer = !!(exit && t.mine && t.owner_id && capabilities.includes('transfer'))
  useEffect(() => {
    if (!canTransfer) transfer(false)
  }, [canTransfer])
  const ai = capabilities.includes('ai')
  const diagnose = capabilities.includes('diagnose')
  const orders = capabilities.includes('orders')
  useEffect(() => {
    if (!ai) openDraft(false)
  }, [ai])
  const canRead = t.diagnose_until > now(),
    canRefresh = t.refresh_until > now()
  const grant = useRef(0)
  useEffect(() => {
    function clearReport() {
      grant.current++
      display(undefined)
    }
    clearReport()
    if (!t.mine || !diagnose || t.diagnose_until <= now()) return
    const timer = window.setTimeout(clearReport, Math.max(0, t.diagnose_until * 1000 - Date.now()))
    document.addEventListener('visibilitychange', clearReport)
    return () => {
      grant.current++
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', clearReport)
    }
  }, [t.diagnose_until, t.owner_id, t.mine, t.id, t.round, diagnose, orders])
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
            : t.state === 'ai'
              ? 'AI 接待中'
              : t.assigned
                ? t.owner || '客服'
                : t.latest
                  ? '等待客服接待'
                  : '发送消息后，客服会在这里回复。'}
        </small>
        {t.closed && <ChatRating key={t.round} thread={t} changed={changed} />}
        {(t.state === 'ai' || t.state === 'new') && (
          <RequestHuman key={t.round} id={t.id} round={t.round} changed={changed} />
        )}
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
              允许 {t.owner}{' '}
              查看套餐、流量及重置时间、设备数和节点可用情况。有订单权限的坐席还可查看最近订单状态。
              只读授权有效期 5 分钟，随时可撤销。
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
      const activeGrant = grant.current
      const payload = op === 'close' || op === 'release' ? { round: t.round } : {}
      const v = await api.request<ServiceReport>(base + t.id + '/' + op, payload)
      if (op === 'diagnose') {
        if (activeGrant !== grant.current || document.hidden) return
        if (v.authorized_until > now() && v.authorized_until === t.diagnose_until) display(v)
        else {
          notify('诊断授权已变化，请重新确认')
          changed()
        }
      } else if (op === 'refresh') {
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
          {t.avatar && (
            <img className="deskPortrait" src={'data:image/jpeg;base64,' + t.avatar} alt="" />
          )}
          <span className="deskEmail">{t.label}</span>
        </button>
        <div className="actions">
          {t.mine && t.desk_revision && (
            <button type="button" onClick={() => editCase(true)}>
              会话设置
            </button>
          )}
          {editingCase && <CaseEditor initial={t} close={() => editCase(false)} changed={changed} />}
          {canTransfer && (
            <button type="button" disabled={busy} onClick={() => transfer(true)}>
              转交会话
            </button>
          )}
          {canTransfer && transferring && (
            <TransferChat thread={t} close={() => transfer(false)} done={() => exit(true)} />
          )}
          <button type="button" disabled={busy} onClick={() => operation('release')}>
            退回队列
          </button>
          <button type="button" disabled={busy} onClick={() => operation('close')}>
            结束会话
          </button>
        </div>
      </header>
      <div className="actions">
        {tools}
        <button
          type="button"
          disabled={busy}
          onClick={() =>
            run(async () => pick(await api.request<Suggestion[]>(base + 'suggest', { thread: t.id })))
          }
        >
          推荐回复
        </button>
        {ai && (
          <button type="button" disabled={busy} onClick={() => openDraft(true)}>
            AI 草稿
          </button>
        )}
        {ai && t.mine && !t.closed && <SessionAI key={t.round} thread={t} done={() => exit(true)} />}
        {ai && draftOpen && (
          <Suspense fallback={<small>正在加载…</small>}>
            <AssistantDraft
              thread={t.id}
              onDraft={onDraft}
              current={current}
              close={() => openDraft(false)}
            />
          </Suspense>
        )}
        {diagnose && t.member && (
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
      {diagnose && canRead && t.mine && report && report.authorized_until === t.diagnose_until && (
        <Diagnosis
          report={report}
          orders={orders}
          current={current}
          onDraft={onDraft}
          close={() => display(undefined)}
        />
      )}
      {suggestions && (
        <Modal drawer title="推荐回复" locked={busy} close={() => pick(undefined)}>
          {suggestions.length === 0 ? (
            <Empty>没有匹配到已发布的内容</Empty>
          ) : (
            suggestions.map((x) => (
              <div key={x.id}>
                <Line
                  label={x.title}
                  onClick={() =>
                    run(async () => {
                      if (await fill(x, t.id, t.round, onDraft)) pick(undefined)
                    })
                  }
                >
                  填入草稿
                </Line>
                <small>
                  {x.kind === 'guide' ? '文档' : '快捷回复'} · 匹配得分 {x.score}（标题每项 4
                  分，正文每项 1 分）
                </small>
                {ai && x.can_draft && (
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
function QuoteStrip({ message, open }: { message: ChatMessage; open: () => void }) {
  return <button type="button" className="quoteStrip" title="查看原消息" onClick={open}>
    <strong>{message.source === 'ai' ? 'AI 助手' : message.name}</strong>
    <span>{message.text.replace(/\s+/g, ' ').trim() || '附件'}</span>
  </button>
}
type DisplayMessage = ChatMessage & { quote?: ChatMessage; portrait?: string; ownKey?: string }
function chatRows(page: ChatPage): DisplayMessage[] {
  return page.messages.map((m) => ({
    ...m,
    quote: page.quotes?.[m.seq],
    portrait: page.portraits?.[page.speakers?.[m.seq] || ''],
    ownKey: page.own_keys?.[m.seq],
  }))
}
function Conversation({
  id,
  round = 0,
  exit,
  drafts,
  capabilities = [],
}: {
  id: string
  round?: number
  capabilities?: string[]
  drafts?: DraftBook
  exit?: (ended?: boolean) => void
}) {
  const { api, notify } = useApp()
  const draftKey = draftID({ id, round, mine: true })
  const pane = useDeskPane()
  const [collapsed, collapse] = useState(false)
  const [knowledge, setKnowledge] = useState(false)
  const [vpn, setVPN] = useState(false)
  const base = exit ? '/v1/admin/support/' : '/v1/support/'
  const log = useRef<HTMLDivElement>(null)
  const seen = useRef(0)
  const saved = useRef<DisplayMessage[]>([])
  const editor = useRef<HTMLTextAreaElement>(null)
  const keyboardHeight = useRef(260)
  const [covered, setCovered] = useState(0)
  const [emoji, showEmoji] = useState(false)
  const [outbox, setOutbox] = useState<{
    key: string
    text: string
    failed: boolean
    quote?: ChatMessage
    seq?: number
  } | null>(null)
  const [pinned, setPinned] = useState(0)
  useEffect(() => {
    const viewport = window.visualViewport
    const measure = () => {
      if (!viewport || viewport.scale !== 1) return
      const h = Math.max(0, Math.round(window.innerHeight - viewport.height))
      setCovered(h)
      if (document.activeElement === editor.current && h > 140) keyboardHeight.current = h
    }
    const dismiss = (e: PointerEvent) => {
      if (
        !(e.target instanceof Element) ||
        e.target.closest('.chatEmoji, .chatPanel, .messageEditor textarea')
      )
        return
      editor.current?.blur()
      showEmoji(false)
    }
    viewport?.addEventListener('resize', measure)
    document.addEventListener('pointerdown', dismiss, true)
    return () => {
      viewport?.removeEventListener('resize', measure)
      document.removeEventListener('pointerdown', dismiss, true)
    }
  }, [])
  const [quote, setQuote] = useState<ChatMessage | undefined>(() => drafts?.get(draftKey)?.quote)
  const [draft, type] = useState(() => drafts?.get(draftKey)?.text || '')
  const [picker, pick] = useState(false)
  const [source, attribute] = useState<ReplyRef | undefined>(() => drafts?.get(draftKey)?.source)
  const [media, choose] = useState<File | undefined>(() => drafts?.get(draftKey)?.media)
  const [serial, next] = useState(() => drafts?.get(draftKey)?.serial || key())
  const [more, older] = useState(false)
  const [scroll, follow] = useState(true)
  const [past, history] = useState<DisplayMessage[]>([])
  const { busy, run, submit } = useTask()
  const { value, error, refetch } = useSync(
    useCallback(async () => {
      let page: ChatPage
      for (;;) {
        const after = saved.current.at(-1)?.seq || 0
        page = await api.request<ChatPage>(base + 'messages', { thread: id, after })
        if (!after) older(page.more)
        const last = saved.current.at(-1)?.seq || 0
        const incoming = chatRows(page).filter((m) => m.seq > last)
        if (incoming.length) saved.current = saved.current.concat(incoming)
        if (!after || !page.more || !incoming.length) break
      }
      return { ...page, messages: saved.current }
    }, [id, base, api]),
    2600,
    true,
    !!exit,
  )
  const length = value?.messages.length
  const matched = outbox && value?.messages.some((m) => m.ownKey === outbox.key || m.seq === outbox.seq)
  useEffect(() => {
    if (!matched || !outbox) return
    if (serial === outbox.key) {
      drafts?.delete(draftKey)
      type('')
      attribute(undefined)
      setQuote(undefined)
      choose(undefined)
      next(key())
    }
    setOutbox(null)
  }, [matched, outbox, serial, drafts, draftKey])
  const below = scroll
    ? 0
    : value?.messages.slice(pinned).filter((m) => (exit ? m.actor !== api.staff?.id : m.staff)).length
  const changed = !!(
    exit &&
    value &&
    (!value.thread.mine || value.thread.closed || value.thread.round !== round)
  )
  const ready = !!value && !error && !changed
  useEffect(() => {
    if (changed) exit?.(true)
  }, [changed, exit])
  useEffect(() => {
    if (!ready) return
    let alive = true
    const send = (visible: boolean) => {
      if (base === '/v1/admin/support/' && !api.staff) return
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
    if (!e || !scroll) return
    const latest = () => { e.scrollTop = e.scrollHeight }
    latest()
    const frame = requestAnimationFrame(latest)
    const observer = new ResizeObserver(latest)
    observer.observe(e)
    e.addEventListener('load', latest, true)
    return () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
      e.removeEventListener('load', latest, true)
    }
  }, [length, scroll, emoji, outbox, covered])
  useEffect(() => {
    if (!ready || !value || !scroll || document.hidden || !document.hasFocus()) return
    const last = value.messages.at(-1)?.seq || 0
    if (!value.thread.unread || last <= seen.current) return
    seen.current = last
    api.request(base + 'read', { thread: id, seq: last }).catch(() => {
      seen.current = 0
    })
  }, [ready, value, scroll, id, base, api])
  function selectQuote(message?: ChatMessage) {
    if (busy) return
    if (outbox?.failed) setOutbox(null)
    const serial = key()
    const selected = message && {
      seq: message.seq, round: message.round, source: message.source, name: message.name,
      staff: message.staff, at: message.at, text: Array.from(message.text).slice(0,160).join(''),
    }
    setQuote(selected)
    next(serial)
    if (draft || media || selected) drafts?.set(draftKey, { text: draft, serial, source, media, quote: selected })
    else drafts?.delete(draftKey)
    showEmoji(false)
    editor.current?.focus()
  }
  function reveal(seq: number) {
    run(async () => {
      let before = (past[0] || saved.current[0])?.seq
      let available = more
      while (available && before && before > seq && log.current) {
        const page = await api.request<ChatPage>(base + 'messages', {thread: id, before})
        const rows = chatRows(page)
        if (!rows.length || rows[0].seq >= before) break
        before = rows[0].seq
        available = page.more
        history(current => rows.concat(current))
        older(available)
      }
      // The feed scroll handler tracks whether we actually left the bottom.
      requestAnimationFrame(() => {
        const row = log.current?.querySelector<HTMLElement>('[data-message="' + seq + '"]')
        if (!row) return notify('原消息暂不可用', true)
        const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches
        row.scrollIntoView({ block: 'center', behavior: reduce ? 'instant' : 'smooth' })
        row.animate([{ backgroundColor: 'rgba(75,144,255,.25)' }, { backgroundColor: 'transparent' }], 1700)
      })
    })
  }
  function write(x: string, reply?: ReplyRef) {
    if (outbox?.failed) setOutbox(null)
    const source = reply && { id: reply.id, revision: reply.revision }
    attribute(source)
    const serial = key()
    if (x || media || quote) drafts?.set(draftKey, { text: x, serial, source, media, quote })
    else drafts?.delete(draftKey)
    type(x)
    next(serial)
  }
  function attach(x?: File) {
    if (outbox?.failed) setOutbox(null)
    choose(x)
    const serial = key()
    if (draft || x || quote) drafts?.set(draftKey, { text: draft, serial, source, media: x, quote })
    else drafts?.delete(draftKey)
    next(serial)
  }
  if (!value || changed || (exit && error))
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
  const panel = exit && (
    <aside className="deskContextPane">
      <DeskContext
        key={id}
        thread={id}
        knowledge={knowledge}
        opened={() => setKnowledge(false)}
        canViewHistory={capabilities.includes('profile')}
        draft={draft}
        onDraft={write}
      />
    </aside>
  )
  return (
    <>
      <div className={exit && collapsed && pane.wide ? 'talk compactDesk' : 'talk'}>
        {error && <Issue error={error} retry={refetch} />}
        {vpn && exit && (
          <Modal drawer title="VPN 排查" close={() => setVPN(false)}>
            <div className="stack">
              <p>诊断和刷新线路需要客户分别授权。授权仅在有效期内可用。</p>
              {(['diagnose', 'refresh'] as const).map((k) => {
                const valid =
                  (k === 'diagnose' ? value.thread.diagnose_until : value.thread.refresh_until) > now()
                const name = k === 'diagnose' ? '查看诊断' : '刷新线路'
                return (
                  <div key={k}>
                    <strong>
                      {name} · {valid ? '已授权' : '未授权'}
                    </strong>
                    {!valid && (
                      <button
                        type="button"
                        onClick={() => {
                          const text =
                            (draft ? draft + '\n' : '') +
                            '为排查问题，请在会话中授权客服' +
                            name +
                            '。授权 5 分钟，可随时撤销。'
                          if (text.length > 2000 || new TextEncoder().encode(text).length > 6000)
                            return notify('请先精简草稿', true)
                          write(text)
                          setVPN(false)
                        }}
                      >
                        填入{name}授权请求
                      </button>
                    )}
                  </div>
                )
              })}
              <button type="button" onClick={() => setVPN(false)}>
                返回会话
              </button>
            </div>
          </Modal>
        )}
        <section className="deskAssist">
          <Assist
            tools={
              exit && (
                <>
                  {pane.wide ? (
                    <button type="button" onClick={() => collapse(!collapsed)}>
                      {collapsed ? '展开资料' : '收起资料'}
                    </button>
                  ) : (
                    <button type="button" onClick={() => pane.show(true)}>
                      客户资料
                    </button>
                  )}
                </>
              )
            }
            capabilities={capabilities}
            current={draft}
            t={value.thread}
            base={base}
            changed={refetch}
            onDraft={write}
            exit={exit}
          />
          {exit &&
            capabilities.includes('diagnose') &&
            value.thread.member &&
            value.thread.diagnose_until <= now() && (
              <>
                <small>会员同意后可查看诊断摘要。</small>
                <button
                  type="button"
                  onClick={() => {
                    const request = '为排查问题，请在会话中授权客服诊断。授权 5 分钟，可随时撤销。'
                    const next = draft.trim() ? draft + '\n' + request : request
                    if (next.length > 2000 || new TextEncoder().encode(next).length > 6000)
                      notify('草稿过长，请先精简内容')
                    else write(next)
                  }}
                >
                  填入授权请求
                </button>
              </>
            )}
        </section>
        <div className="deskChat">
          {picker && (
            <Snippets thread={id} round={value.thread.round} insert={write} close={() => pick(false)} />
          )}
          <div
            ref={log}
            className="feed"
            role="log"
            aria-label="聊天消息"
            onScroll={(e) => {
              const v = e.currentTarget
              const bottom = v.scrollHeight - v.clientHeight - v.scrollTop < 30
              if (scroll && !bottom) setPinned(value.messages.length)
              follow(bottom)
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
                    history((current) => chatRows(result).concat(current))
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
            {[...past, ...value.messages].map((m, index, list) => {
              const previous = list[index - 1]
              const date = new Date(m.at * 1000)
              const day =
                !previous || date.toDateString() !== new Date(previous.at * 1000).toDateString()
              const grouped =
                !day &&
                previous.source === m.source &&
                previous.actor === m.actor &&
                previous.portrait === m.portrait &&
                previous.staff === m.staff &&
                previous.name === m.name &&
                m.at - previous.at < 300 &&
                m.source !== 'system'
              const source = m.source || (m.staff ? 'human' : 'user')
              const own = exit
                ? source === 'human' && !!m.actor && m.actor === api.staff?.id
                : source === 'user'
              const sender = own
                ? '我'
                : source === 'system'
                  ? '系统'
                  : source === 'ai'
                    ? 'AI 助手'
                    : m.name
              const read = own && m.seq <= value.thread.peer_seen
              const receipt = read ? '已读' : '已发送'
              return (
                <div className="chatEntry" key={m.seq} data-message={m.seq}>
                  {day && (
                    <div role="separator" className="chatDay">
                      {date.toLocaleDateString('zh-CN', {
                        year: 'numeric',
                        month: 'long',
                        day: 'numeric',
                      })}
                    </div>
                  )}
                  <article className={own ? 'sent' : ''} data-source={source} data-grouped={grouped}>
                    {(!own || source === 'human') && !grouped && source !== 'system' && (
                      <small>
                        {source === 'human' &&
                          (m.portrait ? (
                            <img
                              alt="客服头像"
                              width="28"
                              height="28"
                              className="chatPortrait"
                              src={'data:image/jpeg;base64,' + m.portrait}
                            />
                          ) : (
                            <CircleUserRound aria-label="客服头像" />
                          ))}
                        {source === 'ai' && <Sparkles aria-label="AI 助手头像" />}
                        {exit && source === 'user' && value.thread.avatar && (
                          <img
                            className="deskPortrait"
                            width="26"
                            height="26"
                            src={'data:image/jpeg;base64,' + value.thread.avatar}
                            alt=""
                          />
                        )}
                        {sender}
                      </small>
                    )}
                    <div className="chatLine">
                      <div className="bubble">
                        {m.quote && <QuoteStrip message={m.quote} open={() => reveal(m.quote!.seq)} />}
                        {m.text && (
                          <div className="chatBody">
                            {source === 'human' ? <MessageText text={m.text} /> : m.text}
                          </div>
                        )}
                        {m.file && <Picture file={m.file} base={base} />}
                        <time dateTime={date.toISOString()} title={timestamp(m.at)}>
                          {date.toLocaleTimeString('zh-CN', {
                            hour: '2-digit',
                            minute: '2-digit',
                            hour12: false,
                          })}
                          {own && (
                            <span role="img" aria-label={receipt} title={receipt}>
                              {read ? <CheckCheck size={16} /> : <Check size={16} />}
                            </span>
                          )}
                        </time>
                      </div>
                      {!value.thread.closed && m.round === value.thread.round && source !== 'system' && (
                        <button
                          type="button"
                          className="chatQuote"
                          aria-label="引用"
                          title="引用"
                          disabled={busy}
                          onClick={() => selectQuote(m)}
                        >
                          <Reply size={16} />
                        </button>
                      )}
                    </div>
                  </article>
                </div>
              )
            })}
            {outbox && !matched && (
              <article className="sent" data-source="pending">
                <div className="chatLine">
                  <div className="bubble">
                    {outbox.quote && <QuoteStrip message={outbox.quote} open={() => reveal(outbox.quote!.seq)} />}
                    <div className="chatBody">{outbox.text}</div>
                    {outbox.failed ? (
                      <button
                        type="button"
                        aria-label="重试发送"
                        className="failedSend"
                        disabled={busy}
                        onClick={() => editor.current?.form?.requestSubmit()}
                      >
                        <CircleAlert size={16} /> 重试发送
                      </button>
                    ) : outbox.seq ? (
                      <Check size={16} aria-label="已发送" />
                    ) : (
                      <Clock size={16} aria-label="发送中" />
                    )}
                  </div>
                </div>
              </article>
            )}
          </div>
          {!scroll && (
            <button type="button" onClick={() => follow(true)}>
              {below ? '↓ ' + below + ' 条新消息' : '查看最新消息'}
            </button>
          )}
          {exit && (
            <div className="deskComposerTools">
              <button type="button" aria-label="插入回复" onClick={() => pick(true)}>
                快捷回复 <kbd>/</kbd>
              </button>
              <button
                type="button"
                onClick={() => {
                  if (pane.wide) collapse(false)
                  else pane.show(true)
                  setKnowledge(true)
                }}
              >
                检索知识
              </button>
              {capabilities.includes('diagnose') && value.thread.member && (
                <button type="button" onClick={() => setVPN(true)}>
                  VPN 排查
                </button>
              )}
            </div>
          )}
          <form
            className="compose"
            onSubmit={submit(async () => {
              const image = media ? await encode(media) : undefined
              if (exit && internalLink(draft)) {
                const warnings = await api.request<string[]>('/v1/admin/support/check-links', {
                  body: draft,
                })
                if (warnings.length) {
                  notify(warnings.join('；'), true)
                  return
                }
              }
              if (quote && (value.thread.closed || quote.round !== value.thread.round))
                return notify('会话已变化，请取消引用后重新发送', true)
              const local = { key: serial, quote, text: draft.trim() || media?.name || '附件', failed: false }
              setOutbox(local)
              follow(true)
              try {
                const ack = await api.request<ChatMessage>(base + 'send', {
                  thread: id,
                  text: draft.trim(),
                  key: serial,
                  round: quote?.round ?? (exit ? round : undefined),
                  reply_to: quote?.seq,
                  image,
                  text_file: media?.type === 'text/plain' || undefined,
                  reply: source?.id,
                  reply_revision: source?.revision,
                })
                setOutbox((cur) => (cur?.key === serial && ack.seq ? { ...local, seq: ack.seq } : null))
              } catch (e) {
                setOutbox((cur) => (cur?.key === serial ? { ...local, failed: true } : cur))
                refetch()
                throw e
              }
              if (!drafts || drafts.get(draftKey)?.serial === serial) {
                drafts?.delete(draftKey)
                type('')
                attribute(undefined)
                setQuote(undefined)
                choose(undefined)
                next(key())
              }
              follow(true)
              refetch()
            })}
          >
            {!exit && !draft && !media && !busy && ['ai', 'new'].includes(value.thread.state) && (
              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                {['套餐信息', '剩余流量', '订单状态', '我的设备', '可用节点'].map((q) => (
                  <button type="button" key={q} className="ghost" onClick={() => write(q)}>
                    {q}
                  </button>
                ))}
              </div>
            )}
            {quote && <div className="replyPreview">
              <Reply size={18} />
              <QuoteStrip message={quote} open={() => reveal(quote.seq)} />
              <button type="button" className="ghost" aria-label="取消引用" disabled={busy} onClick={() => selectQuote()}><X size={16} /></button>
            </div>}
            <div className="messageEditor">
              <textarea
                aria-label="消息"
                ref={editor}
                onFocus={() => showEmoji(false)}
                rows={1}
                placeholder={exit ? '输入消息，按 / 插入快捷回复' : '输入消息…'}
                onKeyDown={(e) => {
                  if (quote && e.key === 'Escape' && !e.nativeEvent.isComposing) {
                    e.preventDefault()
                    e.stopPropagation()
                    selectQuote()
                  }
                  if (exit && !draft && e.key === '/' && !e.nativeEvent.isComposing) {
                    e.preventDefault()
                    pick(true)
                  }
                }}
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
                    移除附件
                  </button>
                ) : (
                  <label className="uploader">
                    <ImagePlus />
                    <span>添加图片或文本</span>
                    <input
                      aria-label="添加图片"
                      type="file"
                      accept="image/jpeg,image/png,text/plain"
                      disabled={busy}
                      onChange={(e) => attach(e.target.files?.[0])}
                    />
                  </label>
                )}
                <button
                  type="button"
                  className="chatEmoji"
                  aria-label={emoji ? '键盘' : '表情'}
                  aria-expanded={emoji}
                  disabled={busy}
                  onPointerDown={(e) => e.preventDefault()}
                  onClick={() => {
                    if (emoji) {
                      showEmoji(false)
                      editor.current?.focus()
                    } else {
                      editor.current?.blur()
                      showEmoji(true)
                    }
                  }}
                >
                  {emoji ? <Keyboard /> : <Smile />}
                </button>
                <button className="primary" disabled={busy || (!draft.trim() && !media)}>
                  <Send />
                  发送
                </button>
              </footer>
            </div>
            {emoji && (
              <div
                role="group"
                aria-label="选择表情"
                className="chatPanel"
                style={{ height: Math.max(0, keyboardHeight.current - covered - 8) }}
              >
                {'😀 😃 😄 😁 😆 😅 😂 🤣 😊 🙂 🙃 😉 😍 🥰 😘 😎 🤔 🧐 😮 😯 😱 😢 😭 😓 😬 🥹 😔 😤 😡 🤯 😴 🫡 👍 👎 👌 🙌 👏 🤝 🙏 💪 👋 🤗 🤞 🫶 ❤️ 💙 💚 💛 🎉 🎊 ✨ 🔥 💡 ✅ ❌ ⚠️ ❓ 💬 📱 💻 🌐 🔗 🐱 🚀'
                  .split(' ')
                  .map((symbol) => (
                    <button
                      type="button"
                      disabled={busy}
                      key={symbol}
                      onClick={() => {
                        const input = editor.current
                        if (!input) return
                        const start = input.selectionStart
                        const updated = draft.slice(0, start) + symbol + draft.slice(input.selectionEnd)
                        if (updated.length > 2000) return
                        write(updated)
                        requestAnimationFrame(() =>
                          input.setSelectionRange(start + symbol.length, start + symbol.length),
                        )
                      }}
                    >
                      {symbol}
                    </button>
                  ))}
              </div>
            )}
            <small>
              {media && media.size > 524288
                ? '附件太大，请重新选择。'
                : 'PNG、JPEG 或 TXT，最大 512 KB，请先移除密码和密钥'}
            </small>
          </form>
        </div>
      </div>
      {exit &&
        (pane.wide
          ? !collapsed && panel
          : pane.open && (
              <Modal drawer title="客户资料" close={() => pane.show(false)}>
                {panel}
              </Modal>
            ))}
    </>
  )
}
