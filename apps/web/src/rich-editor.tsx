import { GuidePreview } from './guide-preview'
import { Schema, type NodeSpec } from 'prosemirror-model'
import { colors, colorName, colorTag } from './rich-colors'
import { useLayoutEffect, useRef, useState } from 'react'
import { EditorView } from 'prosemirror-view'
import { EditorState, type Command } from 'prosemirror-state'
import { baseKeymap, toggleMark, chainCommands, lift } from 'prosemirror-commands'
import { wrapInList, splitListItem, liftListItem } from 'prosemirror-schema-list'
import { keymap } from 'prosemirror-keymap'
import { history, undo, redo } from 'prosemirror-history'
import {
  schema as base,
  MarkdownParser,
  MarkdownSerializer,
  defaultMarkdownParser as standard,
  defaultMarkdownSerializer as serializer,
} from 'prosemirror-markdown'
import {
  AlignLeft,
  AlignCenter,
  AlignRight,
  Bold,
  CodeXml,
  Maximize,
  Minimize,
  TextCursorInput,
  Italic,
  Type,
  ChevronDown,
  List,
  ListOrdered,
  Link2,
  Unlink,
  Undo2,
  Redo2,
} from 'lucide-react'
import 'prosemirror-view/style/prosemirror.css'
import './rich-editor.css'

// Store alignment on the paragraph, independently of the inline marks.
function alignedNode(type: 'heading' | 'paragraph'): NodeSpec {
  const spec = base.nodes[type].spec
  return {
    ...spec,
    attrs: { ...spec.attrs, align: { default: 'left' } },
    toDOM(node) {
      const tag = type === 'heading' ? 'h' + node.attrs.level : 'p'
      return [tag, { 'data-align': node.attrs.align }, 0]
    },
  }
}
const schema = new Schema({
  nodes: base.spec.nodes
    .update('heading', alignedNode('heading'))
    .update('paragraph', alignedNode('paragraph')),
  marks: base.spec.marks.addToEnd('ink', {
    attrs: { name: {} },
    toDOM: (mark) => ['span', { class: 'ink-' + mark.attrs.name }, 0],
  }),
})
// A zero-width marker lets older readers keep rendering the Markdown normally.
const writer = new MarkdownSerializer(
  {
    ...serializer.nodes,
    heading(state, node) {
      state.write('#'.repeat(node.attrs.level) + ' ')
      if (node.attrs.align !== 'left') state.write(`<span class="align-${node.attrs.align}"></span>`)
      state.renderInline(node, false)
      state.closeBlock(node)
    },
    paragraph(state, node) {
      if (node.attrs.align !== 'left') state.write(`<span class="align-${node.attrs.align}"></span>`)
      state.renderInline(node)
      state.closeBlock(node)
    },
  },
  {
    ...serializer.marks,
    ink: {
      open: (_, mark) => '<span class="ink-' + mark.attrs.name + '">',
      close: '</span>',
    },
  },
)
const parser = new MarkdownParser(schema, standard.tokenizer, {
  ...standard.tokens,
  paragraph: { block: 'paragraph', getAttrs: (t) => ({ align: t.meta?.align ?? 'left' }) },
  heading: {
    block: 'heading',
    getAttrs: (t) => ({ level: Number(t.tag.slice(1)), align: t.meta?.align ?? 'left' }),
  },
  ink: { mark: 'ink', getAttrs: (t) => ({ name: t.content }) },
})
parser.tokenizer.core.ruler.before(
  'inline',
  'paragraph_alignment',
  ({ tokens }: { tokens: Array<{ type: string; content: string; meta?: { align?: string } }> }) => {
    for (let i = 1; i < tokens.length; i++) {
      const block = tokens[i - 1],
        body = tokens[i]
      if (body.type !== 'inline' || !['heading_open', 'paragraph_open'].includes(block.type)) continue
      const marker = /^<span class="align-(center|right|left)"><\/span>/.exec(body.content)
      if (marker) {
        block.meta = { ...block.meta, align: marker[1] }
        body.content = body.content.slice(marker[0].length)
      }
    }
  },
)
type InlineState = {
  src: string
  pos: number
  posMax: number
  push: (type: string, tag: string, n: number) => { content: string }
}
parser.tokenizer.inline.ruler.before('autolink', 'ink', (s: InlineState, silent: boolean) => {
  if (s.src[s.pos] !== '<') return false
  const rest = s.src.slice(s.pos, s.posMax)
  const open = colorTag.exec(rest)?.[0]
  const name = open && colorName(open)
  if (name && open && rest.includes('</span>')) {
    if (!silent) s.push('ink_open', 'span', 1).content = name
    s.pos += open.length
    return true
  }
  if (rest.startsWith('</span>')) {
    if (!silent) s.push('ink_close', 'span', -1)
    s.pos += 7
    return true
  }
  return false
})
// Keep the wire format textual. Never load remote images in an admin editing session.
parser.tokenizer.disable('image')
parser.tokenizer.core.ruler.push(
  'preserve_lines',
  ({ tokens }: { tokens: Array<{ children?: { type: string }[] | null }> }) => {
    for (const token of tokens)
      for (const child of token.children || []) if (child.type === 'softbreak') child.type = 'hardbreak'
  },
)
const { nodes, marks } = schema
const bold = toggleMark(marks.strong),
  italic = toggleMark(marks.em)
function state(body: string) {
  return EditorState.create({
    doc: parser.parse(body),
    plugins: [
      history(),
      keymap({
        'Mod-b': bold,
        'Mod-i': italic,
        'Mod-z': undo,
        'Mod-y': redo,
        'Mod-Shift-z': redo,
        Enter: chainCommands(splitListItem(nodes.list_item), liftListItem(nodes.list_item)),
        'Shift-Enter': (state, dispatch) => {
          dispatch?.(state.tr.replaceSelectionWith(nodes.hard_break.create()))
          return true
        },
      }),
      keymap(baseKeymap),
    ],
  })
}
export function RichEditor({
  guide = false,
  alignment = false,
  preview: BodyPreview,
  name = 'body',
  label = '正文',
  value,
  change,
  limit,
  initial = '',
}: {
  guide?: boolean
  alignment?: boolean
  preview?: React.ComponentType<{ body: string }>
  name?: string
  label?: string
  value?: string
  change?: (body: string) => void
  limit?: number
  initial?: string
}) {
  const host = useRef<HTMLDivElement>(null),
    view = useRef<EditorView | null>(null)
  const [local, set] = useState(initial),
    text = value ?? local
  const current = useRef(text),
    callback = useRef(change)
  callback.current = change
  const split = guide || !!BodyPreview
  const PreviewBody = BodyPreview ?? GuidePreview
  const [source, mode] = useState(guide)
  const [expanded, expand] = useState(false)
  const area = useRef<HTMLTextAreaElement>(null)
  const result = useRef<HTMLDivElement>(null)
  const rawHTML =
    /<\/?(?:div|section|p|a|ul|ol|li|table|h[1-6]|strong|em|b|i|u|blockquote|br|hr|pre|code)\b/i.test(
      text,
    )
  function scrollPreview(el: HTMLElement) {
    const right = result.current
    if (right)
      right.scrollTop =
        ((right.scrollHeight - right.clientHeight) * el.scrollTop) /
        Math.max(1, el.scrollHeight - el.clientHeight)
  }
  function format(transform: (v: string) => string, lines = false) {
    const el = area.current!
    let a = el.selectionStart,
      b = el.selectionEnd
    if (lines) {
      a = text.lastIndexOf('\n', a - 1) + 1
      const end = text.indexOf('\n', b)
      b = end < 0 ? text.length : end
    }
    const selection = text.slice(a, b),
      next = transform(selection)
    el.focus()
    el.setSelectionRange(a, b)
    if (!document.execCommand('insertText', false, next)) {
      change?.(text.slice(0, a) + next + text.slice(b))
    }
    const pos = a + Math.max(0, next.indexOf(selection))
    el.setSelectionRange(pos, pos + selection.length)
    show(null)
  }
  function sourceTool(title: string) {
    if (title === '撤销' || title === '重做') {
      area.current?.focus()
      document.execCommand(title === '撤销' ? 'undo' : 'redo')
      return
    }
    if (title === '取消链接') {
      format((v) => v.replace(/\[([^\]]+)\]\([^)]+\)/g, '$1'))
      return
    }
    if (title === '无序列表' || title === '有序列表') {
      format(
        (v) =>
          v
            .split('\n')
            .map((x, i) => (title === '无序列表' ? '- ' : String(i + 1) + '. ') + x)
            .join('\n'),
        true,
      )
      return
    }
    const mark = title === '加粗' ? '**' : '*'
    format((v) => mark + (v || '文字') + mark)
  }
  const [menu, show] = useState<'size' | 'color' | null>(null)
  const toolbar = useRef<HTMLDivElement>(null)
  const [align, setAlign] = useState('left')
  function alignSelection(direction: string): Command {
    return (state, dispatch) => {
      const { from, to } = state.selection
      const tr = state.tr
      state.doc.nodesBetween(from, to, (node, pos) => {
        if (node.type === nodes.paragraph || node.type === nodes.heading) {
          if (node.attrs.align !== direction)
            tr.setNodeMarkup(pos, undefined, { ...node.attrs, align: direction })
          return false
        }
      })
      if (tr.docChanged) dispatch?.(tr.setStoredMarks(state.storedMarks).scrollIntoView())
      return tr.docChanged
    }
  }
  function changeLevel(level: number): Command {
    return (state, dispatch) => {
      const { from, to } = state.selection
      const tr = state.tr.setBlockType(from, to, level ? nodes.heading : nodes.paragraph, (node) => ({
        level,
        align: node.attrs.align ?? 'left',
      }))
      if (tr.docChanged) dispatch?.(tr.scrollIntoView())
      return tr.docChanged
    }
  }
  const [level, setLevel] = useState(0)
  const [ink, setInk] = useState('')
  function sync(s: EditorState) {
    const pos = s.selection.$from
    setAlign(pos.parent.attrs.align ?? 'left')
    setLevel(pos.parent.type === nodes.heading ? pos.parent.attrs.level : 0)
    setInk(marks.ink.isInSet(s.storedMarks || pos.marks())?.attrs.name || '')
  }
  useLayoutEffect(() => {
    if (!menu) return
    const picker = toolbar.current!
    function position() {
      const rect = picker.getBoundingClientRect()
      picker.classList.toggle('openAbove', rect.top > (window.innerHeight - rect.height) / 2)
    }
    position()
    window.addEventListener('resize', position)
    document.addEventListener('scroll', position, true)
    function close(e: Event) {
      if (!toolbar.current?.contains(e.target as Node)) show(null)
    }
    function escape(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        show(null)
        view.current?.focus()
      }
    }
    document.addEventListener('pointerdown', close, true)
    document.addEventListener('keydown', escape, true)
    return () => {
      window.removeEventListener('resize', position)
      document.removeEventListener('scroll', position, true)
      document.removeEventListener('pointerdown', close, true)
      document.removeEventListener('keydown', escape, true)
    }
  }, [menu])
  useLayoutEffect(() => {
    if (!expanded) return
    function escape(e: KeyboardEvent) {
      if (e.key === 'Escape' && !menu) {
        e.preventDefault()
        e.stopPropagation()
        expand(false)
      }
    }
    document.addEventListener('keydown', escape, true)
    return () => document.removeEventListener('keydown', escape, true)
  }, [expanded, menu])
  function paint(name: string) {
    if (source) {
      format((v) => {
        const plain = v.replace(/<span class="ink-[a-z]+">([\s\S]*?)<\/span>/g, '$1')
        return name ? '<span class="ink-' + name + '">' + (plain || '文字') + '</span>' : plain
      })
      return
    }
    apply((s, d) => {
      const { from, to, empty } = s.selection
      const tr = s.tr
      if (empty) {
        if (name) tr.addStoredMark(marks.ink.create({ name }))
        else tr.removeStoredMark(marks.ink)
      } else {
        tr.removeMark(from, to, marks.ink)
        if (name) tr.addMark(from, to, marks.ink.create({ name }))
      }
      d?.(tr)
      return true
    })
  }
  const [link, edit] = useState<string | null>(null)
  useLayoutEffect(() => {
    if (source) return
    const v = new EditorView(host.current!, {
      state: state(current.current),
      attributes: { role: 'textbox', 'aria-label': label, 'aria-multiline': 'true' },
      handleDOMEvents: {
        paste(editor, event) {
          event.preventDefault()
          const plain = event.clipboardData?.getData('text/plain')
          if (plain) editor.pasteText(plain)
          return true
        },
        drop: (_, e) => {
          e.preventDefault()
          return true
        },
      },
      dispatchTransaction(this: EditorView, tr) {
        const next = this.state.apply(tr)
        this.updateState(next)
        sync(next)
        if (tr.docChanged) {
          const body = writer.serialize(next.doc)
          current.current = body
          if (callback.current) callback.current(body)
          else set(body)
        }
      },
    })
    view.current = v
    sync(v.state)
    return () => {
      v.destroy()
      view.current = null
    }
  }, [label, source])
  useLayoutEffect(() => {
    if (value !== undefined && value !== current.current) {
      current.current = value
      if (source) return
      const next = state(value)
      view.current?.updateState(next)
      sync(next)
    }
  }, [value, source])
  function apply(command: Command) {
    const v = view.current!
    show(null)
    command(v.state, v.dispatch, v)
    v.focus()
  }
  const tools: [string, typeof Bold, Command][] = [
    ['加粗', Bold, bold],
    ['斜体', Italic, italic],
    ['无序列表', List, chainCommands(wrapInList(nodes.bullet_list), lift)],
    ['有序列表', ListOrdered, chainCommands(wrapInList(nodes.ordered_list), lift)],
    [
      '取消链接',
      Unlink,
      (s, d) => {
        d?.(s.tr.removeMark(s.selection.from, s.selection.to, marks.link))
        return true
      },
    ],
    ['撤销', Undo2, undo],
    ['重做', Redo2, redo],
  ]
  function insert() {
    const v = view.current!,
      href = link?.trim()
    if (!href || !/^https?:\/\/\S+$/i.test(href) || !URL.canParse(href)) return
    if (source) {
      format((t) => '[' + (t || href) + '](' + href + ')')
      edit(null)
      return
    }
    const { from, to, empty } = v.state.selection
    const tr = v.state.tr
    if (empty) tr.insertText(href, from)
    v.dispatch(tr.addMark(from, empty ? from + href.length : to, marks.link.create({ href })))
    edit(null)
    v.focus()
  }
  const error =
    limit && text.length > limit
      ? '内容超出长度限制'
      : !guide &&
          new TextEncoder().encode(text).length > (name === 'body' || name === 'body_en' ? 4800 : 4096)
        ? '内容过长，请精简后保存'
        : name === 'body' && !text.trim()
          ? '请填写正文'
          : ''
  return (
    <div className={'richField' + (split ? ' guideEditor' : '') + (expanded ? ' guideExpanded' : '')}>
      <span>{label}</span>
      <div className="richBox">
        <div
          className="richTools"
          role="group"
          aria-label="格式工具栏"
          onMouseDown={(e) => e.preventDefault()}
        >
          <div className="formatPicker" ref={toolbar}>
            <button
              type="button"
              className="sizePicker"
              aria-label="标题大小"
              title="标题大小"
              aria-expanded={menu === 'size'}
              onClick={() => show(menu === 'size' ? null : 'size')}
            >
              {level ? 'H' + level : <Type size={16} />}
              <ChevronDown size={12} />
            </button>
            <button
              type="button"
              title="字体颜色"
              aria-label="字体颜色"
              aria-expanded={menu === 'color'}
              onClick={() => show(menu === 'color' ? null : 'color')}
            >
              <span className={'inkSample ink-' + ink}>A</span>
            </button>
            {menu === 'size' && (
              <div className="formatMenu">
                {[0, 1, 2, 3, 4, 5, 6].map((n) => (
                  <button
                    type="button"
                    key={n}
                    aria-pressed={level === n}
                    onClick={() =>
                      source
                        ? format((v) => (n ? '#'.repeat(n) + ' ' : '') + v.replace(/^#{1,6} /, ''), true)
                        : apply(changeLevel(n))
                    }
                  >
                    <span data-level={n}>{n ? 'H' + n : '正文'}</span>
                  </button>
                ))}
              </div>
            )}
            {menu === 'color' && (
              <div className="formatMenu palette">
                {Object.entries(colors).map(([name, title]) => (
                  <button
                    key={name}
                    type="button"
                    title={title}
                    aria-label={title}
                    aria-pressed={ink === name}
                    onClick={() => paint(name)}
                  >
                    <span className={'ink-' + name} />
                  </button>
                ))}
                <button type="button" onClick={() => paint('')}>
                  恢复默认
                </button>
              </div>
            )}
          </div>
          {alignment &&
            !source &&
            (
              [
                ['left', '左对齐', AlignLeft],
                ['center', '居中对齐', AlignCenter],
                ['right', '右对齐', AlignRight],
              ] as const
            ).map(([value, title, Icon]) => (
              <button
                key={value}
                type="button"
                aria-label={title}
                title={title}
                aria-pressed={align === value}
                onClick={() => apply(alignSelection(value))}
              >
                <Icon size={16} />
              </button>
            ))}
          {tools.map(([title, Icon, command]) => (
            <button
              key={title}
              title={title}
              aria-label={title}
              type="button"
              onClick={() => (source ? sourceTool(title) : apply(command))}
            >
              <Icon size={16} />
            </button>
          ))}
          <button
            type="button"
            title="插入链接"
            aria-label="插入链接"
            onClick={() => edit(link === null ? '' : null)}
          >
            <Link2 size={16} />
          </button>
          {split && (
            <>
              <button
                type="button"
                title={rawHTML ? 'HTML 文档请使用源码模式' : source ? '富文本编辑' : '源码编辑'}
                aria-label={source ? '富文本编辑' : '源码编辑'}
                disabled={source && rawHTML && guide}
                onClick={() => {
                  mode(!source)
                  show(null)
                  edit(null)
                }}
              >
                {source ? <TextCursorInput size={16} /> : <CodeXml size={16} />}
              </button>
              <button
                type="button"
                className="expandGuide"
                aria-label={expanded ? '退出全屏' : '全屏编辑'}
                title={expanded ? '退出全屏' : '全屏编辑'}
                onClick={() => expand(!expanded)}
              >
                {expanded ? <Minimize size={16} /> : <Maximize size={16} />}
              </button>
            </>
          )}
        </div>
        {link !== null && (
          <div className="actions">
            <input
              aria-label="链接地址"
              autoFocus
              placeholder="https://"
              value={link}
              onChange={(e) => edit(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  insert()
                }
              }}
            />
            <button
              type="button"
              disabled={!/^https?:\/\/\S+$/i.test(link.trim()) || !URL.canParse(link.trim())}
              onClick={insert}
            >
              插入
            </button>
            <button type="button" onClick={() => edit(null)}>
              取消
            </button>
          </div>
        )}
        <div className={split ? 'guidePanes' : undefined}>
          {source ? (
            <textarea
              className="guideSource"
              ref={area}
              aria-label={label}
              spellCheck={false}
              placeholder="输入 Markdown 或 HTML"
              value={text}
              onChange={(e) => change?.(e.target.value)}
              onScroll={(e) => scrollPreview(e.currentTarget)}
            />
          ) : (
            <div ref={host} onScrollCapture={(e) => scrollPreview(e.target as HTMLElement)} />
          )}
          {split && (
            <div className="guideResult" ref={result} role="region" aria-label="实时预览">
              {text ? <PreviewBody body={text} /> : <small>实时预览</small>}
            </div>
          )}
        </div>
        <textarea
          name={name}
          className="richValue"
          tabIndex={-1}
          aria-hidden="true"
          value={text}
          onChange={() => {}}
          ref={(el) => {
            el?.setCustomValidity(error)
          }}
          onInvalid={() => (source ? area.current?.focus() : view.current?.focus())}
        />
      </div>
      {error && text && <small role="alert">{error}</small>}
    </div>
  )
}
