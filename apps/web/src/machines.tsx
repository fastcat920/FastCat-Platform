import { RemoveLegacy } from './legacy-removal'
import { installCommand, roles } from './enrollment'
import { Maintenance } from './maintenance'
import { Monitoring, ServiceDetails, stateLabel, stamp } from './monitor'
import { Policies } from './egress'
import { FrontPools } from './pools'
import { RouteList } from './routes'
import { useEffect, useState } from 'react'
import { Plus, Server, Copy, Check, RefreshCw } from 'lucide-react'
import { Card, Empty, Modal, Line, at, bytes, field, useApp, useLoad, useTask } from './ui'
import type { Machine, MachineTicket, MachineInput, MachineOnboarding } from './contracts'
import { Fault } from './api'
import './machines.css'

export const machineLabel = (m: Machine) =>
  m.pending_until ? '待接入' : !m.enabled ? '已停用' : m.online ? '在线' : m.seen ? '离线' : '等待心跳'
const identity = (m: Machine): MachineInput => ({
  id: m.id,
  name: m.name,
  address: m.address,
  region: m.region,
  note: m.note,
})
export function MachineConsole() {
  const { api } = useApp()
  const [initial, chooseHost] = useState('')
  const sections = [
    ['hosts', '服务器'],
    ['routes', '线路管理'],
    ['pools', '前置组'],
    ['egress', '出口与分流'],
    ['monitor', '运行监控'],
    ['maintenance', '批量运维'],
  ]
  const [active, select] = useState(
    () => sections.find(([id]) => id === api.session.section('servers'))?.[0] || 'hosts',
  )
  useEffect(() => api.session.remember('servers', active), [active, api])
  return (
    <div className="stack">
      <div className="networkTabs" role="group" aria-label="网络管理">
        {sections.map(([id, name]) => (
          <button
            key={id}
            aria-pressed={active === id}
            onClick={() => {
              chooseHost('')
              select(id)
            }}
          >
            {name}
          </button>
        ))}
      </div>
      {active === 'hosts' && (
        <MachineList
          create={(id) => {
            chooseHost(id)
            select('routes')
          }}
        />
      )}
      {active === 'routes' && <RouteList seed={initial} clearSeed={() => chooseHost('')} />}
      {active === 'pools' && <FrontPools />}
      {active === 'egress' && <Policies />}
      {active === 'monitor' && <Monitoring />}
      {active === 'maintenance' && <Maintenance />}
    </div>
  )
}

type DialogState = { kind: 'create' } | { kind: 'manage' | 'reissue'; item: Machine }

type CreateRoute = { create: (id: string) => void }
function MachineList({ create }: CreateRoute) {
  const { data: items, message } = useLoad<Machine[]>('/v1/admin/machines')
  const { reload } = useApp()
  const [dialog, open] = useState<DialogState>()
  const [query, search] = useState('')
  const [role, setRole] = useState('')
  const close = () => {
    open(undefined)
    reload()
  }
  if (message || !items) return message
  const matches = items.filter(
    (m) =>
      (!role || m.services.some((s) => s.role === role)) &&
      [m.name, m.id, m.address, m.region, m.note]
        .join(' ')
        .toLowerCase()
        .includes(query.toLowerCase().trim()),
  )
  return (
    <div className="stack">
      <Card
        title="服务器"
        extra={
          <button className="primary" onClick={() => open({ kind: 'create' })}>
            <Plus />
            添加服务器
          </button>
        }
      >
        <div className="machineSearch">
          <input
            type="search"
            aria-label="搜索服务器"
            placeholder="名称、地区、地址或备注"
            value={query}
            onChange={(e) => search(e.target.value)}
          />
          <select aria-label="按角色筛选" value={role} onChange={(e) => setRole(e.target.value)}>
            <option value="">全部角色</option>
            {Object.entries(roles).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </div>
        <p className="caption machineCount">
          {items.filter((m) => m.online && m.enabled).length} 台在线 ·{' '}
          {items.filter((m) => m.pending_until).length} 台待接入 · 当前显示 {matches.length} 台
        </p>
        {!matches.length && (
          <Empty>
            {items.length
              ? '没有匹配的服务器'
              : '添加一台 Linux 服务器，接入后即可在创建线路时分配角色。'}
          </Empty>
        )}
        {matches.map((m) => (
          <article className="machineRow" key={m.id} aria-label={m.name}>
            <div>
              <strong>
                <Server />
                {m.name}
              </strong>
              <small>{[m.region, m.address || m.id].filter(Boolean).join(' · ')}</small>
            </div>
            <div>
              <span className={m.online && m.enabled ? 'success' : 'caption'}>{machineLabel(m)}</span>
              <small>
                {m.legacy ? '原单实例 · ' : ''}
                {[...new Set(m.services.map((s) => roles[s.role] || '独立服务'))].join(' / ') ||
                  (m.pending_until ? '凭证已生成' : '未分配角色')}
              </small>
            </div>
            <div>
              {m.info.os ? (
                <>
                  <span>
                    CPU {m.info.cpu}% · 内存 {m.info.ram}%
                  </span>
                  <small>
                    {m.info.arch} · {m.info.build}
                  </small>
                </>
              ) : (
                <small>
                  {m.seen
                    ? at(m.seen)
                    : m.pending_until
                      ? '凭证有效至 ' + at(m.pending_until)
                      : '未收到心跳'}
                </small>
              )}
            </div>
            <button onClick={() => open({ kind: m.pending_until ? 'reissue' : 'manage', item: m })}>
              {m.pending_until ? '重新签发' : '管理'}
            </button>
          </article>
        ))}
      </Card>
      {dialog?.kind === 'manage' && <ManageMachine item={dialog.item} close={close} create={create} />}
      {dialog && dialog.kind !== 'manage' && (
        <AddMachine
          existing={dialog.kind === 'reissue' ? dialog.item : undefined}
          close={close}
          create={create}
        />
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
  existing,
  close,
  create,
}: { existing?: Machine; close: () => void } & CreateRoute) {
  const { api, notify } = useApp()
  const { busy, submit, run } = useTask()
  const [issued, set] = useState<{ ticket: MachineTicket; hash: string; address: string }>()
  const [copied, check] = useState(false)
  const [ssh, setSSH] = useState(false)
  const [port, setPort] = useState('22')
  const [join, update] = useState('pending')
  const [failed, setFailed] = useState(false)
  const id = issued?.ticket.id
  const expiry = issued?.ticket.expires
  useEffect(() => {
    if (!id || !expiry) return
    let stopped = false
    let timer: number | undefined
    const poll = async () => {
      if (!document.hidden) {
        try {
          const status = await api.request<MachineOnboarding>('/v1/admin/machines/' + id + '/onboarding')
          if (stopped) return
          const next =
            status.state === 'pending' && status.expires !== expiry ? 'inactive' : status.state
          setFailed(false)
          update(next)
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
  }, [id, expiry, api])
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
                用作落地创建线路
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
        location.origin,
        issued.hash,
        issued.ticket.token,
        issued.address,
        ssh ? port : undefined,
      )
    : ''
  return (
    <Modal
      title={issued ? '安装 Agent' : existing ? '重新签发凭证' : '添加服务器'}
      close={close}
      locked={busy}
    >
      {issued ? (
        <div className="stack">
          <label>
            安装方式
            <select
              value={ssh ? 'ssh' : 'local'}
              onChange={(e) => {
                setSSH(e.target.value === 'ssh')
                check(false)
              }}
            >
              <option value="local">服务器终端</option>
              <option value="ssh">本机 SSH</option>
            </select>
          </label>
          {ssh ? (
            <>
              <p>
                在管理员电脑的 Bash 或 Zsh 终端运行。请先核对服务器主机指纹并确认本机可以 SSH 登录 root。
              </p>
              <div className="machineSearch">
                <label>
                  SSH 地址
                  <input value={issued.address} readOnly />
                </label>
                <label>
                  SSH 端口
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    value={port}
                    onChange={(e) => {
                      setPort(e.target.value)
                      check(false)
                    }}
                  />
                </label>
              </div>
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
              请检查 SSH 端口和面板 HTTPS 地址。
            </small>
          )}
          <small>
            {failed ? '暂时无法同步接入进度，正在重试。' : '正在等待接入，注册成功后自动同步。'}
            凭证有效至 {at(issued.ticket.expires)}。目标服务器需使用 systemd 的 Linux amd64 或
            arm64，并能通过 HTTPS 访问面板。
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
          onSubmit={submit(async (f) => {
            if (location.protocol !== 'https:') {
              notify('请通过 HTTPS 访问面板', true)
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
            const host = existing ? identity(existing) : input(f)
            const ticket = await api.request<MachineTicket>('/v1/admin/machines/invite', host)
            if (!/^[a-f0-9]{48}$/.test(ticket.token)) throw new Fault('invalid_input')
            set({ ticket, hash, address: host.address.trim().toLowerCase().replace(/[.]$/, '') })
          })}
        >
          {existing ? (
            <p>将替换 {existing.name} 的旧凭证，之前生成的安装命令会失效。</p>
          ) : (
            <>
              <p className="caption">
                每台服务器只需安装一次。创建线路时再分配角色。安装后会自动管理 Agent 在 30000 至 49999
                范围内实际监听的防火墙端口。
              </p>
              <Fields />
            </>
          )}
          <button className="primary" disabled={busy}>
            生成安装命令
          </button>
        </form>
      )}
    </Modal>
  )
}
function ManageMachine({ item: m, close, create }: { item: Machine; close: () => void } & CreateRoute) {
  const { api, notify } = useApp()
  const { busy, submit, run } = useTask()
  const [mode, set] = useState<'view' | 'edit' | 'toggle' | 'archive' | 'remove'>('view')
  const [confirmation, confirmAddress] = useState('')
  if (m.legacy && mode === 'remove')
    return <RemoveLegacy target={{ kind: 'agent', id: m.id }} close={close} />
  async function save(data: MachineInput, enabled: boolean) {
    await api.request('/v1/admin/machines/' + m.id + '/change', { ...data, version: m.version, enabled })
    notify('服务器设置已保存')
    close()
  }
  return (
    <Modal title={m.name} close={close} locked={busy}>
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
          <div>
            <Line label="服务器编号">{m.id}</Line>
            <Line label="状态">{machineLabel(m)}</Line>
            <Line label="地址">{m.address || '未登记'}</Line>
            <Line label="最近心跳">{stamp(m.seen)}</Line>
            {m.info.os && (
              <>
                <Line label="系统">
                  {m.info.os} · {m.info.arch}
                </Line>
                <Line label="Agent 版本">{m.info.build}</Line>
                <Line label="CPU / 内存 / 磁盘">
                  {m.info.cpu}% / {m.info.ram}% / {m.info.disk}%
                </Line>
                <Line label="接收 / 发送">
                  {bytes(m.info.rx)}/s · {bytes(m.info.tx)}/s
                </Line>
                <Line label="TCP 连接">{m.info.connections}</Line>
              </>
            )}
            {m.note && <Line label="备注">{m.note}</Line>}
          </div>
          {m.services.map((s) => (
            <div key={s.id} className="machineSlot">
              <strong>
                {roles[s.role] || s.id} · {s.transport.toUpperCase()} {s.port || '—'}
              </strong>
              <small>
                {s.lines.join('、') || '未绑定线路'} · {s.healthy ? '正常' : stateLabel(s.reason)} ·
                已应用 {s.applied} / 目标 {s.desired}
              </small>
              <ServiceDetails service={s} />
            </div>
          ))}
          {m.legacy ? (
            <>
              <small>在「线路状态」管理原单实例的路径和配置。请勿在同一台服务器上重复安装。</small>
              <button className="danger" onClick={() => set('remove')}>
                删除实例
              </button>
            </>
          ) : (
            <div className="actions">
              {m.online && m.enabled && (
                <button className="primary" onClick={() => create(m.id)}>
                  用作落地创建线路
                </button>
              )}
              <button onClick={() => set('edit')}>编辑服务器</button>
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
        </div>
      )}
    </Modal>
  )
}
