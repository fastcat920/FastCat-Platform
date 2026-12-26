import type { WebDownload } from './contracts'

export const presets = { daily: '日常更新', important: '重要更新', urgent: '紧急修复' } as const
export type Preset = keyof typeof presets
export const directDesktop = (platform: string) => ['macos', 'windows', 'linux'].includes(platform)
export type Policy = {
  title?: string
  mode: 'normal' | 'recommended' | 'silent'
  auto_install: boolean
  background: boolean
  resume_vpn: boolean
  ignore: boolean
  reminder_hours: number
  notify: boolean
  auto_rollout: boolean
  auto_pause: boolean
  min_samples: number
  failure_percent: number
}

type Prompt = Pick<Policy, 'title' | 'notify' | 'reminder_hours' | 'ignore'> & {
  mode: 'normal' | 'recommended'
  background?: boolean
  auto_rollout?: boolean
  auto_pause?: boolean
  min_samples?: number
}
export type Release = WebDownload & {
  desktop?: Policy
  prompt?: Prompt
  notes: string
  rollout_bps: number
  required_below?: number
}

export function canInstall(r: Release) {
  return (
    directDesktop(r.platform) &&
    r.artifacts.every((a) => (r.platform === 'macos' ? a.format === 'dmg' : a.arch !== 'universal'))
  )
}

// Preserve older releases on edit. Only explicit template choices change the distribution scope.
export function currentPolicy(r: Release): Policy {
  return {
    mode: 'normal',
    auto_install: false,
    background: false,
    resume_vpn: true,
    ignore: true,
    reminder_hours: 24,
    notify: true,
    auto_rollout: false,
    auto_pause: false,
    min_samples: 20,
    failure_percent: 5,
    ...(r.desktop ?? r.prompt),
  }
}

export function presetFor(r: Release, key: Preset, available: boolean) {
  const daily = key === 'daily'
  const required = key === 'urgent'
  const install = available && canInstall(r)
  const apk = r.platform === 'android'
  const policy: Policy = {
    title: r.desktop?.title ?? r.prompt?.title,
    mode: key === 'important' ? 'recommended' : 'normal',
    auto_install: install,
    background: install || apk,
    resume_vpn: install,
    ignore: daily,
    reminder_hours: daily ? 24 : 6,
    notify: !daily,
    auto_rollout: !required && (install || apk),
    auto_pause: directDesktop(r.platform) || apk,
    min_samples: 20,
    failure_percent: 5,
  }
  return withPolicy(
    {
      ...r,
      rollout_bps: required ? 10000 : daily ? 2000 : 500,
      required_below: required ? r.build || 1 : 0,
    },
    policy,
  )
}

// Serialize only supported settings. A store release never carries an installer or APK policy.
export function withPolicy(r: Release, p: Policy): Release {
  const required = !!r.required_below
  const partial = r.rollout_bps < 10000
  const mode = required ? 'normal' : p.mode
  const common = {
    title: p.title,
    mode,
    ignore: !required && p.ignore,
    reminder_hours: required ? 6 : p.reminder_hours,
    notify: required || p.notify,
  }
  const expand = partial && p.auto_pause && p.auto_rollout
  if (directDesktop(r.platform)) {
    return {
      ...r,
      prompt: undefined,
      desktop: {
        ...p,
        ...common,
        auto_rollout: p.auto_install && expand,
        min_samples: p.auto_pause ? p.min_samples : 20,
        failure_percent: p.auto_pause && p.auto_install ? p.failure_percent : 5,
      },
    }
  }
  const prompt: Prompt = { ...common, mode: mode === 'recommended' ? 'recommended' : 'normal' }
  if (r.platform === 'android') {
    prompt.background = p.background
    prompt.auto_pause = p.auto_pause
    prompt.auto_rollout = expand
    if (p.auto_pause) prompt.min_samples = p.min_samples
  }
  return { ...r, desktop: undefined, prompt }
}

// The label reflects actual values, including changes made through the API.
// Custom titles, schedules and artifact data do not change a template.
export function activePreset(r: Release, available: boolean) {
  const p = currentPolicy(r)
  return (Object.keys(presets) as Preset[]).find((key) => {
    const target = presetFor(r, key, available)
    if (r.rollout_bps !== target.rollout_bps || (r.required_below || 0) !== target.required_below)
      return false
    const v = currentPolicy(target)
    return (
      p.notify === v.notify &&
      p.auto_install === v.auto_install &&
      (!p.auto_install || p.resume_vpn === v.resume_vpn) &&
      ((r.platform !== 'android' && !p.auto_install) || p.background === v.background) &&
      (r.required_below ||
        (p.mode === v.mode && p.reminder_hours === v.reminder_hours && p.ignore === v.ignore)) &&
      p.auto_rollout === v.auto_rollout &&
      p.auto_pause === v.auto_pause &&
      (!p.auto_pause ||
        (p.min_samples === v.min_samples &&
          (!p.auto_install || p.failure_percent === v.failure_percent)))
    )
  })
}
