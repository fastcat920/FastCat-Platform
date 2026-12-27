import { useId, useState, type ReactNode } from 'react'
import type {
  AIRecord,
  AIModel,
  AIProvider,
  AIUsage,
  AIAgent,
  KnowledgeCollection,
  KnowledgeDocument,
  KnowledgeMatch,
} from './contracts'
import { ListFilter } from './list-tools'
import { Modal, useApp, useTask } from './ui'
import './assistant.css'

export const aiBase = '/v1/admin/support/ai/'
export type Catalog = {
  providers: AIProvider[]
  models: AIModel[]
  agents: AIAgent[]
  collections: KnowledgeCollection[]
  usage: AIUsage[]
}
export type Knowledge = {
  collections: KnowledgeCollection[]
  documents: (KnowledgeDocument & { imported: number; indexed: number })[]
}
export type Closing = { close: () => void }

export function record(item?: AIRecord) {
  return { id: item?.id || '', revision: item?.revision || 0 }
}
export function usable(data: Catalog, m: AIModel) {
  return m.enabled && data.providers.some((p) => p.id === m.provider && p.enabled)
}

export function FormPanel({
  title,
  children,
  close,
  submit,
  action = '保存',
  disabled = false,
  destructive = false,
}: Closing & {
  title: string
  children: ReactNode
  submit: (fields: FormData) => Promise<void>
  action?: string
  disabled?: boolean
  destructive?: boolean
}) {
  const { busy, submit: handle } = useTask()
  const id = useId()
  return (
    <Modal
      title={title}
      editForm
      locked={busy}
      close={close}
      actions={
        <div className="chainActions">
          <button
            type="submit"
            className={destructive ? 'danger' : 'primary'}
            disabled={busy || disabled}
            form={id}
          >
            {busy ? '处理中…' : action}
          </button>
        </div>
      }
    >
      <form className="stack aiForm" id={id} onSubmit={handle(submit)}>
        <fieldset className="stack" disabled={busy}>
          {children}
        </fieldset>
      </form>
    </Modal>
  )
}
export function useSaveAI(close: () => void) {
  const { api, reload, notify } = useApp()
  return async (path: string, body: unknown, message: string) => {
    await api.request(aiBase + path, body)
    close()
    reload()
    notify(message)
  }
}
const names = {
  provider: '模型服务',
  model: '模型',
  agent: '智能体',
  collection: '知识库',
  document: '知识条目',
}
export type Removal = { kind: keyof typeof names; item: AIRecord & { name: string } }
export function RemoveAI({ kind, item, close }: Closing & Removal) {
  const save = useSaveAI(close)
  return (
    <FormPanel
      title={'删除' + names[kind]}
      action="确认删除"
      destructive
      close={close}
      submit={() => save('remove', { kind, ...record(item) }, names[kind] + '已删除')}
    >
      <p>确定删除「{item.name}」吗？此操作无法撤销。</p>
      {kind !== 'document' && kind !== 'agent' && (
        <p className="caption">如果仍有配置或内容依赖此记录，系统会保留它并提示你先解除关联。</p>
      )}
    </FormPanel>
  )
}
export function useAIFilter(label: string) {
  const [keyword, set] = useState('')
  const [status, choose] = useState('')
  const filter = (count: number) => (
    <ListFilter result={'共 ' + count + ' 条'}>
      <div className="stack">
        <label>
          {label}
          <input
            type="search"
            value={keyword}
            onChange={(e) => set(e.target.value)}
            placeholder="输入关键词"
          />
        </label>
        <label>
          启用状态
          <select value={status} onChange={(e) => choose(e.target.value)}>
            <option value="">全部状态</option>
            <option value="on">已启用</option>
            <option value="off">已停用</option>
          </select>
        </label>
        <button
          type="button"
          onClick={() => {
            set('')
            choose('')
          }}
        >
          重置
        </button>
      </div>
    </ListFilter>
  )
  return {
    filter,
    match: (enabled: boolean, ...strings: string[]) =>
      (!status || enabled === (status === 'on')) &&
      strings.join(' ').toLowerCase().includes(keyword.trim().toLowerCase()),
  }
}
export function AIStatus({ enabled }: { enabled: boolean }) {
  return <span className={enabled ? 'pill green' : 'pill'}>{enabled ? '已启用' : '已停用'}</span>
}
export function References({ items }: { items: KnowledgeMatch[] }) {
  return (
    <div className="stack aiSources">
      {items.map((hit) => (
        <details key={hit.document + '-' + hit.chunk}>
          <summary>
            {hit.name}{' '}
            <small>
              {hit.collection} · 第 {hit.chunk} 段 · {hit.score.toFixed(3)}
            </small>
          </summary>
          <p className="aiPlain">{hit.body}</p>
        </details>
      ))}
    </div>
  )
}
