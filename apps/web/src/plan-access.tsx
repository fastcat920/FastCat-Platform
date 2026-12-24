import { useState } from 'react'
import type { CatalogItem, PlanCoverage } from './contracts'
import { at, bytes, cycle, Empty, Line, Modal, money, useApp, useLoad, useTask } from './ui'
import { RecordDrawer } from './workspace'

export type Plan = CatalogItem & {
  version: string
  groups: string[]
  users: number
  active_users: number
  line_count: number
  enabled_lines: number
  signup: boolean
}
const enabledLabel = (n: number, total: number) => n + ' / ' + total + ' 条启用'
export function PlanListDetails({
  items,
  current,
  choose,
  edit,
}: {
  items: Plan[]
  current: Plan
  choose: (v?: Plan) => void
  edit: (v: Plan) => void
}) {
  const plan = items.find((p) => p.plan === current.plan) ?? current
  const prices = plan.prices.filter((p) => p.months > 0).sort((a, b) => a.months - b.months)
  const [best] = prices.slice().sort((a, b) => a.amount * b.months - b.amount * a.months)
  return (
    <RecordDrawer items={items} selected={plan} id={(p) => p.plan} choose={choose} title="套餐详情">
      <div className="drawerLead">
        <strong>{plan.name}</strong>
        <small>
          {plan.plan} · {plan.visible ? '在售' : plan.renewable ? '仅续费' : '未上架'}
          {plan.signup ? ' · 注册赠送' : ''}
        </small>
      </div>
      <Line label="流量 / 设备">
        {bytes(plan.quota)} / {plan.devices} 台
      </Line>
      <Line label="当前用户">
        {plan.active_users} 人有效 · 共 {plan.users} 人
      </Line>
      <section>
        <h3>周期定价</h3>
        {prices.length ? (
          <div className="impact">
            <strong>
              {money(prices[0].amount)} / {cycle(prices[0].months)}
            </strong>
            <p>
              最低折合月价 {money(Math.round(best.amount / best.months))} · {cycle(best.months)}共{' '}
              {money(best.amount)}
            </p>
            <small>按原价预览，个人优惠以商店实时试算为准</small>
          </div>
        ) : (
          <Empty>尚未设置可售周期</Empty>
        )}
        {plan.prices.map((p) => (
          <Line key={p.months} label={p.months ? cycle(p.months) : '重置流量'}>
            {money(p.amount)}
            {p.campaign && (
              <small>
                {p.campaign.name} · 至 {at(p.campaign.until)}
              </small>
            )}
          </Line>
        ))}
        <button type="button" onClick={() => edit(plan)}>
          编辑套餐
        </button>
      </section>
      <CoverageEditor plan={plan} />
      <section>
        <h3>变更与折抵</h3>
        <p>
          {[
            plan.block_in ? '禁止转入' : '允许转入',
            plan.block_out ? '禁止转出' : '允许转出',
            plan.no_credit ? '不参与折抵' : '按全局设置折抵',
          ].join(' · ')}
        </p>
      </section>
    </RecordDrawer>
  )
}

export function CoverageEditor({ plan }: { plan: Plan }) {
  const { api, notify, reload } = useApp()
  const path = '/v1/admin/plans/' + plan.plan + '/lines'
  const { data, message } = useLoad<PlanCoverage>(path)
  const { busy, run } = useTask()
  const [draft, set] = useState<{ revision: string; ids: string[] }>()
  const [term, filter] = useState('')
  const [confirm, ask] = useState(false)
  const groups = useLoad<import('./admin-actions').AccessData>('/v1/admin/access-groups')
  const inherited = new Set(
    groups.data?.groups.filter((g) => g.plans.includes(plan.plan)).flatMap((g) => g.lines),
  )
  const lines = data?.lines || []
  const chosen = draft?.ids ?? lines.filter((l) => l.assigned).map((l) => l.id)
  const current = lines.filter((l) => chosen.includes(l.id) || inherited.has(l.id))
  const enabled = current.filter((l) => l.enabled).length
  const added = current.filter((l) => chosen.includes(l.id) && !l.assigned),
    removed = lines.filter((l) => l.assigned && !chosen.includes(l.id))
  const filtered = lines.filter((l) => (l.name + ' ' + l.id).toLowerCase().includes(term.toLowerCase()))
  const protectedPlan = plan.visible || plan.signup || !!plan.active_users
  const stale = draft && data?.revision !== draft.revision
  const change = (ids: string[]) => {
    if (data) set({ revision: data.revision, ids: [...new Set(ids)] })
  }
  const ids = filtered.filter((x) => !x.pending).map((l) => l.id)
  return (
    <section className="stack">
      <h3>线路授权</h3>
      <small>
        {enabledLabel(enabled, current.length)} · {current.filter((l) => l.available).length} 条当前可用
      </small>
      {message}
      {stale && <p role="alert">授权已变化，请放弃草稿后重新选择。</p>}
      {protectedPlan && !enabled && (
        <p role="alert">该套餐在售、用于注册赠送或仍有有效用户，必须先配置替代线路。</p>
      )}
      {lines.length ? (
        <>
          <input
            type="search"
            aria-label="搜索线路"
            placeholder="搜索线路名称或编号"
            onChange={(e) => filter(e.target.value)}
          />
          <div className="actions">
            <button type="button" disabled={busy || !!stale} onClick={() => change([...chosen, ...ids])}>
              全选筛选结果
            </button>
            <button
              type="button"
              disabled={busy || !!stale}
              onClick={() => change(chosen.filter((id) => !ids.includes(id)))}
            >
              取消筛选内授权
            </button>
          </div>
          <div className="checkList lineChecks">
            {filtered.map((l) => (
              <label key={l.id}>
                <input
                  type="checkbox"
                  checked={chosen.includes(l.id)}
                  disabled={l.pending || busy || !!stale}
                  onChange={(e) =>
                    change(e.target.checked ? [...chosen, l.id] : chosen.filter((x) => x !== l.id))
                  }
                />
                <span>
                  {l.name}
                  {inherited.has(l.id) && ' · 权限组已授权'}
                  <small>
                    {l.enabled ? '已启用' : '未启用'} ·{' '}
                    {l.pending ? '正在部署' : l.available ? '当前可用' : '当前不可用'}
                  </small>
                </span>
              </label>
            ))}
          </div>
          {draft && (
            <div className="actions">
              <button type="button" disabled={busy} onClick={() => set(undefined)}>
                放弃草稿
              </button>
              <button
                type="button"
                className="primary"
                disabled={
                  busy || !!stale || !!(protectedPlan && !enabled) || !(added.length + removed.length)
                }
                onClick={() => ask(true)}
              >
                核对授权
              </button>
            </div>
          )}
        </>
      ) : (
        data && <Empty>尚无线路，请先在网络管理创建线路</Empty>
      )}
      {confirm && draft && (
        <Modal title="核对线路授权" close={() => ask(false)} locked={busy}>
          <div className="stack">
            <strong>
              {plan.name} · {plan.active_users} 名有效用户
            </strong>
            <p>
              新增 {added.length} 条 · {added.map((l) => l.name).join('、') || '无'}
            </p>
            <p>
              移除 {removed.length} 条 · {removed.map((l) => l.name).join('、') || '无'}
            </p>
            <button
              type="button"
              className="primary"
              disabled={busy || !!stale || !!(protectedPlan && !enabled)}
              onClick={() =>
                run(async () => {
                  await api.request(path, {
                    revision: draft.revision,
                    add: added.map((l) => l.id),
                    remove: removed.map((l) => l.id),
                  })
                  ask(false)
                  set(undefined)
                  reload()
                  notify('线路授权已保存')
                })
              }
            >
              确认保存
            </button>
          </div>
        </Modal>
      )}
    </section>
  )
}
