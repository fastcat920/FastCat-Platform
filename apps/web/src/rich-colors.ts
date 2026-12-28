import type { Root, Element, RootContent } from 'hast'
import './rich-colors.css'

export const colors = {
  red: '红色',
  orange: '橙色',
  gold: '金色',
  green: '绿色',
  teal: '青绿',
  cyan: '青色',
  blue: '蓝色',
  indigo: '靛蓝',
  purple: '紫色',
  pink: '粉色',
  brown: '棕色',
  gray: '灰色',
}
export const colorTag = /^<span class="ink-([a-z]+)">/
export function colorName(tag: string) {
  const name = colorTag.exec(tag)?.[1]
  return name && Object.hasOwn(colors, name) ? name : undefined
}
// Only accept the editor's predefined colors and paragraph alignments. Leave all other HTML to skipHtml.
export function richColors() {
  return (root: Root) => {
    function visit(parent: Root | Element) {
      const result: RootContent[] = []
      let active: Element | undefined
      for (const node of parent.children) {
        if (node.type === 'element') visit(node)
        if (node.type === 'raw') {
          const align = /^<span class="align-(center|right|left)">$/.exec(node.value)?.[1]
          if (
            align &&
            !result.length &&
            parent.type === 'element' &&
            /^(p|li|h[1-6])$/.test(parent.tagName)
          ) {
            parent.properties['data-align'] = align
            continue
          }
          const name = colorName(node.value)
          if (name && !active && node.value === colorTag.exec(node.value)?.[0]) {
            active = {
              type: 'element',
              tagName: 'span',
              properties: { className: ['ink-' + name] },
              children: [],
            }
            result.push(active)
            continue
          }
          if (active && node.value === '</span>') {
            active = undefined
            continue
          }
        }
        if (active && node.type !== 'doctype') active.children.push(node)
        else result.push(node)
      }
      parent.children = result
    }
    visit(root)
  }
}
