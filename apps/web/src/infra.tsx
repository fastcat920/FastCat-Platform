import { VersionDesk, platforms as platformNames } from './version-desk'
import { useState } from 'react'
import { CloudUpload, ShieldCheck, Check } from 'lucide-react'
import { describe, Fault } from './api'
import type { Publication, Registry } from './contracts'
import { Card, Empty, Line, Modal, now, useApp, useLoad, useTask } from './ui'
import './infra.css'

export const topics: Record<string, string> = {
  agent: '主机状态异常',
  line: '线路不可用',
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
  return config ? <RemoteConfig /> : <VersionDesk />
}
function RemoteConfig() {
  const { data: r, message } = useLoad<Registry>('/v1/admin/releases')
  const [open, show] = useState(false)
  if (!r || message) return message
  if (!r.enabled)
    return (
      <Card title="尚未配置发布公钥">
        <p>服务端需要设置 FCP_OSS_BOOTSTRAP，使用与六端一致的公开引导文件。</p>
      </Card>
    )
  const latest = r.entries[0]
  const active = r.serving && latest && latest.expires > now()
  return (
    <div className="stack">
      <Card
        title="远程配置"
        extra={
          <button className="primary" onClick={() => show(true)}>
            <CloudUpload />
            发布配置
          </button>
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
        {latest && <Review data={latest} />}
      </Card>
      <Card title="发布记录" extra={<span className="caption">最近 30 次</span>}>
        {!latest && <Empty>暂无发布记录</Empty>}
        {r.entries.map((p) => (
          <details key={p.revision} className="entry">
            <summary>
              修订 {p.revision} · {date(p.published)} · {p.releases.length} 个更新平台
            </summary>
            <Review data={p} />
          </details>
        ))}
      </Card>
      {open && <Issue registry={r} close={() => show(false)} />}
    </div>
  )
}
