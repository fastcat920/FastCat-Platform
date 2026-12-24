import { useState } from 'react'
import { field } from './ui'
import type { EgressPolicy, EgressRule } from './contracts'
import './management.css'

type PolicyDraft = Pick<EgressPolicy, 'default' | 'rules'> & { dns: string }

export function Rules({
  labels,
  busy,
  policy,
  change,
  onEditing,
}: {
  labels: Record<string, string>
  busy: boolean
  onEditing?: (active: boolean) => void
  policy: PolicyDraft
  change: (draft: PolicyDraft) => void
}) {
  const [problem, show] = useState('')
  const [editing, edit] = useState<number>()
  const rules = [...policy.rules].sort((a, b) => a.priority - b.priority)
  const update = (list: EgressRule[]) => {
    change({ ...policy, rules: list })
    show('')
  }
  const move = (index: number, offset: number) => {
    const next = rules.map((x) => ({ ...x }))
    const other = index + offset
    if (!next[other]) return
    next[index].priority = rules[other].priority
    next[other].priority = rules[index].priority
    update(next.sort((a, b) => a.priority - b.priority))
  }
  const outlets = Object.keys(labels)
  const actions = (
    <>
      <option value="deny">拒绝</option>
      <option value="direct">落地直出</option>
      {outlets.map((id) => (
        <option key={id} value={id}>
          {labels[id] || id}
        </option>
      ))}
    </>
  )
  return (
    <details className="memberLog" open>
      <summary>分流规则（{rules.length}）</summary>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          const form = e.currentTarget
          const f = new FormData(form)
          const priority = Number(field(f, 'priority'))
          if (rules.some((r) => r.priority === priority && r.priority !== editing)) {
            show('优先级已存在，请换一个数字。')
            return
          }
          const r: EgressRule = { priority, action: field(f, 'action') }
          const domain = field(f, 'domain'),
            prefix = field(f, 'prefix'),
            network = field(f, 'network'),
            from = Number(field(f, 'from')),
            to = Number(field(f, 'to'))
          if (!domain && !prefix && !network && !from) {
            show('至少指定一项匹配条件。')
            return
          }
          if (to && (!from || to < from)) {
            show('请检查端口范围。')
            return
          }
          const domains = domain
            .split(/[,，\s]+/)
            .filter(Boolean)
            .map((x) => x.replace(/^domain:/i, ''))
          if (domains.some((x) => !x || x.includes(':'))) {
            show('请填写域名或 domain: 规则。geosite、full 和正则规则需先转换，不能直接套用。')
            return
          }
          if (domains.length > 1 && editing !== undefined) {
            show('修改单条规则时只能填写一个域名。')
            return
          }
          if (
            domains.length > 1 &&
            rules.some((x) => x.priority >= priority && x.priority < priority + domains.length)
          ) {
            show('连续优先级已占用，请调整起始值。')
            return
          }
          if (domains.length) r.domain = domains[0]
          if (prefix) r.prefix = prefix
          if (network) r.network = network
          if (from) r.from = from
          if (to) r.to = to
          edit(undefined)
          onEditing?.(false)
          update(
            [
              ...rules.filter((other) => other.priority !== editing),
              ...(domains.length > 1
                ? domains.map((domain, i) => ({ ...r, priority: priority + i, domain }))
                : [r]),
            ].sort((a, b) => a.priority - b.priority),
          )
          form.reset()
        }}
      >
        <div className="policyFields">
          <label>
            未命中时
            <select
              value={policy.default}
              disabled={busy}
              onChange={(e) => change({ ...policy, default: e.target.value })}
            >
              {actions}
            </select>
          </label>
          <label>
            DNS 与端口
            <input
              value={policy.dns}
              disabled={busy}
              placeholder="留空使用系统解析"
              onChange={(e) => change({ ...policy, dns: e.target.value })}
            />
          </label>
        </div>
        <p className="caption">数字小的优先。多项条件需同时符合。保存策略后，需在节点管理中应用。</p>
        {rules.map((r, i) => (
          <div className="ruleRow" key={i}>
            <span>
              {[
                r.priority,
                r.domain,
                r.prefix,
                r.network,
                r.from && r.from + (r.to ? '–' + r.to : ''),
                r.action === 'direct'
                  ? '落地直出'
                  : r.action === 'deny'
                    ? '拒绝'
                    : labels[r.action] || r.action,
              ]
                .filter(Boolean)
                .join(' · ')}
            </span>
            <div className="poolTokens">
              <button
                type="button"
                disabled={busy || editing !== undefined || i === 0}
                onClick={() => move(i, -1)}
              >
                上移
              </button>
              <button
                type="button"
                disabled={busy || editing !== undefined || i === rules.length - 1}
                onClick={() => move(i, 1)}
              >
                下移
              </button>
              <button
                type="button"
                disabled={busy || editing !== undefined}
                onClick={(e) => {
                  const f = e.currentTarget.form!
                  for (const k of [
                    'priority',
                    'network',
                    'action',
                    'domain',
                    'prefix',
                    'from',
                    'to',
                  ] as const) {
                    const field = f.elements.namedItem(k) as HTMLInputElement | HTMLSelectElement
                    field.value = String(r[k] ?? '')
                  }
                  edit(r.priority)
                  onEditing?.(true)
                  ;(f.elements.namedItem('priority') as HTMLInputElement).focus()
                }}
              >
                修改
              </button>
              <button
                type="button"
                disabled={busy || editing !== undefined}
                onClick={() => update(rules.filter((_, n) => n !== i))}
              >
                移除
              </button>
            </div>
          </div>
        ))}
        <div className="policyFields">
          <label>
            优先级
            <input name="priority" min="1" type="number" required />
          </label>
          <label>
            协议
            <select name="network">
              <option value="">全部</option>
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
            </select>
          </label>
          <label>
            出站方式
            <select name="action">{actions}</select>
          </label>
          <label>
            目标域名
            <textarea name="domain" rows={3} placeholder="每行一个域名，优先级依次递增" />
          </label>
          <label>
            目标网段
            <input name="prefix" placeholder="192.0.2.0/24" />
          </label>
          <label>
            起始端口
            <input name="from" type="number" min="1" max="65535" />
          </label>
          <label>
            结束端口
            <input name="to" type="number" min="1" max="65535" placeholder="可留空" />
          </label>
        </div>
        {problem && <p role="alert">{problem}</p>}
        <button disabled={busy}>{editing === undefined ? '加入分流草稿' : '更新草稿规则'}</button>
        {editing !== undefined && (
          <button
            type="button"
            onClick={(e) => {
              e.currentTarget.form?.reset()
              edit(undefined)
              onEditing?.(false)
              show('')
            }}
          >
            取消修改
          </button>
        )}
      </form>
    </details>
  )
}
