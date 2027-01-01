import { copy, english } from './brand'

type Choice = 'system' | 'zh' | 'en'
const key = 'fastcat.member.language'
const admin = typeof location !== 'undefined' && /^#\/console(?:\/|$)/.test(location.hash)
function choice(): Choice {
  if (admin) return 'zh'
  try {
    const url = new URL(location.href)
    const transferred = url.searchParams.get('lang')
    if (transferred === 'zh' || transferred === 'en' || transferred === 'system') {
      try {
        localStorage.setItem(key, transferred)
        url.searchParams.delete('lang')
        history.replaceState(history.state, '', url)
      } catch {
        /* Read the URL when storage is disabled. */
      }
      return transferred
    }
    const saved = localStorage.getItem(key)
    if (saved === 'zh' || saved === 'en') return saved
  } catch {
    /* Use the browser preference. */
  }
  return 'system'
}
const selected = choice()
export const useEnglish =
  selected === 'en' ||
  (selected === 'system' && !/^zh(?:[-_]|$)/i.test(globalThis.navigator?.language || ''))
export const webLocale = useEnglish ? 'en-US' : 'zh-CN'
export const navigationCopy = useEnglish ? english : copy
export const brandName = useEnglish ? 'FastCat' : '快猫'

// Only app-owned labels go through webText. Never rewrite a remote string.
export const webText = (zh: string, en: string) => (useEnglish ? en : zh)
export function localized(zh?: string, en?: string) {
  return useEnglish && en?.trim() ? en : zh || ''
}

// Transfer an explicit choice when the website and the member area use separate origins.
export function otherSite(origin: string) {
  return origin + '/?lang=' + selected
}

export function LanguagePicker({ compact = false }: { compact?: boolean }) {
  return (
    <select
      className={'webLanguage' + (compact ? ' compact' : '')}
      aria-label={webText('界面语言', 'Language')}
      value={selected}
      onChange={(e) => {
        const next = new URL(location.href)
        next.searchParams.set('lang', e.target.value)
        location.replace(next.href)
      }}
    >
      <option value="system">{compact ? webText('自动', 'Auto') : webText('跟随系统', 'System')}</option>
      <option value="zh">中文</option>
      <option value="en">{compact ? 'EN' : 'English'}</option>
    </select>
  )
}
