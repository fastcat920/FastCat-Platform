import { LineEditor } from './network'
import { modes } from './pools'
import { useEffect, useState } from 'react'
import { Plus, ArrowRight, CheckCircle2, Clock, AlertTriangle } from 'lucide-react'
import { at, Card, Empty, field, Modal, useApp, useLoad, useTask } from './ui'
import { key } from './api'
import type {
  Machine,
  FrontPool,
  EgressPolicy,
  BatchRoutesPlan,
  NetworkInventory,
  RouteInput,
  RouteJob,
  RoutePlan,
  RouteNode,
  ManagedLine,
} from './contracts'
import { roles } from './enrollment'

const labels: Record<string, string> = {
  tunnel: '加密隧道',
  direct: '直连',
  forward: '前置直转',
  active: '已部署',
  pending: '部署中',
  failed: '部署失败',
  retired: '已替换',
  archived: '已归档',
  cancelled: '已取消',
  waiting: '等待服务就绪',
  public_probe: '入口握手失败，请检查域名、防火墙及云安全组',
  service_failed: '服务启动失败，请检查端口占用和服务状态',
  conflict: '线路设置已变化，请重新预览',
  plan_changed: '套餐已变化，需重新选择',
}
export function Diagram({
  plan,
  badge,
}: {
  plan: RoutePlan
  badge?: (node: RouteNode) => React.ReactNode
}) {
  const starts = plan.nodes.filter((n) => n.role === 'front')
  const paths = starts.length
    ? starts.map((n) =>
        plan.nodes.filter(
          (x) =>
            x.role === 'exit' || ((x.role === 'front' || x.role === 'tunnel') && x.branch === n.branch),
        ),
      )
    : [plan.nodes.filter((n) => n.role === 'exit')]
  return (
    <div className="managedPath" aria-label="线路预览">
      {plan.pool_name && (
        <small>
          {plan.pool_name} · {modes[plan.strategy!]} · 第 {plan.pool_version} 版
        </small>
      )}
      {paths.map((nodes, k) => (
        <div key={k} className="routeTrack">
          {nodes.map((n, i) => (
            <span key={n.id}>
              {i > 0 && <ArrowRight />}
              <span className="hop">
                <strong>
                  {roles[n.role]} · {n.name}
                </strong>
                <small>
                  {n.transport.toUpperCase()} {n.address}
                  {n.role === 'front' && plan.strategy === 'weighted' ? ' · 权重 ' + n.weight : ''}
                </small>
                {badge?.(n)}
              </span>
            </span>
          ))}
        </div>
      ))}
      {plan.policy && (
        <div className="outletPreview">
          <small>
            分流策略 · {plan.policy.name} · 第 {plan.policy.version} 版 · {plan.policy.rules.length}{' '}
            条规则
          </small>
          <div className="poolTokens">
            {plan.nodes
              .filter((n) => n.role === 'outlet')
              .map((n) => (
                <span className="hop" key={n.id}>
                  <strong>出口 · {n.name}</strong>
                  <small>TCP {n.address}</small>
                  {badge?.(n)}
                </span>
              ))}
          </div>
        </div>
      )}
    </div>
  )
}
export function RouteList({ seed, clearSeed }: { seed: string; clearSeed: () => void }) {
  const machines = useLoad<Machine[]>('/v1/admin/machines')
  const net = useLoad<NetworkInventory>('/v1/admin/network')
  const policies = useLoad<EgressPolicy[]>('/v1/admin/egress')
  const [batch, toggleBatch] = useState(false)
  const pools = useLoad<FrontPool[]>('/v1/admin/front-pools')
  const jobs = useLoad<RouteJob[]>('/v1/admin/routes')
  const { api, reload, notify } = useApp()
  const { run, busy } = useTask()
  const [edit, open] = useState<RouteJob | 'new' | undefined>(seed ? 'new' : undefined)
  const [copy, clone] = useState(false)
  const [record, inspect] = useState<RouteJob>()
  const [settings, configure] = useState<ManagedLine>()
  const [filter, search] = useState('')
  const [archive, release] = useState<{ job: RouteJob; line: ManagedLine }>()
  const [cancel, abort] = useState<RouteJob>()
  const hasPending = jobs.data?.some((j) => j.state === 'pending')
  useEffect(() => {
    if (!hasPending) return
    const id = setInterval(() => {
      if (!document.hidden) reload()
    }, 5000)
    return () => clearInterval(id)
  }, [reload, hasPending])
  if (!machines.data || !net.data || !jobs.data || !pools.data || !policies.data)
    return machines.message || net.message || jobs.message || pools.message || policies.message
  const data = net.data
  const ready = machines.data.filter((m) => !m.legacy && m.enabled && m.online)
  const list = jobs.data.filter((j) => ['pending', 'active'].includes(j.state))
  const history = jobs.data.filter((j) => !list.includes(j))
  const current = (j: RouteJob) => data.lines.find((l) => l.id === j.plan.line)
  const blocked = !ready.length || !data.plans.length
  const editable =
    record &&
    current(record)?.enabled &&
    list.some((j) => j.state === 'active' && j.plan.line === record.plan.line) &&
    !list.some((j) => j.state === 'pending' && j.plan.line === record.plan.line)
  const matches = list.filter((j) =>
    [
      current(j)?.name,
      j.plan.input.name,
      j.plan.pool_name,
      j.plan.policy?.name,
      ...j.plan.nodes.flatMap((n) => [n.name, n.address]),
    ]
      .join(' ')
      .toLowerCase()
      .includes(filter.trim().toLowerCase()),
  )
  const done = () => {
    open(undefined)
    configure(undefined)
    clone(false)
    clearSeed()
    toggleBatch(false)
    reload()
  }
  return (
    <div className="stack">
      <Card
        title="托管线路"
        extra={
          <div className="operatorActions">
            {list.some((j) => j.state === 'active') && (
              <button onClick={() => toggleBatch(true)}>批量调整</button>
            )}
            <button className="primary" disabled={blocked} onClick={() => open('new')}>
              <Plus />
              创建线路
            </button>
          </div>
        }
      >
        {blocked ? (
          <p className="caption">
            {!ready.length
              ? '先在服务器页添加一台在线服务器。原单实例线路仍可从「线路状态」管理。'
              : '请先在「套餐与定价」创建套餐。'}
          </p>
        ) : null}
        {!list.length && !blocked && <Empty>选择服务器、连接方式和授权套餐即可创建第一条线路。</Empty>}
        {(list.length > 4 || filter) && (
          <input
            type="search"
            aria-label="搜索线路"
            placeholder="搜索线路、服务器、前置组或出口策略"
            value={filter}
            onChange={(e) => search(e.target.value)}
          />
        )}
        {list.length > 0 && matches.length === 0 && <Empty>没有匹配的线路</Empty>}
        {matches.map((j) => {
          const l = current(j)
          const pending = j.state === 'pending'
          const available = !pending && l?.available
          const changing = list.some((o) => o.plan.line === j.plan.line && o.state === 'pending')
          return (
            <article
              key={j.id}
              className="operatorRow"
              aria-label={(pending ? undefined : l?.name) ?? j.plan.input.name}
            >
              <div className="routeHead">
                <strong>{pending ? j.plan.input.name : l?.name}</strong>
                <span className={available ? 'routeState' : 'routeState warn'}>
                  {pending ? <Clock /> : available ? <CheckCircle2 /> : <AlertTriangle />}
                  {pending ? '部署中' : available ? '可用' : l?.enabled ? '待恢复' : '已停用'}
                </span>
              </div>
              <Diagram plan={j.plan} />
              <div className="operatorActions">
                <small>
                  {labels[j.plan.input.mode]} · 倍率{' '}
                  {(pending ? j.plan.input.rate_bp : (l?.rate_bp ?? 10000)) / 10000} ·{' '}
                  {pending
                    ? labels[j.reason] || '等待服务就绪'
                    : (l?.plans || [])
                        .map((id) => data.plans.find((p) => p.id === id)?.name ?? id)
                        .join('、')}
                </small>
                {pending ? (
                  <button onClick={() => abort(j)}>取消部署</button>
                ) : (
                  <div className="poolTokens">
                    <button
                      disabled={blocked || !l}
                      onClick={() => {
                        clone(true)
                        open(j)
                      }}
                    >
                      复制线路
                    </button>
                    <button disabled={!l || changing} onClick={() => configure(l)}>
                      线路设置
                    </button>
                    {l && !l.enabled ? (
                      <button
                        className="danger"
                        disabled={changing}
                        onClick={() => release({ job: j, line: l })}
                      >
                        归档并释放
                      </button>
                    ) : (
                      <button disabled={!l?.enabled || changing} onClick={() => open(j)}>
                        调整线路
                      </button>
                    )}
                  </div>
                )}
              </div>
            </article>
          )
        })}
      </Card>
      {!!history.length && (
        <Card title="近期部署">
          {history.map((j) => (
            <div key={j.id} className="operatorRow">
              <strong>
                {j.plan.input.name} · {labels[j.reason === 'archived' ? 'archived' : j.state]}
              </strong>
              <span className="caption">
                {at(j.created)} ·{' '}
                {j.reason === 'archived'
                  ? labels[j.plan.input.mode]
                  : labels[j.reason] || labels[j.plan.input.mode]}
              </span>
              <button onClick={() => inspect(j)}>查看记录</button>
            </div>
          ))}
        </Card>
      )}
      {record && (
        <Modal title="部署记录" close={() => inspect(undefined)}>
          <div className="stack">
            <strong>
              {record.plan.input.name} ·{' '}
              {labels[record.reason === 'archived' ? 'archived' : record.state]}
            </strong>
            <small>
              {at(record.created)} · {labels[record.plan.input.mode]} · 倍率{' '}
              {record.plan.input.rate_bp / 10000}
            </small>
            <Diagram plan={record.plan} />
            {record.state === 'failed' && (
              <span className="danger">
                {labels[record.reason] || '该次部署未成功，请检查服务器状态。'}
              </span>
            )}
            <small>
              图中显示当时的路径。再次部署会重新分配端口，使用最新的前置组和分流策略，请在预览中核对。
            </small>
            {editable && (
              <button
                className="primary"
                disabled={blocked}
                onClick={() => {
                  inspect(undefined)
                  clone(false)
                  open(record)
                }}
              >
                复用此路径
              </button>
            )}
            <button
              disabled={blocked}
              onClick={() => {
                inspect(undefined)
                clone(true)
                open(record)
              }}
            >
              按记录新建
            </button>
          </div>
        </Modal>
      )}
      {settings && <LineEditor line={settings} data={data} close={() => configure(undefined)} />}
      {batch && (
        <BatchForm
          pools={pools.data}
          policies={policies.data}
          jobs={list}
          lines={data.lines}
          close={done}
        />
      )}
      {edit && (edit !== 'new' || !blocked) && (
        <RouteForm
          seed={seed}
          copy={copy}
          job={edit === 'new' ? undefined : edit}
          line={edit === 'new' || (copy && edit.state !== 'active') ? undefined : current(edit)}
          hosts={ready}
          pools={pools.data}
          policies={policies.data}
          data={data}
          close={done}
        />
      )}
      {archive && (
        <Modal title="归档并释放线路" locked={busy} close={() => release(undefined)}>
          <div className="stack">
            <p>
              「{archive.line.name}」已停用。确认后将释放以下 {archive.job.plan.nodes.length}{' '}
              个服务及端口，保留历史计费和部署记录。该线路将无法直接重新启用。
            </p>
            <Diagram plan={archive.job.plan} />
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/routes/' + archive.job.id + '/archive', {
                    id: archive.line.id,
                    revision: archive.line.revision,
                  })
                  release(undefined)
                  reload()
                  notify('线路已归档，相关服务将在下次心跳停止')
                })
              }
            >
              确认归档并释放
            </button>
          </div>
        </Modal>
      )}
      {cancel && (
        <Modal title="取消部署？" locked={busy} close={() => abort(undefined)}>
          <div className="stack">
            <p>将释放「{cancel.plan.input.name}」这次预留的端口，保留原有线路。</p>
            <button
              disabled={busy}
              className="primary"
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/routes/' + cancel.id + '/cancel', {})
                  abort(undefined)
                  reload()
                  notify('已取消部署')
                })
              }
            >
              确认取消部署
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}

function RouteForm({
  seed,
  copy,
  job,
  line,
  hosts,
  pools,
  policies,
  data,
  close,
}: {
  seed: string
  copy: boolean
  job?: RouteJob
  line?: ManagedLine
  hosts: Machine[]
  pools: FrontPool[]
  policies: EgressPolicy[]
  data: NetworkInventory
  close: () => void
}) {
  const old = job?.plan.input
  const { api, notify } = useApp()
  const { busy, run, submit } = useTask()
  const [token] = useState(key)
  // A periodic refresh must never advance the revision of the draft being edited.
  const [base] = useState(line)
  const [preview, set] = useState<RoutePlan>()
  const [mode, change] = useState(old?.mode ?? 'direct')
  const suitable = (id?: string) => hosts.find((h) => h.id === id)?.id ?? ''
  const [exit, pick] = useState(old || seed ? suitable(old?.exit || seed) : (hosts[0]?.id ?? ''))
  const [front, pickFront] = useState(suitable(old?.front))
  const [relay, pickRelay] = useState(suitable(old?.relay))
  const [pool, pickPool] = useState(pools.some((p) => p.id === old?.pool) ? old?.pool || '' : '')
  const [grouped, toggle] = useState(!!old?.pool && pools.length > 0)
  const needsPolicy = !!old?.policy && !policies.some((p) => p.id === old.policy)
  const group = pools.find((p) => p.id === pool)
  const groupIDs =
    group?.members.slice(0, group.strategy === 'fixed' ? 1 : undefined).map((m) => m.machine) ?? []
  const options = (...skip: string[]) =>
    hosts
      .filter((h) => !skip.includes(h.id))
      .map((h) => (
        <option key={h.id} value={h.id}>
          {h.name} · {h.address}
        </option>
      ))
  return (
    <Modal
      title={preview ? '确认线路' : copy ? '复制线路' : job ? '调整线路' : '创建线路'}
      close={close}
      locked={busy}
    >
      <form
        className="stack"
        style={preview ? { display: 'none' } : {}}
        onSubmit={submit(async (f) => {
          if (job && !copy && (!base || !line?.enabled || base.revision !== line.revision)) {
            notify('线路设置已变化，请关闭后重新打开', true)
            return
          }
          if (needsPolicy && !f.has('policy')) {
            notify('原分流策略已删除，请重新选择出口与分流方式', true)
            return
          }
          const input: RouteInput = {
            key: token,
            line: copy ? '' : (base?.id ?? ''),
            revision: copy ? 0 : (base?.revision ?? 0),
            name: field(f, 'name'),
            mode,
            exit,
            front: field(f, 'front'),
            pool: field(f, 'pool'),
            relay: field(f, 'relay'),
            policy: field(f, 'policy'),
            rate_bp: Math.round(Number(field(f, 'rate')) * 10000),
            port: Number(field(f, 'port')),
            plans: f.getAll('plan').map(String),
          }
          if (!input.plans.length) {
            notify('请选择授权套餐', true)
            return
          }
          set(await api.request<RoutePlan>('/v1/admin/routes/preview', input))
        })}
      >
        <label>
          线路名称
          <input
            name="name"
            required
            maxLength={52}
            defaultValue={
              copy
                ? (line?.name || old?.name || '').slice(0, 48) + ' 副本'
                : (line?.name ?? (seed ? hosts.find((m) => m.id === seed)?.name : undefined))
            }
            placeholder="新加坡专线"
          />
        </label>
        <label>
          连接方式
          <select value={mode} onChange={(e) => change(e.target.value)}>
            <option value="direct">直连</option>
            <option value="forward" disabled={hosts.length < 2}>
              前置直转
            </option>
            <option value="tunnel" disabled={hosts.length < 3}>
              加密隧道
            </option>
          </select>
        </label>
        <label>
          落地服务器
          <select
            required
            value={exit}
            onChange={(e) => {
              const id = e.target.value
              pick(id)
              if (front === id) pickFront('')
              if (relay === id) pickRelay('')
              if (groupIDs.includes(id)) pickPool('')
            }}
          >
            <option value="" disabled>
              请选择落地
            </option>
            {options()}
          </select>
        </label>
        {mode !== 'direct' && !!pools.length && (
          <label>
            入口类型
            <select
              value={grouped ? 'pool' : 'server'}
              onChange={(e) => {
                toggle(e.target.value === 'pool')
                pickRelay('')
              }}
            >
              <option value="server">单台前置</option>
              <option value="pool">前置组</option>
            </select>
          </label>
        )}
        {mode !== 'direct' && grouped && (
          <label>
            选择前置组
            <select
              name="pool"
              required
              value={pool}
              onChange={(e) => {
                pickPool(e.target.value)
                pickRelay('')
              }}
            >
              <option value="" disabled>
                请选择前置组
              </option>
              {pools.map((p) => (
                <option
                  key={p.id}
                  value={p.id}
                  disabled={p.members
                    .slice(0, p.strategy === 'fixed' ? 1 : undefined)
                    .some((m) => m.machine === exit)}
                >
                  {p.name} · {modes[p.strategy]}
                </option>
              ))}
            </select>
          </label>
        )}
        {mode !== 'direct' && !grouped && (
          <label>
            前置服务器
            <select
              required
              name="front"
              value={front}
              onChange={(e) => {
                pickFront(e.target.value)
                if (relay === e.target.value) pickRelay('')
              }}
            >
              <option value="" disabled>
                请选择前置
              </option>
              {options(exit)}
            </select>
          </label>
        )}
        {mode === 'tunnel' && (
          <label>
            中继服务器
            <select name="relay" required value={relay} onChange={(e) => pickRelay(e.target.value)}>
              <option value="" disabled>
                请选择中继
              </option>
              {options(exit, ...(grouped ? groupIDs : [front]))}
            </select>
            <small>前置到中继使用双向证书认证，每条支路独立配置。</small>
          </label>
        )}
        <label>
          出口与分流
          <select name="policy" defaultValue={needsPolicy ? 'missing' : old?.policy || ''}>
            {needsPolicy && (
              <option value="missing" disabled>
                原分流策略已删除，请重新选择
              </option>
            )}
            <option value="">落地直出</option>
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name} · 第 {p.version} 版
              </option>
            ))}
          </select>
          {!policies.length && <small>需要独立出口或按目标分流时，先在「出口与分流」中新建策略。</small>}
        </label>
        {hosts.length < 2 && <small>再接入一台服务器即可使用前置直转。</small>}
        <div className="two">
          <label>
            入口端口
            <input type="number" name="port" min="30000" max="49999" placeholder="自动分配" />
          </label>
          <label>
            计费倍率
            <input
              type="number"
              name="rate"
              required
              defaultValue={(base?.rate_bp ?? old?.rate_bp ?? 10000) / 10000}
              min="0.01"
              max="10"
              step="0.0001"
            />
          </label>
        </div>
        {copy ? (
          <small>
            复制路径、倍率和授权套餐，使用当前版本的前置组与分流策略，自动分配新的空闲端口。原线路保持不变。
          </small>
        ) : (
          job && (
            <small>
              {job.state !== 'active' && '复用历史路径，保留当前线路的名称、倍率和授权套餐。'}
              会先使用空闲端口验证新路径。通过后再切换，当前连接需要重连。
            </small>
          )
        )}
        <fieldset className="options">
          <legend>授权套餐</legend>
          {data.plans.map((p) => (
            <label className="check" key={p.id}>
              <input
                name="plan"
                type="checkbox"
                value={p.id}
                defaultChecked={(base?.plans ?? old?.plans ?? []).includes(p.id)}
              />
              {p.name}
            </label>
          ))}
        </fieldset>
        <button className="primary" disabled={busy}>
          预览线路
        </button>
      </form>
      {preview && (
        <div className="stack">
          <strong>
            {preview.input.name} · {labels[mode]}
          </strong>
          <Diagram plan={preview} />
          <p>
            计费倍率 {preview.input.rate_bp / 10000} ·{' '}
            {data.plans
              .filter((p) => preview.input.plans.includes(p.id))
              .map((p) => p.name)
              .join('、')}
          </p>
          <small>
            请确认各服务器的云安全组允许上方端口。面板验证入口和落地证书后才会下发，失败会撤销本次部署。
          </small>
          <button
            disabled={busy}
            className="primary"
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/routes/apply', {
                  input: preview.input,
                  digest: preview.digest,
                })
                notify('已开始部署，正在检查线路')
                close()
              })
            }
          >
            {job && !copy ? '部署新路径' : '创建并部署线路'}
          </button>
          <button disabled={busy} onClick={() => set(undefined)}>
            返回修改
          </button>
        </div>
      )}
    </Modal>
  )
}

function BatchForm({
  pools,
  policies,
  jobs,
  lines,
  close,
}: {
  pools: FrontPool[]
  policies: EgressPolicy[]
  jobs: RouteJob[]
  lines: ManagedLine[]
  close: () => void
}) {
  const { busy, submit, run } = useTask()
  const { api, notify } = useApp()
  const [token] = useState(key)
  const [kind, choose] = useState('policy')
  const [preview, show] = useState<BatchRoutesPlan>()
  const ready = jobs.filter(
    (j) =>
      j.state === 'active' &&
      !jobs.some((t) => t.state === 'pending' && t.plan.line === j.plan.line) &&
      (kind !== 'pool' || j.plan.input.mode !== 'direct'),
  )
  const items = lines.filter((l) => l.enabled && ready.some((j) => j.plan.line === l.id))
  return (
    <Modal title={preview ? '确认批量部署' : '批量调整'} close={close} locked={busy}>
      <form
        className="stack"
        style={preview ? { display: 'none' } : {}}
        onSubmit={submit(async (f) => {
          const selected = f.getAll('line').map(String)
          if (!selected.length || selected.length > 25) {
            notify('每批请选择 1 到 25 条线路', true)
            return
          }
          const input = {
            key: token,
            kind,
            target: field(f, 'target') === '@none' ? '' : field(f, 'target'),
            lines: items
              .filter((l) => selected.includes(l.id))
              .map((l) => ({ id: l.id, revision: l.revision })),
          }
          if (input.lines.length !== selected.length) {
            notify('线路状态已变化，请重新选择', true)
            return
          }
          show(await api.request<BatchRoutesPlan>('/v1/admin/routes/batch/preview', input))
        })}
      >
        <label>
          调整内容
          <select value={kind} onChange={(e) => choose(e.target.value)}>
            <option value="policy">应用分流策略</option>
            <option value="pool" disabled={!pools.length}>
              替换前置组
            </option>
            <option value="refresh">重新部署当前配置</option>
          </select>
        </label>
        {kind === 'policy' && (
          <label>
            目标策略
            <select name="target" required defaultValue="">
              <option value="" disabled>
                请选择策略
              </option>
              {policies.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} · 第 {p.version} 版
                </option>
              ))}
              <option value="@none">解除绑定，恢复落地直出</option>
            </select>
          </label>
        )}
        {kind === 'pool' && (
          <label>
            目标前置组
            <select name="target" required>
              <option value="">请选择前置组</option>
              {pools.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} · 第 {p.version} 版
                </option>
              ))}
            </select>
          </label>
        )}
        <fieldset className="options" key={kind}>
          <legend>选择线路 · 最多 25 条</legend>
          {items.map((l) => (
            <label className="check" key={l.id}>
              <input type="checkbox" name="line" value={l.id} />
              {l.name}
            </label>
          ))}
          {!items.length && <small>暂无可调整的线路。</small>}
        </fieldset>
        <small>
          部署使用最新版本的前置组和分流策略，重新分配端口并保留套餐与计费倍率。切换后需重新连接。
        </small>
        <button className="primary" disabled={busy || !items.length}>
          预览批量部署
        </button>
      </form>
      {preview && (
        <div className="stack">
          {preview.plans.map((p) => (
            <div className="operatorRow" key={p.line}>
              <strong>
                {p.input.name} · 倍率 {p.input.rate_bp / 10000}
              </strong>
              <Diagram plan={p} />
              {!p.policy && <small>落地直出</small>}
            </div>
          ))}
          <small>确认云安全组已允许列出的端口。各条线路分别检查和切换，验证失败的线路保留原配置。</small>
          <button
            className="primary"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/routes/batch/apply', {
                  input: preview.input,
                  digest: preview.digest,
                })
                notify('已提交 ' + preview.plans.length + ' 条线路')
                close()
              })
            }
          >
            确认部署 {preview.plans.length} 条线路
          </button>
          <button disabled={busy} onClick={() => show(undefined)}>
            返回修改
          </button>
        </div>
      )}
    </Modal>
  )
}
