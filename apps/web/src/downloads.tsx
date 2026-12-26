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
    instruction:
      '下载与你的设备架构对应的安装包，按系统提示完成安装。打开应用并登录，首次连接时允许添加 VPN 连接。',
  },
  {
    id: 'ios',
    label: 'iOS',
    icon: Smartphone,
    instruction:
      '在 iOS 15 或更新版本中，从 App Store 安装。登录后，首次连接时按系统提示添加 VPN 配置。',
  },
  {
    id: 'macos',
    label: 'macOS',
    icon: Laptop,
    instruction:
      '系统需为 macOS 12 或更新版本。点击菜单栏的苹果图标，在「关于本机」查看芯片类型。选择对应版本，完成安装后登录 FastCat。',
  },
  {
    id: 'windows',
    label: 'Windows',
    icon: Monitor,
    instruction:
      '在「设置 → 系统 → 系统信息」查看系统类型，选择 x64 或 ARM64 版本，按安装向导提示操作，完成后登录。',
  },
  {
    id: 'linux',
    label: 'Linux',
    icon: MonitorCog,
    instruction:
      '检查发行版与处理器架构，选择对应的安装包。安装完成后从应用列表打开 FastCat，登录并选择线路。',
  },
  {
    id: 'tvos',
    label: 'Apple TV',
    icon: Tv,
    instruction:
      '在运行 tvOS 17 或更新版本的 Apple TV 上，从 App Store 安装。打开应用，登录后选择线路并允许 VPN 配置。',
  },
]
export const detect = () => {
  const agent = navigator.userAgent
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
  return (p.arch === 'universal' ? '通用版' : p.arch.toUpperCase()) + ' · ' + p.format.toUpperCase()
}
export function useDownloads() {
  return useLoad<WebDownload[]>('/v1/public/downloads', 60000)
}
export function Downloads() {
  return <DownloadList result={useDownloads()} />
}
export function DownloadList({ result }: { result: ReturnType<typeof useDownloads> }) {
  const { data: releases = [], message, loading } = result
  const [current, choose] = useState(detect)
  const platform = platforms.find((p) => p.id === current)
  const visible = releases.filter(
    (v) => v.platform === platform?.id || (platform?.id === 'macos' && v.platform === 'macos-store'),
  )
  return (
    <div className="client-files">
      <div role="group" aria-label="设备平台" className="platforms">
        {platforms.map(({ id, label, icon: Icon }) => (
          <button key={id} aria-pressed={platform?.id === id} onClick={() => choose(id)}>
            <Icon />
            {label}
          </button>
        ))}
      </div>
      {!platform ? (
        <p>请选择设备平台，查看安装指南。</p>
      ) : (
        <div className="setup-guide" aria-live="polite">
          <div>
            <h3>{platform.label} 安装指南</h3>
            <p>{platform.instruction}</p>
          </div>
          <div>
            {message ||
              (visible.length === 0 ? (
                <p>{loading ? '正在获取版本…' : '此平台暂无公开下载'}</p>
              ) : (
                visible.map((v) => (
                  <div className="release" key={v.platform}>
                    <strong>
                      {v.version} <small>构建 {v.build}</small>
                    </strong>
                    {v.artifacts.map((a) => (
                      <div key={a.arch}>
                        <a href={a.url} target="_blank" rel="noopener noreferrer">
                          {a.size ? <Download /> : <ArrowUpRight />}
                          {packageLabel(a)} {a.size ? ' · ' + bytes(a.size) : ''}
                        </a>
                        {a.sha256 && (
                          <details>
                            <summary>查看 SHA-256</summary>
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
