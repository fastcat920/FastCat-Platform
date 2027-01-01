import { webText, webLocale } from './web-language'
import { CaseEditor, priorities, progressLabels } from './desk-case'
import { streamFor } from './chat-events'
import {
  chatRows,
  grouped as sameSender,
  lostConversation,
  memberHistory,
  type DisplayMessage,
} from './member-history'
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
import { AssistanceButton } from './remote-assistance'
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
  Paperclip,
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
    useCallback(() => memberHistory(api).status(), [api]),
    15000,
    true,
    false,
  )
  return value?.unread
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
        {webText('访客咨询', 'Guest chat')}
      </button>
      {open &&
        createPortal(
          <div onSubmit={(e) => e.stopPropagation()}>
            <Modal title={webText('访客咨询', 'Guest chat')} close={() => toggle(false)}>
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
        {webText('重试', 'Retry')}
      </button>
    </header>
  )
}
export function Help({ guest = false }: { guest?: boolean }) {
  const { api } = useApp()
  const member = memberHistory(api)
  return <Conversation key={member.viewID} id="" member={member} guest={guest} />
}
type ReplyRef = Pick<Article, 'id' | 'revision'>
type DraftBook = Map<
  string,
  { text: string; serial: string; source?: ReplyRef; media?: File; quote?: ChatMessage }
>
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
              <Empty>
                {q || applied ? (
                  '当前筛选下没有匹配的会话。'
                ) : state === 'closed' ? (
                  scope === 'mine' ? (
                    '你暂无已结束的会话'
                  ) : (
                    '暂无已结束的会话'
                  )
                ) : scope === 'mine' && queue.counts.waiting > 0 ? (
                  <div className="stack">
                    <span>你暂无负责的会话，另有 {queue.counts.waiting} 人等待接待</span>
                    <button
                      type="button"
                      onClick={() => {
                        filter('waiting')
                        page(0)
                      }}
                    >
                      查看待接待
                    </button>
                  </div>
                ) : scope === 'mine' ? (
                  '你暂无负责的会话'
                ) : scope === 'waiting' ? (
                  '当前无人等待接待'
                ) : scope === 'ai' ? (
                  'AI 暂无正在接待的会话'
                ) : state === 'open' ? (
                  '当前没有进行中的会话'
                ) : (
                  '暂无会话'
                )}
              </Empty>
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
  const images = base === '/v1/support/' ? memberHistory(api).images : undefined
  const [data, view] = useState(() => images?.get(file) ?? '')
  const { busy, run } = useTask()
  if (data.startsWith('txt:'))
    return (
      <pre style={{ whiteSpace: 'pre-wrap', overflow: 'auto', maxHeight: 300 }}>{data.slice(4)}</pre>
    )
  if (data)
    return <img loading="lazy" className="photo" alt={webText('会话图片', 'Chat image')} src={data} />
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
          const src = 'data:' + v.type + ';base64,' + v.image
          if (images && src.length <= 768 * 1024) {
            if (images.size >= 12) images.delete(images.keys().next().value!)
            images.set(file, src)
          }
          view(src)
        })
      }
    >
      {webText('查看图片或文本', 'View image or text')}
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
            await api.request('/v1/support/send', {
              thread: id,
              text: webText('转人工', 'Talk to a person'),
              key: humanKey,
              round,
            })
            requested(true)
          } catch (error) {
            if (!(error instanceof Fault && error.code === 'conflict')) throw error
          } finally {
            changed()
          }
        })
      }
    >
      {humanRequested
        ? webText('已申请人工接待', 'Human support requested')
        : webText('转人工', 'Talk to a person')}
    </button>
  )
}
function Assist({
  tools,
  prompt,
  capabilities,
  current,
  t,
  base,
  changed,
  exit,
  onDraft,
}: {
  tools?: ReactNode
  prompt?: ChatPage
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
  const [confirm, ask] = useState<false | 'diagnose' | 'refresh'>(false)
  const lastPrompt = useRef(0)
  const timer = useRef<number | undefined>(undefined)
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
  // A read receipt can clear the server hint before the timer expires.
  useEffect(() => {
    ask(false)
    return () => window.clearTimeout(timer.current)
  }, [t.id, t.round, t.owner_id, t.assigned, t.closed, t.member, canRead, canRefresh])
  useEffect(() => {
    const scope = prompt?.assistance
    const seq = prompt?.assistance_seq ?? 0
    if (exit || !t.assigned || !t.member || t.closed || seq <= lastPrompt.current ||
      (scope !== 'diagnose' && scope !== 'refresh') ||
      (scope === 'diagnose' ? canRead : canRefresh) ||
      !prompt?.messages.some(m => m.seq === seq)) return
    lastPrompt.current = seq
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => {
      if (!document.hidden) ask(scope)
    }, 3000)
  }, [prompt, exit, t, canRead, canRefresh])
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
        <MemberHeading thread={t} />
        {!!t.assist_revision && t.member && !t.closed && <AssistanceButton key={t.id + t.round} t={t} member revision={t.assist_revision} />}
        {(t.state === 'ai' || t.state === 'new') && (
          <RequestHuman key={t.round} id={t.id} round={t.round} changed={changed} />
        )}
        {!t.member && <small>本页登录后将关联访客记录。请勿发送密码或验证码。</small>}
        {t.assigned && t.member && !t.closed && (canRead || canRefresh) && (
          <div className="actions">
            {canRead && (
              <button type="button" disabled={busy} onClick={() => consent('diagnose', 0)}>
                <ShieldCheck />撤销诊断授权
              </button>
            )}
            {canRefresh && (
              <button type="button" disabled={busy} onClick={() => consent('refresh', 0)}>
                撤销线路刷新授权
              </button>
            )}
          </div>
        )}
        {confirm && t.assigned && t.member && !t.closed && (
          <Modal title={confirm === 'diagnose' ? '授权客服诊断' : '授权刷新线路'} locked={busy} close={() => ask(false)}>
            <p>
              允许 {t.owner} {confirm === 'diagnose'
                ? '查看套餐、流量及重置时间、设备数和节点可用情况。有订单权限的坐席还可查看最近订单状态。'
                : '刷新一次设备线路列表，不会切换当前连接。'}
              授权有效期 5 分钟，可随时撤销。
            </p>
            <button type="button" disabled={busy} className="primary full" onClick={() => consent(confirm, 300)}>
              {confirm === 'diagnose' ? '允许查看 5 分钟' : '仅允许一次'}
            </button>
            <button type="button" disabled={busy} onClick={() => ask(false)}>暂不允许</button>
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
          {t.mine && t.member && !t.closed && diagnose && <AssistanceButton key={t.id + t.round} t={t} />}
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
  return (
    <button
      type="button"
      className="quoteStrip"
      title={webText('查看原消息', 'Show original message')}
      onClick={open}
    >
      <strong>{message.source === 'ai' ? webText('AI 助手', 'AI assistant') : message.name}</strong>
      <span>{message.text.replace(/\s+/g, ' ').trim() || webText('附件', 'Attachment')}</span>
    </button>
  )
}
function MemberHeading({ thread: t }: { thread: Thread }) {
  return (
    <div className="memberChatHeading">
      {t.assigned && !t.closed && t.owner_avatar ? (
        <img
          className="chatPortrait"
          alt={webText('客服头像', 'Support avatar')}
          width="32"
          height="32"
          src={'data:image/jpeg;base64,' + t.owner_avatar}
        />
      ) : t.state === 'ai' && !t.closed ? (
        <Sparkles aria-hidden />
      ) : (
        <Headset aria-hidden />
      )}
      <span>
        {!t.id
          ? webText('在线客服', 'Support')
          : t.closed
            ? webText(
                '会话已结束，发送新消息可重新咨询',
                'This chat ended. Send a message to start a new one.',
              )
            : t.state === 'ai'
              ? webText('AI 接待中', 'AI active')
              : t.assigned
                ? t.owner || webText('客服', 'Support')
                : t.latest
                  ? webText('等待客服接待', 'Waiting for an agent')
                  : webText('发送消息后，客服会在这里回复。', 'Send a message to get a reply here.')}
      </span>
    </div>
  )
}
function Conversation({
  id: target,
  member,
  guest = false,
  round = 0,
  exit,
  drafts,
  capabilities = [],
}: {
  id: string
  member?: ReturnType<typeof memberHistory>
  guest?: boolean
  round?: number
  capabilities?: string[]
  drafts?: DraftBook
  exit?: (ended?: boolean) => void
}) {
  const { api, notify } = useApp()
  const [initial] = useState(() => member?.preview())
  const draftKey = draftID({ id: target, round, mine: true })
  const [startDraft] = useState(() => member?.draft)
  const [slow, delayed] = useState(false)
  useEffect(() => {
    if (!member) return
    member.active++
    return () => {
      member.active--
    }
  }, [member])
  const [denied, deny] = useState(false)
  const access = useRef(0)
  useEffect(
    () => () => {
      access.current++
    },
    [],
  )
  const firstRound = useRef(initial?.thread.round)
  const firstThread = useRef(initial?.thread.id)
  const draftEdited = useRef(false)
  const pane = useDeskPane()
  const [collapsed, collapse] = useState(false)
  const [knowledge, setKnowledge] = useState(false)
  const [vpn, setVPN] = useState(false)
  const base = exit ? '/v1/admin/support/' : '/v1/support/'
  const log = useRef<HTMLDivElement>(null)
  const seen = useRef(0)
  const saved = useRef<DisplayMessage[]>(initial?.messages ?? [])
  const hasEarlier = useRef(initial?.more ?? false)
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
  const [quote, setQuote] = useState<ChatMessage | undefined>(
    () => startDraft?.quote ?? drafts?.get(draftKey)?.quote,
  )
  const [draft, type] = useState(() => startDraft?.text ?? drafts?.get(draftKey)?.text ?? '')
  const [picker, pick] = useState(false)
  const [source, attribute] = useState<ReplyRef | undefined>(() => drafts?.get(draftKey)?.source)
  const [media, choose] = useState<File | undefined>(() => drafts?.get(draftKey)?.media)
  const [serial, next] = useState(() => startDraft?.serial ?? drafts?.get(draftKey)?.serial ?? key())
  const [more, older] = useState(hasEarlier.current)
  const [scroll, follow] = useState(true)
  const [past, history] = useState<DisplayMessage[]>([])
  const { busy, run, submit } = useTask()
  const {
    value: live,
    error,
    refetch,
  } = useSync(
    useCallback(async () => {
      const attempt = ++access.current
      try {
        const id = member ? await member.open(guest) : target
        let page: ChatPage
        for (;;) {
          const after = saved.current.at(-1)?.seq || 0
          page = await api.request<ChatPage>(base + 'messages', { thread: id, after })
          if (attempt !== access.current || (member && !member.valid) || page.thread.id !== id)
            throw new Fault('failed')
          const incoming = chatRows(page).filter((m) => m.seq > after)
          if (!after) {
            hasEarlier.current = page.more || (!!member && incoming.length > 50)
            older(hasEarlier.current)
            member?.update(page.thread, incoming, page.more)
            saved.current = member ? incoming.slice(-50) : incoming
          } else if (incoming.length) saved.current = saved.current.concat(incoming)
          if (!after || !page.more || !incoming.length) break
        }
        if (member) {
          if (
            firstThread.current &&
            (firstThread.current !== id || firstRound.current !== page.thread.round)
          ) {
            setQuote(undefined)
            choose(undefined)
            if (!draftEdited.current) type('')
            next(key())
          }
          firstRound.current = page.thread.round
          firstThread.current = id
          member.update(page.thread, saved.current, hasEarlier.current)
        }
        deny(false)
        return { ...page, messages: saved.current }
      } catch (e) {
        if (attempt === access.current && member && lostConversation(e)) {
          member.reset()
          saved.current = []
          history([])
          older(false)
          type('')
          choose(undefined)
          setQuote(undefined)
          setOutbox(null)
          deny(true)
        }
        throw e
      }
    }, [target, base, api, guest, member]),
    2600,
    true,
    !!exit,
  )
  const value = denied || (member && !member.valid) ? undefined : (live ?? initial)
  const id = value?.thread.id || target
  useEffect(() => {
    if (live || !member || error) return
    const timer = window.setTimeout(() => delayed(true), 1000)
    return () => window.clearTimeout(timer)
  }, [member, error, live])
  useLayoutEffect(() => {
    if (!member || !member.valid || denied) return
    member.draft = draft || quote ? { text: draft, quote, serial } : undefined
  }, [member, draft, quote, serial, denied])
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
  const ready = !!live && !!value && !error && !changed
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
    const latest = () => {
      e.scrollTop = e.scrollHeight
    }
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
      seq: message.seq,
      round: message.round,
      source: message.source,
      name: message.name,
      staff: message.staff,
      at: message.at,
      text: Array.from(message.text).slice(0, 160).join(''),
    }
    setQuote(selected)
    next(serial)
    if (draft || media || selected)
      drafts?.set(draftKey, { text: draft, serial, source, media, quote: selected })
    else drafts?.delete(draftKey)
    showEmoji(false)
    editor.current?.focus()
  }
  async function earlier(before: number) {
    const memo = member?.before(before)
    if (memo) return memo
    const page = await api.request<ChatPage>(base + 'messages', { thread: id, before })
    const rows = chatRows(page)
    member?.prepend(before, rows, page.more)
    return { rows, more: page.more }
  }
  function reveal(seq: number) {
    run(async () => {
      let before = (past[0] || saved.current[0])?.seq
      let available = more
      while (available && before && before > seq && log.current) {
        const page = await earlier(before)
        const rows = page.rows
        if (!rows.length || rows[0].seq >= before) break
        before = rows[0].seq
        available = page.more
        history((current) => rows.concat(current))
        older(available)
      }
      // The feed scroll handler tracks whether we actually left the bottom.
      requestAnimationFrame(() => {
        const row = log.current?.querySelector<HTMLElement>('[data-message="' + seq + '"]')
        if (!row) return notify(webText('原消息暂不可用', 'Original message unavailable'), true)
        const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches
        row.scrollIntoView({ block: 'center', behavior: reduce ? 'instant' : 'smooth' })
        row.animate(
          [{ backgroundColor: 'rgba(75,144,255,.25)' }, { backgroundColor: 'transparent' }],
          1700,
        )
      })
    })
  }
  function write(x: string, reply?: ReplyRef) {
    draftEdited.current = true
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
            {webText('返回队列', 'Back to queue')}
          </button>
        )}
        <Issue error={error} retry={refetch} />
      </div>
    ) : (
      <Empty>{webText('正在同步消息…', 'Syncing messages…')}</Empty>
    )
  const panel = exit && (
    <aside className="deskContextPane">
      {value.thread.mine && value.thread.member && !value.thread.closed && capabilities.includes('diagnose') &&
        <AssistanceButton key={id + value.thread.round} t={value.thread} />}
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
        {!live && !error && slow && (
          <small role="status">{webText('正在同步消息…', 'Syncing messages…')}</small>
        )}
        {vpn && exit && (
          <Modal drawer title={webText('VPN 排查', 'VPN diagnostics')} close={() => setVPN(false)}>
            <div className="stack">
              <p>
                {webText(
                  '诊断和刷新线路需要客户分别授权。授权仅在有效期内可用。',
                  'Diagnostics and route refresh each require separate consent before use.',
                )}
              </p>
              {(['diagnose', 'refresh'] as const).map((k) => {
                const valid =
                  (k === 'diagnose' ? value.thread.diagnose_until : value.thread.refresh_until) > now()
                const name =
                  k === 'diagnose'
                    ? webText('查看诊断', 'View diagnostics')
                    : webText('刷新线路', 'Refresh servers')
                return (
                  <div key={k}>
                    <strong>
                      {name} ·{' '}
                      {valid ? webText('已授权', 'Authorized') : webText('未授权', 'Not authorized')}
                    </strong>
                    {!valid && (
                      <button
                        type="button"
                        onClick={() => {
                          const text =
                            (draft ? draft + '\n' : '') +
                            webText(
                              '为排查问题，请在会话中授权客服',
                              'To troubleshoot, please allow support to ',
                            ) +
                            name +
                            webText(
                              '。授权 5 分钟，可随时撤销。',
                              '. Access expires in 5 minutes and can be revoked at any time.',
                            )
                          if (text.length > 2000 || new TextEncoder().encode(text).length > 6000)
                            return notify(webText('请先精简草稿', 'Shorten the draft first.'), true)
                          write(text)
                          setVPN(false)
                        }}
                      >
                        {webText('填入', 'Insert')}
                        {name}
                        {webText('授权请求', 'Request access')}
                      </button>
                    )}
                  </div>
                )
              })}
              <button type="button" onClick={() => setVPN(false)}>
                {webText('返回会话', 'Back to chat')}
              </button>
            </div>
          </Modal>
        )}
        <section className="deskAssist">
          {member && !ready ? (
            <MemberHeading thread={value.thread} />
          ) : (
            <Assist
              tools={
                exit && (
                  <>
                    {pane.wide ? (
                      <button type="button" onClick={() => collapse(!collapsed)}>
                        {collapsed
                          ? webText('展开资料', 'Show profile')
                          : webText('收起资料', 'Hide profile')}
                      </button>
                    ) : (
                      <button type="button" onClick={() => pane.show(true)}>
                        {webText('客户资料', 'Customer details')}
                      </button>
                    )}
                  </>
                )
              }
              capabilities={capabilities}
              current={draft}
              prompt={value}
              t={value.thread}
              base={base}
              changed={refetch}
              onDraft={write}
              exit={exit}
            />
          )}
          {exit &&
            capabilities.includes('diagnose') &&
            value.thread.member &&
            value.thread.diagnose_until <= now() && (
              <>
                <small>
                  {webText(
                    '会员同意后可查看诊断摘要。',
                    'A diagnostic summary is available with the member’s consent.',
                  )}
                </small>
                <button
                  type="button"
                  onClick={() => {
                    const request = webText(
                      '为排查问题，请在会话中授权客服诊断。授权 5 分钟，可随时撤销。',
                      'To help us troubleshoot, please allow diagnostics in this chat. Access lasts five minutes and you can revoke it at any time.',
                    )
                    const next = draft.trim() ? draft + '\n' + request : request
                    if (next.length > 2000 || new TextEncoder().encode(next).length > 6000)
                      notify(webText('草稿过长，请先精简内容', 'Draft too long. Shorten it first.'))
                    else write(next)
                  }}
                >
                  {webText('填入授权请求', 'Insert permission request')}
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
            aria-label={webText('聊天消息', 'Chat messages')}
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
                    if (!before) return
                    const result = await earlier(before)
                    const old = log.current?.scrollHeight || 0
                    history((current) => result.rows.concat(current))
                    older(result.more)
                    requestAnimationFrame(() => {
                      const e = log.current
                      if (e) e.scrollTop += e.scrollHeight - old
                    })
                  })
                }
              >
                {webText('加载更早消息', 'Load earlier messages')}
              </button>
            )}
            {past.length === 0 && length === 0 && (
              <Empty>{webText('请描述遇到的问题', 'How can we help?')}</Empty>
            )}
            {[...past, ...value.messages].map((m, index, list) => {
              const previous = list[index - 1]
              const date = new Date(m.at * 1000)
              const day =
                !previous || date.toDateString() !== new Date(previous.at * 1000).toDateString()
              const grouped = sameSender(previous, m)
              const end = !sameSender(m, list[index + 1])
              const source = m.source || (m.staff ? 'human' : 'user')
              const own = exit
                ? source === 'human' && !!m.actor && m.actor === api.staff?.id
                : source === 'user'
              const sender = own
                ? webText('我', 'Me')
                : source === 'system'
                  ? webText('系统', 'System')
                  : source === 'ai'
                    ? webText('AI 助手', 'AI assistant')
                    : exit && source === 'human'
                      ? m.name
                        ? webText('同事 · ', 'Colleague · ') + m.name
                        : webText('其他坐席', 'Other agent')
                      : m.name
              const read = own && m.seq <= value.thread.peer_seen
              const receipt = read ? webText('已读', 'Read') : webText('已发送', 'Sent')
              return (
                <div className="chatEntry" key={m.seq} data-message={m.seq}>
                  {day && (
                    <div role="separator" className="chatDay">
                      {date.toLocaleDateString(webLocale, {
                        year: 'numeric',
                        month: 'long',
                        day: 'numeric',
                      })}
                    </div>
                  )}
                  <article
                    className={own ? 'sent' : ''}
                    data-source={source}
                    data-grouped={grouped}
                    data-tail={
                      source !== 'system' &&
                      end &&
                      !(own && index === list.length - 1 && outbox && !matched)
                    }
                  >
                    {!own && !grouped && source !== 'system' && (
                      <small>
                        {source === 'human' && <Headset aria-hidden />}
                        {source === 'ai' && (
                          <Sparkles aria-label={webText('AI 助手头像', 'AI assistant avatar')} />
                        )}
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
                          {date.toLocaleTimeString(webLocale, {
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
                          aria-label={webText('引用', 'Quote')}
                          title={webText('引用', 'Quote')}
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
              <article className="sent" data-source="pending" data-tail="true">
                <div className="chatLine">
                  <div className="bubble">
                    {outbox.quote && (
                      <QuoteStrip message={outbox.quote} open={() => reveal(outbox.quote!.seq)} />
                    )}
                    <div className="chatBody">{outbox.text}</div>
                    {outbox.failed ? (
                      <button
                        type="button"
                        aria-label={webText('重试发送', 'Retry send')}
                        className="failedSend"
                        disabled={busy}
                        onClick={() => editor.current?.form?.requestSubmit()}
                      >
                        <CircleAlert size={16} /> {webText('重试发送', 'Retry send')}
                      </button>
                    ) : outbox.seq ? (
                      <Check size={16} aria-label={webText('已发送', 'Sent')} />
                    ) : (
                      <Clock size={16} aria-label={webText('发送中', 'Sending')} />
                    )}
                  </div>
                </div>
              </article>
            )}
          </div>
          {!scroll && (
            <button type="button" onClick={() => follow(true)}>
              {below
                ? '↓ ' + below + webText(' 条新消息', ' new messages')
                : webText('查看最新消息', 'Latest messages')}
            </button>
          )}
          {exit && (
            <div className="deskComposerTools">
              <button
                type="button"
                aria-label={webText('插入回复', 'Insert reply')}
                onClick={() => pick(true)}
              >
                {webText('快捷回复', 'Saved replies')} <kbd>/</kbd>
              </button>
              <button
                type="button"
                onClick={() => {
                  if (pane.wide) collapse(false)
                  else pane.show(true)
                  setKnowledge(true)
                }}
              >
                {webText('检索知识', 'Search knowledge')}
              </button>
              {capabilities.includes('diagnose') && value.thread.member && (
                <button type="button" onClick={() => setVPN(true)}>
                  {webText('VPN 排查', 'VPN diagnostics')}
                </button>
              )}
            </div>
          )}
          <form
            className="compose"
            onSubmit={submit(async () => {
              if (!ready) return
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
                return notify(
                  webText(
                    '会话已变化，请取消引用后重新发送',
                    'The conversation changed. Remove the quote and try again.',
                  ),
                  true,
                )
              const local = {
                key: serial,
                quote,
                text: draft.trim() || media?.name || webText('附件', 'Attachment'),
                failed: false,
              }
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
              if (member?.draft?.serial === serial) member.draft = undefined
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
            {quote && (
              <div className="replyPreview">
                <Reply size={18} />
                <QuoteStrip message={quote} open={() => reveal(quote.seq)} />
                <button
                  type="button"
                  className="ghost"
                  aria-label={webText('取消引用', 'Cancel reply')}
                  disabled={busy}
                  onClick={() => selectQuote()}
                >
                  <X size={16} />
                </button>
              </div>
            )}
            <div className="messageEditor">
              <textarea
                aria-label={webText('消息', 'Messages')}
                ref={editor}
                onFocus={() => showEmoji(false)}
                rows={1}
                placeholder={
                  exit
                    ? webText('输入消息，按 / 插入快捷回复', 'Message or type / for a saved reply')
                    : webText('输入消息…', 'Message…')
                }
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
                    {webText('移除附件', 'Remove attachment')}
                  </button>
                ) : (
                  <>
                    <label className="uploader" title={webText('添加图片', 'Add image')}>
                      <ImagePlus aria-hidden />
                      <span>{webText('添加图片', 'Add image')}</span>
                      <input
                        aria-label={webText('添加图片', 'Add image')}
                        type="file"
                        accept="image/jpeg,image/png"
                        disabled={busy}
                        onChange={(e) => {
                          const file = e.target.files?.[0]
                          if (file && ['image/jpeg', 'image/png'].includes(file.type)) attach(file)
                          else if (file)
                            notify(
                              webText('请选择 JPEG 或 PNG 图片', 'Choose a JPEG or PNG image.'),
                              true,
                            )
                        }}
                      />
                    </label>
                    <label
                      className="uploader"
                      title={webText('添加文件（纯文本）', 'Attach a text file')}
                    >
                      <Paperclip aria-hidden />
                      <span>{webText('添加文件', 'Attach file')}</span>
                      <input
                        aria-label={webText('添加文件', 'Attach file')}
                        type="file"
                        accept="text/plain,.txt"
                        disabled={busy}
                        onChange={(e) => {
                          const file = e.target.files?.[0]
                          if (file?.type === 'text/plain') attach(file)
                          else if (file)
                            notify(webText('请选择纯文本文件', 'Choose a plain text file.'), true)
                        }}
                      />
                    </label>
                  </>
                )}
                <button
                  type="button"
                  className="chatEmoji"
                  aria-label={emoji ? webText('键盘', 'Keyboard') : webText('表情', 'Emoji')}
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
                <button className="primary" disabled={!ready || busy || (!draft.trim() && !media)}>
                  <Send />
                  {webText('发送', 'Send')}
                </button>
              </footer>
            </div>
            {emoji && (
              <div
                role="group"
                aria-label={webText('选择表情', 'Choose emoji')}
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
                ? webText('附件太大，请重新选择。', 'Attachment too large. Choose another.')
                : webText(
                    'PNG、JPEG 或 TXT，最大 512 KB，请先移除密码和密钥',
                    'PNG, JPEG or TXT up to 512 KB. Remove passwords and keys first.',
                  )}
            </small>
          </form>
        </div>
      </div>
      {exit &&
        (pane.wide
          ? !collapsed && panel
          : pane.open && (
              <Modal
                drawer
                title={webText('客户资料', 'Customer details')}
                close={() => pane.show(false)}
              >
                {panel}
              </Modal>
            ))}
    </>
  )
}
