import { webText } from './web-language'
import { useState } from 'react'
import {
  Download,
  ArrowUpRight,
  Laptop,
  Smartphone,
  Monitor,
  Tv,
  TabletSmartphone,
  MonitorCog,
} from 'lucide-react'
import { bytes, useLoad } from './ui'
import type { WebDownload, WebArtifact } from './contracts'

export const platforms = [
  {
    id: 'android',
    label: 'Android',
    icon: TabletSmartphone,
    instruction: webText(
      '下载与你的设备架构对应的安装包，按系统提示完成安装。打开应用并登录，首次连接时允许添加 VPN 连接。',
      'Download the package for your device architecture. Follow the installer, sign in and allow the VPN connection when prompted.',
    ),
  },
  {
    id: 'ios',
    label: 'iOS',
    icon: Smartphone,
    instruction: webText(
      '在 iOS 15 或更新版本中，从 App Store 安装。登录后，首次连接时按系统提示添加 VPN 配置。',
      'Install from the App Store on iOS 15 or later. Sign in and allow the VPN configuration on your first connection.',
    ),
  },
  {
    id: 'macos',
    label: 'macOS',
    icon: Laptop,
    instruction: webText(
      '系统需为 macOS 12 或更新版本。点击菜单栏的苹果图标，在「关于本机」查看芯片类型。选择对应版本，完成安装后登录 快猫。',
      'Requires macOS 12 or later. Go to Apple menu → About This Mac to check your chip. Install the matching version and sign in to FastCat.',
    ),
  },
  {
    id: 'windows',
    label: 'Windows',
    icon: Monitor,
    instruction: webText(
      '在「设置 → 系统 → 系统信息」查看系统类型，选择 x64 或 ARM64 版本，按安装向导提示操作，完成后登录。',
      'Go to Settings → System → About to check your system type. Install the x64 or ARM64 version, then sign in.',
    ),
  },
  {
    id: 'linux',
    label: 'Linux',
    icon: MonitorCog,
    instruction: webText(
      '检查发行版与处理器架构，选择对应的安装包。安装完成后从应用列表打开 快猫，登录并选择线路。',
      'Check your distribution and CPU architecture, then install the matching package. Open FastCat, sign in and choose a route.',
    ),
  },
  {
    id: 'tvos',
    label: 'Apple TV',
    icon: Tv,
    instruction: webText(
      '在运行 tvOS 17 或更新版本的 Apple TV 上，从 App Store 安装。打开应用，登录后选择线路并允许 VPN 配置。',
      'On Apple TV with tvOS 17 or later, install from the App Store. Sign in, choose a route and allow the VPN configuration.',
    ),
  },
]
export const detect = () => {
  const agent = navigator.userAgent
  if (/AppleTV|tvOS/i.test(agent)) return 'tvos'
  if (/android/i.test(agent)) return 'android'
  if (/ipad|ipod|iphone/i.test(agent) || (/Macintosh/.test(agent) && navigator.maxTouchPoints > 1))
    return 'ios'
  if (/mac/i.test(agent)) return 'macos'
  if (/windows/i.test(agent)) return 'windows'
  if (/linux/i.test(agent)) return 'linux'
  return ''
}
function packageLabel(p: WebArtifact) {
  if (p.format === 'appstore') return 'App Store'
  return (
    (p.arch === 'universal' ? webText('通用版', 'Universal') : p.arch.toUpperCase()) +
    ' · ' +
    p.format.toUpperCase()
  )
}
export function useDownloads() {
  const [current, choose] = useState(detect)
  const result = useLoad<WebDownload[]>('/v1/public/downloads', 60000)
  const forPlatform = (id: string) =>
    (result.data || []).filter(
      (r) =>
        (r.platform === id || (id === 'macos' && r.platform === 'macos-store')) &&
        r.artifacts.length > 0,
    )
  return { ...result, current, choose, forPlatform }
}
export function Downloads() {
  return <DownloadList result={useDownloads()} />
}
export function DownloadList({ result }: { result: ReturnType<typeof useDownloads> }) {
  const { current, choose, forPlatform, message, loading } = result
  const platform = platforms.find((p) => p.id === current)
  const visible = forPlatform(current)
  const other = platforms.filter((p) => p.id !== current && forPlatform(p.id).length > 0)
  return (
    <div className="client-files">
      <div role="group" aria-label={webText('设备平台', 'Platform')} className="platforms">
        {platforms.map(({ id, label, icon: Icon }) => (
          <button key={id} aria-pressed={platform?.id === id} onClick={() => choose(id)}>
            <Icon />
            {label}
          </button>
        ))}
      </div>
      {!platform ? (
        <p>
          {webText('请选择设备平台，查看安装指南。', 'Choose a platform for installation instructions.')}
        </p>
      ) : (
        <div className="setup-guide" aria-live="polite">
          <div>
            <h3>
              {platform.label} {webText('安装指南', 'Installation guide')}
            </h3>
            <p>{platform.instruction}</p>
          </div>
          <div>
            {message ||
              (visible.length === 0 ? (
                loading ? (
                  <p>{webText('正在获取版本…', 'Loading versions…')}</p>
                ) : (
                  <>
                    <p>{webText('此平台暂无公开下载', 'No public download for this platform')}</p>
                    {other.length > 0 && (
                      <div className="downloadAlternatives">
                        <small>{webText('已有正式版的平台', 'Platforms with stable releases')}</small>
                        <div className="actions">
                          {other.map((p) => (
                            <button key={p.id} onClick={() => choose(p.id)}>
                              {webText('查看', 'View')} {p.label} {webText('版', ' version')}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                  </>
                )
              ) : (
                visible.map((v) => (
                  <div className="release" key={v.platform}>
                    <strong>
                      {v.version}{' '}
                      <small>
                        {webText('构建', 'Build')} {v.build}
                      </small>
                    </strong>
                    {v.artifacts.map((a) => (
                      <div key={a.arch}>
                        <a href={a.url} target="_blank" rel="noopener noreferrer">
                          {a.size ? <Download /> : <ArrowUpRight />}
                          {platform.label} · {packageLabel(a)} {a.size ? ' · ' + bytes(a.size) : ''}
                        </a>
                        {a.sha256 && (
                          <details>
                            <summary>{webText('查看 SHA-256', 'View SHA-256')}</summary>
                            <code>{a.sha256}</code>
                          </details>
                        )}
                      </div>
                    ))}
                  </div>
                ))
              ))}
          </div>
        </div>
      )}
    </div>
  )
}
