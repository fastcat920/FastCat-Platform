import { useState } from 'react'
const fields = ['quota', 'devices', 'bandwidth'] as const
type Key = (typeof fields)[number]
export type Limits = Record<`base_${Key}`, number> &
  Record<`custom_${Key}` | `held_${Key}`, number | null>
export function sourceOf(data: Limits, key: Key) {
  return data[`custom_${key}`] != null
    ? '个人设置'
    : data[`held_${key}`] != null
      ? '保留原权益'
      : '跟随套餐'
}
const labels = { quota: '每月流量（GB）', devices: '设备数', bandwidth: '单设备带宽（Mbps）' }
export function readLimits(f: FormData) {
  const patch: Partial<Record<Key, number>> = {}
  for (const key of fields) {
    const mode = f.get('mode_' + key)
    if (mode === 'plan') patch[key] = -1
    if (mode === 'custom')
      patch[key] = Math.round(Number(f.get('limit_' + key)) * (key === 'quota' ? 2 ** 30 : 1))
  }
  return Object.keys(patch).length ? patch : undefined
}
export function MemberLimits({ data }: { data?: Limits }) {
  const [modes, set] = useState<Partial<Record<Key, string>>>({})
  return (
    <fieldset className="stack">
      <legend>独立权益</legend>
      {fields.map((k) => {
        const custom = data?.[`custom_${k}`],
          held = data?.[`held_${k}`],
          base = data?.[`base_${k}`]
        const current = custom ?? held ?? base
        const format = (v: number) =>
          k === 'quota' ? v / 2 ** 30 : k === 'bandwidth' && !v ? '不限速' : v
        return (
          <div className="stack" key={k}>
            <label>
              {labels[k]}
              {current != null && base != null && (
                <small>
                  当前 {format(current)} · {data && sourceOf(data, k)} · 套餐 {format(base)}
                </small>
              )}
              <select
                name={'mode_' + k}
                value={modes[k] || ''}
                onChange={(e) => set({ ...modes, [k]: e.target.value })}
              >
                <option value="">不修改</option>
                <option value="custom">独立设置</option>
                <option value="plan">恢复跟随当前套餐</option>
              </select>
            </label>
            {modes[k] === 'custom' && (
              <input
                required
                aria-label={labels[k] + '新值'}
                type="number"
                name={'limit_' + k}
                min={k === 'quota' ? 0.001 : k === 'devices' ? 1 : 0}
                max={k === 'quota' ? 8388607 : k === 'devices' ? 200 : 100000}
                step={k === 'quota' ? 'any' : 1}
                defaultValue={
                  current != null ? (k === 'quota' ? current / 2 ** 30 : current) : undefined
                }
              />
            )}
          </div>
        )
      })}
      <small>
        独立设置在续费、换套餐和同步权益后仍有效。带宽 0 表示不限速，需兼容的
        Agent。降低额度可能限制使用，已用和赠送流量不变。
      </small>
    </fieldset>
  )
}
