import { useSpace } from './workspace'
import { useState } from 'react'
import { Plus } from 'lucide-react'
import type { CouponTemplateRow as Item, CouponTemplate, CatalogItem } from './contracts'
import { at, field, money, now, useApp, useTask, useQuery, useLoad, Modal } from './ui'
import {
  DiscountFields,
  ScopeFields,
  MarketingList,
  discountText,
  readDiscount,
  readScope,
  scopeText,
  instant,
  localTime,
} from './marketing'
import { MarketingBook } from './business'
import { Coupons, BatchHistory } from './finance'
const endpoint = '/v1/admin/coupon-templates'
export const triggers: Record<string, string> = {
  manual: '手动发放',
  code: '优惠码领取',
  signup: '注册成功',
  first: '首次付费后',
  before: '套餐到期前',
  after: '套餐到期后',
  referral: '邀请奖励',
}
const status = (x: Item) =>
  !x.enabled
    ? '已暂停'
    : !x.days && x.offer.until <= now()
      ? '已过期'
      : x.limit && x.issued >= x.limit
        ? '已发完'
        : '发放中'
const validity = (x: CouponTemplate) =>
  x.days ? '领取后 ' + x.days + ' 天' : at(x.offer.until) + ' 截止'
type Panel = { mode: 'new' | 'copy' | 'edit' | 'send' | 'log' | 'receipts' | 'revoke'; item?: Item }
export function CouponCenter({ email }: { email?: string }) {
  const { api, reload, notify } = useApp(),
    { busy, run } = useTask()
  const { data, message } = useLoad<Item[]>(endpoint)
  const { data: plans } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const { target } = useSpace()
  const [panel, open] = useState<Panel | undefined>(
    target.filter === 'records' ? { mode: 'log' } : email ? { mode: 'send' } : undefined,
  )
  const close = () => open(undefined)
  const current = panel?.item
  const edit = (x: Item) => open({ mode: 'edit', item: x })
  function toggle({ issued, used, voided, revocable, ...value }: Item) {
    run(async () => {
      await api.request(endpoint, { ...value, enabled: !value.enabled })
      notify(value.enabled ? '已暂停发放，已领取的券仍可使用' : '已恢复发放')
      reload()
    })
  }
  return (
    <>
      <MarketingList
        title="优惠券"
        items={data}
        rowKey={(x) => String(x.id)}
        fields={{
          title: ['券名', 'text'],
          id: ['ID', 'number'],
          code: ['优惠码', 'text'],
          trigger: ['发放方式', triggers],
          plan: ['使用范围', 'text'],
          status: [
            '状态',
            Object.fromEntries(['发放中', '已暂停', '已过期', '已发完'].map((x) => [x, x])),
          ],
        }}
        values={(x) => ({
          title: x.offer.title,
          id: x.id,
          code: x.code,
          trigger: x.trigger,
          plan: scopeText(x.offer, plans),
          status: status(x),
        })}
        empty="暂无优惠券模板。可新建模板自动发券，也可直接向指定用户发券。"
        extra={
          <>
            <button onClick={() => open({ mode: 'receipts' })}>发放批次</button>
            <button onClick={() => open({ mode: 'log' })}>领用记录</button>
            <button onClick={() => open({ mode: 'send' })}>快速发放</button>
            <button className="primary" onClick={() => open({ mode: 'new' })}>
              <Plus size={16} />
              新建优惠券
            </button>
          </>
        }
        columns={[
          ['ID', (x) => x.id],
          [
            '券名',
            (x) => (
              <>
                <strong>{x.offer.title}</strong>
                {x.code && <small>{x.code}</small>}
              </>
            ),
          ],
          [
            '优惠内容',
            (x) => (
              <>
                {discountText(x.offer.discount)}
                <small>{x.offer.minimum ? '满 ' + money(x.offer.minimum) + ' 可用' : '无门槛'}</small>
              </>
            ),
          ],
          ['使用范围', (x) => scopeText(x.offer, plans)],
          [
            '发放方式',
            (x) => (
              <>
                {triggers[x.trigger]}
                {x.offset_days ? ' ' + x.offset_days + ' 天' : ''}
                <small>{validity(x)}</small>
              </>
            ),
          ],
          [
            '已发 / 总量',
            (x) => (
              <button
                className="marketLink"
                aria-label="领用记录"
                onClick={() => open({ mode: 'log', item: x })}
              >
                {x.issued} / {x.limit || '不限'}
              </button>
            ),
          ],
          ['已使用', (x) => x.used],
          [
            '状态',
            (x) => (
              <span className={'recordBadge ' + (status(x) === '发放中' ? 'good' : '')}>
                {status(x)}
              </span>
            ),
          ],
          [
            '操作',
            (x) => (
              <>
                {x.trigger === 'manual' && status(x) === '发放中' && (
                  <button onClick={() => open({ mode: 'send', item: x })}>发放</button>
                )}
                <button onClick={() => edit(x)}>编辑</button>
                <button onClick={() => open({ mode: 'copy', item: x })}>复制模板</button>
                {x.code && (
                  <button
                    onClick={() =>
                      run(async () => {
                        await navigator.clipboard.writeText(x.code)
                        notify('优惠码已复制')
                      })
                    }
                  >
                    复制优惠码
                  </button>
                )}

                {status(x) !== '已过期' && (
                  <button disabled={busy} onClick={() => toggle(x)}>
                    {x.enabled ? '暂停发放' : '恢复发放'}
                  </button>
                )}
                {!x.enabled && x.revocable > 0 && (
                  <button className="danger" onClick={() => open({ mode: 'revoke', item: x })}>
                    作废未用券
                  </button>
                )}
              </>
            ),
          ],
        ]}
      >
        {message}
      </MarketingList>
      {panel?.mode === 'send' && <Coupons template={current} email={email} close={close} />}
      {panel?.mode === 'log' && (
        <Modal
          title={current ? current.offer.title + ' · 领用记录' : '领用记录'}
          close={close}
          wide
          drawer
        >
          <MarketingBook view="coupons" templateID={current?.id} />
        </Modal>
      )}
      {panel?.mode === 'receipts' && (
        <Modal title="发放批次" close={close} wide drawer>
          <BatchHistory />
        </Modal>
      )}
      {panel?.mode === 'revoke' && current && <RevokeCoupons current={current} close={close} />}
      {panel && ['new', 'copy', 'edit'].includes(panel.mode) && (
        <CouponEditor item={current} copy={panel.mode === 'copy'} close={close} />
      )}
    </>
  )
}

function RevokeCoupons({ current, close }: { current: Item; close: () => void }) {
  const { api, notify, reload } = useApp(),
    { busy, run } = useTask()
  const { data, message } = useQuery<{
    revocable: number
    holders: number
    held: number
    used: number
    expired: number
    scope: string
  }>(endpoint + '/impact', { id: current.id, revision: current.revision })
  return (
    <Modal title="作废未用券" locked={busy} close={close} drawer>
      {message}
      {data && (
        <div className="stack">
          <p>
            将作废「{current.offer.title}」下仍有效的未用券，当前共 {data.revocable} 张，涉及{' '}
            {data.holders} 人。此操作无法撤回。
          </p>
          <p>
            保留待支付占用 {data.held} 张、已使用 {data.used} 张、已过期 {data.expired} 张。
          </p>
          <button
            className="danger"
            disabled={busy || !data.revocable}
            onClick={() =>
              run(async () => {
                const result = await api.request<{ count: number }>(endpoint + '/revoke', {
                  id: current.id,
                  revision: current.revision,
                  scope: data.scope,
                })
                notify('已作废 ' + result.count + ' 张优惠券')
                close()
                reload()
              })
            }
          >
            确认作废未用券
          </button>
        </div>
      )}
    </Modal>
  )
}
function CouponEditor({ item: x, copy, close }: { item?: Item; copy: boolean; close: () => void }) {
  const { api, reload, notify } = useApp(),
    { busy, submit } = useTask()
  const [mode, pick] = useState(x?.trigger || 'manual'),
    [fixed, set] = useState(x?.days === 0)
  const editing = x && !copy
  return (
    <Modal
      title={editing ? '编辑优惠券' : copy ? '复制优惠券' : '新建优惠券'}
      close={close}
      locked={busy}
      drawer
    >
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          const t: CouponTemplate = {
            id: editing ? x.id : 0,
            revision: editing ? x.revision : 0,
            trigger: mode,
            enabled: f.has('enabled'),
            per_user: Number(field(f, 'user_limit')),
            limit: Number(field(f, 'stock')),
            code: field(f, 'code'),
            offset_days: Number(field(f, 'offset')),
            days: Number(field(f, 'days')),
            offer: {
              title: field(f, 'title'),
              ...readScope(f),
              discount: readDiscount(f),
              id: '',
              from: 0,
              until: fixed ? instant(field(f, 'until')) : 0,
              first_only: false,
              stackable: f.has('stack'),
              no_campaign: !f.has('activity'),
            },
          }
          await api.request(endpoint, t)
          notify(editing ? '模板已更新，已领取的券保持原有条件' : '优惠券模板已创建')
          close()
          reload()
        })}
      >
        <fieldset className="marketFields" disabled={busy}>
          <label>
            券名
            <input
              name="title"
              required
              maxLength={64}
              defaultValue={x ? x.offer.title + (copy ? ' 副本' : '') : ''}
              placeholder="如 季付续费立减券"
            />
          </label>
          <DiscountFields value={x?.offer.discount} />
          <div className="marketChoices">
            <label className="check">
              <input type="checkbox" name="stack" defaultChecked={x?.offer.stackable ?? true} />
              可叠加会员折扣
            </label>
            <label className="check">
              <input type="checkbox" name="activity" defaultChecked={!x?.offer.no_campaign} />
              可叠加活动
            </label>
          </div>
        </fieldset>
        <fieldset className="marketFields" disabled={busy}>
          <legend>发放规则</legend>
          <label>
            发放方式
            <select name="trigger" value={mode} onChange={(e) => pick(e.target.value)}>
              {Object.entries(triggers).map(([id, v]) => (
                <option key={id} value={id}>
                  {v}
                </option>
              ))}
            </select>
          </label>
          {mode === 'manual' && <small>保存后在「操作」中选择发放，可按邮箱或用户条件发放。</small>}
          {mode === 'referral' && (
            <small>在邀请返佣中选择该模板后，符合条件的被邀请人会收到此券。</small>
          )}
          {mode === 'code' && (
            <label>
              优惠码
              <input
                name="code"
                placeholder="4–64 位字母、数字、横线或下划线"
                minLength={4}
                maxLength={64}
                pattern="[A-Za-z0-9_\-]+"
                defaultValue={copy ? '' : x?.code}
                required
              />
            </label>
          )}
          {['before', 'after'].includes(mode) && (
            <label>
              间隔天数
              <input
                name="offset"
                type="number"
                required
                min={1}
                max={365}
                defaultValue={x?.offset_days || 3}
              />
              <small>
                {mode === 'before'
                  ? '在到期前指定天数内发放，每个到期日只发一次。'
                  : '到期满指定天数时发放，启用前已超过该天数的用户不补发。'}
              </small>
            </label>
          )}
          <div className="marketColumns">
            <label>
              发放总量（0 不限）
              <input
                name="stock"
                type="number"
                min={0}
                max={10000000}
                defaultValue={x?.limit || 0}
                required
              />
            </label>
            <label>
              每人限领（张）
              <input
                name="user_limit"
                type="number"
                min={1}
                max={1000}
                defaultValue={x?.per_user || 1}
                required
              />
            </label>
            <label>
              有效期
              <select
                value={fixed ? 'fixed' : 'relative'}
                onChange={(e) => set(e.target.value === 'fixed')}
              >
                <option value="relative">领取后生效</option>
                <option value="fixed">统一截止时间</option>
              </select>
            </label>
            {fixed ? (
              <label>
                截止时间
                <input
                  type="datetime-local"
                  name="until"
                  defaultValue={localTime(x?.offer.until || now() + 30 * 86400)}
                  required
                />
              </label>
            ) : (
              <label>
                有效天数
                <input
                  type="number"
                  name="days"
                  defaultValue={x?.days || 30}
                  min={1}
                  max={3650}
                  required
                />
              </label>
            )}
          </div>
        </fieldset>
        <ScopeFields value={x?.offer} />
        <label className="check">
          <input type="checkbox" name="enabled" defaultChecked={!copy && (x?.enabled ?? true)} />
          启用发放
        </label>
        {editing && <small>保存只影响后续发放，已领券的金额和有效期不变。</small>}
        <button className="primary" disabled={busy}>
          保存优惠券
        </button>
      </form>
    </Modal>
  )
}
