import { useState } from 'react'
import { Card, Modal, useApp, useTask, useLoad } from './ui'
const endpoint = '/v1/admin/client-features'
type Flags = {
  links: { site?: string; privacy?: string; terms?: string }
  revision: number
  support: boolean
  store: boolean
  invite: boolean
  latency: string
}
export function ClientFeatures({ marketing = false }: { marketing?: boolean }) {
  const { api, reload, notify } = useApp()
  const allowed = api.staff?.role === 'manager'
  const { data, message } = useLoad<Flags>(allowed ? endpoint : null)
  const [draft, set] = useState<Flags>()
  const { submit, busy } = useTask()
  if (!allowed) return null
  if (!data) return message
  const action = (
    <button onClick={() => set(data)}>{marketing ? '客户端邀请入口' : '设置客户端功能'}</button>
  )
  return (
    <>
      {marketing ? (
        action
      ) : (
        <Card title="客户端功能" extra={action}>
          <div className="actions">
            {['在线客服', '商店', '邀请'].map((label, i) => (
              <span key={label}>
                {label}　{[data.support, data.store, data.invite][i] ? '已开启' : '已关闭'}
              </span>
            ))}
            <span>
              延迟　
              {data.latency === 'icon' ? '图标' : data.latency === 'number' ? '毫秒' : '跟随签名配置'}
            </span>
          </div>
          <p className="caption">
            注册跟随用户管理中的注册设置，邀请入口在营销推广的邀请返佣中调整。支持面板开关的客户端将在下次同步时生效。
          </p>
        </Card>
      )}
      {draft && (
        <Modal
          drawer
          title={marketing ? '客户端邀请入口' : '客户端功能设置'}
          close={() => set(undefined)}
          locked={busy}
        >
          <form
            className="stack"
            onSubmit={submit(async () => {
              const { revision, support, store, latency, invite } = draft
              await api.request(
                endpoint,
                marketing
                  ? { revision, invite }
                  : { revision, support, store, latency, links: draft.links },
              )
              set(undefined)
              reload()
              notify('客户端功能已保存')
            })}
          >
            {(marketing ? (['invite'] as const) : (['support', 'store'] as const)).map((k) => (
              <label className="check" key={k}>
                <input
                  type="checkbox"
                  role="switch"
                  className="fleetSwitch"
                  checked={draft[k]}
                  onChange={(e) => set({ ...draft, [k]: e.target.checked })}
                />
                {{ invite: '显示邀请入口', support: '在线客服', store: '显示商店入口' }[k]}
              </label>
            ))}
            {!marketing &&
              (['site', 'privacy', 'terms'] as const).map((k) => (
                <label key={k}>
                  {{ site: '官网地址', privacy: '隐私政策地址', terms: '用户协议地址' }[k]}
                  <input
                    type="url"
                    pattern="https://.*"
                    placeholder="https://"
                    value={draft.links?.[k] || ''}
                    onChange={(e) => set({ ...draft, links: { ...draft.links, [k]: e.target.value } })}
                  />
                </label>
              ))}
            {!marketing && (
              <small>
                隐私政策和用户协议与官网页脚共用。保存后刷新官网即可生效，留空则隐藏对应链接。
              </small>
            )}
            {!marketing && (
              <label>
                节点延迟显示
                <select
                  value={draft.latency}
                  onChange={(e) => set({ ...draft, latency: e.target.value })}
                >
                  <option value="">跟随签名配置</option>
                  <option value="number">毫秒</option>
                  <option value="icon">图标</option>
                </select>
              </label>
            )}
            <small>
              {marketing
                ? '仅调整客户端邀请入口，不影响邀请码、返佣结算和提现。'
                : '商店开关控制主导航入口，不影响订单及已有套餐权益。客服开关控制新版客户端的客服入口和会话请求，网页客服独立运行。'}
            </small>
            <button className="primary" disabled={busy}>
              保存
            </button>
          </form>
        </Modal>
      )}
    </>
  )
}
