import { EditorBar } from './ui'
import { Outlets, GroupEditor, type Outlet } from './native-egress'
import { BoardEditor, actions } from './board-route'
import { AdminTable } from './admin-table'
import { ListFilter } from './list-tools'
import type { OperationsData } from './operations'
import { useSpace } from './workspace'
import { usePageState } from './page-state'
import { useState } from 'react'
import { Plus } from 'lucide-react'
import { Rules } from './network'
import { useApp, useLoad, useTask, Modal, Card, Empty } from './ui'
import type { Machine, EgressPolicy, FrontPool } from './contracts'

function Simulation({ policy, title }: { policy: EgressPolicy; title: (action: string) => string }) {
  const { api } = useApp()
  const { busy, submit } = useTask()
  const [result, set] = useState<{
    action: string
    priority: number
    resolver: number
    depends: string
  }>()
  return (
    <details>
      <summary>目标试算</summary>
      <form
        className="stack"
        onChange={() => set(undefined)}
        onSubmit={submit(async (data) => {
          set(undefined)
          set(
            await api.request('/v1/admin/egress/' + policy.id + '/simulate', {
              version: policy.version,
              target: data.get('target'),
              network: data.get('network'),
              port: Number(data.get('port')),
              resolved: data.get('resolved'),
            }),
          )
        })}
      >
        <small>按已保存版本离线匹配，不发起 DNS 查询和出站连接。实际生效情况以落地配置为准。</small>
        <fieldset disabled={busy} className="stack">
          <label>
            目标域名或 IP
            <input required name="target" maxLength={512} placeholder="www.example.com" />
          </label>
          <div className="machineSearch">
            <label>
              网络协议
              <select name="network">
                <option value="tcp">TCP</option>
                <option value="udp">UDP</option>
              </select>
            </label>
            <label>
              目标端口
              <input name="port" type="number" required min={1} max={65535} defaultValue={443} />
            </label>
          </div>
          <label>
            解析 IP（可选）
            <input name="resolved" maxLength={64} placeholder="域名匹配 IP 规则时填写" />
          </label>
        </fieldset>
        <button type="submit" disabled={busy}>
          开始试算
        </button>
        {result && (
          <div role="status">
            {result.depends === 'geo'
              ? '第 ' + result.priority + ' 条规则需要落地规则库，当前无法确认匹配。'
              : result.depends === 'ip'
                ? '请补充解析 IP 后重试，优先级 ' + result.priority + ' 的规则需要 IP。'
                : result.depends === 'address'
                  ? '目标地址受出口保护策略限制。'
                  : (result.priority ? '命中优先级 ' + result.priority : '使用默认动作') +
                    ' · ' +
                    title(result.action)}
            {!!result.resolver && <small>DNS 规则优先级 {result.resolver}</small>}
          </div>
        )}
      </form>
    </details>
  )
}

export function Policies({ data }: { data: OperationsData }) {
  const [importing, showImport] = useState(false)
  const [tab, switchTab] = usePageState('policy-tab', '路由规则')
  const proxies = useLoad<Outlet[]>('/v1/admin/proxies')
  const hosts = data.hosts
  const list = useLoad<EgressPolicy[]>('/v1/admin/egress')
  const jobs = data.jobs
  const pools = data.pools.data || []
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const [edit, open] = useState<EgressPolicy | 'new'>()
  const { visit } = useSpace()
  const [term, search] = usePageState('policy-term', ''),
    [choice, focus] = usePageState('policy-item', ''),
    [fallback, filter] = usePageState('policy-action', ''),
    [bound, binding] = usePageState('policy-bound', '')
  const [remove, confirm] = useState<EgressPolicy>()
  if (!list.data || !hosts.data || !jobs.data) return list.message || hosts.message || jobs.message
  const machines = hosts.data.filter((h) => h.version > 0 && !h.legacy)
  const title = (action: string) =>
    action === 'direct'
      ? '落地直出'
      : action === 'deny'
        ? '拒绝'
        : action.startsWith('proxy:')
          ? proxies.data?.find((p) => 'proxy:' + p.id === action)?.name || '指定代理出口'
          : action.startsWith('dns:')
            ? '指定 DNS'
            : action.startsWith('pool:')
              ? '分组 · ' + (pools.find((p) => p.id === action.slice(5))?.name || action.slice(5))
              : machines.find((h) => h.id === action.slice(5))?.name || action.slice(5)
  const parents = (p: EgressPolicy) =>
    list.data!.filter((g) => g.board?.action === 'group' && g.board.match.includes(p.id))
  const attached = (p: EgressPolicy) => {
    const refs = new Set([p.id, ...parents(p).map((g) => g.id)])
    return jobs.data!.filter(
      (j) => ['pending', 'active'].includes(j.state) && refs.has(j.plan.input.policy || ''),
    )
  }
  const visible = list.data
    .filter((p) => (p.board?.action === 'group') === (tab === '路由组'))
    .filter(
      (p) =>
        (!fallback || p.default === fallback) &&
        (!bound || attached(p).some((j) => j.plan.line === bound)) &&
        [
          p.id,
          p.name,
          title(p.default),
          p.number,
          p.board && actions[p.board.action],
          ...(p.board?.match || []),
          ...p.rules.map((r) =>
            [r.domain, r.prefix, r.network, r.from, r.to, title(r.action)].join(' '),
          ),
          ...attached(p).map((j) => j.plan.input.name),
        ]
          .join(' ')
          .toLowerCase()
          .includes(term.trim().toLowerCase()),
    )
  const current = visible.find((x) => x.id === choice)
  const close = () => {
    open(undefined)
    confirm(undefined)
    reload()
  }
  return (
    <>
      <div className="taskBar">
        <div className="operatorActions" role="group" aria-label="路由配置">
          {['路由规则', '出口管理', '路由组'].map((x) => (
            <button
              key={x}
              aria-pressed={tab === x}
              className={tab === x ? 'primary' : ''}
              onClick={() => {
                switchTab(x)
                search('')
                filter('')
                binding('')
                focus('')
              }}
            >
              {x}
            </button>
          ))}
        </div>
        <small>
          {tab === '路由组'
            ? '将多条规则按顺序组合，再到节点管理应用。'
            : tab === '出口管理'
              ? '维护独立出口，供路由规则或节点选择。'
              : '按目标匹配出口，未命中时使用默认动作。'}
        </small>
      </div>
      {importing && (
        <Modal drawer title="批量导入路由" close={() => showImport(false)} locked={busy}>
          <form
            className="stack"
            onSubmit={(e) => {
              e.preventDefault()
              const raw = String(new FormData(e.currentTarget).get('rows'))
              run(async () => {
                let rows
                try {
                  rows = JSON.parse(raw)
                } catch {
                  notify('请填写有效的 JSON 数组', true)
                  return
                }
                const result = await api.request<{ rules: number; outlets: number }>(
                  '/v1/admin/egress/import',
                  rows,
                )
                showImport(false)
                reload()
                notify('已导入 ' + result.rules + ' 条规则和 ' + result.outlets + ' 个出口')
              })
            }}
          >
            <label>
              FCBoard 路由数组
              <textarea
                name="rows"
                required
                rows={14}
                spellCheck={false}
                placeholder={
                  '[{"remarks":"示例","match":["geosite:bbc"],"action":"route","action_value":{"protocol":"freedom"}}]'
                }
              />
            </label>
            <small>
              每次最多 32 条。匹配值可用数组或换行文本，动作值可用 JSON 对象或字符串。同批相同的
              SS、SOCKS5 出站会合并，任一条不支持则全部取消。
            </small>
            <button disabled={busy} className="primary">
              确认导入
            </button>
          </form>
        </Modal>
      )}
      {tab === '出口管理' ? (
        <Card title="出口管理">
          {proxies.data ? <Outlets rows={proxies.data} policies={list.data} /> : proxies.message}
        </Card>
      ) : (
        <Card
          title="路由管理"
          extra={
            <div className="operatorActions">
              {tab === '路由规则' && <button onClick={() => showImport(true)}>批量导入</button>}
              <button className="primary" onClick={() => open('new')}>
                <Plus />
                {tab === '路由组' ? '新建路由组' : '添加路由'}
              </button>
            </div>
          }
        >
          {
            <>
              <ListFilter result={visible && '共 ' + visible.length + ' 条'}>
                <div className="finder">
                  <input
                    type="search"
                    aria-label="搜索路由"
                    placeholder="路由、节点或匹配目标"
                    value={term}
                    onChange={(e) => search(e.target.value)}
                  />
                  <select
                    aria-label="按默认出口筛选"
                    value={fallback}
                    onChange={(e) => filter(e.target.value)}
                  >
                    <option value="">全部出口</option>
                    {[...new Set(list.data.map((p) => p.default))].map((id) => (
                      <option key={id} value={id}>
                        {title(id)}
                      </option>
                    ))}
                  </select>
                  <select
                    aria-label="按关联节点筛选"
                    value={bound}
                    onChange={(e) => binding(e.target.value)}
                  >
                    <option value="">全部关联节点</option>
                    {jobs.data
                      .filter((j) => j.state === 'active' && j.plan.input.policy)
                      .map((j) => (
                        <option key={j.id} value={j.plan.line}>
                          {j.plan.input.name}
                        </option>
                      ))}
                  </select>
                </div>
              </ListFilter>
              {list.data.length > 0 && !visible.length ? (
                <Empty>没有匹配的路由</Empty>
              ) : (
                <AdminTable
                  label="路由列表"
                  items={visible}
                  rowKey={(p) => p.id}
                  columns={[
                    ['ID', (p) => p.number || p.id],
                    [
                      '备注',
                      (p) => (
                        <button className="itemName" onClick={() => focus(p.id)}>
                          {p.name}
                        </button>
                      ),
                    ],
                    [
                      '匹配数量',
                      (p) => {
                        const n = p.board?.match.length ?? p.rules.length
                        return n ? '匹配 ' + n + ' 条规则' : '无规则时默认'
                      },
                    ],
                    [
                      '动作',
                      (p) =>
                        p.board ? (
                          <>
                            {actions[p.board.action]}{' '}
                            {p.board.action_value.startsWith('proxy:') && (
                              <small>
                                {
                                  proxies.data?.find((x) => 'proxy:' + x.id === p.board?.action_value)
                                    ?.name
                                }
                              </small>
                            )}
                            {p.board.unsupported && (
                              <small className="danger">草稿 · {p.board.unsupported}</small>
                            )}
                          </>
                        ) : (
                          [...new Set([...p.rules.map((r) => title(r.action)), title(p.default)])].join(
                            '、',
                          )
                        ),
                    ],
                    ['关联节点', (p) => new Set(attached(p).map((j) => j.plan.line)).size + ' 个'],
                    [
                      '操作',
                      (p) => (
                        <>
                          <button onClick={() => open(p)}>编辑</button>
                          <button
                            onClick={() => open({ ...p, id: '', version: 0, name: p.name + ' 副本' })}
                          >
                            复制路由
                          </button>
                          <button
                            disabled={!!attached(p).length || !!parents(p).length}
                            onClick={() => confirm(p)}
                          >
                            删除
                          </button>
                        </>
                      ),
                    ],
                  ]}
                />
              )}
              {!visible.length && <Empty>暂无匹配记录</Empty>}
              {current && (
                <Modal
                  drawer
                  title={current.name + ' · 第 ' + current.version + ' 版'}
                  close={() => focus('')}
                >
                  <article className="stack">
                    {current.board ? (
                      <>
                        <strong>{actions[current.board.action]}</strong>
                        {current.board.unsupported && (
                          <small className="danger">草稿 · {current.board.unsupported}</small>
                        )}
                        <div style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                          {current.board.match
                            .map((x) =>
                              current.board?.action === 'group'
                                ? list.data?.find((r) => r.id === x)?.name || x
                                : x,
                            )
                            .join('\n') || '无规则时默认'}
                        </div>
                      </>
                    ) : (
                      <>
                        <small>优先级由小到大，首先命中的规则生效。</small>
                        {current.rules.map((r) => (
                          <div key={r.priority} className="taskBar">
                            <div>
                              <strong>
                                {r.priority} · {r.domain || r.prefix || '任意目标'}
                              </strong>
                              <small>
                                {r.network?.toUpperCase() || '全部协议'} ·{' '}
                                {r.from ? [r.from, r.to].filter(Boolean).join('–') : '全部端口'}
                              </small>
                            </div>
                            <span>{title(r.action)}</span>
                          </div>
                        ))}
                        <strong>未命中时 · {title(current.default)}</strong>
                        {current.dns && <small>DNS · {current.dns}</small>}
                      </>
                    )}
                    {!current.board?.unsupported && (
                      <Simulation
                        key={current.id + ':' + current.version}
                        policy={current}
                        title={title}
                      />
                    )}
                    {parents(current).length > 0 && (
                      <small>
                        被路由组{' '}
                        {parents(current)
                          .map((g) => g.name)
                          .join('、')}{' '}
                        引用，删除前请先移出路由组。
                      </small>
                    )}
                    <h3>关联节点</h3>
                    {!attached(current).length && <Empty>尚未引用</Empty>}
                    {attached(current).map((j) => (
                      <div key={j.id} className="taskBar">
                        <div>
                          {j.plan.input.name}
                          <small>
                            {j.state === 'pending' ? '正在部署' : '已部署'} · {j.plan.policy?.name} 第{' '}
                            {j.plan.policy?.version} 版{' '}
                            {j.plan.input.policy === current.id &&
                              j.plan.policy?.version !== current.version &&
                              ' · 存在新版'}
                          </small>
                        </div>
                        <button
                          onClick={() =>
                            visit(
                              'lines',
                              j.state === 'pending' ? { id: j.id } : { filter: 'node', id: j.plan.line },
                            )
                          }
                        >
                          前往节点管理
                        </button>
                      </div>
                    ))}
                    {!!attached(current).length && (
                      <small>
                        {current.board?.action === 'group'
                          ? '落地每 30 秒检查更新，实际生效取决于落地同步和规则库加载结果。'
                          : '先移除所有引用再删除路由。修改普通静态路由后需重新部署。'}
                      </small>
                    )}
                  </article>
                </Modal>
              )}
            </>
          }
          {edit && tab === '路由组' && (
            <GroupEditor rows={list.data} item={edit === 'new' ? undefined : edit} close={close} />
          )}
          {edit &&
            tab !== '路由组' &&
            (edit === 'new' || edit.board ? (
              <BoardEditor
                proxies={proxies.data || []}
                pools={pools}
                hosts={machines}
                item={edit === 'new' ? undefined : edit}
                close={close}
              />
            ) : (
              <PolicyEditor pools={pools} hosts={machines} item={edit} close={close} />
            ))}
          {remove && (
            <Modal title="删除路由？" locked={busy} close={() => confirm(undefined)}>
              <div className="stack">
                <p>将删除「{remove.name}」和该路由的分流规则，保留出口服务器。</p>
                <button
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await api.request('/v1/admin/egress/' + remove.id + '/remove', {
                        version: remove.version,
                      })
                      close()
                      notify('已删除路由')
                    })
                  }
                >
                  确认删除
                </button>
              </div>
            </Modal>
          )}
        </Card>
      )}
    </>
  )
}
function PolicyEditor({
  pools,
  item,
  hosts,
  close,
}: {
  pools: FrontPool[]
  item?: EgressPolicy
  hosts: Machine[]
  close: () => void
}) {
  const { api, notify } = useApp()
  const { busy, run } = useTask()
  const [name, write] = useState(item?.name || '')
  const [editing, editRule] = useState(false)
  const [config, set] = useState({
    default: item?.default || 'direct',
    rules: item?.rules || [],
    dns: item?.dns || '',
  })
  const outlets = Object.fromEntries([
    ...hosts.map((h) => ['exit:' + h.id, h.name + (h.enabled && h.online ? '' : '（未就绪）')]),
    ...pools
      .filter((p) => p.members.length > 0 && p.members.length <= 8)
      .map((p) => ['pool:' + p.id, '出口组 · ' + p.name]),
  ])
  return (
    <Modal title={item?.id ? '编辑路由' : '添加路由'} close={close} locked={busy}>
      <div className="stack">
        <label>
          备注
          <input
            maxLength={52}
            required
            value={name}
            placeholder="视频服务"
            onChange={(e) => write(e.target.value)}
          />
        </label>
        <Rules onEditing={editRule} busy={busy} policy={config} labels={outlets} change={set} />
        <small>
          落地直出使用落地服务器自身的网络。可选择服务器或出口组。出口组按节点分配并预部署备选路径，所选出口不可用时不会改成直出。
        </small>
        <EditorBar busy={busy}>
          <button
            disabled={busy || editing || !name.trim()}
            className="primary"
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/egress/save', {
                  ...config,
                  id: item?.id || '',
                  version: item?.version || 0,
                  name: name.trim(),
                })
                notify('已保存路由，请在节点管理中应用')
                close()
              })
            }
          >
            保存路由
          </button>
        </EditorBar>
      </div>
    </Modal>
  )
}
