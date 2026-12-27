import { useState } from 'react'
import { useSpace } from './workspace'
import { NoticeAdmin } from './notice-admin'
import { RefreshCw } from 'lucide-react'
import { AdminTable } from './admin-table'
import { FormPanel } from './assistant-common'
import { Fault } from './api'
import { ListFilter } from './list-tools'
import { timestamp } from './operators'
import { Card, Empty, Modal, field, useApp, useLoad, useTask, useQuery, now } from './ui'
import { dateInput, dateValue } from './calendar'
import { Telegram } from './telegram'
import { MailSettings } from './mail-settings'
import './notifications.css'
import './notification-center.css'

export default function Notifications({
  page,
}: {
  page: 'tgbot' | 'push' | 'mail' | 'noticeRules' | 'noticeTemplates' | 'noticeHistory'
}) {
  const { can, visit } = useSpace()
  if (page === 'noticeRules' || page === 'noticeTemplates' || page === 'noticeHistory')
    return <NoticeAdmin key={page} page={page} />
  return (
    <>
      <div className="noticeChannels" role="group" aria-label="渠道类型">
        {(['tgbot', 'mail', 'push'] as const).filter(can).map((k) => (
          <button key={k} aria-pressed={page === k} onClick={() => visit(k)}>
            {{ tgbot: 'TG Bot', mail: '邮件通知', push: '推送' }[k]}
          </button>
        ))}
        {page === 'tgbot' && can('noticeRules') && <ServiceBot />}
      </div>
      {can('noticeHistory') && (
        <ChannelEvidence channel={page === 'tgbot' ? 'telegram' : page} key={page} />
      )}
      {page === 'mail' ? <MailSettings /> : page === 'push' ? <MobilePush /> : <Telegram />}
    </>
  )
}

type Evidence = {
  test: boolean
  total: number
  accepted: number
  failed: number
  unknown_count: number
  skipped: number
  updated: number
}
function ChannelEvidence({ channel }: { channel: string }) {
  const { visit } = useSpace()
  const day = dateInput(now())
  const from = dateValue(day),
    until = dateValue(day, true)
  const { data, message } = useQuery<Evidence[]>('/v1/admin/notifications/channel-summary', {
    channel,
    from,
    until,
  })
  const business = data?.find((x) => !x.test),
    test = data?.find((x) => x.test)
  const goal = (filter: string) => visit('noticeHistory', { channel, from, until, filter })
  return (
    <div className="channelEvidence">
      <div>
        <strong>今日渠道记录</strong>
        <small>按本地更新时间 · 统一通知中心</small>
      </div>
      {message ?? (
        <>
          <div>
            <span>
              业务 {business?.total || 0} · 已受理 {business?.accepted || 0} · 失败{' '}
              {business?.failed || 0} · 结果未知 {business?.unknown_count || 0} · 已跳过{' '}
              {business?.skipped || 0}
            </span>
            <small>
              {test
                ? '规则测试 ' + test.total + ' 条 · 最近 ' + timestamp(test.updated)
                : '今日暂无规则测试'}
              。受理结果不代表用户已读。
            </small>
          </div>
          <div className="actions">
            <button onClick={() => goal('business')}>查看业务记录</button>
            <button onClick={() => goal('tests')}>查看测试记录</button>
          </div>
        </>
      )}
    </div>
  )
}
const names = {
  staff_apns: '客服 APNs',
  user_apns: '用户 APNs',
  user_fcm: '用户 FCM',
}
const recipients = {
  staff_apns: 'iOS 客服接收会话和业务提醒',
  user_apns: 'iOS 用户接收回复和账号提醒',
  user_fcm: 'Android 用户接收回复和账号提醒',
}
type PushChannel = {
  channel: keyof typeof names
  enabled: boolean
  configured: boolean
  decryptable: boolean
  has_credential: boolean
  revision: number
  source: 'database' | 'environment'
  config: {
    key_id?: string
    team_id?: string
    topic?: string
    project_id?: string
    client_email?: string
  }
  tested_at: number
  test_code: string
  updated: number
}
const base = '/v1/admin/push'
function status(row: PushChannel) {
  if (!row.enabled) return '已停用'
  if (!row.decryptable) return '凭据异常'
  return row.configured ? '已启用' : '未配置'
}
function probeResult(code: string) {
  switch (code) {
    case 'PROVIDER_REACHED':
      return '服务可达'
    case 'CONNECTION_FAILED':
      return '连接失败，请检查服务器网络'
    case 'RATE_LIMITED':
      return '请求过于频繁，请稍后重试'
    case 'PERMISSION_DENIED':
    case 'UNAUTHENTICATED':
    case 'SENDER_ID_MISMATCH':
      return '请检查服务账号及 Firebase 项目权限'
    case 'InvalidProviderToken':
    case 'ExpiredProviderToken':
    case 'TopicDisallowed':
      return '请检查 APNs 密钥和应用标识'
    case 'INVALID_CREDENTIALS':
      return '请检查服务账号或密钥'
    default:
      return '服务拒绝请求，请检查推送配置'
  }
}
function MobilePush() {
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<PushChannel[]>(base)
  const { busy, run } = useTask()
  const [editor, edit] = useState<PushChannel>()
  const [reset, restore] = useState<PushChannel>()
  const [filter, select] = useState('')
  if (!data) return message
  const items = data.filter((row) => !filter || filter === status(row))
  function test(row: PushChannel) {
    run(async () => {
      const result = await api.request<PushChannel>(base + '/' + row.channel + '/test', {
        revision: row.revision,
      })
      notify(
        names[row.channel] + ' · ' + probeResult(result.test_code),
        result.test_code !== 'PROVIDER_REACHED',
      )
      reload()
    })
  }
  return (
    <Card
      title="推送"
      extra={
        <div className="actions">
          <button type="button" onClick={reload}>
            <RefreshCw />
            刷新
          </button>
        </div>
      }
    >
      <ListFilter result={items && '共 ' + items.length + ' 条'}>
        <label>
          通道状态
          <select value={filter} onChange={(e) => select(e.target.value)}>
            <option value="">全部状态</option>
            {['已启用', '已停用', '未配置', '凭据异常'].map((v) => (
              <option key={v}>{v}</option>
            ))}
          </select>
        </label>
      </ListFilter>
      {message}
      {items.length ? (
        <AdminTable
          label="客服消息推送"
          rowKey={(r) => r.channel}
          items={items}
          columns={[
            [
              '推送通道',
              (r) => (
                <>
                  <strong>{names[r.channel]}</strong>
                  <small>{recipients[r.channel]}</small>
                </>
              ),
            ],
            [
              '状态',
              (r) => (
                <span className={'pill' + (r.configured ? ' green' : !r.decryptable ? ' red' : '')}>
                  {status(r)}
                </span>
              ),
            ],
            [
              '应用标识 / 项目',
              (r) => (
                <>{r.channel === 'user_fcm' ? r.config.project_id || '—' : r.config.topic || '—'}</>
              ),
            ],
            [
              '配置来源',
              (r) => (r.source === 'database' ? '面板配置' : r.has_credential ? '环境配置' : '—'),
            ],
            [
              '最近测试',
              (r) =>
                r.tested_at ? (
                  <>
                    <span
                      className={r.test_code === 'PROVIDER_REACHED' ? 'pill green' : 'pill red'}
                      title={probeResult(r.test_code)}
                    >
                      {r.test_code === 'PROVIDER_REACHED' ? '服务可达' : '连接失败'}
                    </span>
                    <small>{timestamp(r.tested_at)}</small>
                  </>
                ) : (
                  '未测试'
                ),
            ],
            [
              '操作',
              (r) => (
                <>
                  <button onClick={() => edit(r)}>配置</button>
                  <button disabled={!r.configured || busy} onClick={() => test(r)}>
                    测试连接
                  </button>
                  {r.source === 'database' && (
                    <button className="danger" onClick={() => restore(r)}>
                      恢复环境配置
                    </button>
                  )}
                </>
              ),
            ],
          ]}
        />
      ) : (
        <Empty>没有符合条件的推送通道</Empty>
      )}
      <p className="caption noticeHint">
        测试连接只验证服务是否可达。无授权设备时，请在客户端登录并允许系统通知，再到「通知规则」模拟发送。
      </p>
      {editor && <PushEditor row={editor} close={() => edit(undefined)} />}
      {reset && (
        <FormPanel
          title="恢复环境配置"
          action="确认恢复"
          destructive
          close={() => restore(undefined)}
          submit={async () => {
            await api.request(base + '/' + reset.channel + '/reset', {
              revision: reset.revision,
              confirmed: true,
            })
            restore(undefined)
            reload()
            notify(names[reset.channel] + ' 已恢复环境配置')
          }}
        >
          <p>
            将移除「{names[reset.channel]}
            」保存在面板中的凭据和设置。若服务器没有配置对应的环境变量，通道将停止推送。
          </p>
        </FormPanel>
      )}
    </Card>
  )
}

function PushEditor({ row, close }: { row: PushChannel; close: () => void }) {
  const { api, notify, reload } = useApp()
  const fcm = row.channel === 'user_fcm'
  const stored = row.source === 'database' && row.has_credential && row.decryptable
  const [enabled, switchOn] = useState(row.configured || (!row.has_credential && row.enabled))
  const [file, choose] = useState<File>()
  const needsKey = enabled && !stored
  async function save(data: FormData) {
    if (file && (!file.size || file.size > (fcm ? 65536 : 16384))) throw new Fault('push_file')
    const credential = file ? await file.text() : ''
    if (needsKey && !credential) throw new Fault('push_missing')
    const config = fcm
      ? {}
      : {
          key_id: field(data, 'key').toUpperCase(),
          team_id: field(data, 'team').toUpperCase(),
          topic: field(data, 'topic'),
        }
    await api.request(base + '/' + row.channel + '/save', {
      enabled,
      credential,
      config,
      revision: row.revision,
    })
    close()
    reload()
    notify(names[row.channel] + ' 配置已保存')
  }
  const required = enabled || !!file
  return (
    <FormPanel title={'配置' + names[row.channel]} close={close} submit={save}>
      <label className="check">
        <input type="checkbox" checked={enabled} onChange={(e) => switchOn(e.target.checked)} />
        启用推送
      </label>
      <p className="caption">
        {recipients[row.channel]}。
        {row.source === 'environment' && row.has_credential
          ? '当前使用服务器环境配置，上传文件后将由面板接管。'
          : ''}
      </p>
      {!row.decryptable && (
        <div className="stale" role="alert">
          无法读取原凭据，请重新上传文件或恢复环境配置。
        </div>
      )}
      {fcm ? (
        <div className="noticeMeta">
          <span>项目 ID</span>
          <strong>{row.config.project_id || '上传文件后自动读取'}</strong>
          <span>服务账号</span>
          <span>{row.config.client_email || '—'}</span>
        </div>
      ) : (
        <>
          <label>
            Key ID
            <input
              name="key"
              defaultValue={row.config.key_id}
              placeholder="10 位密钥标识"
              pattern="[a-zA-Z0-9]{10}"
              maxLength={10}
              required={required}
            />
          </label>
          <label>
            Team ID
            <input
              name="team"
              defaultValue={row.config.team_id}
              placeholder="10 位团队标识"
              pattern="[a-zA-Z0-9]{10}"
              maxLength={10}
              required={required}
            />
          </label>
          <label>
            Bundle ID
            <input
              name="topic"
              defaultValue={row.config.topic}
              placeholder="应用的 Bundle ID"
              maxLength={200}
              required={required}
            />
          </label>
        </>
      )}
      <label>
        {fcm ? 'Firebase 服务账号 JSON' : 'APNs 私钥 .p8'}
        <input
          type="file"
          accept={fcm ? '.json,application/json' : '.p8'}
          required={needsKey}
          onChange={(e) => choose(e.target.files?.[0])}
        />
      </label>
      <div className="caption">
        {stored ? '已保存凭据，留空可继续使用。' : '启用面板配置时需上传凭据。'}文件上限{' '}
        {fcm ? '64 KB' : '16 KB'}，私钥加密保存，提交后无法查看。
      </div>
      {row.tested_at > 0 && (
        <div className="noticeMeta">
          <span>最近测试</span>
          <strong>{probeResult(row.test_code)}</strong>
          <span>测试时间</span>
          <span>{timestamp(row.tested_at)}</span>
        </div>
      )}
      {row.updated > 0 && <small>最近修改 {timestamp(row.updated)}</small>}
    </FormPanel>
  )
}

type BotConfig = {
  bots: { id: number; name: string; enabled: boolean }[]
  current: { id: number; username: string; issue: string; lastOk: number; revision: number }
}
function ServiceBot() {
  const { api, reload, notify } = useApp()
  const [open, show] = useState(false)
  const { data, message } = useLoad<BotConfig>('/v1/admin/notifications/bot')
  return (
    <>
      <button onClick={() => show(true)}>个人绑定设置</button>
      {open &&
        (!data ? (
          <Modal title="个人绑定设置" close={() => show(false)}>
            {message}
          </Modal>
        ) : (
          <FormPanel
            title="个人绑定设置"
            close={() => show(false)}
            submit={async (f) => {
              await api.request('/v1/admin/notifications/bot', {
                id: Number(f.get('serviceBot')),
                revision: data.current.revision,
                confirmed: true,
              })
              notify('绑定设置已更新')
              show(false)
              reload()
            }}
          >
            <label>
              私聊机器人
              <select name="serviceBot" defaultValue={data.current.id}>
                <option value={0}>关闭个人绑定与自助服务</option>
                {data.bots.map((b) => (
                  <option key={b.id} value={b.id} disabled={!b.enabled}>
                    {b.name}
                    {!b.enabled ? '（已停用）' : ''}
                  </option>
                ))}
              </select>
            </label>
            {data.current.id > 0 && (
              <p>
                @{data.current.username} ·{' '}
                {data.current.issue
                  ? '连接异常，请检查渠道和 Webhook'
                  : data.current.lastOk
                    ? '上次同步 ' + timestamp(data.current.lastOk)
                    : '等待同步'}
              </p>
            )}
            <p>
              启用后面板将接收这个机器人的私聊指令。发送 /help
              查看套餐、流量、设备、订单、续费和客服入口。请选择没有其他程序读取消息的专用机器人。已有
              Webhook 时不会覆盖。切换后原绑定暂停，用户可自行解绑后重新绑定。
            </p>
            <label className="noticeChoice">
              <input type="checkbox" required />
              确认更新私聊机器人设置
            </label>
          </FormPanel>
        ))}
    </>
  )
}
