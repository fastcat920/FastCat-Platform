import { useState } from 'react'
import { Plus } from 'lucide-react'
import { Card, Modal, Empty, useApp, useLoad, useTask, field } from './ui'
import { AdminTable } from './admin-table'
import { ListFilter } from './list-tools'
import type { OperationsData } from './operations'
import type { ForwardRule } from './contracts'
const path = '/v1/admin/forwards'
const initial: ForwardRule = {
  name: '',
  id: '',
  version: 0,
  hosts: [],
  protocol: 'udp',
  port: 0,
  address: '',
  destination: 0,
  enabled: true,
}
export function Forwards({ data, back }: { data: OperationsData; back: () => void }) {
  const rules = useLoad<ForwardRule[]>(path)
  const { api, reload, notify } = useApp()
  const { submit, busy, run } = useTask()
  const [edit, open] = useState<ForwardRule>()
  const [query, search] = useState('')
  const [protocol, filter] = useState('')
  const [remove, confirm] = useState<ForwardRule>()
  const hosts = (data.hosts.data || []).filter((m) => !m.legacy && !m.pending_until)
  const host = (id: string) => hosts.find((m) => m.id === id)
  const matches = (rules.data || []).filter(
    (r) =>
      (!protocol || r.protocol === protocol) &&
      [r.name, r.address, r.port, r.destination, ...r.hosts.map((id) => host(id)?.name)]
        .join(' ')
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  )
  async function save(r: ForwardRule, deleting = false) {
    await api.request(path + (deleting ? '/remove' : ''), r)
    open(undefined)
    confirm(undefined)
    reload()
    notify(deleting ? '规则已删除' : '规则已保存，等待服务器同步')
  }
  return (
    <Card
      title="节点管理"
      extra={
        <div className="operatorActions">
          <button onClick={back}>返回节点列表</button>
          <button className="primary" onClick={() => open(initial)}>
            <Plus />
            添加规则
          </button>
        </div>
      }
    >
      <ListFilter result={matches && '共 ' + matches.length + ' 条'}>
        <div className="finder">
          <input
            type="search"
            aria-label="搜索转发规则"
            placeholder="名称、服务器、端口或目标"
            value={query}
            onChange={(e) => search(e.target.value)}
          />
          <select aria-label="协议" value={protocol} onChange={(e) => filter(e.target.value)}>
            <option value="">全部协议</option>
            <option value="udp">UDP</option>
            <option value="tcp">TCP</option>
          </select>
        </div>
      </ListFilter>
      <p className="caption">独立转发仅映射 TCP 或 UDP 端口，不向客户端发布节点，也不计算会员流量。</p>
      {rules.message || data.hosts.message}
      <AdminTable
        label="转发规则"
        items={matches}
        rowKey={(r) => r.id}
        columns={[
          [
            '名称',
            (r) => (
              <button className="itemName" onClick={() => open(r)}>
                {r.name}
              </button>
            ),
          ],
          ['协议', (r) => r.protocol.toUpperCase()],
          ['入口', (r) => r.hosts.map((id) => <div key={id}>{host(id)?.name || id}</div>)],
          ['监听端口', (r) => r.port],
          ['目标地址', (r) => r.address],
          ['目标端口', (r) => r.destination],
          [
            '配置同步',
            (r) =>
              r.hosts.map((id) => {
                const m = host(id)
                const v = m?.info.forward_status?.[r.id]
                return (
                  <div key={id} title={m?.name}>
                    {!m?.enabled
                      ? '服务器停用'
                      : !m.online
                        ? '离线'
                        : !m.info.forward_status
                          ? '需升级 Agent'
                          : !r.enabled
                            ? v
                              ? '等待停用'
                              : '已停用'
                            : v === r.version
                              ? '监听中'
                              : v === -r.version
                                ? '启动失败'
                                : '待同步'}
                  </div>
                )
              }),
          ],
          [
            '操作',
            (r) => (
              <>
                <button onClick={() => open(r)}>编辑</button>
                <button
                  onClick={() => open({ ...r, id: '', version: 0, name: r.name + ' 副本', port: 0 })}
                >
                  复制
                </button>
                <button disabled={busy} onClick={() => run(() => save({ ...r, enabled: !r.enabled }))}>
                  {r.enabled ? '停用' : '启用'}
                </button>
                <button className="danger" onClick={() => confirm(r)}>
                  删除
                </button>
              </>
            ),
          ],
        ]}
      />
      {rules.data && !matches.length && (
        <Empty>{rules.data.length ? '没有匹配的规则' : '暂无转发规则'}</Empty>
      )}
      {edit && (
        <Modal
          drawer
          locked={busy}
          title={edit.id ? '编辑规则' : '添加规则'}
          close={() => open(undefined)}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              await save({
                ...edit,
                name: field(f, 'name'),
                protocol: field(f, 'protocol'),
                port: Number(field(f, 'port')),
                address: field(f, 'address'),
                destination: Number(field(f, 'destination')),
              })
            })}
          >
            <label>
              规则名称
              <input name="name" required defaultValue={edit.name} />
            </label>
            <label>
              协议
              <select name="protocol" defaultValue={edit.protocol}>
                <option value="udp">UDP</option>
                <option value="tcp">TCP</option>
              </select>
            </label>
            <label>
              按服务器分组选择入口
              <select
                value=""
                onChange={(e) => {
                  const pool = data.pools.data?.find((p) => p.id === e.target.value)
                  if (pool) open({ ...edit, hosts: pool.members.map((x) => x.machine) })
                }}
              >
                <option value="">选择分组以填入当前成员</option>
                {data.pools.data?.map((p) => (
                  <option value={p.id} key={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <small>保存当前勾选的入口，后续分组变化不会自动修改此规则。</small>
            {hosts.map((m) => (
              <label key={m.id} className="check">
                <input
                  type="checkbox"
                  checked={edit.hosts.includes(m.id)}
                  onChange={(e) =>
                    open({
                      ...edit,
                      hosts: e.target.checked
                        ? [...edit.hosts, m.id]
                        : edit.hosts.filter((x) => x !== m.id),
                    })
                  }
                />
                {m.name} · {m.address}
              </label>
            ))}
            {!hosts.length && <Empty>请先在服务器列表接入入口服务器。</Empty>}
            <label>
              监听端口
              <input
                type="number"
                required
                name="port"
                min={1024}
                max={65535}
                defaultValue={edit.port || ''}
              />
            </label>
            <label>
              直转目标（公网 IP 或域名）
              <input name="address" required defaultValue={edit.address} />
            </label>
            <label>
              目标端口
              <input
                name="destination"
                type="number"
                min={1}
                max={65535}
                required
                defaultValue={edit.destination || ''}
              />
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={edit.enabled}
                onChange={(e) => open({ ...edit, enabled: e.target.checked })}
              />
              启用规则
            </label>
            <small>直转端口对外监听，请确认目标服务已配置访问控制。独立转发不参与套餐计费。</small>
            <button
              className="primary"
              disabled={busy || !edit.hosts.length || edit.hosts.some((id) => !host(id))}
            >
              保存
            </button>
          </form>
        </Modal>
      )}
      {remove && (
        <Modal title="删除转发规则" locked={busy} close={() => confirm(undefined)}>
          <p>确认删除「{remove.name}」？服务器同步后将停止转发。</p>
          <button disabled={busy} className="danger" onClick={() => run(() => save(remove, true))}>
            确认删除
          </button>
        </Modal>
      )}
    </Card>
  )
}
