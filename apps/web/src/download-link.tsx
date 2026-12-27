import type { WebDownload } from './contracts'
import { useLoad, useApp } from './ui'
import { platforms } from './version-desk'

export function DownloadLink({
  body,
  change,
  limit,
  plain = false,
}: {
  body: string
  change: (body: string) => void
  limit?: number
  plain?: boolean
}) {
  const { data } = useLoad<WebDownload[]>(
    plain ? '/v1/public/downloads' : '/v1/admin/releases/links',
    60000,
  )
  const { notify, features } = useApp()
  if (!data?.length) return plain ? <small>暂无已全量发布的客户端下载地址。</small> : null
  return (
    <label>
      插入客户端下载链接
      <select
        value=""
        onChange={(e) => {
          const link = e.target.value
          if (!link) return
          const next = body ? body + '\n\n' + link : link
          if (limit !== undefined && next.length > limit) {
            notify('插入后将超出正文长度限制', true)
            return
          }
          change(next)
        }}
      >
        <option value="">选择平台与安装包</option>
        {data.map((x) => (
          <optgroup label={platforms[x.platform] + ' ' + x.version} key={x.platform}>
            {x.artifacts.flatMap((a) => {
              const name =
                platforms[x.platform] +
                ' ' +
                (a.arch === 'universal' ? '' : a.arch + ' ') +
                (a.format === 'appstore' ? 'App Store' : a.format.toUpperCase())
              const latest =
                (features.entry?.website || location.origin) +
                '/v1/public/downloads/' +
                x.platform +
                '/' +
                a.arch
              if (plain)
                return (
                  <option key={a.arch} value={latest}>
                    {name} · 跟随最新版本
                  </option>
                )
              return [
                <option key={a.arch} value={'[下载 ' + name + '](' + latest + ')'}>
                  {name} · 跟随最新版本
                </option>,
                <option
                  key={a.arch + 'direct'}
                  value={'[下载 ' + name + ' ' + x.version + '](' + a.url.replaceAll(')', '%29') + ')'}
                >
                  {name} · 固定直链
                </option>,
              ]
            })}
          </optgroup>
        ))}
      </select>
    </label>
  )
}
