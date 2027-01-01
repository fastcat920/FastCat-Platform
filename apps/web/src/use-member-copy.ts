import { useLayoutEffect, useRef } from 'react'
import { copyFeedback } from './interaction-spec'
import { feedbackOrigin, useApp } from './ui'

// The OS permission prompt may resolve after a navigation or a newer copy.
// Neither an obsolete result nor the copied text belongs in a status bubble.
export function useMemberCopy() {
  const { notify } = useApp()
  const last = useRef(0)
  useLayoutEffect(
    () => () => {
      last.current++
    },
    [],
  )
  return async function copy(
    value: string,
    success: string,
    failure: string = copyFeedback.failed,
    manual?: (text: string) => void,
  ) {
    const attempt = ++last.current
    const active = feedbackOrigin()
    let copied = false
    if (value.trim()) {
      try {
        await navigator.clipboard.writeText(value)
        copied = true
      } catch {
        // Retain a manual fallback in the original view.
      }
    }
    if (attempt !== last.current || !active()) return
    manual?.(copied ? '' : value)
    notify(copied ? success : failure, !copied)
  }
}
