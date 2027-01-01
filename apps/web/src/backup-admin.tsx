import { useState } from 'react'
import { usePageState } from './page-state'
import { AdminTable } from './admin-table'
import { Card, Empty, Line, Modal, bytes, useApp, useLoad, useTask } from './ui'
import { useSpace } from './workspace'
const base = '/v1/admin/backups'
const frequencies: Record<number, string> = {
  1: '每小时',
  3: '每 3 小时',
  6: '每 6 小时',
  12: '每 12 小时',
  24: '每天',
  168: '每周一',
}
type Config = {
  hours?: number
  enabled: boolean
  at: string
  keep: number
  days: number
  targets: string[]
}
type Backup = {
  id: string
  created: number
  source: string
  status: string
  problem: string
  local: boolean
  bytes: number
  digest: string
  targets: string[]
  completed: string[]
}
type Data = {
  config: Config
  version: number
  ready: boolean
  missing?: string[]
  next: number
  drive: boolean
  driveLocal: boolean
  driveEmail: string
  driveExpired: boolean
  driveLast: number
  oauth: boolean
  clientID: string
  callback: string
  transfer: boolean
  cloud: { id: number; name: string; enabled: boolean; provider: string }[]
  aliases: string[]
  recent: { records: Backup[] }
}
// Match the scheduler even when the operator is in a different time zone.
const beijing = new Intl.DateTimeFormat('sv-SE', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const instant = (ms: number) => (ms > 0 ? beijing.format(ms) + '（北京时间）' : '—')
const state: Record<string, string> = {
  done: '已完成',
  queued: '等待执行',
  verify: '等待校验',
  delete: '等待删除',
  retry: '等待重传',
  running: '执行中',
  failed: '异常',
}
const active = (r: Backup) => !['failed', 'done'].includes(r.status)
const cloudStatus = (r: Backup) =>
  !r.targets.length ? '仅本地' : r.completed.length + '/' + r.targets.length + ' 已同步'
export function Backups() {
  const { data: setup } = useLoad<{ enabled: boolean; failed: boolean; snapshot: string }>(
    '/v1/admin/initialization', 15000, true,
  )
  const { api, reload, notify } = useApp(),
    { data: d, message } = useLoad<Data>(base, 10000, true),
    { busy, run, submit } = useTask()
  const [local, showLocal] = useState(false)
  const commandText = 'rclone authorize drive eyJzY29wZSI6ImRyaXZlLmZpbGUifQ'
  const [credentials, configure] = useState(false)
  const [editing, edit] = useState<Data>(),
    [selected, select] = useState(''),
    [confirm, ask] = useState(false)
  const [targets, set] = useState<string[]>([])
  const [enabled, enable] = useState(false)
  if (!d) return <>{message}</>
  const records = d.recent.records,
    r = records.find((x) => x.id === selected),
    pending = records.some(active),
    lastSuccess = records.find((x) => x.status === 'done'),
    driveSelected = d.config.targets.includes('drive')
  const authorize = async () => {
    const res = await api.request<{ url: string }>(base + '/google', {})
    location.assign(res.url)
  }
  const bind = async (id: string, secret: string) => {
    await api.request(base + '/google/credentials', { id, secret })
    configure(false)
    reload()
    if (d.transfer) await authorize()
    else notify('已保存凭据，请安装 rclone 后继续绑定')
  }
  const testDrive = () =>
    run(async () => {
      const result = await api.request<{ status: string; email?: string }>(base + '/google/test', {})
      reload()
      notify(
        result.status === 'ok'
          ? '连接成功 · ' + result.email
          : result.status === 'expired'
            ? 'Google Drive 授权已失效，请重新授权'
            : '暂时无法访问 Google Drive，请检查网络及应用配置',
        result.status !== 'ok',
      )
    })
  const driveBackup = records.find((x) => x.targets.includes('drive'))
  const name = (t: string) =>
    t === 'drive'
      ? 'Google Drive'
      : t.startsWith('cloud:')
        ? (d.cloud.find((a) => a.id === Number(t.split(':')[1]))?.name || '云账号') +
          ' · ' +
          t.split(':').slice(2).join(' / ')
        : t.slice(7)
  function command(action: string, id?: string) {
    return run(async () => {
      await api.request(base, { action, id, version: d?.version })
      notify(action === 'unlink' ? '已断开授权' : '任务已提交')
      select('')
      reload()
    })
  }
  return (
    <div className="stack">
      {message}
      {setup?.enabled && (
        <Card title="首次登录初始化">
          <Line label="临时管理凭据">已停用</Line>
          <Line label="安装目录本地快照">
            {setup.snapshot || (setup.failed ? '备份失败，等待重试' : '等待本机完成备份')}
          </Line>
        </Card>
      )}
      <Card
        title="数据库备份"
        extra={
          <div className="actions">
            <button
              onClick={() => {
                enable(!!d.config.enabled)
                set(d.config.targets)
                edit(d)
              }}
            >
              备份设置
            </button>
            <button
              className="primary"
              disabled={!d.ready || pending || busy}
              onClick={() => command('run')}
            >
              {pending ? '处理中…' : '立即备份'}
            </button>
          </div>
        }
      >
        {!d.ready && (
          <p role="status">
            本地备份未就绪，请检查{d.missing?.join('、') || '私有备份目录、age 加密公钥和 pg_dump'}。
          </p>
        )}
        {records[0] && (
          <Line label="最近备份">
            {instant(records[0].created * 1000)} · {state[records[0].status]} ·{' '}
            {records[0].bytes ? bytes(records[0].bytes) : '—'}
          </Line>
        )}
        {lastSuccess && lastSuccess !== records[0] && (
          <Line label="上次成功">
            {instant(lastSuccess.created * 1000)} · {cloudStatus(lastSuccess)}
          </Line>
        )}
        <Line label="自动备份">
          {d.config.enabled
            ? frequencies[d.config.hours || 24] + ' · 基准时间 ' + d.config.at + '（北京时间）'
            : '未启用'}
        </Line>
        {d.config.enabled && <Line label="下次执行">{instant(d.next * 1000)}</Line>}
        <Line label="存储位置">
          本地保留 {d.config.keep} 份
          {d.config.targets.length
            ? ' · ' + d.config.targets.map(name).join('、') + ' · 云端保留 ' + d.config.days + ' 天'
            : ''}
        </Line>
        <Line label="Google Drive">
          <div className="stack">
            <span>
              {d.driveExpired ? '授权已失效' : d.drive ? '已绑定' : '未绑定'} {d.driveEmail}
            </span>
            {d.drive && (
              <>
                <small>备份目录 · FastCat/Backups</small>
                <small>最近成功备份 · {d.driveLast ? instant(d.driveLast * 1000) : '暂无记录'}</small>
                {driveBackup && (
                  <small>
                    最近任务 ·{' '}
                    {driveBackup.completed.includes('drive') ? '已同步' : state[driveBackup.status]}
                  </small>
                )}
                {!driveSelected && <small>在「备份设置」中勾选 Google Drive 即可上传备份。</small>}
              </>
            )}
            {!d.transfer && <small>请在服务器上安装 rclone 后继续绑定。</small>}
            <div className="actions">
              <button
                className="primary"
                disabled={busy || pending || !d.transfer}
                onClick={() => {
                  if (!d.drive || d.driveLocal) {
                    showLocal(true)
                    return
                  }
                  if (
                    !d.drive ||
                    window.confirm('重新授权后，备份将写入新选择的 Google 账号。确定继续？')
                  )
                    run(authorize)
                }}
              >
                {d.drive ? '重新授权' : '绑定 Google Drive'}
              </button>
              {d.drive && (
                <button disabled={busy} onClick={testDrive}>
                  测试连接
                </button>
              )}
              {d.drive && !driveSelected && (
                <button
                  disabled={busy || pending}
                  onClick={() => {
                    if (
                      window.confirm('解除绑定后将停止访问此账号，已上传的备份仍保留在 Google Drive。')
                    )
                      command('unlink')
                  }}
                >
                  解除绑定
                </button>
              )}
              <button className="link" disabled={busy || pending} onClick={() => configure(true)}>
                高级设置
              </button>
            </div>
            {d.drive && driveSelected && (
              <small>如需断开授权，请先在备份设置中取消 Google Drive 并保存。</small>
            )}
          </div>
        </Line>
      </Card>
      <Card title="备份记录" extra={<button onClick={() => reload()}>刷新</button>}>
        {records.length ? (
          <AdminTable
            label="备份记录"
            items={records}
            rowKey={(x) => x.id}
            columns={[
              [
                '备份时间',
                (x) => (
                  <button
                    className="link"
                    onClick={() => {
                      ask(false)
                      select(x.id)
                    }}
                  >
                    {instant(x.created * 1000)}
                  </button>
                ),
              ],
              ['触发', (x) => x.source],
              ['大小', (x) => (x.bytes ? bytes(x.bytes) : '—')],
              ['本地', (x) => (x.local ? '已保存' : '—')],
              ['云端', cloudStatus],
              ['状态', (x) => <span title={x.problem}>{state[x.status]}</span>],
            ]}
          />
        ) : (
          <Empty>暂无备份记录</Empty>
        )}
      </Card>
      {local && (
        <Modal
          title={d.drive ? '重新授权 Google Drive' : '绑定 Google Drive'}
          locked={busy}
          close={() => showLocal(false)}
        >
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              if (d.drive && !window.confirm('验证成功后将替换原账号，后续备份将写入新账号。继续吗？'))
                return
              const result = await api.request<{ status: string; email?: string }>(
                base + '/google/local',
                { authorization: String(f.get('authorization')).trim(), replace: d.drive },
              )
              if (result.status !== 'ok') {
                notify(
                  result.status === 'invalid'
                    ? '请粘贴完整的 rclone 授权结果，不要粘贴网页地址。'
                    : 'Google Drive 验证失败，请检查服务器网络并重新授权。',
                  true,
                )
                return
              }
              showLocal(false)
              reload()
              notify(
                '已绑定 ' + result.email + (driveSelected ? '' : '，请在备份设置中勾选 Google Drive'),
              )
            })}
          >
            <p>
              1. 在有浏览器的电脑上安装{' '}
              <a href="https://rclone.org/downloads/" target="_blank" rel="noopener noreferrer">
                rclone
              </a>
              ，打开终端运行下方命令。
            </p>
            <input
              readOnly
              aria-label="授权命令"
              value={commandText}
              onFocus={(e) => e.target.select()}
            />
            <button
              type="button"
              onClick={() =>
                run(async () => {
                  await navigator.clipboard.writeText(commandText)
                  notify('命令已复制')
                })
              }
            >
              复制授权命令
            </button>
            <p>2. 在浏览器中登录 Google 并同意授权，然后回到终端，复制两条分隔线之间的内容。</p>
            <label>
              3. 粘贴授权结果
              <input
                type="password"
                name="authorization"
                required
                autoComplete="new-password"
                maxLength={32768}
                placeholder="粘贴终端返回的授权内容"
              />
            </label>
            <small>
              授权结果包含访问凭据，请勿转发。面板加密保存刷新令牌，更换面板域名无需重新授权。
            </small>
            <button disabled={busy} className="primary">
              {busy ? '正在验证…' : '验证并绑定'}
            </button>
          </form>
        </Modal>
      )}
      {credentials && (
        <Modal title="Google Drive 高级设置" locked={busy} close={() => configure(false)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              if (d.drive) return
              await bind(String(f.get('id')).trim(), String(f.get('secret')).trim())
            })}
          >
            <p>
              自定义 OAuth 应用。使用本地授权时可跳过。{' '}
              <a
                href="https://console.cloud.google.com/apis/credentials"
                target="_blank"
                rel="noopener noreferrer"
              >
                Google Cloud 控制台
              </a>{' '}
              启用 Google Drive API，创建 Web 应用类型的 OAuth 客户端，将下方地址添加到已获授权的重定向
              URI。
            </p>
            {d.oauth && !d.drive && (
              <button type="button" disabled={busy || !d.transfer} onClick={() => run(authorize)}>
                使用已配置的 Google 应用授权
              </button>
            )}
            <label>
              回调地址
              <input readOnly value={d.callback} onFocus={(e) => e.target.select()} />
            </label>
            {!d.drive && (
              <>
                <p>
                  只需配置一次。导入 Google 下载的 Web 客户端 JSON 文件即可继续授权，之后直接登录 Google
                  账号。
                </p>
                <label>
                  导入凭据并授权
                  <input
                    type="file"
                    accept=".json,application/json"
                    disabled={busy}
                    onChange={(e) => {
                      const file = e.target.files?.[0]
                      e.target.value = ''
                      if (!file) return
                      run(async () => {
                        let web
                        try {
                          if (file.size > 65536) throw Error()
                          web = JSON.parse(await file.text()).web
                          if (
                            typeof web?.client_id !== 'string' ||
                            typeof web.client_secret !== 'string' ||
                            !web.client_id.trim() ||
                            !web.client_secret.trim()
                          )
                            throw Error()
                        } catch {
                          notify('请选择 Google Web 应用的 OAuth 客户端 JSON 文件', true)
                          return
                        }
                        if (
                          !Array.isArray(web.redirect_uris) ||
                          !web.redirect_uris.includes(d.callback)
                        ) {
                          notify('凭据中未找到上方回调地址，请在 Google Cloud 登记后重新下载', true)
                          return
                        }
                        if (
                          d.oauth &&
                          !window.confirm('使用文件中的凭据替换当前 OAuth 设置并继续授权？')
                        )
                          return
                        await bind(web.client_id, web.client_secret)
                      })
                    }}
                  />
                </label>
              </>
            )}
            <details open={d.drive}>
              <summary>{d.drive ? '应用配置' : '手动填写凭据'}</summary>
              <div className="stack">
                <label>
                  客户端 ID
                  <input
                    name="id"
                    required
                    maxLength={512}
                    readOnly={d.drive}
                    defaultValue={d.clientID}
                  />
                </label>
                {d.drive ? (
                  <p>已绑定 Google 账号。如需更换凭据，请先取消备份目标并断开授权。</p>
                ) : (
                  <>
                    <label>
                      客户端密钥
                      <input
                        type="password"
                        name="secret"
                        required
                        maxLength={1024}
                        autoComplete="new-password"
                        placeholder={d.oauth ? '已配置，更换时请重新填写' : 'Client Secret'}
                      />
                    </label>
                    <small>
                      密钥加密保存，保存后不会显示。请使用对外开放的 HTTPS 面板地址进行授权。
                    </small>
                    <button className="primary" disabled={busy}>
                      保存并授权
                    </button>
                  </>
                )}
              </div>
            </details>
            {!d.transfer && <small>服务器缺少 rclone，安装后才能连接 Google 账号并传输备份。</small>}
          </form>
        </Modal>
      )}
      {editing && (
        <Modal title="备份设置" locked={busy} close={() => edit(undefined)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const config = {
                enabled: f.has('enable'),
                hours: Number(f.get('hours')),
                at: String(f.get('time')),
                keep: Number(f.get('keep')),
                days: Number(f.get('days')),
                targets,
              }
              await api.request(base, { action: 'save', config, version: editing.version })
              notify('备份设置已保存')
              edit(undefined)
              reload()
            })}
          >
            <label className="check">
              <input
                type="checkbox"
                name="enable"
                checked={enabled}
                onChange={(e) => enable(e.target.checked)}
              />
              自动备份
            </label>
            <label>
              备份频率
              <select name="hours" defaultValue={editing.config.hours || 24}>
                {Object.entries(frequencies).map(([value, label]) => (
                  <option value={value} key={value}>
                    {label}
                  </option>
                ))}
              </select>
            </label>
            <label>
              基准时间（北京时间）
              <input type="time" name="time" required defaultValue={editing.config.at} />
              <small>
                按基准时间循环执行。例如选择每 6 小时，基准时间为 03:00，将在每天 03:00、09:00、15:00 和
                21:00 备份。
              </small>
            </label>
            <label>
              本地保留份数
              <input
                type="number"
                min={1}
                max={100}
                required
                name="keep"
                defaultValue={editing.config.keep}
              />
            </label>
            {!enabled && editing.config.enabled && (
              <small>保存后停止自动备份，保留已选目标和历史文件。</small>
            )}
            {enabled && !d.ready && <p role="status">本地备份尚未就绪，请先检查备份环境。</p>}
            <strong>异地备份</strong>
            {!d.transfer && <small>云端上传需要在面板服务器上安装 rclone。</small>}
            {[
              ...new Set([
                ...editing.config.targets,
                ...targets,
                ...(d.drive ? ['drive'] : []),
                ...d.aliases.map((n) => 'remote:' + n),
              ]),
            ].map((t) => (
              <label key={t} className="check">
                <input
                  type="checkbox"
                  checked={targets.includes(t)}
                  disabled={!d.transfer && !editing.config.targets.includes(t)}
                  onChange={(e) =>
                    set(e.target.checked ? [...targets, t] : targets.filter((x) => x !== t))
                  }
                />
                {name(t)}
              </label>
            ))}
            {d.transfer && <CloudPicker d={d} add={(t) => set([...new Set([...targets, t])])} />}
            <label>
              云端保留天数
              <input
                name="days"
                type="number"
                required
                min={1}
                max={3650}
                defaultValue={editing.config.days}
              />
            </label>
            <small>仅清理本系统在同一目标创建的备份。请将 age 私钥和站点配置另行离线保管。</small>
            <button
              className="primary"
              disabled={
                busy ||
                (enabled && !d.ready) ||
                (!d.transfer && targets.some((t) => enabled || !editing.config.targets.includes(t)))
              }
            >
              保存设置
            </button>
          </form>
        </Modal>
      )}
      {r && (
        <Modal title="备份详情" close={() => select('')} locked={busy}>
          <div className="stack">
            <Line label={r.source + '备份'}>{instant(r.created * 1000)}</Line>
            <Line label="状态">{state[r.status]}</Line>
            {r.problem && <p role="alert">{r.problem}</p>}
            {r.digest && <small style={{ overflowWrap: 'anywhere' }}>SHA-256 · {r.digest}</small>}
            {r.targets.map((t) => (
              <Line key={t} label={name(t)}>
                {r.completed.includes(t) ? '已校验' : active(r) ? '待同步' : '未同步'}
              </Line>
            ))}
            {r.local && !active(r) && (
              <>
                <div className="actions">
                  <button
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        await api.downloadBackup(r.id)
                      })
                    }
                  >
                    下载加密文件
                  </button>
                  <button disabled={pending || busy} onClick={() => command('verify', r.id)}>
                    校验本地文件
                  </button>
                  {r.status === 'failed' && r.targets.length > r.completed.length && (
                    <button disabled={pending || busy} onClick={() => command('retry', r.id)}>
                      重传失败目标
                    </button>
                  )}
                </div>
                {records.some((x) => x.id !== r.id && x.local && x.status === 'done') && (
                  <button
                    disabled={pending || busy}
                    onClick={() => (confirm ? command('delete', r.id) : ask(true))}
                  >
                    {confirm ? '确认仅删除本地副本' : '删除本地副本'}
                  </button>
                )}
              </>
            )}
          </div>
        </Modal>
      )}
    </div>
  )
}
function CloudPicker({ d, add }: { d: Data; add: (s: string) => void }) {
  const [acc, choose] = useState(''),
    [region, setRegion] = useState(''),
    [bucket, setBucket] = useState('')
  const accounts = d.cloud.filter((x) => x.enabled && ['aliyun', 'tencent'].includes(x.provider))
  if (!accounts.length) return <small>可在云资源中添加阿里云或腾讯云账号。</small>
  return (
    <fieldset className="stack">
      <legend>添加对象存储</legend>
      <select aria-label="云账号" onChange={(e) => choose(e.target.value)} value={acc}>
        <option value="">选择云账号</option>
        {accounts.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name}
          </option>
        ))}
      </select>
      <input
        aria-label="地域"
        placeholder="地域，例如 cn-hangzhou"
        value={region}
        onChange={(e) => setRegion(e.target.value.trim())}
      />
      <input
        aria-label="存储桶"
        placeholder="Bucket 名称"
        value={bucket}
        onChange={(e) => setBucket(e.target.value.trim())}
      />
      <button
        type="button"
        disabled={!acc || !region || !bucket}
        onClick={() => {
          add(['cloud', acc, region, bucket].join(':'))
          setBucket('')
        }}
      >
        添加目标
      </button>
    </fieldset>
  )
}
type Run = { finished: number; elapsed: number; problem: string }
type Job = Run & {
  name: string
  seconds: number
  started: number
  failures: number
  overdue: boolean
  history: Run[]
}
type JobList = { jobs: Job[]; backupEnabled?: boolean }
const jobsPath = '/v1/admin/system-jobs'
const status = (j: Job) =>
  j.overdue ? '已停滞' : j.started > j.finished ? '执行中' : j.problem ? '失败' : '正常'
const title = (j: Job) =>
  (
    ({
      user: '会员到期与流量',
      offers: '营销活动通知',
      daily: '经营日报',
      'legacy-bot': '旧机器人同步',
      'client-retention': '客户端消息清理',
      desk: '客服超时',
      network: '网络告警',
      certificates: '证书监控',
    }) as Record<string, string>
  )[j.name.replace('通知/', '')] || j.name
export function SystemJobs() {
  const { data, message } = useLoad<JobList>(jobsPath, 10000, true),
    { reload } = useApp()
  const { target } = useSpace()
  const [only, filter] = usePageState('onlyAbnormalJobs', target.filter === 'abnormal'),
    [id, select] = usePageState('selectedJob', '')
  const all = data?.jobs || [],
    bad = all.filter((x) => x.overdue || x.failures),
    job = all.find((x) => x.name === id),
    list = only ? bad : [...bad, ...all.filter((x) => !x.overdue && !x.failures)]
  return (
    <Card
      title="系统任务"
      extra={
        <div className="actions">
          <button onClick={() => filter(!only)}>
            {only ? '查看全部' : '仅异常'} · {only ? all.length : bad.length}
          </button>
          <button onClick={() => reload()}>刷新</button>
        </div>
      }
    >
      {message}
      {data &&
        (list.length ? (
          <AdminTable
            label="系统任务"
            items={list}
            rowKey={(j) => j.name}
            columns={[
              [
                '任务名称',
                (j) => (
                  <button className="link" onClick={() => select(j.name)}>
                    {title(j)}
                  </button>
                ),
              ],
              [
                '周期',
                (j) =>
                  j.name === '数据库备份'
                    ? data.backupEnabled
                      ? '每天'
                      : '自动备份未启用'
                    : j.name === '备份文件维护'
                      ? '按需'
                      : j.seconds % 60
                        ? j.seconds + ' 秒'
                        : j.seconds / 60 + ' 分钟',
              ],
              ['上次完成', (j) => (j.finished ? instant(j.finished) : '—')],
              ['耗时', (j) => (j.finished ? j.elapsed + ' ms' : '—')],
              ['状态', status],
              ['连续失败', (j) => j.failures],
            ]}
          />
        ) : (
          <Empty>{only ? '当前没有异常任务' : '等待首次执行'}</Empty>
        ))}
      {job && (
        <Modal title={title(job)} close={() => select('')}>
          <div className="stack">
            <Line label="最近开始">{instant(job.started)}</Line>
            <Line label="上次完成">{instant(job.finished)}</Line>
            <Line label="状态">{status(job)}</Line>
            {job.problem && <p role="alert">{job.problem}</p>}
            <strong>运行历史</strong>
            <small>保留 14 天内最近 15 条。高频任务只记录异常及恢复。</small>
            {job.history.map((h, i) => (
              <Line key={i} label={instant(h.finished)}>
                {h.problem || '成功'} · {h.elapsed} ms
              </Line>
            ))}
          </div>
        </Modal>
      )}
    </Card>
  )
}
export function JobSummary() {
  const { can, visit } = useSpace()
  const { data } = useLoad<JobList>(can('systemJobs') ? jobsPath : null, 30000)
  const backup = data?.jobs.find((j) => j.name === '数据库备份')
  const abnormal = data?.jobs.filter((x) => x.overdue || x.failures).length ?? 0
  return data ? (
    <div className="actions">
      <button
        className={abnormal ? 'danger' : undefined}
        onClick={() => visit('systemJobs', abnormal ? { filter: 'abnormal' } : undefined)}
      >
        定时任务 · {abnormal} 项异常
      </button>
      {can('backups') && (
        <button onClick={() => visit('backups')}>
          数据库备份 · {data.backupEnabled ? '已开启自动备份' : '自动备份未启用'}
          {backup &&
            !!(backup.finished || backup.started) &&
            ' · ' +
              (backup.started > backup.finished
                ? '执行中'
                : '上次' + status(backup) + ' ' + instant(backup.finished))}
        </button>
      )}
    </div>
  ) : null
}
