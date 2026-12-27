import { useState } from 'react'
import { AdminTable } from './admin-table'
import { Modal, useApp, useLoad, useTask, field } from './ui'
import type { AccessData } from './admin-actions'
import type { MachineTicket, EgressPolicy } from './contracts'
import { installCommand } from './enrollment'

type Draft = {
  name: string
  host: string
  node_no: number
  address: string
  port: number
  rate_bp: number
  plans: string[]
  groups: string[]
  policy: string
}
type Entry = { draft: Draft; bound: boolean; failure: string }

export function DirectNodes({
  adding,
  close,
  groups,
  policies,
}: {
  adding: boolean
  close: () => void
  groups: AccessData['groups']
  policies: EgressPolicy[]
}) {
  const { api, reload, notify } = useApp()
  const { busy, run, submit } = useTask()
  const { data, message } = useLoad<Entry[]>('/v1/admin/node-drafts')
  const [remove, confirm] = useState<Entry>()
  const [selected, show] = useState<Draft>()
  const [cmd, set] = useState('')
  const [reason, explain] = useState('')
  async function install(d: Draft) {
    set('')
    explain('')
    show(d)
    if (location.protocol !== 'https:') {
      explain(
        '节点已保存。请在服务器可访问的 HTTPS 面板中生成安装命令。本机回环地址无法供远程 Agent 注册。',
      )
      return
    }
    const link = await api.request<{ origin: string }>('/v1/admin/enrollment-origin')
    const origin = link.origin || location.origin
    const res = await fetch('/agent-dist/managed/sha256', { cache: 'no-store', redirect: 'error' })
    const hash = (await res.text()).trim()
    if (!res.ok || !installCommand(origin, hash, '0'.repeat(48), d.address)) {
      explain('请确认 HTTPS 分发地址并发布 Agent 安装包，然后重新生成。')
      return
    }
    const ticket = await api.request<MachineTicket>('/v1/admin/machines/invite', {
      id: d.host,
      name: d.name,
      address: d.address,
      region: '',
      note: '节点 ' + d.node_no,
    })
    set(installCommand(origin, hash, ticket.token, d.address))
  }
  return (
    <>
      {message}
      {!!data?.length && (
        <AdminTable
          label="待安装节点"
          items={data}
          rowKey={(e) => e.draft.host}
          columns={[
            ['节点ID', (e) => e.draft.node_no],
            ['节点', (e) => e.draft.name],
            ['地址', (e) => e.draft.address + ':' + e.draft.port],
            ['状态', (e) => (e.failure ? '部署失败 · ' + e.failure : e.bound ? '等待部署' : '待安装')],
            [
              '操作',
              (e) => (
                <>
                  {!e.bound && (
                    <button disabled={busy} onClick={() => run(() => install(e.draft))}>
                      生成安装命令
                    </button>
                  )}
                  <button onClick={() => confirm(e)}>删除待部署节点</button>
                </>
              ),
            ],
          ]}
        />
      )}
      {adding && (
        <Modal drawer title="添加节点" locked={busy} close={close}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const d = await api.request<Draft>('/v1/admin/node-drafts', {
                name: field(f, 'name'),
                address: field(f, 'address'),
                port: Number(field(f, 'port')),
                rate_bp: Math.round(Number(field(f, 'rate')) * 10000),
                plans: [],
                groups: f.getAll('groups'),
                policy: field(f, 'policy'),
              })
              close()
              reload()
              await install(d)
            })}
          >
            <label>
              节点名称
              <input name="name" required maxLength={52} />
            </label>
            <label>
              公网 IP 或域名
              <input name="address" required placeholder="sg.example.com" />
            </label>
            <div className="two">
              <label>
                节点协议
                <input readOnly value="FCP/1 · UDP" />
              </label>
              <label>
                连接端口
                <input type="number" min={30000} max={49999} name="port" required defaultValue={30501} />
              </label>
            </div>
            <label>
              计费倍率
              <input
                name="rate"
                type="number"
                min="0.01"
                max="10"
                step="0.0001"
                required
                defaultValue={1}
              />
            </label>
            <label>
              路由
              <select name="policy">
                <option value="">本机出口</option>
                {policies.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <fieldset className="options">
              <legend>权限组</legend>
              {!groups.length && <small>暂无权限组</small>}
              {groups.map((g) => (
                <label key={g.id} className="check">
                  <input type="checkbox" name="groups" value={g.id} />
                  {g.name}
                </label>
              ))}
            </fieldset>
            <small>
              新服务器可先保存，再安装
              Agent。新节点默认关闭，分配权限组后请在列表启用。已有托管服务器请使用「从服务器创建」。
            </small>
            <button className="primary" disabled={busy}>
              保存并生成安装命令
            </button>
          </form>
        </Modal>
      )}
      {selected && (
        <Modal
          title="节点安装"
          locked={busy}
          close={() => {
            show(undefined)
            set('')
          }}
        >
          <div className="stack">
            <strong>
              {selected.name} · {selected.node_no}
            </strong>
            <small>
              {selected.address} · UDP {selected.port}
            </small>
            {reason && <p>{reason}</p>}
            {cmd ? (
              <>
                <p>在落地服务器以 root 执行。凭证仅限一次，10 分钟有效。重新生成会使旧命令失效。</p>
                <textarea readOnly rows={6} value={cmd} />
                <button
                  onClick={() =>
                    run(async () => {
                      await navigator.clipboard.writeText(cmd)
                      notify('已复制安装命令')
                    })
                  }
                >
                  复制安装命令
                </button>
              </>
            ) : (
              <button disabled={busy} onClick={() => run(() => install(selected))}>
                重新生成
              </button>
            )}
          </div>
        </Modal>
      )}
      {remove && (
        <Modal title="删除待部署节点？" locked={busy} close={() => confirm(undefined)}>
          <p>将撤销「{remove.draft.name}」未使用的凭证，已注册的服务器会保留。</p>
          <button
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.request('/v1/admin/node-drafts/' + remove.draft.host + '/remove', {})
                confirm(undefined)
                reload()
              })
            }
          >
            确认删除
          </button>
        </Modal>
      )}
    </>
  )
}
