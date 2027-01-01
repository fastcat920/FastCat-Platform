import { GuideFrame } from './guide-frame'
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
        'align-center',
        'align-right',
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
// Markdown interprets indented blocks as code. Preserve a complete HTML document
// as one raw node and apply the same sanitization as mixed Markdown.
function guideSource(body: string) {
  const text = body.trim()
  const html = /^<(?:!doctype\s+html|html|body|section|article|div|p|h[1-6]|ul|ol|table|blockquote)\b/i
  if (html.test(text) && /<\/[a-z0-9]+>$/i.test(text)) return text
  if (
    /^&lt;(?:div|section|article|p|h[1-6]|ul|ol|table|html)\b/i.test(text) &&
    /&lt;\/[a-z0-9]+&gt;$/i.test(text)
  ) {
    return text
      .replaceAll('&lt;', '<')
      .replaceAll('&gt;', '>')
      .replaceAll('&quot;', '"')
      .replaceAll('&#39;', "'")
  }
  return ''
}
export function GuidePreview({ body }: { body: string }) {
  const html = guideSource(body)
  if (
    /<(?:style|button|dialog|img|iframe|details|fieldset|svg)\b|\s(?:onclick|style)\s*=|!\[[^\]]*\]\(/i.test(
      html || body.replace(/```[\s\S]*?```/g, ''),
    )
  )
    return <GuideFrame body={body} html={html} />
  function documentSource() {
    return (tree: import('hast').Root) => {
      if (html) tree.children = [{ type: 'raw', value: html }]
    }
  }
  return (
    <div className="reading guideReading">
      <Markdown
        rehypePlugins={[documentSource, raw, [sanitize, safe]]}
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
