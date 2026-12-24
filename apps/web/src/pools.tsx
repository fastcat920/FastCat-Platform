import { SortRecords } from './admin-actions'
import { roles } from './enrollment'
import { RowActions } from './list-tools'
import type { OperationsData } from './operations'
import { useEffect, useState } from 'react'
import { errors } from './api'
import { Plus, ArrowUp, ArrowDown, Trash2 } from 'lucide-react'
import { Empty, field, Modal, useApp, useTask, useLoad } from './ui'
import type { FrontPool, Machine, RoutePlan, EgressPolicy } from './contracts'

export function usesPool(plan: RoutePlan, id: string) {
  return (
    plan.input.pool === id ||
    plan.input.entry_pools?.includes(id) ||
    plan.bindings?.some((b) => b.pool.id === id)
  )
}
export const modes: Record<string, string> = {
  auto: '自动优选',
  failover: '主备切换',
  weighted: '按权重分配',
  least: '最少负载',
  fixed: '固定首选',
}
const hints: Record<string, string> = {
  auto: '入口由客户端优先使用最先成功的一台。其余角色按已分配的主用服务数从少到多选择。',
  failover: '按列表顺序优先连接，当前入口不可用时尝试下一台。',
  least:
    '入口按活跃转发数与权重的比值优先选低负载服务器。同负载时按权重分配。中继和落地按主用服务数与权重分配。',
  weighted: '入口按设备和线路分配，其余角色按线路分配。权重越高，被选为主用的概率越大。',
  fixed: '只部署列表第一台，不自动切换。',
}

export function ServerGroups({
  data,
  selected,
  initial,
}: {
  data: OperationsData
  selected: string[]
  initial?: string
}) {
  const pools = data.pools
  const policies = useLoad<EgressPolicy[]>('/v1/admin/egress')
  const hosts = data.hosts
  const sync = data.sync
  const routes = data.jobs
  const { reload, notify, api } = useApp()
  const { busy, run } = useTask()
  const [edit, open] = useState<FrontPool | 'new'>()
  const [shortcut, setShortcut] = useState(initial)
  useEffect(() => {
    // Let the parent drawer enter the top layer before opening the editor.
    if (!shortcut || !pools.data) return
    open(pools.data.find((p) => p.id === shortcut))
    setShortcut(undefined)
  }, [shortcut, pools.data])
  const [remove, confirm] = useState<FrontPool>()
  const close = () => {
    open(undefined)
    confirm(undefined)
    reload()
  }
  if (!pools.data || !hosts.data || !routes.data) return pools.message || hosts.message || routes.message
  const machines = hosts.data.filter((h) => !h.legacy && h.version > 0)
  const get = (id: string) => machines.find((h) => h.id === id)
  return (
    <div className="stack poolManager">
      <div className="operatorActions">
        <SortRecords kind="front-pools" items={pools.data} />
        <button className="primary" onClick={() => open('new')}>
          <Plus />
          创建服务器分组
        </button>
      </div>
      {!!selected.length && (
        <p>
          已选 {selected.length} 台 · {selected.map((id) => get(id)?.name || id).join('、')}
          。选择分组的「操作」加入或移出，保存前可核对名单。
        </p>
      )}
      <small>服务器可加入多个分组。仅引用整组的线路跟随成员调整。</small>
      {sync.message}
      {!pools.data.length && (
        <Empty>
          {machines.length
            ? '按地区、用途或供应商组织服务器，同一台可加入多个分组。'
            : '可以先创建空分组，再添加服务器。'}
        </Empty>
      )}
      {pools.data.map((p) => {
        const refs =
          policies.data?.filter((s) =>
            [s.default, ...s.rules.map((r) => r.action)].includes('pool:' + p.id),
          ) || []
        const progress = sync.data?.filter((row) => row.pool === p.id) || []
        const links = routes.data!.filter(
          (j) => ['pending', 'active'].includes(j.state) && usesPool(j.plan, p.id),
        )
        const usage = [
          ...new Set(
            p.members.flatMap((m) => get(m.machine)?.services.map((s) => roles[s.role] || s.role) ?? []),
          ),
        ]
        const memberIDs = new Set(p.members.map((m) => m.machine))
        const added = selected.filter((id) => !memberIDs.has(id))
        const kept = p.members.filter((m) => !selected.includes(m.machine))
        return (
          <article className="poolRecord" key={p.id}>
            <div className="poolCaption">
              <button className="itemName" onClick={() => open(p)}>
                {p.name}
              </button>
              <span>{p.members.length} 台</span>
              <small>
                {modes[p.strategy]} · 第 {p.version} 版
              </small>
            </div>
            <small>用途 · {usage.join('、') || '未分配'}</small>
            {!!p.members.length && (
              <details>
                <summary>成员与权重</summary>
                <div className="poolTokens">
                  {p.members.map((m, i) => {
                    const h = get(m.machine)
                    return (
                      <span key={m.machine} className="hop">
                        {i + 1}. {h?.name || m.machine}
                        {p.strategy === 'weighted' || p.strategy === 'least'
                          ? ' · 权重 ' + m.weight
                          : ''}
                        <small>
                          {h?.enabled && h.online ? '在线' : h?.enabled ? '离线' : '已停用'}
                          {p.strategy === 'fixed' && i > 0 ? ' · 未启用' : ''}
                        </small>
                      </span>
                    )
                  })}
                </div>
              </details>
            )}
            {refs.length > 0 && <small>路由管理 · {refs.map((x) => x.name).join('、')}</small>}
            {progress.map((row) => (
              <div key={row.line} className="poolSyncRow">
                <span>{row.name}</span>
                <span className={row.state === 'failed' ? 'routeState warn' : 'caption'}>
                  {
                    (
                      {
                        queued: '已排队',
                        deploying: '正在验证新路径',
                        waiting: '等待部署完成',
                        paused: '重新启用后同步',
                        failed: '同步失败，保留原线路',
                      } as Record<string, string>
                    )[row.state]
                  }
                </span>
                {row.state === 'failed' && (
                  <small>
                    {errors[row.reason] || syncReason[row.reason] || '请在「任务中心」查看部署记录。'}
                  </small>
                )}
              </div>
            ))}
            <div className="operatorActions">
              <small>
                {links.length
                  ? '关联节点 · ' + [...new Set(links.map((l) => l.plan.input.name))].join('、')
                  : '尚未引用'}
              </small>
              <RowActions>
                {' '}
                {links.some(
                  (l) =>
                    l.state === 'active' &&
                    (l.plan.input.pool === p.id
                      ? l.plan.pool_version || 0
                      : l.plan.bindings?.find((b) => b.pool.id === p.id)?.pool.version || 0) < p.version,
                ) &&
                  (!progress.length || progress.some((r) => r.state === 'failed')) && (
                    <button
                      disabled={busy}
                      onClick={() =>
                        run(async () => {
                          await api.request('/v1/admin/front-pools/' + p.id + '/sync', {
                            version: p.version,
                          })
                          notify('已提交同步，检查通过后切换路径')
                          reload()
                        })
                      }
                    >
                      {progress.length ? '重试同步' : '同步关联线路'}
                    </button>
                  )}
                {!links.length && !refs.length && <button onClick={() => confirm(p)}>删除</button>}
                {!!added.length && (
                  <button
                    onClick={() =>
                      open({
                        ...p,
                        members: [...p.members, ...added.map((machine) => ({ machine, weight: 1 }))],
                      })
                    }
                  >
                    加入所选（{added.length}）
                  </button>
                )}
                {kept.length !== p.members.length && (
                  <button onClick={() => open({ ...p, members: kept })}>
                    移出所选（{p.members.length - kept.length}）
                  </button>
                )}
                <button onClick={() => open(p)}>编辑</button>
              </RowActions>{' '}
            </div>
          </article>
        )
      })}
      {edit && (
        <PoolForm
          affected={
            edit === 'new'
              ? 0
              : new Set(
                  routes.data
                    .filter((j) => ['active', 'pending'].includes(j.state) && usesPool(j.plan, edit.id))
                    .map((j) => j.plan.line),
                ).size
          }
          item={edit === 'new' ? undefined : edit}
          selected={selected}
          hosts={machines}
          close={close}
        />
      )}
      {remove && (
        <Modal title="删除服务器分组？" close={() => confirm(undefined)} locked={busy}>
          <div className="stack">
            <p>将删除「{remove.name}」的分配设置，保留所有服务器。</p>
            <button
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/front-pools/' + remove.id + '/remove', {
                    version: remove.version,
                  })
                  notify('已删除服务器分组')
                  close()
                })
              }
            >
              确认删除
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}
const syncReason: Record<string, string> = {
  operator: '已取消本次变更。',
  service_failed: '服务启动失败，请检查端口占用。',
  public_probe: '请检查入口连通性和防火墙。',
  probe_authorization: '请检查设备授权和服务器时间。',
  probe_transfer: '请检查双向数据传输。',
  probe_meter: '请检查落地计量上报。',
}
function PoolForm({
  item,
  hosts,
  selected,
  close,
  affected,
}: {
  item?: FrontPool
  selected: string[]
  hosts: Machine[]
  close: () => void
  affected: number
}) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [autoSync, setAuto] = useState(true)
  const [strategy, choose] = useState(item?.strategy || 'auto')
  const [members, change] = useState(
    item?.members || selected.map((machine) => ({ machine, weight: 1 })),
  )
  const move = (i: number, n: number) => {
    const copy = members.slice()
    copy.splice(n, 0, ...copy.splice(i, 1))
    change(copy)
  }
  const choices = hosts.filter((h) => !members.some((m) => m.machine === h.id))
  return (
    <Modal title={item ? '编辑服务器分组' : '创建服务器分组'} close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          await api.request('/v1/admin/front-pools/save', {
            id: item?.id || '',
            version: item?.version || 0,
            name: field(f, 'name'),
            strategy,
            members,
            sync_routes: autoSync,
          })
          notify('服务器分组已保存')
          close()
        })}
      >
        {selected.length > 0 && item && (
          <small>保存后将包含 {members.length} 台服务器，未列出的成员不属于该组。</small>
        )}
        <label>
          组名称
          <input name="name" required maxLength={52} placeholder="亚太接入" defaultValue={item?.name} />
        </label>
        <label>
          分配策略
          <select value={strategy} onChange={(e) => choose(e.target.value)}>
            {Object.entries(modes).map(([id, n]) => (
              <option key={id} value={id}>
                {n}
              </option>
            ))}
          </select>
          <small>{hints[strategy]}</small>
        </label>
        <div className="poolEditor">
          {members.map((m, i) => (
            <div key={m.machine} className="poolMember">
              <span>
                {i + 1}. {hosts.find((h) => h.id === m.machine)?.name || m.machine}
              </span>
              {(strategy === 'weighted' || strategy === 'least') && (
                <input
                  aria-label={'权重 ' + (i + 1)}
                  type="number"
                  min={1}
                  max={100}
                  required
                  value={m.weight || ''}
                  onChange={(e) =>
                    change(members.map((x) => (x === m ? { ...x, weight: Number(e.target.value) } : x)))
                  }
                />
              )}
              <button type="button" aria-label="上移" disabled={i === 0} onClick={() => move(i, i - 1)}>
                <ArrowUp />
              </button>
              <button
                type="button"
                aria-label="下移"
                disabled={i === members.length - 1}
                onClick={() => move(i, i + 1)}
              >
                <ArrowDown />
              </button>
              <button
                type="button"
                aria-label="移除成员"
                onClick={() => change(members.filter((x) => x !== m))}
              >
                <Trash2 />
              </button>
            </div>
          ))}
          <label>
            添加服务器成员
            <select
              value=""
              disabled={members.length >= 128 || !choices.length}
              onChange={(e) => change([...members, { machine: e.target.value, weight: 1 }])}
            >
              <option value="" disabled>
                已选 {members.length} / 128 台
              </option>
              {choices.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name} · {h.enabled && h.online ? h.region || h.address : '未就绪'}
                </option>
              ))}
            </select>
          </label>
        </div>
        <small>
          {affected
            ? '该组已有线路引用，请保留 1 至 8 台成员。'
            : '可先保存空分组。整组参与调度时支持 1 至 8 台，其余可按需选用。'}
        </small>
        {item && affected > 0 && (
          <div className="poolSyncToggle">
            <label className="check">
              <input type="checkbox" checked={autoSync} onChange={(e) => setAuto(e.target.checked)} />
              自动同步到 {affected} 条关联线路
            </label>
            <small>
              {autoSync
                ? '调整成员、顺序、权重或策略后，逐条验证并切换。失败时继续使用原线路。仅改名不会触发部署。'
                : '仅保存服务器分组，稍后可在列表同步关联线路。'}
            </small>
          </div>
        )}
        <button
          className="primary"
          disabled={
            busy || members.length > 128 || (!!affected && (!members.length || members.length > 8))
          }
        >
          保存服务器分组
        </button>
      </form>
    </Modal>
  )
}
