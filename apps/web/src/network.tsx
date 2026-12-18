import { useState } from 'react'
import { roles } from './enrollment'
import { ArrowRight, Plus, Server, CheckCircle2, TriangleAlert } from 'lucide-react'
import { bytes, at, Card, Empty, field, Line, Modal, useApp, useLoad, useTask } from './ui'
import { Fault } from './api'
import type {
  FleetMember,
  OperationalCounts,
  PathHealth,
  ManagedLine,
  NetworkInventory,
  DeploymentRevision,
  ReleasePreview,
  Invitation,
  Deployment,
  LineSettings,
  Provision,
  Path,
} from './contracts'
import { RemoveLegacy, type LegacyTarget } from './legacy-removal'
import './management.css'

const states: Record<string, string> = {
  offline: '离线',
  pending: '待应用',
  healthy: '正常',
  stale: '状态过期',
  mismatch: '版本不符',
  disabled: '已停用',
  ready: '正常',
  unbound: '未绑定',
  unhealthy: '异常',
  unconfirmed: '待确认',
  revision: '需确认版本',
  ok: '正常',
}
const roleLabel = (r: string) => roles[r] || r || '独立实例'
type Close = { close: () => void }
type Editor =
  | { kind: 'front' | 'quick' | 'new' | 'ticket' }
  | { kind: 'line' | 'path'; line: ManagedLine }
  | { kind: 'host'; host: FleetMember }
  | { kind: 'remove'; target: LegacyTarget }
function State({ ok, caption }: { ok: boolean; caption: string }) {
  return (
    <span className={'routeState ' + (ok ? '' : 'warn')}>
      {ok ? <CheckCircle2 /> : <TriangleAlert />}
      {caption}
    </span>
  )
}
export function Fleet() {
  const fleet = useLoad<FleetMember[]>('/v1/admin/fleet')
  const paths = useLoad<PathHealth[]>('/v1/admin/paths')
  const counts = useLoad<OperationalCounts>('/v1/admin/operational-counts')
  const v = counts.data
  const inventory = useLoad<NetworkInventory>('/v1/admin/network')
  const [edit, open] = useState<Editor>()
  const data = inventory.data,
    hosts = fleet.data ?? []
  const close = () => open(undefined)
  const sources = (paths.data ?? [])
    .filter((p) => hosts.some((h) => h.id === p.hops[0]?.agent))
    .filter((p) => p.available && p.hops.length === 1 && p.hops[0]?.role === 'exit')
  const [filter, find] = useState('')
  const lines =
    data?.lines.filter((l) =>
      (l.id + ' ' + l.name + ' ' + l.address).toLowerCase().includes(filter.trim().toLowerCase()),
    ) ?? []
  return (
    <div className="stack">
      {data?.enrollment && (
        <Card
          title="原单实例部署"
          extra={
            <div className="actions">
              <button
                className="primary"
                disabled={!data.plans.length}
                onClick={() => open({ kind: 'quick' })}
              >
                <Plus />
                一键创建落地
              </button>
              <button disabled={!data.plans.length} onClick={() => open({ kind: 'front' })}>
                <Plus />
                一键创建前置
              </button>
            </div>
          }
        >
          <p className="caption">
            {data.plans.length
              ? '新线路建议在「服务器管理」中创建。这里的命令只用于旧版单实例部署。'
              : '请先在「套餐与定价」创建套餐，再创建落地节点。'}
          </p>
        </Card>
      )}
      <Card
        title="转发路径"
        extra={
          <button
            className="primary"
            onClick={() => open({ kind: 'new' })}
            disabled={!data?.plans.length || !hosts.some((x) => !x.role || x.role === 'exit')}
          >
            <Plus />
            新增线路
          </button>
        }
      >
        {counts.message ??
          (v && (
            <dl className="fleetStats">
              <div>
                <dt>可用线路</dt>
                <dd>
                  {v.available} / {v.enabled}
                </dd>
              </div>
              <div>
                <dt>待检查服务器</dt>
                <dd>
                  {v.unhealthy} / {v.hosts}
                </dd>
              </div>
              <div>
                <dt>有效设备会话</dt>
                <dd>{v.active_sessions}</dd>
              </div>
              <div>
                <dt>有效线路授权</dt>
                <dd>{v.active_grants}</dd>
              </div>
              <div>
                <dt>24 小时传输</dt>
                <dd>{bytes(v.traffic)}</dd>
              </div>
              <div>
                <dt>24 小时计费</dt>
                <dd>{bytes(v.metered)}</dd>
              </div>
            </dl>
          ))}
        {inventory.message ?? paths.message ?? (
          <>
            {data && data.lines.length > 4 && (
              <input
                aria-label="筛选线路"
                placeholder="搜索名称、编号或地址"
                value={filter}
                onChange={(e) => find(e.target.value)}
              />
            )}
            {!lines.length && (
              <Empty>{filter ? '没有匹配的线路' : '还没有线路，请在「服务器管理」中创建'}</Empty>
            )}
            {lines.map((l) => {
              const path = paths.data?.find((p) => p.line === l.id)
              const legacy = hosts.some((h) => h.id === l.agent)
              return (
                <article className="operatorRow" key={l.id} aria-label={l.name}>
                  <div className="routeHead">
                    <strong>{l.name}</strong>
                    <State
                      ok={l.available}
                      caption={!l.enabled ? '已停用' : l.available ? '可用' : '未就绪'}
                    />
                    <span className="caption">{l.rate_bp / 10000} ×</span>
                  </div>
                  <div className="caption">
                    {l.id} · {l.address} · {l.plans.length} 个套餐
                  </div>
                  <div className="routeTrack">
                    {path ? (
                      path.hops.map((h, i) => (
                        <span key={h.agent}>
                          {i > 0 && <ArrowRight aria-label="至" />}
                          <span className="hop">
                            <strong>{h.agent}</strong>
                            <small>
                              {roleLabel(h.role)} · {states[h.state] || h.state}
                            </small>
                          </span>
                        </span>
                      ))
                    ) : (
                      <span className="hop">
                        <strong>{l.agent}</strong>
                        <small>落地 · {l.available ? '直连' : '待绑定'}</small>
                      </span>
                    )}
                  </div>
                  <div className="operatorActions">
                    {path && <small>分组 {path.group}</small>}
                    {legacy ? (
                      <button onClick={() => open({ kind: 'path', line: l })}>配置路径</button>
                    ) : (
                      <small>托管路径请在服务器管理中调整</small>
                    )}
                    <button onClick={() => open({ kind: 'line', line: l })}>线路设置</button>
                    {legacy && (
                      <button
                        className="danger"
                        onClick={() => open({ kind: 'remove', target: { kind: 'line', id: l.id } })}
                      >
                        删除线路
                      </button>
                    )}
                  </div>
                  {path && (
                    <details className="hopInfo">
                      <summary>各段状态</summary>
                      {path.hops.map((h) => (
                        <Line key={h.agent} label={h.agent}>
                          已应用 {h.applied} · 目标 {h.desired} · 绑定 {h.pinned}
                        </Line>
                      ))}
                    </details>
                  )}
                </article>
              )
            })}
          </>
        )}
      </Card>
      <Card
        title="原单实例"
        extra={
          data?.enrollment ? (
            <button onClick={() => open({ kind: 'ticket' })}>
              <Plus />
              注册实例
            </button>
          ) : (
            <small className="caption">未配置签发机构</small>
          )
        }
      >
        {fleet.message ??
          (!hosts.length ? (
            <Empty>暂无实例</Empty>
          ) : (
            hosts.map((x) => (
              <article key={x.id} className="operatorRow hostRow" aria-label={x.id}>
                <div>
                  <div className="routeHead">
                    <Server />
                    <strong>{x.id}</strong>
                    <span className="caption">{roleLabel(x.role)}</span>
                  </div>
                  <div className="caption">{x.seen ? '最近上报 ' + at(x.seen) : '尚未收到状态'}</div>
                </div>
                <div>
                  <State
                    ok={x.healthy}
                    caption={
                      !x.fresh
                        ? x.seen
                          ? '离线'
                          : '待上报'
                        : x.healthy
                          ? '正常'
                          : states[x.reason] || x.reason || '异常'
                    }
                  />
                  <div className="caption">
                    已应用 {x.applied} · 目标 {x.desired}
                  </div>
                </div>
                <div className="operatorActions">
                  <button onClick={() => open({ kind: 'host', host: x })}>配置与回退</button>
                  <button
                    className="danger"
                    onClick={() => open({ kind: 'remove', target: { kind: 'agent', id: x.id } })}
                  >
                    删除实例
                  </button>
                </div>
              </article>
            ))
          ))}
      </Card>
      {data && (edit?.kind === 'quick' || edit?.kind === 'front') && (
        <QuickExit data={data} sources={edit.kind === 'front' ? sources : undefined} close={close} />
      )}
      {edit?.kind === 'ticket' && <Enroll close={close} />}
      {edit?.kind === 'remove' && <RemoveLegacy target={edit.target} close={close} />}
      {data && edit?.kind === 'new' && <NewLine close={close} data={data} hosts={hosts} />}
      {data && edit?.kind === 'line' && <LineEditor close={close} data={data} line={edit.line} />}
      {edit?.kind === 'path' && (
        <RouteEditor
          close={close}
          path={paths.data?.find((p) => p.line === edit.line.id)}
          hosts={hosts}
          line={edit.line}
        />
      )}
      {data && edit?.kind === 'host' && <HostEditor close={close} host={edit.host} lines={data.lines} />}
    </div>
  )
}
function QuickExit({
  data,
  close,
  sources,
}: Close & { data: NetworkInventory; sources?: PathHealth[] }) {
  const { api, notify, reload } = useApp()
  const { busy, submit, run } = useTask()
  const [issued, set] = useState<Invitation & { id: string; port: number; hash: string }>()
  const [draft, change] = useState('{"policies":{"直连":{"default":"direct","rules":[]}}}')
  const [chosen, pick] = useState<string[]>([])
  function done() {
    reload()
    close()
  }
  const command = issued
    ? ` (set -e; umask 077; f=$(mktemp); trap 'rm -f -- "$f"' EXIT; curl --proto '=https' -fsS -o "$f" '${location.origin}/agent-dist/install.sh'; echo "${issued.hash}  $f" | sha256sum -c -; printf '%s' '${issued.token}' | bash "$f" '${location.origin}' '${issued.port}')`
    : ''
  return (
    <Modal title={sources ? '一键创建前置' : '一键创建落地'} close={issued ? done : close} locked={busy}>
      {issued ? (
        <div className="stack">
          <p>
            在 {issued.id} 的 Linux 服务器上以 root 执行。脚本会尝试在 firewalld 或 UFW 放行 UDP{' '}
            {issued.port}。请检查云安全组，并允许访问本面板的 HTTPS 服务。
          </p>
          <p className="caption">
            命令含一次性凭证，10 分钟内有效。仅在可信终端粘贴，注意终端历史记录。
          </p>
          <textarea className="spec" rows={6} readOnly value={command} aria-label="安装命令" />
          <button
            className="primary"
            onClick={() =>
              run(async () => {
                await navigator.clipboard.writeText(command)
                notify('已复制安装命令')
              })
            }
          >
            复制安装命令
          </button>
          <button disabled={busy} onClick={done}>
            完成并刷新线路
          </button>
          <button
            disabled={busy}
            className="danger"
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/enrollments/' + issued.id + '/cancel', {
                  code: issued.token,
                })
                notify('凭证已撤销')
                done()
              })
            }
          >
            撤销凭证
          </button>
        </div>
      ) : (
        <div className="stack">
          <form
            id="quick-exit"
            className="stack"
            onSubmit={submit(async (f) => {
              const id = field(f, 'id'),
                port = Number(field(f, 'port'))
              if (!chosen.length) {
                notify('请选择授权套餐', true)
                return
              }
              if (data.lines.some((l) => l.id === id)) {
                notify('编号已使用', true)
                return
              }
              if (location.protocol !== 'https:') {
                notify('请通过 HTTPS 访问面板', true)
                return
              }
              const hash = await (await fetch('/agent-dist/sha256', { cache: 'no-store' })).text()
              if (!/^[a-f0-9]{64}$/.test(hash)) {
                notify('节点安装包尚未配置', true)
                return
              }
              const source = sources?.find((p) => p.line === field(f, 'source'))
              if (sources && !source) {
                notify('请选择可用的直连落地', true)
                return
              }
              const ticket = await api.request<Invitation>(
                sources ? '/v1/admin/quick-fronts' : '/v1/admin/quick-exits',
                {
                  id,
                  name: field(f, 'name'),
                  host: field(f, 'host'),
                  port,
                  plans: chosen,
                  rate_bp: Math.round(Number(field(f, 'rate')) * 10000),
                  ...(source
                    ? { source: source.line, revision: source.hops[0]!.pinned }
                    : { policy: JSON.parse(draft).policies['直连'] }),
                },
              )
              set({ ...ticket, id, port, hash })
            })}
          >
            <div className="two">
              <label>
                {sources ? '前置线路名称' : '节点名称'}
                <input name="name" required placeholder="香港 01" />
              </label>
              <label>
                实例与线路编号
                <input
                  name="id"
                  pattern="[a-z0-9]([a-z0-9\-]{0,46}[a-z0-9])?"
                  required
                  placeholder="hk-01"
                />
              </label>
            </div>
            <label>
              {sources ? '前置公网 IP 或域名' : '连接域名或公网 IP'}
              <input name="host" required placeholder="hk.example.com" />
            </label>
            <div className="two">
              <label>
                UDP 端口
                <input
                  name="port"
                  required
                  type="number"
                  min="1024"
                  max="65535"
                  defaultValue={sources ? 40501 : 30501}
                />
              </label>
              <label>
                流量倍率
                <input
                  name="rate"
                  type="number"
                  required
                  min="0.01"
                  max="10"
                  step="0.0001"
                  defaultValue="1"
                />
              </label>
            </div>
            {sources && (
              <label>
                目标落地（直连线路）
                <select required name="source" defaultValue="">
                  <option value="" disabled>
                    {sources.length ? '请选择落地' : '暂无可用的直连落地'}
                  </option>
                  {sources.map((p) => {
                    const line = data.lines.find((l) => l.id === p.line)
                    return (
                      <option key={p.line} value={p.line}>
                        {line?.name} · {line?.address} · {p.hops[0]?.agent}
                      </option>
                    )
                  })}
                </select>
              </label>
            )}
            <fieldset>
              <legend>授权套餐</legend>
              {data.plans.map((p) => (
                <label className="check" key={p.id}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(p.id)}
                    onChange={(e) =>
                      pick(e.target.checked ? [...chosen, p.id] : chosen.filter((id) => id !== p.id))
                    }
                  />
                  {p.name}
                </label>
              ))}
            </fieldset>
          </form>
          {!sources && <Rules source={draft} change={change} busy={busy} />}
          <p className="caption">
            {sources
              ? '前置通过 UDP 直转，复制所选线路的分流策略。安装时将更新落地配置，原线路可能短暂中断。'
              : '默认直连。可在上方添加分流规则。'}
            安装命令仅显示一次，过期后可重新生成。
          </p>
          <button type="submit" form="quick-exit" className="primary" disabled={busy || !chosen.length}>
            生成安装命令
          </button>
        </div>
      )}
    </Modal>
  )
}
function Enroll({ close }: Close) {
  const { api, notify } = useApp()
  const { submit, busy, run } = useTask()
  const [issued, set] = useState<Invitation & { id: string }>()
  return (
    <Modal title="注册实例" close={close} locked={busy}>
      {issued ? (
        <div className="stack">
          <p>
            请将此凭证交给 {issued.id} 的部署人员，仅显示一次，可使用至 {at(issued.expires)}。
          </p>
          <code className="code">{issued.token}</code>
          <button
            className="primary"
            onClick={() =>
              run(async () => {
                await navigator.clipboard.writeText(issued.token)
                notify('已复制凭证')
              })
            }
            disabled={busy}
          >
            复制凭证
          </button>
          <button
            className="danger"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/enrollments/' + issued.id + '/cancel', {
                  code: issued.token,
                })
                notify('凭证已撤销')
                close()
              })
            }
          >
            撤销凭证
          </button>
        </div>
      ) : (
        <form
          className="stack"
          onSubmit={submit(async (f) => {
            const id = field(f, 'id')
            const ticket = await api.request<Invitation>('/v1/admin/enrollments', {
              id,
              role: field(f, 'role'),
            })
            set({ ...ticket, id })
          })}
        >
          <label>
            实例编号
            <input
              name="id"
              pattern="[a-z0-9]([a-z0-9\-]{0,46}[a-z0-9])?"
              required
              placeholder="例如 hk-edge-01"
            />
          </label>
          <label>
            实例角色
            <select name="role" defaultValue="exit">
              {Object.entries(roles).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <p className="caption">凭证 10 分钟内可用。重新生成会让同编号的旧凭证失效。</p>
          <button className="primary" disabled={busy}>
            生成一次性凭证
          </button>
        </form>
      )}
    </Modal>
  )
}
function NewLine({ data, hosts, close }: Close & { data: NetworkInventory; hosts: FleetMember[] }) {
  const { api, notify, reload } = useApp(),
    { submit, busy } = useTask()
  const allowed = hosts.filter((h) => !h.role || h.role === 'exit')
  const [selected, select] = useState(allowed[0]?.id ?? '')
  const managed = allowed.find((h) => h.id === selected)?.role === 'exit'
  return (
    <Modal title="新增线路" close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const v: Provision = {
            line: {
              id: field(f, 'id'),
              name: field(f, 'name'),
              server_name: field(f, 'tls'),
              address: field(f, 'address'),
            },
            agent: field(f, 'agent'),
            plan: field(f, 'plan'),
          }
          if (data.lines.some((l) => l.id === v.line.id)) throw new Fault('conflict')
          await api.request('/v1/admin/lines', v)
          reload()
          close()
          notify('已添加线路，请检查路径和状态')
        })}
      >
        <label>
          线路编号
          <input name="id" pattern="[a-zA-Z0-9_\-]{1,64}" required />
        </label>
        <label>
          展示名称
          <input name="name" required />
        </label>
        <label>
          入口地址与端口
          <input name="address" required placeholder="edge.example.invalid:443" />
        </label>
        <label>
          落地证书域名
          <input
            name="tls"
            required
            key={selected}
            readOnly={managed}
            defaultValue={managed ? selected + '.exit.agents.fastcat.invalid' : ''}
            placeholder="exit.example.invalid"
          />
        </label>
        <label>
          落地实例
          <select name="agent" required value={selected} onChange={(e) => select(e.target.value)}>
            {allowed.map((x) => (
              <option key={x.id}>{x.id}</option>
            ))}
          </select>
        </label>
        <label>
          授权套餐
          <select name="plan" required>
            {data.plans.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <button className="primary" disabled={busy}>
          添加线路
        </button>
      </form>
    </Modal>
  )
}
export function LineEditor({
  line: l,
  data,
  close,
}: Close & { line: ManagedLine; data: NetworkInventory }) {
  const { api, notify, reload } = useApp(),
    { busy, submit } = useTask()
  return (
    <Modal title="线路设置" close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const v: LineSettings = {
            name: field(f, 'name'),
            plans: f.getAll('plans').map(String),
            rate_bp: Math.round(Number(field(f, 'factor')) * 10000),
            enabled: f.has('enabled'),
            revision: l.revision,
          }
          if (v.enabled && !v.plans.length) {
            notify('启用前请选择至少一个套餐', true)
            return
          }
          await api.request('/v1/admin/lines/' + l.id + '/settings', v)
          reload()
          close()
          notify('线路设置已保存')
        })}
      >
        <label>
          展示名称
          <input name="name" required defaultValue={l.name} />
        </label>
        <label>
          计费倍率
          <input
            name="factor"
            required
            type="number"
            min="0.01"
            max="10"
            step="0.0001"
            defaultValue={l.rate_bp / 10000}
          />
        </label>
        <small className="caption">倍率仅影响新授权。停用或移除套餐会撤销对应连接权限。</small>
        <fieldset className="options">
          <legend>授权套餐</legend>
          {data.plans.map((p) => (
            <label className="check" key={p.id}>
              <input type="checkbox" name="plans" value={p.id} defaultChecked={l.plans.includes(p.id)} />
              {p.name}
            </label>
          ))}
        </fieldset>
        <label className="check">
          <input type="checkbox" name="enabled" defaultChecked={l.enabled} />
          启用线路
        </label>
        <button className="primary" disabled={busy}>
          保存设置
        </button>
      </form>
    </Modal>
  )
}
function RouteEditor({
  path,
  hosts,
  line: l,
  close,
}: Close & { path?: PathHealth; hosts: FleetMember[]; line: ManagedLine }) {
  const { api, reload, notify } = useApp(),
    { submit, busy } = useTask()
  const [front, set] = useState(path?.hops.find((h) => h.role === 'front')?.agent ?? '')
  const options = (role: string) =>
    hosts
      .filter((h) => h.id !== l.agent && (h.role === role || !h.role))
      .map((x) => <option key={x.id}>{x.id}</option>)
  return (
    <Modal title="配置路径" close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const body: Path = {
            line: l.id,
            group: field(f, 'group'),
            agents: [front, front ? field(f, 'tunnel') : '', l.agent].filter(Boolean),
          }
          body.revision = l.revision
          body.targets = body.agents.map((id) => hosts.find((h) => h.id === id)?.desired ?? 0)
          await api.request('/v1/admin/paths', body)
          reload()
          close()
          notify('已绑定当前配置版本')
        })}
      >
        <label>
          线路分组
          <input
            required
            name="group"
            pattern="[a-zA-Z0-9_\-]{1,64}"
            defaultValue={path?.group ?? 'auto'}
          />
        </label>
        <label>
          前置
          <select value={front} onChange={(e) => set(e.target.value)}>
            <option value="">直连落地</option>
            {options('front')}
          </select>
        </label>
        {front && (
          <label>
            中继
            <select
              name="tunnel"
              defaultValue={path?.hops.find((h) => h.role === 'tunnel')?.agent ?? ''}
            >
              <option value="">直转</option>
              {options('tunnel')}
            </select>
          </label>
        )}
        <Line label="落地">{l.agent}</Line>
        <p className="caption">
          保存会重新绑定各段最新配置。所有实例应用成功并通过检查后，线路才会下发。
        </p>
        <button className="primary" disabled={busy}>
          确认绑定
        </button>
      </form>
    </Modal>
  )
}
function HostEditor({ host, lines, close }: Close & { host: FleetMember; lines: ManagedLine[] }) {
  const { api, notify, reload } = useApp(),
    { busy, run } = useTask()
  const { data, message } = useLoad<DeploymentRevision[]>('/v1/admin/deployments/' + host.id)
  const [edit, set] = useState<string>()
  const [draft, review] = useState<{ body: Deployment; result: ReleasePreview }>()
  const line = lines.find((l) => l.agent === host.id)
  const role = host.role || 'exit'
  const sample = {
    role,
    listen: '0.0.0.0:443',
    ...(role === 'outlet' ? {} : { probe_name: line?.server_name || '' }),
    ...(role === 'front' || role === 'tunnel'
      ? { endpoint: { address: '', ...(role === 'tunnel' ? { peer: '' } : {}) } }
      : role === 'outlet'
        ? { endpoint: { peer: '' }, policies: { default: { default: 'deny' } } }
        : { policies: line ? { [line.id]: { default: 'direct' } } : {} }),
  }
  const content = edit ?? JSON.stringify(data?.[0]?.spec ?? sample, null, 2)
  const revision = (data?.[0]?.revision ?? 0) + 1
  const change = (text: string) => {
    review(undefined)
    set(text)
  }
  return (
    <Modal title={'配置与回退 · ' + host.id} close={close} locked={busy}>
      {message ?? (
        <div className="stack">
          <label>
            配置来源
            <select
              disabled={busy}
              onChange={(e) => {
                const item = data?.find((x) => x.revision === Number(e.target.value))
                change(JSON.stringify(item?.spec ?? sample, null, 2))
              }}
            >
              {data?.map((x, i) => (
                <option key={x.revision} value={x.revision}>
                  版本 {x.revision}
                  {!i ? '（当前目标）' : ''} · {at(x.created)}
                </option>
              ))}
              <option value="0">空白模板</option>
            </select>
          </label>
          {(role === 'exit' || role === 'outlet') && (
            <Rules busy={busy} change={change} source={content} />
          )}
          <label>
            实例配置 JSON
            <textarea
              className="spec"
              readOnly={busy}
              value={content}
              onChange={(e) => change(e.target.value)}
              rows={11}
              spellCheck={false}
            />
          </label>
          {draft ? (
            <>
              <Line label={'待发布版本 ' + draft.result.revision}>
                {roleLabel(draft.result.role)} · {draft.result.listen}
              </Line>
              <p className="caption">
                已绑定线路 {draft.result.affected.join('、') || '无'}
                。发布后需重新确认受影响的路径。选择历史配置将生成新版本。
              </p>
              <button
                disabled={busy}
                className="primary"
                onClick={() =>
                  run(async () => {
                    await api.request('/v1/admin/deployments/apply', {
                      ...draft.body,
                      digest: draft.result.digest,
                    })
                    reload()
                    close()
                    notify('已下发配置，等待实例应用')
                  })
                }
              >
                确认下发
              </button>
            </>
          ) : (
            <button
              disabled={busy}
              className="primary"
              onClick={() =>
                run(async () => {
                  let spec: unknown
                  try {
                    spec = JSON.parse(content)
                  } catch {
                    throw new Fault('invalid_input')
                  }
                  const body: Deployment = { agent: host.id, revision, spec }
                  const result = await api.request<ReleasePreview>('/v1/admin/deployments/preview', body)
                  review({ body, result })
                })
              }
            >
              预览版本 {revision}
            </button>
          )}
        </div>
      )}
    </Modal>
  )
}

type Rule = {
  priority: number
  action: string
  network?: string
  domain?: string
  prefix?: string
  from?: number
  to?: number
}
function rulesFrom(source: string) {
  try {
    const spec = JSON.parse(source)
    const policies = spec?.policies
    if (!policies || typeof policies !== 'object' || Array.isArray(policies)) return
    const keys = Object.keys(policies)
    if (!keys.length) return
    for (const k of keys) {
      const p = policies[k]
      if (
        !p ||
        typeof p.default !== 'string' ||
        (p.rules != null &&
          (!Array.isArray(p.rules) ||
            !p.rules.every(
              (r: Rule) =>
                r &&
                typeof r.priority === 'number' &&
                typeof r.action === 'string' &&
                [r.domain, r.prefix, r.network].every((x) => x == null || typeof x === 'string') &&
                [r.from, r.to].every((x) => x == null || typeof x === 'number'),
            )))
      )
        return
    }
    return { spec, keys }
  } catch {
    return
  }
}
export function Rules({
  labels,
  busy,
  source,
  change,
}: {
  labels?: Record<string, string>
  busy: boolean
  source: string
  change: (s: string) => void
}) {
  const [selected, pick] = useState('')
  const [problem, show] = useState('')
  const parsed = rulesFrom(source)
  if (!parsed) return <small className="caption">在配置中填写有效的线路策略后可编辑分流规则。</small>
  const { keys, spec } = parsed
  const key = keys.includes(selected) ? selected : keys[0]!
  const policy = spec.policies[key]
  const rules: Rule[] = [...(policy.rules ?? [])].sort((a, b) => a.priority - b.priority)
  const update = (list: Rule[]) => {
    policy.rules = list
    change(JSON.stringify(spec, null, 2))
    show('')
  }
  const outlets = Object.keys(spec.outlets ?? {})
  const actions = (
    <>
      <option value="deny">拒绝</option>
      <option value="direct">{labels ? '落地直出' : '直连'}</option>
      {outlets.map((id) => (
        <option key={id} value={'exit:' + id}>
          {labels?.[id] || id}
        </option>
      ))}
    </>
  )
  const dns = typeof policy.dns === 'string' ? policy.dns : ''
  return (
    <details className="memberLog" open={labels ? true : undefined}>
      <summary>
        分流规则 · {key}（{rules.length}）
      </summary>
      <form
        className="stack"
        key={key}
        onSubmit={(e) => {
          e.preventDefault()
          const form = e.currentTarget
          const f = new FormData(form)
          const priority = Number(field(f, 'priority'))
          if (rules.some((r) => r.priority === priority)) {
            show('优先级已存在，请换一个数字。')
            return
          }
          const r: Rule = { priority, action: field(f, 'action') }
          const domain = field(f, 'domain'),
            prefix = field(f, 'prefix'),
            network = field(f, 'network'),
            from = Number(field(f, 'from')),
            to = Number(field(f, 'to'))
          if (!domain && !prefix && !network && !from) {
            show('至少指定一项匹配条件。')
            return
          }
          if (to && (!from || to < from)) {
            show('请检查端口范围。')
            return
          }
          if (domain) r.domain = domain
          if (prefix) r.prefix = prefix
          if (network) r.network = network
          if (from) r.from = from
          if (to) r.to = to
          update([...rules, r].sort((a, b) => a.priority - b.priority))
          form.reset()
        }}
      >
        {!labels && (
          <label>
            策略线路
            <select
              value={key}
              onChange={(e) => {
                pick(e.target.value)
                show('')
              }}
            >
              {keys.map((k) => (
                <option key={k}>{k}</option>
              ))}
            </select>
          </label>
        )}
        <div className="policyFields">
          <label>
            未命中时
            <select
              value={policy.default}
              disabled={busy}
              onChange={(e) => {
                policy.default = e.target.value
                update(rules)
              }}
            >
              {actions}
            </select>
          </label>
          <label>
            DNS 与端口
            <input
              value={dns}
              disabled={busy}
              placeholder="留空使用系统解析"
              onChange={(e) => {
                if (e.target.value) policy.dns = e.target.value
                else delete policy.dns
                update(rules)
              }}
            />
          </label>
        </div>
        <p className="caption">数字小的优先。多项条件需同时符合。更改仅写入草稿，需预览并确认下发。</p>
        {rules.map((r, i) => (
          <div className="ruleRow" key={i}>
            <span>
              {[
                r.priority,
                r.domain,
                r.prefix,
                r.network,
                r.from && r.from + (r.to ? '–' + r.to : ''),
                labels
                  ? r.action === 'direct'
                    ? '落地直出'
                    : r.action === 'deny'
                      ? '拒绝'
                      : labels[r.action.slice(5)] || r.action
                  : r.action,
              ]
                .filter(Boolean)
                .join(' · ')}
            </span>
            <button
              type="button"
              disabled={busy}
              onClick={() => update(rules.filter((_, n) => n !== i))}
            >
              移除
            </button>
          </div>
        ))}
        <div className="policyFields">
          <label>
            优先级
            <input name="priority" min="1" type="number" required />
          </label>
          <label>
            协议
            <select name="network">
              <option value="">全部</option>
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
            </select>
          </label>
          <label>
            出站方式
            <select name="action">{actions}</select>
          </label>
          <label>
            目标域名
            <input name="domain" placeholder="example.org" />
          </label>
          <label>
            目标网段
            <input name="prefix" placeholder="192.0.2.0/24" />
          </label>
          <label>
            起始端口
            <input name="from" type="number" min="1" max="65535" />
          </label>
          <label>
            结束端口
            <input name="to" type="number" min="1" max="65535" placeholder="可留空" />
          </label>
        </div>
        {problem && <p role="alert">{problem}</p>}
        <button disabled={busy}>加入分流草稿</button>
      </form>
    </details>
  )
}
