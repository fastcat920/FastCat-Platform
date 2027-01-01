import { createPortal } from 'react-dom'
import { FilterSlot, InsideOptions } from './ui'
import { dismissOnBackdrop } from './dialog-backdrop'
import {
  Children,
  Fragment,
  isValidElement,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { ChevronDown, Filter, X } from 'lucide-react'
import './list-tools.css'

// Keep children mounted when crossing the breakpoint so an open editor keeps its draft.
export function useCompactActions() {
  const [narrow, set] = useState(() => window.matchMedia('(max-width: 850px)').matches)
  useEffect(() => {
    const q = window.matchMedia('(max-width: 850px)')
    const sync = () => set(q.matches)
    sync()
    q.addEventListener('change', sync)
    return () => q.removeEventListener('change', sync)
  }, [])
  return narrow
}

export function SecondaryActions({ children }: { children: ReactNode }) {
  const narrow = useCompactActions()
  return (
    <RowActions label="更多" secondary inline={!narrow}>
      {children}
    </RowActions>
  )
}

// Count visible controls, not layout wrappers, disabled state, or the contents
// of a button. Components such as RemovePlan each own one trigger and a dialog.
export function rowActionCount(children: ReactNode): number {
  let count = 0
  Children.forEach(children, (child) => {
    if (!isValidElement<{ children?: ReactNode; hidden?: boolean }>(child) || child.props.hidden) return
    if (
      child.type === Fragment ||
      (typeof child.type === 'string' && child.type !== 'button' && child.type !== 'a')
    ) {
      count += rowActionCount(child.props.children)
    } else {
      count++
    }
  })
  return count
}

type RowActionProps = {
  children: ReactNode
  label?: string
  width?: number
  inline?: boolean
  secondary?: boolean
}

export function RowActions({ count, ...props }: RowActionProps & { count?: number }) {
  // Named creation menus and responsive toolbars have their own layout.
  if (!props.label) {
    count ??= rowActionCount(props.children)
    if (!count) return null
    if (count <= 2) return <div className="rowButtons">{props.children}</div>
  }
  return <ActionMenu {...props} />
}

function ActionMenu({
  inline = false,
  secondary = false,
  children,
  label,
  width = 176,
}: RowActionProps) {
  const id = useId()
  const anchor = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  useEffect(() => {
    if (!open) return
    const menu = document.getElementById(id)
    const dismiss = (event: Event) => {
      if (menu?.matches(':popover-open') && !menu.contains(event.target as Node)) menu.hidePopover()
    }
    const resize = () => {
      if (menu?.matches(':popover-open')) menu.hidePopover()
    }
    window.addEventListener('resize', resize)
    document.addEventListener('scroll', dismiss, true)
    return () => {
      window.removeEventListener('resize', resize)
      document.removeEventListener('scroll', dismiss, true)
    }
  }, [id, open])
  return (
    <div className={inline ? 'inlineActions' : label ? 'createOptions' : 'rowOptions'}>
      <button
        type="button"
        ref={anchor}
        className={inline ? 'inlineTrigger' : label && !secondary ? 'primary' : undefined}
        popoverTarget={inline ? undefined : id}
      >
        {label || '操作'} <ChevronDown size={14} />
      </button>
      <div
        popover={inline ? undefined : 'auto'}
        onToggle={(e) => setOpen(e.newState === 'open')}
        id={id}
        className={inline ? 'inlineActions' : label ? 'optionList createList' : 'optionList'}
        onBeforeToggle={(e) => {
          if (e.newState !== 'open') return
          const menu = e.currentTarget
          const box = anchor.current!.getBoundingClientRect()
          const below = innerHeight - box.bottom - 12
          const above = box.top - 12
          const up = below < 260 && above > below
          Object.assign(menu.style, {
            width: width + 'px',
            right: Math.max(8, Math.min(innerWidth - width - 8, innerWidth - box.right)) + 'px',
            top: up ? 'auto' : box.bottom + 4 + 'px',
            bottom: up ? innerHeight - box.top + 4 + 'px' : 'auto',
            maxHeight: (up ? above : below) + 'px',
          })
        }}
        onClick={(e) => {
          if ((e.target as Element).closest('button') && e.currentTarget.matches(':popover-open')) {
            e.currentTarget.hidePopover()
            anchor.current?.focus({ preventScroll: true })
          }
        }}
      >
        <InsideOptions.Provider value={true}>{children}</InsideOptions.Provider>
      </div>
    </div>
  )
}

export function ListFilter({
  children,
  result,
  onOpen,
  onApply,
}: {
  children: ReactNode
  result?: string
  onOpen?: () => void
  onApply?: () => void
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const [count, set] = useState(0)
  useEffect(() => {
    update()
    return dismissOnBackdrop(ref.current!)
  }, [])
  function update() {
    const fields = ref.current?.querySelectorAll<HTMLInputElement | HTMLSelectElement>(
      'input:not([type=hidden]),select',
    )
    if (fields)
      set(
        [...fields].filter((f) =>
          f instanceof HTMLSelectElement
            ? f.selectedIndex > 0
            : f.type === 'checkbox'
              ? f.checked
              : f.value.trim(),
        ).length,
      )
  }
  const slot = useContext(FilterSlot)
  const trigger = (
    <div className="listFilter">
      <button
        type="button"
        aria-haspopup="dialog"
        onClick={() => {
          onOpen?.()
          ref.current?.showModal()
        }}
      >
        <Filter size={15} />
        过滤器{count > 0 && <span>{count}</span>}
      </button>
      {result && (
        <span className="filterResult" role="status">
          {result}
        </span>
      )}
    </div>
  )
  return (
    <>
      {slot ? createPortal(trigger, slot) : trigger}
      <dialog
        ref={ref}
        className="sidePanel filterDrawer"
        aria-label="过滤器"
        onClose={() => {
          if (!onApply && !ref.current?.querySelector('form')) update()
        }}
        onSubmit={() => {
          update()
          ref.current?.close()
        }}
        onReset={() => requestAnimationFrame(update)}
      >
        <div className="modal">
          <header>
            <h2>过滤器</h2>
            <button
              type="button"
              className="icon"
              aria-label="关闭过滤器"
              onClick={() => ref.current?.close()}
            >
              <X />
            </button>
          </header>
          {children}
          <button
            type="button"
            className="primary filterDone"
            onClick={() => {
              onApply?.()
              update()
              ref.current?.close()
            }}
          >
            查看结果
          </button>
        </div>
      </dialog>
    </>
  )
}
