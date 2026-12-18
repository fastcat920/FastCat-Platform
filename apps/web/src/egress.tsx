import { useState } from 'react'
import { Plus } from 'lucide-react'
import { Rules } from './network'
import { useApp, useLoad, useTask, Modal, Card, Empty } from './ui'
import type { RouteJob, Machine, EgressPolicy } from './contracts'

export function Policies() {
  const hosts = useLoad<Machine[]>('/v1/admin/machines')
  const list = useLoad<EgressPolicy[]>('/v1/admin/egress')
  const jobs = useLoad<RouteJob[]>('/v1/admin/routes')
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [edit, open] = useState<EgressPolicy | 'new'>()
  const [remove, confirm] = useState<EgressPolicy>()
  if (!list.data || !hosts.data || !jobs.data) return list.message || hosts.message || jobs.message
  const machines = hosts.data.filter((h) => h.version > 0 && !h.legacy)
  const title = (action: string) =>
    action === 'direct'
      ? '落地直出'
      : action === 'deny'
        ? '拒绝'
        : machines.find((h) => h.id === action.slice(5))?.name || action.slice(5)
  const close = () => {
    open(undefined)
    confirm(undefined)
    reload()
  }
  return (
    <Card
      title="出口与分流"
      extra={
        <button className="primary" onClick={() => open('new')}>
          <Plus />
          新建策略
        </button>
      }
    >
      {!list.data.length && (
        <Empty>默认由落地服务器直接访问目标。需要独立出口时，新建策略并在「线路管理」中应用。</Empty>
      )}
      {list.data.map((p) => {
        const links = jobs.data!.filter(
          (j) => ['pending', 'active'].includes(j.state) && j.plan.input.policy === p.id,
        )
        return (
          <article className="operatorRow" key={p.id}>
            <div className="routeHead">
              <strong>{p.name}</strong>
              <span className="caption">
                第 {p.version} 版 · {p.rules.length} 条规则
              </span>
            </div>
            <p>默认出口 · {title(p.default)}</p>
            {p.rules.length > 0 && (
              <details className="memberLog">
                <summary>按匹配顺序查看</summary>
                {p.rules.map((r) => (
                  <p key={r.priority}>
                    {[
                      r.priority,
                      r.domain,
                      r.prefix,
                      r.network?.toUpperCase(),
                      r.from && [r.from, r.to].filter(Boolean).join('–'),
                    ]
                      .filter(Boolean)
                      .join(' · ')}{' '}
                    → {title(r.action)}
                  </p>
                ))}
              </details>
            )}
            <div className="operatorActions">
              <small>
                {links.length
                  ? links
                      .map(
                        (l) =>
                          l.plan.input.name + (l.plan.policy?.version === p.version ? '' : '（待更新）'),
                      )
                      .join('、')
                  : '尚未引用'}
              </small>
              {!links.length && <button onClick={() => confirm(p)}>删除</button>}
              <button onClick={() => open(p)}>编辑</button>
            </div>
          </article>
        )
      })}
      {edit && <PolicyEditor hosts={machines} item={edit === 'new' ? undefined : edit} close={close} />}
      {remove && (
        <Modal title="删除策略？" locked={busy} close={() => confirm(undefined)}>
          <div className="stack">
            <p>将删除「{remove.name}」和该策略的分流规则，保留出口服务器。</p>
            <button
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.request('/v1/admin/egress/' + remove.id + '/remove', {
                    version: remove.version,
                  })
                  close()
                  notify('已删除策略')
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
function PolicyEditor({
  item,
  hosts,
  close,
}: {
  item?: EgressPolicy
  hosts: Machine[]
  close: () => void
}) {
  const { api, notify } = useApp()
  const { busy, run } = useTask()
  const [name, write] = useState(item?.name || '')
  const [config, set] = useState({
    default: item?.default || 'direct',
    rules: item?.rules || [],
    dns: item?.dns || '',
  })
  const outlets = Object.fromEntries(
    hosts.map((h) => [h.id, h.name + (h.enabled && h.online ? '' : '（未就绪）')]),
  )
  const source = JSON.stringify({ policies: { 策略: config }, outlets })
  return (
    <Modal title={item ? '编辑分流策略' : '新建分流策略'} close={close} locked={busy}>
      <div className="stack">
        <label>
          策略名称
          <input
            maxLength={52}
            required
            value={name}
            placeholder="视频服务"
            onChange={(e) => write(e.target.value)}
          />
        </label>
        <Rules
          busy={busy}
          source={source}
          labels={outlets}
          change={(text) => set(JSON.parse(text).policies.策略)}
        />
        <small>
          落地直出使用落地服务器自身的网络。选择其他服务器时，系统会为它部署独立出口。连接失败时拒绝该路径，避免意外直出。
        </small>
        <button
          disabled={busy || !name.trim()}
          className="primary"
          onClick={() =>
            run(async () => {
              await api.request('/v1/admin/egress/save', {
                ...config,
                id: item?.id || '',
                version: item?.version || 0,
                name: name.trim(),
              })
              notify('已保存策略，请在线路管理中应用')
              close()
            })
          }
        >
          保存策略
        </button>
      </div>
    </Modal>
  )
}
