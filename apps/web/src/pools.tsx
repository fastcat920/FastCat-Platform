import { useState } from 'react'
import { Plus, ArrowUp, ArrowDown, Trash2 } from 'lucide-react'
import { Card, Empty, field, Modal, useApp, useLoad, useTask } from './ui'
import type { FrontPool, Machine, RouteJob } from './contracts'

export const modes: Record<string, string> = {
  auto: '自动优选',
  failover: '主备切换',
  weighted: '按权重分配',
  fixed: '固定首选',
}
const hints: Record<string, string> = {
  auto: '客户端同时验证健康入口，使用最先连接成功的入口。',
  failover: '按列表顺序优先连接，当前入口不可用时尝试下一台。',
  weighted: '按设备和线路稳定分配，权重越高，分到的设备越多。故障时尝试其他入口。',
  fixed: '只部署列表第一台前置，不自动切换。',
}

export function FrontPools() {
  const pools = useLoad<FrontPool[]>('/v1/admin/front-pools')
  const hosts = useLoad<Machine[]>('/v1/admin/machines')
  const routes = useLoad<RouteJob[]>('/v1/admin/routes')
  const { reload, notify, api } = useApp()
  const { busy, run } = useTask()
  const [edit, open] = useState<FrontPool | 'new'>()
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
    <Card
      title="前置组"
      extra={
        <button className="primary" disabled={!machines.length} onClick={() => open('new')}>
          <Plus />
          新建前置组
        </button>
      }
    >
      {!pools.data.length && (
        <Empty>
          {machines.length
            ? '多个入口可以共用一条客户端线路。配置前置组后，在创建线路时选择该组。'
            : '请先添加服务器。'}
        </Empty>
      )}
      {pools.data.map((p) => {
        const links = routes.data!.filter(
          (j) => ['pending', 'active'].includes(j.state) && j.plan.input.pool === p.id,
        )
        return (
          <article className="operatorRow" key={p.id}>
            <div className="routeHead">
              <strong>{p.name}</strong>
              <span className="caption">
                {modes[p.strategy]} · 第 {p.version} 版
              </span>
            </div>
            <div className="poolTokens">
              {p.members.map((m, i) => {
                const h = get(m.machine)
                return (
                  <span key={m.machine} className="hop">
                    {i + 1}. {h?.name || m.machine}
                    {p.strategy === 'weighted' ? ' · 权重 ' + m.weight : ''}
                    <small>
                      {h?.enabled && h.online ? '在线' : h?.enabled ? '离线' : '已停用'}
                      {p.strategy === 'fixed' && i > 0 ? ' · 未启用' : ''}
                    </small>
                  </span>
                )
              })}
            </div>
            <div className="operatorActions">
              <small>
                {links.length
                  ? '引用线路 · ' + [...new Set(links.map((l) => l.plan.input.name))].join('、')
                  : '尚未引用'}
              </small>
              {!links.length && <button onClick={() => confirm(p)}>删除</button>}
              <button onClick={() => open(p)}>编辑</button>
            </div>
          </article>
        )
      })}
      {edit && <PoolForm item={edit === 'new' ? undefined : edit} hosts={machines} close={close} />}
      {remove && (
        <Modal title="删除前置组？" close={() => confirm(undefined)} locked={busy}>
          <div className="stack">
            <p>将删除「{remove.name}」的分配设置，保留所有服务器。</p>
            <button
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/front-pools/' + remove.id + '/remove', {
                    version: remove.version,
                  })
                  notify('已删除前置组')
                  close()
                })
              }
            >
              确认删除
            </button>
          </div>
        </Modal>
      )}
    </Card>
  )
}
function PoolForm({ item, hosts, close }: { item?: FrontPool; hosts: Machine[]; close: () => void }) {
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [strategy, choose] = useState(item?.strategy || 'auto')
  const [members, change] = useState(item?.members || [])
  const move = (i: number, n: number) => {
    const copy = members.slice()
    copy.splice(n, 0, ...copy.splice(i, 1))
    change(copy)
  }
  const choices = hosts.filter((h) => !members.some((m) => m.machine === h.id))
  return (
    <Modal title={item ? '编辑前置组' : '新建前置组'} close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          await api.request('/v1/admin/front-pools/save', {
            id: item?.id || '',
            version: item?.version || 0,
            name: field(f, 'name'),
            strategy,
            members,
          })
          notify('前置组已保存')
          close()
        })}
      >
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
              {strategy === 'weighted' && (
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
            添加前置成员
            <select
              value=""
              disabled={members.length >= 8 || !choices.length}
              onChange={(e) => change([...members, { machine: e.target.value, weight: 1 }])}
            >
              <option value="" disabled>
                已选 {members.length} / 8 台
              </option>
              {choices.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name} · {h.enabled && h.online ? h.region || h.address : '未就绪'}
                </option>
              ))}
            </select>
          </label>
        </div>
        {item && <small>此处保存新版本。已运行的线路在重新部署后更新。</small>}
        <button className="primary" disabled={busy || !members.length}>
          保存前置组
        </button>
      </form>
    </Modal>
  )
}
