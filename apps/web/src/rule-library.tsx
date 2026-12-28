import { useState } from 'react'
import { bytes, Card, Modal, useApp, useLoad, useTask } from './ui'
import { platforms, RoutingSettings } from './client-routing'

const path = '/v1/admin/client-routing/library'
const titles = ['国内域名', '国内 IPv4', '国内 IPv6']
const days = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const when = (t: number) =>
  t ? new Date(t * 1000).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false }) : '—'
type Item = { digest: string; count: number; size: number }
type Target = { platform: string; percent: number }
type History = Target & { created: number; kind: string; manifest: { revision: number; files: Item[] } }
type Settings = Target & {
  check: boolean
  weekly: boolean
  notify: boolean
  day: number
  fetchAt: string
  publishAt: string
}
type Stats = { revision: number; total: number; ready: number; failed: number }
function Progress({ stats }: { stats?: Stats }) {
  if (!stats) return <div className="caption">等待设备回报</div>
  return (
    <div className="caption">
      近 30 天回报 {stats.total} 台 · 已更新 {stats.ready} · 待更新{' '}
      {stats.total - stats.ready - stats.failed} · 失败重试 {stats.failed}
    </div>
  )
}
type Catalog = {
  stats?: Stats[]
  sources: string[]
  history: History[]
  state: {
    settings: Settings
    candidate?: Item[]
    checked: number
    attempted: number
    warning: string
    fault: string
    requested: boolean
    busy: number
  }
}
const target = (r: Target) => platforms[r.platform] + ' · ' + r.percent + '%'
function Scope({ value }: { value: Target }) {
  return (
    <div className="two">
      <label>
        发布平台
        <select name="platform" defaultValue={value.platform}>
          {Object.entries(platforms).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
      </label>
      <label>
        发布比例（%）
        <input name="percent" type="number" min="1" max="100" required defaultValue={value.percent} />
      </label>
    </div>
  )
}
export function RuleLibrary() {
  const [tab, select] = useState(0)
  return (
    <>
      <div className="actions" role="group" aria-label="分流管理">
        {['分流设置', '规则库', '发布记录'].map((v, i) => (
          <button
            key={v}
            className={tab === i ? 'primary' : ''}
            aria-pressed={tab === i}
            onClick={() => select(i)}
          >
            {v}
          </button>
        ))}
      </div>
      {tab === 0 ? <RoutingSettings /> : <CatalogPanel key={tab} historyOnly={tab === 2} />}
    </>
  )
}
function CatalogPanel({ historyOnly }: { historyOnly: boolean }) {
  const { api, notify, reload } = useApp()
  const { busy, run, submit } = useTask()
  const [modal, open] = useState<{
    action: 'settings' | 'publish' | 'restore' | 'detail'
    data: Catalog
    row?: History
    index?: number
  }>()
  const { data, message } = useLoad<Catalog>(path, 15000, true)
  if (!data) return message
  const { history, state: r } = data,
    latest = history[0],
    cfg = r.settings
  const pending = r.requested || r.busy > Date.now() / 1000
  const close = () => open(undefined)
  async function post(body: object, msg: string) {
    await api.request(path, body)
    close()
    notify(msg)
    reload()
  }
  const m = modal?.data,
    settings = m?.state.settings,
    restore = modal?.row,
    idx = modal?.index ?? 0
  const files = restore?.manifest.files || m?.state.candidate
  return (
    <Card
      title={historyOnly ? '规则库发布记录' : '规则库'}
      extra={
        !historyOnly && (
          <div className="operatorActions">
            <button
              disabled={busy || pending}
              onClick={() => run(() => post({ action: 'check' }, '已开始检查，完成后自动刷新'))}
            >
              {pending ? '检查中…' : '检查更新'}
            </button>
            <button onClick={() => open({ action: 'settings', data })}>更新设置</button>
            <button
              className="primary"
              disabled={pending || !r.candidate || !!r.fault}
              onClick={() => open({ action: 'publish', data })}
            >
              立即发布
            </button>
          </div>
        )
      }
    >
      {historyOnly ? (
        <>
          {!latest && <p>尚未发布规则库。</p>}
          {history.map((h) => (
            <div key={h.manifest.revision} className="sectionTools">
              <div>
                <strong>
                  第 {h.manifest.revision} 版 · {target(h)}
                </strong>
                <div className="caption">
                  {when(h.created)} ·{' '}
                  {h.kind === 'auto' ? '自动发布' : h.kind === 'restore' ? '恢复发布' : '手动发布'} ·{' '}
                  {bytes(h.manifest.files.reduce((s, f) => s + f.size, 0))}
                </div>
                <Progress stats={data.stats?.find((v) => v.revision === h.manifest.revision)} />
              </div>
              <button onClick={() => open({ action: 'restore', row: h, data })}>恢复此版</button>
            </div>
          ))}
        </>
      ) : (
        <>
          <p>
            {latest
              ? '最近发布 · 第 ' + latest.manifest.revision + ' 版 · ' + target(latest)
              : '尚未发布，客户端使用内置规则'}
          </p>
          <p className="caption">
            上次检查 {when(r.attempted)} ·{' '}
            {cfg.check ? '每天 ' + cfg.fetchAt + ' 检查' : '自动检查已关闭'} ·{' '}
            {cfg.weekly ? '每' + days[cfg.day] + ' ' + cfg.publishAt + ' 发布' : '自动发布已暂停'}
            （北京时间）
          </p>
          {latest && <Progress stats={data.stats?.find((v) => v.revision === latest.manifest.revision)} />}
          {(r.fault || r.warning) && (
            <p role="alert" className="warning">
              {r.fault || r.warning}
            </p>
          )}
          {titles.map((name, i) => {
            const item = r.candidate?.[i],
              prev = latest?.manifest.files[i]
            return (
              <div key={name} className="sectionTools">
                <div>
                  <strong>{name}</strong>
                  <div className="caption">
                    {item
                      ? item.count.toLocaleString() +
                        ' 条 · ' +
                        bytes(item.size) +
                        ' · ' +
                        (prev?.digest === item.digest ? '与最近发布一致' : '待发布')
                      : '等待首次检查'}
                  </div>
                </div>
                <button
                  aria-label={name + '详情'}
                  onClick={() => open({ action: 'detail', index: i, data })}
                >
                  详情
                </button>
              </div>
            )
          })}
        </>
      )}
      {modal && m && settings && (
        <Modal
          drawer
          locked={busy}
          close={close}
          title={
            modal.action === 'settings'
              ? '更新设置'
              : modal.action === 'detail'
                ? titles[idx]
                : restore
                  ? '恢复规则库'
                  : '发布规则库'
          }
        >
          {modal.action === 'detail' ? (
            <div className="stack">
              <strong>规则来源</strong>
              <a
                href={m.sources[idx]}
                target="_blank"
                rel="noreferrer"
                style={{ overflowWrap: 'anywhere' }}
              >
                {m.sources[idx]}
              </a>
              <span>最近发布 {m.history[0]?.manifest.files[idx].count ?? '—'} 条</span>
              <span>当前候选 {files?.[idx].count ?? '—'} 条</span>
              <span>上次成功检查 {when(m.state.checked)}</span>
              <small>下载大小 {files ? bytes(files[idx].size) : '—'}</small>
            </div>
          ) : (
            <form
              className="stack"
              onSubmit={submit(async (f) => {
                const scope = { platform: String(f.get('platform')), percent: Number(f.get('percent')) }
                if (modal.action === 'settings') {
                  const values = {
                    ...scope,
                    day: Number(f.get('day')),
                    check: f.has('check'),
                    weekly: f.has('weekly'),
                    notify: f.has('notify'),
                    fetchAt: String(f.get('fetchAt')),
                    publishAt: String(f.get('publishAt')),
                  }
                  if (values.weekly && (!values.check || values.fetchAt >= values.publishAt))
                    return notify('请开启自动检查，并将发布时间设在检查之后', true)
                  await post({ action: 'settings', settings: values }, '更新设置已保存')
                } else
                  await post(
                    {
                      ...scope,
                      action: modal.action,
                      checked: m.state.checked,
                      revision: m.history[0]?.manifest.revision || 0,
                      restore: restore?.manifest.revision,
                      confirm: f.has('confirm'),
                    },
                    '已应用所选版本和发布范围',
                  )
              })}
            >
              {modal.action === 'settings' ? (
                <>
                  {(
                    [
                      ['check', '自动检查更新'],
                      ['weekly', '每周自动发布'],
                      ['notify', '更新异常通知'],
                    ] as const
                  ).map(([key, label]) => (
                    <label className="check" key={key}>
                      <input
                        type="checkbox"
                        role="switch"
                        className="fleetSwitch"
                        name={key}
                        defaultChecked={settings[key]}
                      />
                      {label}
                    </label>
                  ))}
                  <label>
                    每天检查时间（北京时间）
                    <input type="time" name="fetchAt" defaultValue={settings.fetchAt} required />
                  </label>
                  <div className="two">
                    <label>
                      发布日期
                      <select name="day" defaultValue={settings.day}>
                        {days.map((day, i) => (
                          <option key={i} value={i}>
                            {day}
                          </option>
                        ))}
                      </select>
                    </label>
                    <label>
                      发布时间
                      <input type="time" name="publishAt" defaultValue={settings.publishAt} required />
                    </label>
                  </div>
                </>
              ) : (
                <>
                  <strong>
                    {restore
                      ? '使用第 ' + restore.manifest.revision + ' 版内容重新发布'
                      : '候选版本 · ' + when(m.state.checked)}
                  </strong>
                  {files?.map((f, i) => (
                    <span key={i}>
                      {titles[i]} · {f.count.toLocaleString()} 条 · {bytes(f.size)}
                    </span>
                  ))}
                  {!restore && m.state.warning && (
                    <label className="check">
                      <input type="checkbox" name="confirm" required />
                      {m.state.warning}。我已核对并确认发布
                    </label>
                  )}
                  <small>恢复旧版或手动分批发布会暂停每周自动发布。相同内容和范围不会重复发布。</small>
                </>
              )}
              <Scope value={restore || settings} />
              <button disabled={busy} className="primary">
                {modal.action === 'settings' ? '保存设置' : '确认发布'}
              </button>
            </form>
          )}
        </Modal>
      )}
    </Card>
  )
}
