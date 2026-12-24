export type DesktopPolicy = {
  title?: string
  mode: 'normal' | 'recommended' | 'silent'
  auto_install: boolean
  background: boolean
  resume_vpn: boolean
  ignore: boolean
  reminder_hours: number
  notify: boolean
  auto_rollout: boolean
  auto_pause: boolean
  min_samples: number
  failure_percent: number
}
export function initialPolicy(available: boolean): DesktopPolicy {
  return {
    mode: 'normal',
    auto_install: available,
    background: true,
    resume_vpn: true,
    ignore: true,
    reminder_hours: 24,
    notify: true,
    auto_rollout: false,
    auto_pause: true,
    min_samples: 100,
    failure_percent: 5,
  }
}

export function DesktopSettings({
  policy,
  change,
  available,
  compatible,
  required,
  partial,
  due,
  schedule,
}: {
  policy: DesktopPolicy
  change: (p: DesktopPolicy) => void
  available: boolean
  compatible: boolean
  required: boolean
  partial: boolean
  due: string
  schedule: (due: string) => void
}) {
  const p = policy
  function patch(v: Partial<DesktopPolicy>) {
    change({ ...p, ...v })
  }
  return (
    <div className="stack desktopPolicy">
      <label className="check">
        <input
          type="checkbox"
          checked={p.auto_install}
          disabled={!available && !p.auto_install}
          onChange={(e) =>
            patch({
              auto_install: e.target.checked,
              auto_rollout: e.target.checked && p.auto_rollout,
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
          Windows 和 Linux 请选择具体架构，macOS 直装版请选择 DMG。
        </p>
      )}
      {!required && (
        <label>
          提醒方式
          <select
            value={p.mode}
            onChange={(e) =>
              patch({
                mode: e.target.value as DesktopPolicy['mode'],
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
      <details>
        <summary>高级设置</summary>
        <div className="stack">
          <label>
            定时发布（本地时间）
            <input type="datetime-local" value={due} onChange={(e) => schedule(e.target.value)} />
            <small>留空立即发布。到点后会再次校验安装包，每个平台可安排一个版本。</small>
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
          <label className="check">
            <input
              type="checkbox"
              disabled={p.mode === 'silent'}
              checked={p.background}
              onChange={(e) => patch({ background: e.target.checked })}
            />
            允许客户端后台下载
          </label>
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
              checked={p.notify}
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
          {partial && p.auto_install && (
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
          <label className="check">
            <input
              type="checkbox"
              disabled={partial && p.auto_install && p.auto_rollout}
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
            </div>
          )}
          {partial && p.auto_install && p.auto_rollout && (
            <small>
              从当前比例逐级扩大至 5%、20%、50%、100%。每级分别至少观察 2、2、4、12
              小时，每次重新统计有效样本。
            </small>
          )}
          {p.auto_pause && (
            <small>
              样本达标后，下载失败率达 15%、回退率达 2%、连接恢复失败率达 10%
              或安装失败率达到设定阈值时，暂停发布并通知管理员。
            </small>
          )}
          <small>最低系统和更新器版本由构建时签名的安装包信息指定。</small>
        </div>
      </details>
    </div>
  )
}
