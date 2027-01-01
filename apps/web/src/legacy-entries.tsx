import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import {
  modes,
  move,
  newPolicy,
  firstEntry,
  type NodeDefinition,
  type Policy,
  type Entry,
} from './legacy-model'
import { Select } from './legacy-transport'

type Props = { node: NodeDefinition; change: (patch: Partial<NodeDefinition>) => void }
function SortButtons({
  label,
  i,
  length,
  reorder,
  remove,
}: {
  label: string
  i: number
  length: number
  reorder: (to: number) => void
  remove?: () => void
}) {
  const name = label + (i + 1)
  return (
    <div className="lcInline">
      <button type="button" aria-label={'上移' + name} disabled={!i} onClick={() => reorder(i - 1)}>
        <ArrowUp size={15} />
      </button>
      <button
        type="button"
        aria-label={'下移' + name}
        disabled={i === length - 1}
        onClick={() => reorder(i + 1)}
      >
        <ArrowDown size={15} />
      </button>
      {remove && (
        <button type="button" aria-label={'删除' + name} onClick={remove}>
          <Trash2 size={15} />
        </button>
      )}
    </div>
  )
}

export function LegacyEntries({ node: n, change }: Props) {
  const update = (i: number, patch: Partial<Entry>) =>
    change({ entries: n.entries.map((e, j) => (j === i ? { ...e, ...patch } : e)) })
  const backupName = () => {
    const used = new Set(n.entries.map((e) => e.name.trim()))
    let index = 1
    while (used.has('备用 ' + index)) index++
    return '备用 ' + index
  }
  const choosePrimary = (index: number) =>
    change({
      entries: n.entries.map((e, i) => ({
        ...e,
        primary: i === index,
        // A reserved/default label must not block saving after a switchover.
        name:
          e.primary && i !== index && (!e.name.trim() || e.name.trim() === '主入口')
            ? backupName()
            : e.name,
      })),
    })
  const multi = n.protocol.startsWith('hysteria')
  const needCheck =
    n.mode === 'auto_fallback' ||
    n.policies.some((p) => !p.disabled && p.delivery_mode === 'auto_fallback' && !p.check_url)
  const showCheck = needCheck || !!n.check_url
  return (
    <section className="lcSection">
      <div className="lcHeading">
        <h3>接入地址</h3>
        <button
          type="button"
          disabled={n.entries.length >= 128}
          onClick={() =>
            change({
              entries: [
                ...n.entries,
                {
                  ...firstEntry(),
                  primary: false,
                  name: backupName(),
                  port: n.entries.find((e) => e.primary)?.port || 443,
                },
              ],
            })
          }
        >
          <Plus size={16} />
          添加入口
        </button>
      </div>
      <Select label="下发方式" value={n.mode} options={modes} onChange={(mode) => change({ mode })} />
      {showCheck && (
        <div className="lcGrid">
          <label>
            连通性检测地址
            <input
              type="url"
              placeholder="https://"
              required={needCheck}
              value={n.check_url}
              onChange={(e) => change({ check_url: e.target.value.trim() })}
            />
          </label>
          <label>
            检测间隔（秒）
            <input
              type="number"
              min={1}
              max={86400}
              placeholder="默认"
              value={n.check_interval || ''}
              onChange={(e) => change({ check_interval: Number(e.target.value) })}
            />
          </label>
        </div>
      )}
      {n.entries.map((v, i) => (
        <div className="lcSub" key={i}>
          <div className="lcHeading">
            <div className="lcInline">
              <label className="lcCheck">
                <input
                  type="radio"
                  name="primary"
                  checked={v.primary}
                  disabled={v.disabled}
                  aria-label={'将入口' + (i + 1) + '设为主入口'}
                  onChange={() => choosePrimary(i)}
                />
                {v.primary ? '主入口' : '设为主入口'}
              </label>
              {!v.primary && (
                <label className="lcCheck">
                  <input
                    type="checkbox"
                    checked={!v.disabled}
                    onChange={(e) => update(i, { disabled: !e.target.checked })}
                  />
                  启用入口
                </label>
              )}
            </div>
            {n.entries.length > 1 && (
              <SortButtons
                label="入口"
                i={i}
                length={n.entries.length}
                reorder={(to) => change({ entries: move(n.entries, i, to) })}
                remove={
                  !v.primary ? () => change({ entries: n.entries.filter((_, j) => j !== i) }) : undefined
                }
              />
            )}
          </div>
          <div className="lcAddresses">
            <label>
              入口名称
              <input
                maxLength={80}
                required={!v.primary}
                value={v.name}
                onChange={(e) => update(i, { name: e.target.value })}
              />
            </label>
            <label>
              域名或 IP
              <input
                required
                placeholder="sg.example.com"
                autoCapitalize="off"
                value={v.host}
                onChange={(e) => update(i, { host: e.target.value.trim() })}
              />
            </label>
            <label>
              连接端口
              {multi ? (
                <input
                  required
                  placeholder="443,5000-5100"
                  value={v.ports ?? String(v.port || '')}
                  onChange={(e) => {
                    const ports = e.target.value.trim()
                    update(i, { ports, port: Number(ports.split(/[,-]/)[0]) })
                  }}
                />
              ) : (
                <input
                  type="number"
                  required
                  min="1"
                  max="65535"
                  value={v.port || ''}
                  onChange={(e) => update(i, { port: Number(e.target.value), ports: undefined })}
                />
              )}
            </label>
          </div>
        </div>
      ))}
      {n.mode === 'primary_only' && n.entries.length > 1 && (
        <small>默认仅下发主入口，备用入口可通过下方客户端策略单独启用。</small>
      )}
    </section>
  )
}

export function LegacyPolicies({ node: n, change }: Props) {
  const update = (i: number, v: Partial<Policy>) =>
    change({ policies: n.policies.map((p, j) => (i === j ? { ...p, ...v } : p)) })
  return (
    <section className="lcSection">
      <div className="lcHeading">
        <h3>客户端策略</h3>
        <button
          type="button"
          disabled={n.policies.length >= 128}
          onClick={() =>
            change({
              policies: [
                ...n.policies,
                { ...newPolicy(), visibility: n.visibility === 'denylist' ? 'hide' : 'show' },
              ],
            })
          }
        >
          <Plus size={16} />
          添加策略
        </button>
      </div>
      <Select
        label="可见范围"
        value={n.visibility}
        options={{ all: '默认展示', allowlist: '仅匹配时展示', denylist: '匹配时隐藏' }}
        onChange={(visibility) =>
          change({
            visibility,
            policies: n.policies.map((p) =>
              p.visibility === (n.visibility === 'denylist' ? 'hide' : 'show')
                ? { ...p, visibility: visibility === 'denylist' ? 'hide' : 'show' }
                : p,
            ),
          })
        }
      />
      {n.visibility === 'allowlist' && !n.policies.some((p) => !p.disabled) && (
        <small className="lcWarn">当前没有启用的匹配策略，客户端将看不到此节点。</small>
      )}
      {!!n.policies.length && <small>按顺序应用首条匹配策略。版本区间包含上下限，留空不限。</small>}
      {n.policies.map((p, i) => (
        <div className="lcSub" key={i}>
          <div className="lcHeading">
            <label className="lcCheck">
              <input
                type="checkbox"
                checked={!p.disabled}
                onChange={(e) => update(i, { disabled: !e.target.checked })}
              />
              策略 {i + 1}
            </label>
            <SortButtons
              label="策略"
              i={i}
              length={n.policies.length}
              reorder={(to) => change({ policies: move(n.policies, i, to) })}
              remove={() => change({ policies: n.policies.filter((_, j) => i !== j) })}
            />
          </div>
          <div className="lcGrid">
            <label>
              客户端标识
              <input
                required={!p.disabled}
                value={p.client_family}
                list="legacy-clients"
                placeholder="* 匹配全部"
                onChange={(e) => update(i, { client_family: e.target.value })}
              />
            </label>
            <Select
              label="客户端平台"
              value={p.client_platform}
              options={{
                '': '全部平台',
                ...(p.client_platform === '*' ? { '*': '全部平台' } : {}),
                iOS: 'iOS',
                Android: 'Android',
                macOS: 'macOS',
                Windows: 'Windows',
                Linux: 'Linux',
                tvOS: 'tvOS',
              }}
              onChange={(client_platform) => update(i, { client_platform })}
            />
            <label>
              最低版本
              <input
                placeholder="如 3.9.0"
                value={p.min_version}
                onChange={(e) => update(i, { min_version: e.target.value.trim() })}
              />
            </label>
            <label>
              最高版本
              <input
                value={p.max_version}
                onChange={(e) => update(i, { max_version: e.target.value.trim() })}
              />
            </label>
            {n.visibility !== 'all' && (
              <Select
                value={p.visibility}
                label="命中后"
                options={{ '': '跟随可见范围', show: '展示', hide: '隐藏' }}
                onChange={(visibility) => update(i, { visibility })}
              />
            )}
            <Select
              value={p.delivery_mode}
              label="入口策略"
              options={{ '': '跟随节点', ...modes }}
              onChange={(delivery_mode) => update(i, { delivery_mode })}
            />
            {(p.delivery_mode === 'auto_fallback' ||
              p.check_url ||
              (!p.delivery_mode && n.mode === 'auto_fallback')) && (
              <>
                <label>
                  自定义检测地址
                  <input
                    type="url"
                    placeholder={n.check_url || 'https://'}
                    value={p.check_url}
                    onChange={(e) => update(i, { check_url: e.target.value.trim() })}
                  />
                </label>
                <label>
                  自定义间隔（秒）
                  <input
                    type="number"
                    min="1"
                    max="86400"
                    placeholder="跟随节点"
                    value={p.check_interval || ''}
                    onChange={(e) => update(i, { check_interval: Number(e.target.value) })}
                  />
                </label>
              </>
            )}
            <label className="lcFull">
              User-Agent（可选）
              <input
                placeholder="完整匹配"
                value={p.user_agent}
                onChange={(e) => update(i, { user_agent: e.target.value })}
              />
            </label>
          </div>
        </div>
      ))}
      <datalist id="legacy-clients">
        <option value="FastCat" />
        <option value="*" />
      </datalist>
    </section>
  )
}
