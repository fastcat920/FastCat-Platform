import Markdown from 'react-markdown'
import raw from 'rehype-raw'
import sanitize, { type Options } from 'rehype-sanitize'
import { ExternalLink } from 'lucide-react'
import { colors } from './rich-colors'
import './guide-preview.css'

const safe: Options = {
  tagNames: [
    'div',
    'section',
    'p',
    'span',
    'strong',
    'b',
    'i',
    'em',
    'u',
    's',
    'del',
    'br',
    'hr',
    'a',
    'h1',
    'h2',
    'h3',
    'h4',
    'h5',
    'h6',
    'ol',
    'ul',
    'li',
    'blockquote',
    'code',
    'pre',
    'table',
    'thead',
    'tbody',
    'tr',
    'th',
    'td',
  ],
  strip: ['script', 'style', 'iframe', 'object', 'svg', 'template'],
  attributes: {
    '*': [
      [
        'className',
        'step-header',
        'step-number',
        'step-title',
        'step-content',
        'step-description',
        'official-link',
        'official-btn',
        ...Object.keys(colors).map((k) => 'ink-' + k),
      ],
    ],
    a: ['href'],
  },
  protocols: { href: ['https', 'http'] },
}
export function GuidePreview({ body }: { body: string }) {
  return (
    <div className="reading guideReading">
      <Markdown
        rehypePlugins={[raw, [sanitize, safe]]}
        components={{
          a: ({ href, children, className }) =>
            href && /^https?:\/\//i.test(href) ? (
              <a href={href} className={className} target="_blank" rel="noopener noreferrer">
                {className === 'official-btn' && <ExternalLink size={14} />}
                {children}
              </a>
            ) : (
              <>{children}</>
            ),
        }}
      >
        {body}
      </Markdown>
    </div>
  )
}

export function groupGuides<T extends import('./contracts').Article>(items: T[] = []) {
  const groups = new Map<string, typeof items>()
  for (const item of items) {
    if (item.kind !== 'guide') continue
    const name = item.category || '未分类'
    if (!groups.has(name)) groups.set(name, [])
    groups.get(name)!.push(item)
  }
  return Array.from(groups)
}
