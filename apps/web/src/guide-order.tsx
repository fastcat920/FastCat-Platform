import { useEffect, useRef, useState } from 'react'
import { GripVertical, Plus } from 'lucide-react'
import { Modal, field, useApp, useTask, Empty } from './ui'
export const orderPath = '/v1/admin/content/guide-order'
export type Group = { name: string; ids: string[] }
export function Handle({
  items,
  id,
  group,
  onReorder,
  disabled = false,
}: {
  items: string[]
  id: string
  group?: string
  onReorder?: (before: string[], after: string[]) => void
  disabled?: boolean
}) {
  const { api, notify, reload } = useApp()
  const { busy, run } = useTask()
  const grip = useRef<HTMLButtonElement>(null)
  const dragType = onReorder ? 'application/x-payment-order' : 'application/x-guide-order'
  const index = items.indexOf(id)
  const locked = disabled || busy || items.length < 2 || index < 0
  function move(from: number, to: number) {
    if (locked || from < 0 || to < 0 || to >= items.length || from === to) return
    const order = items.slice()
    order.splice(to, 0, ...order.splice(from, 1))
    if (onReorder) return onReorder(items, order)
    run(async () => {
      try {
        await api.request(orderPath, {
          action: group === undefined ? 'categories' : 'documents',
          name: group,
          order,
        })
        notify('排序已保存')
      } finally {
        reload()
      }
    })
  }
  useEffect(() => {
    const row = grip.current?.closest<HTMLElement>('tr, .guideCategory')
    if (!row || locked) return
    const events = new AbortController()
    const options = { signal: events.signal }
    const clear = () => row.classList.remove('guideDrop')
    row.addEventListener(
      'dragover',
      (e) => {
        if (!e.dataTransfer?.types.includes(dragType)) return
        e.preventDefault()
        e.dataTransfer.dropEffect = 'move'
        row.classList.add('guideDrop')
      },
      options,
    )
    row.addEventListener(
      'dragleave',
      (e) => {
        if (!(e.relatedTarget instanceof Node && row.contains(e.relatedTarget))) clear()
      },
      options,
    )
    document.addEventListener('dragend', clear, options)
    row.addEventListener(
      'drop',
      (e) => {
        clear()
        const data = e.dataTransfer?.getData(dragType)
        if (!data) return
        e.preventDefault()
        let source
        try {
          source = JSON.parse(data)
        } catch {
          return
        }
        if (!Array.isArray(source) || source[0] !== (group ?? null)) {
          notify('只能在同一分类内排序', true)
          return
        }
        move(items.indexOf(source[1]), index)
      },
      options,
    )
    return () => {
      events.abort()
      clear()
    }
  })
  return (
    <button
      type="button"
      className="guideGrip"
      ref={grip}
      aria-label="调整排序"
      title={disabled ? '清除筛选后排序' : '拖到同组目标行，或用上下键移动'}
      disabled={locked}
      draggable={!locked}
      onDragStart={(e) => {
        e.dataTransfer.effectAllowed = 'move'
        e.dataTransfer.setData(dragType, JSON.stringify([group, id]))
      }}
      onKeyDown={(e) => {
        if (['ArrowUp', 'ArrowDown'].includes(e.key)) {
          e.preventDefault()
          move(index, index + (e.key === 'ArrowUp' ? -1 : 1))
        }
      }}
    >
      <GripVertical size={17} />
    </button>
  )
}
export function Categories({
  groups,
  close,
  create,
}: {
  groups: Group[]
  close: () => void
  create: () => void
}) {
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const [edit, set] = useState<{ group: Group; action: 'rename' | 'remove' }>()
  const names = groups.map((g) => g.name).filter(Boolean)
  return (
    <Modal title="分类管理" drawer close={close} locked={busy}>
      <button className="primary" onClick={create}>
        <Plus />
        新建分类
      </button>
      {!groups.length && <Empty>暂无分类</Empty>}
      {groups.map((g) => (
        <div key={g.name} className="guideCategory">
          {g.name && <Handle items={names} id={g.name} />}
          <strong>{g.name || '未分类'}</strong>
          <small>{g.ids.length} 篇</small>
          {g.name && (
            <>
              <button onClick={() => set({ group: g, action: 'rename' })}>编辑</button>
              <button onClick={() => set({ group: g, action: 'remove' })}>删除</button>
            </>
          )}
        </div>
      ))}
      {edit && (
        <Modal
          title={edit.action === 'rename' ? '编辑分类' : '删除分类'}
          close={() => set(undefined)}
          locked={busy}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const target = field(f, 'target')
              if (edit.action === 'rename' && (!target || names.includes(target))) {
                notify('请填写不同且未被使用的名称', true)
                return
              }
              await api.request(orderPath, { action: edit.action, name: edit.group.name, target })
              set(undefined)
              reload()
              notify('分类已更新')
            })}
          >
            {edit.action === 'rename' ? (
              <label>
                分类名称
                <input name="target" defaultValue={edit.group.name} required maxLength={30} />
              </label>
            ) : (
              <>
                <p>确定删除「{edit.group.name}」？</p>
                {!!edit.group.ids.length && (
                  <label>
                    将 {edit.group.ids.length} 篇文档迁移至
                    <select name="target" required defaultValue="">
                      <option disabled value="">
                        请选择其他分类
                      </option>
                      {names
                        .filter((n) => n !== edit.group.name)
                        .map((n) => (
                          <option key={n}>{n}</option>
                        ))}
                    </select>
                    {names.length === 1 && <small>请先新建一个分类。</small>}
                  </label>
                )}
              </>
            )}
            <button disabled={busy} className="primary">
              {edit.action === 'rename' ? '保存' : '确认删除'}
            </button>
          </form>
        </Modal>
      )}
    </Modal>
  )
}
