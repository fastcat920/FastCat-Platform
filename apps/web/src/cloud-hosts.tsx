import { useState } from 'react'
import type { Machine } from './contracts'
import { Modal, useApp, useTask } from './ui'
import { timestamp as at } from './operators'
import { useSpace } from './workspace'

export type CloudHost = {
  id: string
  account_id: number
  account_name: string
  provider: string
  project: string
  region: string
  instance: string
  name: string
  address: string
  checked: number
  revision: number
  machine: string
  machine_name: string
  online: boolean
  nodes: string[]
  inventory_page: number
}
export type LinkTarget = { host?: string; cloud?: string }

export function CloudAssociation({
  target,
  hosts,
  rows,
  close,
  create,
}: {
  target: LinkTarget
  hosts: Machine[]
  rows: CloudHost[]
  close: () => void
  create: (row: CloudHost) => void
}) {
  const { api, notify } = useApp()
  const { visit } = useSpace()
  const { busy, run } = useTask()
  const [selected, select] = useState('')
  const [confirmed, confirm] = useState(false)
  const bound = new Set(rows.map((r) => r.machine).filter(Boolean))
  const cloud = target.cloud
    ? rows.find((r) => r.id === target.cloud)
    : rows.find((r) => r.machine === target.host) || rows.find((r) => r.id === selected)
  const id = target.host || cloud?.machine || selected
  const host = hosts.find((h) => h.id === id)
  const linked = !!cloud?.machine
  const label = (r: CloudHost) =>
    [r.account_name || r.provider, r.region, r.project, r.name, r.instance, r.address]
      .filter(Boolean)
      .join(' · ')
  const change = (value: string) => {
    select(value)
    confirm(false)
  }
  const fresh = !!cloud && cloud.checked >= Date.now() / 1000 - 86400
  const save = () =>
    run(async () => {
      if (!cloud || !confirmed || (!linked && !host)) return
      await api.request('/v1/admin/cloud-hosts/' + cloud.id, {
        machine: linked ? '' : id,
        unlink: linked,
        revision: cloud.revision,
      })
      notify(linked ? '已解除关联，保留云主机和托管服务器' : '已关联云主机')
      close()
    })
  return (
    <Modal
      detail={linked ? 'normal' : undefined}
      title={linked ? '云主机关联' : '关联托管服务器'}
      drawer
      close={close}
    >
      <div className="stack">
        {!target.cloud && !linked && (
          <label>
            云主机（最近 24 小时查询过的未关联实例）
            <select value={selected} onChange={(e) => change(e.target.value)}>
              <option value="">选择云主机</option>
              {rows
                .filter((r) => !r.machine)
                .map((r) => (
                  <option key={r.id} value={r.id}>
                    {label(r)}
                  </option>
                ))}
            </select>
          </label>
        )}
        {cloud ? (
          <>
            <strong>{label(cloud)}</strong>
            <small>云端查询时间 {at(cloud.checked)}</small>
          </>
        ) : (
          <small>
            {target.cloud
              ? '实例记录已变化，请重新查询。'
              : '找不到实例时，请先在云主机中查询对应地域。'}
          </small>
        )}
        <div className="actions">
          <button
            onClick={() =>
              visit(
                'cloudHosts',
                cloud
                  ? {
                      id: String(cloud.account_id),
                      region: cloud.region,
                      project: cloud.project,
                      instance: cloud.instance,
                      page: cloud.inventory_page,
                    }
                  : undefined,
              )
            }
          >
            {cloud ? '查看云端实例' : '查询云主机'}
          </button>
        </div>
        {!target.host && !linked && cloud && (
          <label>
            已有托管服务器
            <select value={selected} onChange={(e) => change(e.target.value)}>
              <option value="">选择服务器</option>
              {hosts
                .filter((m) => !m.legacy && !bound.has(m.id))
                .map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name} · {m.address}
                  </option>
                ))}
            </select>
          </label>
        )}
        {host && (
          <strong>
            {host.name} · {host.address} ·{' '}
            {host.pending_until ? '待接入' : host.online ? 'Agent 在线' : 'Agent 离线'}
          </strong>
        )}
        {cloud && linked && (
          <>
            {!host && <p>原托管记录已移除，确认后可以解除关联。</p>}
            <p>
              受影响节点（当前及部署中的路径） · {cloud.nodes.length ? cloud.nodes.join('、') : '暂无'}
            </p>
            <div className="actions">
              {host && <button onClick={() => visit('servers', { id: host.id })}>查看服务器</button>}
              {!!cloud.nodes.length && (
                <button onClick={() => visit('lines', { filter: 'machine', account: cloud.machine })}>
                  查看关联节点
                </button>
              )}
            </div>
          </>
        )}
        {cloud && !linked && !fresh && <p role="alert">实例信息已超过 24 小时，请重新查询后再关联。</p>}
        {cloud && (linked || (fresh && host)) && (
          <>
            <label className="check">
              <input type="checkbox" checked={confirmed} onChange={(e) => confirm(e.target.checked)} />
              {linked
                ? '确认解除关联，两端资源均保留'
                : '已核对账号、地域、实例 ID 和服务器地址，确认是同一台机器'}
            </label>
            <button
              className={linked ? 'danger' : 'primary'}
              disabled={!confirmed || busy}
              onClick={save}
            >
              {linked ? '解除关联' : '确认关联'}
            </button>
          </>
        )}
        {cloud && !target.host && !linked && fresh && (
          <button disabled={busy} onClick={() => create(cloud)}>
            接入新服务器
          </button>
        )}
      </div>
    </Modal>
  )
}
