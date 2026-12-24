// The native backdrop reports the dialog itself as its event target, as do
// clicks on the dialog's padding. Only a gesture wholly outside dismisses it.
export function dismissOnBackdrop(root: HTMLElement) {
  let pressed: HTMLDialogElement | null = null

  function backdrop(event: MouseEvent) {
    const dialog = event.target
    if (!(dialog instanceof HTMLDialogElement) || !dialog.open) return null
    const { left, right, top, bottom } = dialog.getBoundingClientRect()
    const { clientX: x, clientY: y } = event
    return x < left || x >= right || y < top || y >= bottom ? dialog : null
  }

  function start(event: PointerEvent) {
    pressed = event.isPrimary && event.button === 0 ? backdrop(event) : null
  }
  function reset() {
    pressed = null
  }
  function click(event: MouseEvent) {
    const dialog = backdrop(event)
    const started = pressed
    reset()
    if (!dialog) return

    // Keep the modal in the top layer through pointerup. A click must never
    // reach an underlying action or a parent drawer through a React portal.
    event.stopPropagation()
    event.preventDefault()
    if (started !== dialog) return

    // Use the Escape path, including busy locks and unsaved-change prompts.
    if (typeof dialog.requestClose === 'function') dialog.requestClose()
    else if (dialog.dispatchEvent(new Event('cancel', { cancelable: true }))) dialog.close()
  }

  root.addEventListener('pointerdown', start)
  root.addEventListener('pointercancel', reset)
  root.addEventListener('click', click)
  return () => {
    root.removeEventListener('pointerdown', start)
    root.removeEventListener('pointercancel', reset)
    root.removeEventListener('click', click)
  }
}
