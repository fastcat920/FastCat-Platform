import { EditorBar } from './ui'
import { DownloadLink } from './download-link'
import { ListFilter } from './list-tools'
import { useHistorySearch } from './history-search'
import { usePageState } from './page-state'
import { Snippets, LinkCheck, guideUrl, internalLink } from './content-links'
import { useState } from 'react'
import { Plus, Pencil, ClipboardList } from 'lucide-react'
import { Preview, RichText } from './site'
import { key } from './api'
import type { Article } from './contracts'
import { useApp, useLoad, useTask, Card, Modal, Empty, field, at, now } from './ui'

const kinds: Record<string, string> = { notice: '公告', guide: '使用指南', reply: '快捷回复' }
const scopes: Record<string, string> = { app: '客户端', web: '网页', all: '全部终端' }
function localDate(stamp: number) {
  const when = new Date(stamp * 1000)
  return new Date(+when - when.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export const timestamp = (v: number) => new Date(v * 1000).toLocaleString('zh-CN', { hour12: false })

export function Library({ section }: { section?: 'notice' | 'guide' | 'reply' }) {
  if (!section) return <PublicGuides />
  return <LibraryEditor section={section} />
}
type Impact = { titles: string[]; active: number; total: number; revision: string }
function LibraryEditor({ section }: { section: 'notice' | 'guide' | 'reply' }) {
  const replies = section === 'reply'
  const name = replies ? '回复' : section === 'notice' ? '公告' : '文档'
  const { api, notify, reload, features } = useApp()
  const [category, chooseCategory] = usePageState('category', '')
  const [creatingCategory, createCategory] = useState(false)
  const [pickGuide, pick] = useState(false)
  const [preview, focus] = usePageState('selected', '')
  const [doc, select] = useState<Article>()
  const [confirm, ask] = useState<{ value: Article; impact: Impact }>()
  const impact = useLoad<Impact>(
    section === 'guide' && doc?.revision ? '/v1/admin/content/guides/' + doc.id + '/references' : null,
  )
  const { busy, submit, run } = useTask()
  const { data: stored, message: categoryError } = useLoad<string[]>(
    replies ? '/v1/admin/support/reply-categories' : null,
  )
  const categories = Array.from(new Set([...(stored || []), ...(category ? [category] : [])]))
  const history = useHistorySearch<Article & { uses: number }>(
    replies ? '/v1/admin/support/replies/search' : '/v1/admin/content/guides/search',
    {
      query: ['标题或正文', 'text'],
      id: ['内容标识', 'text'],
      ...(replies
        ? {
            personal: ['可见范围', { true: '个人', false: '共享' }] as [string, Record<string, string>],
            uses: ['发送次数', 'number'] as [string, 'number'],
          }
        : { audience: ['终端', scopes] as [string, Record<string, string>] }),
      locale: ['语言', { zh: '简体中文', en: 'English' }],
      published: ['发布状态', { true: '已发布', false: '草稿' }],
      updated: ['更新时间', 'date'],
    },
    [],
    category ? [{ field: 'category', op: '=', value: category }] : [],
  )
  const { data: items, message } = history
  function classify(c: string) {
    chooseCategory(c)
    history.firstPage()
    focus('')
  }
  function editArticle(x: Article & { uses: number }) {
    const { uses, ...a } = x
    select(a)
  }
  async function save(value: Article, revision?: string) {
    await api.request(replies ? '/v1/admin/support/replies' : '/v1/admin/content', {
      ...value,
      confirm_references: revision,
    })
    ask(undefined)
    select(undefined)
    history.firstPage()
    if (replies) {
      focus(value.id)
      if (category && category !== (value.category || '未分类'))
        chooseCategory(value.category || '未分类')
    }
    reload()
    notify('内容已保存')
  }
  return (
    <div className="stack">
      <Card
        title={replies ? '快捷回复' : name}
        extra={
          section && (
            <button
              onClick={() =>
                select({
                  id: key(),
                  category: replies && category !== '未分类' ? category : '',
                  revision: 0,
                  title: '',
                  body: '',
                  kind: section,
                  published: false,
                  updated: 0,
                })
              }
            >
              <Plus />
              新建{name}
            </button>
          )
        }
      >
        {message}
        {history.filter}
        {items?.length === 0 && <Empty>{history.filtered ? '没有匹配的内容' : '暂无内容'}</Empty>}
        {replies ? (
          <div className="replyGrid">
            <div className="stack">
              {categoryError}
              <button onClick={() => createCategory(true)}>
                <Plus />
                新建分类
              </button>
              <button className={!category ? 'primary' : ''} onClick={() => classify('')}>
                所有分类
              </button>
              {categories.map((c) => (
                <button key={c} className={category === c ? 'primary' : ''} onClick={() => classify(c)}>
                  {c}
                </button>
              ))}
            </div>
            <div className="stack">
              {items?.map((x) => (
                <button key={x.id} aria-pressed={preview === x.id} onClick={() => focus(x.id)}>
                  {x.title} · {x.personal ? '个人' : '共享'}
                  {!x.published ? ' · 停用' : ''}
                </button>
              ))}
            </div>
            {[items?.find((x) => x.id === preview) || items?.[0]].map(
              (x) =>
                x && (
                  <div key={x.id} className="stack">
                    <strong>{x.title}</strong>
                    <small>
                      {x.category || '未分类'} · {x.personal ? '仅自己可见' : '坐席共享'} · {x.editor} ·{' '}
                      {timestamp(x.updated)} · 已发送 {x.uses} 次
                    </small>
                    <small>只统计从快捷回复填入后原文发送的次数。</small>
                    <LinkCheck body={x.body} />
                    <RichText body={x.body} />
                    <button onClick={() => editArticle(x)}>编辑回复</button>
                  </div>
                ),
            )}
          </div>
        ) : (
          items?.map((x) => (
            <details key={x.id} className="entry">
              <summary>
                <span className="pill">{kinds[x.kind]}</span>
                {x.title} {!x.published && ' · 草稿'}
              </summary>
              <header>
                <small>
                  {at(x.updated)} · 第 {x.revision} 版 · {x.locale === 'en' ? 'EN' : '中文'} ·{' '}
                  {scopes[x.audience || 'all']} · {x.starts ? timestamp(x.starts) + ' 生效' : '立即生效'}{' '}
                  · {x.editor || '历史记录'}
                </small>
                {x.published && x.audience !== 'app' && (!x.starts || x.starts <= now()) && (
                  <button
                    onClick={() =>
                      run(async () => {
                        await navigator.clipboard.writeText(guideUrl(features.entry?.website, x.id))
                        notify('已复制固定文档链接')
                      })
                    }
                  >
                    复制链接
                  </button>
                )}
                <button onClick={() => editArticle(x)}>
                  <Pencil />
                  编辑
                </button>
              </header>
              <RichText body={x.body} />
            </details>
          ))
        )}
        {history.pages}
      </Card>
      {creatingCategory && (
        <Modal title="新建分类" close={() => createCategory(false)} locked={busy}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const name = field(f, 'name')
              if (!name || ['未分类', '所有分类'].includes(name)) {
                notify('请填写有效的分类名称', true)
                return
              }
              await api.request('/v1/admin/support/reply-categories', { name })
              classify(name)
              createCategory(false)
              reload()
              notify('已选择分类「' + name + '」')
            })}
          >
            <label>
              分类名称
              <input name="name" maxLength={30} required autoFocus />
            </label>
            <small>分类名称对所有坐席可见，个人回复仍仅自己可见。</small>
            <button className="primary" disabled={busy}>
              保存分类
            </button>
          </form>
        </Modal>
      )}
      {replies && <ReferenceGuides />}
      {doc && (
        <Modal
          wide
          title={(doc.revision ? '编辑' : '新建') + name}
          close={() => select(undefined)}
          locked={busy}
        >
          <div className="editSplit">
            <form
              className="stack"
              onSubmit={submit(async (f) => {
                const value = {
                  ...doc,
                  locale: field(f, 'locale'),
                  audience: field(f, 'audience') || 'all',
                  starts: field(f, 'when') ? new Date(field(f, 'when')).getTime() / 1000 : 0,
                  title: replies ? '' : field(f, 'title'),
                  body: field(f, 'body'),
                  published: f.has('publish'),
                }
                if (value.published && internalLink(value.body)) {
                  const warnings = await api.request<string[]>('/v1/admin/support/check-links', {
                    body: value.body,
                  })
                  if (warnings.length) {
                    notify(warnings.join('；'), true)
                    return
                  }
                }
                if (
                  section === 'guide' &&
                  doc.published &&
                  doc.audience !== 'app' &&
                  (!doc.starts || doc.starts <= now()) &&
                  (!value.published || value.audience === 'app' || value.starts > now())
                ) {
                  const fresh = await api.request<Impact>(
                    '/v1/admin/content/guides/' + doc.id + '/references',
                  )
                  if (fresh.active) {
                    ask({ value, impact: fresh })
                    return
                  }
                }
                await save(value)
              })}
            >
              {replies && (
                <>
                  <label>
                    回复分类
                    <select
                      value={doc.category || ''}
                      onChange={(e) => select({ ...doc, category: e.target.value })}
                    >
                      <option value="">未分类</option>
                      {categories
                        .filter((c) => c !== '未分类')
                        .map((c) => (
                          <option key={c} value={c}>
                            {c}
                          </option>
                        ))}
                    </select>
                  </label>
                  <label>
                    回复范围
                    <select
                      disabled={!!doc.revision}
                      value={doc.personal ? 'personal' : 'shared'}
                      onChange={(e) => select({ ...doc, personal: e.target.value === 'personal' })}
                    >
                      <option value="shared">坐席共享</option>
                      <option value="personal">仅自己可见</option>
                    </select>
                  </label>
                </>
              )}
              <label>
                语言
                <select name="locale" defaultValue={doc.locale || 'zh'}>
                  <option value="zh">简体中文</option>
                  <option value="en">English</option>
                </select>
              </label>
              {!replies && (
                <div className="two">
                  <label>
                    展示范围
                    <select name="audience" defaultValue={doc.audience || 'all'}>
                      {Object.entries(scopes).map(([k, v]) => (
                        <option key={k} value={k}>
                          {v}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label>
                    生效时间
                    <input
                      type="datetime-local"
                      name="when"
                      defaultValue={doc.starts ? localDate(doc.starts) : ''}
                    />
                  </label>
                </div>
              )}
              {!replies && (
                <label>
                  标题
                  <input
                    name="title"
                    value={doc.title}
                    onChange={(e) => select({ ...doc, title: e.target.value })}
                    required
                    maxLength={60}
                  />
                </label>
              )}
              <label>
                正文
                {replies && (
                  <small>
                    {
                      '可用变量：{套餐名称}、{到期时间}、{剩余流量}、{设备数量}、{设备上限}。插入时自动替换，请核对后发送。'
                    }
                  </small>
                )}
                <textarea
                  name="body"
                  rows={8}
                  maxLength={1500}
                  value={doc.body}
                  onChange={(e) => select({ ...doc, body: e.target.value })}
                  required
                />
              </label>
              {replies && (
                <button type="button" onClick={() => pick(true)}>
                  引用已发布文档
                </button>
              )}
              <DownloadLink
                body={doc.body}
                limit={1500}
                plain={replies}
                change={(body) => select({ ...doc, body })}
              />
              <LinkCheck body={doc.body} />
              {section === 'guide' &&
                doc.revision > 0 &&
                (impact.message || (
                  <small>
                    关联快捷回复 {impact.data?.total ?? '—'} 条 · 已启用 {impact.data?.active ?? '—'} 条
                    {impact.data?.titles.length ? (
                      <span> · 共享回复 {impact.data.titles.join('、')}</span>
                    ) : null}
                  </small>
                ))}
              <label className="check">
                <input type="checkbox" name="publish" defaultChecked={doc.published} />
                发布此版本
              </label>
              <small>
                <ClipboardList />{' '}
                {replies
                  ? '仅供坐席使用，选用后仍需手动发送。'
                  : '按所选终端和时间公开，留空立即生效。取消勾选并保存可下线。'}
              </small>
              <EditorBar busy={busy}>
                <button className="primary" disabled={busy}>
                  保存内容
                </button>
              </EditorBar>
            </form>
            <Preview {...doc} title={replies ? '回复预览' : doc.title} />
            {pickGuide && (
              <Snippets
                guides
                close={() => pick(false)}
                insert={(url) => {
                  const body = (doc.body ? doc.body + '\n' : '') + url
                  if (body.length > 1500) {
                    notify('插入后将超出正文长度限制', true)
                    return
                  }
                  select({ ...doc, body })
                }}
              />
            )}
            {confirm && (
              <Modal title="确认文档下架影响" close={() => ask(undefined)} locked={busy}>
                <p>
                  当前有 {confirm.impact.active}{' '}
                  条启用中的回复引用此文档，下架后用户无法打开链接。建议先替换引用。
                </p>
                {confirm.impact.titles.length > 0 && (
                  <p>共享回复 · {confirm.impact.titles.join('、')}</p>
                )}
                <div className="actions">
                  <button onClick={() => ask(undefined)}>返回编辑</button>
                  <button
                    className="danger"
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        const current = confirm
                        ask(undefined)
                        await save(current.value, current.impact.revision)
                      })
                    }
                  >
                    确认下架
                  </button>
                </div>
              </Modal>
            )}
          </div>
        </Modal>
      )}
    </div>
  )
}

function PublicGuides() {
  const { data, message } = useLoad<Article[]>('/v1/public/articles/web')
  const [query, find] = useState('')
  const items = data?.filter(
    (x) =>
      x.kind === 'guide' && (x.title + ' ' + x.body).toLowerCase().includes(query.trim().toLowerCase()),
  )
  return (
    <Card title="使用指南">
      {message}
      <ListFilter>
        <input
          type="search"
          aria-label="搜索内容"
          placeholder="按标题或正文查找"
          value={query}
          onChange={(e) => find(e.target.value)}
        />
      </ListFilter>
      {items?.length === 0 && <Empty>{query ? '没有匹配的内容' : '暂无内容'}</Empty>}
      {items?.map((x) => (
        <details key={x.id} className="entry">
          <summary>
            <span className="pill">{kinds[x.kind]}</span>
            {x.title}
          </summary>
          <small>
            {at(x.updated)} · 第 {x.revision} 版
          </small>
          <RichText body={x.body} />
        </details>
      ))}
    </Card>
  )
}
function ReferenceGuides() {
  const h = useHistorySearch<Article>(
    '/v1/admin/support/snippets',
    {
      query: ['标题或正文', 'text'],
      locale: ['语言', { zh: '简体中文', en: 'English' }],
      updated: ['更新时间', 'date'],
    },
    [],
    [{ field: 'kind', op: '=', value: 'guide' }],
  )
  return (
    <Card title="已发布的指南">
      <div className="stack">
        {h.filter}
        {h.message ??
          (h.data?.length ? (
            h.data.map((x) => (
              <details key={x.id} className="entry">
                <summary>{x.title}</summary>
                <RichText body={x.body} />
              </details>
            ))
          ) : (
            <Empty>暂无匹配的指南</Empty>
          ))}
        {h.pages}
      </div>
    </Card>
  )
}
