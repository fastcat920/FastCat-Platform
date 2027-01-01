import { DetailSections } from './detail'

import { usePageState } from './page-state'
import { DirectNodes } from './direct-node'
import { NodeDirectory, pendingGroups, pendingFolder } from './node-directory'
import type { AccessData } from './admin-actions'
import { ChainSummary, CreateNode, Topology, type StartMode } from './chain'
import { ListFilter, RowActions, useCompactActions } from './list-tools'
import { csv, SortRecords } from './admin-actions'
import { useSpace } from './workspace'
import { PathStatus, SwitchPath, pathReady, pathNames, type SwitchSelection } from './route-paths'
import { MemberPicker } from './route-members'
import { GroupFilter, LineGroups, type GroupPanel } from './line-groups'
import type { OperationsData } from './operations'
import {
  liveIndex,
  lineStats,
  NetworkSummary,
  RouteMetrics,
  ServiceVersions,
  EntranceMetrics,
  stateLabel,
} from './monitor'
import { CheckReport, Diagnose } from './route-diagnosis'
import { modes, usesPool } from './pools'
import { useId, useState } from 'react'
import {
  ArrowRight,
  ArrowUp,
  ArrowDown,
  Trash2,
  Plus,
  CheckCircle2,
  Clock,
  AlertTriangle,
  Server,
  Network,
  LogOut,
} from 'lucide-react'
import { at, bytes, Card, Empty, field, Modal, useApp, useLoad, useTask } from './ui'
import { key } from './api'
import type {
  Machine,
  FrontPool,
  FrontMember,
  EntryTraffic,
  LineGroup,
  EgressPolicy,
  BatchRoutesPlan,
  NetworkInventory,
  RouteInput,
  RouteJob,
  RoutePlan,
  RouteNode,
  RouteVariant,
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
  gtm_probe: 'GTM 域名验证失败，请检查解析是否指向已选入口及其 UDP 端口。',
  public_probe: '入口握手失败，请检查域名、防火墙及云安全组',
  probe_authorization: '临时设备授权失败，请检查落地配置和系统时间',
  probe_transfer: '数据往返失败，请检查入口到落地的双向传输',
  probe_meter: '未收到有效的计量回执，请检查落地的磁盘与面板连接',
  service_failed: '服务启动失败，请检查端口占用和服务状态',
  conflict: '节点设置已变化，请重新预览',
  landing_incompatible: '落地服务版本或路由已改变，请重新选择',
  plan_changed: '套餐已变化，需重新选择',
}
export function Diagram({
  plan,
  badge,
  action,
}: {
  plan: RoutePlan
  action?: (path: RouteVariant) => React.ReactNode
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
  const outlets = plan.nodes.filter((n) => n.role === 'outlet')
  const fallback =
    plan.policy?.default ||
    (plan.input.outlet_pool
      ? 'pool:' + plan.input.outlet_pool
      : plan.input.outlet
        ? 'exit:' + plan.input.outlet
        : 'direct')
  const targetPool = plan.bindings?.find((b) => b.pool.id === fallback.slice(5))
  const through = outlets.find((n) =>
    fallback.startsWith('pool:')
      ? targetPool?.order.includes(n.machine)
      : n.machine === fallback.slice(5),
  )
  const egress =
    fallback === 'direct'
      ? '落地直出'
      : fallback === 'deny'
        ? '拒绝访问'
        : '独立出口 · ' + (through?.name || '待确认')
  return (
    <div className="managedPath" aria-label="线路预览">
      {plan.landing_source && <small>共用落地服务 · 独立授权和计费</small>}
      {plan.input.gtm_domain && (
        <small>
          {plan.input.managed_dns ? '平台 GTM' : '外部 GTM'} · {plan.input.gtm_domain}:{starts[0]?.port}{' '}
          · {plan.input.delivery === 'hybrid' ? '域名优先，入口地址备用' : '仅下发域名'}
        </small>
      )}
      {!!plan.input.fronts?.length && (
        <small>
          指定 {plan.input.fronts.length} 台前置 · {modes[plan.strategy!]} · 成员固定
        </small>
      )}
      {plan.entry_groups?.map((g) => (
        <small key={g.id}>
          入口组 · {g.name} · 第 {g.version} 版 · {modes[plan.strategy!]}
        </small>
      ))}
      {plan.pool_name && (
        <small>
          {plan.pool_name} · {modes[plan.strategy!]} · 第 {plan.pool_version} 版 · 跟随分组
        </small>
      )}
      {plan.bindings?.map((b) => (
        <small key={b.role + b.pool.id}>
          {b.pool.id ? (
            <>
              {roles[b.role]}组 · {b.pool.name} · {modes[b.pool.strategy]} · 第 {b.pool.version} 版
            </>
          ) : (
            <>
              指定 {b.order.length} 台落地 · {modes[b.pool.strategy]} · 成员固定
            </>
          )}
        </small>
      ))}
      {!!plan.alternates?.length && (
        <strong>
          主用路径 {(plan.rank || 0) + 1} · {plan.alternates.length} 条备用
        </strong>
      )}
      {paths.map((nodes, k) => (
        <div key={k} className="routeTrack">
          {nodes.map((n, i) => (
            <span key={n.id}>
              {i > 0 && <ArrowRight />}
              <span className="hop">
                <strong>
                  {roles[n.role]} · {n.name}
                  {n.role === 'exit' && starts.length > 1 ? '（共享）' : ''}
                </strong>
                <small>
                  {n.role === 'exit' ? 'FCP/1 · ' : n.role === 'tunnel' ? '双向 TLS · ' : ''}
                  {n.transport.toUpperCase()} {n.address}
                  {n.role === 'front' && (plan.strategy === 'weighted' || plan.strategy === 'least')
                    ? ' · 权重 ' + n.weight
                    : ''}
                </small>
                {badge?.(n)}
              </span>
            </span>
          ))}
        </div>
      ))}
      <div className="outletPreview">
        <small>
          {plan.policy
            ? '路由 · ' +
              plan.policy.name +
              ' · 第 ' +
              plan.policy.version +
              ' 版 · ' +
              plan.policy.rules.length +
              ' 条规则，未命中时' +
              egress
            : egress}
        </small>
        <div className="poolTokens">
          {outlets.map((n) => (
            <span className="hop" key={n.id}>
              <strong>出口 · {n.name}</strong>
              <small>TCP {n.address}</small>
              {badge?.(n)}
            </span>
          ))}
        </div>
      </div>
      {plan.alternates?.map((v) => (
        <details key={v.rank} className="memberLog standbyDetails">
          <summary>
            备用路径 {v.rank + 1} · {pathNames(v.nodes)}
          </summary>
          <Diagram
            plan={{ ...plan, nodes: v.nodes, rank: v.rank, alternates: undefined }}
            badge={badge}
          />
          {action?.(v)}
        </details>
      ))}
    </div>
  )
}
export function RouteList({
  seed,
  clearSeed,
  operations,
  record,
  inspect,
}: {
  operations: OperationsData
  record?: RouteJob
  inspect: (j?: RouteJob) => void
  seed: string
  clearSeed: () => void
}) {
  const { target, visit, can } = useSpace()
  const install = can('settings')
  const access = useLoad<AccessData>(can('permissions') ? '/v1/admin/access-groups' : null)
  const [adding, setAdding] = useState(false)
  const [summary, setSummary] = useState(false)
  const totals = useLoad<EntryTraffic[]>('/v1/admin/routes/traffic')
  const [id, choose] = usePageState('machine', target.filter === 'machine' ? target.account || '' : '')
  const [badOnly, problems] = usePageState('routes-badOnly', false)
  const [start, begin] = useState<StartMode>('direct')
  const [detail, expand] = useState(
    target.filter === 'policy' || target.filter === 'node' ? target.id || '' : '',
  )
  const [mode, routeMode] = usePageState('routes-mode', '')
  const [state, status] = usePageState('routes-state', '')
  const [plan, grant] = usePageState('routes-plan', '')

  const machines = operations.hosts
  const net = useLoad<NetworkInventory>('/v1/admin/network')
  const policies = useLoad<EgressPolicy[]>('/v1/admin/egress')
  const [batch, toggleBatch] = useState(false)
  const pools = operations.pools
  const folders = useLoad<LineGroup[]>('/v1/admin/line-groups')
  const [showGroups, toggleGroups] = useState<GroupPanel>()
  const pendingFolders = pendingGroups(folders.data || [])
  const compact = useCompactActions()
  const [group, byGroup] = usePageState('routes-group', '')
  const memberOf = (line: string) => folders.data?.filter((g) => g.lines.includes(line)) || []
  const jobs = operations.jobs
  const { api, reload, notify } = useApp()
  const { run, busy } = useTask()
  const [edit, open] = useState<RouteJob | 'new' | undefined>(seed ? 'new' : undefined)
  const [copy, clone] = useState(false)

  const [filter, search] = usePageState('routes-filter', '')
  const [switching, selectPath] = useState<SwitchSelection>()
  const [archive, release] = useState<{ job: RouteJob; line: ManagedLine }>()
  const [cancel, abort] = useState<RouteJob>()
  const syncing = operations.sync
  if (!machines.data || !net.data || !jobs.data || !pools.data || !policies.data)
    return machines.message || net.message || jobs.message || pools.message || policies.message
  const data = net.data
  const watches = operations.paths.data?.watches
  const live = liveIndex(machines.data, watches)
  const traffic = new Map<string, EntryTraffic[]>()
  for (const t of totals.data || []) {
    const arr = traffic.get(t.line) || []
    arr.push(t)
    traffic.set(t.line, arr)
  }
  const ready = machines.data.filter((m) => !m.legacy && m.enabled && m.online)
  const positions = new Map(data.lines.map((l, i) => [l.id, i]))
  const list = jobs.data
    .filter((j) => ['pending', 'active'].includes(j.state))
    .sort((a, b) => (positions.get(a.plan.line) ?? -1) - (positions.get(b.plan.line) ?? -1))

  const current = (j: RouteJob) => data.lines.find((l) => l.id === j.plan.line)
  const blocked = !ready.length
  const editable =
    record &&
    current(record)?.enabled &&
    list.some((j) => j.state === 'active' && j.plan.line === record.plan.line) &&
    !list.some((j) => j.state === 'pending' && j.plan.line === record.plan.line)
  const stateOf = (j: RouteJob) =>
    j.state === 'pending'
      ? '部署中'
      : !current(j)?.enabled
        ? '已停用'
        : !current(j)?.available
          ? '待恢复'
          : live.degraded(j)
            ? '部分异常'
            : '可用'
  function clientGroup(j: RouteJob) {
    if (!folders.data) return '分组信息待确认'
    const id = j.plan.line
    const published = folders.data.find((g) => g.published?.lines.includes(id))
    if (published?.published) {
      return published.version === published.published.version ? '已发布到分组' : '分组变更待发布'
    }
    return memberOf(id).some((g) => g.client_name) ? '分组待发布' : '独立节点'
  }
  function permissionText(j: RouteJob) {
    const line = current(j)
    if (!can('permissions')) return '无查看权限'
    if (!access.data) return access.loading ? '正在读取' : '读取失败'
    const names = access.data.groups
      .filter((g) =>
        j.state === 'pending' && j.plan.input.access_groups
          ? j.plan.input.access_groups.includes(g.id)
          : g.lines.includes(j.plan.line),
      )
      .map((g) => g.name)
    if (names.length) return names.join('、')
    if (line?.plans?.length) return '原套餐授权'
    return line?.inherited?.length ? '继承授权' : '未配置权限组'
  }
  function availability(j: RouteJob) {
    const line = current(j)
    if (j.state === 'pending') return '正在验证新路径，部署完成前保留原有生效配置。'
    if (!line) return '节点信息待刷新。'
    if (!line.enabled) return '已停用，客户端不会收到此节点。'
    if (line.available)
      return live.degraded(j)
        ? '当前仍可连接，部分服务或备用路径异常。'
        : '链路可用，用户还需具备相应权限和有效权益。'
    const watch = live.byJob.get(j.id)?.reason
    if (watch === 'cooldown' || watch === 'no_backup')
      return watch === 'cooldown' ? '路径切换冷却中，暂不下发。' : '没有可用的备用路径，暂不下发。'
    const bad = (n: RouteNode) => live.status(n.machine, n.id) !== 'ok'
    const endpoint = j.plan.nodes.find((n) => ['exit', 'outlet'].includes(n.role) && bad(n))
    if (endpoint)
      return (
        (endpoint.role === 'exit' ? '落地' : '出口') +
        ' ' +
        endpoint.name +
        ' · ' +
        stateLabel(live.status(endpoint.machine, endpoint.id)) +
        '，暂不下发。'
      )
    const entries = j.plan.nodes.filter((n) => n.role === 'front')
    if (entries.length && entries.every(bad)) return '无健康入口，暂不下发。请检查入口服务器和转发服务。'
    return '链路尚未就绪，暂不下发。请查看各段状态或诊断线路。'
  }
  const matches = list.filter(
    (j) =>
      (!mode || j.plan.input.mode === mode) &&
      (!state || stateOf(j) === state) &&
      (!plan ||
        (j.state === 'pending'
          ? j.plan.input.plans
          : [...(current(j)?.plans || []), ...(current(j)?.inherited || [])]
        )?.includes(plan)) &&
      (!group ||
        (group === '-'
          ? !memberOf(j.plan.line).length && !pendingFolder(j, folders.data || [])
          : memberOf(j.plan.line).some((g) => g.id === group) ||
            (!memberOf(j.plan.line).length && pendingFolder(j, folders.data || []) === group))) &&
      (!id ||
        j.plan.nodes.some((n) => n.machine === id) ||
        j.plan.alternates?.some((a) => a.nodes.some((n) => n.machine === id))) &&
      (!badOnly ||
        (j.state === 'active' && current(j)?.enabled && (!current(j)?.available || live.degraded(j)))) &&
      [
        String(j.node_no),
        current(j)?.name,
        ...(access.data?.groups.filter((g) => g.lines.includes(j.plan.line)).map((g) => g.name) || []),
        j.plan.input.name,
        j.plan.pool_name,
        ...memberOf(j.plan.line).map((g) => g.name),
        ...(j.plan.bindings || []).map((b) => b.pool.name),
        ...(j.plan.entry_groups || []).map((g) => g.name),
        j.plan.policy?.name,
        ...j.plan.nodes.flatMap((n) => [n.name, n.address]),
        ...(j.plan.alternates || []).flatMap((a) => a.nodes.flatMap((n) => [n.name, n.address])),
      ]
        .join(' ')
        .toLowerCase()
        .includes(filter.trim().toLowerCase()),
  )
  const done = () => {
    open(undefined)
    clone(false)
    clearSeed()
    toggleBatch(false)
    reload()
  }
  const extraActions = (
    <>
      {!!pendingFolders.length && (
        <button
          className="itemName"
          onClick={() => toggleGroups({ kind: 'release', changes: pendingFolders })}
        >
          发布变更（{pendingFolders.length}）
        </button>
      )}
      <button onClick={() => visit('lines', { filter: 'forwards' })}>独立转发</button>

      <button onClick={() => setSummary(true)}>节点统计</button>
      {list.some((j) => j.state === 'active') && (
        <button onClick={() => toggleBatch(true)}>批量调整</button>
      )}
    </>
  )
  return (
    <div className="stack">
      {machines.message || jobs.message || net.message || totals.message || syncing.message}
      {folders.message || operations.paths.message}
      {detail &&
        !list.some((j) => j.id === detail || (j.state === 'active' && j.plan.line === detail)) && (
          <p role="status">未找到当前生效的节点，请核对部署状态。</p>
        )}
      {switching && <SwitchPath target={switching} close={() => selectPath(undefined)} />}
      {showGroups && folders.data && (
        <LineGroups
          initial={showGroups}
          groups={folders.data}
          lines={data.lines.filter((l) =>
            list.some((j) => j.state === 'active' && j.plan.line === l.id),
          )}
          close={() => toggleGroups(undefined)}
        />
      )}
      {summary && (
        <Modal drawer title="节点统计" close={() => setSummary(false)}>
          <NetworkSummary
            machines={machines.data}
            jobs={jobs.data}
            lines={data.lines}
            watches={watches}
          />
        </Modal>
      )}
      <Card
        title="节点管理"
        extra={
          <div className="operatorActions nodeTools">
            <CreateNode
              install={install}
              choose={(mode) => {
                if (mode === 'install') {
                  setAdding(true)
                  return
                }
                begin(mode)
                open('new')
              }}
            />
            <button
              onClick={() => toggleGroups({ kind: 'list' })}
              disabled={!folders.data}
              className={compact && pendingFolders.length ? 'hasGroupDraft' : undefined}
            >
              分组管理
            </button>
            {!compact && extraActions}
            <RowActions label="更多" secondary>
              {compact && extraActions}
              <SortRecords kind="lines" items={data.lines} />
              <button
                disabled={!folders.data?.length || !data.lines.length}
                onClick={() => toggleGroups({ kind: 'move', lines: [] })}
              >
                批量移动
              </button>
              <button
                disabled={!matches.length}
                onClick={() =>
                  csv('节点', [
                    ['线路编号', '名称', '模式', '路径', '路由'],
                    ...matches.map((j) => [
                      j.plan.line,
                      j.plan.input.name,
                      j.plan.input.mode,
                      pathNames(j.plan.nodes),
                      j.plan.policy?.name || '落地直出',
                    ]),
                  ])
                }
              >
                导出节点
              </button>
            </RowActions>
          </div>
        }
      >
        {install && (
          <DirectNodes
            adding={adding}
            close={() => setAdding(false)}
            policies={policies.data.filter((p) => !p.board?.unsupported)}
            groups={access.data?.groups || []}
          />
        )}
        <ListFilter result={matches && '共 ' + matches.length + ' 个'}>
          {' '}
          <div className="machineSearch lineSearch">
            <GroupFilter kind="节点" groups={folders.data || []} value={group} onChange={byGroup} />
            <input
              type="search"
              aria-label="搜索线路"
              placeholder="搜索节点、地址、权限组或路由"
              value={filter}
              onChange={(e) => search(e.target.value)}
            />
            <select aria-label="经过服务器" value={id} onChange={(e) => choose(e.target.value)}>
              <option value="">全部服务器</option>
              {live.hosts.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </div>
          <div className="machineSearch lineSearch">
            <select aria-label="路径模式" value={mode} onChange={(e) => routeMode(e.target.value)}>
              <option value="">全部模式</option>
              {[...new Set(list.map((j) => j.plan.input.mode))].map((m) => (
                <option key={m} value={m}>
                  {labels[m] || m}
                </option>
              ))}
            </select>
            <select aria-label="按授权套餐筛选" value={plan} onChange={(e) => grant(e.target.value)}>
              <option value="">全部套餐</option>
              {data.plans.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <select
              aria-label="线路运行状态"
              value={state}
              onChange={(e) => {
                status(e.target.value)
                problems(false)
              }}
            >
              <option value="">全部运行状态</option>
              {['可用', '部分异常', '部署中', '待恢复', '已停用'].map((k) => (
                <option key={k}>{k}</option>
              ))}
            </select>
          </div>
          <label className="check machineCount">
            <input
              type="checkbox"
              checked={badOnly}
              onChange={(e) => {
                problems(e.target.checked)
                status('')
              }}
            />
            只看异常
          </label>
        </ListFilter>{' '}
        {!list.length && (
          <Empty>
            暂无托管节点。选择「新建节点」配置链路{install ? '，或通过「手动接入」安装新服务器' : ''}。
          </Empty>
        )}
        {list.length > 0 && matches.length === 0 && <Empty>没有匹配的节点</Empty>}
        {access.message}
        {!!matches.length && (
          <NodeDirectory
            groups={folders.data || []}
            filter={group}
            jobs={matches}
            usable={(j) => !!current(j)?.enabled && !!current(j)?.available}
            edit={(group) => toggleGroups({ kind: 'edit', group })}
            columns={[
              [
                '启用',
                (j) => {
                  const l = current(j)
                  const pending = list.some((o) => o.plan.line === j.plan.line && o.state === 'pending')
                  return (
                    <input
                      className="nodeToggle"
                      type="checkbox"
                      role="switch"
                      aria-label={'启用 ' + (l?.name || j.plan.input.name)}
                      checked={!!l?.enabled}
                      disabled={!l || busy || pending || net.loading || access.loading}
                      onChange={() => {
                        if (!l) return
                        if (
                          !l.enabled &&
                          !l.plans?.length &&
                          access.data &&
                          !access.data.groups.some((g) => g.lines.includes(l.id))
                        ) {
                          notify('请先点击节点名称，在编辑界面选择权限组', true)
                          return
                        }
                        run(async () => {
                          await api.request('/v1/admin/lines/' + l.id + '/settings', {
                            name: l.name,
                            rate_bp: l.rate_bp,
                            revision: l.revision,
                            enabled: !l.enabled,
                            plans: l.plans ?? [],
                          })
                          reload()
                          notify(l.enabled ? '节点已停用' : '节点已启用')
                        })
                      }}
                    />
                  )
                },
              ],
              ['节点ID', (j) => j.node_no],
              [
                '节点',
                (j) => (
                  <>
                    <button
                      className="itemName chainName"
                      disabled={
                        !current(j) ||
                        list.some((o) => o.plan.line === j.plan.line && o.state === 'pending')
                      }
                      title={j.state === 'pending' ? '部署完成后可编辑' : '编辑节点'}
                      onClick={() => {
                        clone(false)
                        open(j)
                      }}
                    >
                      {j.state === 'pending' ? j.plan.input.name : current(j)?.name || j.plan.input.name}
                    </button>
                    {j.state === 'active' && <small>{clientGroup(j)}</small>}
                    {memberOf(j.plan.line).length > 1 && (
                      <small
                        title={memberOf(j.plan.line)
                          .map((g) => g.name)
                          .join('、')}
                      >
                        关联 {memberOf(j.plan.line).length} 个分组
                      </small>
                    )}
                  </>
                ),
              ],
              [
                '状态',
                (j) => (
                  <>
                    <button
                      type="button"
                      onClick={() => expand(j.state === 'active' ? j.plan.line : j.id)}
                      className={
                        'recordBadge ' +
                        (stateOf(j) === '可用' ? 'good' : stateOf(j) === '已停用' ? '' : 'warn')
                      }
                      title={'查看节点详情 · ' + availability(j)}
                    >
                      {stateOf(j)}
                    </button>
                    <small>{labels[j.plan.input.mode]}</small>
                  </>
                ),
              ],
              [
                '链路拓扑',
                (j) => (
                  <>
                    <div className="chainView">
                      <ChainSummary
                        plan={j.plan}
                        status={j.state === 'active' ? live.status : undefined}
                      />
                    </div>
                    {j.plan.input.gtm_domain && (
                      <small className="chainDomain">
                        GTM · {j.plan.input.gtm_domain}:{j.plan.nodes[0]?.port}
                        {j.plan.input.delivery === 'hybrid' ? ' · 地址备用' : ''}
                      </small>
                    )}
                    {j.plan.landing_source && <small>复用落地</small>}
                    {!!j.plan.alternates?.length && (
                      <small>
                        当前路径 {(j.plan.rank || 0) + 1} · 备用 {j.plan.alternates.length} 条
                      </small>
                    )}
                  </>
                ),
              ],
              [
                '连接数',
                (j) => {
                  const n = j.plan.nodes.find((x) => x.role === 'exit')
                  return j.state === 'active' && n && live.status(n.machine, n.id) === 'ok'
                    ? (lineStats(live.services.get(n.id), j.plan.line)?.active ?? '—')
                    : '—'
                },
              ],
              [
                '24 小时流量',
                (j) =>
                  totals.data && j.state === 'active'
                    ? bytes((traffic.get(j.plan.line) || []).reduce((sum, t) => sum + t.up + t.down, 0))
                    : '—',
              ],
              [
                '倍率',
                (j) =>
                  (j.state === 'pending' ? j.plan.input.rate_bp : (current(j)?.rate_bp ?? 10000)) /
                  10000,
              ],
              ['权限组', permissionText],
              [
                '路由',
                (j) =>
                  j.plan.policy?.name ||
                  j.plan.nodes
                    .filter((n) => n.role === 'outlet')
                    .map((n) => n.name)
                    .join('、') ||
                  '本机出口',
              ],
              [
                '操作',
                (j) => {
                  const l = current(j),
                    pending = j.state === 'pending',
                    changing = list.some((o) => o.plan.line === j.plan.line && o.state === 'pending')
                  return (
                    <>
                      {' '}
                      {pending ? (
                        <button onClick={() => abort(j)}>取消部署</button>
                      ) : (
                        <div className="poolTokens">
                          <Diagnose job={j} name={l?.name} enabled={!!l?.enabled && !changing} />
                          <button
                            disabled={blocked || !l}
                            onClick={() => {
                              clone(true)
                              open(j)
                            }}
                          >
                            复制节点
                          </button>
                          <button
                            disabled={!l || changing || !folders.data?.length}
                            onClick={() => toggleGroups({ kind: 'move', lines: [j.plan.line] })}
                          >
                            移动分组
                          </button>
                          {l && !l.enabled && (
                            <button
                              className="danger"
                              disabled={changing}
                              onClick={() => release({ job: j, line: l })}
                            >
                              归档并释放
                            </button>
                          )}
                        </div>
                      )}
                    </>
                  )
                },
              ],
            ]}
          />
        )}
        {list
          .filter((j) => detail === j.id || (detail === j.plan.line && j.state === 'active'))
          .map((j) => {
            const l = current(j)
            const pending = j.state === 'pending'
            const sync = syncing.data?.find((s) => usesPool(j.plan, s.pool) && s.line === j.plan.line)
            const available = !pending && l?.available
            const degraded = available && live.degraded(j)
            const usage = totals.data ? traffic.get(j.plan.line) || [] : undefined
            const opened = !pending
            const path = (role: string) => j.plan.nodes.filter((n) => n.role === role).map((n) => n.name)
            const via = [
              j.plan.pool_name || path('front').join(' / '),
              ...new Set(path('tunnel')),
              ...path('exit'),
              j.plan.policy?.name || path('outlet').join(' / ') || '本机出口',
            ]
              .filter(Boolean)
              .join(' → ')

            const changing = list.some((o) => o.plan.line === j.plan.line && o.state === 'pending')
            return (
              <Modal key={detail} drawer detail="large" title="节点详情" close={() => expand('')}>
                <article
                  key={j.id}
                  className="operatorRow"
                  aria-label={(pending ? undefined : l?.name) ?? j.plan.input.name}
                >
                  <div className="routeHead">
                    <strong>
                      {pending ? (
                        j.plan.input.name
                      ) : (
                        <button className="itemName" aria-expanded={opened} onClick={() => expand('')}>
                          {l?.name || j.plan.input.name}
                        </button>
                      )}
                    </strong>
                    {memberOf(j.plan.line).map((g) => (
                      <small key={g.id}>{g.name}</small>
                    ))}
                    <span className={available && !degraded ? 'routeState' : 'routeState warn'}>
                      {pending ? (
                        <Clock />
                      ) : available && !degraded ? (
                        <CheckCircle2 />
                      ) : (
                        <AlertTriangle />
                      )}
                      {pending
                        ? '部署中'
                        : degraded
                          ? '部分异常'
                          : available
                            ? '可用'
                            : l?.enabled
                              ? '待恢复'
                              : '已停用'}
                    </span>
                  </div>
                  {!pending && sync && (
                    <small className="caption">
                      {
                        (
                          {
                            queued: '服务器分组变更已排队',
                            deploying: '正在验证新路径，验证通过后切换',
                            failed: '分组同步失败，保留原路径。可在服务器分组重试。',
                            paused: '重新启用后同步分组',
                            waiting: '等待当前部署结束后同步入口',
                          } as Record<string, string>
                        )[sync.state]
                      }
                    </small>
                  )}
                  <div className="pathText">{via}</div>
                  <div className="nodeChecks">
                    <span>
                      <b>连接状态</b>
                      {availability(j)}
                    </span>
                    <span>
                      <b>权限组</b>
                      {permissionText(j)}
                    </span>
                    {!pending && (
                      <span>
                        <b>客户端</b>
                        {clientGroup(j)}
                        {clientGroup(j).includes('待发布') ? '，发布后更新分组展示。' : ''}
                      </span>
                    )}
                  </div>
                  {!pending && l?.enabled && !!j.plan.alternates?.length && (
                    <PathStatus watch={live.byJob.get(j.id)} />
                  )}
                  {!pending && <RouteMetrics job={j} live={live} traffic={usage} />}
                  {(opened || pending) && (
                    <Diagram
                      plan={j.plan}
                      action={
                        pending || !l?.enabled || changing
                          ? undefined
                          : (path) => {
                              const ready = pathReady(path.nodes, live.status)
                              return (
                                <button
                                  disabled={!ready}
                                  onClick={() => selectPath({ job: j, line: l, path })}
                                >
                                  {ready ? '切换到路径 ' + (path.rank + 1) : '等待备用服务就绪'}
                                </button>
                              )
                            }
                      }
                      badge={
                        pending
                          ? undefined
                          : (n) => {
                              const srv = live.services.get(n.id),
                                code = live.status(n.machine, n.id)
                              return (
                                <span className={code === 'ok' ? 'routeState' : 'routeState warn'}>
                                  {stateLabel(code)}
                                  {code === 'ok' && srv?.stats?.probe_ms
                                    ? ' · 自检 ' + srv.stats.probe_ms + ' ms'
                                    : ''}
                                </span>
                              )
                            }
                      }
                    />
                  )}
                  {opened && (
                    <>
                      <DetailSections
                        sections={[
                          [
                            '入口实况',
                            <EntranceMetrics
                              plan={j.plan}
                              services={live.services}
                              traffic={usage}
                              status={live.status}
                            />,
                          ],
                          ['连接与版本', <ServiceVersions job={j} services={live.services} />],
                          [
                            '部署历史',
                            <>
                              {jobs.data
                                ?.filter((o) => o.plan.line === j.plan.line)
                                .map((o) => (
                                  <div className="taskBar" key={o.id}>
                                    <span>
                                      {o.plan.input.name} ·{' '}
                                      {o.state === 'active'
                                        ? '当前应用'
                                        : o.state === 'retired'
                                          ? '已替换'
                                          : o.state === 'failed'
                                            ? '失败'
                                            : o.state === 'pending'
                                              ? '部署中'
                                              : '已取消'}
                                    </span>
                                    <button onClick={() => inspect(o)}>查看部署记录</button>
                                  </div>
                                ))}
                            </>,
                          ],
                        ]}
                      />
                    </>
                  )}

                  {pending && j.report && (
                    <details className="deploymentReport">
                      <summary>查看部署进度</summary>
                      <CheckReport report={j.report} job={j} snapshot />
                    </details>
                  )}
                  <div className="operatorActions">
                    <small>
                      {labels[j.plan.input.mode]} · 倍率{' '}
                      {(pending ? j.plan.input.rate_bp : (l?.rate_bp ?? 10000)) / 10000} ·{' '}
                      {pending
                        ? labels[j.reason] || '等待服务就绪'
                        : Array.from(new Set([...(l?.plans || []), ...(l?.inherited || [])]))
                            .map((id) => data.plans.find((p) => p.id === id)?.name ?? id)
                            .join('、') || '未关联套餐'}
                    </small>
                  </div>
                </article>
              </Modal>
            )
          })}
      </Card>
      {record && (
        <Modal detail="large" title="部署记录" close={() => inspect(undefined)}>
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
            {record.report && <CheckReport job={record} report={record.report} snapshot />}
            {record.state === 'failed' && (
              <span className="danger">
                {labels[record.reason] || '该次部署未成功，请检查服务器状态。'}
              </span>
            )}
            <small>
              图中显示当时的路径。再次部署会使用最新的服务器分组和路由，请在预览中核对端口及落地复用情况。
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
      {batch && (
        <BatchForm
          pools={pools.data}
          policies={policies.data.filter((p) => !p.board?.unsupported)}
          jobs={list}
          lines={data.lines}
          close={done}
        />
      )}
      {edit === 'new' && (blocked || (start === 'chain' && ready.length < 2)) && (
        <Modal drawer title={start === 'chain' ? '新建链路节点' : '新建直连节点'} close={done}>
          <div className="stack">
            {(!ready.length || (start === 'chain' && ready.length < 2)) && (
              <>
                <p>
                  {start === 'chain'
                    ? '入口和落地需要两台不同的在线服务器。'
                    : '请先接入一台在线服务器作为落地。'}
                </p>
                <button
                  className="primary"
                  onClick={() => {
                    done()
                    visit('servers')
                  }}
                >
                  接入服务器
                </button>
                {install && (
                  <button
                    onClick={() => {
                      done()
                      setAdding(true)
                    }}
                  >
                    手动接入
                  </button>
                )}
              </>
            )}
          </div>
        </Modal>
      )}
      {edit &&
        (edit !== 'new' || (!blocked && (start !== 'chain' || ready.length >= 2))) &&
        (!seed || ready.some((m) => m.id === seed) || !machines.loading) && (
          <RouteForm
            accessReady={!!access.data}
            groups={access.data?.groups || []}
            jobs={list}
            start={start}
            seed={seed}
            folders={folders.data || []}
            folder={group}
            copy={copy}
            job={edit === 'new' ? undefined : edit}
            line={edit === 'new' || (copy && edit.state !== 'active') ? undefined : current(edit)}
            hosts={ready}
            pools={pools.data}
            policies={policies.data.filter((p) => !p.board?.unsupported)}
            close={done}
          />
        )}
      {archive && (
        <Modal title="归档并释放线路" locked={busy} close={() => release(undefined)}>
          <div className="stack">
            <p>
              「{archive.line.name}」已停用。归档后无法直接重新启用，将保留历史计费和部署记录。
              其他节点和部署任务仍在使用的落地与出口会继续运行，最后一个引用解除后才释放端口。
            </p>
            {archive.line.plans.map((id) => (
              <div key={id} className="stack">
                <strong>{data.plans.find((p) => p.id === id)?.name || id}</strong>
                <small>
                  启用的替代线路 ·{' '}
                  {data.lines
                    .filter((l) => l.id !== archive.line.id && l.enabled && l.plans.includes(id))
                    .map((l) => l.name)
                    .join('、') || '无'}
                </small>
              </div>
            ))}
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
                  notify('节点已归档，未被引用的服务将在下次心跳停止')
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
  accessReady,
  jobs,
  groups,
  start,
  folders,
  folder,
  seed,
  copy,
  job,
  line,
  hosts,
  pools,
  policies,
  close,
}: {
  accessReady: boolean
  groups: AccessData['groups']
  jobs: RouteJob[]
  start: StartMode
  folders: LineGroup[]
  folder: string
  seed: string
  copy: boolean
  job?: RouteJob
  line?: ManagedLine
  hosts: Machine[]
  pools: FrontPool[]
  policies: EgressPolicy[]
  close: () => void
}) {
  const formId = useId()
  const old = job?.plan.input
  const [delivery, setDelivery] = useState(old?.delivery || '')
  const [managed, setManaged] = useState(old?.managed_dns || false)
  const [domain, setDomain] = useState(old?.managed_dns ? '' : old?.gtm_domain || '')
  const dns = useLoad<{ zone: string }>(delivery ? '/v1/admin/routes/gtm' : null)
  const [reuse, chooseReuse] = useState(old?.landing || 'auto')
  const [pinned, pin] = useState(old?.shared_exit || '')
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [token] = useState(key)
  // A periodic refresh must never advance the revision of the draft being edited.
  const [base] = useState(line)
  const editing = !!job && !copy
  const inactive = editing && !base?.enabled
  const [pathChanged, markPath] = useState(false)
  const [preview, set] = useState<RoutePlan>()
  const [batchPreview, showBatch] = useState<BatchRoutesPlan>()
  const [creation, chooseCreation] = useState(!job && start === 'batch' ? 'batch' : 'single')
  const batch = creation !== 'single'
  const [batchPool, chooseBatchPool] = useState('')
  const [destinations, chooseDestinations] = useState<FrontMember[]>([])
  const [entry, selectEntry] = useState(
    old?.entry_pools?.length
      ? 'mixed'
      : old?.pool
        ? 'pool'
        : old?.fronts?.length
          ? 'members'
          : old?.front || (!old && start === 'chain')
            ? 'server'
            : 'direct',
  )
  const [previous, remember] = useState('server')
  const [entryGroups, setEntryGroups] = useState(old?.entry_pools || [])
  const mixed = entry === 'mixed'
  const [manual, setManual] = useState<FrontMember[]>(old?.fronts || [])
  const [strategy, setStrategy] = useState(old?.front_strategy || 'failover')
  const suitable = (id?: string) => hosts.find((h) => h.id === id)?.id ?? ''
  const [exit, pick] = useState(old || seed ? suitable(old?.exit || seed) : (hosts[0]?.id ?? ''))
  const [landingType, setLandingType] = useState(
    old?.exit_pool ? 'group' : old?.exit_members?.length ? 'manual' : 'server',
  )
  const [landingGroup, setLandingGroup] = useState(old?.exit_pool || '')
  const [landingMembers, setLandings] = useState<FrontMember[]>(old?.exit_members || [])
  const [landingMode, setLandingMode] = useState(old?.exit_strategy || 'failover')
  const [front, pickFront] = useState(suitable(old?.front))
  const [hops, setHops] = useState(() => [
    { target: old?.relay_pool ? 'pool:' + old.relay_pool : old?.relay || '', port: '' },
    ...(old?.extra_relays || []).map((h) => ({
      target: h.pool ? 'pool:' + h.pool : h.machine || '',
      port: '',
    })),
  ])
  const relay = hops[0].target
  function changeHop(i: number, field: 'target' | 'port', value: string) {
    setHops(hops.map((h, j) => (i === j ? { ...h, [field]: value } : h)))
  }
  function moveHop(i: number, by: number) {
    const next = hops.slice()
    next.splice(i + by, 0, ...next.splice(i, 1))
    setHops(next)
  }
  const relayPool = relay.startsWith('pool:') ? relay.slice(5) : ''
  const [pool, pickPool] = useState(pools.some((p) => p.id === old?.pool) ? old?.pool || '' : '')
  const grouped = entry === 'pool'
  const mode = entry === 'direct' ? 'direct' : relay ? 'tunnel' : 'forward'
  const [egress, chooseEgress] = useState(
    old?.outlet_pool
      ? 'pool:' + old.outlet_pool
      : old?.outlet
        ? 'outlet:' + old.outlet
        : old?.policy || '',
  )
  const group = pools.find((p) => p.id === pool)
  const groupIDs =
    group?.members.slice(0, group.strategy === 'fixed' ? 1 : undefined).map((m) => m.machine) ?? []
  const poolMembers = (p: FrontPool) =>
    p.members.slice(0, p.strategy === 'fixed' ? 1 : undefined).map((m) => m.machine)
  const membersOf = (id: string) => pools.filter((p) => p.id === id).flatMap(poolMembers)
  // Upstream choices take precedence over an automatically selected landing.
  const entries =
    mode === 'direct'
      ? []
      : grouped
        ? groupIDs
        : mixed
          ? [...new Set([...manual.map((m) => m.machine), ...entryGroups.flatMap(membersOf)])]
          : entry === 'members'
            ? manual.map((m) => m.machine)
            : [front]
  const invalidFront =
    mode !== 'direct' &&
    (!entries.length ||
      entries.length > 8 ||
      (mixed && (!entryGroups.length || entryGroups.some((g) => !membersOf(g).length))) ||
      entries.some((id) => !suitable(id)) ||
      (grouped && (group?.members.length || 0) > 8))

  const badGroup = (p: FrontPool, skip: string[]) =>
    !p.members.length ||
    p.members.length > 8 ||
    poolMembers(p).some((id) => !suitable(id) || skip.includes(id))
  const groupOptions = (skip: string[], reserve: number) =>
    pools.map((p) => {
      const members = poolMembers(p)
      const disabled =
        badGroup(p, skip) ||
        hosts.filter((h) => !members.includes(h.id) && !skip.includes(h.id)).length < reserve
      return (
        <option key={p.id} value={'pool:' + p.id} disabled={disabled}>
          {p.name} · {members.length} 台 · {modes[p.strategy]}
          {disabled ? '（不可用）' : ''}
        </option>
      )
    })
  const steps =
    mode === 'tunnel'
      ? hops.map(({ target }) =>
          target.startsWith('pool:') ? membersOf(target.slice(5)) : target ? [target] : [],
        )
      : []
  const relays = steps.flat()
  const useRelayGroup = mode === 'tunnel' && hops.some((h) => h.target.startsWith('pool:'))
  const invalidRelay =
    steps.some((s) => !s.length) ||
    new Set(relays).size !== relays.length ||
    relays.some((id) => !suitable(id) || entries.includes(id))
  const upstream = [...entries, ...relays]
  const landing = !upstream.includes(exit) ? suitable(exit) : ''
  const targets =
    creation === 'batchGroup' ? pools.find((p) => p.id === batchPool)?.members || [] : destinations
  const multi = !batch && landingType !== 'server'
  const follow = multi && landingType === 'group'
  const selectedGroup = pools.find((p) => p.id === landingGroup)
  const landings = batch
    ? targets.map((m) => m.machine)
    : follow
      ? membersOf(landingGroup)
      : multi
        ? landingMembers.map((m) => m.machine)
        : [landing]
  const badLanding = follow
    ? !selectedGroup || badGroup(selectedGroup, upstream)
    : multi &&
      (landings.length < 2 ||
        landings.length > 8 ||
        landings.some((id) => !suitable(id) || upstream.includes(id)))
  const occupied = [...landings, ...upstream]
  const remaining = hosts.filter((h) => !occupied.includes(h.id))
  const outlet = egress.startsWith('outlet:') ? egress.slice(7) : ''
  const outletPool = egress.startsWith('pool:') ? egress.slice(5) : ''
  const [destination, setDestination] = useState(
    outlet || outletPool ? '独立出口' : egress ? '路由分流' : '落地直出',
  )
  const needsPolicy =
    !!egress &&
    (outlet
      ? !remaining.some((h) => h.id === outlet)
      : outletPool
        ? !pools.some((p) => p.id === outletPool && !badGroup(p, occupied))
        : !policies.some((p) => p.id === egress))
  const reusable = !multi && !batch && !useRelayGroup && !outletPool
  const compatible =
    hosts
      .find((h) => h.id === landing)
      ?.services.filter((s) => {
        if (s.role !== 'exit' || !s.enabled || !s.healthy || s.standby || !s.stats?.shared_landing)
          return false
        return jobs.some(
          ({ state, plan }) =>
            state === 'active' &&
            !plan.bindings?.length &&
            plan.input.landing !== 'private' &&
            plan.nodes.some((n) => n.id === s.id) &&
            (plan.input.outlet || '') === outlet &&
            (plan.input.policy || '') === (outlet ? '' : egress) &&
            (!plan.policy ||
              policies.some((p) => p.id === plan.policy?.id && p.version === plan.policy.version)),
        )
      }) || []
  const selected = reusable && reuse === 'shared'
  const options = (...skip: string[]) =>
    hosts
      .filter((h) => !skip.includes(h.id))
      .map((h) => (
        <option key={h.id} value={h.id}>
          {h.name} · {h.address}
        </option>
      ))
  const names = (ids: string[]) =>
    ids.filter(Boolean).map((id) => hosts.find((h) => h.id === id)?.name || '离线')
  async function deploy(plan: RoutePlan) {
    await api.request('/v1/admin/routes/apply', { input: plan.input, digest: plan.digest })
    notify('已开始部署，新节点部署完成后需手动启用')
    close()
  }
  return (
    <Modal
      drawer
      actions={
        <div className="chainActions" key={preview || batchPreview ? 'confirm' : 'edit'}>
          {preview || batchPreview ? (
            <>
              <button
                type="button"
                disabled={busy}
                onClick={(e) => {
                  e.preventDefault()
                  set(undefined)
                  showBatch(undefined)
                }}
              >
                返回修改
              </button>
              <button className="primary" disabled={busy} form={formId + '-confirm'}>
                {batchPreview ? '批量创建并部署' : job && !copy ? '部署新路径' : '创建并部署'}
              </button>
            </>
          ) : (
            <>
              {editing && job.state === 'active' && !pathChanged && (
                <button className="primary" name="metadata" disabled={busy} form={formId}>
                  保存节点信息
                </button>
              )}
              {!inactive && (
                <button disabled={busy} form={formId}>
                  {batch ? '预览批量创建' : '预览链路'}
                </button>
              )}
              {!batch && (!job || copy) && (
                <button className="primary" form={formId} name="deploy" value="now" disabled={busy}>
                  一键创建
                </button>
              )}
            </>
          )}
        </div>
      }
      title={
        batchPreview
          ? '确认批量创建'
          : preview
            ? '确认链路'
            : copy
              ? '复制节点'
              : job
                ? '编辑节点'
                : batch
                  ? '批量创建节点'
                  : '新建节点'
      }
      close={close}
      locked={busy}
    >
      <form
        id={formId}
        className="stack routeEditor"
        style={preview || batchPreview ? { display: 'none' } : {}}
        onChangeCapture={(e) => {
          if ((e.target as Element).closest('[data-path-editor]')) markPath(true)
        }}
        onClickCapture={(e) => {
          if ((e.target as Element).closest('[data-path-editor] button')) markPath(true)
        }}
        onSubmit={(event) => {
          const action = ((event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null)?.name
          const quick = action === 'deploy'
          submit(async (f) => {
            if (job && !copy && (!base || !line || base.revision !== line.revision)) {
              notify('节点设置已变化，请关闭后重新打开', true)
              return
            }
            const selectedGroups = accessReady ? f.getAll('accessGroup').map(String) : undefined
            if (editing && base && (action === 'metadata' || inactive)) {
              await api.request('/v1/admin/lines/' + base.id + '/settings', {
                name: field(f, 'name'),
                rate_bp: Math.round(Number(field(f, 'rate')) * 10000),
                enabled: base.enabled,
                revision: base.revision,
                plans: base.plans ?? [],
                access_groups: selectedGroups,
              })
              notify('节点信息已保存')
              close()
              return
            }
            if (mode !== 'direct' && delivery && managed && !dns.data?.zone) {
              notify('平台 GTM 服务未启用，请选择外部域名或直接下发地址', true)
              return
            }
            if (invalidFront || invalidRelay) {
              notify(
                invalidFront ? '请选择 1 至 8 台可用的入口服务器' : '中继不可用或与入口重复，请重新选择',
                true,
              )
              return
            }
            if (badLanding) {
              notify(
                follow
                  ? '请重新选择可用的落地分组'
                  : '请选择 2 至 8 台在线且不与入口、中继重复的落地服务器',
                true,
              )
              return
            }
            if (needsPolicy) {
              notify('出口选择已失效，请重新选择出口与分流方式', true)
              return
            }
            const input: RouteInput = {
              key: token,
              landing: reusable ? reuse : batch ? 'auto' : 'private',
              shared_exit: selected ? pinned : undefined,
              access_groups: selectedGroups,
              line: copy ? '' : (base?.id ?? ''),
              revision: copy ? 0 : (base?.revision ?? 0),
              name: field(f, 'name'),
              mode,
              delivery: mode === 'direct' ? undefined : delivery,
              gtm_domain: mode !== 'direct' && delivery && !managed ? domain.trim() : undefined,
              managed_dns: mode !== 'direct' && !!delivery && managed,
              exit: multi ? '' : landing,
              exit_pool: follow ? landingGroup : undefined,
              exit_members: multi && !follow ? landingMembers : undefined,
              exit_strategy: multi && !follow ? landingMode : undefined,
              folder: field(f, 'folder'),
              entry_pools: mixed ? entryGroups : undefined,
              fronts: entry === 'members' || mixed ? manual : undefined,
              front_strategy: entry === 'members' || mixed ? strategy : undefined,
              front: field(f, 'front'),
              pool: field(f, 'pool'),
              relay: mode === 'tunnel' && !relayPool ? relay : '',
              relay_pool: mode === 'tunnel' ? relayPool : '',
              extra_relays:
                mode === 'tunnel'
                  ? hops.slice(1).map(({ target, port }) => ({
                      ...(target.startsWith('pool:') ? { pool: target.slice(5) } : { machine: target }),
                      port: batch ? 0 : Number(port),
                    }))
                  : undefined,
              policy: outlet || outletPool ? '' : egress,
              outlet_pool: outletPool,
              outlet,
              exit_port: Number(field(f, 'exit_port')),
              relay_port: Number(field(f, 'relay_port')),
              rate_bp: Math.round(Number(field(f, 'rate')) * 10000),
              port: Number(field(f, 'port')),
              plans: copy ? [] : (base?.plans ?? []),
            }
            if (batch) {
              if (
                !targets.length ||
                targets.length > 25 ||
                targets.some((m) => upstream.includes(m.machine) || !suitable(m.machine))
              ) {
                notify('请选择 1 至 25 台在线且不与入口、中继重复的落地服务器', true)
                return
              }
              showBatch(
                await api.request<BatchRoutesPlan>('/v1/admin/routes/batch/preview', {
                  key: token,
                  lines: [],
                  kind: 'create',
                  target: creation === 'batchGroup' ? batchPool : '',
                  exits: creation === 'batch' ? targets.map((m) => m.machine) : undefined,
                  template: { ...input, key: '', exit: '' },
                }),
              )
              return
            }
            const approved = await api.request<RoutePlan>('/v1/admin/routes/preview', input)
            if (quick && (!job || copy)) await deploy(approved)
            else set(approved)
          })(event)
        }}
      >
        {!job && batch && (
          <label>
            创建方式
            <select value={creation} onChange={(e) => chooseCreation(e.target.value)}>
              <option value="batch">批量创建 · 手动选择落地</option>
              <option value="batchGroup" disabled={!pools.length}>
                批量创建 · 按服务器分组
              </option>
            </select>
            {batch && (
              <small>
                每台落地创建一条独立线路，名称按顺序追加 01、02 等编号。之后修改来源分组不会增删线路。
              </small>
            )}
          </label>
        )}
        {!inactive && (
          <div className="modeBar" data-path-editor="">
            <span>接入方式</span>
            {['直连', '链路'].map((label, i) => (
              <button
                type="button"
                key={label}
                disabled={i === 1 && hosts.length < 2}
                aria-pressed={i === 0 ? entry === 'direct' : entry !== 'direct'}
                onClick={() => {
                  if (i === 0) {
                    if (entry !== 'direct') remember(entry)
                    selectEntry('direct')
                  } else if (entry === 'direct') selectEntry(previous)
                }}
              >
                {label}
              </button>
            ))}
            {hosts.length < 2 && <small>链路需要两台在线服务器</small>}
          </div>
        )}
        {!inactive && (
          <div className="livePath">
            <Topology
              navigate
              stages={[
                ...(mode === 'direct'
                  ? []
                  : [
                      {
                        role: 'front' as const,
                        names: names(entries),
                        warn: entries.length > 0 && invalidFront,
                      },
                    ]),
                ...steps.map((ids) => ({
                  role: 'tunnel' as const,
                  names: names(ids),
                  warn: invalidRelay,
                  link: 'TLS',
                })),
                {
                  role: 'exit',
                  names: names(landings),
                  warn: !!landings.length && badLanding,
                  link: '直转',
                },
                ...(outlet || outletPool
                  ? [
                      {
                        role: 'outlet' as const,
                        names: names(outlet ? [outlet] : membersOf(outletPool)),
                        warn: needsPolicy,
                        link: '出口',
                      },
                    ]
                  : egress
                    ? [
                        {
                          role: 'outlet' as const,
                          names: [policies.find((p) => p.id === egress)?.name || '路由失效'],
                          link: '分流',
                          warn: needsPolicy,
                        },
                      ]
                    : []),
              ]}
            />
          </div>
        )}
        <section className="nodeBasics">
          <h3 className="routeStepTitle">节点信息</h3>
          <div className="routeFields">
            <label>
              {batch ? '节点名称前缀' : '节点名称'}
              <input
                name="name"
                required
                maxLength={batch ? 48 : 52}
                defaultValue={
                  copy
                    ? (line?.name || old?.name || '').slice(0, 48) + ' 副本'
                    : (line?.name ?? (seed ? hosts.find((m) => m.id === seed)?.name : undefined))
                }
                placeholder="新加坡专线"
              />
            </label>
          </div>
          {(!job || copy) && folders.length > 0 && (
            <label>
              节点分组（选填）
              <select name="folder" defaultValue={folder === '-' ? '' : folder}>
                <option value="">暂不分组</option>
                {folders.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </select>
              <small>部署完成后加入分组草稿。发布分组后，客户端将按分组展示已授权的可用节点。</small>
            </label>
          )}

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
          {(!job || copy) && <small>新节点默认关闭。请配置权限组，部署完成后在列表中启用。</small>}
          {accessReady && (
            <fieldset className="options">
              <legend>权限组</legend>
              {!groups.length && <small>暂无权限组，请先在「权限组管理」中创建。</small>}
              {groups.map((g) => (
                <label className="check" key={g.id}>
                  <input
                    type="checkbox"
                    name="accessGroup"
                    value={g.id}
                    defaultChecked={!!job && g.lines.includes(job?.plan.line || '')}
                  />
                  {g.name}
                </label>
              ))}
            </fieldset>
          )}
        </section>
        {inactive ? (
          <small>当前节点已停用，可保存名称、倍率和权限组。启用后可重新部署路径。</small>
        ) : (
          <div data-path-editor="" className="stack">
            {' '}
            <div className="routeSteps">
              {entry !== 'direct' && (
                <section data-stage="front">
                  <h3>
                    <Network />
                    入口
                  </h3>
                  <div className="routeFields">
                    <label>
                      入口类型
                      <select value={entry} onChange={(e) => selectEntry(e.target.value)}>
                        <option value="server" disabled={hosts.length < 2}>
                          单台前置
                        </option>
                        <option value="pool" disabled={!pools.length || hosts.length < 2}>
                          整个服务器分组
                        </option>
                        <option value="mixed" disabled={!pools.length || hosts.length < 2}>
                          组合入口 · 多分组与指定服务器
                        </option>
                        <option value="members" disabled={hosts.length < 2}>
                          手动选择成员
                        </option>
                      </select>
                    </label>
                    {mode !== 'direct' && !batch && (
                      <label>
                        入口端口
                        <input
                          type="number"
                          name="port"
                          min="30000"
                          max="49999"
                          placeholder="自动分配"
                        />
                      </label>
                    )}
                  </div>
                  {grouped && (
                    <>
                      <label>
                        选择前置组
                        <select
                          name="pool"
                          required
                          value={pool}
                          onChange={(e) => pickPool(e.target.value)}
                        >
                          <option value="" disabled>
                            请选择服务器分组
                          </option>
                          {pools.map((p) => {
                            const source = p.strategy === 'fixed' ? p.members.slice(0, 1) : p.members
                            const issue = !p.members.length
                              ? '空分组'
                              : p.members.length > 8
                                ? '请手动选取'
                                : source.some((m) => !suitable(m.machine))
                                  ? '有成员离线'
                                  : source.length >= hosts.length
                                    ? '无独立落地'
                                    : ''
                            return (
                              <option key={p.id} value={p.id} disabled={!!issue}>
                                {p.name} · {source.length} 台 · {issue || modes[p.strategy]}
                              </option>
                            )
                          })}
                        </select>
                      </label>
                      <small>
                        {group &&
                          groupIDs
                            .map((id) => hosts.find((h) => h.id === id)?.name || id)
                            .join('、')}{' '}
                      </small>
                      <small>跟随分组。管理员同步成员或策略变更时，先验证新入口再切换。</small>
                    </>
                  )}
                  {mixed && (
                    <>
                      <div className="memberChoices">
                        {pools.map((p) => {
                          const ix = entryGroups.indexOf(p.id)
                          const checked = ix >= 0
                          return (
                            <label key={p.id} className="check">
                              <input
                                type="checkbox"
                                checked={checked}
                                disabled={!checked && (badGroup(p, []) || entryGroups.length >= 8)}
                                onChange={() =>
                                  setEntryGroups(
                                    checked
                                      ? entryGroups.filter((id) => id !== p.id)
                                      : [...entryGroups, p.id],
                                  )
                                }
                              />
                              <span>
                                {checked && ix + 1 + '. '}
                                {p.name} · {poolMembers(p).length} 台
                              </span>
                            </label>
                          )
                        })}
                      </div>
                      <small>
                        按勾选顺序跟随分组，固定首选组仅使用首台。下方可补充服务器或调整权重。
                      </small>
                      <small className={invalidFront ? 'dangerText' : ''}>
                        合并后 {entries.length} / 8 台 ·{' '}
                        {names(entries).join('、') || '请至少选择一个分组'}
                      </small>
                    </>
                  )}
                  {(entry === 'members' || mixed) && (
                    <MemberPicker
                      combined={mixed}
                      hosts={hosts}
                      pools={pools}
                      value={manual}
                      change={setManual}
                      strategy={strategy}
                      choose={setStrategy}
                      limit={Math.min(8, Math.max(1, hosts.length - 1))}
                      role="前置"
                    />
                  )}
                  {entry === 'server' && (
                    <label>
                      前置服务器
                      <select
                        required
                        name="front"
                        value={front}
                        onChange={(e) => pickFront(e.target.value)}
                      >
                        <option value="" disabled>
                          请选择前置
                        </option>
                        {options()}
                      </select>
                    </label>
                  )}
                  {mode !== 'direct' && (
                    <>
                      <label>
                        入口下发
                        <select
                          name="delivery"
                          value={delivery}
                          onChange={(e) => setDelivery(e.target.value)}
                        >
                          <option value="">直接下发健康入口地址</option>
                          <option value="hybrid">GTM 域名优先 · 入口地址备用</option>
                          <option value="gtm">只下发 GTM 域名</option>
                        </select>
                      </label>
                      {delivery && (
                        <>
                          {(!!dns.data?.zone || managed) && (
                            <label className="check">
                              <input
                                type="checkbox"
                                checked={managed}
                                onChange={(e) => setManaged(e.target.checked)}
                              />
                              使用平台托管解析
                            </label>
                          )}
                          {managed ? (
                            <small>
                              {dns.data?.zone
                                ? '自动生成 节点ID.' + dns.data.zone + '，入口需使用公网 IP。'
                                : '需先启用平台 GTM 服务。'}
                            </small>
                          ) : (
                            <label>
                              GTM 域名
                              <input
                                name="gtm_domain"
                                type="text"
                                required
                                maxLength={253}
                                value={domain}
                                onChange={(e) => setDomain(e.target.value)}
                                placeholder="sg.example.com"
                              />
                            </label>
                          )}
                          <small>
                            同一路径的入口使用相同的 UDP 端口。
                            {!managed ? '请在 DNS 服务商处配置所选入口的解析与健康检查。' : ''}
                          </small>
                          <small>
                            {delivery === 'gtm'
                              ? '域名不可用时，客户端没有备用地址。'
                              : '域名无法连接时，客户端尝试面板下发的健康入口。'}
                          </small>
                        </>
                      )}
                    </>
                  )}
                </section>
              )}
              {mode !== 'direct' && (
                <section data-stage="tunnel">
                  <details open={!!relay}>
                    <summary>中继配置 · {relay ? hops.length + ' 跳' : '可选'}</summary>

                    {hops.map((hop, i) => {
                      const occupied = [...entries, ...steps.filter((_, j) => j !== i).flat()]
                      const invalid =
                        !!hop.target &&
                        (!steps[i]?.length ||
                          steps[i].some((id) => !suitable(id) || occupied.includes(id)))
                      return (
                        <div className="chainRelay" key={i}>
                          {hops.length > 1 && (
                            <div className="chainRelayOrder">
                              <strong>中继 {i + 1}</strong>
                              <button
                                type="button"
                                aria-label={'上移中继 ' + (i + 1)}
                                disabled={!i || !hop.target}
                                onClick={() => moveHop(i, -1)}
                              >
                                <ArrowUp />
                              </button>
                              <button
                                type="button"
                                aria-label={'下移中继 ' + (i + 1)}
                                disabled={!hops[i + 1]?.target}
                                onClick={() => moveHop(i, 1)}
                              >
                                <ArrowDown />
                              </button>
                              <button
                                type="button"
                                aria-label={'移除中继 ' + (i + 1)}
                                onClick={() => setHops(hops.filter((_, j) => i !== j))}
                              >
                                <Trash2 />
                              </button>
                            </div>
                          )}
                          <div className="routeFields">
                            <label>
                              中继服务器
                              <select
                                name={i ? 'relay_' + i : 'relay'}
                                value={invalid ? 'missing' : hop.target}
                                required={hops.length > 1}
                                onChange={(e) => changeHop(i, 'target', e.target.value)}
                              >
                                <option value="" disabled={hops.length > 1}>
                                  {hops.length === 1 ? '无需中继 · 前置直转' : '请选择中继'}
                                </option>
                                {invalid && (
                                  <option disabled value="missing">
                                    请重新选择中继
                                  </option>
                                )}
                                {hosts.length - occupied.length >= 2 && options(...occupied)}
                                {!!pools.length && (
                                  <optgroup label="中继组">{groupOptions(occupied, 1)}</optgroup>
                                )}
                              </select>
                            </label>
                            {mode === 'tunnel' && !batch && (
                              <label>
                                {entries.length > 1 ? '中继起始端口' : '中继端口'}
                                <input
                                  name={i ? 'relay_port_' + i : 'relay_port'}
                                  type="number"
                                  min="30000"
                                  max={49999 - Math.max(0, entries.length - 1)}
                                  placeholder="自动分配"
                                  value={hop.port}
                                  onChange={(e) => changeHop(i, 'port', e.target.value)}
                                />
                              </label>
                            )}
                          </div>
                        </div>
                      )
                    })}
                    {mode === 'tunnel' && (
                      <>
                        {hops.length < 4 && (
                          <button
                            className="chainAddHop"
                            type="button"
                            disabled={invalidRelay || hosts.length - upstream.length < 2}
                            onClick={() => setHops([...hops, { target: '', port: '' }])}
                          >
                            <Plus />
                            添加中继
                          </button>
                        )}
                        <small>
                          最多 4 跳中继，按顺序逐跳进行双向 TLS 认证。
                          {entries.length > 1 ? '手动指定时，每个入口依次占用一个中继端口。' : ''}
                        </small>
                      </>
                    )}
                  </details>
                </section>
              )}
              <section data-stage="exit">
                <h3>
                  <Server />
                  落地
                </h3>
                {creation === 'batchGroup' && (
                  <label>
                    落地服务器分组
                    <select required value={batchPool} onChange={(e) => chooseBatchPool(e.target.value)}>
                      <option disabled value="">
                        选择整个分组
                      </option>
                      {pools.map((p) => (
                        <option
                          key={p.id}
                          value={p.id}
                          disabled={
                            !p.members.length ||
                            p.members.length > 25 ||
                            p.members.some((m) => upstream.includes(m.machine) || !suitable(m.machine))
                          }
                        >
                          {p.name} · {p.members.length} 台
                        </option>
                      ))}
                    </select>
                    <small>按成员顺序为每台添加节点，不套用调度策略。</small>
                  </label>
                )}
                {creation === 'batch' && (
                  <MemberPicker
                    role="落地"
                    limit={25}
                    pools={pools}
                    hosts={hosts.filter((h) => !upstream.includes(h.id))}
                    value={destinations}
                    change={chooseDestinations}
                  />
                )}
                {!batch && (
                  <>
                    <label>
                      落地方式
                      <select value={landingType} onChange={(e) => setLandingType(e.target.value)}>
                        <option value="server">单台服务器</option>
                        <option value="group" disabled={!pools.length}>
                          服务器分组 · 跟随分组
                        </option>
                        <option value="manual">手动选择多台 · 固定成员</option>
                      </select>
                    </label>
                    {multi && !follow && (
                      <MemberPicker
                        role="落地"
                        limit={8}
                        pools={pools}
                        hosts={hosts.filter((h) => !upstream.includes(h.id))}
                        value={landingMembers}
                        change={setLandings}
                        strategy={landingMode}
                        choose={setLandingMode}
                      />
                    )}
                    <div className="routeFields">
                      {follow && (
                        <label>
                          落地服务器分组
                          <select
                            required
                            value={landingGroup ? 'pool:' + landingGroup : ''}
                            onChange={(e) => setLandingGroup(e.target.value.slice(5))}
                          >
                            <option disabled value="">
                              选择整个分组
                            </option>
                            {groupOptions(upstream, 0)}
                          </select>
                        </label>
                      )}
                      {!multi && (
                        <label>
                          落地服务器
                          <select
                            aria-label="落地服务器"
                            required
                            value={landing}
                            onChange={(e) => pick(e.target.value)}
                          >
                            <option value="" disabled>
                              请选择落地
                            </option>
                            {options(...upstream)}
                          </select>
                        </label>
                      )}

                      <label>
                        {mode === 'direct' ? '入口端口（落地）' : '落地端口'}
                        <input
                          key={mode === 'direct' ? 'direct' : 'landing'}
                          type="number"
                          disabled={selected}
                          name={mode === 'direct' ? 'port' : 'exit_port'}
                          min="30000"
                          max="49999"
                          placeholder="自动分配"
                        />
                      </label>
                    </div>
                    {reusable && (
                      <>
                        <label>
                          落地服务
                          <select
                            aria-label="落地服务"
                            value={reuse}
                            onChange={(e) => chooseReuse(e.target.value)}
                          >
                            <option value="auto">自动复用兼容服务</option>
                            <option value="private">新建独享服务</option>
                            <option value="shared">指定已有服务</option>
                          </select>
                        </label>
                        {selected && (
                          <label>
                            已有落地服务
                            <select
                              aria-label="已有落地服务"
                              required
                              value={compatible.some((s) => s.id === pinned) ? pinned : ''}
                              onChange={(e) => pin(e.target.value)}
                            >
                              <option disabled value="">
                                {compatible.length ? '选择落地端口' : '当前无可复用的服务'}
                              </option>
                              {compatible.map((s) => (
                                <option key={s.id} value={s.id}>
                                  UDP {s.port} · {s.lines.join('、')}
                                </option>
                              ))}
                            </select>
                          </label>
                        )}
                        <details>
                          <summary>服务复用说明</summary>
                          <small>
                            {reuse === 'private'
                              ? '独享一个落地端口，其他节点不会复用。'
                              : '仅复用支持共享且出口路由一致的健康服务。每个节点独立授权、计费。'}
                            {reuse === 'auto' && ' 没有兼容服务时自动分配新端口。'}
                          </small>
                        </details>
                      </>
                    )}
                    {multi && (
                      <small>
                        {follow && landings.length < 2 && landingGroup
                          ? '当前分组只部署一台落地，无备用落地。'
                          : '为同一条线路预部署多台落地。主用路径连续两次异常后，自动切换至通过检查的备用路径。恢复后可手动切回。'}
                      </small>
                    )}
                  </>
                )}
              </section>
              <section data-stage="outlet">
                <h3>
                  <LogOut />
                  出口
                </h3>
                <div className="modeBar">
                  {['落地直出', '独立出口', '路由分流'].map((x) => (
                    <button
                      type="button"
                      key={x}
                      disabled={x === '路由分流' && !policies.length}
                      aria-pressed={destination === x}
                      onClick={() => {
                        if (x !== destination) {
                          setDestination(x)
                          chooseEgress('')
                        }
                      }}
                    >
                      {x}
                    </button>
                  ))}
                </div>
                {destination !== '落地直出' && (
                  <label>
                    出口与分流
                    <select
                      name="policy"
                      required
                      value={needsPolicy ? 'missing' : egress}
                      onChange={(e) => chooseEgress(e.target.value)}
                    >
                      {needsPolicy && (
                        <option value="missing" disabled>
                          原出口或路由不可用，请重新选择
                        </option>
                      )}
                      <option value="" disabled>
                        请选择{destination}
                      </option>
                      {destination === '独立出口' && !!remaining.length && (
                        <optgroup label="指定独立出口">
                          {remaining.map((m) => (
                            <option key={m.id} value={'outlet:' + m.id}>
                              {m.name} · {m.address}
                            </option>
                          ))}
                        </optgroup>
                      )}
                      {destination === '独立出口' && !!pools.length && (
                        <optgroup label="出口组">{groupOptions(occupied, 0)}</optgroup>
                      )}
                      {destination === '路由分流' && !!policies.length && (
                        <optgroup label="按路由分流">
                          {policies.map((p) => (
                            <option key={p.id} value={p.id}>
                              {p.name} · 第 {p.version} 版
                            </option>
                          ))}
                        </optgroup>
                      )}
                    </select>
                  </label>
                )}
                <small>
                  {outlet || outletPool
                    ? '所有目标通过所选服务器访问，出口故障时不会回落到直出。'
                    : egress
                      ? '按所选路由匹配目标和出口。'
                      : '默认从落地访问互联网。按目标分流时，可在「路由管理」中添加路由。'}
                </small>
              </section>
            </div>
            <details>
              <summary>端口与部署说明</summary>
              <small>自动部署 FCP/1，使用 QUIC（UDP）和 TLS 1.3。落地负责设备授权与流量计量。</small>
              <small>
                {batch
                  ? '本批次自动分配独立端口，最多 25 条线路。'
                  : '端口可留空自动分配，手动设置范围为 30000–49999。'}
                {(useRelayGroup || outletPool || multi) &&
                  '手动端口用于主用路径，备用路径自动分配独立端口。主备组合最多 8 条。'}
              </small>
            </details>
            {copy ? (
              <small>
                复制路径、倍率和权限组，使用最新的服务器分组与路由。落地按所选方式复用或新建，原节点保持不变。
              </small>
            ) : (
              job && (
                <small>
                  {job.state !== 'active' && '复用历史路径，保留当前线路的名称、倍率和授权套餐。'}
                  新路径验证通过后才会切换。仅调整入口时尽量保留现有连接，完整部署可能需要重连。
                </small>
              )
            )}
          </div>
        )}
      </form>
      {batchPreview && (
        <div className="stack">
          <strong>
            将创建 {batchPreview.plans.length} 条线路 · {labels[mode]}
          </strong>
          <small>请放行预览中的端口。统一预留后，各条线路独立验证，新节点默认关闭。</small>
          <small>
            倍率 {batchPreview.input.template!.rate_bp / 10000} ·{' '}
            {groups
              .filter((g) => batchPreview.input.template?.access_groups?.includes(g.id))
              .map((g) => g.name)
              .join('、') || '未分配权限组'}
          </small>
          {batchPreview.plans.map((p) => (
            <details className="memberLog" key={p.line}>
              <summary>
                {p.input.name} · {p.nodes.find((n) => n.role === 'exit')?.name} · {p.nodes[0].address}
              </summary>
              <Diagram plan={p} />
            </details>
          ))}
          <form
            id={formId + '-confirm'}
            onSubmit={submit(async () => {
              await api.request('/v1/admin/routes/batch/apply', {
                input: batchPreview.input,
                digest: batchPreview.digest,
              })
              notify('已提交 ' + batchPreview.plans.length + ' 条线路，请在任务中心查看结果')
              close()
            })}
          />
        </div>
      )}
      {preview && (
        <div className="stack">
          <strong>
            {preview.input.name} · {labels[preview.input.mode]}
          </strong>
          {preview.input.folder && (
            <small>
              节点分组 · {folders.find((g) => g.id === preview.input.folder)?.name || '分组已变更'}
            </small>
          )}
          <Diagram plan={preview} />
          <small>
            {preview.entry_update
              ? '仅更新入口，保留未变更的路径和授权。'
              : preview.landing_source
                ? '复用落地服务，沿用现有端口及证书。'
                : '新建落地服务。'}
          </small>
          {!!preview.input.access_groups?.length && (
            <small>
              权限组 ·{' '}
              {groups
                .filter((g) => preview.input.access_groups?.includes(g.id))
                .map((g) => g.name)
                .join('、')}
            </small>
          )}
          <p>计费倍率 {preview.input.rate_bp / 10000}</p>
          <small>
            请放行各段对应的端口。部署后逐个入口验证落地握手，新版 Agent
            还会校验临时设备授权、数据往返和计量回执。验证失败保留原线路。
          </small>
          <form id={formId + '-confirm'} onSubmit={submit(() => deploy(preview))} />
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
        className="stack routeEditor"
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
            <option value="policy">应用路由</option>
            <option value="pool" disabled={!pools.length}>
              替换前置组
            </option>
            <option value="refresh">重新部署当前配置</option>
          </select>
        </label>
        {kind === 'policy' && (
          <label>
            目标路由
            <select name="target" required defaultValue="">
              <option value="" disabled>
                请选择路由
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
        <small>部署使用最新的入口分组和路由，保留套餐与计费倍率。请核对端口，切换后可能需要重连。</small>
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
