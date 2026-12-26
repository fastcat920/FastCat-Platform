import { useState } from 'react'
import { Star } from 'lucide-react'
import { describe, Fault } from './api'
import { useApp, useTask } from './ui'
import type { Thread } from './contracts'
import './chat-rating.css'

export function ChatRating({ thread, changed }: { thread: Thread; changed: () => void }) {
  const { api } = useApp()
  const { run, busy } = useTask()
  const [score, pick] = useState(0)
  const [submitted, confirm] = useState(0)
  const [error, fail] = useState('')
  const recorded = thread.rating || submitted
  if (recorded)
    return (
      <small role="status" className="chatRatingDone">
        已评价 {recorded} 分，感谢反馈。
      </small>
    )
  if (!thread.can_rate) return null
  function submit() {
    if (!score || busy) return
    fail('')
    run(async () => {
      try {
        await api.request('/v1/support/rating', {
          thread: thread.id,
          round: thread.round,
          rating: score,
        })
        confirm(score)
      } catch (e) {
        fail(
          e instanceof Fault && e.code === 'conflict' ? '本轮评价状态已变化，正在同步。' : describe(e),
        )
      } finally {
        changed()
      }
    })
  }
  return (
    <section className="chatRating" aria-label="服务评价">
      <strong>本次服务满意吗？</strong>
      <div className="chatStars" role="group" aria-label="请选择 1 至 5 分">
        {[1, 2, 3, 4, 5].map((n) => (
          <button
            type="button"
            key={n}
            disabled={busy}
            aria-label={n + ' 分'}
            aria-pressed={score === n}
            onClick={() => {
              pick(n)
              fail('')
            }}
          >
            <Star aria-hidden="true" fill={score >= n ? 'currentColor' : 'none'} />
          </button>
        ))}
      </div>
      <div className="chatRatingActions">
        <small>{score ? score + ' 分 · ' : ''}提交后不可修改</small>
        <button type="button" className="primary" onClick={submit} disabled={!score || busy}>
          {busy ? '正在提交…' : '提交评价'}
        </button>
      </div>
      {error && (
        <small role="alert" className="danger">
          {error}
        </small>
      )}
    </section>
  )
}
