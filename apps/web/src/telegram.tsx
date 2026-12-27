import { useState } from 'react'
import { Copy, Plus, RefreshCw } from 'lucide-react'
import { AdminTable } from './admin-table'
import { FormPanel } from './assistant-common'
import { ListFilter, SecondaryActions } from './list-tools'
import { timestamp } from './operators'
import { Card, Empty, field, Modal, useApp, useQuery, useTask } from './ui'

const tg = '/v1/admin/cloud-desk/notify-'
const modes = { channels: '通知渠道', sources: '告警来源', deliveries: '投递记录' }
const statuses = {
  pending: '待发送',
  sending: '发送中',
  sent: '已发送',
  retry: '等待重试',
  failed: '发送失败',
  cancelled: '已取消',
}
const formats = { readable: '易读摘要', original: '原始内容', system: '系统通知' }
type Mode = keyof typeof modes
type Basic = { id: number; name: string; enabled: boolean }
type Channel = Basic & { chat_id: string; thread_id: number | null; has_token: boolean }
type Source = Basic & { format: 'readable' | 'original'; channel_id: number }
type Delivery = {
  id: number
  created_at: number
  source_name: string
  channel_name: string
  channel_id: number
  part_index: number
  part_count: number
  attempts: number
  status: keyof typeof statuses
  error?: string
  next_at: number
  content_mode: keyof typeof formats
}
type Center = { channels: Channel[]; sources: Source[]; deliveries: Delivery[] }
type Dialog =
  | { type: 'channel'; item?: Channel }
  | { type: 'source'; item?: Source }
  | { type: 'access'; id: number; name: string; path: string }
  | { type: 'detail'; job: Delivery & { message: string } }
  | {
      type: 'confirm'
      title: string
      description: string
      action: string
      destructive: boolean
      perform: () => Promise<void>
    }

function Active({ enabled }: { enabled: boolean }) {
  return <span className={enabled ? 'pill green' : 'pill'}>{enabled ? '已启用' : '已停用'}</span>
}
function Result({ job }: { job: Delivery }) {
  const color =
    job.status === 'failed'
      ? ' red'
      : job.status === 'sent'
        ? ' green'
        : job.status === 'retry'
          ? ' warn'
          : ''
  return <span className={'pill noticeStatus' + color}>{statuses[job.status]}</span>
}

export function Telegram() {
  const { api, reload, notify } = useApp()
  const { data, message } = useQuery<Center>(tg + 'center', {})
  const { busy, run } = useTask()
  const [view, choose] = useState<Mode>('channels')
  const [keyword, search] = useState('')
  const [status, filter] = useState('')
  const [dialog, show] = useState<Dialog>()
  if (!data) return message
  const channel = (id: number) => data.channels.find((c) => c.id === id)
  const match = (flag: string, ...terms: (string | number | null)[]) =>
    (!status || flag === status) && terms.join(' ').toLowerCase().includes(keyword.trim().toLowerCase())
  const channels = data.channels.filter((c) => match(String(c.enabled), c.name, c.chat_id, c.thread_id))
  const sources = data.sources.filter((s) =>
    match(String(s.enabled), s.name, channel(s.channel_id)?.name || '', formats[s.format]),
  )
  const deliveries = data.deliveries.filter((j) =>
    match(j.status, j.channel_name, j.source_name, j.id, j.error || ''),
  )
  const reset = () => {
    search('')
    filter('')
  }
  const close = () => show(undefined)
  const done = (text: string, error = false) => {
    close()
    reload()
    notify(text, error)
  }
  function confirm(
    title: string,
    description: string,
    action: string,
    perform: () => Promise<void>,
    destructive = false,
  ) {
    show({ type: 'confirm', title, description, action, perform, destructive })
  }
  function remove(kind: 'channel' | 'source', row: Basic) {
    const name = kind === 'channel' ? '通知渠道' : '告警来源'
    confirm(
      '删除' + name,
      '确定删除「' +
        row.name +
        '」吗？' +
        (kind === 'source' ? '删除后对应的回调地址将失效。' : '请先解除证书监控和告警来源的关联。'),
      '确认删除',
      async () => {
        await api.request(tg + kind + '-delete', { id: row.id, confirmed: true })
        done(name + '已删除')
      },
      true,
    )
  }
  async function access(id: number, name: string) {
    const path = await api.request<string>(tg + 'source-access', { id })
    show({ type: 'access', id, name, path })
  }
  function rotate(s: Source) {
    confirm(
      '重置密钥',
      '「' + s.name + '」的旧回调地址会立即失效。请把新地址更新到阿里云告警配置中。',
      '确认重置',
      async () => {
        await api.request(tg + 'source-rotate', { id: s.id, confirmed: true })
        done('原回调地址已失效')
        await access(s.id, s.name)
      },
      true,
    )
  }
  function verify(c: Channel) {
    run(async () => {
      const bot = await api.request<{ username: string }>(tg + 'verify', { id: c.id })
      notify('机器人验证成功 · @' + bot.username)
    })
  }
  function send(action: 'test' | 'retry', id: number, name: string) {
    const test = action === 'test'
    confirm(
      test ? '测试发送' : '重试投递',
      test
        ? '将向「' + name + '」发送一条 Telegram 测试消息。'
        : '将向「' + name + '」再次投递此消息，已送达的分段会跳过。',
      test ? '发送测试消息' : '确认重试',
      async () => {
        const j = await api.request<Delivery>(tg + action, { id })
        done(
          statuses[j.status] + (j.error ? ' · ' + j.error : ''),
          j.status === 'failed' || j.status === 'retry',
        )
      },
    )
  }
  function process() {
    confirm(
      '处理待发送消息',
      '将立即处理最多 5 条已到发送时间的 Telegram 消息。',
      '开始处理',
      async () => {
        const n = await api.request<number>(tg + 'process', {})
        done('已处理 ' + n + ' 条消息')
      },
    )
  }
  function detail(j: Delivery) {
    run(async () =>
      show({
        type: 'detail',
        job: await api.request<Delivery & { message: string }>(tg + 'detail', { id: j.id }),
      }),
    )
  }
  async function saveChannel(form: FormData) {
    if (dialog?.type !== 'channel') return
    await api.request(tg + 'channel-save', {
      id: dialog.item?.id,
      name: field(form, 'name'),
      chat_id: field(form, 'chat_id'),
      thread_id: field(form, 'thread_id'),
      token: field(form, 'token'),
      enabled: form.has('enabled'),
    })
    done('通知渠道已保存')
  }
  async function saveSource(form: FormData) {
    if (dialog?.type !== 'source') return
    const name = field(form, 'name')
    const id = await api.request<number>(tg + 'source-save', {
      id: dialog.item?.id,
      name,
      channel_id: Number(field(form, 'channel_id')),
      format: field(form, 'format'),
      enabled: form.has('enabled'),
    })
    done('告警来源已保存')
    if (!dialog.item) await access(id, name)
  }
  return (
    <Card
      title="TG Bot"
      extra={
        <div className="actions">
          <SecondaryActions>
            <button type="button" disabled={busy} onClick={reload}>
              <RefreshCw />
              刷新
            </button>
          </SecondaryActions>
          {view === 'channels' && (
            <button className="primary" onClick={() => show({ type: 'channel' })}>
              <Plus />
              新增渠道
            </button>
          )}
          {view === 'sources' &&
            (data.channels.length ? (
              <button className="primary" onClick={() => show({ type: 'source' })}>
                <Plus />
                添加阿里云告警
              </button>
            ) : (
              <button className="primary" onClick={() => show({ type: 'channel' })}>
                <Plus />
                新增渠道
              </button>
            ))}
          {view === 'deliveries' && (
            <button
              className="primary"
              disabled={!data.deliveries.some((j) => ['retry', 'pending', 'sending'].includes(j.status))}
              onClick={process}
            >
              处理待发送消息
            </button>
          )}
        </div>
      }
    >
      <ListFilter result={'共 ' + { channels, sources, deliveries }[view].length + ' 条'} key={view}>
        <div className="stack">
          <label>
            关键词
            <input
              type="search"
              value={keyword}
              onChange={(e) => search(e.target.value)}
              placeholder={view === 'channels' ? '名称、Chat ID 或话题 ID' : '告警来源或通知渠道'}
            />
          </label>
          <label>
            状态
            <select value={status} onChange={(e) => filter(e.target.value)}>
              <option value="">全部状态</option>
              {Object.entries(
                view === 'deliveries' ? statuses : { true: '已启用', false: '已停用' },
              ).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <button type="button" onClick={reset}>
            重置
          </button>
        </div>
      </ListFilter>
      <div className="noticeViews" role="group" aria-label="Telegram 通知管理">
        {(Object.keys(modes) as Mode[]).map((v) => (
          <button
            key={v}
            type="button"
            aria-pressed={v === view}
            onClick={() => {
              choose(v)
              reset()
            }}
          >
            {modes[v]}
            <span>{data[v].length}</span>
          </button>
        ))}
      </div>
      {message}
      {view === 'channels' &&
        (channels.length ? (
          <AdminTable
            label="通知渠道"
            items={channels}
            rowKey={(r) => String(r.id)}
            columns={[
              [
                '渠道名称',
                (r) => (
                  <>
                    <strong>{r.name}</strong>
                    <small className="noticeCompact">{r.chat_id}</small>
                  </>
                ),
              ],
              ['Chat ID', (r) => r.chat_id],
              ['话题 ID', (r) => r.thread_id || '—'],
              ['告警来源', (r) => data.sources.filter((s) => s.channel_id === r.id).length],
              ['状态', (r) => <Active enabled={r.enabled} />],
              [
                '操作',
                (r) => (
                  <>
                    <button onClick={() => show({ type: 'channel', item: r })}>编辑</button>
                    <button disabled={busy} onClick={() => verify(r)}>
                      验证机器人
                    </button>
                    <button disabled={!r.enabled || busy} onClick={() => send('test', r.id, r.name)}>
                      测试发送
                    </button>
                    <button className="danger" onClick={() => remove('channel', r)}>
                      删除
                    </button>
                  </>
                ),
              ],
            ]}
          />
        ) : (
          <Empty>
            {data.channels.length
              ? '没有符合条件的渠道'
              : '添加 Telegram 机器人和接收群组，用于接收阿里云告警和证书到期提醒。'}
          </Empty>
        ))}
      {view === 'sources' &&
        (sources.length ? (
          <AdminTable
            label="告警来源"
            items={sources}
            rowKey={(r) => String(r.id)}
            columns={[
              [
                '来源名称',
                (r) => (
                  <>
                    <strong>{r.name}</strong>
                    <small className="noticeCompact">{channel(r.channel_id)?.name}</small>
                  </>
                ),
              ],
              ['来源类型', () => '阿里云 GTM'],
              [
                '通知渠道',
                (r) => (
                  <>
                    {channel(r.channel_id)?.name || '—'}
                    {!channel(r.channel_id)?.enabled && <small>渠道已停用</small>}
                  </>
                ),
              ],
              ['通知格式', (r) => formats[r.format]],
              ['状态', (r) => <Active enabled={r.enabled} />],
              [
                '操作',
                (r) => (
                  <>
                    <button onClick={() => show({ type: 'source', item: r })}>编辑</button>
                    <button disabled={busy} onClick={() => run(() => access(r.id, r.name))}>
                      接入信息
                    </button>
                    <button onClick={() => rotate(r)}>重置密钥</button>
                    <button className="danger" onClick={() => remove('source', r)}>
                      删除
                    </button>
                  </>
                ),
              ],
            ]}
          />
        ) : (
          <Empty>
            {data.sources.length
              ? '没有符合条件的来源'
              : data.channels.length
                ? '添加告警来源后，将生成专属回调地址，用于接收地址和地址池的故障与恢复事件。'
                : '请先新增 Telegram 通知渠道，再添加阿里云告警。'}
          </Empty>
        ))}
      {view === 'deliveries' &&
        (deliveries.length ? (
          <AdminTable
            label="投递记录"
            items={deliveries}
            rowKey={(j) => String(j.id)}
            columns={[
              [
                '提交时间',
                (j) => (
                  <>
                    <span className="noticeStatus">{timestamp(j.created_at)}</span>
                    <small className="noticeCompact">
                      {j.source_name} · {j.channel_name}
                    </small>
                  </>
                ),
              ],
              ['消息来源', (j) => j.source_name],
              ['通知渠道', (j) => j.channel_name],
              ['状态', (j) => <Result job={j} />],
              ['尝试次数', (j) => j.attempts],
              [
                '操作',
                (j) => (
                  <>
                    <button disabled={busy} onClick={() => detail(j)}>
                      详情
                    </button>
                    {['failed', 'retry'].includes(j.status) && (
                      <button onClick={() => send('retry', j.id, j.channel_name)}>重试</button>
                    )}
                  </>
                ),
              ],
            ]}
          />
        ) : (
          <Empty>{data.deliveries.length ? '没有符合条件的记录' : '暂无投递记录'}</Empty>
        ))}
      {dialog?.type === 'channel' && (
        <FormPanel title={dialog.item ? '编辑通知渠道' : '新增渠道'} close={close} submit={saveChannel}>
          <label>
            渠道名称
            <input
              name="name"
              maxLength={80}
              defaultValue={dialog.item?.name}
              required
              placeholder="例如，运维告警群"
            />
          </label>
          <label>
            Bot Token
            <input
              name="token"
              type="password"
              maxLength={200}
              autoComplete="new-password"
              required={!dialog.item?.has_token}
              placeholder={dialog.item?.has_token ? '留空保留原 Token' : '填写 BotFather 提供的 Token'}
            />
          </label>
          <label>
            Chat ID
            <input
              name="chat_id"
              required
              defaultValue={dialog.item?.chat_id}
              maxLength={100}
              placeholder="群组 ID 或 @频道名"
            />
          </label>
          <label>
            话题 ID
            <input
              type="number"
              name="thread_id"
              min={1}
              step={1}
              defaultValue={dialog.item?.thread_id ?? ''}
              placeholder="可选，仅论坛话题需要填写"
            />
          </label>
          <label className="check">
            <input type="checkbox" name="enabled" defaultChecked={dialog.item?.enabled ?? true} />
            启用渠道
          </label>
          <small>请先将机器人加入目标群组并授予发言权限。停用渠道将取消尚未发送的通知。</small>
        </FormPanel>
      )}
      {dialog?.type === 'source' && (
        <FormPanel
          title={dialog.item ? '编辑告警来源' : '添加阿里云告警'}
          close={close}
          submit={saveSource}
        >
          <label>
            来源名称
            <input
              name="name"
              required
              maxLength={80}
              defaultValue={dialog.item?.name}
              placeholder="例如，亚太 GTM"
            />
          </label>
          <label>
            通知渠道
            <select
              name="channel_id"
              required
              defaultValue={dialog.item?.channel_id || data.channels.find((c) => c.enabled)?.id}
            >
              {data.channels.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                  {!c.enabled ? '（已停用）' : ''}
                </option>
              ))}
            </select>
          </label>
          <label>
            通知格式
            <select name="format" defaultValue={dialog.item?.format || 'readable'}>
              <option value="readable">易读摘要</option>
              <option value="original">原始内容</option>
            </select>
          </label>
          <label className="check">
            <input type="checkbox" name="enabled" defaultChecked={dialog.item?.enabled ?? true} />
            启用来源
          </label>
          <small>每个告警来源使用独立的回调地址。停用后将停止接收回调并取消等待中的投递。</small>
        </FormPanel>
      )}
      {dialog?.type === 'access' && <Access name={dialog.name} path={dialog.path} close={close} />}
      {dialog?.type === 'confirm' && (
        <FormPanel
          title={dialog.title}
          close={close}
          submit={dialog.perform}
          action={dialog.action}
          destructive={dialog.destructive}
        >
          <p>{dialog.description}</p>
        </FormPanel>
      )}
      {dialog?.type === 'detail' && <DeliveryDetail job={dialog.job} close={close} />}
    </Card>
  )
}

function Access({ name, path, close }: { name: string; path: string; close: () => void }) {
  const { notify } = useApp()
  const url = new URL(path, window.location.origin)
  async function copy() {
    try {
      await navigator.clipboard.writeText(url.href)
      notify('回调地址已复制')
    } catch {
      notify('浏览器无法访问剪贴板，请手动复制回调地址', true)
    }
  }
  return (
    <Modal title="接入信息" close={close} drawer>
      <div className="stack">
        <strong>{name}</strong>
        <label>
          Webhook 回调地址
          <textarea
            className="noticeAddress"
            readOnly
            value={url.href}
            onFocus={(e) => e.target.select()}
          />
        </label>
        <button type="button" className="primary" onClick={copy}>
          <Copy />
          复制回调地址
        </button>
        {(url.protocol !== 'https:' || ['127.0.0.1', 'localhost', '[::1]'].includes(url.hostname)) && (
          <p className="stale">当前地址仅适合本地测试。接入阿里云前请使用公网 HTTPS 域名。</p>
        )}
        <p className="caption">
          在阿里云告警通知中选择 Webhook，填写上方地址，使用 POST 提交 JSON
          或表单。地址包含密钥，请勿公开。
        </p>
      </div>
    </Modal>
  )
}
function DeliveryDetail({ job, close }: { job: Delivery & { message: string }; close: () => void }) {
  return (
    <Modal title="投递详情" close={close} drawer>
      <div className="stack">
        <div className="noticeMeta">
          <span>消息来源</span>
          <strong>{job.source_name}</strong>
          <span>通知渠道</span>
          <span>{job.channel_name}</span>
          <span>提交时间</span>
          <span>{timestamp(job.created_at)}</span>
          <span>投递状态</span>
          <span>
            <Result job={job} />
          </span>
          <span>通知格式</span>
          <span>{formats[job.content_mode] || '系统通知'}</span>
          <span>已发分段</span>
          <span>
            {job.part_index || 0} / {job.part_count || 1}
          </span>
          <span>尝试次数</span>
          <span>{job.attempts}</span>
          {job.status === 'retry' && (
            <>
              <span>下次重试</span>
              <span>{timestamp(job.next_at)}</span>
            </>
          )}
        </div>
        {job.error && <p className="stale">{job.error}</p>}
        <h3>通知正文</h3>
        <pre className="noticeBody">{job.message}</pre>
      </div>
    </Modal>
  )
}
