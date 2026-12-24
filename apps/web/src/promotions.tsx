import { useState } from 'react'
import { Plus } from 'lucide-react'
import type { PromotionRow, Promotion, Price, CatalogItem } from './contracts'
import { CampaignForm } from './business'
import { useApp, useTask, useLoad, Modal, at, now, field, money } from './ui'
import {
  TrialButton,
  BonusFields,
  readBonus,
  MarketingList,
  ScopeFields,
  DiscountFields,
  discountText,
  scopeText,
  readScope,
  readDiscount,
  bonusText,
  localTime,
  instant,
} from './marketing'
import { useSpace } from './workspace'
import { Fault } from './api'
type Item = PromotionRow & { legacy?: { plan: CatalogItem; price: Price } }
const endpoint = '/v1/admin/promotions'
const targets: Record<string, string> = {
  all: '全部用户',
  new: '未付费用户',
  active: '有效套餐用户',
  lapsed: '已过期付费用户',
}
const state = (x: Item) =>
  x.until <= now() ? '已结束' : !x.enabled ? '已暂停' : x.from > now() ? '待生效' : '进行中'
const benefit = (x: Item) =>
  [discountText(x.discount), bonusText(x.bonus) && '赠 ' + bonusText(x.bonus)]
    .filter(Boolean)
    .join(' · ')
export function Promotions() {
  const { notify, reload, api } = useApp(),
    { run, busy } = useTask(),
    { visit } = useSpace()
  const list = useLoad<PromotionRow[]>(endpoint, 60000),
    catalog = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [draft, edit] = useState<{ row?: Item; copy?: boolean }>()
  const close = () => edit(undefined)
  const legacy: Item[] = []
  for (const plan of catalog.data || [])
    for (const price of plan.prices || []) {
      if (price.campaign)
        legacy.push({
          ...price.campaign,
          id: -(legacy.length + 1),
          revision: 0,
          scope: { plans: [plan.plan], periods: [price.months] },
          enabled: true,
          priority: 0,
          per_user: 0,
          bonus: {},
          paid: 0,
          pending: 0,
          net: 0,
          participants: 0,
          discounted: 0,
          legacy: { plan, price },
        })
    }
  function toggle({ pending, paid, participants, net, discounted, legacy, ...x }: Item) {
    run(async () => {
      await api.request(endpoint, { ...x, enabled: !x.enabled })
      notify(x.enabled ? '已暂停，待支付订单保留原优惠' : '活动已启用')
      reload()
    })
  }
  return (
    <>
      <MarketingList<Item>
        title="优惠活动"
        items={list.data ? [...list.data, ...legacy] : undefined}
        rowKey={(x) => String(x.id)}
        fields={{
          name: ['活动名称', 'text'],
          status: ['状态', { 待生效: '待生效', 进行中: '进行中', 已暂停: '已暂停', 已结束: '已结束' }],
          target: ['参与人群', targets],
          scope: ['适用范围', 'text'],
          discount: ['活动内容', 'text'],
          id: ['ID', 'number'],
          from: ['开始时间', 'date'],
          until: ['截止时间', 'date'],
        }}
        values={(x) => ({
          name: x.name,
          status: state(x),
          target: x.scope.audience || 'all',
          scope: scopeText(x.scope, catalog.data),
          discount: benefit(x),
          id: x.id,
          from: x.from,
          until: x.until,
        })}
        empty="暂无优惠活动。可按套餐、周期和订单类型设置折扣或买赠。"
        extra={
          <>
            <TrialButton />
            <button className="primary" onClick={() => edit({})}>
              <Plus size={16} />
              创建活动
            </button>
          </>
        }
        columns={[
          ['ID', (x) => (x.legacy ? '—' : x.id)],
          [
            '活动名称',
            (x) => (
              <>
                <button className="marketLink" onClick={() => edit({ row: x })}>
                  {x.name}
                </button>
                <small>{x.legacy ? '原套餐活动' : '优先级 ' + x.priority}</small>
              </>
            ),
          ],
          ['优惠内容', benefit],
          [
            '适用范围',
            (x) => (
              <>
                {scopeText(x.scope, catalog.data)}
                <small>
                  {targets[x.scope.audience || 'all']}
                  {x.scope.upgrade_only ? ' · 仅升级' : ''}
                </small>
              </>
            ),
          ],
          [
            '有效期',
            (x) => (
              <>
                {at(x.from)}
                <small>至 {at(x.until)}</small>
              </>
            ),
          ],
          [
            '已完成订单',
            (x) =>
              x.legacy ? (
                '—'
              ) : (
                <>
                  <button className="marketLink" onClick={() => visit('orders', { promotion: x.id })}>
                    {x.paid} 笔
                  </button>
                  <small>
                    {x.participants} 人 · 待付 {x.pending}
                  </small>
                </>
              ),
          ],
          [
            '成交净额',
            (x) =>
              x.legacy ? (
                '—'
              ) : (
                <>
                  {money(x.net)}
                  <small>活动让利 {money(x.discounted)}</small>
                </>
              ),
          ],
          [
            '状态',
            (x) => (
              <span className={'recordBadge ' + (state(x) === '进行中' ? 'good' : '')}>{state(x)}</span>
            ),
          ],
          [
            '操作',
            (x) => (
              <>
                <button onClick={() => edit({ row: x })}>编辑活动</button>
                {!x.legacy && (
                  <button onClick={() => visit('orders', { promotion: x.id })}>查看订单</button>
                )}
                {!x.legacy && x.until > now() && (
                  <button disabled={busy} onClick={() => toggle(x)}>
                    {x.enabled ? '暂停活动' : '启用活动'}
                  </button>
                )}
                {!x.scope.periods?.includes(0) && (
                  <button onClick={() => edit({ row: x, copy: true })}>复制活动</button>
                )}
              </>
            ),
          ],
        ]}
      >
        {list.message}
        {catalog.message}
      </MarketingList>
      {draft &&
        (draft.row?.legacy && !draft.copy ? (
          <CampaignForm item={draft.row.legacy} plans={catalog.data || []} close={close} />
        ) : (
          <Editor value={draft.row} copy={draft.copy} close={close} />
        ))}
    </>
  )
}
function Editor({ value: x, copy, close }: { value?: Item; copy?: boolean; close: () => void }) {
  const { api, notify, reload } = useApp(),
    { busy, submit } = useTask()
  const [target, set] = useState(x?.scope.audience || 'all')
  const editing = x && !copy
  const [upgrade, choose] = useState(!!x?.scope.upgrade_only)
  const [active, start] = useState(x && !copy ? x.enabled : true)
  return (
    <Modal title={copy ? '复制活动' : x ? '编辑活动' : '创建活动'} locked={busy} close={close} drawer>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const discount = readDiscount(f),
            bonus = readBonus(f),
            scope = readScope(f)
          if (discount.type === 'gift' && !bonusText(bonus)) {
            notify('仅赠送权益时，请填写赠送的时长或流量', true)
            return
          }
          if (upgrade && scope.kinds.some((k) => k !== 'change')) {
            notify('升级活动只适用于变更订单，请取消其他订单类型', true)
            return
          }
          const p: Promotion = {
            id: editing ? x.id : 0,
            revision: editing ? x.revision : 0,
            name: field(f, 'name'),
            priority: Number(field(f, 'priority')),
            per_user: Number(field(f, 'count')),
            from: instant(field(f, 'from')),
            until: instant(field(f, 'until')),
            discount,
            bonus,
            enabled: active,
            scope: {
              ...scope,
              kinds: upgrade ? ['change'] : scope.kinds,
              audience: target,
              lapsed_days: Number(field(f, 'lapsed')),
              upgrade_only: upgrade,
            },
            allow_coupon: f.has('coupon'),
            allow_member: f.has('member'),
            show_home: f.has('home'),
            notify: f.has('notify'),
            summary: field(f, 'summary'),
          }
          if (p.from >= p.until) throw new Fault('invalid_input')
          await api.request(endpoint, p)
          notify(!active ? '活动已保存，当前暂停' : p.from > now() ? '活动已排期' : '活动已保存')
          reload()
          close()
        })}
      >
        <fieldset disabled={busy} className="marketFields">
          <label>
            活动名称
            <input
              name="name"
              required
              maxLength={64}
              placeholder="如 新用户季付送 7 天"
              defaultValue={x ? x.name + (copy ? ' 副本' : '') : ''}
            />
          </label>
          <div className="marketColumns">
            <label>
              开始时间
              <input
                required
                name="from"
                type="datetime-local"
                defaultValue={localTime(editing ? x.from : now())}
              />
            </label>
            <label>
              截止时间
              <input
                required
                name="until"
                type="datetime-local"
                defaultValue={localTime(editing ? x.until : now() + 7 * 86400)}
              />
            </label>
          </div>
          <DiscountFields value={x?.discount} extended />
          <BonusFields value={x?.bonus} />
          <div className="marketChoices">
            <label className="check">
              <input type="checkbox" name="coupon" defaultChecked={x?.allow_coupon ?? true} />
              允许叠加优惠券
            </label>
            <label className="check">
              <input type="checkbox" name="member" defaultChecked={x?.allow_member ?? true} />
              允许叠加会员折扣
            </label>
          </div>
        </fieldset>
        <fieldset className="marketFields" disabled={busy}>
          <legend>参与条件</legend>
          <label>
            参与人群
            <select name="audience" value={target} onChange={(e) => set(e.target.value)}>
              {Object.entries(targets).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </label>
          {target === 'lapsed' && (
            <label>
              至少过期（天）
              <input
                type="number"
                min={0}
                max={3650}
                required
                name="lapsed"
                defaultValue={x?.scope.lapsed_days || 0}
              />
            </label>
          )}
          <label className="check">
            <input
              type="checkbox"
              name="upgrade"
              checked={upgrade}
              onChange={(e) => choose(e.target.checked)}
            />
            仅升级到更高等级的套餐
          </label>
          <div className="marketColumns">
            <label>
              每人次数（0 不限）
              <input
                name="count"
                type="number"
                min={0}
                max={10000}
                required
                defaultValue={x?.per_user ?? 1}
              />
            </label>
            <label>
              优先级
              <input
                name="priority"
                type="number"
                min={0}
                max={1000000}
                required
                defaultValue={x?.priority ?? 10}
              />
            </label>
          </div>
          <small>
            每笔订单选一个活动。价格相同时，优先级数字越大越靠前。待支付订单占用一次名额，取消后释放。
          </small>
        </fieldset>
        <ScopeFields value={x?.scope} reset={false} />
        <fieldset className="marketFields" disabled={busy}>
          <legend>客户端展示</legend>
          <label>
            活动说明
            <input
              name="summary"
              maxLength={150}
              defaultValue={x?.summary}
              placeholder="面向用户的简短说明"
            />
          </label>
          <div className="marketChoices">
            <label className="check">
              <input name="home" type="checkbox" defaultChecked={x?.show_home ?? true} />
              首页展示
            </label>
            <label className="check">
              <input name="notify" type="checkbox" defaultChecked={!copy && x?.notify} />
              通过站内消息通知符合条件的用户
            </label>
            <label className="check">
              <input type="checkbox" checked={active} onChange={(e) => start(e.target.checked)} />
              启用活动
            </label>
          </div>
        </fieldset>
        <button className="primary" disabled={busy}>
          {active ? '保存并启用' : '保存活动'}
        </button>
      </form>
    </Modal>
  )
}
