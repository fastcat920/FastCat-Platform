import { webText, localized } from './web-language'
import { useEffect, useState, useRef } from 'react'
import { ArrowRight, Megaphone, Pin, X } from 'lucide-react'
import { at, Empty, Modal, useApp, useLoad } from './ui'
import { RichText } from './site'
import { useMemberCopy } from './use-member-copy'
import './bulletins.css'
type Bulletin = {
  id: string
  number: number
  revision: number
  round: number
  title: string
  title_en?: string
  body_en?: string
  body: string
  locale: string
  pinned: boolean
  level: 'normal' | 'important' | 'urgent' | 'maintenance' | 'marketing'
  starts: number
  ends: number
  dismissed?: boolean
  read: number
  opened: number
}
const name = {
  normal: webText('公告', 'Announcement'),
  important: webText('重要', 'Important'),
  urgent: webText('紧急', 'Urgent'),
  maintenance: webText('维护', 'Maintenance'),
  marketing: webText('活动', 'Offer'),
}
const publicPath = '/v1/public/announcements'
const accountPath = '/v1/account/announcements'
const urlFor = (id: string) => location.origin + location.pathname + '#/site?announcement=' + id
const available = (item: Bulletin) => !item.ends || item.ends * 1000 > Date.now()

export function BulletinDetail({
  id,
  visitor = false,
  sharedLogin = false,
}: {
  id: string
  visitor?: boolean
  sharedLogin?: boolean
}) {
  const { api, reload } = useApp()
  const copy = useMemberCopy()
  const { data, message, loading, refresh } = useLoad<Bulletin[]>(
    /^[a-zA-Z0-9_-]{1,64}$/.test(id) ? (visitor ? publicPath : accountPath) + '/' + id : null,
    15000,
    true,
  )
  const content = useRef<HTMLDivElement>(null)
  const [fallback, showPrimary] = useState<Bulletin>()
  const [empty, hideEmpty] = useState<Bulletin>()
  const article = data?.find((item) => item !== empty && item.id === id && available(item))
  const body =
    article && (article === fallback ? article.body : localized(article.body, article.body_en))
  const publication = article && [id, article.round, article.revision].join('/')
  const sent = useRef('')
  const viewed = useRef('')
  const [failed, markFailed] = useState('')
  const [visible, setVisible] = useState(() => !document.hidden)
  const [, refreshTime] = useState(0)
  useEffect(() => {
    const update = () => setVisible(!document.hidden)
    document.addEventListener('visibilitychange', update)
    return () => document.removeEventListener('visibilitychange', update)
  }, [])
  useEffect(() => {
    if (!article?.ends) return
    const delay = article.ends * 1000 - Date.now()
    if (delay > 2147483647) return
    const timer = window.setTimeout(() => refreshTime(Date.now()), Math.max(0, delay))
    return () => window.clearTimeout(timer)
  }, [article?.ends])
  useEffect(() => {
    if (!article || !publication || !content.current) return
    // Formatting can discard the entire body. Only actual displayed text
    // qualifies for a view or read, including after translation fallback.
    if (!content.current.textContent?.trim()) {
      if (body !== article.body) showPrimary(article)
      else hideEmpty(article)
      return
    }
    if (!visible || document.hidden || !available(article)) return
    const { id, round, revision } = article
    const k = publication
    if (visitor && viewed.current !== k) {
      viewed.current = k
      void api.request(publicPath + '/view', { id, round, revision }).catch(() => {})
    }
    if ((article.opened && article.read) || (visitor && !sharedLogin) || sent.current === k) return
    sent.current = k
    markFailed('')
    void api
      .request(accountPath + '/receipt', { id, round, revision, read: true })
      .then(() => {
        if (sent.current === k) reload()
      })
      .catch(() => {
        if (sent.current !== k) return
        sent.current = ''
        if (!visitor && !article.read) markFailed(k)
      })
  }, [article, body, publication, visitor, sharedLogin, api, reload, visible])
  return (
    <section aria-label={webText('公告详情', 'Announcement')} className="memberPage card articlePage">
      {message}
      {article ? (
        <article className="bulletinDetail">
          <small>
            {name[article.level]} · {at(article.starts)}
          </small>
          <h2>{localized(article.title, article.title_en)}</h2>
          <div ref={content}>
            <RichText body={body ?? ''} />
          </div>
          {!article.read && failed === publication && (
            <button disabled={loading} onClick={refresh}>
              {webText('已读未同步，点击重试', 'Read status did not sync. Retry')}
            </button>
          )}
          {visitor && (
            <button
              onClick={() =>
                void copy(
                  urlFor(id),
                  webText('公告链接已复制', 'Announcement link copied'),
                  webText(
                    '可复制浏览器地址分享公告',
                    'Copy the browser address to share this announcement.',
                  ),
                )
              }
            >
              {webText('复制链接', 'Copy link')}
            </button>
          )}
        </article>
      ) : (
        !message && (
          <Empty>{webText('公告已下架或不可见', 'This announcement is no longer available.')}</Empty>
        )
      )}
    </section>
  )
}
function dismissal(item: Bulletin) {
  return 'fcp.closed.' + item.id + '.' + item.round
}
function Banner({
  items,
  open,
  carousel = false,
  active = true,
  visitor = false,
}: {
  active?: boolean
  carousel?: boolean
  items: Bulletin[]
  open: (id: string) => void
  visitor?: boolean
}) {
  const [closed, dismiss] = useState<string[]>([])
  const [slide, move] = useState(0)
  const [paused, pause] = useState(false)
  const [stop, stopAuto] = useState(false)
  const touch = useRef<{ x: number; y: number } | undefined>(undefined)
  const suppressUntil = useRef(0)
  const candidates = items.filter((x) => {
    if (
      !available(x) ||
      (x.read && !(carousel && x.pinned)) ||
      (x.dismissed && !carousel) ||
      (visitor && !x.pinned && ['normal', 'marketing'].includes(x.level)) ||
      closed.includes(dismissal(x))
    )
      return false
    try {
      return !visitor || !localStorage.getItem(dismissal(x))
    } catch {
      return true
    }
  })
  const { api, notify, reload } = useApp()
  const [prompt, pop] = useState('')
  const count = carousel ? Math.min(candidates.length, 5) : 1
  const position = count ? slide % count : 0
  const selected = candidates[position]
  const candidate = selected ? dismissal(selected) : ''
  useEffect(() => {
    if (prompt && prompt !== candidate) pop('')
  }, [prompt, candidate])
  useEffect(() => {
    if (
      !active ||
      count < 2 ||
      paused ||
      stop ||
      prompt ||
      matchMedia('(prefers-reduced-motion: reduce)').matches
    )
      return
    const timer = window.setInterval(() => {
      if (!document.hidden && !document.querySelector('dialog[open]')) move((i) => (i + 1) % count)
    }, 5500)
    return () => window.clearInterval(timer)
  }, [active, count, paused, stop, prompt, position])
  const claimed = useRef('')
  useEffect(() => {
    if (
      !active ||
      visitor ||
      !selected ||
      selected.dismissed ||
      selected.read ||
      !candidate ||
      claimed.current === candidate
    )
      return
    const { id, revision, round } = selected
    let stopped = false
    let timer: number | undefined
    const claim = async () => {
      if (stopped || claimed.current === candidate) return
      if (
        document.visibilityState !== 'visible' ||
        document.querySelector('dialog[open],[role=dialog]')
      ) {
        timer = window.setTimeout(claim, 2500)
        return
      }
      try {
        const res = await api.request<{ prompt: boolean; retry: number }>(accountPath + '/view', {
          id,
          revision,
          round,
        })
        if (stopped) return
        if (res.retry) {
          timer = window.setTimeout(claim, Math.max(1000, res.retry * 1000 - Date.now()))
          return
        }
        claimed.current = candidate
        if (res.prompt && !document.querySelector('dialog[open],[role=dialog]')) pop(candidate)
      } catch {
        if (!stopped) timer = window.setTimeout(claim, 30000)
      }
    }
    timer = window.setTimeout(claim, 0)
    return () => {
      stopped = true
      window.clearTimeout(timer)
    }
  }, [active, api, candidate, visitor, selected?.revision, selected?.read, selected?.dismissed])
  if (!selected) return null
  return (
    <>
      <div
        role="region"
        className={'bulletinStrip ' + selected.level}
        aria-label={webText('公告提醒', 'Announcement alerts')}
        onMouseEnter={() => pause(true)}
        onMouseLeave={() => pause(false)}
        onFocus={() => pause(true)}
        onBlur={() => pause(false)}
      >
        <button
          key={candidate}
          onTouchStart={(e) => {
            const point = e.touches[0]
            touch.current = { x: point.clientX, y: point.clientY }
            suppressUntil.current = 0
          }}
          onTouchEnd={(e) => {
            const start = touch.current
            touch.current = undefined
            if (!start) return
            const end = e.changedTouches[0],
              dx = end.clientX - start.x,
              dy = end.clientY - start.y
            if (Math.max(Math.abs(dx), Math.abs(dy)) > 10) suppressUntil.current = Date.now() + 400
            if (count > 1 && Math.abs(dx) > 38 && Math.abs(dx) > Math.abs(dy) * 1.4) {
              move((position + count + (dx < 0 ? 1 : -1)) % count)
              stopAuto(true)
            }
          }}
          onClick={(e) => {
            if (Date.now() < suppressUntil.current && e.detail > 0) {
              suppressUntil.current = 0
              return
            }
            open(selected.id)
          }}
        >
          {selected.pinned ? <Pin aria-label={webText('置顶', 'Pinned')} /> : <Megaphone />}
          <strong>{localized(selected.title, selected.title_en)}</strong>
          <span>{webText('查看详情', 'View details')}</span>
          <ArrowRight />
        </button>
        <button
          className="icon"
          aria-label={webText('收起公告', 'Dismiss banner')}
          onClick={() => {
            const k = dismissal(selected)
            if (visitor)
              try {
                localStorage.setItem(k, '1')
              } catch {
                /* storage disabled */
              }
            dismiss((current) => [...current, k])
            if (!visitor) {
              const { id, round, revision } = selected
              void api
                .request(accountPath + '/receipt', { id, round, revision, dismiss: true })
                .then(() => reload())
                .catch(() => {
                  dismiss((current) => current.filter((key) => key !== k))
                  notify(webText('收起失败，请重试', 'Could not dismiss. Try again.'), true)
                })
            }
          }}
        >
          <X />
        </button>
      </div>
      {count > 1 && (
        <div
          className="bulletinPages"
          role="group"
          aria-label={webText('切换公告', 'Change announcement')}
        >
          {candidates.slice(0, count).map((item, i) => (
            <button
              key={item.id}
              aria-label={
                webText('第 ', 'Announcement ') +
                (i + 1) +
                webText(' 条公告，', ', ') +
                localized(item.title, item.title_en)
              }
              aria-pressed={i === position}
              onClick={() => {
                move(i)
                stopAuto(true)
              }}
            />
          ))}
        </div>
      )}
      {active && candidate === prompt && (
        <Modal title={webText('紧急公告', 'Urgent announcement')} close={() => pop('')} drawer>
          <div className="stack">
            <strong>{localized(selected.title, selected.title_en)}</strong>
            <button
              className="primary"
              onClick={() => {
                pop('')
                open(selected.id)
              }}
            >
              {webText('查看公告', 'View announcement')}
            </button>
            <button onClick={() => pop('')}>{webText('稍后查看', 'Maybe later')}</button>
          </div>
        </Modal>
      )}
    </>
  )
}
function BulletinList({
  items,
  open,
  visitor = false,
}: {
  items: Bulletin[]
  open: (id: string) => void
  visitor?: boolean
}) {
  const [limit, more] = useState(12)
  return (
    <div className="bulletinRows">
      {items.slice(0, limit).map((a) => (
        <button key={a.id} onClick={() => open(a.id)}>
          {a.pinned ? <Pin aria-label={webText('置顶', 'Pinned')} /> : <Megaphone />}
          <span className={'bulletinLevel ' + a.level}>{name[a.level]}</span>
          <strong>
            {!visitor && !a.read && (
              <span className="bulletinDot" aria-label={webText('未读', 'Unread')} />
            )}
            {localized(a.title, a.title_en)}
          </strong>
          <small>{at(a.starts)}</small>
          <ArrowRight />
        </button>
      ))}
      {!items.length && <Empty>{webText('暂无公告', 'No announcements')}</Empty>}
      {items.length > limit && (
        <button onClick={() => more(limit + 12)}>{webText('查看更多', 'View more')}</button>
      )}
    </div>
  )
}
export function usePublicBulletins(signedIn: boolean) {
  const { features } = useApp()
  const { data, message } = useLoad<Bulletin[]>(publicPath, 60000, true)
  const items = (data || []).filter(available)
  const sharedLogin = signedIn && (!features.entry?.member || features.entry.member === location.origin)
  const id = new URLSearchParams(location.hash.split('?')[1]).get('announcement')
  const open = (key: string) => {
    location.hash = '#/site?announcement=' + encodeURIComponent(key)
    history.replaceState({ publicAnnouncement: true }, '')
  }
  return {
    detail: id && <BulletinDetail visitor sharedLogin={sharedLogin} key={id} id={id} />,
    banner: <Banner items={items} open={open} visitor />,
    archive: (
      <section className="site-section" id="website-announcements" tabIndex={-1}>
        <h2>{webText('公告', 'Announcement')}</h2>
        {message}
        <BulletinList items={items} open={open} visitor />
      </section>
    ),
  }
}
export function MemberBulletins({
  open,
  list = false,
  store = false,
  active = true,
}: {
  open: (id: string) => void
  list?: boolean
  store?: boolean
  active?: boolean
}) {
  const { data, message } = useLoad<Bulletin[]>(list && !active ? null : accountPath, 15000, true)
  const items = (data || []).filter(available)
  return (
    <>
      {list ? (
        <section className="card">
          <h2>{webText('公告', 'Announcement')}</h2>
          {message}
          <BulletinList items={items} open={open} />
        </section>
      ) : (
        <Banner
          active={active}
          carousel={!store}
          items={
            store
              ? items.filter((a) => a.level === 'marketing')
              : items
                  .filter((a) => a.level !== 'marketing' && (a.pinned || !a.read))
                  .sort(
                    (a, b) =>
                      Number(b.level === 'urgent' && !b.read && !b.dismissed) -
                        Number(a.level === 'urgent' && !a.read && !a.dismissed) ||
                      Number(b.pinned) - Number(a.pinned) ||
                      Number(!b.read) - Number(!a.read) ||
                      b.starts - a.starts ||
                      b.number - a.number,
                  )
          }
          open={open}
        />
      )}
    </>
  )
}
