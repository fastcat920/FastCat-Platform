import { useState, useEffect } from 'react'
import type { ContextData } from './desk-context'
import { bytes } from './ui'
import type { Article } from './contracts'
import { Empty, Modal, useApp, useLoad, useQuery, useTask, Line } from './ui'
import type { Condition } from './field-filter'

export function guideUrl(base: string | undefined, id: string) {
  return (base || location.origin) + '/#/site?guide=' + id
}
export function internalLink(body: string) {
  return /\/#\/site\?guide=|\/v1\/public\/downloads\//.test(body)
}
export function LinkCheck({ body }: { body: string }) {
  const { api } = useApp()
  const [result, set] = useState<{ body: string; items: string[] }>()
  const { busy, run } = useTask()
  if (!internalLink(body)) return null
  return (
    <div className="stack">
      <button
        type="button"
        disabled={busy}
        onClick={() =>
          run(async () =>
            set({ body, items: await api.request<string[]>('/v1/admin/support/check-links', { body }) }),
          )
        }
      >
        检查文档与下载引用
      </button>
      {result?.body === body &&
        (result.items.length ? (
          <div className="stale">{result.items.join('；')}</div>
        ) : (
          <small>所引用的文档和安装包均有公开版本。外部地址需另行验证。</small>
        ))}
    </div>
  )
}

export function Snippets({
  thread,
  round,
  insert,
  close,
  guides = false,
}: {
  thread?: string
  round?: number
  insert: (text: string, source?: Article) => void
  close: () => void
  guides?: boolean
}) {
  const { features, api, notify } = useApp()
  const { run, busy } = useTask()
  const { data: categories } = useLoad<string[]>(guides ? null : '/v1/admin/support/reply-categories')
  const [category, select] = useState('')
  const [query, set] = useState('')
  const [search, find] = useState('')
  const expandReply = useReplyFill()
  const [offset, move] = useState(0)
  useEffect(() => {
    const t = setTimeout(() => {
      find(query.trim())
      move(0)
    }, 220)
    return () => clearTimeout(t)
  }, [query])
  const conditions: Condition[] = []
  if (category)
    conditions.push(
      { field: 'category', op: '=', value: category },
      { field: 'kind', op: '=', value: 'reply' },
    )
  if (guides) conditions.push({ field: 'kind', op: '=', value: 'guide' })
  if (search) conditions.push({ field: 'query', op: 'contains', value: search })
  const { data, message, loading } = useQuery<{
    items: (Article & { guide_no?: number })[]
    total: number
  }>('/v1/admin/support/snippets', { offset, conditions })
  function fill(x: Article) {
    return run(async () => {
      if (internalLink(x.body)) {
        const warnings = await api.request<string[]>('/v1/admin/support/check-links', { body: x.body })
        if (warnings.length) {
          notify(warnings.join('；'), true)
          return
        }
      }
      if (!await expandReply(x, thread, round, insert)) return
      close()
    })
  }
  return (
    <Modal title={guides ? '引用已发布文档' : '插入回复'} close={close} locked={busy}>
      <div className="stack">
        <input
          type="search"
          maxLength={100}
          placeholder={guides ? '搜索官网文档' : '搜索话术或已发布的指南'}
          aria-label={guides ? '搜索官网文档' : '搜索回复'}
          value={query}
          onChange={(e) => set(e.target.value)}
        />
        {!guides && categories?.length ? (
          <select
            aria-label="快捷回复分类"
            value={category}
            onChange={(e) => {
              select(e.target.value)
              move(0)
            }}
          >
            <option value="">全部话术与指南</option>
            {[...new Set([...categories, '未分类'])].map((c) => (
              <option key={c}>{c}</option>
            ))}
          </select>
        ) : null}
        {query.trim() !== search ? (
          <Empty>正在查询…</Empty>
        ) : (
          (message ??
          (!data?.items.length ? (
            <Empty>没有匹配的内容</Empty>
          ) : (
            data.items.map((x) => (
              <div key={x.id}>
                <small>
                  {x.kind === 'guide' ? '官网文档' : x.personal ? '个人回复' : '共享回复'} {x.category} ·{' '}
                  {x.locale === 'en' ? 'EN' : '中文'}
                </small>
                {!guides && (
                  <Line label={x.title} onClick={() => fill(x)}>
                    填入草稿
                  </Line>
                )}
                {x.kind === 'guide' && (
                  <Line
                    label={guides ? x.title : '固定文档链接'}
                    onClick={() => {
                      insert(guideUrl(features.entry?.website, String(x.guide_no)))
                      close()
                    }}
                  >
                    插入链接
                  </Line>
                )}
              </div>
            ))
          )))
        )}
        {(offset > 0 || (data?.total || 0) > 50) && (
          <div className="recordStep">
            <button type="button" disabled={!offset || loading} onClick={() => move(offset - 50)}>
              上一页
            </button>
            <span>共 {data?.total ?? '—'} 条</span>
            <button
              type="button"
              disabled={!data || offset + 50 >= data.total || loading}
              onClick={() => move(offset + 50)}
            >
              下一页
            </button>
          </div>
        )}
      </div>
    </Modal>
  )
}
export function MessageText({ text }: { text: string }) {
  return (
    <>
      {text
        .split(/(https?:\/\/[^\/\s]+\/(?:#\/site\?guide=[\w-]+|v1\/public\/downloads\/[\w-]+\/[\w-]+))/g)
        .map((part, i) =>
          i % 2 ? (
            <a href={part} key={i} target="_blank" rel="noreferrer noopener">
              {part}
            </a>
          ) : (
            part
          ),
        )}
    </>
  )
}


export function useReplyFill() {
  const { api, notify } = useApp()
  return async (x: Article, thread: string | undefined, round: number | undefined, insert: (text: string, source?: Article) => void) => {
      const pattern = /\{(套餐名称|到期时间|剩余流量|设备数量|设备上限)\}/g
      if (thread && x.kind === 'reply' && x.body.match(pattern)) {
        const info = await api.request<ContextData>('/v1/admin/support/' + thread + '/context', {})
        const p = info.profile
        if (!p || info.round !== round) {
          notify('当前会话没有可用的会员资料，请手动核对。', true)
          return false
        }
        const fields: Record<string, string> = {
          套餐名称: p.plan,
          到期时间: p.expires > 0 ? new Date(p.expires * 1000).toLocaleString() : '尚未开通',
          剩余流量: bytes(p.remaining),
          设备数量: String(p.devices),
          设备上限: p.limit ? String(p.limit) : '不限',
        }
        const text = x.body.replace(pattern, (_, key: string) => fields[key])
        if (text.length > 2000 || new TextEncoder().encode(text).length > 6000) {
          notify('填入后超出消息长度，请精简回复。', true)
          return false
        }
        insert(text)
        notify('已按当前会员资料填入，请核对后发送')
      } else insert(x.body, x.kind === 'reply' ? x : undefined)
    return true
  }
}
