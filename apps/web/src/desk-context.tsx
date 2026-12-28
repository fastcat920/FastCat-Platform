import { Check, Copy } from 'lucide-react'
import { useEffect, useState } from 'react'
import { bytes, label, money, useQuery, useApp } from './ui'
import { timestamp } from './operators'
import type { ChatMessage, KnowledgeMatch } from './contracts'
import './desk-context.css'

const states = {
  active: '有效',
  no_plan: '未开通',
  expired: '已到期',
  quota_exhausted: '流量已用完',
  suspended: '已停用',
  closed: '已注销',
}
const sources: Record<string, string> = { client: '客户端', guest: '官网访客', member: '会员中心' }
const reasons: Record<string, string> = {
  business_disabled: '未授权业务查询',
  business_error: '业务查询暂不可用',
  requested: '用户要求人工',
  timeout: 'AI 回复超时',
  knowledge_miss: '未找到可用资料',
  unsafe_answer: '回复未通过校验',
  model: '模型调用失败',
  attachment: '消息含附件',
  limit: '达到 AI 回复轮数上限',
  policy: '接待策略变化',
  unavailable: '模型或智能体不可用',
  takeover: '人工接管',
  security: '账号安全问题',
  private: '涉及隐私',
}
export interface ContextData {
  environment?: { kind: 'web' | 'client'; version: string; os: string }
  handoff?: string
  member: boolean
  channel: string
  round: number
  profile?: {
    member_no: number
    email: string
    avatar?: string
    balance?: number
    commission?: number
    state: keyof typeof states
    plan: string
    quota: number
    used: number
    remaining: number
    expires: number
    devices: number
    limit: number
  }
  orders?: {
    number: string
    plan: string
    kind: string
    state: string
    payable: number
    created: number
  }[]
}
type HistoryData = {
  rounds: { round: number; channel: string; started: number; ended: number; count: number }[]
  round: number
  messages: Pick<ChatMessage, 'at' | 'text' | 'source' | 'seq'>[]
  more: boolean
}
const sender: Record<string, string> = { user: '客户', human: '客服', ai: 'AI 助手', system: '系统' }
function History({ base }: { base: string }) {
  const [round, choose] = useState(0)
  const [pages, move] = useState<number[]>([])
  const { data, message } = useQuery<HistoryData>(base + 'history', { round, before: pages.at(-1) || 0 })
  if (message || !data) return message
  if (!data.rounds?.length) return <small>暂无已结束的会话</small>
  return (
    <>
      <select
        aria-label="选择历史会话"
        value={data.round}
        onChange={(e) => {
          choose(Number(e.target.value))
          move([])
        }}
      >
        {data.rounds.map((r) => (
          <option key={r.round} value={r.round}>
            第 {r.round} 次 · {timestamp(r.started)} · {r.count} 条
          </option>
        ))}
      </select>
      <div className="actions">
        {round > 0 && (
          <button
            type="button"
            onClick={() => {
              choose(0)
              move([])
            }}
          >
            最近会话
          </button>
        )}
        {data.more && data.messages.length > 0 && (
          <button onClick={() => move([...pages, data.messages[0].seq])}>更早消息</button>
        )}
        {!!pages.length && <button onClick={() => move(pages.slice(0, -1))}>较新消息</button>}
      </div>
      {data.messages.map((m) => (
        <article key={m.seq}>
          <small>
            {sender[m.source] || '消息'} · {timestamp(m.at)}
          </small>
          <p>{m.text || '图片消息'}</p>
        </article>
      ))}
    </>
  )
}

type DraftProps = { draft: string; onDraft: (text: string) => void }
function ReferenceResults({ question, draft, onDraft }: DraftProps & { question: string }) {
  const { data, message } = useQuery<KnowledgeMatch[]>('/v1/admin/support/ai/retrieve', {
    question,
    limit: 6,
    mode: 'bm25',
  })
  const { notify } = useApp()
  if (message || !data) return message
  return (
    <>
      {!data.length && <small>没有匹配的资料，试试其他关键词。</small>}
      {data.map((r) => {
        const next = draft ? draft + '\n' + r.body : r.body
        return (
          <article key={r.document + '-' + r.chunk}>
            <strong>{r.name}</strong>
            <p>{r.body}</p>
            <button
              onClick={() => {
                if (new TextEncoder().encode(next).length > 6000) {
                  notify('草稿过长，请先删减内容。', true)
                  return
                }
                onDraft(next)
                notify('已加入草稿，请核对后发送')
              }}
            >
              {draft ? '追加到草稿' : '填入草稿'}
            </button>
          </article>
        )
      })}
    </>
  )
}
function References(props: DraftProps) {
  const [q, edit] = useState(''),
    [query, search] = useState('')
  return (
    <>
      <form
        className="deskReference"
        onSubmit={(e) => {
          e.preventDefault()
          e.stopPropagation()
          search(q.trim())
        }}
      >
        <input
          type="search"
          aria-label="检索知识库"
          placeholder="输入问题关键词"
          maxLength={100}
          value={q}
          onChange={(e) => edit(e.target.value)}
        />
        <button type="submit" disabled={!q.trim()}>
          检索
        </button>
      </form>
      <small>仅供坐席参考。发送前请移除内部说明和隐私信息。</small>
      {query && <ReferenceResults {...props} question={query} />}
    </>
  )
}
function TransferSummary({ base }: { base: string }) {
  const { data, message } = useQuery<{ text: string }>(base + 'summary', {})
  if (message || !data?.text) return message || null
  return (
    <details open>
      <summary>接待摘要 · 最近消息</summary>
      <p style={{ whiteSpace: 'pre-wrap' }}>{data.text}</p>
    </details>
  )
}
function EmailCopy({ email }: { email: string }) {
  const [status, setStatus] = useState('')
  useEffect(() => {
    if (!status) return
    const timer = window.setTimeout(() => setStatus(''), 2500)
    return () => window.clearTimeout(timer)
  }, [status])
  async function copy() {
    try {
      await navigator.clipboard.writeText(email)
      setStatus('已复制')
    } catch {
      setStatus('复制失败，请手动复制')
    }
  }
  return (
    <>
      <button type="button" className="deskCopyEmail" onClick={copy} title={status || '复制邮箱'} aria-label="复制邮箱">
        {status === '已复制' ? <Check size={16} /> : <Copy size={16} />}
      </button>
      <small role="status">{status}</small>
    </>
  )
}

function Profile({ data }: { data: ContextData }) {
  const p = data.profile
  return (
    <>
      <div>
        <strong>{sources[data.channel] || '客户'}</strong> · 第 {data.round} 次咨询
      </div>
      {data.handoff && <small>转人工原因 · {reasons[data.handoff] || '需要人工核实'}</small>}
      {!data.member ? (
        <small>访客尚未登录，无法核验会员身份。</small>
      ) : !p ? (
        <small>当前坐席无会员资料权限</small>
      ) : (
        <>
          <div className="deskIdentity">
            {p.avatar && <img className="deskPortrait" src={'data:image/jpeg;base64,' + p.avatar} alt="" />}
            <div className="deskEmail">
              <strong>{p.email}</strong>
              {p.email && <EmailCopy key={p.email} email={p.email} />}
              <br />
              <small>会员 ID {p.member_no}</small>
            </div>
          </div>
          <dl>
            <dt>佣金余额</dt>
            <dd>{p.commission == null ? '—' : money(p.commission)}</dd>
            <dt>钱包余额</dt>
            <dd>{p.balance == null ? '—' : money(p.balance)}</dd>
            <dt>套餐</dt>
            <dd>{p.state === 'no_plan' ? '未开通' : p.plan + ' · ' + states[p.state]}</dd>
            {p.state !== 'no_plan' && (
              <>
                <dt>可用流量</dt>
                <dd>
                  {bytes(p.remaining)} / {bytes(p.quota)}
                </dd>
                {p.quota > 0 && (
                  <>
                    <dt>剩余比例</dt>
                    <dd>
                      <meter min={0} max={p.quota} value={p.remaining} />
                    </dd>
                  </>
                )}
                <dt>到期时间</dt>
                <dd>{p.expires > 0 ? timestamp(p.expires) : '—'}</dd>
                <dt>设备</dt>
                <dd>
                  {p.devices} / {p.limit || '不限'}
                </dd>
              </>
            )}
          </dl>
        </>
      )}
      {data.environment && (
        <dl>
          <dt>{data.environment.kind === 'web' ? '浏览器版本' : '客户端版本'}</dt>
          <dd>{data.environment.version || '未上报'}</dd>
          <dt>操作系统</dt>
          <dd>{data.environment.os || '未上报'}</dd>
        </dl>
      )}
      {data.orders && (
        <div>
          <strong>最近订单</strong>
          {!data.orders.length && <p>暂无订单</p>}
          {data.orders.map((o) => (
            <article key={o.number + '-' + o.created}>
              <div>
                {o.plan} · {label(o.state)}
              </div>
              <small>
                尾号 {o.number} · 应付 {money(o.payable)}
              </small>
              <br />
              <small>{timestamp(o.created)}</small>
            </article>
          ))}
        </div>
      )}
    </>
  )
}
export function DeskContext({
  thread,
  draft,
  onDraft,
  canViewHistory,
  readOnly = false,
  knowledge,
  opened,
}: DraftProps & {
  knowledge?: boolean
  opened?: () => void
  readOnly?: boolean
  thread: string
  canViewHistory: boolean
}) {
  const base = '/v1/admin/support/' + thread + '/'
  const { data, message } = useQuery<ContextData>(base + 'context', {})
  const [tab, select] = useState('客户')
  useEffect(() => {
    if (knowledge && !readOnly) {
      select('知识')
      opened?.()
    }
  }, [knowledge, readOnly, opened])
  const tabs = readOnly ? ['客户', '历史'] : canViewHistory ? ['客户', '历史', '知识'] : ['客户', '知识']
  const current = tabs.includes(tab) ? tab : '客户'
  return (
    <section className="deskFacts" aria-label="会话资料">
      <div className="deskFactTabs" role="group" aria-label="资料分类">
        {tabs.map((name) => (
          <button type="button" aria-pressed={current === name} key={name} onClick={() => select(name)}>
            {name}
          </button>
        ))}
      </div>
      {current === '历史' ? (
        <History base={base} />
      ) : current === '知识' ? (
        <References draft={draft} onDraft={onDraft} />
      ) : (
        message ||
        (data && (
          <>
            <Profile data={data} />
            {!readOnly && data.handoff && <TransferSummary base={base} />}
          </>
        ))
      )}
    </section>
  )
}
