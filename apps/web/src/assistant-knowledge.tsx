import { useEffect, useRef, useState } from 'react'
import { BookOpen, FolderCog, Plus, Search } from 'lucide-react'
import { SecondaryActions } from './list-tools'
import { AdminTable } from './admin-table'
import { Card, Empty, Modal, field, useApp, useLoad, useTask } from './ui'
import { timestamp } from './operators'
import { useSpace } from './workspace'
import {
  aiBase,
  AIStatus,
  FormPanel,
  References,
  RemoveAI,
  record,
  useAIFilter,
  useSaveAI,
  type Catalog,
  usable,
  type Knowledge,
  type Removal,
  type Closing,
} from './assistant-common'
import type { KnowledgeCollection, KnowledgeDocument, KnowledgeMatch } from './contracts'

const modes: Record<string, string> = { bm25: '关键词检索', semantic: '语义检索', hybrid: '混合检索' }

export function KnowledgeBase() {
  const { can } = useSpace()
  const manager = can('assistant')
  const { data, message } = useLoad<Knowledge>(aiBase + 'knowledge')
  const [selection, select] = useState('')
  const [manage, groups] = useState(false)
  const [collection, edit] = useState<{ item?: KnowledgeCollection }>()
  const [indexing, index] = useState<KnowledgeCollection>()
  const [doc, choose] = useState<{ item?: KnowledgeDocument; read?: boolean }>()
  const [qa, importQA] = useState(false)
  const [test, search] = useState(false)
  const [remove, confirm] = useState<Removal>()
  const { filter, match } = useAIFilter('标题、来源或知识库名称')
  if (!data) return message
  const { collections, documents } = data
  const byID = (id: string) => collections.find((c) => c.id === id)
  const active = byID(selection)?.id || ''
  const current = active || collections[0]?.id || ''
  const count = (id: string) => documents.filter((d) => d.collection === id).length
  const visible = documents.filter(
    (d) =>
      (!active || d.collection === active) &&
      match(
        d.enabled && !!byID(d.collection)?.enabled,
        d.name,
        d.source,
        byID(d.collection)?.name || '',
      ),
  )
  return (
    <Card
      title="知识库"
      extra={
        <div className="actions">
          <button type="button" onClick={() => search(true)}>
            <Search />
            检索测试
          </button>
          {manager &&
            (collections.length ? (
              <>
                <SecondaryActions>
                  <button type="button" onClick={() => groups(true)}>
                    <FolderCog />
                    管理知识库
                  </button>
                  <button type="button" onClick={() => importQA(true)}>
                    导入问答
                  </button>
                </SecondaryActions>
                <button type="button" className="primary" onClick={() => choose({})}>
                  <Plus />
                  添加知识
                </button>
              </>
            ) : (
              <button className="primary" onClick={() => edit({})}>
                <Plus />
                新建知识库
              </button>
            ))}
        </div>
      }
    >
      {filter(visible.length)}
      {collections.length > 0 && (
        <div className="aiToggle" role="group" aria-label="选择知识库">
          <button aria-pressed={!active} onClick={() => select('')}>
            全部知识 <span>{documents.length}</span>
          </button>
          {collections.map((c) => (
            <button key={c.id} aria-pressed={active === c.id} onClick={() => select(c.id)}>
              {c.name}
              {!c.enabled ? '（停用）' : ''} <span>{count(c.id)}</span>
            </button>
          ))}
        </div>
      )}
      {visible.length ? (
        <AdminTable
          label="知识条目"
          rowKey={(d) => d.id}
          items={visible}
          widths={{ 标题: 245, 知识库: 147, 状态: 104, 分块: 72, 更新时间: 176, 操作: 94 }}
          columns={[
            [
              '标题',
              (d) => (
                <>
                  <button className="itemName" onClick={() => choose({ item: d, read: true })}>
                    {d.name}
                  </button>
                  <small className="aiSubline">
                    修订 {d.revision}
                    {d.source && ' · ' + d.source}
                  </small>
                  {d.imported > 0 && <small>上次导入 {timestamp(d.imported)}</small>}
                </>
              ),
            ],
            ['知识库', (d) => byID(d.collection)?.name],
            [
              '状态',
              (d) =>
                byID(d.collection)?.enabled ? (
                  <AIStatus enabled={d.enabled} />
                ) : (
                  <span className="pill warn">知识库停用</span>
                ),
            ],
            [
              '分块',
              (d) =>
                byID(d.collection)?.mode === 'bm25' ? (
                  d.chunks
                ) : (
                  <>
                    {d.chunks}
                    <small>{d.enabled ? '索引 ' + d.indexed + ' / ' + d.chunks : '未启用'}</small>
                  </>
                ),
            ],
            ['更新时间', (d) => timestamp(d.updated)],
            [
              '操作',
              (d) => (
                <>
                  <button onClick={() => choose({ item: d, read: true })}>查看</button>
                  {manager && (
                    <>
                      <button onClick={() => choose({ item: d })}>编辑</button>
                      <button className="danger" onClick={() => confirm({ kind: 'document', item: d })}>
                        删除
                      </button>
                    </>
                  )}
                </>
              ),
            ],
          ]}
        />
      ) : documents.length && (!active || count(active)) ? (
        <Empty>没有匹配的知识</Empty>
      ) : (
        <div className="aiEmpty">
          <BookOpen />
          <strong>{collections.length ? '暂无知识条目' : '暂无知识库'}</strong>
          <p>
            {manager
              ? collections.length
                ? '添加文字、导入文件或批量导入问答，审核并启用后可检索。'
                : '按业务创建知识库，再添加客服可以查阅的文档和问答。'
              : '管理员启用的共享知识会显示在这里。'}
          </p>
        </div>
      )}
      {manage && (
        <Modal
          title="管理知识库"
          close={() => groups(false)}
          actions={
            <button className="primary" onClick={() => edit({})}>
              <Plus />
              新建知识库
            </button>
          }
        >
          <div className="stack">
            {collections.map((c) => (
              <div className="aiBody stack" key={c.id}>
                <div className="viewHeading">
                  <strong>
                    {c.name} · {count(c.id)} 条
                  </strong>
                  <AIStatus enabled={c.enabled} />
                </div>
                {c.description && <small>{c.description}</small>}
                <small>
                  {modes[c.mode]} · {c.auto_reply ? '允许 AI 自动接待引用' : '仅内部使用'}
                  {c.mode !== 'bm25' && (
                    <>
                      {' '}
                      · 已索引 {c.indexed} / {c.chunks} 个片段
                    </>
                  )}
                </small>
                <div className="actions">
                  <button
                    onClick={() => {
                      select(c.id)
                      groups(false)
                    }}
                  >
                    查看条目
                  </button>
                  {c.enabled && c.mode !== 'bm25' && c.indexed < c.chunks && (
                    <button className="primary" onClick={() => index(c)}>
                      建立索引
                    </button>
                  )}
                  <button onClick={() => edit({ item: c })}>编辑</button>
                  <button className="danger" onClick={() => confirm({ kind: 'collection', item: c })}>
                    删除
                  </button>
                </div>
              </div>
            ))}
          </div>
        </Modal>
      )}
      {indexing && <IndexCollection item={indexing} close={() => index(undefined)} />}
      {collection && <CollectionForm item={collection.item} close={() => edit(undefined)} />}
      {doc &&
        (doc.item ? (
          <ReadKnowledge
            item={doc.item}
            read={!!doc.read}
            lists={collections}
            close={() => choose(undefined)}
          />
        ) : (
          <DocumentForm lists={collections} selected={current} close={() => choose(undefined)} />
        ))}
      {qa && <QuestionImport lists={collections} selected={current} close={() => importQA(false)} />}
      {test && <Retrieval lists={collections} selected={active} close={() => search(false)} />}
      {remove && <RemoveAI {...remove} close={() => confirm(undefined)} />}
    </Card>
  )
}

function IndexCollection({ item, close }: Closing & { item: KnowledgeCollection }) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const stop = useRef(false)
  const [count, set] = useState(item.indexed)
  useEffect(
    () => () => {
      stop.current = true
    },
    [],
  )
  function finish() {
    close()
    reload()
  }
  return (
    <Modal title="建立索引" locked={busy} close={finish}>
      <div className="stack">
        <strong>{item.name}</strong>
        <p>仅将已启用条目的标题和待索引片段发给此库选定的向量模型。模型服务可能按用量收费。</p>
        <progress aria-label="索引进度" max={item.chunks} value={count} />
        <small>
          已索引 {count} / {item.chunks} 个片段，暂停后可继续。
        </small>
        <div className="actions">
          {busy ? (
            <button
              onClick={() => {
                stop.current = true
              }}
            >
              本批完成后暂停
            </button>
          ) : (
            <>
              <button onClick={finish}>取消</button>
              <button
                className="primary"
                onClick={() =>
                  run(async () => {
                    stop.current = false
                    do {
                      const result = await api.request<{ done: boolean; processed: number }>(
                        aiBase + 'index',
                        record(item),
                      )
                      set((n) => Math.min(n + result.processed, item.chunks))
                      if (result.done || !result.processed) {
                        notify('知识索引已更新')
                        finish()
                        return
                      }
                    } while (!stop.current)
                    finish()
                  })
                }
              >
                确认建立索引
              </button>
            </>
          )}
        </div>
      </div>
    </Modal>
  )
}

function CollectionForm({ item, close }: Closing & { item?: KnowledgeCollection }) {
  const save = useSaveAI(close)
  const [mode, setMode] = useState(item?.mode || 'bm25')
  const { data, message } = useLoad<Catalog>(mode === 'bm25' ? null : aiBase + 'catalog')
  const models = data?.models.filter((m) => m.kind === 'embedding' && usable(data, m)) || []
  return (
    <FormPanel
      title={item ? '编辑知识库' : '新建知识库'}
      disabled={mode !== 'bm25' && !models.length}
      close={close}
      submit={(f) =>
        save(
          'collections',
          {
            ...record(item),
            name: field(f, 'name'),
            description: field(f, 'description'),
            mode,
            embedding: mode === 'bm25' ? '' : field(f, 'embedding'),
            enabled: f.has('enabled'),
            auto_reply: f.has('auto_reply'),
          },
          '知识库已保存',
        )
      }
    >
      <label>
        知识库名称
        <input
          required
          name="name"
          maxLength={100}
          defaultValue={item?.name}
          placeholder="例如，会员与订单"
        />
      </label>
      <label>
        说明
        <textarea name="description" maxLength={500} defaultValue={item?.description} />
      </label>
      <label>
        检索模式
        <select value={mode} onChange={(e) => setMode(e.target.value)}>
          {Object.entries(modes).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
      </label>
      {mode !== 'bm25' &&
        (!data ? (
          message
        ) : models.length ? (
          <>
            <label>
              向量模型
              <select
                required
                name="embedding"
                defaultValue={item?.embedding || models.find((m) => m.default)?.id}
              >
                {models.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name} · {data.providers.find((p) => p.id === m.provider)?.name}
                  </option>
                ))}
              </select>
            </label>
            <small>
              保存后在「管理知识库」建立索引。检索时会把问题发给向量模型，新增或更新的内容需要补建索引。
            </small>
          </>
        ) : (
          <small>请先在「模型管理」中添加并启用向量模型。</small>
        ))}
      {mode === 'bm25' && item?.embedding && (
        <small>切回关键词检索会清除此库的向量索引，保留原文。</small>
      )}
      <label className="check">
        <input type="checkbox" name="enabled" defaultChecked={item?.enabled ?? true} />
        启用知识库
      </label>
      <small>停用后，坐席和智能体都无法检索该库的内容。</small>
      <label className="check">
        <input type="checkbox" name="auto_reply" defaultChecked={item?.auto_reply ?? false} />
        允许 AI 自动接待引用（内容将对用户公开）
      </label>
      <small>开启前请确认知识库中没有内部操作说明、密钥或用户隐私信息。</small>
    </FormPanel>
  )
}

type Lists = { lists: KnowledgeCollection[]; selected: string }
function ListChoice({ lists, selected, all = false }: Lists & { all?: boolean }) {
  return (
    <label>
      所属知识库
      <select name="collection" required={!all} defaultValue={selected}>
        {all && <option value="">全部已启用的知识库</option>}
        {lists.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
            {!c.enabled ? '（已停用）' : ''}
          </option>
        ))}
      </select>
    </label>
  )
}
function ReadKnowledge({
  item,
  read,
  lists,
  close,
}: Closing & { item: KnowledgeDocument; read: boolean; lists: KnowledgeCollection[] }) {
  const { data, message } = useLoad<KnowledgeDocument>(aiBase + 'documents/' + item.id)
  const { notify } = useApp()
  if (!data || read)
    return (
      <Modal detail="large" title="查看知识" close={close}>
        {message}
        {data && (
          <div className="stack">
            <div className="drawerLead">
              <strong>{data.name}</strong>
              <small>
                {lists.find((c) => c.id === data.collection)?.name} · {timestamp(data.updated)}
              </small>
            </div>
            <article className="aiPlain aiBody">{data.body}</article>
            <button
              type="button"
              onClick={() =>
                navigator.clipboard.writeText(data.body || '').then(
                  () => notify('已复制正文'),
                  () => notify('无法访问剪贴板，请手动复制', true),
                )
              }
            >
              复制正文
            </button>
          </div>
        )}
      </Modal>
    )
  return <DocumentForm lists={lists} selected={data.collection} item={data} close={close} />
}
function DocumentForm({
  item: d,
  close,
  lists,
  selected,
}: Closing & Lists & { item?: KnowledgeDocument }) {
  const save = useSaveAI(close)
  const { api, notify } = useApp()
  const { busy, run } = useTask()
  const [body, text] = useState(d?.body || '')
  const [name, title] = useState(d?.name || '')
  const [source, change] = useState(d?.source || '')
  const [url, site] = useState(d?.source?.startsWith('https://') ? d.source : '')
  const [repo, repository] = useState(
    d?.source?.match(/^https:\/\/github\.com\/[^/]+\/[^/]+/)?.[0] || '',
  )
  const [ref, branch] = useState('')
  const [paths, files] = useState(
    d?.source?.includes('github.com/')
      ? Array.from((d.body || '').matchAll(/^## 文件 · (.+)$/gm), (m) => m[1]).join('\n') || 'README.md'
      : 'README.md',
  )
  const [enabled, enable] = useState(d?.enabled ?? false)
  const [imported, recordImport] = useState(false)
  const prior = d?.body || ''
  const changed = !!d && (prior !== body || d.source !== source)
  const [method, pick] = useState<'text' | 'file' | 'web' | 'github'>(
    d?.source?.startsWith('https://github.com/') ? 'github' : 'text',
  )
  const [error, fail] = useState('')
  return (
    <FormPanel
      title={d ? '编辑知识' : '添加知识'}
      close={close}
      disabled={busy || !body.trim()}
      submit={(f) =>
        save(
          'documents',
          {
            ...record(d),
            collection: field(f, 'collection'),
            name,
            source,
            body,
            imported,
            enabled: f.has('enabled'),
          },
          '知识已保存',
        )
      }
    >
      <ListChoice lists={lists} selected={selected} />
      <div className="aiToggle" role="group" aria-label="内容来源">
        <button
          type="button"
          aria-pressed={method === 'text'}
          disabled={busy}
          onClick={() => pick('text')}
        >
          手动输入
        </button>
        <button
          type="button"
          aria-pressed={method === 'file'}
          disabled={busy}
          onClick={() => pick('file')}
        >
          文件导入
        </button>
        <button
          type="button"
          aria-pressed={method === 'web'}
          disabled={busy}
          onClick={() => pick('web')}
        >
          网站正文
        </button>
        <button
          type="button"
          aria-pressed={method === 'github'}
          disabled={busy}
          onClick={() => pick('github')}
        >
          GitHub 项目
        </button>
      </div>
      {method === 'github' && (
        <>
          <label>
            公开仓库地址
            <input
              disabled={busy}
              placeholder="https://github.com/owner/repo"
              value={repo}
              onChange={(e) => repository(e.target.value)}
            />
          </label>
          <label>
            分支、标签或提交号
            <input
              disabled={busy}
              placeholder="默认分支"
              value={ref}
              onChange={(e) => branch(e.target.value)}
            />
          </label>
          <label>
            文件路径
            <textarea rows={4} disabled={busy} value={paths} onChange={(e) => files(e.target.value)} />
          </label>
          <small>
            {d?.source?.includes('/tree/') && (
              <>
                已记录版本 {d.source.split('/tree/')[1]?.slice(0, 10)}
                。留空分支将重新读取默认分支，保存前请核对差异。
              </>
            )}
            每行一个文件，最多 12 个。支持 Markdown、纯文本和常用源代码。请审核内容后再启用检索。
          </small>
          <button
            type="button"
            disabled={busy || !repo.trim() || !paths.trim()}
            onClick={() =>
              run(async () => {
                const result = await api.request<{ name: string; body: string; source: string }>(
                  aiBase + 'source',
                  {
                    url: repo.trim(),
                    ref: ref.trim(),
                    paths: paths
                      .split('\n')
                      .map((p) => p.trim())
                      .filter(Boolean),
                  },
                )
                title(name || result.name.slice(0, 200))
                text(result.body)
                change(result.source)
                recordImport(true)
                enable(false)
                notify('已读取指定文件，核对正文后可启用检索')
              })
            }
          >
            {busy ? '正在读取…' : '导入并替换正文'}
          </button>
        </>
      )}
      {method === 'file' && (
        <>
          <label>
            选择文件
            <input
              type="file"
              accept=".txt,.md,.markdown,.pdf,.docx"
              disabled={busy}
              onChange={(e) => {
                const file = e.target.files?.[0]
                if (!file) return
                e.target.value = ''
                run(async () => {
                  fail('')
                  try {
                    const { extractText } = await import('./assistant-file')
                    const content = await extractText(file)
                    text(content)
                    title(name || file.name.replace(/\.[^.]+$/, ''))
                    change(file.name)
                    recordImport(true)
                    enable(false)
                    notify('已读取正文，请核对后保存')
                  } catch (e) {
                    fail(e instanceof Error ? e.message : '文件读取失败')
                  }
                })
              }}
            />
          </label>
          <small>支持 TXT、Markdown、PDF 和 DOCX，最大 8 MB。导入会替换下方正文，只保存文字。</small>
          {error && <p role="alert">{error}</p>}
        </>
      )}
      {method === 'web' && (
        <>
          <label>
            公开网址
            <input
              type="url"
              disabled={busy}
              value={url}
              onChange={(e) => site(e.target.value)}
              placeholder="https://"
            />
          </label>
          <button
            type="button"
            disabled={busy || !url.trim()}
            onClick={() =>
              run(async () => {
                const result = await api.request<{ name: string; body: string }>(aiBase + 'source', {
                  url: url.trim(),
                })
                title(name || result.name.slice(0, 200) || '网站正文')
                text(result.body)
                change(url.trim())
                recordImport(true)
                enable(false)
                notify('已提取网页正文，请核对后保存')
              })
            }
          >
            {busy ? '正在提取…' : '提取并替换正文'}
          </button>
          <small>只读取指定公开网页的静态正文。需要更新时可重新提取。</small>
        </>
      )}
      <label>
        标题
        <input
          required
          value={name}
          disabled={busy}
          onChange={(e) => title(e.target.value)}
          maxLength={200}
        />
      </label>
      <label>
        正文
        <textarea
          rows={10}
          value={body}
          required
          disabled={busy}
          maxLength={200000}
          onChange={(e) => text(e.target.value)}
        />
      </label>
      <small>
        {body.length.toLocaleString()} / 200,000 字{source ? ' · ' + source : ''}
      </small>
      {d && (
        <small>
          修订 {d.revision} · 上次保存 {timestamp(d.updated)}
        </small>
      )}
      {changed && (
        <KnowledgeDifference before={prior} after={body} prior={d?.source || ''} source={source} />
      )}
      <small>未启用的条目仅管理员可见。请核对后再允许检索，向量检索还需要更新索引。</small>
      <label className="check">
        <input
          type="checkbox"
          name="enabled"
          checked={enabled}
          onChange={(e) => enable(e.target.checked)}
        />
        启用并允许检索
      </label>
    </FormPanel>
  )
}
function KnowledgeDifference({
  before,
  after,
  prior,
  source,
}: {
  before: string
  after: string
  prior: string
  source: string
}) {
  // Compare the first changed area without quadratic work on large imported files.
  let a = 0,
    b = 0
  while (a < before.length && a < after.length && before[a] === after[a]) a++
  while (
    before.length - b > a &&
    after.length - b > a &&
    before[before.length - b - 1] === after[after.length - b - 1]
  )
    b++
  const part = (s: string) =>
    (a > 40 ? '…' : '') +
    s.slice(Math.max(0, a - 40), Math.min(s.length, a + 320)) +
    (a + 320 < s.length ? '…' : '')
  return (
    <details className="entry">
      <summary>
        查看差异 · {before.length} → {after.length} 字
      </summary>
      {prior !== source && (
        <p>
          来源 · {prior || '手动录入'} → {source || '手动录入'}
        </p>
      )}
      {before !== after && (
        <>
          <small>从第 {a + 1} 个字符开始变化。以下预览首处差异，完整内容见正文。</small>
          <p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>原文 · {part(before)}</p>
          <p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>当前 · {part(after)}</p>
          <small>相同结尾 {b} 个字符</small>
        </>
      )}
    </details>
  )
}
function QuestionImport({ lists, selected, close }: Closing & Lists) {
  const { api, reload, notify } = useApp()
  const [content, set] = useState('')
  const [format, choose] = useState('csv')
  const { busy, run } = useTask()
  return (
    <FormPanel
      close={close}
      title="导入问答"
      action="导入"
      disabled={!content.trim() || busy}
      submit={async (f) => {
        const { imported } = await api.request<{ imported: number }>(aiBase + 'import', {
          collection: field(f, 'collection'),
          format,
          content,
          enabled: f.has('enabled'),
        })
        close()
        reload()
        notify('已导入 ' + imported + ' 条问答')
      }}
    >
      <ListChoice lists={lists} selected={selected} />
      <label>
        文件格式
        <select value={format} onChange={(e) => choose(e.target.value)}>
          <option value="csv">CSV</option>
          <option value="json">JSON</option>
        </select>
      </label>
      <label>
        上传问答文件
        <input
          type="file"
          accept=".csv,.json"
          disabled={busy}
          onChange={(e) => {
            const file = e.target.files?.[0]
            if (file)
              run(async () => {
                if (file.size > 2 * 1024 * 1024) {
                  notify('文件过大，请分批导入', true)
                  return
                }
                const t = await file.text()
                if (t.length > 500000) {
                  notify('每次最多导入 50 万字', true)
                  return
                }
                choose(file.name.toLowerCase().endsWith('.json') ? 'json' : 'csv')
                set(t)
              })
          }}
        />
      </label>
      <label>
        问答内容
        <textarea
          required
          value={content}
          rows={10}
          disabled={busy}
          maxLength={500000}
          onChange={(e) => set(e.target.value)}
          placeholder={
            format === 'csv'
              ? 'question,answer,category\n如何续费,前往商店选择套餐,会员'
              : '[{"question":"如何续费","answer":"前往商店选择套餐","category":"会员"}]'
          }
        />
      </label>
      <small>
        每次导入 1 至 100 条，question 和 answer 必填，category 可选。任一条格式有误时整批取消。
      </small>
      <label className="check">
        <input name="enabled" type="checkbox" />
        已核对本批问答，导入后启用
      </label>
    </FormPanel>
  )
}
function Retrieval({ lists, selected, close }: Closing & Lists) {
  const { api } = useApp()
  const { busy, submit } = useTask()
  const [hits, show] = useState<KnowledgeMatch[]>()
  return (
    <Modal title="检索测试" close={close} locked={busy}>
      <div className="stack">
        <form
          className="stack"
          onChange={() => show(undefined)}
          onSubmit={submit(async (f) => {
            show(
              await api.request<KnowledgeMatch[]>(aiBase + 'retrieve', {
                collection: field(f, 'collection'),
                question: field(f, 'question'),
                limit: Number(field(f, 'limit')),
                mode: field(f, 'mode') || 'bm25',
              }),
            )
          })}
        >
          <ListChoice lists={lists.filter((c) => c.enabled)} selected={selected} all />
          <label>
            测试问题
            <input required name="question" maxLength={1000} />
          </label>
          <label>
            返回条数
            <input name="limit" required type="number" min={1} max={20} defaultValue={5} />
          </label>
          {lists.some((c) => c.enabled && c.mode !== 'bm25') ? (
            <>
              <label>
                检索方式
                <select name="mode" defaultValue="bm25">
                  <option value="bm25">仅关键词检索</option>
                  <option value="configured">按知识库设置检索</option>
                </select>
              </label>
              <small>按知识库设置检索时，语义和混合检索会把测试问题发送给对应的向量模型。</small>
            </>
          ) : (
            <small>关键词检索 · BM25，仅读取已启用的内容，不会调用外部模型。</small>
          )}
          <button className="primary" disabled={busy} type="submit">
            检索
          </button>
        </form>
        {hits &&
          (hits.length ? (
            <>
              <strong>命中 {hits.length} 个片段</strong>
              <References items={hits} />
            </>
          ) : (
            <Empty>没有相关知识</Empty>
          ))}
      </div>
    </Modal>
  )
}
