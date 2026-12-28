import { useState } from 'react'
import { Card, Modal, useApp, useLoad, useTask } from './ui'
const url = '/v1/admin/client-routing'
export const platforms: Record<string, string> = {
  '': '全部平台',
  android: 'Android',
  ios: 'iOS',
  macos: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
  tvos: 'tvOS',
}
const toggles = { skipLan: '局域网直连', skipDomains: '国内域名直连', skipIps: '国内 IP 直连' }
type Rule = { host: string; direct: boolean }
type Release = {
  platform: string
  percent: number
  created: number
  policy: {
    revision: number
    default: string
    disableCustom: boolean
    config: Partial<Record<keyof typeof toggles, boolean>> & { rules?: Rule[] }
  }
}
const initial: Release = {
  platform: '',
  percent: 100,
  created: 0,
  policy: { revision: 0, default: 'rule', disableCustom: false, config: {} },
}
export function RoutingSettings() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<Release[]>(url)
  const [draft, set] = useState<Release>()
  const { submit, busy } = useTask()
  if (!data) return message
  const latest = data[0] || initial
  const p = draft?.policy
  const edit = (r: Release) =>
    set({ ...r, policy: { ...r.policy, revision: latest.policy.revision + 1 } })
  return (
    <Card
      title="分流规则"
      extra={
        <button className="primary" onClick={() => edit(latest)}>
          配置分流
        </button>
      }
    >
      <p className="caption">
        规则随节点列表同步。用户选择的模式优先，已选择全局模式的设备忽略直连规则。
      </p>
      {!data.length && <p>尚未发布，客户端沿用本地设置。</p>}
      {data.map((r) => (
        <div className="sectionTools" key={r.policy.revision}>
          <div>
            <strong>
              第 {r.policy.revision} 版 · {platforms[r.platform]} · {r.percent}%
            </strong>
            <div className="caption">
              {new Date(r.created * 1000).toLocaleString()} · 默认
              {r.policy.default === 'rule' ? '规则' : '全局'}模式 · {r.policy.config.rules?.length || 0}{' '}
              条补充规则
            </div>
          </div>
          <button onClick={() => edit(r)}>{r === latest ? '编辑' : '恢复此版'}</button>
        </div>
      ))}
      {draft && p && (
        <Modal drawer title="配置分流" close={() => set(undefined)} locked={busy}>
          <form
            className="stack"
            onSubmit={submit(async (e) => {
              const lines = String(e.get('rules') || '')
                .split('\n')
                .map((v) => v.trim())
                .filter(Boolean)
              const rules = lines.map((v, i) => {
                const [action, host, extra] = v.split(/\s+/)
                if (!host || extra || !['直连', '代理'].includes(action))
                  throw new Error('请检查第 ' + (i + 1) + ' 条规则')
                return { direct: action === '直连', host: host.toLowerCase() }
              })
              await api.request(url, { ...draft, policy: { ...p, config: { ...p.config, rules } } })
              set(undefined)
              reload()
              notify('分流规则已发布')
            })}
          >
            <label>
              发布平台
              <select
                value={draft.platform}
                onChange={(e) => set({ ...draft, platform: e.target.value })}
              >
                {Object.entries(platforms).map(([k, name]) => (
                  <option key={k} value={k}>
                    {name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              发布比例（%）
              <input
                type="number"
                min={1}
                max={100}
                required
                value={draft.percent || ''}
                onChange={(e) => set({ ...draft, percent: Number(e.target.value) })}
              />
            </label>
            <small>未命中的设备沿用最近匹配的版本。若要全部回滚，请核对平台并选择 100%。</small>
            <label>
              默认模式
              <select
                value={p.default}
                onChange={(e) => set({ ...draft, policy: { ...p, default: e.target.value } })}
              >
                <option value="rule">规则模式</option>
                <option value="global">全局模式</option>
              </select>
            </label>
            {(Object.keys(toggles) as (keyof typeof toggles)[]).map((k) => (
              <label className="check" key={k}>
                <input
                  role="switch"
                  className="fleetSwitch"
                  type="checkbox"
                  checked={!p.config[k]}
                  onChange={() =>
                    set({ ...draft, policy: { ...p, config: { ...p.config, [k]: !p.config[k] } } })
                  }
                />
                {toggles[k]}
              </label>
            ))}
            <label className="check">
              <input
                type="checkbox"
                role="switch"
                className="fleetSwitch"
                checked={!p.disableCustom}
                onChange={() => set({ ...draft, policy: { ...p, disableCustom: !p.disableCustom } })}
              />
              允许用户自定义分流
            </label>
            <label>
              补充规则
              <textarea
                name="rules"
                rows={6}
                placeholder={'代理 example.com\n直连 192.168.1.0/24'}
                defaultValue={(p.config.rules || [])
                  .map((r) => (r.direct ? '直连 ' : '代理 ') + r.host)
                  .join('\n')}
              />
            </label>
            <small>
              每行填写直连或代理，空格后填写域名、IP 或 CIDR。最多 128
              条，按顺序匹配，用户规则优先。未命中时使用内置规则，其余流量走代理。
            </small>
            <button className="primary" disabled={busy}>
              发布第 {p.revision} 版 · {platforms[draft.platform]} {draft.percent}%
            </button>
          </form>
        </Modal>
      )}
    </Card>
  )
}
