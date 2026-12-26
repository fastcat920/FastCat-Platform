import { useState } from 'react'
import {
  activePreset,
  canInstall,
  currentPolicy,
  directDesktop,
  presetFor,
  presets,
  withPolicy,
  type Policy,
  type Preset,
  type Release,
} from './release-presets'

type Props = { release: Release; available: boolean; change: (v: Release) => void }

export function ReleasePresets({ release: r, available, change }: Props) {
  const p = currentPolicy(r)
  const active = activePreset(r, available)
  const partial = r.rollout_bps < 10000
  const required = !!r.required_below
  return (
    <div className="releaseTemplate">
      <div className="templateCaption">发布模板{!active && <small>已自定义</small>}</div>
      <div role="group" aria-label="发布模板" className="templateOptions">
        {(Object.keys(presets) as Preset[]).map((key) => (
          <button
            key={key}
            type="button"
            aria-pressed={active === key}
            onClick={() => change(presetFor(r, key, available))}
          >
            {presets[key]}
          </button>
        ))}
      </div>
      <div aria-live="polite" className={'templateSummary' + (required ? ' mandatory' : '')}>
        <strong>
          {required ? '全量强制更新' : partial ? '灰度 ' + r.rollout_bps / 100 + '%' : '全量发布'}
        </strong>
        {required
          ? (r.required_below || 0) < 1 || (r.build > 0 && (r.required_below || 0) > r.build)
            ? ' · 请在高级设置中填写有效门槛，不能高于新构建号。'
            : r.build
              ? ' · 构建号低于 ' + r.required_below + ' 的用户须更新才能继续使用。'
              : ' · 请填写新构建号，低于门槛的用户须更新才能继续使用。'
          : ' · ' +
            (p.mode === 'recommended' ? '推荐更新' : p.mode === 'silent' ? '空闲安装' : '普通更新') +
            ' · ' +
            (p.ignore ? '可忽略' : '不可忽略') +
            ' · ' +
            p.reminder_hours +
            ' 小时后再提醒'}
        <small>
          {required || p.notify ? '消息中心提醒' : '仅在应用内提示'}
          {partial ? (p.auto_rollout ? ' · 达标后自动扩大灰度' : ' · 需手动扩大灰度') : ''}
          {p.auto_install
            ? ' · 安装后重启应用'
            : r.platform === 'android'
              ? ' · 用户确认安装 APK'
              : directDesktop(r.platform)
                ? ' · 手动安装'
                : ' · 通过商店更新'}
        </small>
      </div>
    </div>
  )
}

// Keep decimal input editable while the form is open. Reset it when a template
// changes its value, including when switching directly between gray releases.
function Percentage({ bps, change }: { bps: number; change: (n: number) => void }) {
  const [draft, setDraft] = useState({ text: String(bps / 100), bps })
  return (
    <label>
      灰度比例（%）
      <input
        type="number"
        required
        min={0.01}
        max={99.99}
        step={0.01}
        value={draft.bps === bps ? draft.text : String(bps / 100)}
        onChange={(e) => {
          const next = e.target.validity.valid ? Math.round(Number(e.target.value) * 100) : bps
          setDraft({ text: e.target.value, bps: next })
          if (next !== bps) change(next)
        }}
      />
    </label>
  )
}

export function ReleaseSettings({
  release: r,
  change,
  available,
  due,
  schedule,
  templateRevision,
}: Props & { templateRevision: number; due: string; schedule: (v: string) => void }) {
  const p = currentPolicy(r)
  const required = !!r.required_below
  const partial = r.rollout_bps < 10000
  const desktop = directDesktop(r.platform)
  const apk = r.platform === 'android'
  const compatible = canInstall(r)
  const health = desktop || apk
  const expand = partial && (p.auto_install || apk)
  function patch(v: Partial<Policy>, fields: Partial<Release> = {}) {
    change(withPolicy({ ...r, ...fields }, { ...p, ...v }))
  }
  return (
    <div className="stack releaseSettings">
      {desktop && (
        <>
          <label className="check">
            <input
              type="checkbox"
              checked={p.auto_install}
              disabled={!available && !p.auto_install}
              onChange={(e) =>
                patch({
                  auto_install: e.target.checked,
                  background: e.target.checked,
                  resume_vpn: e.target.checked,
                  mode: p.mode === 'silent' ? 'normal' : p.mode,
                })
              }
            />
            自动安装并重启应用
          </label>
          {!available ? (
            <small>面板尚未配置独立更新公钥，当前可发布手动下载版本。</small>
          ) : (
            p.auto_install && (
              <small>安装包与同名 .fcp.json 签名文件必须放在同一目录。系统可能提示授权。</small>
            )
          )}
          {p.auto_install && !compatible && (
            <p role="alert" className="infraError">
              Windows 和 Linux 请选择具体架构，macOS 直装版请选择 DMG。也可关闭自动安装。
            </p>
          )}
        </>
      )}
      {!health && (
        <small>
          {required
            ? '请先确认目标版本在所有投放地区均可获取，避免旧版用户被阻断。'
            : '灰度比例只控制客户端更新提示。商店上架和安装进度由 Apple 管理。'}
        </small>
      )}
      <details>
        <summary>高级设置</summary>
        <div className="stack">
          <div className="releasePair">
            <label>
              发布方式
              <select
                aria-label="发布方式"
                value={required ? 'required' : partial ? 'partial' : 'full'}
                onChange={(e) => {
                  const force = e.target.value === 'required'
                  patch(
                    {
                      mode: force ? 'normal' : p.mode,
                      notify: force || p.notify,
                      ignore: !force && p.ignore,
                    },
                    {
                      required_below: force ? r.build || 1 : 0,
                      rollout_bps: e.target.value === 'partial' ? 500 : 10000,
                    },
                  )
                }}
              >
                <option value="full">全量发布</option>
                <option value="partial">灰度发布</option>
                <option value="required">强制更新</option>
              </select>
            </label>
            {required ? (
              <label>
                低于此构建号必须更新
                <input
                  type="number"
                  required
                  min={1}
                  max={r.build || undefined}
                  disabled={!r.build}
                  value={r.build && (r.required_below || 0) > 0 ? r.required_below : ''}
                  placeholder="先填写构建号"
                  onChange={(e) => change({ ...r, required_below: Number(e.target.value) || -1 })}
                />
              </label>
            ) : partial ? (
              <Percentage
                key={templateRevision}
                bps={r.rollout_bps}
                change={(rollout_bps) => change({ ...r, rollout_bps })}
              />
            ) : null}
          </div>
          {!required && (
            <label>
              提醒方式
              <select
                aria-label="提醒方式"
                value={p.mode}
                onChange={(e) =>
                  patch({
                    mode: e.target.value as Policy['mode'],
                    background: e.target.value === 'silent' || p.background,
                  })
                }
              >
                <option value="normal">普通更新</option>
                <option value="recommended">推荐更新</option>
                {p.auto_install && <option value="silent">空闲时安装（需要用户开启）</option>}
              </select>
            </label>
          )}
          <label>
            定时发布（本地时间）
            <input type="datetime-local" value={due} onChange={(e) => schedule(e.target.value)} />
            <small>
              留空立即发布。每个平台可安排一个版本。
              {health ? '到时重新校验安装包。' : '定时发布仅控制面板推送时间。'}
            </small>
          </label>
          <label>
            更新标题
            <input
              maxLength={80}
              value={p.title || ''}
              placeholder="默认显示新版本号"
              onChange={(e) => patch({ title: e.target.value })}
            />
          </label>
          {(p.auto_install || apk) && (
            <label className="check">
              <input
                type="checkbox"
                disabled={p.mode === 'silent'}
                checked={p.background}
                onChange={(e) => patch({ background: e.target.checked })}
              />
              允许客户端后台下载
            </label>
          )}
          {apk && p.background && (
            <small>用户在应用中开启后，仅在非计费网络预下载，安装仍需用户确认。</small>
          )}
          {p.auto_install && (
            <label className="check">
              <input
                type="checkbox"
                checked={p.resume_vpn}
                onChange={(e) => patch({ resume_vpn: e.target.checked })}
              />
              更新后恢复原 VPN 连接
            </label>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={required || p.notify}
              disabled={required}
              onChange={(e) => patch({ notify: e.target.checked })}
            />
            通过消息中心提醒
          </label>
          {!required && (
            <>
              <label className="check">
                <input
                  type="checkbox"
                  checked={p.ignore}
                  onChange={(e) => patch({ ignore: e.target.checked })}
                />
                允许忽略此版本
              </label>
              <label>
                稍后提醒间隔（小时）
                <input
                  type="number"
                  required
                  min={1}
                  max={720}
                  value={p.reminder_hours || ''}
                  onChange={(e) => patch({ reminder_hours: Number(e.target.value) })}
                />
              </label>
            </>
          )}
          {expand && (
            <label className="check">
              <input
                type="checkbox"
                checked={p.auto_rollout}
                onChange={(e) =>
                  patch({ auto_rollout: e.target.checked, auto_pause: e.target.checked || p.auto_pause })
                }
              />
              健康检查通过后自动扩大灰度
            </label>
          )}
          {health && (
            <>
              <label className="check">
                <input
                  type="checkbox"
                  disabled={expand && p.auto_rollout}
                  checked={p.auto_pause}
                  onChange={(e) => patch({ auto_pause: e.target.checked })}
                />
                异常时自动暂停
              </label>
              {p.auto_pause && (
                <div className="releasePair">
                  <label>
                    最小样本量
                    <input
                      required
                      type="number"
                      min={10}
                      max={1000000}
                      value={p.min_samples || ''}
                      onChange={(e) => patch({ min_samples: Number(e.target.value) })}
                    />
                  </label>
                  {p.auto_install && (
                    <label>
                      安装失败率阈值（%）
                      <input
                        required
                        type="number"
                        min={1}
                        max={100}
                        value={p.failure_percent || ''}
                        onChange={(e) => patch({ failure_percent: Number(e.target.value) })}
                      />
                    </label>
                  )}
                </div>
              )}
              {expand && p.auto_rollout && (
                <small>
                  达到样本要求后逐级扩大灰度。升至 5%、20%、50%、100% 前分别至少观察 2、2、4、12
                  小时，每级重新统计。
                  {apk && '须有足够设备校验并运行新版本，且占开始下载设备的 95% 以上。'}
                </small>
              )}
              {p.auto_pause && (
                <small>
                  样本达标后，下载失败率达 15%
                  {p.auto_install && '、回退率达 2%、连接恢复失败率达 10% 或安装失败率达到设定阈值'}
                  触发暂停，并通知管理员。
                </small>
              )}
              {p.auto_install && <small>最低系统和更新器版本由构建时签名的安装包信息指定。</small>}
            </>
          )}
        </div>
      </details>
    </div>
  )
}
