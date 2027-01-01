import { RuleLibrary } from './rule-library'
import { Discovery } from './discovery'
import { ClientFeatures } from './client-features'
import { VersionDesk, platforms as platformNames } from './version-desk'
import { useHistorySearch } from './history-search'
import { useSpace } from './workspace'
import { useState, lazy, Suspense } from 'react'
const CloudTargets = lazy(() => import('./cloud/CloudPage'))
import { CloudUpload, ShieldCheck, Check } from 'lucide-react'
import { describe, Fault } from './api'
import type { Publication, Registry } from './contracts'
import { Card, Empty, Line, Modal, now, useApp, useLoad, useTask } from './ui'
import './infra.css'

export const topics: Record<string, string> = {
  agent: '主机状态异常',
  line: '节点不可用',
  exit: '共享落地故障',
  entry: '部分入口异常',
  resource: '资源使用异常',
  cloud: '云资源异常',
  gtm: '云端 GTM 异常',
  route_gtm: '节点 GTM 探测失败',
  certificate: '证书异常',
  expiry: '资源到期',
  budget: '超出月预算',
  configuration: '客户端配置即将到期或已过期',
  delivery: '通知发送失败',
  stalled: '任务长时间未完成',
  provision: '需要核对创建结果',
}
const date = (v: number) =>
  v ? new Date(v * 1000).toLocaleString('zh-CN', { hour12: false }) : '未设置'
function Review({ data: p }: { data: Publication }) {
  return (
    <div className="reviewBox">
      <Line label="业务 API">{p.api}</Line>
      <Line label="有效至">{date(p.expires)}</Line>
      <Line label="功能开关">
        旧版客户端注册默认值：{p.registration ? '开放' : '关闭'} · {p.support ? '客服开启' : '客服关闭'}{' '}
        · {p.latency === 'icon' ? '延迟图标' : '延迟数值'}
      </Line>
      {p.releases.map((r) => (
        <article className="entry" key={r.platform}>
          <b>
            {platformNames[r.platform]} {r.version} ({r.build})
          </b>
          <p>{r.artifacts.join('、')}</p>
          <p>
            发布 {r.rollout_bps / 100}%{' '}
            {r.required_below ? ' · 构建号低于 ' + r.required_below + ' 需更新' : ''}
          </p>
        </article>
      ))}
      <p className="caption">文档摘要</p>
      <code>{p.digest}</code>
    </div>
  )
}
function Issue({ registry, close }: { registry: Registry; close: () => void }) {
  const { api, reload, notify } = useApp()
  const { submit, busy, run } = useTask()
  const [error, fail] = useState('')
  const [staged, stage] = useState<{ p: Publication; previous: number; document: string }>()
  return (
    <Modal title={staged ? '确认发布配置' : '验证签名文件'} locked={busy} close={close}>
      {!staged ? (
        <form
          className="stack"
          onSubmit={submit(async (f) => {
            fail('')
            try {
              const file = f.get('signed')
              if (!(file instanceof File) || !file.size || file.size > 262144)
                throw new Fault('invalid_input')
              const document = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
              const previous = registry.current
              const p = await api.request<Publication>('/v1/admin/releases/preview', {
                document,
                previous,
              })
              stage({ p, previous, document })
            } catch (e) {
              fail(describe(e))
            }
          })}
        >
          <p className="caption">
            选择离线签名后的 fastcat.json，最大 256 KiB。只上传公开配置，勿上传私钥。
          </p>
          <label>
            签名文件
            <input type="file" required accept="application/json,.json" name="signed" />
          </label>
          <button disabled={busy} className="primary">
            <ShieldCheck />
            验证并预览
          </button>
        </form>
      ) : (
        <div className="stack">
          <h3>
            {registry.deployment} · 修订 {staged.previous} → {staged.p.revision}
          </h3>
          <Review data={staged.p} />
          <p className="caption">发布后，本机配置源将提供此文件。外部 OSS 镜像需要单独同步。</p>
          <div className="actions">
            <button
              disabled={busy}
              onClick={() => {
                stage(undefined)
                fail('')
              }}
            >
              重新选择
            </button>
            <button
              disabled={busy}
              className="primary"
              onClick={() =>
                run(async () => {
                  fail('')
                  try {
                    await api.request('/v1/admin/releases', {
                      previous: staged.previous,
                      document: staged.document,
                      digest: staged.p.digest,
                    })
                    reload()
                    close()
                    notify('配置已发布')
                  } catch (e) {
                    fail(describe(e))
                  }
                })
              }
            >
              <CloudUpload />
              确认发布
            </button>
          </div>
        </div>
      )}
      {error && (
        <p className="infraError" role="alert">
          {error}
        </p>
      )}
    </Modal>
  )
}
export function Releases({ config = false }: { config?: boolean }) {
  const { target, visit } = useSpace()
  const { api } = useApp()
  const { can } = useSpace()
  const tabs = {
    basic: '基础设置',
    routing: '分流规则',
    api: 'API 地址',
    targets: 'OSS 发布目标',
    history: '发布历史',
    ...(can('legacyNodes') ? { legacy: '旧版客户端兼容' } : {}),
  }
  const tab = Object.keys(tabs).find((k) => k === target.filter) || 'basic'
  if (config && api.staff?.role !== 'manager') return <p>仅管理员可发布客户端配置。</p>
  return config ? (
    <div className="stack">
      <div className="networkTabs" role="group" aria-label="客户端配置分区">
        {Object.entries(tabs).map(([k, label]) => (
          <button key={k} aria-pressed={tab === k} onClick={() => visit('config', { filter: k })}>
            {label}
          </button>
        ))}
      </div>
      {tab === 'basic' && (
        <>
          <ClientFeatures />
          <BootstrapSettings />
        </>
      )}
      {tab === 'targets' && (
        <Suspense fallback={<p>正在加载发布目标…</p>}>
          <CloudTargets page="cloudConfig" systemTargets />
        </Suspense>
      )}
      {tab === 'routing' && <RuleLibrary />}
      {tab === 'legacy' && <LegacyClients />}
      {tab !== 'legacy' && tab !== 'basic' && tab !== 'routing' && (
        <Discovery
          key={tab}
          section={tab}
          legacy={
            tab === 'history' ? (
              <details>
                <summary>旧版配置（V1）</summary>
                <RemoteConfig />
              </details>
            ) : null
          }
        />
      )}
    </div>
  ) : (
    <VersionDesk />
  )
}
function CompareConfig({ latest }: { latest: Publication }) {
  const { api } = useApp()
  const { busy, submit } = useTask()
  const [v, show] = useState<Publication>()
  return (
    <details className="entry">
      <summary>对比镜像文件</summary>
      <form
        className="stack"
        onChange={() => show(undefined)}
        onSubmit={submit(async (f) => {
          show(undefined)
          const file = f.get('mirror')
          if (!(file instanceof File) || !file.size || file.size > 262144)
            throw new Fault('invalid_input')
          const document = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
          show(await api.request<Publication>('/v1/admin/releases/compare', { document }))
        })}
      >
        <p>可选。选择从镜像取得的公开 fastcat.json，校验签名和有效期，仅作比对。</p>
        <label>
          镜像文件
          <input required disabled={busy} name="mirror" type="file" accept=".json,application/json" />
        </label>
        <button disabled={busy}>验证并对比</button>
        {v && (
          <div className="stack" role="status">
            <strong>
              {v.digest === latest.digest ? '镜像内容与面板一致' : '镜像内容与面板不同'} · 签名有效
            </strong>
            <span>
              面板修订 {latest.revision} · 镜像修订 {v.revision}
            </span>
            <Line label="镜像 API">{v.api}</Line>
            <Line label="有效至">{date(v.expires)}</Line>
            <code>{v.digest}</code>
          </div>
        )}
      </form>
    </details>
  )
}
function ConfigHistory() {
  const h = useHistorySearch<{ revision: number; digest: string; summary: Publication }>(
    '/v1/admin/releases/config-history',
    {
      revision: ['修订', 'number'],
      api: ['面板源', 'text'],
      published: ['发布时间', 'date'],
      expires: ['失效时间', 'date'],
      digest: ['摘要', 'text'],
    },
  )
  return (
    <Card title="发布记录">
      {h.filter}
      {h.message ??
        (h.data?.length ? (
          h.data.map(({ summary: p, revision, digest }) => (
            <details key={revision} className="entry">
              <summary>
                修订 {revision} · {date(p.published)} · {p.releases.length} 个更新平台
              </summary>
              <Review data={{ ...p, revision, digest }} />
            </details>
          ))
        ) : (
          <Empty>{h.filtered ? '暂无符合条件的修订' : '暂无发布记录'}</Empty>
        ))}
      {h.pages}
    </Card>
  )
}
function BootstrapSettings() {
  const path = '/v1/admin/releases/bootstrap'
  const { api, reload, notify } = useApp()
  const { data, message } = useLoad<{ document: string; can_import: boolean }>(path)
  const { busy, run } = useTask()
  const [open, show] = useState(false)
  const [draft, set] = useState('')
  if (!data || message) return message
  const current = data.document && JSON.parse(data.document).oss
  const next = draft && JSON.parse(draft).oss
  function close() {
    set('')
    show(false)
  }
  return (
    <Card
      title="客户端引导配置（V1）"
      extra={
        <div className="actions">
          {current && (
            <button
              onClick={() => {
                const a = document.createElement('a')
                a.href = URL.createObjectURL(new Blob([data.document], { type: 'application/json' }))
                a.download = 'bootstrap.json'
                a.click()
                setTimeout(() => URL.revokeObjectURL(a.href), 1000)
              }}
            >
              导出配置
            </button>
          )}
          {data.can_import && <button onClick={() => show(true)}>导入原配置</button>}
        </div>
      }
    >
      {current ? (
        <>
          <Line label="站点标识">{current.deployment}</Line>
          <Line label="配置地址">{current.urls.join(' · ')}</Line>
        </>
      ) : (
        <p>尚未配置引导文件</p>
      )}
      {data.can_import && (
        <p className="caption">
          新站可直接导出。已有客户端请在首次发布前导入原 bootstrap.json，继续使用原签名私钥。
        </p>
      )}
      {open && (
        <Modal drawer title="导入原配置" close={close} locked={busy}>
          <p>仅导入一次。请核对站点和地址，不要上传私钥。导入后新站自动生成的签名密钥将不再适用。</p>
          <input
            type="file"
            aria-label="选择原 bootstrap.json"
            accept=".json"
            disabled={busy}
            onChange={(e) => {
              set('')
              const file = e.target.files?.[0]
              if (!file) return
              run(async () => {
                try {
                  if (file.size > 32768) throw Error()
                  const raw = await file.text()
                  const obj = JSON.parse(raw)
                  const b = obj.oss
                  if (
                    Object.keys(obj).length !== 1 ||
                    !b ||
                    Object.keys(b).sort().join() !== 'deployment,minimum,public_key,urls' ||
                    typeof b.deployment !== 'string' ||
                    !Array.isArray(b.urls) ||
                    !b.urls.every((u: unknown) => typeof u === 'string')
                  )
                    throw Error()
                  set(raw)
                } catch {
                  notify('请选择有效的公开 bootstrap.json 文件', true)
                }
              })
            }}
          />
          {next && (
            <>
              <Line label="将导入站点">{next.deployment}</Line>
              <Line label="配置地址">{next.urls.join(' · ')}</Line>
              <button
                className="primary"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    await api.request(path, { document: draft })
                    close()
                    reload()
                    notify('引导配置已导入，请使用原签名密钥发布配置')
                  })
                }
              >
                确认导入并替换
              </button>
            </>
          )}
        </Modal>
      )}
    </Card>
  )
}

function RemoteConfig() {
  const { visit, can } = useSpace()
  const link = can('versions') ? <button onClick={() => visit('versions')}>前往版本发布</button> : null
  const { data: r, message } = useLoad<Registry>('/v1/admin/releases')
  const [open, show] = useState(false)
  if (!r || message) return message
  if (!r.enabled)
    return (
      <Card title="尚未配置发布公钥" extra={link}>
        <p>客户端更新和官网下载可直接通过「版本发布」管理。</p>
        <p>服务端需要设置 FCP_OSS_BOOTSTRAP，使用与六端一致的公开引导文件。</p>
      </Card>
    )
  const latest = r.entries[0]
  const active = r.serving && latest && latest.expires > now()
  return (
    <div className="stack">
      <Card
        title="旧版签名配置（V1）"
        extra={
          <div className="actions">
            {link}
            <button className="primary" onClick={() => show(true)}>
              <CloudUpload />
              发布配置
            </button>
          </div>
        }
      >
        <div className="infraRow">
          <div>
            <h3>{r.deployment}</h3>
            <p>Android、iOS、tvOS、macOS、Windows、Linux</p>
          </div>
          <span className={'pill ' + (active ? 'green' : 'warn')}>
            {active ? (
              <>
                <Check />
                修订 {r.current} 生效中
              </>
            ) : latest ? (
              '暂不可用'
            ) : (
              '未发布'
            )}
          </span>
        </div>
        <Line label="面板配置源">
          <code>/oss/fastcat.json</code>
        </Line>
        {latest && (
          <>
            <Line label="签名及有效期">{active ? '校验通过' : '未通过，请检查签名和有效期'}</Line>
            <Review data={latest} />
            <CompareConfig key={latest.digest} latest={latest} />
          </>
        )}
      </Card>
      <ConfigHistory />
      {open && <Issue registry={r} close={() => show(false)} />}
    </div>
  )
}

type LegacyState = {
  config: {
    revision: number
    enabled: boolean
    until: number
    gateway_urls: string[] | null
    domains: string[] | null
    member_url: string
  }
  gateway: boolean
  renderer: boolean
  nodes: number
  limit: number
  active: boolean
}
function LegacyClients() {
  const path = '/v1/admin/legacy-config'
  const { api, notify, reload } = useApp()
  const { visit } = useSpace()
  const { data, message } = useLoad<LegacyState>(path)
  const { busy, run } = useTask()
  if (!data) return <p>{message || '正在加载兼容设置…'}</p>
  const c = data.config
  const ready = data.gateway && data.renderer && data.nodes > 0
  const local = (v: number) =>
    v
      ? new Date(v * 1000 - new Date(v * 1000).getTimezoneOffset() * 60000).toISOString().slice(0, 16)
      : ''
  return (
    <Card
      title="旧版 FastCatAPP"
      extra={
        <div className="actions">
          <button onClick={() => visit('legacyNodes')}>管理旧版节点</button>
          <button onClick={() => visit('cloudConfig')}>自定义文件分发</button>
        </div>
      }
    >
      <Line label="客户端接口">{data.active ? '已启用' : '未启用'} · /api/v1</Line>
      <Line label="服务端配置">
        网关授权{data.gateway ? '已配置' : '未就绪'} · 订阅生成器{data.renderer ? '已加载' : '未加载'} ·
        旧版节点接入凭据 {data.nodes} 条
      </Line>
      <p>
        服务端截止时间 {date(data.limit)}
        。请先核对旧域名、设备密钥和实际订阅连通性。此处不修改新版客户端。
      </p>
      <form
        key={c.revision}
        className="stack"
        onSubmit={(event) => {
          event.preventDefault()
          const form = new FormData(event.currentTarget)
          const field = (name: string) => String(form.get(name) || '').trim()
          const list = (name: string) =>
            field(name)
              .split(/\n/)
              .map((v) => v.trim().replace(/\/+$/, ''))
              .filter(Boolean)
          const payload = {
            revision: c.revision,
            enabled: form.has('enabled'),
            until: Date.parse(field('until')) / 1000,
            member_url: field('member'),
            gateway_urls: list('gateway'),
            domains: list('domains'),
          }
          run(async () => {
            await api.request(path, payload)
            reload()
            notify('兼容设置已保存，OSS 文件未发布')
          })
        }}
      >
        <label>
          旧网关地址（每行一个 HTTPS 根地址，首行用于订阅）
          <textarea
            required
            name="gateway"
            rows={3}
            defaultValue={c.gateway_urls?.join('\n')}
            placeholder="https://gateway.example.com"
          />
        </label>
        <label>
          旧业务 API 地址（每行一个 HTTPS 根地址）
          <textarea
            required
            name="domains"
            rows={3}
            defaultValue={c.domains?.join('\n')}
            placeholder="https://api.example.com"
          />
        </label>
        <label>
          购买与续费会员中心
          <input required name="member" type="url" defaultValue={c.member_url} />
        </label>
        <label>
          兼容截止时间（本地时间）
          <input required type="datetime-local" name="until" defaultValue={local(c.until)} />
        </label>
        <label>
          <input type="checkbox" name="enabled" disabled={!ready} defaultChecked={c.enabled && ready} />
          启用旧版客户端接口
        </label>
        <p>
          保存后接口设置立即生效。需更新 OSS
          时，打开自定义文件分发，在原方案的表单中选择「填入旧版兼容地址」，核对加密、签名和目标后发布。
        </p>
        <button className="primary" disabled={busy}>
          保存兼容设置
        </button>
      </form>
    </Card>
  )
}
