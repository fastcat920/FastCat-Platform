import { DetailTabs } from './detail'
import { statusGroups, groupSpeed } from './server-status'
import { ServerSection, FleetOverview, useFleetDisplay, FleetColumns } from './server-list'
import { Forwards } from './forwards'
import { ListFilter, RowActions } from './list-tools'
import { CloudAssociation, type CloudHost, type LinkTarget } from './cloud-hosts'
import { useLoad } from './ui'
import { HostCosts } from './inventory'
import { GroupFilter } from './line-groups'
import { RemoveLegacy } from './legacy-removal'
import { installCommand, sshCommand, roles } from './enrollment'
import { Operations, MaintenanceRecords, operationRequest, VersionCheck } from './maintenance'
import { usePageState } from './page-state'
import { useSpace } from './workspace'
import { useOperations, OperationButtons, type OperationsData } from './operations'
import { History, ServiceDetails, stateLabel, stamp } from './monitor'
import { Policies } from './egress'
import { ServerGroups } from './pools'
import { RouteList } from './routes'
import { useEffect, useState, useRef, useLayoutEffect } from 'react'
import {
  Plus,
  Copy,
  Check,
  RefreshCw,
  FolderCog,
  ChevronsDownUp,
  ChevronsUpDown,
  Columns3,
  ChartNoAxesCombined,
} from 'lucide-react'
import { Card, Empty, Modal, Line, field, useApp, useTask } from './ui'
import type {
  Machine,
  MaintenancePlan,
  RouteJob,
  MachineTicket,
  MachineInput,
  MachineOnboarding,
} from './contracts'
import { Fault } from './api'
import './machines.css'

type LoginSettings = { ssh: boolean; address: string; port: string; user: string }
const defaults: LoginSettings = { ssh: true, address: '', port: '22', user: 'root' }
function InstallSettings({
  loginOnly = false,
  value,
  onChange,
}: {
  loginOnly?: boolean
  value: LoginSettings
  onChange: (v: LoginSettings) => void
}) {
  return (
    <>
      {!loginOnly && (
        <label>
          安装方式
          <select
            value={value.ssh ? 'ssh' : 'local'}
            onChange={(e) => onChange({ ...value, ssh: e.target.value === 'ssh' })}
          >
            <option value="ssh">本机 SSH</option>
            <option value="local">命令安装（服务器终端）</option>
          </select>
        </label>
      )}
      {value.ssh && (
        <>
          <strong>SSH 登录设置</strong>
          <label>
            SSH 地址
            <input
              value={value.address}
              placeholder="默认使用公网 IP 或域名"
              pattern="[a-zA-Z0-9:][a-zA-Z0-9.:\-]*"
              onChange={(e) => onChange({ ...value, address: e.target.value })}
            />
          </label>
          <div className="machineSearch">
            <label>
              SSH 用户名
              <input
                required
                pattern="[a-zA-Z_][a-zA-Z0-9_\-]{0,31}"
                value={value.user}
                onChange={(e) => onChange({ ...value, user: e.target.value })}
              />
            </label>
            <label>
              SSH 端口
              <input
                required
                type="number"
                min={1}
                max={65535}
                value={value.port}
                onChange={(e) => onChange({ ...value, port: e.target.value })}
              />
            </label>
          </div>
          <small>
            使用本机 SSH 密钥或在终端输入密码。
            {loginOnly
              ? '只在当前页面生成登录命令，面板不保存登录信息。'
              : '非 root 用户需具备免密 sudo 权限。登录设置仅用于本次安装。'}
          </small>
        </>
      )}
    </>
  )
}

export const machineLabel = (m: Machine) =>
  m.prepared && m.pending_until <= Date.now() / 1000
    ? '待安装'
    : m.pending_until
      ? '待接入'
      : !m.enabled
        ? '已停用'
        : m.online
          ? '在线'
          : m.seen
            ? '离线'
            : '等待心跳'
const identity = (m: MachineInput): MachineInput => ({
  id: m.id,
  name: m.name,
  address: m.address,
  region: m.region,
  note: m.note,
})
export function MachineConsole() {
  const { api } = useApp()
  const { page, visit, target } = useSpace()
  const [initial, chooseHost] = useState(target.filter === 'create' ? target.account || '' : '')
  const data = useOperations(page === 'servers')
  const active = page === 'servers' ? 'hosts' : page === 'lines' ? 'routes' : 'egress'
  const [draft, setDraft] = useState<string[]>([])
  const [editPool, setEditPool] = useState<string>()
  const [pools, showPools] = useState(false)
  useEffect(() => {
    if (page === 'servers' && target.filter === 'groups') {
      setEditPool(target.id)
      setDraft([])
      showPools(true)
    } else showPools(false)
  }, [target, page])
  const [record, inspect] = useState<RouteJob>()
  const opened = useRef<typeof target>(undefined)
  useEffect(() => {
    if (
      page === 'lines' &&
      target.id &&
      target.filter !== 'policy' &&
      target.filter !== 'node' &&
      data.jobs.data &&
      opened.current !== target
    ) {
      opened.current = target
      inspect(data.jobs.data.find((j) => j.id === target.id))
    }
  }, [page, target, data.jobs.data])
  useEffect(() => api.session.remember('servers', active), [active, api])
  return (
    <div className="stack">
      {page === 'lines' &&
        target.id &&
        !target.filter &&
        data.jobs.data &&
        !data.jobs.data.some((j) => j.id === target.id) && (
          <p role="status">未找到对应部署记录，请在任务中心核对。</p>
        )}
      {active === 'hosts' && (
        <MachineList
          data={data}
          tasks={() => visit('tasks')}
          groups={(ids = [], pool) => {
            setEditPool(pool)
            setDraft(ids)
            showPools(true)
          }}
          create={(id) => {
            visit('lines', { filter: 'create', account: id })
          }}
        />
      )}
      {active === 'routes' &&
        (target.filter === 'forwards' ? (
          <Forwards data={data} back={() => visit('lines')} />
        ) : (
          <RouteList
            operations={data}
            record={record}
            inspect={inspect}
            seed={initial}
            clearSeed={() => chooseHost('')}
          />
        ))}
      {page === 'egress' && <Policies data={data} />}
      {pools && (
        <Modal title="服务器分组" drawer close={() => showPools(false)}>
          <ServerGroups data={data} selected={draft} initial={editPool} />
        </Modal>
      )}
    </div>
  )
}
type DialogState =
  | { kind: 'columns' }
  | { kind: 'ssh'; item: Machine }
  | { kind: 'updates'; items: Machine[] }
  | { kind: 'preview'; plan: MaintenancePlan }
  | { kind: 'discard'; item: Machine }
  | { kind: 'create'; item?: Machine; pool?: string; cloud?: CloudHost }
  | { kind: 'manage'; item: Machine; mode?: 'toggle' | 'edit' | 'archive' }
  | {
      kind: 'reissue'
      item: MachineInput & Pick<Machine, 'pending_until' | 'initially_disabled'>
      login?: LoginSettings
    }

type CreateRoute = { create: (id: string) => void }
function MachineList({
  create,
  data,
  tasks,
  groups,
}: CreateRoute & {
  data: OperationsData
  tasks: () => void
  groups: (ids?: string[], pool?: string) => void
}) {
  const { data: items, message } = data.hosts
  const { reload, notify } = useApp()
  const [history, inspect] = useState('')
  const sectionsRef = useRef<HTMLDivElement>(null)
  const offset = useRef(0)
  useLayoutEffect(() => {
    // Restore the shared position when a group is added or expanded.
    if (!offset.current || !sectionsRef.current) return
    for (const grid of sectionsRef.current.querySelectorAll<HTMLElement>('.recordGrid')) {
      if (Math.abs(grid.scrollLeft - offset.current) > 1) grid.scrollLeft = offset.current
    }
  })
  const { target } = useSpace()
  const links = useLoad<CloudHost[]>('/v1/admin/cloud-hosts')
  const cloud = new Map(links.data?.filter((r) => r.machine).map((r) => [r.machine, r]))
  const [link, setLink] = useState<LinkTarget | undefined>(
    target.filter === 'cloud' ? { cloud: target.account } : undefined,
  )
  const { folded, fold, overview, setOverview, hidden: off, setHidden } = useFleetDisplay()
  const [selection, select] = useState<string[]>([])
  const [keep, preserve] = useState(false)
  const [source, origin] = usePageState('machines-source', '')
  const [retry, retryAction] = useState('')
  const opened = useRef<typeof target>(undefined)
  function clearPicks() {
    select([])
    retryAction('')
  }
  const [issuesOnly, setIssuesOnly] = usePageState('machines-issuesOnly', false)
  const [health, show] = usePageState('machines-health', '')
  const [group, byGroup] = usePageState('machines-group', '')
  const pools = data.pools.data || []
  useEffect(() => {
    if (data.pools.data && group && group !== '-' && !data.pools.data.some((p) => p.id === group)) {
      byGroup('')
      clearPicks()
    }
  }, [group, data.pools.data])
  const [region, setRegion] = usePageState('machines-region', '')
  const pick = (ids: string[]) => {
    if (ids.length > 25) notify('每批最多选择 25 台服务器', true)
    else select(ids)
  }

  const [dialog, open] = useState<DialogState>()
  const [login, setLogin] = useState(defaults)
  const editedHost = useRef(false)
  useEffect(() => {
    if (dialog?.kind !== 'create') {
      setLogin(defaults)
      editedHost.current = false
    }
  }, [dialog])
  const { api } = useApp()
  const { busy, run, submit } = useTask()
  const checkUpdates = (ids: string[]) =>
    run(async () => {
      const scope = new Set(ids)
      const latest = await api.request<Machine[]>('/v1/admin/machines')
      const checked = latest.filter((m) => scope.has(m.id) && !m.legacy && !m.pending_until)
      if (checked.length !== scope.size) {
        notify('服务器列表已变化，请重新选择', true)
        reload()
        return
      }
      open({ kind: 'updates', items: checked })
    })
  const preview = (action: string, ids: string[]) =>
    run(async () => {
      const plan = await api.request<MaintenancePlan>(
        '/v1/admin/maintenance/preview',
        operationRequest(action, ids),
      )
      open({ kind: 'preview', plan })
    })
  const waiting = (items || []).filter((m) => m.pending_until)

  const [query, search] = usePageState('machines-query', '')
  const [role, setRole] = usePageState('machines-role', '')
  const current = { issuesOnly, health, group, region, query, source, role }
  const [draft, editFilter] = useState(current)
  const batch = useLoad<import('./contracts').MaintenanceRecord[]>(
    target.filter === 'retry' && target.id
      ? '/v1/admin/maintenance/batch/' + encodeURIComponent(target.id)
      : null,
  )
  const close = () => {
    open(undefined)
    reload()
  }
  useEffect(() => {
    if (!target.id || target.filter === 'groups' || !items || opened.current === target) return
    if (target.filter === 'retry') {
      if (!batch.data) return
      const failed = batch.data.filter((r) => r.batch === target.id && r.state === 'failed')
      if (failed.length) {
        retryAction(failed[0].action)
        select(failed.map((r) => r.target.id))
      } else notify('没有可重试的失败任务，请核对记录', true)
    } else {
      const item = items.find((m) => m.id === target.id)
      if (item) open({ kind: item.pending_until ? 'reissue' : 'manage', item })
    }
    opened.current = target
  }, [items, target, batch.data, notify])
  if (!items) return message
  const chart = items.find((m) => m.id === history)
  const trouble = (m: Machine) =>
    m.enabled &&
    !m.pending_until &&
    (!m.online ||
      m.services.some((s) => s.enabled && !s.healthy) ||
      Object.values(m.info.forward_status || {}).some((v) => v < 0))
  const displayState = (m: Machine) =>
    trouble(m) && m.online
      ? Object.values(m.info.forward_status || {}).some((v) => v < 0)
        ? '转发异常'
        : '服务异常'
      : machineLabel(m)
  const filtered = items.filter(
    (m) =>
      (!source ||
        source === (m.resource || cloud.has(m.id) ? 'cloud' : m.legacy ? 'legacy' : 'manual')) &&
      (!issuesOnly || trouble(m)) &&
      (!health || displayState(m) === health) &&
      (!region || m.region === region) &&
      (!role || m.services.some((s) => s.role === role)) &&
      [
        m.name,
        m.id,
        m.address,
        m.region,
        m.note,
        m.cloud_account,
        cloud.get(m.id)?.instance,
        cloud.get(m.id)?.account_name,
      ]
        .join(' ')
        .toLowerCase()
        .includes(query.toLowerCase().trim()),
  )
  const sections = statusGroups(items, pools, filtered, group)
  // The group filter selects one section. With no group selected, keep the unique host list.
  const matches = group ? (sections[0]?.rows ?? []) : filtered
  const expanded = sections.some((s) => !folded.includes(s.id))
  const view = (m: Machine) =>
    open(m.pending_until ? { kind: 'reissue', item: m } : { kind: 'manage', item: m })
  const ids = matches.filter((m) => !m.legacy && !m.pending_until).map((m) => m.id)
  const inScope = new Set(ids)
  const hidden = selection.filter((id) => !inScope.has(id))
  const all = !!ids.length && ids.every((id) => selection.includes(id))
  const secondary = (
    <>
      <OperationButtons data={data} show={tasks} />
      <button
        className="icon"
        title={overview ? '收起概览' : '显示概览'}
        aria-label={overview ? '收起概览' : '显示概览'}
        aria-expanded={overview}
        onClick={() => setOverview(!overview)}
      >
        <ChartNoAxesCombined />
      </button>
      <button
        className="icon"
        aria-label={expanded ? '收起全部' : '展开全部'}
        title={expanded ? '收起全部' : '展开全部'}
        disabled={!sections.length}
        onClick={() =>
          fold(
            expanded
              ? [...new Set([...folded, ...sections.map((s) => s.id)])]
              : folded.filter((id) => !sections.some((s) => s.id === id)),
          )
        }
      >
        {expanded ? <ChevronsDownUp /> : <ChevronsUpDown />}
      </button>

      <button
        className="icon"
        title="显示列"
        aria-label="显示列"
        onClick={() => open({ kind: 'columns' })}
      >
        <Columns3 />
      </button>
      <button
        onClick={() => checkUpdates(selection.length ? selection : ids)}
        disabled={busy || (!ids.length && !selection.length)}
        title="检查所选或当前筛选范围内的可用版本"
      >
        检查更新
      </button>
    </>
  )
  return (
    <div className="stack">
      {batch.message || message || data.tasks.message || data.pools.message}
      <Card
        title="服务器管理"
        extra={
          <div className="poolTokens fleetToolbar">
            <div className="fleetDesktop">{secondary}</div>
            <button onClick={() => groups()}>
              <FolderCog />
              管理分组
            </button>

            <button className="primary" onClick={() => open({ kind: 'create' })}>
              <Plus />
              添加服务器
            </button>
            <div className="fleetCompact">
              <RowActions label="更多">{secondary}</RowActions>
            </div>
          </div>
        }
      >
        {overview && <FleetOverview items={items} issues={items.filter(trouble).length} />}
        <ListFilter
          result={matches && '共 ' + matches.length + ' 台'}
          onOpen={() => editFilter(current)}
          onApply={() => {
            if (JSON.stringify(current) !== JSON.stringify(draft) && (!keep || retry)) clearPicks()
            setIssuesOnly(draft.issuesOnly)
            show(draft.health)
            byGroup(draft.group)
            setRegion(draft.region)
            search(draft.query)
            origin(draft.source)
            setRole(draft.role)
          }}
        >
          <div>
            <label className="check">
              <input
                type="checkbox"
                checked={draft.issuesOnly}
                onChange={(e) => {
                  editFilter({ ...draft, issuesOnly: e.target.checked, health: '' })
                }}
              />
              仅看异常
            </label>
            <div className="machineSearch filterHosts">
              <GroupFilter
                kind="服务器"
                groups={pools}
                value={draft.group}
                onChange={(group) => editFilter({ ...draft, group })}
              />
              <select
                aria-label="按状态筛选"
                value={draft.health}
                onChange={(e) => {
                  editFilter({ ...draft, health: e.target.value, issuesOnly: false })
                }}
              >
                <option value="">全部状态</option>
                {Array.from(new Set([...items.map(displayState), health].filter(Boolean))).map((v) => (
                  <option key={v}>{v}</option>
                ))}
              </select>
              <select
                aria-label="按地区筛选"
                value={draft.region}
                onChange={(e) => editFilter({ ...draft, region: e.target.value })}
              >
                <option value="">全部地区</option>
                {Array.from(new Set([...items.map((m) => m.region), region].filter(Boolean))).map(
                  (v) => (
                    <option key={v}>{v}</option>
                  ),
                )}
              </select>
              <input
                type="search"
                aria-label="搜索服务器"
                placeholder="名称、地区、地址或备注"
                value={draft.query}
                onChange={(e) => editFilter({ ...draft, query: e.target.value })}
              />
              <select
                aria-label="接入来源"
                value={draft.source}
                onChange={(e) => editFilter({ ...draft, source: e.target.value })}
              >
                <option value="">全部来源</option>
                <option value="manual">手动接入</option>
                <option value="cloud">云资源关联</option>
                <option value="legacy">原单实例</option>
              </select>
              <select
                aria-label="按角色筛选"
                value={draft.role}
                onChange={(e) => editFilter({ ...draft, role: e.target.value })}
              >
                <option value="">全部角色</option>
                {Object.entries(roles).map(([k, v]) => (
                  <option key={k} value={k}>
                    {v}
                  </option>
                ))}
              </select>
            </div>
          </div>
        </ListFilter>
        {(!!ids.length || !!selection.length) && (
          <div className="taskBar">
            <label className="check">
              <input
                type="checkbox"
                checked={all}
                disabled={!!retry || !ids.length}
                ref={(el) => {
                  if (el) el.indeterminate = !all && selection.some((id) => inScope.has(id))
                }}
                onChange={() => pick(all ? hidden : [...new Set([...selection, ...ids])])}
              />
              全选当前
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={keep}
                disabled={!!retry}
                onChange={(e) => {
                  const enabled = e.target.checked
                  preserve(enabled)
                  if (!enabled) select((selected) => selected.filter((id) => ids.includes(id)))
                }}
              />
              跨筛选保留
            </label>
            <small>
              已选 {selection.length} 台 · 筛选外 {hidden.length} 台
            </small>
            {!!selection.length && <button onClick={() => groups(selection)}>调整分组</button>}
          </div>
        )}
        {!!selection.length && data.tasks.data && (
          <>
            <Operations
              key={retry}
              machines={items}
              rows={data.tasks.data}
              selected={selection}
              retry={retry}
              clear={clearPicks}
              done={() => {
                clearPicks()
                tasks()
              }}
            />
          </>
        )}
        <div
          ref={sectionsRef}
          className="fleetSections"
          onScrollCapture={(e) => {
            const source = e.target
            if (!(source instanceof HTMLElement) || !source.classList.contains('recordGrid')) return
            offset.current = source.scrollLeft
            for (const grid of e.currentTarget.querySelectorAll<HTMLElement>('.recordGrid')) {
              if (Math.abs(grid.scrollLeft - source.scrollLeft) > 1) grid.scrollLeft = source.scrollLeft
            }
          }}
        >
          {sections.map((section) => (
            <ServerSection
              association={(m) =>
                cloud.has(m.id) ? (
                  <button
                    className="link"
                    onClick={() => setLink({ host: m.id })}
                    title={cloud.get(m.id)?.instance}
                  >
                    云主机
                  </button>
                ) : null
              }
              key={section.id}
              section={section}
              hidden={off}
              collapsed={folded.includes(section.id)}
              fold={() =>
                fold(
                  folded.includes(section.id)
                    ? folded.filter((id) => id !== section.id)
                    : [...folded, section.id],
                )
              }
              selection={selection}
              pick={pick}
              locked={!!retry}
              view={view}
              toggle={(item) => preview(item.enabled ? 'disable' : 'enable', [item.id])}
              label={displayState}
              tools={
                <>
                  {section.id !== '-' && (
                    <button
                      title="编辑分组"
                      aria-label={'编辑分组 ' + section.name}
                      onClick={() => groups([], section.id)}
                    >
                      <FolderCog />
                    </button>
                  )}
                  <button
                    aria-label={'添加服务器到' + section.name}
                    title="添加服务器"
                    onClick={() => open({ kind: 'create', pool: section.id === '-' ? '' : section.id })}
                  >
                    <Plus />
                  </button>
                </>
              }
              actions={(m) => (
                <>
                  {m.pending_until && <button onClick={() => view(m)}>继续安装</button>}
                  {m.prepared && <button onClick={() => open({ kind: 'create', item: m })}>编辑</button>}
                  {m.prepared && (
                    <button className="danger" onClick={() => open({ kind: 'discard', item: m })}>
                      删除
                    </button>
                  )}
                  {!m.pending_until && (
                    <>
                      {!m.legacy && (
                        <>
                          <button onClick={() => open({ kind: 'manage', item: m, mode: 'edit' })}>
                            编辑服务器
                          </button>
                          <button onClick={() => groups([m.id])}>调整分组</button>
                          {!cloud.has(m.id) && (
                            <button onClick={() => setLink({ host: m.id })}>关联云主机</button>
                          )}
                        </>
                      )}
                      <button onClick={() => inspect(m.id)}>历史监控</button>

                      {!m.legacy && (
                        <>
                          <button onClick={() => open({ kind: 'ssh', item: m })}>SSH 登录</button>
                          <button disabled={busy} onClick={() => checkUpdates([m.id])}>
                            检查更新
                          </button>
                          {m.enabled && m.online && (
                            <>
                              <button disabled={busy} onClick={() => preview('check', [m.id])}>
                                运行自检
                              </button>
                              {m.update && (
                                <button disabled={busy} onClick={() => preview('upgrade', [m.id])}>
                                  升级 Agent
                                </button>
                              )}
                              <button disabled={busy} onClick={() => preview('restart', [m.id])}>
                                重启 Agent
                              </button>
                              {!!m.info.maintenance?.previous && (
                                <button disabled={busy} onClick={() => preview('rollback', [m.id])}>
                                  回退 Agent
                                </button>
                              )}
                            </>
                          )}
                          <button
                            className="danger"
                            disabled={busy}
                            onClick={() => {
                              if (m.enabled) notify('删除前请先停用服务器', true)
                              else preview('archive', [m.id])
                            }}
                          >
                            删除服务器
                          </button>
                        </>
                      )}
                    </>
                  )}
                </>
              )}
            />
          ))}
        </div>
        {!matches.length && <Empty>{items.length ? '没有匹配的服务器' : '暂无服务器'}</Empty>}
      </Card>
      {dialog?.kind === 'columns' && (
        <FleetColumns hidden={off} save={setHidden} close={() => open(undefined)} />
      )}
      {dialog?.kind === 'updates' && (
        <VersionCheck
          machines={dialog.items}
          rows={data.tasks.data || []}
          busy={busy}
          close={close}
          upgrade={(ids) => preview('upgrade', ids)}
        />
      )}
      {dialog?.kind === 'preview' && (
        <Operations
          initial={dialog.plan}
          selected={dialog.plan.input.machines}
          machines={items}
          rows={data.tasks.data || []}
          clear={close}
          done={() => {
            if (dialog.plan.input.action === 'archive')
              select((current) => current.filter((id) => !dialog.plan.input.machines.includes(id)))
            open(undefined)
            if (!['enable', 'disable', 'archive'].includes(dialog.plan.input.action)) tasks()
          }}
        />
      )}
      {link &&
        (links.data ? (
          <CloudAssociation
            target={link}
            hosts={items}
            rows={links.data}
            close={() => {
              setLink(undefined)
              reload()
            }}
            create={(v) => {
              setLink(undefined)
              open({ kind: 'create', cloud: v })
            }}
          />
        ) : (
          <Modal drawer title="云主机关联" close={() => setLink(undefined)}>
            {links.message}
          </Modal>
        ))}
      {dialog?.kind === 'ssh' && <LoginCommand machine={dialog.item} close={close} />}
      {chart && <History machine={chart} close={() => inspect('')} />}
      {dialog?.kind === 'manage' && (
        <ManageMachine
          initial={dialog.mode}
          data={data}
          item={dialog.item}
          close={close}
          create={create}
        />
      )}
      {dialog?.kind === 'create' && (
        <Modal
          drawer
          title={dialog.item ? '编辑待安装服务器' : '添加服务器'}
          close={close}
          locked={busy}
          actions={
            <div className="operatorActions">
              <button disabled={busy} className="primary" type="submit" form="prepareHost">
                {dialog.item ? '保存' : '添加'}
              </button>
            </div>
          }
        >
          {!dialog.item && !dialog.cloud && !dialog.pool && waiting.length > 0 && (
            <details className="pendingHosts">
              <summary>继续安装已添加的服务器（{waiting.length}）</summary>
              <div className="stack">
                {waiting.map((m) => (
                  <button
                    type="button"
                    disabled={busy}
                    key={m.id}
                    onClick={() => {
                      if (!editedHost.current || window.confirm('有未保存的修改，确定放弃并继续安装？'))
                        view(m)
                    }}
                  >
                    {m.name} · {m.address}
                  </button>
                ))}
              </div>
            </details>
          )}
          {dialog.item && dialog.item.pending_until > Date.now() / 1000 && (
            <p>保存后，之前的安装命令将失效。</p>
          )}
          <form
            id="prepareHost"
            onChangeCapture={() => {
              editedHost.current = true
            }}
            className="stack"
            onSubmit={submit(async (f) => {
              const saved = await api.request<MachineInput>('/v1/admin/machines/prepare', {
                ...input(f),
                region: dialog.item?.region || dialog.cloud?.region || '',
                cloud: dialog.cloud?.id,
                cloud_revision: dialog.cloud?.revision,
                note: dialog.item?.note || '',
                previous: dialog.item,
                pool: field(f, 'pool'),
                disabled: !f.has('enabled'),
              })
              if (!dialog.item) {
                reload()
                open({
                  kind: 'reissue',
                  item: { ...saved, pending_until: 1, initially_disabled: !f.has('enabled') },
                  login,
                })
                return
              }
              notify('已保存，请重新生成安装命令')
              close()
            })}
          >
            <label className="hostSwitch">
              启用
              <input
                name="enabled"
                type="checkbox"
                role="switch"
                defaultChecked={!dialog.item?.initially_disabled}
              />
            </label>
            <label>
              服务器分组
              <select name="pool" defaultValue={dialog.item?.initial_pool || dialog.pool || ''}>
                <option value="">无分组</option>
                {pools.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <small>安装注册后加入所选分组。已部署的节点路径保持不变。</small>
            <label>
              服务器名称
              <input
                name="name"
                defaultValue={dialog.item?.name ?? dialog.cloud?.name}
                required
                maxLength={52}
                placeholder="例如 新加坡 01"
              />
            </label>
            <label>
              公网 IP 或域名
              <input
                name="address"
                defaultValue={dialog.item?.address ?? dialog.cloud?.address}
                required
                maxLength={253}
                autoCapitalize="none"
                spellCheck={false}
                placeholder="edge.example.com"
              />
            </label>
            {dialog.cloud && (
              <small>
                将同时关联 {dialog.cloud.account_name} · {dialog.cloud.region} · {dialog.cloud.instance}
                ，请核对公网地址。
              </small>
            )}
            {!dialog.item && (
              <>
                <InstallSettings value={login} onChange={setLogin} />
                <small>添加后生成安装命令，也可稍后从服务器列表继续安装。</small>
              </>
            )}
          </form>
        </Modal>
      )}
      {dialog?.kind === 'discard' && (
        <Modal title="删除待安装服务器" close={close} locked={busy}>
          <p>删除「{dialog.item.name}」并撤销其安装凭证？</p>
          <button
            className="danger"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/machines/' + dialog.item.id + '/discard', {
                  expires: dialog.item.pending_until,
                })
                close()
                notify('已删除待安装服务器')
              })
            }
          >
            确认删除
          </button>
        </Modal>
      )}
      {dialog?.kind === 'reissue' && (
        <AddMachine initial={dialog.login} existing={dialog.item} close={close} create={create} />
      )}
    </div>
  )
}

function Fields({ item }: { item?: Machine }) {
  return (
    <>
      <label>
        服务器名称
        <input name="name" maxLength={52} placeholder="新加坡 01" defaultValue={item?.name} required />
      </label>
      <label>
        公网 IP 或域名
        <input
          name="address"
          placeholder="edge.example.com"
          required
          defaultValue={item?.address}
          readOnly={!!item?.services.length}
        />
      </label>
      {item?.services.length ? <small>有运行配置的服务器需先迁移服务才能更换地址。</small> : null}
      <label>
        地区
        <input name="region" maxLength={26} placeholder="新加坡" defaultValue={item?.region} />
      </label>
      <label>
        备注
        <input name="note" maxLength={160} defaultValue={item?.note} />
      </label>
    </>
  )
}
function input(f: FormData, id = ''): MachineInput {
  return {
    id,
    name: field(f, 'name'),
    address: field(f, 'address'),
    region: field(f, 'region'),
    note: field(f, 'note'),
  }
}
function AddMachine({
  initial,
  existing,
  close,
  create,
}: {
  initial?: LoginSettings
  existing: MachineInput & Pick<Machine, 'pending_until' | 'initially_disabled'>
  close: () => void
} & CreateRoute) {
  const { api, notify, reload } = useApp()
  const { busy, submit, run } = useTask()
  const [issued, set] = useState<{
    ticket: MachineTicket
    hash: string
    address: string
    origin: string
  }>()
  const [copied, check] = useState(false)
  const [login, setLogin] = useState(initial || { ...defaults, ssh: false })
  const { ssh, port, user } = login
  const settings = (
    <InstallSettings
      value={login}
      onChange={(v) => {
        setLogin(v)
        check(false)
      }}
    />
  )
  const [join, update] = useState('pending')
  const [failed, setFailed] = useState(false)
  const id = issued?.ticket.id
  const expiry = issued?.ticket.expires
  useEffect(() => {
    if (!id || !expiry) return
    let stopped = false
    let timer: number | undefined
    const poll = async () => {
      // The panel determines expiration even if the browser clock differs.
      if (!document.hidden) {
        try {
          const status = await api.request<MachineOnboarding>('/v1/admin/machines/' + id + '/onboarding')
          if (stopped) return
          const next =
            status.state === 'pending' && status.expires !== expiry ? 'inactive' : status.state
          setFailed(false)
          update(next)
          if (next === 'online') reload()
          if (next !== 'pending') {
            set((v) => (v?.ticket.token ? { ...v, ticket: { ...v.ticket, token: '' } } : v))
          }
          if (next !== 'pending' && next !== 'registered') return
        } catch {
          if (stopped) return
          setFailed(true)
        }
      }
      timer = window.setTimeout(poll, 4000)
    }
    void poll()
    return () => {
      stopped = true
      window.clearTimeout(timer)
    }
  }, [id, expiry, api, reload])
  if (id && join !== 'pending')
    return (
      <Modal title={join === 'online' ? '服务器已接入' : '接入进度'} close={close}>
        <div className="stack">
          <strong>{issued?.address}</strong>
          {join === 'registered' && <p role="status">已注册，正在等待首次心跳。请勿重复安装。</p>}
          {join === 'online' && (
            <>
              <p role="status" className="routeState">
                <Check />
                已收到首次心跳
              </p>
              <button className="primary" onClick={() => create(id)}>
                用作落地创建节点
              </button>
            </>
          )}
          {join === 'inactive' && <p>此凭证已失效。请检查服务器列表，确认接入状态后再生成新凭证。</p>}
          {join === 'disabled' && <p>此服务器已停用，请到服务器列表检查。</p>}
          {join === 'offline' && <p>服务器已注册，当前心跳中断。请检查 Agent 状态与面板连接。</p>}
          {failed && <small role="alert">暂时无法同步接入进度，正在重试。</small>}
          <button onClick={close}>返回服务器列表</button>
        </div>
      </Modal>
    )
  const command = issued
    ? installCommand(
        issued.origin,
        issued.hash,
        issued.ticket.token,
        login.address || issued.address,
        ssh ? port : undefined,
        user,
      )
    : ''
  return (
    <Modal drawer title={issued ? '安装 Agent' : '生成安装命令'} close={close} locked={busy}>
      {issued ? (
        <div className="stack">
          {settings}
          {ssh ? (
            <>
              <p>在管理员电脑终端执行，先核对并信任服务器主机指纹。</p>
              <small>在终端提示后粘贴下方凭证。SSH 使用本机认证，面板不接收密码或私钥。</small>
              <label>
                单次凭证
                <input readOnly value={issued.ticket.token} onFocus={(e) => e.target.select()} />
              </label>
              <button
                type="button"
                onClick={() =>
                  run(async () => {
                    try {
                      await navigator.clipboard.writeText(issued.ticket.token)
                      notify('已复制单次凭证')
                    } catch {
                      notify('请手动复制单次凭证', true)
                    }
                  })
                }
              >
                <Copy />
                复制单次凭证
              </button>
            </>
          ) : (
            <p>在目标服务器的 root 终端执行一次。命令包含单次凭证，请勿转发或保存到终端历史。</p>
          )}
          {command ? (
            <textarea className="spec" aria-label="服务器安装命令" value={command} rows={5} readOnly />
          ) : (
            <small className="danger" role="alert">
              请检查 SSH 地址、用户名、端口和面板 HTTPS 地址。
            </small>
          )}
          <small>
            {failed ? '暂时无法同步接入进度，正在重试。' : '正在等待接入，注册成功后自动同步。'}
            凭证有效至 {stamp(issued.ticket.expires)}（本地时间）。目标服务器需使用 systemd 的 Linux
            amd64 或 arm64，并能通过 HTTPS 访问面板。
          </small>
          <button
            className="primary"
            disabled={busy || !command}
            onClick={() =>
              run(async () => {
                try {
                  await navigator.clipboard.writeText(command)
                  check(true)
                } catch {
                  notify('请手动复制安装命令', true)
                }
              })
            }
          >
            {copied ? <Check /> : <Copy />}
            {copied ? '已复制' : ssh ? '复制 SSH 命令' : '复制安装命令'}
          </button>
          <button disabled={busy} onClick={close}>
            <RefreshCw />
            完成并刷新
          </button>
          <button
            disabled={busy}
            className="danger"
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/enrollments/' + issued.ticket.id + '/cancel', {
                  code: issued.ticket.token,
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
          onSubmit={submit(async () => {
            if (location.protocol !== 'https:') {
              notify('请通过 HTTPS 访问面板', true)
              return
            }
            const link = await api.request<{ origin: string }>('/v1/admin/enrollment-origin')
            const origin = link.origin || location.origin
            if (!/^https:\/\/(?:[a-zA-Z0-9.-]+|\[[0-9a-f:]+\])(:[0-9]+)?$/.test(origin)) {
              notify('请先核对 Agent 分发地址', true)
              return
            }
            const res = await fetch('/agent-dist/managed/sha256', {
              cache: 'no-store',
              redirect: 'error',
            })
            const hash = (await res.text()).trim()
            if (!res.ok || !/^[a-f0-9]{64}$/.test(hash)) {
              notify('请先发布新版 Agent 安装包', true)
              return
            }
            const host = identity(existing)
            const ticket = await api.request<MachineTicket>('/v1/admin/machines/invite', host)
            if (!/^[a-f0-9]{48}$/.test(ticket.token)) throw new Fault('invalid_input')
            set({ ticket, hash, origin, address: host.address.trim().toLowerCase().replace(/[.]$/, '') })
          })}
        >
          <strong>{existing.name}</strong>
          <span>{existing.address}</span>
          <small>FastCat Agent · Linux amd64 / arm64</small>
          {initial ? (
            <details
              className="pendingHosts"
              onInvalidCapture={(e) => {
                e.currentTarget.open = true
              }}
            >
              <summary>
                {ssh
                  ? '本机 SSH · ' + user + '@' + (login.address || existing.address) + ' · 端口 ' + port
                  : '命令安装 · 服务器终端'}{' '}
                · 修改
              </summary>
              <div className="stack">{settings}</div>
            </details>
          ) : (
            settings
          )}
          {existing.initially_disabled && <p>注册后保持停用，可在服务器管理中启用。</p>}
          {existing.pending_until > Date.now() / 1000 && <p>生成新命令后，之前的安装命令将失效。</p>}
          <p className="caption">
            安装凭证有效期 10 分钟。可复制命令到服务器执行，或通过本机 SSH 安装。
          </p>
          {location.protocol !== 'https:' && (
            <p role="status">当前面板使用 HTTP，请通过 HTTPS 面板生成安装命令。</p>
          )}
          <button className="primary" disabled={busy || location.protocol !== 'https:'}>
            生成安装命令
          </button>
        </form>
      )}
    </Modal>
  )
}
function ManageMachine({
  initial,
  item: original,
  close,
  create,
  data,
}: {
  initial?: 'toggle' | 'edit' | 'archive'
  data: OperationsData
  item: Machine
  close: () => void
} & CreateRoute) {
  const { api, notify } = useApp()
  const { busy, submit, run } = useTask()
  const { visit } = useSpace()
  const [linked, tab] = useState(false)
  const [mode, set] = useState<'view' | 'edit' | 'toggle' | 'archive' | 'remove'>(initial || 'view')
  const [confirmation, confirmAddress] = useState('')
  const m = mode === 'view' ? (data.hosts.data?.find((h) => h.id === original.id) ?? original) : original
  const records = data.tasks.data?.filter((t) => t.target.id === m.id) || []
  if (m.legacy && mode === 'remove')
    return <RemoveLegacy target={{ kind: 'agent', id: m.id }} close={close} />
  async function save(data: MachineInput, enabled: boolean) {
    await api.request('/v1/admin/machines/' + m.id + '/change', { ...data, version: m.version, enabled })
    notify('服务器设置已保存')
    close()
  }
  return (
    <Modal detail="large" drawer title={m.name} close={close} locked={busy}>
      {mode === 'edit' ? (
        <form className="stack" onSubmit={submit((f) => save(input(f, m.id), m.enabled))}>
          <Fields item={m} />
          <button disabled={busy} className="primary">
            保存设置
          </button>
          <button type="button" disabled={busy} onClick={() => set('view')}>
            返回
          </button>
        </form>
      ) : mode === 'archive' ? (
        <form
          className="stack"
          onSubmit={submit(async (f) => {
            await api.request('/v1/admin/machines/' + m.id + '/archive', {
              version: m.version,
              address: field(f, 'address'),
            })
            notify('已解除托管，原服务器身份已失效')
            close()
          })}
        >
          <strong>解除托管</strong>
          <p>
            请先确认流量已全部上报。解除后，主机和服务凭证将失效，地址可重新使用。历史记录、服务器上的程序和云资源都会保留。
          </p>
          <label>
            输入 {m.address} 确认
            <input
              required
              autoComplete="off"
              name="address"
              value={confirmation}
              onChange={(e) => confirmAddress(e.target.value)}
            />
          </label>
          <button className="danger" disabled={busy || confirmation.trim() !== m.address}>
            确认解除托管
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => {
              confirmAddress('')
              set('view')
            }}
          >
            返回
          </button>
        </form>
      ) : mode === 'toggle' ? (
        <div className="stack">
          <p>
            {m.enabled
              ? '停用将停止该服务器上的托管服务。无可用路径的线路将撤销授权，其他健康入口可继续接入。'
              : '启用后将恢复托管服务，线路通过健康检查后重新开放。'}
          </p>
          <button
            className="primary"
            disabled={busy}
            onClick={() => run(() => save(identity(m), !m.enabled))}
          >
            {m.enabled ? '确认停用' : '确认启用'}
          </button>
          <button disabled={busy} onClick={() => set('view')}>
            返回
          </button>
        </div>
      ) : (
        <div className="stack machineView">
          <DetailTabs
            tabs={['服务器信息', '关联节点']}
            value={linked ? '关联节点' : '服务器信息'}
            select={(name) => tab(name === '关联节点')}
          />
          {linked ? (
            <>
              {data.jobs.message}
              {data.jobs.data && (
                <LinkedNodes
                  machine={m}
                  jobs={data.jobs.data}
                  inspect={(id) => {
                    close()
                    visit('lines', { id })
                  }}
                />
              )}
            </>
          ) : (
            <>
              <div>
                <Line label="服务器编号">{m.id}</Line>
                <Line label="状态">{machineLabel(m)}</Line>
                <Line label="地址">{m.address || '未登记'}</Line>
                <Line label="地区">{m.region || '—'}</Line>
                <Line label="服务器分组">
                  {data.pools.data
                    ?.filter((p) => p.members.some((v) => v.machine === m.id))
                    .map((p) => p.name)
                    .join('、') || '未分组'}
                </Line>
                <Line label="最近心跳">{m.seen ? stamp(m.seen) : '—'}</Line>
                {m.info.os && (
                  <>
                    <Line label="系统">
                      {m.info.os} · {m.info.arch}
                    </Line>
                    <Line label="Agent 版本">{m.info.build}</Line>
                    <Line label="系统运行时间">{runtime(m.info.uptime)}</Line>
                    <Line label="CPU / 内存 / 磁盘">
                      {m.info.cpu}% / {m.info.ram}% / {m.info.disk}%
                    </Line>
                    <Line label="上传 / 下载">
                      {groupSpeed(m.info.tx, 1)} · {groupSpeed(m.info.rx, 1)}
                    </Line>
                    <Line label="TCP 连接">{m.info.connections}</Line>
                  </>
                )}
                <HostCosts host={m} />
                {m.note && <Line label="备注">{m.note}</Line>}
              </div>
              {m.services.map((s) => (
                <div key={s.id} className="machineSlot">
                  <strong>
                    {roles[s.role] || s.id} · {s.transport.toUpperCase()} {s.port || '—'}
                  </strong>
                  <small>
                    {s.standby && '备用路径 · '}
                    {s.lines.join('、') || (s.standby ? '部署中' : '未绑定线路')} ·{' '}
                    {s.healthy ? '正常' : stateLabel(s.reason)} · 已应用 {s.applied} / 目标 {s.desired}
                  </small>
                  <ServiceDetails service={s} />
                </div>
              ))}
              {!!records.length && (
                <details>
                  <summary>运维记录（{records.length}）</summary>
                  <MaintenanceRecords rows={records} />
                </details>
              )}
              {m.legacy ? (
                <>
                  <small>请先将需要保留的线路迁移到托管服务器。删除实例前可以核对关联线路。</small>
                  <button className="danger" onClick={() => set('remove')}>
                    删除实例
                  </button>
                </>
              ) : (
                <div className="actions">
                  {m.online && m.enabled && (
                    <button className="primary" onClick={() => create(m.id)}>
                      用作落地创建节点
                    </button>
                  )}

                  <button className={m.enabled ? 'danger' : ''} onClick={() => set('toggle')}>
                    {m.enabled ? '停用服务器' : '启用服务器'}
                  </button>
                  {!m.enabled &&
                    (m.services.length ? (
                      <small>迁移或归档关联线路后可解除托管。</small>
                    ) : (
                      <button className="danger" onClick={() => set('archive')}>
                        解除托管
                      </button>
                    ))}
                </div>
              )}
            </>
          )}
        </div>
      )}
    </Modal>
  )
}

function runtime(seconds?: number) {
  if (!seconds) return '未上报'
  if (seconds < 60) return '不足 1 分钟'
  return [
    Math.floor(seconds / 86400) + ' 天',
    Math.floor((seconds % 86400) / 3600) + ' 小时',
    Math.floor((seconds % 3600) / 60) + ' 分钟',
  ].join(' ')
}

function LoginCommand({ machine, close }: { machine: Machine; close: () => void }) {
  const [login, setLogin] = useState({ ...defaults, address: machine.address })
  const { notify } = useApp()
  const command = sshCommand(login.address || machine.address, login.port, login.user)
  return (
    <Modal title={machine.name + ' · SSH 登录'} close={close}>
      <div className="stack">
        <InstallSettings loginOnly value={login} onChange={setLogin} />
        {command ? (
          <textarea aria-label="SSH 登录命令" className="spec" rows={3} value={command} readOnly />
        ) : (
          <small role="alert">请检查 SSH 地址、用户名和端口。</small>
        )}
        <small>在管理电脑的终端执行。请先核对并信任主机指纹。</small>
        <button
          className="primary"
          disabled={!command}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(command)
              notify('已复制登录命令')
            } catch {
              notify('请手动复制登录命令', true)
            }
          }}
        >
          <Copy />
          复制登录命令
        </button>
      </div>
    </Modal>
  )
}

function LinkedNodes({
  machine,
  jobs,
  inspect,
}: {
  machine: Machine
  jobs: RouteJob[]
  inspect: (id: string) => void
}) {
  const nodes = jobs
    .filter((j) => ['active', 'pending'].includes(j.state))
    .flatMap((job) => {
      const matching = [
        ...job.plan.nodes,
        ...(job.plan.alternates || []).flatMap((a) => a.nodes),
      ].filter((n) => n.machine === machine.id)
      return matching.length ? [{ job, matching }] : []
    })
  const names = new Set(nodes.map(({ job }) => job.plan.input.name))
  const other = [...new Set(machine.services.flatMap((s) => s.lines || []))].filter(
    (name) => !names.has(name),
  )
  if (!nodes.length && !other.length) return <Empty>暂无关联节点</Empty>
  return (
    <div className="stack">
      {nodes.map(({ job, matching }) => (
        <div className="machineSlot" key={job.id}>
          <strong>
            {job.plan.input.name} · {job.state === 'active' ? '已部署' : '部署中'}
          </strong>
          <small>
            {[
              ...new Set(
                matching.map(
                  (n) => (roles[n.role] || n.role) + ' · ' + n.transport.toUpperCase() + ' ' + n.port,
                ),
              ),
            ].join('、')}
          </small>
          <button onClick={() => inspect(job.id)}>查看路径</button>
        </div>
      ))}
      {other.map((name) => (
        <div key={name} className="machineSlot">
          {name}
        </div>
      ))}
    </div>
  )
}
