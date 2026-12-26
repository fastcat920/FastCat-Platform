import { useState } from 'react'
import { Activity, Plus, Trash2 } from 'lucide-react'
import { FormPanel } from './assistant-common'
import { Modal, useApp, useLoad } from './ui'
import { timestamp } from './operators'
const path = '/v1/admin/notifications/monitors'
type Watch = { account: number; region: string; project: string; gtm: boolean }
type Thresholds = {
  offline: number
  path: number
  duration: number
  cpu: number
  ram: number
  disk: number
  rate: number
  certDays: number
  cloudDays: number
}
type Data = {
  settings: { revision: number; config: Thresholds & { watches: Watch[] } }
  accounts: { id: number; name: string; provider: string; enabled: boolean }[]
  active: { kind: string; name: string; id: number; raised: number; recovering: number }[]
}
type Specs = Record<string, { name: string }>
export function MonitorButton({ initial = false }: { initial?: boolean }) {
  const [open, show] = useState(initial)
  const { data } = useLoad<{ specs: Specs }>(open ? '/v1/admin/notifications' : null)
  return (
    <>
      <button onClick={() => show(true)}>
        <Activity />
        告警设置
      </button>
      {open && <MonitorLoad specs={data?.specs || {}} close={() => show(false)} />}
    </>
  )
}
function MonitorLoad({ specs, close }: { specs: Specs; close: () => void }) {
  const { data, message } = useLoad<Data>(path)
  if (!data)
    return (
      <Modal title="告警设置" close={close}>
        {message}
      </Modal>
    )
  return <MonitorEditor data={data} specs={specs} close={close} />
}
function MonitorEditor({ data, specs, close }: { data: Data; specs: Specs; close: () => void }) {
  const { api, notify, reload } = useApp()
  const [watches, set] = useState(data.settings.config.watches)
  const accounts = data.accounts.filter(
    (a) => a.enabled && ['aliyun', 'tencent', 'ucloud'].includes(a.provider),
  )
  function field(key: keyof Thresholds, name: string, min = 1, max = 100) {
    return (
      <label>
        {name}
        <input
          type="number"
          required
          name={key}
          min={min}
          max={max}
          defaultValue={data.settings.config[key]}
        />
      </label>
    )
  }
  function patch(index: number, change: Partial<Watch>) {
    set(watches.map((w, i) => (i === index ? { ...w, ...change } : w)))
  }
  const duplicates = watches.some((w, i) =>
    watches.some(
      (v, j) =>
        i < j &&
        w.account === v.account &&
        w.gtm === v.gtm &&
        w.region === v.region &&
        w.project === v.project,
    ),
  )
  const missing = watches.some((w) => !accounts.find((a) => a.id === w.account))
  return (
    <FormPanel
      title="告警设置"
      close={close}
      disabled={duplicates || missing}
      submit={async (fields) => {
        const config = { ...data.settings.config, watches }
        for (const key of Object.keys(data.settings.config) as (keyof Thresholds | 'watches')[])
          if (key !== 'watches') config[key] = Number(fields.get(key))
        await api.request(path, { revision: data.settings.revision, config })
        notify('告警设置已保存')
        reload()
        close()
      }}
    >
      {!!data.active?.length && (
        <div className="stack">
          <strong>当前告警 · 最近 {data.active.length} 条</strong>
          {data.active.map((a) => (
            <div key={a.id}>
              {a.name} · {a.recovering ? '正在确认恢复' : specs[a.kind]?.name || a.kind}{' '}
              <small>{timestamp(a.raised)}</small>
            </div>
          ))}
        </div>
      )}
      <strong>服务器与节点</strong>
      <div className="noticePair">
        {field('offline', '离线持续秒数', 30, 3600)}
        {field('path', '路径异常持续秒数', 10, 3600)}
      </div>
      <span className="muted">
        有可用路径时只提示部分入口异常。共享落地失效时合并受影响的节点，连续恢复后通知原接收人。
      </span>
      <strong>资源使用</strong>
      <div className="noticePair">
        {field('cpu', 'CPU 使用率 (%)')}
        {field('ram', '内存使用率 (%)')}
        {field('disk', '磁盘使用率 (%)')}
        {field('rate', '上下行任一方向 (Mbps)', 0, 1000000)}
        {field('duration', '连续采样分钟数', 1, 60)}
      </div>
      <span className="muted">
        带宽填 0 关闭该项。每分钟的样本都达到阈值后触发，缺失采样不判定恢复。
      </span>
      <strong>到期提醒</strong>
      <div className="noticePair">
        {field('certDays', '证书提前天数', 1, 90)}
        {field('cloudDays', '云服务器提前天数', 1, 90)}
      </div>
      <span className="muted">证书沿用云资源中的监控目标。同一个 Telegram 群沿用原证书通知。</span>
      <div className="actions">
        <strong>云账号巡检</strong>
        <button
          type="button"
          disabled={watches.length >= 32 || accounts.length === 0}
          onClick={() =>
            set([...watches, { account: accounts[0].id, gtm: false, region: '', project: '' }])
          }
        >
          <Plus />
          添加巡检
        </button>
      </div>
      <span className="muted">
        保存后每 5 分钟只读查询所选云账号。阿里云 GTM
        检查实例配置、地址池及地址。未添加时不会请求云服务。
      </span>
      {!accounts.length && <span className="muted">请先在云资源中启用云账号。</span>}
      {watches.map((w, i) => {
        const a = accounts.find((a) => a.id === w.account)
        return (
          <fieldset className="stack" key={i}>
            <legend>巡检 {i + 1}</legend>
            <div className="noticePair">
              <label>
                云账号
                <select
                  value={w.account}
                  onChange={(e) =>
                    patch(i, { account: Number(e.target.value), gtm: false, region: '', project: '' })
                  }
                >
                  {!a && <option value={w.account}>账号已失效</option>}
                  {accounts.map((c) => (
                    <option value={c.id} key={c.id}>
                      {c.name} · {c.provider}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                资源
                <select
                  value={w.gtm ? 'gtm' : 'instances'}
                  onChange={(e) => patch(i, { gtm: e.target.value === 'gtm', region: '', project: '' })}
                >
                  <option value="instances">云服务器</option>
                  {a?.provider === 'aliyun' && <option value="gtm">GTM</option>}
                </select>
              </label>
              {!w.gtm && (
                <label>
                  地域 ID
                  <input
                    required
                    pattern="[a-z0-9\-]+"
                    maxLength={50}
                    placeholder="cn-hangzhou"
                    value={w.region}
                    onChange={(e) => patch(i, { region: e.target.value.trim() })}
                  />
                </label>
              )}
              {!w.gtm && a?.provider === 'ucloud' && (
                <label>
                  项目 ID（选填）
                  <input
                    maxLength={100}
                    value={w.project}
                    onChange={(e) => patch(i, { project: e.target.value.trim() })}
                  />
                </label>
              )}
            </div>
            <button type="button" onClick={() => set(watches.filter((_, j) => j !== i))}>
              <Trash2 />
              移除巡检
            </button>
          </fieldset>
        )
      })}
      {(duplicates || missing) && (
        <span role="alert">{missing ? '请替换已失效的云账号' : '请移除重复的巡检范围'}</span>
      )}
    </FormPanel>
  )
}
