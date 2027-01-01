import { EditorBar } from './ui'
import { useState } from 'react'
import type { WebDownload } from './contracts'
import { useHistorySearch } from './history-search'
import { useSpace } from './workspace'
import { usePageState } from './page-state'
import { Copy, Plus } from 'lucide-react'
import { ReleaseSettings, ReleasePresets } from './desktop-policy'
import { canInstall, currentPolicy, presetFor, withPolicy, type Release } from './release-presets'
import { AdminTable } from './admin-table'
import { Card, Empty, Modal, useApp, useLoad, useTask } from './ui'

export const platforms: Record<string, string> = {
  android: 'Android',
  ios: 'iOS',
  tvos: 'Apple TV',
  macos: 'macOS',
  'macos-store': 'Mac App Store',
  windows: 'Windows',
  linux: 'Linux',
}
const formats: Record<string, string[]> = {
  android: ['apk'],
  macos: ['dmg', 'pkg'],
  linux: ['appimage', 'deb', 'rpm'],
  windows: ['exe', 'msi'],
}
const actions = { publish: '发布', pause: '暂停', resume: '恢复', withdraw: '撤回' }
type Action = keyof typeof actions
const logActions = { ...actions, advance: '自动扩大灰度', stop: '异常自动暂停', scheduled: '定时发布' }
const errors: Record<string, string> = {
  download_failed: '下载失败',
  install_failed: '安装失败',
  rollback: '已回退',
  restore_failed: '连接恢复失败',
}
function fraction(n: number, d: number) {
  return d ? n + ' / ' + d + ' · ' + ((100 * n) / d).toFixed(1) + '%' : '—'
}
type RecordItem = {
  revision: number
  platform: string
  version: string
  action: keyof typeof logActions
  build: number
  published: number
}
type Metrics = {
  platform: string
  version: string
  build: number
  devices: number
  users: number
  offered: number
  downloads: number
  upgrades: number
  starts: number
  download_failures: number
  attempts: number
  installed: number
  install_failures: number
  rollbacks: number
  resumes: number
  restored: number
  restore_failures: number
}
type Studio = {
  paused?: { platform: string; build: number; reason: string }[]
  auto_available: boolean
  current: number
  releases: Release[]
  history: RecordItem[]
  stats: Metrics[]
  scheduled: {
    id: number
    platform: string
    build: number
    version: string
    due: number
    problem: string
  }[]
  exceptions: { platform: string; build: number; step: string; recorded: number; devices: number }[]
}
function blank(platform: string, available = false): Release {
  return presetFor(
    {
      platform,
      version: '',
      build: 0,
      notes: '',
      required_below: 0,
      rollout_bps: 10000,
      artifacts: [
        {
          arch: ['windows', 'linux'].includes(platform) ? 'x64' : 'universal',
          format: formats[platform]?.[0] || 'appstore',
          url: '',
        },
      ],
    },
    'daily',
    available,
  )
}
function version(r: { version: string; build: number }) {
  return r.version + ' (' + r.build + ')'
}
function VersionHistory() {
  const { target } = useSpace()
  const match = target.id?.match(/^([a-z]+)\/(\d+)$/)
  const h = useHistorySearch<RecordItem>(
    '/v1/admin/releases/history',
    {
      platform: ['平台', platforms],
      version: ['版本号', 'text'],
      build: ['构建号', 'number'],
      revision: ['修订', 'number'],
      action: ['变更', logActions],
      published: ['发布时间', 'date'],
    },
    match
      ? [
          { field: 'platform', op: '=', value: match[1] },
          { field: 'build', op: '=', value: match[2] },
        ]
      : [],
  )
  return (
    <>
      {h.filter}
      {h.message ??
        (h.data?.length ? (
          <AdminTable
            label="发布记录"
            items={h.data}
            rowKey={(x) => String(x.revision)}
            columns={[
              ['时间', (x) => new Date(x.published * 1000).toLocaleString('zh-CN', { hour12: false })],
              ['修订', (x) => x.revision],
              ['平台', (x) => platforms[x.platform] || x.platform],
              ['版本（构建号）', version],
              ['变更', (x) => logActions[x.action] || x.action],
            ]}
          />
        ) : (
          <Empty>{h.filtered ? '暂无符合条件的变更' : '暂无发布记录'}</Empty>
        ))}
      {h.pages}
    </>
  )
}
function UpdateExceptions() {
  const h = useHistorySearch<Studio['exceptions'][number]>('/v1/admin/releases/exceptions', {
    platform: ['平台', platforms],
    build: ['构建号', 'number'],
    step: ['事件', errors],
    recorded: ['最近发生', 'date'],
    devices: ['曾受影响设备', 'number'],
  })
  return (
    <>
      {h.filter}
      {h.message ??
        (h.data?.length ? (
          <AdminTable
            label="更新异常"
            items={h.data}
            rowKey={(x) => x.platform + '-' + x.build + '-' + x.step}
            columns={[
              [
                '最近发生',
                (x) => new Date(x.recorded * 1000).toLocaleString('zh-CN', { hour12: false }),
              ],
              ['平台', (x) => platforms[x.platform] || x.platform],
              ['构建号', (x) => x.build],
              ['事件', (x) => errors[x.step] || x.step],
              ['曾受影响设备', (x) => x.devices],
            ]}
          />
        ) : (
          <Empty>{h.filtered ? '暂无符合条件的异常' : '暂无异常记录'}</Empty>
        ))}
      {h.pages}
    </>
  )
}
export function VersionDesk() {
  const { data, message } = useLoad<Studio>('/v1/admin/releases/studio')
  const files = useLoad<WebDownload[]>('/v1/admin/releases/links')
  function downloads(r: Release) {
    const v = files.data?.find((x) => x.platform === r.platform)
    return !files.data ? (
      '待核实'
    ) : v ? (
      <span>
        {v.version} · 构建 {v.build}
        {v.build !== r.build && <small>沿用上次全量版</small>}
      </span>
    ) : (
      '暂无公开下载'
    )
  }
  function rate(r: Release) {
    const x = data?.stats.find((s) => s.platform === r.platform && s.build === r.build)
    if (!x || (!x.starts && !x.attempts)) return '暂无样本'
    return (
      <span>
        下载 {fraction(x.download_failures, x.starts)}
        {x.attempts > 0 && x.platform !== 'android' && (
          <small>安装 {fraction(x.install_failures, x.attempts)}</small>
        )}
      </span>
    )
  }
  const { notify, reload, api } = useApp()
  const { busy, submit, run } = useTask()
  const [editor, set] = useState<{
    release: Release
    action: Action
    previous: number
    editing: boolean
    templateRevision: number
    customMinimum: boolean
    needsPreset: boolean
  }>()
  const [due, schedule] = useState('')
  const { target, can, visit } = useSpace()
  const [view, choose] = usePageState<string>(
    'view',
    target.filter === 'history' ? '发布记录' : target.filter === 'stats' ? '版本统计' : '当前版本',
  )
  if (!data) return message
  function open(action: Action, r?: Release) {
    schedule('')
    set({
      action,
      release: r ? { ...r, rollout_bps: r.rollout_bps || 10000 } : blank('android'),
      previous: data!.current,
      editing: !!r,
      templateRevision: 0,
      customMinimum: !!r?.required_below && r.required_below !== r.build,
      needsPreset: action === 'publish' && r?.rollout_bps === 0,
    })
  }
  const r = editor?.release
  function patch(fields: Partial<Release>) {
    if (editor && r) set({ ...editor, release: { ...r, ...fields } })
  }
  function file(i: number, fields: Partial<Release['artifacts'][number]>) {
    if (r) patch({ artifacts: r.artifacts.map((a, j) => (i === j ? { ...a, ...fields } : a)) })
  }
  function copy(url: string) {
    navigator.clipboard
      .writeText(url)
      .then(() => notify('已复制下载地址'))
      .catch(() => notify('请使用浏览器复制链接地址', true))
  }
  const types = r ? formats[r.platform] || ['appstore', 'testflight'] : []
  const arches =
    r && formats[r.platform]
      ? ['universal', 'arm64', 'x64', ...(r.platform === 'android' ? ['armv7'] : [])]
      : ['universal']
  const compatible = r && canInstall(r)
  const next = arches.find((arch) => !r?.artifacts.some((a) => a.arch === arch))
  return (
    <Card
      title="版本发布"
      extra={
        <div className="actions">
          <button onClick={reload}>刷新</button>
          <button className="primary" onClick={() => open('publish')}>
            <Plus />
            发布版本
          </button>
        </div>
      }
    >
      {message}
      <div className="actions releaseViews">
        {['当前版本', '版本统计', '更新健康', '发布记录'].map((x) => (
          <button
            key={x}
            aria-pressed={x === view}
            className={x === view ? 'primary' : ''}
            onClick={() => choose(x)}
          >
            {x}
          </button>
        ))}
      </div>
      {view === '当前版本' && (
        <>
          {files.message}
          {data.scheduled?.length > 0 && (
            <>
              <h3>定时发布</h3>
              <AdminTable
                label="定时发布"
                items={data.scheduled}
                rowKey={(x) => String(x.id)}
                columns={[
                  ['平台', (x) => platforms[x.platform]],
                  ['待发布版本', version],
                  ['发布时间', (x) => new Date(x.due * 1000).toLocaleString('zh-CN', { hour12: false })],
                  [
                    '状态',
                    (x) => (x.problem ? <span className="pill warn">{x.problem}</span> : '等待发布'),
                  ],
                  [
                    '操作',
                    (x) => (
                      <button
                        disabled={busy}
                        onClick={() =>
                          run(async () => {
                            await api.request('/v1/admin/releases/apply', {
                              action: 'unschedule',
                              schedule: x.id,
                              previous: data.current,
                            })
                            notify('已取消定时发布')
                            reload()
                          })
                        }
                      >
                        取消定时发布
                      </button>
                    ),
                  ],
                ]}
              />
              <h3>当前版本</h3>
            </>
          )}
          {data.releases.length === 0 ? (
            <Empty>暂无版本。填写版本号、构建号、更新说明和下载地址即可发布。</Empty>
          ) : (
            <AdminTable
              label={view}
              items={data.releases}
              rowKey={(x) => x.platform}
              columns={[
                ['平台', (x) => <strong>{platforms[x.platform]}</strong>],
                ['版本（构建号）', version],
                [
                  '更新方式',
                  (x) =>
                    x.desktop?.auto_install
                      ? x.desktop.mode === 'silent'
                        ? '空闲安装'
                        : '自动安装'
                      : formats[x.platform]
                        ? '手动安装'
                        : '商店更新',
                ],
                [
                  '发布状态',
                  (x) => (
                    <>
                      <span className={'pill ' + (x.rollout_bps === 10000 ? 'green' : 'warn')}>
                        {!x.rollout_bps
                          ? '已暂停'
                          : x.rollout_bps < 10000
                            ? '灰度 ' + x.rollout_bps / 100 + '%'
                            : x.required_below
                              ? '强制更新'
                              : '全量发布'}
                      </span>
                      {!x.rollout_bps && (
                        <small>
                          {data.paused?.find((p) => p.platform === x.platform && p.build === x.build)
                            ?.reason || '请查看发布记录'}
                        </small>
                      )}
                    </>
                  ),
                ],
                ['官网可下载版', downloads],
                ['失败率', rate],
                [
                  '更新说明',
                  (x) => (
                    <details>
                      <summary>查看说明</summary>
                      <p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{x.notes}</p>
                    </details>
                  ),
                ],
                [
                  '下载地址',
                  (x) => (
                    <>
                      {x.artifacts.map((a) => (
                        <button key={a.arch} title={a.url} onClick={() => copy(a.url)}>
                          <Copy />
                          {a.arch === 'universal' ? '通用' : a.arch} · {a.format.toUpperCase()}
                        </button>
                      ))}
                    </>
                  ),
                ],
                [
                  '操作',
                  (x) => (
                    <>
                      <button onClick={() => open('publish', x)}>编辑版本</button>
                      <button onClick={() => open(x.rollout_bps ? 'pause' : 'resume', x)}>
                        {x.rollout_bps ? '暂停发布' : '恢复发布'}
                      </button>
                      <button onClick={() => open('withdraw', x)}>撤回版本</button>
                    </>
                  ),
                ],
              ]}
            />
          )}
          <p className="caption">
            客户端在下次检查更新时读取版本。全量发布后，官网、会员中心和文档可使用下载地址。TestFlight
            仅供客户端更新。接口地址和功能开关请在「客户端配置」中调整。
          </p>
        </>
      )}
      {view === '版本统计' && (
        <>
          {can('deviceStats') && (
            <div className="actions">
              <button onClick={() => visit('deviceStats', { filter: 'version' })}>查看各版本在线用户</button>
            </div>
          )}
          <AdminTable
            label={view}
            items={data.stats}
            rowKey={(x) => x.platform + version(x)}
            columns={[
              ['平台', (x) => platforms[x.platform]],
              ['版本（构建号）', version],
              ['用户', (x) => x.users],
              ['设备', (x) => x.devices],
              ['符合更新条件', (x) => x.offered],
              ['已校验下载', (x) => x.downloads],
              ['已升级', (x) => x.upgrades],
              ['升级占比', (x) => (x.offered ? ((100 * x.upgrades) / x.offered).toFixed(1) + '%' : '—')],
            ]}
          />
          <p className="caption">
            用户和设备按近 30
            天活跃版本统计。升级占比按已回报新版本的设备占符合条件设备的比例计算。商店下载和网页点击不计入已校验下载。
          </p>
        </>
      )}
      {view === '更新健康' && (
        <>
          <AdminTable
            label={view}
            items={data.stats.filter((x) =>
              ['windows', 'linux', 'macos', 'android'].includes(x.platform),
            )}
            rowKey={(x) => x.platform + version(x)}
            columns={[
              ['平台', (x) => platforms[x.platform]],
              ['版本（构建号）', version],
              ['下载失败 / 开始', (x) => fraction(x.download_failures, x.starts)],
              [
                '安装成功 / 尝试',
                (x) => (x.platform === 'android' ? '—' : fraction(x.installed, x.attempts)),
              ],
              ['安装失败', (x) => (x.platform === 'android' ? '—' : x.install_failures)],
              ['回退', (x) => (x.platform === 'android' ? '—' : x.rollbacks)],
              [
                '连接恢复 / 尝试',
                (x) => (x.platform === 'android' ? '—' : fraction(x.restored, x.resumes)),
              ],
              ['恢复失败', (x) => (x.platform === 'android' ? '—' : x.restore_failures)],
            ]}
          />
          <p className="caption">
            每个版本按已登录设备去重，桌面安装失败包含回退。Android
            仅上报下载情况，实际升级数见「版本统计」。没有回报结果的设备不计入成功。自动放量只使用当前灰度阶段的新样本。
          </p>
          <h3>近期异常</h3>
          <UpdateExceptions />
        </>
      )}
      {view === '发布记录' && <VersionHistory />}
      {editor && r && (
        <Modal
          title={
            editor.action === 'publish' && editor.editing ? '编辑版本' : actions[editor.action] + '版本'
          }
          locked={busy}
          close={() => set(undefined)}
        >
          <form
            className="stack"
            onInvalidCapture={(event) => {
              const details = (event.target as HTMLElement).closest('details')
              if (details) details.open = true
            }}
            onSubmit={submit(async () => {
              const timed = editor.action === 'publish' && !!due
              if (timed && (!Number.isFinite(Date.parse(due)) || Date.parse(due) <= Date.now())) {
                notify('请选择未来的发布时间', true)
                return
              }
              await api.request('/v1/admin/releases/apply', {
                publish_at: timed ? Math.floor(Date.parse(due) / 1000) : 0,
                release:
                  editor.action === 'publish' && (r.desktop || r.prompt)
                    ? withPolicy(r, currentPolicy(r))
                    : r,
                previous: editor.previous,
                action: editor.action,
              })
              notify(timed ? '已安排定时发布' : '版本已' + actions[editor.action])
              set(undefined)
              reload()
              choose('当前版本')
            })}
          >
            {editor.action === 'publish' ? (
              <>
                <label>
                  客户端平台
                  <select
                    value={r.platform}
                    disabled={editor.editing}
                    onChange={(e) => {
                      schedule('')
                      set({
                        ...editor,
                        customMinimum: false,
                        release: blank(e.target.value, data.auto_available),
                      })
                    }}
                  >
                    {Object.entries(platforms).map(([key, label]) => (
                      <option key={key} value={key}>
                        {label}
                      </option>
                    ))}
                  </select>
                </label>
                <ReleasePresets
                  release={r}
                  change={(release) =>
                    set({
                      ...editor,
                      release,
                      customMinimum: false,
                      needsPreset: false,
                      templateRevision: editor.templateRevision + 1,
                    })
                  }
                  available={data.auto_available}
                />
                {editor.needsPreset && (
                  <p className="infraError" role="alert">
                    该版本已暂停。重新发布前请先选择模板。如需沿用暂停前的发布范围，请关闭抽屉并选择「恢复发布」。
                  </p>
                )}
                <div className="releasePair">
                  <label>
                    版本号
                    <input
                      required
                      placeholder="1.2.0"
                      pattern="[0-9]+[.][0-9]+[.][0-9]+"
                      value={r.version}
                      onChange={(e) => patch({ version: e.target.value.trim() })}
                    />
                  </label>
                  <label>
                    构建号
                    <input
                      type="number"
                      required
                      min={1}
                      max={2100000000}
                      placeholder="例如 120"
                      value={r.build || ''}
                      onChange={(e) => {
                        const build = Number(e.target.value)
                        patch({
                          build,
                          required_below:
                            r.required_below && !editor.customMinimum ? build || 1 : r.required_below,
                        })
                      }}
                    />
                  </label>
                </div>
                <small>填写安装包实际构建号。客户端按构建号判断新旧版本，换包时需递增。</small>
                <label>
                  更新说明
                  <textarea
                    required
                    rows={4}
                    maxLength={2000}
                    value={r.notes}
                    placeholder="用户在升级提示中看到的消息"
                    onChange={(e) => patch({ notes: e.target.value })}
                  />
                </label>
                {r.artifacts.map((a, i) => (
                  <div key={i} className="stack">
                    <label>
                      下载地址
                      <input
                        type="url"
                        required
                        placeholder={
                          a.format === 'appstore'
                            ? 'https://apps.apple.com/app/…'
                            : a.format === 'testflight'
                              ? 'https://testflight.apple.com/join/…'
                              : 'https://…'
                        }
                        value={a.url}
                        onChange={(e) => file(i, { url: e.target.value.trim() })}
                      />
                    </label>
                    <div className="releasePair">
                      {arches.length > 1 && (
                        <label>
                          架构
                          <select value={a.arch} onChange={(e) => file(i, { arch: e.target.value })}>
                            {arches.map((x) => (
                              <option
                                key={x}
                                value={x}
                                disabled={r.artifacts.some((y, j) => j !== i && y.arch === x)}
                              >
                                {x === 'universal' ? '通用' : x}
                              </option>
                            ))}
                          </select>
                        </label>
                      )}
                      <label>
                        格式
                        <select value={a.format} onChange={(e) => file(i, { format: e.target.value })}>
                          {types.map((x) => (
                            <option key={x} value={x}>
                              {x === 'appstore'
                                ? 'App Store'
                                : x === 'testflight'
                                  ? 'TestFlight'
                                  : x.toUpperCase()}
                            </option>
                          ))}
                        </select>
                      </label>
                    </div>
                    {r.artifacts.length > 1 && (
                      <button
                        type="button"
                        onClick={() => patch({ artifacts: r.artifacts.filter((_, j) => i !== j) })}
                      >
                        移除此地址
                      </button>
                    )}
                  </div>
                ))}
                {formats[r.platform] && (
                  <small>
                    请填写无需登录、无查询参数和跳转的公开 HTTPS 直链。发布时自动计算文件大小和 SHA-256。
                  </small>
                )}
                {next && (
                  <button
                    type="button"
                    onClick={() =>
                      patch({ artifacts: [...r.artifacts, { url: '', format: types[0], arch: next }] })
                    }
                  >
                    添加其他架构
                  </button>
                )}
                <ReleaseSettings
                  key={r.platform}
                  templateRevision={editor.templateRevision}
                  due={due}
                  schedule={schedule}
                  release={r}
                  change={(release) =>
                    set({
                      ...editor,
                      release,
                      customMinimum:
                        !!release.required_below &&
                        !!r.required_below &&
                        (editor.customMinimum || release.required_below !== r.required_below),
                    })
                  }
                  available={data.auto_available}
                />
              </>
            ) : (
              <>
                <strong>
                  {platforms[r.platform]} {version(r)}
                </strong>
                <p>
                  {editor.action === 'resume'
                    ? '复核通过后，恢复暂停前的灰度比例和强制更新设置。'
                    : '客户端下次检查时停止提示，官网和文档不再提供当前版本。该平台的定时发布会同时取消。已复制的外部直链仍然有效。'}
                </p>
              </>
            )}
            <EditorBar busy={busy}>
              <button
                className="primary"
                disabled={
                  busy ||
                  editor.needsPreset ||
                  !!(
                    editor.action === 'publish' &&
                    r.desktop?.auto_install &&
                    (!data.auto_available || !compatible)
                  )
                }
              >
                {busy
                  ? '正在处理…'
                  : editor.action === 'publish' && r.required_below
                    ? due
                      ? '确认定时强制更新'
                      : '确认强制更新'
                    : due && editor.action === 'publish'
                      ? '确认定时发布'
                      : '确认' + actions[editor.action]}
              </button>
            </EditorBar>
          </form>
        </Modal>
      )}
    </Card>
  )
}
