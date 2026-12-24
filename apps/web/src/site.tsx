import { DownloadLink } from './download-link'
import { useState } from 'react'
import { Monitor, Smartphone, ExternalLink, History, FileText, FileCheck2 } from 'lucide-react'
import { useApp, useLoad, useTask, Card, Modal, Empty, Line } from './ui'

const pages = {
  intro: '产品介绍',
  faq: '常见问题',
  contact: '联系我们',
  terms: '服务条款',
  privacy: '隐私政策',
}
export type SitePage = {
  page: string
  locale: string
  title: string
  body: string
  revision: number
  updated: number
}
type Entry = SitePage & { actor: string; published: boolean }
function inline(text: string) {
  return text.split(/(\[[^\]\n]+\]\(https?:\/\/[^\s)]+\))/gi).map((segment, i) => {
    const match = /^\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)$/i.exec(segment)
    return match ? (
      <a key={i} href={match[2]} target="_blank" rel="noopener noreferrer">
        {match[1]}
      </a>
    ) : (
      segment
    )
  })
}
// Deliberately small, non-HTML format. Preview and the public pages share a renderer.
export function RichText({ body }: { body: string }) {
  const blocks = body.replaceAll('\r', '').split(/\n{2,}/)
  return (
    <div className="reading">
      {blocks.map((v, i) => {
        const lines = v.split('\n')
        return lines.every((s) => /^[*-] /.test(s)) ? (
          <ul key={i}>
            {lines.map((s, j) => (
              <li key={j}>{inline(s.slice(2))}</li>
            ))}
          </ul>
        ) : (
          lines.map((s, j) =>
            /^#{1,3} /.test(s) ? (
              <h3 key={i + '-' + j}>{inline(s.replace(/^#{1,3} /, ''))}</h3>
            ) : (
              <p key={i + '-' + j}>{inline(s)}</p>
            ),
          )
        )
      })}
    </div>
  )
}
export function Preview({ title, body }: { title: string; body: string }) {
  const [mobile, toggle] = useState(false)
  return (
    <section className="previewPane">
      <header>
        <h3>内容预览</h3>
        <div className="actions">
          <button
            type="button"
            className="icon"
            aria-label="桌面预览"
            aria-pressed={!mobile}
            onClick={() => toggle(false)}
          >
            <Monitor />
          </button>
          <button
            type="button"
            className="icon"
            aria-label="手机预览"
            aria-pressed={mobile}
            onClick={() => toggle(true)}
          >
            <Smartphone />
          </button>
        </div>
      </header>
      <article className={mobile ? 'phonePreview' : ''}>
        <h2>{title || '页面标题'}</h2>
        <RichText body={body || '编辑后即可预览正文。'} />
      </article>
    </section>
  )
}
export function SiteEditor() {
  const { data, message } = useLoad<Entry[]>('/v1/admin/site')
  const [page, select] = useState('intro'),
    [locale, lang] = useState('zh')
  const history = (data || [])
    .filter((x) => x.page === page && x.locale === locale)
    .sort((a, b) => b.revision - a.revision)
  const current = history.find((x) => x.published)
  return (
    <div className="stack">
      <Card
        title="官网内容"
        extra={
          <a href="/" target="_blank" rel="noopener">
            查看官网 <ExternalLink />
          </a>
        }
      >
        {message}
        <div className="siteEditor">
          <div className="pageTree">
            <select aria-label="页面语言" value={locale} onChange={(e) => lang(e.target.value)}>
              <option value="zh">简体中文</option>
              <option value="en">English</option>
            </select>
            {Object.entries(pages).map(([id, title]) => (
              <button
                key={id}
                aria-current={page === id ? 'page' : undefined}
                onClick={() => select(id)}
              >
                {title}
              </button>
            ))}
            <small>套餐价格来自公开套餐。下载入口跟随校验通过的全量发布。</small>
          </div>
          {data && (
            <PageEdit
              key={page + locale}
              page={page}
              locale={locale}
              history={history}
              current={current}
            />
          )}
        </div>
      </Card>
    </div>
  )
}
function PageEdit({
  page,
  locale,
  history,
  current,
}: {
  page: string
  locale: string
  history: Entry[]
  current?: Entry
}) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [form, set] = useState({
    title: history[0]?.title || '',
    body: history[0]?.body || '',
    revision: history[0]?.revision || 0,
  })
  const [show, view] = useState(false),
    [confirm, ask] = useState(false)
  const stale = form.revision < (history[0]?.revision || 0)
  function restore(item: Entry) {
    set({ title: item.title, body: item.body, revision: history[0].revision })
    view(false)
  }
  function save(published: boolean) {
    run(async () => {
      const next = await api.request<Entry>('/v1/admin/site', { page, locale, ...form, published })
      set({ ...form, revision: next.revision })
      ask(false)
      reload()
      notify(published ? '页面已发布' : '草稿已保存，公开版本保持不变')
    })
  }
  const disabled = busy || stale || !form.title.trim() || !form.body.trim()
  return (
    <>
      <div className="stack">
        <header>
          <strong>{current ? '线上第 ' + current.revision + ' 版' : '暂未发布'}</strong>
          <button onClick={() => view(true)}>
            <History />
            历史版本
          </button>
        </header>
        <label>
          页面标题
          <input
            disabled={busy}
            value={form.title}
            maxLength={60}
            onChange={(e) => set({ ...form, title: e.target.value })}
          />
        </label>
        <label>
          正文
          <textarea
            rows={12}
            maxLength={4000}
            disabled={busy}
            value={form.body}
            onChange={(e) => set({ ...form, body: e.target.value })}
          />
        </label>
        <DownloadLink body={form.body} limit={4000} change={(body) => set({ ...form, body })} />
        <small>支持 # 小标题、- 列表和 [名称](https://…) 链接。空行分段。</small>
        {stale && (
          <div className="stale" role="alert">
            已有其他人保存新版本。请在历史版本中核对并载入。
          </div>
        )}
        <div className="actions">
          <button disabled={disabled} onClick={() => save(false)}>
            <FileText />
            保存草稿
          </button>
          <button className="primary" disabled={disabled} onClick={() => ask(true)}>
            <FileCheck2 />
            发布页面
          </button>
        </div>
      </div>
      <Preview {...form} />
      {show && (
        <Modal title="历史版本" close={() => view(false)}>
          {history.length === 0 && <Empty>暂无版本</Empty>}
          {history.map((item) => (
            <details className="entry" key={item.revision}>
              <summary>
                第 {item.revision} 版 ·{' '}
                {item === current ? '线上版本' : item.published ? '曾发布' : '草稿'} · {item.title}
              </summary>
              <small>
                {new Date(item.updated * 1000).toLocaleString()} · {item.actor}
              </small>
              <RichText body={item.body} />
              <button onClick={() => restore(item)}>载入编辑区</button>
            </details>
          ))}
        </Modal>
      )}
      {confirm && (
        <Modal title="确认发布" close={() => ask(false)} locked={busy}>
          <p>
            {form.title} · {locale === 'en' ? 'English' : '简体中文'} 将立即在官网公开。
          </p>
          <button className="primary full" disabled={disabled} onClick={() => save(true)}>
            确认发布
          </button>
        </Modal>
      )}
    </>
  )
}

const origins = {
  website: '官网',
  member: '会员中心',
  admin: '管理后台',
  api: '应用接口',
  payment: '支付回跳',
  agent: 'Agent 分发',
}
type URLs = Record<string, string>
type Settings = {
  config: { revision: number; urls: URLs }
  mail: boolean
  payment: boolean
  signing: boolean
  authority: boolean
  agents: number
  simulation: boolean
}
export function PlatformSettings() {
  const { data, message } = useLoad<Settings>('/v1/admin/settings')
  return (
    <div className="stack">
      {message}
      {data && <SettingsEditor key={data.config.revision} data={data} />}
    </div>
  )
}
function SettingsEditor({ data }: { data: Settings }) {
  const { notify, reload, api } = useApp()
  const { submit, run, busy } = useTask()
  const [draft, edit] = useState(data.config.urls)
  const [confirm, show] = useState(false)
  const diff = Object.entries(origins).filter(
    ([key]) => (draft[key] || '') !== (data.config.urls[key] || ''),
  )
  return (
    <>
      <Card title="站点与接入地址" extra={<button onClick={reload}>检查配置</button>}>
        <p className="caption">
          部署配置 · 第 {data.config.revision} 版。留空沿用统一域名。请填写 HTTPS
          源地址，不含路径。请先配置域名、证书和入口代理。保存后，新打开的网页、支付链接和安装命令会使用对应地址。
        </p>
        <form className="stack" onSubmit={submit(async () => show(true))}>
          <div className="two">
            {Object.entries(origins).map(([key, name]) => (
              <label key={key}>
                {name}
                <input
                  type="url"
                  name={key}
                  placeholder={location.origin}
                  value={draft[key] || ''}
                  onChange={(e) => edit({ ...draft, [key]: e.target.value.trim() })}
                />
              </label>
            ))}
          </div>
          <button className="primary" disabled={busy || !diff.length}>
            预览 {diff.length} 项变更
          </button>
        </form>
      </Card>
      <Card
        title="部署状态"
        extra={<span className="pill">{data.simulation ? '本地演练' : '正式环境'}</span>}
      >
        <p className="caption">密钥和服务凭证由部署环境管理，后台只检查就绪状态。</p>
        {(
          [
            ['邮件与通知', data.mail],
            ['支付通道', data.payment],
            ['版本签名', data.signing],
            ['证书服务', data.authority],
            ['Agent 分发', data.agents > 0],
          ] as [string, boolean][]
        ).map(([k, on]) => (
          <Line key={k} label={k}>
            <span className={on ? 'pill' : 'pill warn'}>{on ? '已就绪' : '未就绪'}</span>
          </Line>
        ))}
      </Card>
      {confirm && (
        <Modal locked={busy} title="地址变更" close={() => show(false)}>
          <div className="stack">
            {diff.map(([k, v]) => (
              <div key={k} className="impact">
                <strong>{v}</strong>
                <p>
                  {data.config.urls[k] || '统一域名'} → {draft[k] || '统一域名'}
                </p>
              </div>
            ))}
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/settings', {
                    revision: data.config.revision,
                    urls: draft,
                  })
                  show(false)
                  notify('已保存部署配置')
                  reload()
                })
              }
            >
              保存配置
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}
