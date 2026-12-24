import { useState } from 'react'
import { Settings2 } from 'lucide-react'
import type { OrderPolicy } from './contracts'
import { Modal, useApp, useLoad, useTask } from './ui'

export function OrderSettings() {
  const [show, open] = useState(false)
  return (
    <>
      <button onClick={() => open(true)}>
        <Settings2 />
        订单设置
      </button>
      {show && <SettingsDialog close={() => open(false)} />}
    </>
  )
}

const endpoint = '/v1/admin/order-policy'
function SettingsDialog({ close }: { close: () => void }) {
  const { data, message } = useLoad<OrderPolicy>(endpoint)
  const { api, notify } = useApp()
  const { busy, submit } = useTask()
  const [changes, edit] = useState<Partial<OrderPolicy>>({})
  const policy = data && { ...data, ...changes }
  return (
    <Modal drawer title="订单设置" close={close} locked={busy}>
      {message ??
        (policy && (
          <form
            className="stack"
            onSubmit={submit(async () => {
              await api.request(endpoint, policy)
              notify('订单设置已保存')
              close()
            })}
          >
            <strong>套餐变更</strong>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.allow_change}
                onChange={(e) => edit({ ...changes, allow_change: e.target.checked })}
              />
              允许有效期内更换套餐
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.downgrade}
                disabled={!policy.allow_change}
                onChange={(e) => edit({ ...changes, downgrade: e.target.checked })}
              />
              允许降级
            </label>
            <p className="muted">
              先比较套餐等级。两款套餐等级都为 0
              时，改用流量额度判断。变更后立即使用新套餐，重新计算有效期和流量。
            </p>
            <strong>旧套餐折抵</strong>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.credit}
                disabled={!policy.allow_change}
                onChange={(e) => edit({ ...changes, credit: e.target.checked })}
              />
              折抵剩余套餐价值
            </label>
            <label>
              当前周期折抵方式
              <select
                value={policy.method}
                disabled={!policy.allow_change || !policy.credit}
                onChange={(e) => edit({ ...changes, method: e.target.value })}
              >
                <option value="combined">剩余时间与流量按较低比例计算</option>
                <option value="time">仅按剩余时间计算</option>
              </select>
            </label>
            <label>
              折抵金额超出新套餐价格时
              <select
                value={policy.surplus}
                disabled={!policy.allow_change || !policy.credit}
                onChange={(e) => edit({ ...changes, surplus: e.target.value })}
              >
                <option value="wallet">差额退回钱包余额</option>
                <option value="cap">仅抵扣本单，差额不退</option>
              </select>
            </label>
            <p className="muted">
              未开始的周期按实际购买金额全额折抵。赠送和流量重置不计入。单个套餐可在定价中关闭变更或折抵。
            </p>
            <strong>续费</strong>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.reset_on_renew}
                onChange={(e) => edit({ ...changes, reset_on_renew: e.target.checked })}
              />
              续费时立即重置流量
            </label>
            <p className="muted">默认只延长到期时间。设置对新订单生效，已提交的订单保留原结算规则。</p>
            <button className="primary" disabled={busy}>
              保存设置
            </button>
          </form>
        ))}
    </Modal>
  )
}
