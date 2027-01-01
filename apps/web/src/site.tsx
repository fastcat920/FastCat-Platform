import { richColors } from './rich-colors'
import Markdown from 'react-markdown'
import { useSpace, type PageKey } from './workspace'
import { useEffect, useState } from 'react'
import { Monitor, Smartphone } from 'lucide-react'
import { useApp, useLoad, useTask, Card, Modal, Line } from './ui'

export function RichText({ body }: { body: string }) {
  return (
    <div className="reading">
      <Markdown
        rehypePlugins={[richColors]}
        skipHtml
        disallowedElements={['img']}
        components={{
          a: ({ href, children }) =>
            href && /^https?:\/\//i.test(href) ? (
              <a href={href} target="_blank" rel="noopener noreferrer">
                {children}
              </a>
            ) : (
              <>{children}</>
            ),
        }}
      >
        {body}
      </Markdown>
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
const origins = {
  website: '官网',
  member: '会员中心',
  admin: '管理后台',
  api: '应用接口',
  payment: '支付回跳',
  agent: 'Agent 分发',
}
type URLs = Record<string, string>
const checks: Record<string, string> = {
  website: '确认官网和下载入口可访问',
  member: '检查会员登录、客服和站内消息链接',
  admin: '保留当前会话，另开窗口验证管理员登录',
  api: '检查客户端登录、同步以及接口代理',
  payment: '核对支付平台回跳域名和待支付订单',
  agent: '检查安装命令使用的地址和安装包下载',
}
type Settings = {
  previous?: URLs | null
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
  const { can, visit, protect } = useSpace()
  const [confirm, show] = useState<URLs>()
  const changed = (requested: URLs) =>
    Object.entries(origins).filter(([key]) => (requested[key] || '') !== (data.config.urls[key] || ''))
  const restoring = !!confirm && confirm === data.previous
  const saveDiff = changed(draft)
  useEffect(() => {
    if (!saveDiff.length) return
    protect(() => !busy && window.confirm('有未保存的修改，确定放弃并关闭？'))
    return () => protect(undefined)
  }, [saveDiff.length, busy, protect])
  const checksByPage: [string, boolean, PageKey, string][] = [
    ['邮件通知渠道', data.mail, 'mail', '邮件通知'],
    ['支付通道', data.payment, 'payments', '支付方式'],
    ['V2 配置签名', data.signing, 'config', '客户端设置'],
    ['Agent 证书服务', data.authority, 'servers', '服务器管理'],
    ['Agent 分发', data.agents > 0, 'servers', '服务器管理'],
  ]
  return (
    <>
      <Card
        title="站点与接入地址"
        extra={
          <div className="actions">
            <button onClick={reload}>检查配置</button>
            {data.previous && (
              <button
                disabled={busy || !changed(data.previous).length}
                onClick={() => show(data.previous!)}
              >
                恢复上一版
              </button>
            )}
          </div>
        }
      >
        <p className="caption">
          部署配置 · 第 {data.config.revision} 版。留空沿用统一域名。请填写 HTTPS
          源地址，不含路径。请先配置域名、证书和入口代理。保存后，新打开的网页、支付链接和安装命令会使用对应地址。
        </p>
        <form className="stack" onSubmit={submit(async () => show(draft))}>
          {(
            [
              ['用户访问', ['website', 'member']],
              ['业务服务', ['api', 'payment']],
              ['管理与运维', ['admin', 'agent']],
            ] as const
          ).map(([group, keys]) => (
            <fieldset key={group} className="originGroup">
              <legend>{group}</legend>
              <div className="two">
                {keys.map((key) => (
                  <label key={key}>
                    {origins[key]}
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
            </fieldset>
          ))}
          <button className="primary" disabled={busy || !saveDiff.length}>
            预览 {saveDiff.length} 项变更
          </button>
        </form>
      </Card>
      <Card
        title="部署状态"
        extra={<span className="pill">{data.simulation ? '本地演练' : '正式环境'}</span>}
      >
        <p className="caption">
          显示当前部署的配置状态。请在对应页面进行实际测试，密钥和证书由部署环境管理。
        </p>
        {checksByPage.map(([k, on, page, label]) => (
          <Line key={k} label={k} onClick={can(page) ? () => visit(page) : undefined}>
            {can(page) && <span className="caption">{label} · </span>}
            <span className={on ? 'pill' : 'pill warn'}>{on ? '已就绪' : '未就绪'}</span>
          </Line>
        ))}
      </Card>
      {confirm && (
        <Modal
          drawer
          locked={busy}
          title={restoring ? '恢复上一版接入地址' : '地址变更'}
          close={() => show(undefined)}
        >
          <div className="stack">
            <p className="caption">
              {restoring
                ? `将用第 ${data.config.revision - 1} 版的地址新增一版配置。请先核对域名与证书。`
                : '请先确认域名、证书和入口代理均已就绪。'}
              保存仅更新面板记录，不会修改 DNS 或反向代理。
            </p>
            {changed(confirm).map(([k, v]) => (
              <div key={k} className="impact">
                <strong>{v}</strong>
                <p>
                  {data.config.urls[k] || '统一域名'} → {confirm[k] || '统一域名'}
                </p>
                <p className="caption">{checks[k]}</p>
              </div>
            ))}
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/settings', {
                    revision: data.config.revision,
                    urls: confirm,
                  })
                  edit(confirm)
                  show(undefined)
                  notify(restoring ? '已恢复上一版接入地址' : '已保存部署配置')
                  reload()
                })
              }
            >
              {restoring ? '确认恢复地址' : '保存配置'}
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}
