import { webText } from './web-language'
import { useState } from 'react'
import type { Features } from './api'

const choices = {
  system: webText('跟随系统', 'System default'),
  light: webText('浅色', 'Light'),
  dark: webText('深色', 'Dark'),
}
type Theme = keyof typeof choices
const storageKey = 'fastcat.member.appearance'

function theme(): Theme {
  try {
    const value = localStorage.getItem(storageKey)
    if (value === 'dark' || value === 'light') return value
  } catch {
    /* private browsing */
  }
  return 'system'
}

export function applyAppearance(value: Theme = theme()) {
  document.documentElement.dataset.memberTheme = value
}

export function ThemePicker() {
  const [value, set] = useState(theme)
  return (
    <div className="themePicker" role="group" aria-label={webText('主题', 'Theme')}>
      {(Object.keys(choices) as Theme[]).map((item) => (
        <button
          type="button"
          key={item}
          aria-pressed={value === item}
          onClick={() => {
            set(item)
            applyAppearance(item)
            try {
              localStorage.setItem(storageKey, item)
            } catch {
              /* keep in this tab */
            }
          }}
        >
          {choices[item]}
        </button>
      ))}
    </div>
  )
}

export function policyLinks(features: Features) {
  const urls = features.client_features?.links
  const valid = (url?: string) => {
    if (!url) return
    try {
      const link = new URL(url)
      if (link.protocol === 'https:' && !link.username && !link.password) return link.href
    } catch {
      return
    }
  }
  return { privacy: valid(urls?.privacy), terms: valid(urls?.terms) }
}

export function LegalLinks({ features }: { features: Features }) {
  const { privacy, terms } = policyLinks(features)
  if (!privacy && !terms) return null
  return (
    <span className="legalLinks">
      {privacy && (
        <a href={privacy} target="_blank" rel="noopener noreferrer">
          {webText('隐私政策', 'Privacy policy')}
        </a>
      )}
      {privacy && terms && webText(' 和 ', ' and ')}
      {terms && (
        <a href={terms} target="_blank" rel="noopener noreferrer">
          {webText('服务条款', 'Terms of service')}
        </a>
      )}
    </span>
  )
}
