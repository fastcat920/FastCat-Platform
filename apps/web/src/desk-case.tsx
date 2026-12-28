import { useState } from 'react'
import type { Thread } from './contracts'
import { Modal, useApp, useTask } from './ui'
export const priorities = ['低优先级', '普通', '重要', '紧急']
export const progressLabels: Record<string, string> = {
  active: '接待中',
  customer: '待用户回复',
  follow: '待跟进',
  resolved: '已解决',
}
export function CaseEditor({
  initial,
  close,
  changed,
}: {
  initial: Thread
  close: () => void
  changed: () => void
}) {
  const [t] = useState(initial)
  const [progress, set] = useState(t.progress || 'active')
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const date = new Date((t.due || 0) * 1000)
  const stale = t.desk_revision !== initial.desk_revision || !initial.mine || t.round !== initial.round
  return (
    <Modal drawer title="会话设置" close={close} locked={busy}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          if (stale) return
          const due =
            progress === 'follow' ? Math.floor(new Date(String(f.get('due'))).getTime() / 1000) : 0
          if (progress === 'follow' && !(due > Date.now() / 1000)) {
            notify('请选择未来的跟进时间', true)
            return
          }
          await api.request('/v1/admin/support/' + encodeURIComponent(t.id) + '/case', {
            subject: f.get('subject'),
            note: f.get('note'),
            priority: Number(f.get('priority')),
            progress,
            due,
            revision: t.desk_revision,
            round: t.round,
          })
          changed()
          close()
          notify('会话设置已保存')
        })}
      >
        <label>
          会话主题
          <input
            name="subject"
            maxLength={80}
            defaultValue={t.subject}
            placeholder="仅客服可见，请勿填写敏感信息"
          />
        </label>
        <label>
          内部备注
          <textarea
            name="note"
            maxLength={500}
            defaultValue={t.note}
            placeholder="仅本轮接待客服可见，请勿填写密码等敏感信息"
          />
        </label>
        <label>
          优先级
          <select name="priority" defaultValue={t.priority ?? 1}>
            {priorities.map((v, i) => (
              <option key={v} value={i}>
                {v}
              </option>
            ))}
          </select>
        </label>
        <label>
          处理进度
          <select value={progress} onChange={(e) => set(e.target.value)}>
            {Object.entries(progressLabels).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </label>
        {progress === 'follow' && (
          <label>
            跟进时间
            <input
              type="datetime-local"
              name="due"
              required
              defaultValue={
                t.due
                  ? new Date(date.getTime() - date.getTimezoneOffset() * 60000)
                      .toISOString()
                      .slice(0, 16)
                  : ''
              }
            />
          </label>
        )}
        <small>客户再次发消息时会恢复接待中。标记已解决后仍可继续交流，结束会话后归档。</small>
        {stale && <span role="alert">会话已更新，请关闭后重新打开。</span>}
        <button className="primary" disabled={busy || stale}>
          保存设置
        </button>
      </form>
    </Modal>
  )
}
