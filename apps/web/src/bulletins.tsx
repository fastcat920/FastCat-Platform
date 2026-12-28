import { useEffect, useState, useRef } from 'react'
import { ArrowRight, Megaphone, Pin, X } from 'lucide-react'
import { at, Empty, Modal, useApp, useLoad } from './ui'
import { RichText } from './site'
import './bulletins.css'
type Bulletin = {
  id: string
  number: number
  revision: number
  round: number
  title: string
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
  normal: '公告',
  important: '重要',
  urgent: '紧急',
  maintenance: '维护',
  marketing: '活动',
}
const publicPath = '/v1/public/announcements'
const accountPath = '/v1/account/announcements'
const urlFor = (id: string) => location.origin + location.pathname + '#/site?announcement=' + id
const available = (item: Bulletin) => !item.ends || item.ends * 1000 > Date.now()

export function BulletinDetail({
  id,
  close,
  visitor = false,
  sharedLogin = false,
}: {
  id: string
  close: () => void
  visitor?: boolean
  sharedLogin?: boolean
}) {
  const { api, reload, notify } = useApp()
  const { data, message } = useLoad<Bulletin[]>(
    /^[a-zA-Z0-9_-]{1,64}$/.test(id) ? (visitor ? publicPath : accountPath) + '/' + id : null,
    15000,
    true,
  )
  const article = data?.find(available)
  const sent = useRef('')
  const viewed = useRef('')
  const [failed, retry] = useState(false)
  useEffect(() => {
    if (!article || document.hidden) return
    const { id, round, revision } = article
    const k = [id, round, revision].join('/')
    if (visitor && viewed.current !== k) {
      viewed.current = k
      void api.request(publicPath + '/view', { id, round, revision }).catch(() => {})
    }
    if (article.opened || (visitor && !sharedLogin) || sent.current === k) return
    sent.current = k
    void api
      .request(accountPath + '/receipt', { id, round, revision, read: true })
      .then(() => {
        retry(false)
        reload()
      })
      .catch(() => {
        sent.current = ''
        if (!visitor && !article.read) retry(true)
      })
  }, [article, visitor, sharedLogin, api, reload])
  return (
    <Modal title="公告详情" close={close} drawer>
      {message}
      {article ? (
        <article className="bulletinDetail">
          <small>
            {name[article.level]} · {at(article.starts)}
          </small>
          <h2>{article.title}</h2>
          <RichText body={article.body} />
          {failed && <button onClick={reload}>已读未同步，点击重试</button>}
          {visitor && (
            <button
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(urlFor(id))
                  notify('公告链接已复制')
                } catch {
                  notify('可复制浏览器地址分享公告')
                }
              }}
            >
              复制链接
            </button>
          )}
        </article>
      ) : (
        !message && <Empty>公告已下架或不可见</Empty>
      )}
    </Modal>
  )
}
function dismissal(item: Bulletin) {
  return 'fcp.closed.' + item.id + '.' + item.round
}
function Banner({
  items,
  open,
  visitor = false,
}: {
  items: Bulletin[]
  open: (id: string) => void
  visitor?: boolean
}) {
  const [closed, dismiss] = useState<string[]>([])
  const selected = items.find((x) => {
    if (
      !available(x) ||
      x.read ||
      x.dismissed ||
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
  const candidate = selected ? dismissal(selected) : ''
  const claimed = useRef('')
  useEffect(() => {
    if (visitor || !selected || !candidate || claimed.current === candidate) return
    const { id, revision, round } = selected
    let stopped = false
    let timer: number | undefined
    const claim = async () => {
      if (stopped || claimed.current === candidate) return
      if (document.visibilityState !== 'visible' || document.querySelector('[role=dialog]')) {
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
        if (res.prompt && !document.querySelector('[role=dialog]')) pop(candidate)
      } catch {
        if (!stopped) timer = window.setTimeout(claim, 30000)
      }
    }
    timer = window.setTimeout(claim, 0)
    return () => {
      stopped = true
      window.clearTimeout(timer)
    }
  }, [api, candidate, visitor, selected?.revision])
  if (!selected) return null
  return (
    <>
      <div role="region" className={'bulletinStrip ' + selected.level} aria-label="公告提醒">
        <button onClick={() => open(selected.id)}>
          <Megaphone />
          <strong>{selected.title}</strong>
          <span>查看详情</span>
          <ArrowRight />
        </button>
        <button
          className="icon"
          aria-label="收起公告"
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
                  notify('收起失败，请重试')
                })
            }
          }}
        >
          <X />
        </button>
      </div>
      {candidate === prompt && (
        <Modal title="紧急公告" close={() => pop('')} drawer>
          <div className="stack">
            <strong>{selected.title}</strong>
            <button
              className="primary"
              onClick={() => {
                pop('')
                open(selected.id)
              }}
            >
              查看公告
            </button>
            <button onClick={() => pop('')}>稍后查看</button>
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
          {a.pinned ? <Pin aria-label="置顶" /> : <Megaphone />}
          <span className={'bulletinLevel ' + a.level}>{name[a.level]}</span>
          <strong>
            {!visitor && !a.read && <span className="bulletinDot" aria-label="未读" />}
            {a.title}
          </strong>
          <small>{at(a.starts)}</small>
          <ArrowRight />
        </button>
      ))}
      {!items.length && <Empty>暂无公告</Empty>}
      {items.length > limit && <button onClick={() => more(limit + 12)}>查看更多</button>}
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
    location.hash = '#/site?announcement=' + key
  }
  const close = () => {
    location.hash = '#/site'
  }
  return {
    banner: (
      <>
        <Banner items={items} open={open} visitor />
        {id && <BulletinDetail visitor sharedLogin={sharedLogin} key={id} id={id} close={close} />}
      </>
    ),
    archive: (
      <section className="site-section" id="website-announcements" tabIndex={-1}>
        <h2>公告</h2>
        {message}
        <BulletinList items={items} open={open} visitor />
      </section>
    ),
  }
}
export function MemberBulletins({ list = false, store = false }: { list?: boolean; store?: boolean }) {
  const { data, message } = useLoad<Bulletin[]>(accountPath, 15000, true)
  const [id, open] = useState('')
  const items = (data || []).filter(available)
  return (
    <>
      {list ? (
        <section className="card">
          <h2>公告</h2>
          {message}
          <BulletinList items={items} open={open} />
        </section>
      ) : (
        <Banner
          items={
            store
              ? items.filter((a) => a.level === 'marketing')
              : (['urgent', 'important', 'maintenance'] as const).flatMap((level) =>
                  items.filter((a) => a.level === level),
                )
          }
          open={open}
        />
      )}
      {id && <BulletinDetail id={id} close={() => open('')} />}
    </>
  )
}
