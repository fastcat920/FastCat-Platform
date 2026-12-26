import type { ReactNode } from 'react'
import { useState } from 'react'
import { Copy, Check } from 'lucide-react'
import { useApp } from './ui'
export function Metrics({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="detailMetrics">
      {items.map(([label, value]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  )
}
export function DetailTabs({
  tabs,
  value,
  select,
}: {
  tabs: string[]
  value: string
  select: (s: string) => void
}) {
  return (
    <div className="detailTabs" role="group" aria-label="详情栏目">
      {tabs.map((t) => (
        <button type="button" key={t} aria-pressed={value === t} onClick={() => select(t)}>
          {t}
        </button>
      ))}
    </div>
  )
}
export function DetailSections({ sections }: { sections: [string, ReactNode][] }) {
  const [tab, set] = useState('')
  const current = sections.find(([name]) => name === tab) ?? sections[0]
  return (
    <>
      <DetailTabs tabs={sections.map(([name]) => name)} value={current[0]} select={set} />
      <div key={current[0]} className="stack">
        {current[1]}
      </div>
    </>
  )
}
export function CopyValue({ value, label }: { value: string; label: string }) {
  const { notify } = useApp()
  const [copied, set] = useState('')
  return (
    <span className="copyValue">
      <code>{value}</code>
      <button
        type="button"
        aria-label={'复制' + label}
        title={'复制' + label}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value)
            set(value)
            notify('已复制' + label)
            setTimeout(() => set(''), 1600)
          } catch {
            notify('请手动复制' + label, true)
          }
        }}
      >
        {copied === value ? <Check /> : <Copy />}
      </button>
    </span>
  )
}
