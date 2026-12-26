import { useState } from 'react'
import { Modal, Line, Empty, useQuery } from './ui'
import { useSpace } from './workspace'

type Preview = {
  at: number
  member: number
  email: string
  plan: string
  override: string
  unavailable: string
  version: string
  devices: { id: string; name: string; platform: string }[]
  groups?:
    | { id: string; name: string; lines: string[]; manual_only?: boolean; primary?: string[] }[]
    | null
  nodes: { id: string; name: string; fallbacks: number; rate: number; race: boolean }[]
  skipped: { id: string; name: string; reason: string }[]
}
const reasons: Record<string, string> = {
  expired: '套餐已过期',
  suspended: '账号已停用',
  no_plan: '尚未开通套餐',
  quota_exhausted: '流量已用完',
  no_authorized_line: '未授权启用中的节点',
  temporarily_unavailable: '当前没有健康链路',
}

export function DeliveryPreview({
  close,
  initial = '',
  line,
}: {
  close: () => void
  initial?: string
  line?: { id: string; name: string }
}) {
  const [text, set] = useState(initial)
  const [submitted, select] = useState(initial)
  const [count, refresh] = useState(0)
  return (
    <Modal detail="large" title="节点下发预览" drawer close={close}>
      <div className="stack">
        <form
          className="actions"
          onSubmit={(e) => {
            e.preventDefault()
            select(text.trim())
            refresh((v) => v + 1)
          }}
        >
          <label style={{ flex: '1 1 190px' }}>
            用户 ID 或完整邮箱
            <input
              type="search"
              required
              value={text}
              placeholder="精确查询单个账号"
              onChange={(e) => set(e.target.value)}
              maxLength={254}
            />
          </label>
          <button className="primary" style={{ alignSelf: 'end' }} disabled={!text.trim()}>
            预览下发
          </button>
        </form>
        <small>只读预览当前可下发的节点和已发布分组，不占设备名额。实际入口时延以客户端测速为准。</small>
        {submitted && submitted === text.trim() && (
          <DeliveryResult key={count} lookup={submitted} line={line} />
        )}
      </div>
    </Modal>
  )
}
function DeliveryResult({ lookup, line }: { lookup: string; line?: { id: string; name: string } }) {
  const { can, visit } = useSpace()
  const [device, choose] = useState('')
  const { data, message } = useQuery<Preview>('/v1/admin/network/preview', {
    ...(/^\d+$/.test(lookup) ? { member: Number(lookup) } : { email: lookup }),
    device,
  })
  if (!data) return <>{message}</>
  const selected = data.nodes.find((l) => l.id === line?.id)
  const node = (id: string, primary = false) => {
    const n = data.nodes.find((v) => v.id === id)
    return n ? (
      <div key={id} className="booking">
        <span>
          <strong>{n.name}</strong>
          {primary ? ' · 优先' : ''}
          <small>
            倍率 {n.rate / 10000} · {n.fallbacks + 1} 个下发地址{n.race ? ' · 自动优选' : ''}
          </small>
        </span>
        {line?.id === id && <span className="recordBadge good">当前节点</span>}
      </div>
    ) : null
  }
  const grouped = new Set(data.groups?.flatMap((g) => g.lines) || [])
  const single = data.nodes.filter((l) => !grouped.has(l.id))
  return (
    <>
      <div className="drawerLead">
        <strong>
          {data.email} · #{data.member}
        </strong>
        <small>
          {data.plan} · {data.override ? '指定组 ' + data.override : '跟随套餐'}
        </small>
      </div>
      {data.devices.length > 0 && (
        <label>
          模拟设备
          <select value={device} onChange={(e) => choose(e.target.value)}>
            <option value="">按账户预览</option>
            {data.devices.map((d, i) => (
              <option key={d.id} value={d.id}>
                {i + 1} · {d.name} {d.platform}
              </option>
            ))}
          </select>
        </label>
      )}
      {line && (
        <p className="impact">
          {line.name} ·{' '}
          {selected
            ? '可下发'
            : data.skipped.find((v) => v.id === line.id)?.reason || '不在该用户授权范围'}
        </p>
      )}
      <Line label="可下发">
        {data.nodes.length} 个节点 · {data.groups?.length || 0} 个分组
      </Line>
      {data.unavailable && <Empty>{reasons[data.unavailable] || '当前不可用'}</Empty>}
      {data.groups?.map((g) => (
        <section key={g.id}>
          <strong>
            {g.name || '默认分组'} · {g.manual_only ? '手动选择' : '组内优选'}
          </strong>
          {g.lines.map((id) => node(id, g.primary?.includes(id)))}
        </section>
      ))}
      {!!single.length && (
        <section>
          <strong>独立节点</strong>
          {single.map((n) => node(n.id))}
        </section>
      )}
      {!!data.skipped.length && (
        <details className="memberLog" open>
          <summary>已授权但未下发（{data.skipped.length}）</summary>
          {data.skipped.map((n) => (
            <Line label={n.name} key={n.id}>
              {n.reason}
            </Line>
          ))}
        </details>
      )}
      <small>
        {new Date(data.at * 1000).toLocaleString()} · 版本 {data.version.slice(0, 12)}
      </small>
      {can('members') && !line && (
        <button onClick={() => visit('members', { member: data.member, email: data.email })}>
          查看用户
        </button>
      )}
    </>
  )
}
