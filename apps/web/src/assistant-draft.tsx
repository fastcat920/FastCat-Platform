import { useState } from 'react'
import { aiBase, References, type Closing } from './assistant-common'
import { Empty, Modal, field, useApp, useLoad, useTask } from './ui'
import type { AIAgent, AIAnswer, KnowledgeMatch } from './contracts'

type Choice = Pick<AIAgent, 'id' | 'revision' | 'name' | 'description'>
type Props = Closing &
  (
    | { selected: AIAgent; thread?: never; onDraft?: never; current?: never }
    | { thread: string; selected?: never; onDraft: (text: string) => void; current: string }
  )
export function AssistantDraft({ selected, thread, onDraft, current, close }: Props) {
  const { api, notify } = useApp()
  const { busy, submit, run } = useTask()
  const { data, message } = useLoad<Choice[]>(selected ? null : aiBase + 'options')
  const [agent, set] = useState('')
  const [elapsed, record] = useState(0)
  const [failed, manual] = useState(false)
  const [answer, show] = useState<AIAnswer>()
  const [matches, found] = useState<KnowledgeMatch[]>()
  const [question, ask] = useState('')
  const choice = selected || data?.find((a) => a.id === agent) || data?.[0]
  function insert(text: string) {
    if (!onDraft) return
    const draft = current?.trim() ? current + '\n' + text : text
    if (draft.length > 2000 || new TextEncoder().encode(draft).length > 6000) {
      notify('草稿过长，请先精简内容', true)
      return
    }
    onDraft(draft)
    close()
    notify('已填入草稿，请核对后发送')
  }
  return (
    <Modal title={thread ? 'AI 草稿' : '调试智能体'} close={close} locked={busy}>
      <div className="stack">
        {message}
        <form
          className="stack"
          onSubmit={submit(async (f) => {
            if (!choice) return
            show(undefined)
            found(undefined)
            manual(false)
            const start = performance.now()
            const result = await api
              .request<AIAnswer>(aiBase + (thread ? 'draft' : 'debug'), {
                simulation: !thread && f.get('simulation') === 'yes',
                agent: choice.id,
                revision: choice.revision,
                thread,
                question: field(f, 'question'),
              })
              .catch((err) => {
                manual(true)
                throw err
              })
              .finally(() => record(Math.round(performance.now() - start)))
            show(result)
          })}
        >
          {selected ? (
            <strong>{selected.name}</strong>
          ) : data?.length ? (
            <label>
              选择智能体
              <select
                value={choice?.id}
                disabled={busy}
                onChange={(e) => {
                  set(e.target.value)
                  show(undefined)
                }}
              >
                {data.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name}
                  </option>
                ))}
              </select>
            </label>
          ) : data ? (
            <p className="caption">暂无已启用的智能体，可先检索共享知识。</p>
          ) : null}
          {selected && (
            <label>
              调试模式
              <select name="simulation" defaultValue="yes" onChange={() => show(undefined)}>
                <option value="yes">模拟自动接待（不发送消息）</option>
                <option value="no">智能体直接调试</option>
              </select>
              <small>模拟当前智能体的回复及安全检查，不执行人工分配。请使用虚构测试内容。</small>
            </label>
          )}
          {choice?.description && <small>{choice.description}</small>}
          <label>
            {thread ? '问题摘要' : '测试问题'}
            <textarea
              name="question"
              required
              value={question}
              rows={4}
              maxLength={1500}
              disabled={busy}
              onChange={(e) => {
                ask(e.target.value)
                show(undefined)
                found(undefined)
              }}
              placeholder="请输入不含个人信息的业务问题"
            />
          </label>
          <small>
            生成时会把输入的问题和匹配的知识片段发送给所选模型。不会自动读取聊天记录或发送消息。
          </small>
          <div className="actions">
            {thread && (
              <button
                type="button"
                disabled={!question.trim() || busy}
                onClick={() =>
                  run(async () => {
                    show(undefined)
                    found(
                      await api.request<KnowledgeMatch[]>(aiBase + 'retrieve', { question, limit: 5 }),
                    )
                  })
                }
              >
                检索知识
              </button>
            )}
            <button type="submit" className="primary" disabled={busy || !choice || !question.trim()}>
              {busy ? '请求中…' : thread ? '生成草稿' : '开始调试'}
            </button>
          </div>
        </form>
        {matches &&
          (matches.length ? (
            matches.map((m) => (
              <div className="stack aiResult" key={m.document + '-' + m.chunk}>
                <strong>{m.name}</strong>
                <p className="aiPlain">{m.body}</p>
                <button type="button" onClick={() => insert(m.body)}>
                  填入草稿
                </button>
              </div>
            ))
          ) : (
            <Empty>没有找到相关知识</Empty>
          ))}
        {failed && !busy && (
          <div role="status" className="stack">
            <strong>生成失败 · {elapsed} ms</strong>
            <span>请人工核对并撰写回复，现有草稿已保留。</span>
            {thread && (
              <button type="button" onClick={close}>
                返回会话
              </button>
            )}
          </div>
        )}
        {answer && (
          <>
            <div className="viewHeading">
              <strong>{thread ? '回复草稿' : '调试结果'}</strong>
              <small>
                {answer.fallback ? '备用模型 · ' : ''}
                {answer.model} · {elapsed} ms
              </small>
            </div>
            <div className="aiResult aiPlain">{answer.text}</div>
            <small>
              {!answer.sources.length ? '未匹配到知识，请先核对事实。' : '请核对引用内容。'}
              涉及退款、账号安全或权益变更时交由人工处理。
            </small>
            {onDraft && (
              <button type="button" className="primary" onClick={() => insert(answer.text)}>
                {current?.trim() ? '追加到草稿' : '填入草稿'}
              </button>
            )}
            {answer.sources.length > 0 && (
              <>
                <strong>参考知识</strong>
                <References items={answer.sources} />
              </>
            )}
          </>
        )}
      </div>
    </Modal>
  )
}
