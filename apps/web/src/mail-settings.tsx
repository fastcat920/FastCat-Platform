import { useState } from 'react'
import { useSpace } from './workspace'
import { Mail, Settings2 } from 'lucide-react'
import { Card, Modal, field, useApp, useLoad, useTask } from './ui'
import { AdminTable } from './admin-table'

const base = '/v1/admin/mail'
const templates = { default: '默认', classic: '经典', ez: '简约', fastcat: 'FastCat' }
type Settings = {
  host: string
  port: number
  encryption: string
  username: string
  from: string
  name: string
  template: keyof typeof templates
  coupon: boolean
  expire: boolean
  traffic: boolean
}
type Channel = {
  revision: number
  enabled: boolean
  settings: Settings
  recipient: string
  fallback: boolean
  has_password: boolean
  tested_at: number
  test_ok: boolean
}

export function MailSettings() {
  const { visit, can } = useSpace()
  const { data, message } = useLoad<Channel>(base)
  const [editing, edit] = useState<Channel>()
  const [testing, test] = useState<Channel>()
  const { api, reload, notify } = useApp()
  const { busy, submit } = useTask()
  if (!data) return message
  const c = data.settings
  const available = data.enabled || data.fallback
  const rows = [
    { name: '账号验证', when: '注册验证、找回密码、修改邮箱', active: available },
    { name: '会员通知', when: '在用户管理中批量发送邮件', active: available },
    { name: '优惠券到账', when: '用户获得新优惠券时', active: data.enabled && c.coupon },
    { name: '套餐到期提醒', when: '到期前 24 小时内提醒一次', active: data.enabled && c.expire },
    {
      name: '流量提醒',
      when: '每周期用量达到 95% 且未用尽时提醒一次',
      active: data.enabled && c.traffic,
    },
  ]
  return (
    <div className="stack">
      <Card
        title="邮件通知"
        extra={
          <div className="operatorActions">
            <button disabled={!data.has_password} onClick={() => test(data)}>
              <Mail />
              发送测试邮件
            </button>
            <button className="primary" onClick={() => edit(data)}>
              <Settings2 />
              邮件设置
            </button>
          </div>
        }
      >
        {message}
        <div className="noticeMeta">
          <span>当前发信方式</span>
          <div>
            <span className={'pill' + (available ? ' green' : '')}>
              {data.enabled
                ? 'SMTP 已启用'
                : data.fallback
                  ? '部署邮件服务'
                  : data.has_password
                    ? 'SMTP 已停用'
                    : '未配置'}
            </span>
          </div>
          {data.has_password && (
            <>
              <span>SMTP 服务器</span>
              <strong>
                {c.host}:{c.port} · {c.encryption === 'ssl' ? 'SSL/TLS' : 'STARTTLS'}
              </strong>
              <span>发件人</span>
              <span>
                {c.name} &lt;{c.from}&gt;
              </span>
              <span>邮件模板</span>
              <span>{templates[c.template]}</span>
              <span>最近测试</span>
              <span>
                {data.tested_at
                  ? (data.test_ok ? '服务器已接收' : '发送失败') +
                    ' · ' +
                    new Date(data.tested_at * 1000).toLocaleString()
                  : '尚未测试'}
              </span>
            </>
          )}
        </div>
        <p className="noticeHint">
          建议先保存并发送测试邮件，确认收件后再启用。注册邮箱验证仍在用户管理中设置。
          {can('members') && (
            <button onClick={() => visit('members', { filter: 'registration' })}>前往注册设置</button>
          )}
        </p>
      </Card>
      <Card title="通知场景">
        <AdminTable
          label="邮件通知场景"
          items={rows}
          rowKey={(r) => r.name}
          columns={[
            ['通知类型', (r) => r.name],
            ['发送条件', (r) => r.when],
            [
              '状态',
              (r) => (
                <span className={'pill' + (r.active ? ' green' : '')}>
                  {r.active ? '可发送' : '未开启'}
                </span>
              ),
            ],
          ]}
        />
      </Card>
      {editing && <Editor channel={editing} close={() => edit(undefined)} />}
      {testing && (
        <Modal drawer title="发送测试邮件" locked={busy} close={() => test(undefined)}>
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              try {
                await api.request(base + '/test', {
                  revision: testing.revision,
                  recipient: field(f, 'recipient'),
                })
                notify('SMTP 服务器已接收，请检查收件箱及垃圾邮件')
                test(undefined)
              } finally {
                reload()
              }
            })}
          >
            <label>
              收件邮箱
              <input
                type="email"
                name="recipient"
                readOnly={!!testing.recipient}
                defaultValue={testing.recipient}
                required
              />
            </label>
            <small>使用已保存的 SMTP 设置发送一封测试邮件，不会自动开启通知。</small>
            <button className="primary" disabled={busy}>
              确认发送
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
function Editor({ channel, close }: { channel: Channel; close: () => void }) {
  const { api, notify, reload } = useApp()
  const { busy, submit } = useTask()
  const c = channel.settings
  const [port, setPort] = useState(String(c.port))
  const [mode, setMode] = useState(c.encryption)
  const [username, setUsername] = useState(c.username || '')
  const [host, setHost] = useState(c.host || '')
  const need =
    !channel.has_password ||
    username !== c.username ||
    host !== c.host ||
    Number(port) !== c.port ||
    mode !== c.encryption
  return (
    <Modal drawer title="邮件设置" locked={busy} close={close}>
      <form
        className="stack"
        autoComplete="off"
        onSubmit={submit(async (f) => {
          await api.request(base + '/save', {
            revision: channel.revision,
            enabled: f.has('enabled'),
            password: String(f.get('password') || ''),
            settings: {
              host,
              port: Number(port),
              encryption: mode,
              username,
              from: field(f, 'from'),
              name: field(f, 'name'),
              template: field(f, 'template'),
              coupon: f.has('coupon'),
              expire: f.has('expire'),
              traffic: f.has('traffic'),
            },
          })
          close()
          reload()
          notify('邮件设置已保存')
        })}
      >
        <label className="check">
          <input type="checkbox" name="enabled" defaultChecked={channel.enabled} />
          启用 SMTP 发信
        </label>
        <small>
          {channel.fallback
            ? '启用后优先使用 SMTP，停用后恢复部署邮件服务。'
            : '停用后将无法发送验证码和会员邮件。'}
        </small>
        <label>
          SMTP 服务器
          <input
            name="host"
            value={host}
            onChange={(e) => setHost(e.target.value)}
            placeholder="smtp.example.com"
            required
          />
        </label>
        <label>
          加密方式
          <select
            name="encryption"
            value={mode}
            onChange={(e) => {
              setMode(e.target.value)
              if (['465', '587'].includes(port)) setPort(e.target.value === 'ssl' ? '465' : '587')
            }}
          >
            <option value="ssl">SSL/TLS · 465</option>
            <option value="tls">STARTTLS · 587</option>
          </select>
        </label>
        <label>
          SMTP 端口
          <input
            name="port"
            type="number"
            min="1"
            max="65535"
            value={port}
            onChange={(e) => setPort(e.target.value)}
            required
          />
        </label>
        <label>
          SMTP 账号
          <input
            name="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            required
          />
        </label>
        <label>
          SMTP 密码或授权码
          <input
            name="password"
            type="password"
            autoComplete="new-password"
            required={need}
            placeholder={need ? '请输入服务商提供的密码或授权码' : '留空保留原授权码'}
          />
        </label>
        <label>
          发件地址
          <input name="from" type="email" required defaultValue={c.from} />
        </label>
        <label>
          发件人名称
          <input name="name" required defaultValue={c.name} />
        </label>
        <label>
          邮件模板
          <select name="template" defaultValue={c.template}>
            {Object.entries(templates).map(([key, name]) => (
              <option key={key} value={key}>
                {name}
              </option>
            ))}
          </select>
        </label>
        <strong>自动通知</strong>
        {(
          [
            ['coupon', '优惠券到账'],
            ['expire', '套餐到期前 24 小时'],
            ['traffic', '流量使用达到 95%'],
          ] as const
        ).map(([key, name]) => (
          <label key={key} className="check">
            <input name={key} type="checkbox" defaultChecked={c[key]} />
            {name}
          </label>
        ))}
        <small>启用提醒后，符合条件的现有用户也会收到邮件。优惠券仅通知新发放的记录。</small>
        <div className="operatorActions">
          <button type="button" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="primary" disabled={busy}>
            保存设置
          </button>
        </div>
      </form>
    </Modal>
  )
}
