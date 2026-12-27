import { timestamp } from './operators'
import { useState } from 'react'
import { useSpace } from './workspace'
import { Plus } from 'lucide-react'
import { key, Fault } from './api'
import { csv } from './admin-actions'
import { AdminTable } from './admin-table'
import { money, Card, Empty, Modal, now, cents, field, useApp, useLoad, useQuery, useTask } from './ui'
import type {
  Bonus,
  CatalogItem,
  GiftBatch,
  GiftCardRecord,
  GiftBatchWrite,
  GiftOffer,
} from './contracts'
import { bonusText, MarketingList, localTime, instant, readBonus } from './marketing'
import { MarketingBook } from './business'
import { giftText, giftKinds, giftStates } from './gift-view'
import { ListFilter } from './list-tools'

const endpoint = '/v1/admin/gift-batches'
const available = (b: GiftBatch) => b.total - b.redeemed - b.revoked
const state = (b: GiftBatch) =>
  b.voided
    ? '已作废'
    : !available(b)
      ? '已用完'
      : b.until <= now()
        ? '已过期'
        : !b.enabled
          ? '已暂停'
          : '可兑换'
const prompts: Record<string, string> = {
  create: '创建礼品卡',
  append: '追加生成',
  pause: '暂停兑换',
  resume: '恢复兑换',
  void: '作废剩余卡',
  void_card: '作废此卡',
  export: '导出未兑换卡',
  records: '卡片明细',
  history: '历史余额卡',
}
type Panel = { kind: string; batch?: GiftBatch; card?: GiftCardRecord }
export function GiftCenter() {
  const { data, message } = useLoad<GiftBatch[]>(endpoint)
  const { data: plans } = useLoad<CatalogItem[]>('/v1/admin/catalog')
  const [panel, open] = useState<Panel>()
  const close = () => open(undefined)
  const title = (x: GiftBatch) => giftText(x.offer, plans?.find((p) => p.plan === x.offer.plan)?.name)
  function actions(b: GiftBatch) {
    const button = (kind: string) => (
      <button className={kind === 'void' ? 'danger' : ''} onClick={() => open({ kind, batch: b })}>
        {prompts[kind]}
      </button>
    )
    return (
      <>
        {button('records')}
        {!b.voided && b.until > now() && (
          <>
            {b.can_export && available(b) > 0 && button('export')}
            {b.total < 5000 && button('append')}
            {button(b.enabled ? 'pause' : 'resume')}
            {available(b) > 0 && button('void')}
          </>
        )}
      </>
    )
  }
  return (
    <>
      <MarketingList
        title="礼品卡"
        items={data}
        rowKey={(x) => String(x.id)}
        fields={{
          name: ['批次名称', 'text'],
          id: ['ID', 'number'],
          kind: ['类型', giftKinds],
          prefix: ['前缀', 'text'],
          status: [
            '状态',
            Object.fromEntries(['已作废', '已用完', '已过期', '已暂停', '可兑换'].map((s) => [s, s])),
          ],
          until: ['兑换截止', 'date'],
          who: ['创建人', 'text'],
        }}
        values={(x) => ({
          name: x.name,
          id: x.id,
          kind: x.offer.kind,
          prefix: x.prefix,
          status: state(x),
          until: x.until,
          who: x.author,
        })}
        empty="暂无批次。可一次创建多张套餐、时长、流量或余额卡。"
        extra={
          <>
            <button onClick={() => open({ kind: 'history' })}>历史余额卡</button>
            <button className="primary" onClick={() => open({ kind: 'create' })}>
              <Plus size={16} />
              创建礼品卡
            </button>
          </>
        }
        columns={[
          ['ID', (x) => x.id],
          [
            '批次名称',
            (x) => (
              <>
                <button className="marketLink" onClick={() => open({ kind: 'records', batch: x })}>
                  {x.name}
                </button>
                <small>
                  {x.prefix} · {x.author}
                </small>
              </>
            ),
          ],
          ['类型', (x) => giftKinds[x.offer.kind]],
          ['卡内权益', title],
          ['可兑换', (x) => (state(x) === '可兑换' ? available(x) : 0)],
          ['已预约', (x) => x.waiting],
          ['已生效', (x) => x.redeemed - x.waiting],
          [
            '总量',
            (x) => (
              <>
                {x.total}
                {x.revoked > 0 && <small>已作废 {x.revoked}</small>}
                {available(x) > 0 && state(x) !== '可兑换' && <small>未兑换 {available(x)}</small>}
              </>
            ),
          ],
          ['兑换截止', (x) => timestamp(x.until)],
          [
            '状态',
            (x) => (
              <span className={'recordBadge ' + (state(x) === '可兑换' ? 'good' : '')}>{state(x)}</span>
            ),
          ],
          ['操作', actions],
        ]}
      >
        {message}
      </MarketingList>
      {panel?.kind === 'history' ? (
        <Modal title="历史余额卡" wide drawer close={close}>
          <MarketingBook view="gifts" />
        </Modal>
      ) : panel?.kind === 'records' && panel.batch ? (
        <Modal title={panel.batch.name + ' · 卡片明细'} wide drawer close={close}>
          <CardList batch={panel.batch} open={open} />
        </Modal>
      ) : (
        panel && <GiftAction panel={panel} plans={plans} close={close} />
      )}
    </>
  )
}

function GiftAction({
  panel,
  plans,
  close,
}: {
  panel: Panel
  plans?: CatalogItem[]
  close: () => void
}) {
  const { kind: action, batch: b, card } = panel
  const { api, notify, reload } = useApp(),
    { busy, submit } = useTask()
  const [kind, set] = useState('plan'),
    [id] = useState(key)
  const creating = action === 'create',
    adding = action === 'append',
    download = action === 'export',
    deleting = action.startsWith('void')
  const limit = 5000 - (b?.total || 0)
  return (
    <Modal title={prompts[action]} drawer locked={busy} close={close}>
      <form
        className="stack"
        onSubmit={submit(async (f) => {
          if (download && b) {
            const codes = await api.request<string[]>(endpoint + '/export', {
              id: b.id,
              revision: b.revision,
              confirm: true,
            })
            if (!codes.length) {
              notify('没有可导出的兑换码', true)
              reload()
              close()
              return
            }
            csv('FastCat-礼品卡-' + b.id, [
              ['批次', '序号', '兑换码', '类型', '权益', '兑换截止'],
              ...codes.map((code, i) => [
                b.name,
                i + 1,
                code,
                giftKinds[b.offer.kind],
                giftText(b.offer),
                timestamp(b.until),
              ]),
            ])
            notify('已导出 ' + codes.length + ' 张未兑换卡')
            close()
            return
          }
          const op: GiftBatchWrite = {
            key: id,
            id: b?.id,
            revision: b?.revision,
            card: card?.id,
            action,
          }
          if (creating) {
            const offer: GiftOffer = { kind, benefit: readBonus(f) }
            if (kind === 'plan') offer.plan = field(f, 'plan')
            if (kind === 'balance') offer.amount = cents(field(f, 'value'))
            if (
              (kind === 'plan' || kind === 'duration') &&
              !offer.benefit.days &&
              !offer.benefit.months
            ) {
              notify('请设置月数或天数', true)
              return
            }
            Object.assign(op, {
              name: field(f, 'name'),
              prefix: field(f, 'prefix'),
              until: instant(field(f, 'until')),
              offer,
            })
            if (!op.until || op.until <= now()) throw new Fault('invalid_input')
          }
          if (creating || adding) op.count = Number(field(f, 'count'))
          await api.request(endpoint, op)
          reload()
          notify(
            creating || adding
              ? '已生成 ' + op.count + ' 张卡，请在操作中导出'
              : prompts[action] + '成功',
          )
          close()
        })}
      >
        {b && (
          <p>
            {b.name} · {giftKinds[b.offer.kind]} · {giftText(b.offer)}
          </p>
        )}
        {creating && (
          <>
            <fieldset disabled={busy} className="marketFields">
              <label>
                批次名称
                <input required name="name" maxLength={64} placeholder="如 12 月客服补偿" />
              </label>
              <label>
                卡片类型
                <select value={kind} onChange={(e) => set(e.target.value)} name="kind">
                  {Object.entries(giftKinds).map(([k, v]) => (
                    <option key={k} value={k}>
                      {v}
                    </option>
                  ))}
                </select>
              </label>
              {kind === 'plan' && (
                <label>
                  选择套餐
                  <select name="plan" required>
                    <option value="">请选择有授权节点的套餐</option>
                    {plans
                      ?.filter((p) => p.prices?.length)
                      .map((p) => (
                        <option value={p.plan} key={p.plan}>
                          {p.name}
                        </option>
                      ))}
                  </select>
                  <small>未开通时激活，同套餐续期，不同套餐由用户确认到期后切换。</small>
                </label>
              )}
              {(kind === 'plan' || kind === 'duration') && (
                <div className="marketColumns">
                  <label>
                    有效月数
                    <input type="number" min="0" max="60" required name="months" defaultValue={1} />
                  </label>
                  <label>
                    额外天数
                    <input type="number" min="0" max="3650" required name="days" defaultValue={0} />
                  </label>
                </div>
              )}
              {kind === 'traffic' && (
                <label>
                  额外流量（GB）
                  <input type="number" name="gb" step=".01" min=".01" max={100000} required />
                </label>
              )}
              {kind === 'balance' && (
                <label>
                  面值（元）
                  <input type="number" name="value" step=".01" min=".01" max={1000000} required />
                </label>
              )}
              {(kind === 'traffic' || kind === 'duration') && (
                <small>仅有生效中套餐的用户可以兑换。</small>
              )}
              <div className="marketColumns">
                <label>
                  卡密前缀
                  <input
                    name="prefix"
                    required
                    defaultValue="FC"
                    pattern="[a-zA-Z0-9]{1,12}"
                    maxLength={12}
                  />
                </label>
                <label>
                  兑换截止时间
                  <input
                    type="datetime-local"
                    name="until"
                    defaultValue={localTime(now() + 90 * 86400)}
                    required
                  />
                </label>
              </div>
            </fieldset>
          </>
        )}
        {(creating || adding) && (
          <label>
            生成数量
            <input type="number" name="count" required min={1} max={limit} defaultValue={1} />
            <small>本次最多 {limit} 张，生成后可按批次导出。</small>
          </label>
        )}
        {download && (
          <label className="check">
            <input type="checkbox" required />
            确认下载未兑换卡密。文件包含完整兑换码，请妥善保管。此次导出会记录在审计日志中。
          </label>
        )}
        {deleting && (
          <p role="alert">
            {card
              ? '将作废尾号 ' + card.suffix + ' 的卡片。'
              : '将作废本批剩余的 ' + (b ? available(b) : 0) + ' 张卡片。'}
            已兑换和已预约的卡不受影响，作废无法撤回。
          </p>
        )}
        {action === 'pause' && (
          <p>暂停后不再接受新兑换。已预约的 {b?.waiting || 0} 张卡继续按约定生效。</p>
        )}
        <button disabled={busy} className={deleting ? 'danger' : 'primary'}>
          {creating || adding
            ? '确认生成'
            : download
              ? '确认导出'
              : deleting
                ? '确认作废'
                : '确认' + prompts[action]}
        </button>
      </form>
    </Modal>
  )
}
function GiftEffect({
  batch,
  card,
  close,
}: {
  batch: GiftBatch
  card: GiftCardRecord
  close: () => void
}) {
  const { data, message } = useQuery<{
    suffix: string
    email: string
    member_no: number
    credit: number
    benefit?: Bonus
    offer: GiftOffer
    redeemed_at: number
    activated_at: number
  }>(endpoint + '/history', { batch: batch.id, card: card.id })
  const { can, visit } = useSpace()
  return (
    <Modal drawer title="权益记录" close={close}>
      {message}
      {data && (
        <div className="stack">
          <strong>
            {batch.name} · •••• {data.suffix}
          </strong>
          <span>
            {timestamp(data.redeemed_at)} · {data.email} 兑换
          </span>
          <span>
            {data.activated_at ? timestamp(data.activated_at) + ' · 已生效' : '已预约，等待生效'} ·{' '}
            {giftText(data.offer)}
          </span>
          {data.credit > 0 && <span>钱包入账 {money(data.credit)}</span>}
          {data.benefit && <span>权益入账 {bonusText(data.benefit)}</span>}
          {can('members') && (
            <button onClick={() => visit('members', { member: data.member_no, email: data.email })}>
              查看兑换人
            </button>
          )}
        </div>
      )}
    </Modal>
  )
}
function CardList({ batch, open }: { batch: GiftBatch; open: (p: Panel) => void }) {
  const { can, visit } = useSpace()
  const [checked, check] = useState<GiftCardRecord>()
  const [filter, set] = useState({ search: '', state: '', offset: 0 })
  const { data, message } = useQuery<GiftCardRecord[]>(endpoint + '/cards', { id: batch.id, ...filter })
  return (
    <Card title="卡片明细">
      {checked && <GiftEffect batch={batch} card={checked} close={() => check(undefined)} />}
      <ListFilter result={data && '本页 ' + Math.min(50, data.length) + ' 条'}>
        <form
          className="finder"
          onSubmit={(e) => {
            e.preventDefault()
            const f = new FormData(e.currentTarget)
            set({ search: field(f, 'search'), state: field(f, 'state'), offset: 0 })
          }}
        >
          <input
            type="search"
            name="search"
            placeholder="按尾号或兑换人邮箱查找"
            aria-label="卡片尾号或邮箱"
          />
          <select name="state" aria-label="兑换状态">
            <option value="">全部状态</option>
            {Object.entries(giftStates).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
          <button>查询</button>
        </form>
      </ListFilter>
      {message}
      {data?.length ? (
        <AdminTable
          label="礼品卡明细"
          items={data.slice(0, 50)}
          rowKey={(x) => String(x.id)}
          columns={[
            ['尾号', (x) => '•••• ' + x.suffix],
            ['状态', (x) => giftStates[x.state]],
            [
              '兑换人',
              (x) =>
                x.email && can('members') ? (
                  <button className="itemName" onClick={() => visit('members', { email: x.email })}>
                    {x.email}
                  </button>
                ) : (
                  x.email || '—'
                ),
            ],
            ['兑换时间', (x) => (x.redeemed ? timestamp(x.redeemed) : '—')],
            [
              '生效时间',
              (x) =>
                x.activated
                  ? timestamp(x.activated)
                  : x.scheduled
                    ? '预计 ' + timestamp(x.scheduled)
                    : '—',
            ],
            [
              '操作',
              (x) =>
                x.redeemed ? (
                  <button onClick={() => check(x)}>权益记录</button>
                ) : ['ready', 'paused'].includes(x.state) ? (
                  <button className="danger" onClick={() => open({ kind: 'void_card', batch, card: x })}>
                    作废此卡
                  </button>
                ) : (
                  '—'
                ),
            ],
          ]}
        />
      ) : (
        data && <Empty>暂无符合条件的卡片</Empty>
      )}
      <div className="actions">
        <button disabled={!filter.offset} onClick={() => set({ ...filter, offset: filter.offset - 50 })}>
          上一页
        </button>
        第 {filter.offset / 50 + 1} 页
        <button
          disabled={!data || data.length <= 50}
          onClick={() => set({ ...filter, offset: filter.offset + 50 })}
        >
          下一页
        </button>
      </div>
    </Card>
  )
}
