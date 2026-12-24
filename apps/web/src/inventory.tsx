import { useState } from 'react'
import type { CostPeriod, HostExpense, Inventory, Machine, ResourceLink } from './contracts'
import { useApp, useLoad, useTask, Modal, Line, cents, field, at } from './ui'

const localTime = (unix: number) => {
  if (!unix) return ''
  const d = new Date(unix * 1000)
  return new Date(d.getTime() - 60000 * d.getTimezoneOffset()).toISOString().slice(0, 16)
}
const date = (s: string) => (s ? Math.floor(new Date(s).getTime() / 1000) : 0)
const fee = (currency: string, value?: number) =>
  value === undefined || value === null ? '未知' : currency + ' ' + (value / 100).toFixed(2)
const sources: Record<string, string> = {
  manual: '手工登记',
  self: '自购主机',
  estimate: '托管报价',
  simulation: '模拟费用',
}
const moneyUnits = ['CNY', 'USD', 'EUR', 'HKD', 'JPY', 'SGD', 'GBP']
const directory = '/v1/admin/cloud/'
export function HostCosts({ host }: { host: Machine }) {
  const { api, reload, notify } = useApp()
  const { busy, submit, run } = useTask()
  const [unlink, confirmUnlink] = useState<ResourceLink>()
  const { data, message } = useLoad<Inventory>(directory + 'inventory')
  const [open, show] = useState(false)
  const rate = data?.expenses.find((x) => x.machine === host.id)
  const { data: costs, message: error } = useLoad<CostPeriod>(directory + 'costs/current')
  const item = costs?.items.find((x) => x.machine === host.id)
  return (
    <div className="stack">
      {message || error}
      {item && (
        <>
          <Line label="每月费用">
            {fee(item.currency, item.amount)} · {sources[item.source]}
          </Line>
          <Line label="到期时间">{item.expires ? at(item.expires) : '未登记'}</Line>
        </>
      )}
      {host.resource ? (
        <>
          <Line label="关联云主机">{host.cloud_account || host.resource}</Line>
          <button
            type="button"
            disabled={busy || !host.resource_revision}
            onClick={() => {
              if (host.resource && host.resource_revision)
                confirmUnlink({ id: host.resource, revision: host.resource_revision, agent: '' })
            }}
          >
            解除云主机关联
          </button>
        </>
      ) : (
        !host.legacy && data && <button onClick={() => show(true)}>登记费用与到期日</button>
      )}
      {unlink && (
        <Modal title="解除云主机关联" locked={busy} close={() => confirmUnlink(undefined)}>
          <div className="stack">
            {host.resource === unlink.id && host.resource_revision === unlink.revision ? (
              <>
                <p>
                  确认解除「{host.name}
                  」与云主机的关联？仅移除面板绑定，云主机继续运行，云厂商仍可能计费。
                </p>
                <button
                  type="button"
                  className="danger"
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await api.request(directory + 'link', unlink)
                      confirmUnlink(undefined)
                      notify('已解除云主机关联')
                      reload()
                    })
                  }
                >
                  确认解除关联
                </button>
              </>
            ) : (
              <p role="alert">关联已变化，请关闭后重新核对。</p>
            )}
            <button type="button" disabled={busy} onClick={() => confirmUnlink(undefined)}>
              取消
            </button>
          </div>
        </Modal>
      )}
      {open && (
        <Modal locked={busy} close={() => show(false)} title="登记费用与到期日">
          <form
            className="stack"
            onSubmit={submit(async (f) => {
              const value = field(f, 'amount')
              const currency = field(f, 'currency')
              const body: Partial<HostExpense> = {
                machine: host.id,
                version: rate?.version || 0,
                monthly: value ? cents(value) : undefined,
                currency,
                expires: date(field(f, 'due')),
              }
              await api.request(directory + 'expenses', body)
              notify('已保存主机费用')
              show(false)
              reload()
            })}
          >
            <strong>{host.name}</strong>
            <label>
              每月费用
              <input
                name="amount"
                inputMode="decimal"
                placeholder="留空表示未知"
                defaultValue={rate?.monthly === undefined ? '' : (rate.monthly / 100).toFixed(2)}
              />
            </label>
            <label>
              币种
              <select name="currency" defaultValue={rate?.currency || 'CNY'}>
                {moneyUnits.map((x) => (
                  <option key={x}>{x}</option>
                ))}
              </select>
            </label>
            <label>
              到期日
              <input type="datetime-local" name="due" defaultValue={localTime(rate?.expires || 0)} />
            </label>
            <button className="primary" disabled={busy}>
              保存费用
            </button>
          </form>
        </Modal>
      )}
    </div>
  )
}
