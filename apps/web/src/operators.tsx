import { DownloadLink } from './download-link'
import { ListFilter } from './list-tools'
import { useState } from 'react'
import { Plus, Pencil, ClipboardList } from 'lucide-react'
import { Preview, RichText } from './site'
import { key } from './api'
import type { Article } from './contracts'
import { useApp, useLoad, useTask, Card, Modal, Empty, field, at } from './ui'

const kinds: Record<string, string> = { notice: '公告', guide: '使用指南', reply: '快捷回复' }
const scopes: Record<string, string> = { app: '客户端', web: '网页', all: '全部终端' }
function localDate(stamp: number) {
  const when = new Date(stamp * 1000)
  return new Date(+when - when.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export const timestamp = (v: number) => new Date(v * 1000).toLocaleString('zh-CN', { hour12: false })

export function Library({ section }: { section?: 'notice' | 'guide' | 'reply' }) {
  const edit = !!section
  const replies = section === 'reply'
  const name = replies ? '回复' : section === 'notice' ? '公告' : '文档'
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<Article[]>(
    replies
      ? '/v1/admin/support/replies'
      : section
        ? '/v1/admin/content/' + section
        : '/v1/public/articles/web',
  )
  const [category, classify] = useState(''),
    [scopeFilter, visibility] = useState('')
  const [creatingCategory, createCategory] = useState(false)
  const { data: stored, message: categoryError } = useLoad<string[]>(
    replies ? '/v1/admin/support/reply-categories' : null,
  )
  const categories = Array.from(
    new Set([...(stored || []), ...(data || []).map((x) => x.category || '未分类')]),
  )
  const [preview, focus] = useState('')
  const [doc, select] = useState<Article>()
  const [query, find] = useState('')
  const { busy, submit } = useTask()
  const [audience, scope] = useState(''),
    [language, lang] = useState(''),
    [state, status] = useState('')
  const items = data
    ?.filter(
      (x) =>
        (!scopeFilter || !!x.personal === (scopeFilter === 'personal')) &&
        (!category || (x.category || '未分类') === category) &&
        (section ? x.kind === section : x.kind === 'guide') &&
        (!audience || audience === x.audience) &&
        (!language || language === x.locale) &&
        (!state || x.published === (state === 'published')),
    )
    .filter((x) => (x.kind === 'reply') === replies)
    .filter((x) =>
      [x.title, x.body, kinds[x.kind]].join(' ').toLowerCase().includes(query.trim().toLowerCase()),
    )
  return (
    <div className="stack">
      <Card
        title={replies ? '快捷回复' : edit ? name : '使用指南'}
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
        <ListFilter>
          <div className="finder">
            <input
              type="search"
              aria-label="搜索内容"
              placeholder={replies ? '按回复内容查找' : '按标题或正文查找'}
              value={query}
              onChange={(e) => find(e.target.value)}
            />
            {edit && (
              <>
                {replies && (
                  <select
                    aria-label="可见范围"
                    value={scopeFilter}
                    onChange={(e) => visibility(e.target.value)}
                  >
                    <option value="">全部范围</option>
                    <option value="personal">个人</option>
                    <option value="shared">共享</option>
                  </select>
                )}
                {!replies && (
                  <>
                    <select
                      aria-label="按终端筛选"
                      value={audience}
                      onChange={(e) => scope(e.target.value)}
                    >
                      <option value="">不限终端</option>
                      {Object.entries(scopes).map(([x, n]) => (
                        <option key={x} value={x}>
                          {n}
                        </option>
                      ))}
                    </select>
                  </>
                )}
                <select aria-label="按语言筛选" value={language} onChange={(e) => lang(e.target.value)}>
                  <option value="">不限语言</option>
                  <option value="zh">简体中文</option>
                  <option value="en">English</option>
                </select>
                <select aria-label="发布状态" value={state} onChange={(e) => status(e.target.value)}>
                  <option value="">全部状态</option>
                  <option value="published">已发布</option>
                  <option value="draft">草稿</option>
                </select>
              </>
            )}
          </div>
        </ListFilter>
        {items?.length === 0 && <Empty>{query ? '没有匹配的内容' : '暂无内容'}</Empty>}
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
                      {at(x.updated)}
                    </small>
                    <RichText body={x.body} />
                    <button onClick={() => select(x)}>编辑回复</button>
                  </div>
                ),
            )}
          </div>
        ) : (
          items?.map((x) => (
            <details key={x.id} className="entry">
              <summary>
                <span className="pill">{kinds[x.kind]}</span>
                {x.title} {edit && !x.published && ' · 草稿'}
              </summary>
              <header>
                <small>
                  {at(x.updated)} · 第 {x.revision} 版
                  {edit && (
                    <>
                      {' '}
                      · {x.locale === 'en' ? 'EN' : '中文'} · {scopes[x.audience || 'all']} ·{' '}
                      {x.starts ? timestamp(x.starts) + ' 生效' : '立即生效'} · {x.editor || '历史记录'}
                    </>
                  )}
                </small>
                {edit && (
                  <button onClick={() => select(x)}>
                    <Pencil />
                    编辑
                  </button>
                )}
              </header>
              <RichText body={x.body} />
            </details>
          ))
        )}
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
                await api.request(replies ? '/v1/admin/support/replies' : '/v1/admin/content', {
                  ...doc,
                  locale: field(f, 'locale'),
                  audience: field(f, 'audience') || 'all',
                  starts: field(f, 'when') ? new Date(field(f, 'when')).getTime() / 1000 : 0,
                  title: replies ? '' : field(f, 'title'),
                  body: field(f, 'body'),
                  published: f.has('publish'),
                })
                select(undefined)
                reload()
                notify('内容已保存')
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
                <textarea
                  name="body"
                  rows={8}
                  maxLength={1500}
                  value={doc.body}
                  onChange={(e) => select({ ...doc, body: e.target.value })}
                  required
                />
              </label>
              {section === 'guide' && (
                <DownloadLink body={doc.body} limit={1500} change={(body) => select({ ...doc, body })} />
              )}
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
              <button className="primary" disabled={busy}>
                保存内容
              </button>
            </form>
            <Preview {...doc} title={replies ? '回复预览' : doc.title} />
          </div>
        </Modal>
      )}
    </div>
  )
}

function ReferenceGuides() {
  const { data, message } = useLoad<Article[]>('/v1/public/articles/web')
  const [q, filter] = useState('')
  const rows = data?.filter(
    (x) =>
      x.kind === 'guide' && [x.title, x.body].join(' ').toLowerCase().includes(q.trim().toLowerCase()),
  )
  return (
    <Card title="已发布的指南">
      <div className="stack">
        {message}
        <ListFilter>
          <input
            type="search"
            aria-label="搜索指南"
            placeholder="按标题或正文查找"
            onChange={(e) => filter(e.target.value)}
          />
        </ListFilter>
        {rows?.map((x) => (
          <details key={x.id} className="entry">
            <summary>{x.title}</summary>
            <RichText body={x.body} />
          </details>
        ))}
        {!rows?.length && <Empty>暂无匹配的指南</Empty>}
      </div>
    </Card>
  )
}
