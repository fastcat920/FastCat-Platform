import { useState } from 'react'
import { Trash2 } from 'lucide-react'
import type { LegacyRemoval, LegacyConfirmation } from './contracts'
import { Fault } from './api'
import { roles } from './enrollment'
import { Modal, Line, useApp, useLoad, useTask } from './ui'

export type LegacyTarget = { kind: 'line' | 'agent'; id: string }
type Props = { target: LegacyTarget; close: () => void }

// Replace the review in place so a linked line and an Agent are always
// confirmed separately, even when both have the same ID.
export function RemoveLegacy({ target, close }: Props) {
  const [line, pick] = useState('')
  const current: LegacyTarget = line ? { kind: 'line', id: line } : target
  return (
    <RemovalReview
      key={current.kind + '/' + current.id}
      target={current}
      close={line ? () => pick('') : close}
      pick={pick}
    />
  )
}

function RemovalReview({ target, close, pick }: Props & { pick: (id: string) => void }) {
  const { api, notify, reload } = useApp()
  const line = target.kind === 'line'
  const path = '/v1/admin/' + (line ? 'lines' : 'agents') + '/' + target.id
  const { data: v, message, loading } = useLoad<LegacyRemoval>(path + '/removal')
  const [confirmation, set] = useState('')
  const [stale, changed] = useState(false)
  const { busy, submit } = useTask()
  const title = line ? '删除线路' : '删除原单实例'
  const allowed = v && !v.lines.length && !v.cloud && !v.peers.length
  return (
    <Modal title={title} close={close} locked={busy}>
      {message ??
        (v && (
          <form
            className="stack legacyRemoval"
            onSubmit={submit(async () => {
              if (!allowed || loading || stale || confirmation.trim() !== target.id) return
              const body: LegacyConfirmation = { id: confirmation.trim(), digest: v.digest }
              try {
                await api.request(path + '/remove', body)
              } catch (e) {
                if (e instanceof Fault && e.code === 'not_found') {
                  notify('记录已移除，列表已更新')
                  reload()
                  close()
                  return
                }
                if (
                  e instanceof Fault &&
                  ['conflict', 'machine_in_cloud', 'legacy_in_use'].includes(e.code)
                ) {
                  set('')
                  changed(true)
                  return
                }
                throw e
              }
              notify(line ? '已删除线路，实例仍保留' : '已删除原单实例，旧凭证已失效')
              reload()
              close()
            })}
          >
            <div>
              <strong>{v.name}</strong>
              {line && <Line label="授权套餐">{v.plans} 个</Line>}
              {line && <Line label="线路状态">{v.enabled ? '已启用' : '已停用'}</Line>}
            </div>
            {line && (
              <>
                <div>
                  <small>以下实例将保留</small>
                  {v.agents.map((a) => (
                    <Line key={a.id} label={(roles[a.role] || '实例') + ' · ' + a.id}>
                      {a.shared ? '其他线路共用' : '保留'}
                    </Line>
                  ))}
                </div>
                <p>
                  删除后将撤销线路授权、解除套餐绑定。客户端刷新后将不再显示这条线路，历史流量和账单会保留。
                </p>
              </>
            )}
            {!!v.lines.length && (
              <div>
                <p>此实例仍关联 {v.lines.length} 条线路。请先迁移或删除这些线路。</p>
                {v.lines.map((l) => (
                  <div className="legacyLink" key={l.id}>
                    <div>
                      <strong>{l.name}</strong>
                      <small>
                        {l.id} · {l.enabled ? '已启用' : '已停用'}
                      </small>
                    </div>
                    <button
                      type="button"
                      className="danger"
                      disabled={busy || loading}
                      onClick={() => pick(l.id)}
                    >
                      删除线路
                    </button>
                  </div>
                ))}
              </div>
            )}
            {!!v.peers.length && (
              <p>还有实例在使用该服务，请先调整它们的配置。涉及 {v.peers.join('、')}。</p>
            )}
            {v.cloud && <p>请先到「云资源」解除与该实例的关联。云服务器会保留。</p>}
            {!line && allowed && (
              <p>
                请确认流量已全部上报。删除后旧凭证立即失效，历史账单保留。服务器上的程序需手动卸载，云服务器不受影响。
              </p>
            )}
            {stale ? (
              <p role="alert">配置已变化，请重新核对后再删除。</p>
            ) : (
              allowed && (
                <label>
                  <span>
                    输入{line ? '线路' : '实例'}编号 <strong>{v.id}</strong> 确认删除
                  </span>
                  <input
                    required
                    name="confirmation"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    disabled={busy}
                    placeholder="请输入上方编号"
                    value={confirmation}
                    onChange={(e) => set(e.target.value)}
                  />
                  <small>删除后不可恢复，原编号保留用于查账。</small>
                </label>
              )
            )}
            <div className="legacyActions">
              <button type="button" disabled={busy} onClick={close}>
                {allowed ? '取消' : '返回'}
              </button>
              {stale || !allowed ? (
                <button
                  type="button"
                  disabled={loading || busy}
                  onClick={() => {
                    changed(false)
                    set('')
                    reload()
                  }}
                >
                  重新核对
                </button>
              ) : (
                <button className="danger" disabled={busy || loading || confirmation.trim() !== v.id}>
                  <Trash2 />
                  {line ? '确认删除线路' : '确认删除实例'}
                </button>
              )}
            </div>
          </form>
        ))}
    </Modal>
  )
}
