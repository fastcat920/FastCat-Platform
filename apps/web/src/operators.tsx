import { webLocale } from './web-language'
import { Categories, Handle, orderPath, type Group } from './guide-order'
import { AdminTable } from './admin-table'
import { GuidePreview, groupGuides } from './guide-preview'
import { RichEditor } from './rich-editor'
import { EditorBar } from './ui'
import { DownloadLink } from './download-link'
import { useHistorySearch } from './history-search'
import { usePageState } from './page-state'
import { Snippets, LinkCheck, guideUrl, internalLink } from './content-links'
import { useState } from 'react'
import { Plus, Pencil, ClipboardList, Copy } from 'lucide-react'
import { Preview, RichText } from './site'
import { key } from './api'
import type { Article } from './contracts'
import { useApp, useLoad, useTask, Card, Modal, Empty, field, now } from './ui'

const scopes: Record<string, string> = { app: '客户端', web: '网页', all: '全部终端' }
function localDate(stamp: number) {
  const when = new Date(stamp * 1000)
  return new Date(+when - when.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export const timestamp = (v: number) => new Date(v * 1000).toLocaleString(webLocale, { hour12: false })

type Entry = Article & { uses: number; guide_no?: number }
type Impact = { titles: string[]; active: number; total: number; revision: string }
export function Library({ section }: { section: 'notice' | 'guide' | 'reply' }) {
  const guide = section === 'guide'
  const categoryPath = guide
    ? '/v1/admin/content/guide-categories'
    : '/v1/admin/support/reply-categories'
  const replies = section === 'reply'
  const name = replies ? '回复' : section === 'notice' ? '公告' : '文档'
  const { api, notify, reload, features } = useApp()
  const [category, chooseCategory] = usePageState('category', '')
  const [creatingCategory, createCategory] = useState(false)
  const [inlineCategory, setInlineCategory] = useState<string>()
  const [manage, manageGroups] = useState(false)
  const groups = useLoad<Group[]>(guide ? orderPath : null)
  const [deleting, remove] = useState<{ item: Entry; impact: Impact }>()
  const [reading, read] = useState<Article>()
  const [pickGuide, pick] = useState(false)
  const [preview, focus] = usePageState('selected', '')
  const [doc, select] = useState<Article>()
  const [confirm, ask] = useState<{ value: Article; impact: Impact }>()
  const impact = useLoad<Impact>(
    section === 'guide' && doc?.revision ? '/v1/admin/content/guides/' + doc.id + '/references' : null,
  )
  const { busy, submit, run } = useTask()
  const { data: stored, message: categoryError } = useLoad<string[]>(
    replies || guide ? categoryPath : null,
  )
  const categories = Array.from(new Set([...(stored || []), ...(category ? [category] : [])]))
  const history = useHistorySearch<Entry>(
    replies ? '/v1/admin/support/replies/search' : '/v1/admin/content/guides/search',
    {
      query: ['标题或正文', 'text'],
      ...(guide
        ? {
            guide_no: ['文档ID', 'number'] as [string, 'number'],
            title: ['标题', 'text'] as [string, 'text'],
            category: ['分类', Object.fromEntries([...(stored || []), '未分类'].map((n) => [n, n]))] as [
              string,
              Record<string, string>,
            ],
          }
        : { id: ['内容标识', 'text'] as [string, 'text'] }),
      ...(replies
        ? {
            personal: ['可见范围', { true: '个人', false: '共享' }] as [string, Record<string, string>],
            uses: ['发送次数', 'number'] as [string, 'number'],
          }
        : { audience: ['终端', scopes] as [string, Record<string, string>] }),
      locale: ['语言', { zh: '简体中文', en: 'English' }],
      published: guide
        ? ['显示状态', { true: '显示', false: '隐藏' }]
        : ['发布状态', { true: '已发布', false: '草稿' }],
      updated: ['更新时间', 'date'],
    },
    [],
    replies && category ? [{ field: 'category', op: '=', value: category }] : [],
  )
  const { data: items, message } = history
  function classify(c: string) {
    chooseCategory(c)
    history.firstPage()
    focus('')
  }
  function toggleGuide({ uses, guide_no, ...item }: Entry) {
    run(async () => {
      const value = { ...item, starts: 0, published: !item.published }
      if (item.published) {
        const fresh = await api.request<Impact>('/v1/admin/content/guides/' + item.id + '/references')
        if (fresh.active) {
          ask({ value, impact: fresh })
          return
        }
      } else if (internalLink(item.body)) {
        const warnings = await api.request<string[]>('/v1/admin/support/check-links', {
          body: item.body,
        })
        if (warnings.length) {
          notify(warnings.join('；'), true)
          return
        }
      }
      await save(value)
    })
  }
  function editArticle(x: Entry) {
    const { uses, guide_no, ...a } = x
    select(a)
  }
  async function saveCategory(input: string, inline: boolean) {
    const name = input.trim()
    if (!name || ['未分类', '所有分类'].includes(name)) {
      notify('请填写有效的分类名称', true)
      return
    }
    if (stored?.includes(name)) {
      notify('分类已存在，请直接选择该分类', true)
      return
    }
    await api.request(categoryPath, { name })
    if (inline) {
      select((current) => current && { ...current, category: name })
      setInlineCategory(undefined)
    } else {
      if (replies) classify(name)
      createCategory(false)
    }
    reload()
    notify('已创建分类「' + name + '」')
  }
  function addCategory() {
    if (inlineCategory !== undefined) run(() => saveCategory(inlineCategory, true))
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
            <div className="actions">
              {guide && (
                <button onClick={() => manageGroups(true)}>
                  <Plus />
                  分类管理
                </button>
              )}
              <button
                className="primary"
                disabled={guide && !stored}
                onClick={() =>
                  select({
                    id: key(),
                    category: (replies || guide) && category !== '未分类' ? category : '',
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
            </div>
          )
        }
      >
        {message}
        {history.filter}
        {guide && (
          <>
            {categoryError}
            {stored && !stored.length && <small>可在新建文档时直接创建分类。</small>}
            {groups.message}
            {manage && (
              <Categories
                groups={groups.data || []}
                create={() => createCategory(true)}
                close={() => manageGroups(false)}
              />
            )}
          </>
        )}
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
                    {x.kind === 'guide' ? <GuidePreview body={x.body} /> : <RichText body={x.body} />}
                    <button onClick={() => editArticle(x)}>编辑回复</button>
                  </div>
                ),
            )}
          </div>
        ) : (
          groupGuides(items).map(([name, docs]) => (
            <section className="docGroup" key={name}>
              <h3>
                {name}
                <small>共 {docs.length} 篇</small>
              </h3>
              <AdminTable
                label={name + '文档列表'}
                items={docs}
                rowKey={(x) => x.id}
                widths={{ 排序: 56, 文档ID: 78, 显示: 66, 标题: 240, 更新时间: 168, 操作: 96 }}
                columns={[
                  [
                    '排序',
                    (x) =>
                      docs.length < 2 ? (
                        <span title="同一分类下至少有两篇文档才能排序">—</span>
                      ) : (
                        <Handle
                          items={groups.data?.find((g) => g.name === (x.category || ''))?.ids || []}
                          id={x.id}
                          group={x.category || ''}
                          disabled={history.filtered || busy}
                        />
                      ),
                  ],
                  ['文档ID', (x) => x.guide_no],
                  [
                    '显示',
                    (x) => (
                      <input
                        className="nodeToggle"
                        type="checkbox"
                        role="switch"
                        aria-label={x.title + ' 显示'}
                        checked={x.published}
                        disabled={busy}
                        onChange={() => toggleGuide(x)}
                      />
                    ),
                  ],
                  [
                    '标题',
                    (x) => (
                      <button className="docTitle" onClick={() => read(x)}>
                        {x.title}
                      </button>
                    ),
                  ],

                  [
                    '更新时间',
                    (x) => (
                      <time style={{ whiteSpace: 'nowrap' }}>
                        {new Date(x.updated * 1000).toLocaleString('zh-CN', {
                          year: 'numeric',
                          month: '2-digit',
                          day: '2-digit',
                          hour: '2-digit',
                          minute: '2-digit',
                          hour12: false,
                        })}
                      </time>
                    ),
                  ],
                  [
                    '操作',
                    (x) => (
                      <>
                        <button disabled={busy} onClick={() => editArticle(x)}>
                          <Pencil />
                          编辑
                        </button>
                        <button onClick={() => read(x)}>预览文档</button>
                        {x.published && x.audience !== 'app' && (!x.starts || x.starts <= now()) && (
                          <button
                            title="复制链接"
                            aria-label="复制链接"
                            onClick={() =>
                              run(async () => {
                                await navigator.clipboard.writeText(
                                  guideUrl(features.entry?.website, String(x.guide_no)),
                                )
                                notify('已复制固定文档链接')
                              })
                            }
                          >
                            <Copy size={16} />
                            复制链接
                          </button>
                        )}
                        <button
                          onClick={() =>
                            select({
                              id: key(),
                              kind: 'guide',
                              title: Array.from(x.title).slice(0, 56).join('') + ' 副本',
                              category: x.category,
                              locale: x.locale,
                              audience: x.audience,
                              body: x.body,
                              revision: 0,
                              updated: 0,
                              published: false,
                            })
                          }
                        >
                          复制文档
                        </button>
                        <button
                          className="danger"
                          disabled={busy}
                          onClick={() =>
                            run(async () =>
                              remove({
                                item: x,
                                impact: await api.request<Impact>(
                                  '/v1/admin/content/guides/' + x.id + '/references',
                                ),
                              }),
                            )
                          }
                        >
                          删除文档
                        </button>
                      </>
                    ),
                  ],
                ]}
              />
            </section>
          ))
        )}
        {history.pages}
      </Card>
      {deleting && (
        <Modal title="删除文档" drawer close={() => remove(undefined)} locked={busy}>
          <p>确定删除「{deleting.item.title}」？删除后原链接将失效。</p>
          {deleting.impact.total > 0 ? (
            <p>
              有 {deleting.impact.total} 条快捷回复引用此文档，请先移除引用。
              {deleting.impact.titles.join('、')}
            </p>
          ) : null}
          <div className="actions">
            <button onClick={() => remove(undefined)}>取消</button>
            <button
              className="danger"
              disabled={busy || deleting.impact.total > 0}
              onClick={() =>
                run(async () => {
                  await api.request(orderPath, {
                    action: 'delete',
                    name: deleting.item.id,
                    revision: deleting.item.revision,
                  })
                  remove(undefined)
                  history.firstPage()
                  reload()
                  notify('文档已删除')
                })
              }
            >
              确认删除
            </button>
          </div>
        </Modal>
      )}
      {reading && (
        <Modal title={reading.title} drawer close={() => read(undefined)}>
          <GuidePreview body={reading.body} />
        </Modal>
      )}
      {creatingCategory && (
        <Modal title="新建分类" close={() => createCategory(false)} locked={busy}>
          <form className="stack" onSubmit={submit((f) => saveCategory(field(f, 'name'), false))}>
            <label>
              分类名称
              <input name="name" maxLength={30} required autoFocus />
            </label>
            {replies && <small>分类名称对所有坐席可见，个人回复仍仅自己可见。</small>}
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
          close={() => {
            setInlineCategory(undefined)
            select(undefined)
          }}
          locked={busy}
        >
          <div className="editSplit">
            <form
              className="stack"
              onSubmit={submit(async (f) => {
                if (inlineCategory !== undefined) return
                const value = {
                  ...doc,
                  locale: field(f, 'locale'),
                  audience: field(f, 'audience') || 'all',
                  starts: field(f, 'when') ? new Date(field(f, 'when')).getTime() / 1000 : 0,
                  title: replies ? '' : field(f, 'title'),
                  body: field(f, 'body'),
                  published: guide ? doc.published : f.has('publish'),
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
              {(guide || replies) && (
                <>
                  <div className="inlineCategory">
                    <label>
                      {guide ? '文档分类' : '回复分类'}
                      <select
                        required={guide}
                        disabled={busy || inlineCategory !== undefined}
                        value={doc.category || ''}
                        onChange={(e) => select({ ...doc, category: e.target.value })}
                      >
                        <option value="" disabled={guide}>
                          {guide ? '请选择分类' : '未分类'}
                        </option>
                        {Array.from(new Set([...(stored ?? []), doc.category]))
                          .filter((c) => c && c !== '未分类')
                          .map((c) => (
                            <option key={c} value={c}>
                              {c}
                            </option>
                          ))}
                      </select>
                    </label>
                    {inlineCategory === undefined && (
                      <button type="button" disabled={busy} onClick={() => setInlineCategory('')}>
                        <Plus />
                        新建分类
                      </button>
                    )}
                  </div>
                  {inlineCategory !== undefined && (
                    <div className="inlineCategory">
                      <label>
                        分类名称
                        <input
                          autoFocus
                          value={inlineCategory}
                          disabled={busy}
                          maxLength={30}
                          onChange={(e) => setInlineCategory(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.nativeEvent.isComposing) return
                            if (e.key === 'Enter') {
                              e.preventDefault()
                              addCategory()
                            }
                          }}
                        />
                      </label>
                      <button type="button" disabled={busy} onClick={() => setInlineCategory(undefined)}>
                        取消新建
                      </button>
                      <button
                        type="button"
                        disabled={busy || !inlineCategory.trim()}
                        onClick={addCategory}
                      >
                        保存分类
                      </button>
                      {replies && <small>分类名称对所有坐席可见，个人回复仍仅自己可见。</small>}
                    </div>
                  )}
                </>
              )}
              {replies && (
                <>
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
                  {!guide && (
                    <label>
                      生效时间
                      <input
                        type="datetime-local"
                        name="when"
                        defaultValue={doc.starts ? localDate(doc.starts) : ''}
                      />
                    </label>
                  )}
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
              {!replies ? (
                <RichEditor
                  guide={guide}
                  value={doc.body}
                  change={(body) => select({ ...doc, body })}
                  limit={guide ? undefined : 1500}
                />
              ) : (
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
              )}
              {replies && (
                <button type="button" onClick={() => pick(true)}>
                  引用已发布文档
                </button>
              )}
              <DownloadLink
                body={doc.body}
                limit={guide ? undefined : 1500}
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
              {!guide && (
                <label className="check">
                  <input type="checkbox" name="publish" defaultChecked={doc.published} />
                  发布此版本
                </label>
              )}
              <small>
                <ClipboardList />{' '}
                {guide
                  ? doc.published
                    ? '保存后立即显示在所选终端。'
                    : '文档已隐藏，保存后可在列表开启显示。'
                  : replies
                    ? '仅供坐席使用，选用后仍需手动发送。'
                    : '按所选终端和时间公开，留空立即生效。取消勾选并保存可下线。'}
              </small>
              <EditorBar busy={busy}>
                <button className="primary" disabled={busy || inlineCategory !== undefined}>
                  保存内容
                </button>
              </EditorBar>
            </form>
            {!guide && <Preview {...doc} title={replies ? '回复预览' : doc.title} />}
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
          </div>
        </Modal>
      )}
      {confirm && (
        <Modal title="确认文档下架影响" close={() => ask(undefined)} locked={busy}>
          <p>
            当前有 {confirm.impact.active}{' '}
            条启用中的回复引用此文档，下架后用户无法打开链接。建议先替换引用。
          </p>
          {confirm.impact.titles.length > 0 && <p>共享回复 · {confirm.impact.titles.join('、')}</p>}
          <div className="actions">
            <button onClick={() => ask(undefined)}>{doc ? '返回编辑' : '取消'}</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await save(confirm.value, confirm.impact.revision)
                })
              }
            >
              确认下架
            </button>
          </div>
        </Modal>
      )}
    </div>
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
                {x.kind === 'guide' ? <GuidePreview body={x.body} /> : <RichText body={x.body} />}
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
