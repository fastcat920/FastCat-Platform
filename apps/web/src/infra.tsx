import { useEffect, useState } from 'react'
import {
  Cloud,
  CloudUpload,
  Plus,
  ShieldCheck,
  TriangleAlert,
  Clock3,
  Check,
  Server,
} from 'lucide-react'
import { describe, key, Fault } from './api'
import type {
  CloudOverview,
  Machine,
  ResourceJob,
  ResourceRequest,
  ResourceSpec,
  Publication,
  Registry,
} from './contracts'
import { Card, cents, Empty, field, Line, Modal, money, now, useApp, useLoad, useTask } from './ui'
import './infra.css'

const kinds: Record<string, [string, string, string]> = {
  host: ['主机', '主机 IP', '192.0.2.10'],
  vpc: ['专有网络', '网段', '10.0.0.0/24'],
  security_group: ['安全组', '规则集名称', 'inbound'],
  dns: ['域名解析', '解析地址', '192.0.2.10'],
  gtm: ['流量调度', '成员 IP，用英文逗号分隔', '192.0.2.10,192.0.2.11'],
  certificate: ['证书', '证书域名', 'client.example.invalid'],
  bucket: ['对象存储', '用途', 'releases'],
}
const states: Record<string, string> = {
  active: '已纳管',
  queued: '等待执行',
  checking: '核对回执',
  applying: '创建中',
  review: '人工核对',
  expired: '已过期',
  preview: '待确认',
}
const topics: Record<string, string> = {
  agent: '主机状态异常',
  line: '线路不可用',
  expiry: '资源到期',
  budget: '超出月预算',
  configuration: '客户端配置即将到期或已过期',
  delivery: '通知发送失败',
  stalled: '任务长时间未完成',
  provision: '需要核对创建结果',
}
const reason: Record<string, string> = {
  awaiting_receipt: '尚未收到回执',
  not_sent: '请求未发出',
  receipt_mismatch: '回执与报价不符',
  binding: '更新主机绑定',
  quote_expired: '报价已过期',
  quote_changed: '报价已变更',
  seal_mismatch: '任务校验失败',
}
const date = (v: number) =>
  v ? new Date(v * 1000).toLocaleString('zh-CN', { hour12: false }) : '未设置'
function AssetForm({
  simulate,
  offers = [],
  close,
}: {
  simulate: boolean
  offers?: CloudOverview['offers']
  close: () => void
}) {
  const { api, notify, reload } = useApp()
  const [provider, setProvider] = useState('manual')
  const [kind, setKind] = useState('host')
  const [op, renew] = useState(key)
  const [preview, review] = useState<ResourceJob>()
  const [error, fail] = useState('')
  const { busy, submit, run } = useTask()
  const manual = provider === 'manual'
  const managed = provider === 'managed'
  const [slot, choose] = useState(0)
  const offer = offers[slot]
  const nameIsDomain = kind === 'dns' || kind === 'gtm'
  const inspect = submit(async (f) => {
    fail('')
    try {
      const spec: ResourceSpec = {
        provider,
        kind,
        account: managed ? offer.account : field(f, 'account'),
        region: managed ? offer.region : field(f, 'region'),
        name: field(f, 'name'),
        value: field(f, 'value'),
        external: manual ? field(f, 'external') : '',
        monthly: manual ? cents(field(f, 'monthly')) : 0,
        expires: field(f, 'expires') ? Math.floor(new Date(field(f, 'expires')).getTime() / 1000) : 0,
      }
      const req: ResourceRequest = { key: op, spec }
      const j = await api.request<ResourceJob>('/v1/admin/cloud/preview', req)
      if (j.state !== 'preview') {
        reload()
        close()
        notify('申请已处理，请在清单中查看')
        return
      }
      review(j)
    } catch (e) {
      fail(describe(e))
    }
  })
  const confirm = () =>
    run(async () => {
      if (!preview) return
      fail('')
      try {
        await api.request('/v1/admin/cloud/confirm', {
          id: preview.id,
          seal: preview.seal,
          monthly: preview.spec.monthly,
        })
        reload()
        close()
        notify(manual ? '已登记现有资源' : managed ? '已提交到资源服务，请核对回执' : '模拟任务已提交')
      } catch (e) {
        fail(describe(e))
      }
    })
  return (
    <Modal title={preview ? '核对资源和月费用' : '添加资源'} locked={busy} close={close}>
      <form onSubmit={inspect} hidden={!!preview}>
        <fieldset disabled={busy} className="infraForm">
          <label>
            资源来源
            <select
              name="provider"
              value={provider}
              onChange={(e) => {
                setProvider(e.target.value)
                if (e.target.value === 'managed') setKind(offer.kind)
              }}
            >
              <option value="manual">登记现有资源</option>
              {simulate && <option value="lab">模拟云创建</option>}
              {!simulate && offers.length > 0 && <option value="managed">申请托管资源</option>}
            </select>
          </label>
          {managed ? (
            <label>
              账号、地区与报价
              <select
                value={slot}
                onChange={(e) => {
                  const index = Number(e.target.value)
                  choose(index)
                  setKind(offers[index].kind)
                }}
              >
                {offers.map((o, i) => (
                  <option key={i} value={i}>
                    {o.account} · {o.region} · {kinds[o.kind][0]} · {money(o.monthly)}/月
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <>
              <label>
                资源类型
                <select name="kind" value={kind} onChange={(e) => setKind(e.target.value)}>
                  {Object.entries(kinds).map(([k, [n]]) => (
                    <option key={k} value={k}>
                      {n}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                账号别名
                <input name="account" placeholder="team-a" maxLength={63} required />
              </label>
              <label>
                地区标识
                <input name="region" placeholder="east-1" maxLength={63} required />
              </label>
            </>
          )}
          <label className="whole">
            {nameIsDomain ? '域名' : '资源名称'}
            <input
              name="name"
              required
              maxLength={nameIsDomain ? 253 : 63}
              placeholder={nameIsDomain ? 'edge.example.invalid' : 'edge-01'}
            />
          </label>
          <label className="whole">
            {kinds[kind][1]}
            <input key={kind} name="value" required maxLength={660} placeholder={kinds[kind][2]} />
          </label>
          {manual && (
            <>
              <label>
                原资源编号
                <input required name="external" maxLength={128} />
              </label>
              <label>
                月费用（元）
                <input required name="monthly" defaultValue="0" inputMode="decimal" />
              </label>
            </>
          )}
          <label className="whole">
            到期时间{kind !== 'certificate' ? '（选填）' : ''}
            <input type="datetime-local" name="expires" required={kind === 'certificate'} />
          </label>
          <p className="caption whole">名称和地区用小写字母、数字、短横线或下划线。请勿填写账号密钥。</p>
          <button className="primary whole">预览费用</button>
        </fieldset>
      </form>
      {preview && (
        <div className="stack">
          <section className="reviewBox">
            <p>
              {kinds[kind][0]} · {preview.spec.region} · {preview.spec.account}
            </p>
            <h3>{preview.spec.name}</h3>
            <p>{preview.spec.value}</p>
            <Line label="预计月费用">{money(preview.spec.monthly)}</Line>
            {manual && <Line label="原资源编号">{preview.spec.external}</Line>}
            <Line label="到期时间">{date(preview.spec.expires)}</Line>
          </section>
          <p className="caption">
            {manual
              ? '只登记现有资源。'
              : managed
                ? '确认后将由托管资源服务执行，可能产生费用。'
                : '本地模拟，不会在云端购买资源。'}{' '}
            请在 {date(preview.deadline)} 前确认。
          </p>
          <div className="actions">
            <button
              disabled={busy}
              onClick={() => {
                review(undefined)
                renew(key())
                fail('')
              }}
            >
              返回编辑
            </button>
            <button className="primary" disabled={busy} onClick={confirm}>
              {manual ? '确认登记' : managed ? '确认申请资源' : '确认模拟创建'}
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

export function Assets() {
  const { api, notify, reload } = useApp()
  const { data: v, message } = useLoad<CloudOverview>('/v1/admin/cloud')
  const servers = useLoad<Machine[]>('/v1/admin/machines')
  const [adding, show] = useState(false)
  const [term, search] = useState('')
  const { submit, run, busy } = useTask()
  const processing = v?.items.some((x) => ['applying', 'queued', 'checking'].includes(x.state))
  useEffect(() => {
    if (!processing || adding) return
    const refresh = setInterval(() => {
      if (document.visibilityState === 'visible') reload()
    }, 3000)
    return () => clearInterval(refresh)
  }, [processing, adding, reload])
  if (!v || message) return message
  const list = v.items.filter((j) =>
    [
      j.spec.name,
      j.spec.kind,
      kinds[j.spec.kind][0],
      j.agent,
      j.spec.region,
      j.spec.account,
      j.external,
      j.spec.value,
    ]
      .join(' ')
      .toLowerCase()
      .includes(term.toLowerCase().trim()),
  )
  const perform = (path: string) =>
    run(async () => {
      await api.request('/v1/admin/' + path, {})
      reload()
    })
  const expenses = v.monthly + v.pending
  const ratio = v.budget ? expenses / v.budget : 0
  return (
    <div className="stack">
      <div className="infraSummary">
        <article>
          <Cloud />
          <span>现有资源 · 每月</span>
          <strong>{money(v.monthly)}</strong>
        </article>
        <article>
          <Clock3 />
          <span>在途成本 · 每月</span>
          <strong>{money(v.pending)}</strong>
        </article>
        <article className={ratio > 1 ? 'over' : ''}>
          <TriangleAlert />
          <span>预算占用</span>
          <strong>{v.budget ? Math.round(100 * ratio) + '%' : '未设置'}</strong>
          {v.budget > 0 && <progress value={Math.min(1, ratio)} max={1} aria-label="预算占用" />}
        </article>
      </div>
      {v.alerts.length > 0 && (
        <Card title="待处理告警" extra={<span className="caption">确认后仍跟踪至恢复</span>}>
          {v.alerts.map((a) => (
            <div key={a.id} className="infraRow">
              <span className={'pill ' + (a.level === 'critical' ? 'red' : 'warn')}>
                {a.level === 'critical' ? '严重' : '提醒'}
              </span>
              <div>
                <strong>{topics[a.kind]}</strong>
                <p>
                  {a.kind === 'budget'
                    ? money(expenses) + ' / ' + money(v.budget)
                    : v.items.find((i) => i.id === a.object)?.spec.name || a.object}{' '}
                  · {date(a.opened)}
                </p>
              </div>
              {a.acknowledged ? (
                <span className="caption">已确认</span>
              ) : (
                <button disabled={busy} onClick={() => perform('alerts/' + a.id + '/ack')}>
                  确认收到
                </button>
              )}
            </div>
          ))}
        </Card>
      )}
      <Card
        title="资源清单"
        extra={
          <button className="primary" onClick={() => show(true)}>
            <Plus />
            添加资源
          </button>
        }
      >
        <input
          aria-label="搜索资源"
          type="search"
          value={term}
          onChange={(e) => search(e.target.value)}
          placeholder="名称、地区、主机、IP 或资源编号"
        />
        {list.length === 0 ? (
          <Empty>{term ? '没有符合条件的资源' : '还没有登记资源'}</Empty>
        ) : (
          list.map((j) => (
            <details key={j.id} className="entry asset">
              <summary>
                <span className="assetMain">
                  <Server />
                  <span>
                    {j.spec.name}
                    <small>
                      {kinds[j.spec.kind][0]} · {j.spec.region} ·{' '}
                      {j.spec.provider === 'lab'
                        ? '模拟云'
                        : j.spec.provider === 'managed'
                          ? '托管服务'
                          : '手动登记'}
                    </small>
                  </span>
                </span>
                <span className={'pill ' + (j.state === 'active' ? 'green' : 'warn')}>
                  {states[j.state]}
                </span>
                <strong>{money(j.spec.monthly)}/月</strong>
              </summary>
              <div className="reviewBox">
                <Line label={kinds[j.spec.kind][1]}>{j.spec.value}</Line>
                <Line label="账号别名">{j.spec.account}</Line>
                <Line label="外部编号">{j.external || '等待回执'}</Line>
                <Line label="任务编号">{j.id}</Line>
                <Line label="到期时间">{date(j.spec.expires)}</Line>
                {j.state === 'active' && j.spec.kind === 'host' && (
                  <form
                    className="machineForm"
                    key={j.revision}
                    onSubmit={submit(async (f) => {
                      await api.request('/v1/admin/cloud/link', {
                        id: j.id,
                        revision: j.revision,
                        agent: field(f, 'agent'),
                      })
                      reload()
                      notify('主机绑定已更新')
                    })}
                  >
                    <label>
                      关联服务器
                      <select
                        name="agent"
                        defaultValue={j.agent}
                        key={j.agent + String(!!servers.data)}
                        disabled={!servers.data}
                      >
                        <option value="">不绑定服务器</option>
                        {j.agent && !servers.data?.some((m) => m.id === j.agent) && (
                          <option value={j.agent}>{j.agent} · 原绑定</option>
                        )}
                        {servers.data
                          ?.filter((m) => !m.pending_until)
                          .map((m) => {
                            const used = v.items.some(
                              (x) => x.id !== j.id && x.state === 'active' && x.agent === m.id,
                            )
                            return (
                              <option
                                key={m.id}
                                value={m.id}
                                disabled={m.id !== j.agent && (used || !m.enabled)}
                              >
                                {m.name}
                                {m.address && ' · ' + m.address}
                                {used ? ' · 已绑定' : !m.enabled ? ' · 已停用' : ''}
                              </option>
                            )
                          })}
                      </select>
                    </label>
                    {servers.message}
                    <button disabled={busy || !servers.data}>保存绑定</button>
                  </form>
                )}
                {j.state === 'review' && (
                  <button disabled={busy} onClick={() => perform('cloud/' + j.id + '/reconcile')}>
                    重新核对回执
                  </button>
                )}
              </div>
              {v.events
                .filter((x) => x.job === j.id)
                .map((e, i) => (
                  <p key={i}>
                    {date(e.at)} · {states[e.state]} {reason[e.reason] || ''}
                  </p>
                ))}
            </details>
          ))
        )}
      </Card>
      <Card
        title="通知队列"
        extra={
          <span className="caption">
            {v.notices} 等待中 · {v.failed} 失败
          </span>
        }
      >
        {v.backlog.map((n) => (
          <Line
            key={n.id}
            label={
              date(n.created) +
              ' · ' +
              (
                { message: '客服消息', alert: '资源告警', publication: '配置发布' } as Record<
                  string,
                  string
                >
              )[n.topic]
            }
          >
            <button disabled={busy} onClick={() => perform('notices/' + n.id + '/retry')}>
              重新发送
            </button>
          </Line>
        ))}
        {v.failed === 0 && <p className="caption">没有发送失败的通知</p>}
      </Card>
      {adding && <AssetForm offers={v.offers} simulate={v.simulation} close={() => show(false)} />}
    </div>
  )
}
const platformNames: Record<string, string> = {
  android: 'Android',
  ios: 'iOS',
  tvos: 'tvOS',
  macos: 'macOS',
  'macos-store': 'Mac App Store',
  windows: 'Windows',
  linux: 'Linux',
}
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
export function Releases() {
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
        title="客户端配置"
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
