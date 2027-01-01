import { useEffect, useState } from 'react'
import { describe, Fault } from './api'
import { Card, useApp, useLoad, useTask } from './ui'
import { useSpace } from './workspace'
import './reception.css'

const path = '/v1/admin/support/policy'
const modes = {
  manual: '仅人工接待',
  human_first: '人工优先',
  ai_first: 'AI 优先',
  schedule: '按时段接待',
}
const descriptions = {
  manual: '跟随此策略的咨询进入人工队列，AI 不自动回复。',
  human_first: '优先由人工接待，无可用坐席时由 AI 应答。',
  ai_first: 'AI 先回复，用户可随时转人工。',
  schedule: '时段内人工优先，时段外 AI 优先。',
}
const channels = { guest: '官网访客', member: '会员中心', client: '客户端' }
type Mode = keyof typeof modes
type Channel = keyof typeof channels
type Policy = {
  revision: number
  mode: Mode
  channels: Partial<Record<Channel, Mode>>
  start: number
  end: number
  autoAssign: boolean
  offlineSeconds: number
  firstResponseSeconds: number
  escalationSeconds: number
  welcome: string
  queue: string
  agentId: string
  aiTimeoutSeconds: number
  maxRounds: number
}
const time = (m: number) =>
  Number.isFinite(m)
    ? String(Math.floor(m / 60)).padStart(2, '0') + ':' + String(m % 60).padStart(2, '0')
    : ''
const minutes = (s: string) => {
  const [h, m] = s.split(':').map(Number)
  return h * 60 + m
}
function ModeOptions() {
  return (
    <>
      {Object.entries(modes).map(([key, label]) => (
        <option key={key} value={key}>
          {label}
        </option>
      ))}
    </>
  )
}

export function Reception() {
  const { api, notify, reload } = useApp()
  const { can, visit, protect } = useSpace()
  const { busy, submit } = useTask()
  const { data, message } = useLoad<Policy>(path)
  const [draft, edit] = useState<Policy>()
  const [error, fail] = useState('')
  const policy = draft ?? data
  const all = policy ? [policy.mode, ...Object.values(policy.channels)] : []
  const usesAI = all.some((m) => m !== 'manual')
  const scheduled = all.includes('schedule')
  const agents = useLoad<{ id: string; name: string }[]>(usesAI ? '/v1/admin/support/ai/options' : null)
  useEffect(() => {
    if (!draft) return
    protect(() => !busy && window.confirm('有未保存的修改，确定放弃并关闭？'))
    return () => protect(undefined)
  }, [protect, busy, draft])
  if (!policy || !data) return message
  const stale = policy.revision !== data.revision
  const update = (fields: Partial<Policy>) => {
    edit({ ...policy, ...fields })
    fail('')
  }
  const activeAgent = agents.data?.some((a) => a.id === policy.agentId)
  const invalidShift = scheduled && policy.start === policy.end
  const invalidDelay =
    policy.offlineSeconds > policy.firstResponseSeconds ||
    policy.firstResponseSeconds >= policy.escalationSeconds
  const invalid = stale || invalidShift || invalidDelay || (usesAI && !activeAgent)
  const save = submit(async () => {
    if (!draft || invalid) return
    fail('')
    try {
      // Hidden controls may contain a partially entered time or number.
      await api.request(path, {
        ...draft,
        ...(!scheduled && { start: data.start, end: data.end }),
        ...(!usesAI && {
          agentId: data.agentId,
          aiTimeoutSeconds: data.aiTimeoutSeconds,
          maxRounds: data.maxRounds,
        }),
      })
      edit(undefined)
      reload()
      notify('接待设置已保存')
    } catch (e) {
      if (e instanceof Fault && e.code === 'conflict') {
        fail('接待设置已被其他管理员修改，请载入最新设置后重试。')
        reload()
      } else fail(describe(e))
    }
  })
  const numberField = (
    key:
      | 'offlineSeconds'
      | 'firstResponseSeconds'
      | 'escalationSeconds'
      | 'maxRounds'
      | 'aiTimeoutSeconds',
    label: string,
    min: number,
    max: number,
  ) => (
    <label>
      {label}
      <input
        type="number"
        name={key}
        required
        min={min}
        max={max}
        value={Number.isFinite(policy[key]) ? policy[key] : ''}
        onChange={(e) => update({ [key]: e.target.valueAsNumber })}
      />
    </label>
  )
  return (
    <Card title="接待设置">
      {message}
      <form className="receptionForm" onSubmit={save}>
        <fieldset disabled={busy}>
          <legend>接待策略</legend>
          <label>
            默认接待方式
            <select value={policy.mode} onChange={(e) => update({ mode: e.target.value as Mode })}>
              <ModeOptions />
            </select>
          </label>
          <p className="caption">{descriptions[policy.mode]}</p>
          <details open={Object.keys(data.channels).length > 0}>
            <summary>
              按入口单独设置 ·{' '}
              {Object.keys(policy.channels).length
                ? Object.keys(policy.channels).length + ' 个入口已单独设置'
                : '全部跟随默认'}
            </summary>
            <div className="receptionColumns">
              {(Object.keys(channels) as Channel[]).map((key) => (
                <label key={key}>
                  {channels[key]}
                  <select
                    value={policy.channels[key] || ''}
                    onChange={(e) => {
                      const next = { ...policy.channels }
                      if (e.target.value) next[key] = e.target.value as Mode
                      else delete next[key]
                      update({ channels: next })
                    }}
                  >
                    <option value="">跟随默认</option>
                    <ModeOptions />
                  </select>
                </label>
              ))}
            </div>
          </details>
          {scheduled && (
            <>
              <div className="receptionColumns">
                <label>
                  人工优先开始时间
                  <input
                    type="time"
                    required
                    value={time(policy.start)}
                    onChange={(e) => update({ start: minutes(e.target.value) })}
                  />
                </label>
                <label>
                  人工优先结束时间
                  <input
                    type="time"
                    required
                    value={time(policy.end)}
                    onChange={(e) => update({ end: minutes(e.target.value) })}
                  />
                </label>
              </div>
              {invalidShift ? (
                <p className="danger" role="alert">
                  开始和结束时间不能相同。
                </p>
              ) : (
                <small>
                  按北京时间执行，{policy.start > policy.end ? '次日结束，' : ''}时段外 AI 优先。
                </small>
              )}
            </>
          )}
          {usesAI && (
            <>
              {agents.message}
              <div className="receptionColumns">
                <label>
                  接待智能体
                  <select
                    required
                    value={activeAgent ? policy.agentId : ''}
                    onChange={(e) => update({ agentId: e.target.value })}
                  >
                    <option value="">请选择可用智能体</option>
                    {agents.data?.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                  </select>
                </label>
                {numberField('aiTimeoutSeconds', 'AI 回复超时（秒）', 5, 60)}
                {numberField('maxRounds', 'AI 最多回复轮数', 1, 100)}
              </div>
              {agents.data && !activeAgent && (
                <div className="actions" role="status">
                  <span>
                    {agents.data.length
                      ? '请选择接待智能体。'
                      : '暂无可用智能体，请先启用智能体及其对话模型。'}
                  </span>
                  {can('assistant') && (
                    <button type="button" onClick={() => visit('assistant')}>
                      前往 AI 助手
                    </button>
                  )}
                </div>
              )}
            </>
          )}
        </fieldset>
        <fieldset disabled={busy}>
          <legend>自动分配</legend>
          <label className="check">
            <input
              role="switch"
              type="checkbox"
              className="fleetSwitch"
              checked={policy.autoAssign}
              onChange={(e) => update({ autoAssign: e.target.checked })}
            />
            自动分配人工会话
          </label>
          <p className="caption">
            {policy.autoAssign
              ? '仅分配给在班、开启自动接待且未满员的坐席。等待超时且有其他可用坐席时可自动转派。'
              : '新会话进入人工队列后由坐席手动接单，暂停自动转派。'}
          </p>
        </fieldset>
        <fieldset disabled={busy}>
          <legend>欢迎语与超时</legend>
          <div className="receptionColumns">
            <label>
              欢迎语
              <textarea
                maxLength={500}
                rows={3}
                placeholder="留空不发送"
                value={policy.welcome}
                onChange={(e) => update({ welcome: e.target.value })}
              />
            </label>
            <label>
              排队提示
              <textarea
                maxLength={500}
                rows={3}
                placeholder="留空不发送"
                value={policy.queue}
                onChange={(e) => update({ queue: e.target.value })}
              />
            </label>
          </div>
          <div className="receptionColumns">
            {numberField('offlineSeconds', '无人值班提醒（秒）', 5, 3600)}
            {numberField('firstResponseSeconds', '未回复提醒（秒）', 10, 86400)}
            {numberField('escalationSeconds', '升级主管（秒）', 30, 86400)}
          </div>
          {invalidDelay && (
            <p className="danger" role="alert">
              无人值班提醒不能晚于未回复提醒，升级主管时间需晚于未回复提醒。
            </p>
          )}
          <p className="caption">
            从本轮首条待回复消息开始计时，追问和转交不重置。无人值班先通知主管，未回复提醒发给在班坐席，仍未回复再升级给主管。
          </p>
        </fieldset>
        <footer>
          {(stale || error) && (
            <span role="alert" className="danger">
              {stale ? '设置已更新，请载入最新设置再编辑。' : error}
            </span>
          )}
          <div className="actions">
            <button
              type="button"
              disabled={busy || !draft}
              onClick={() => {
                edit(undefined)
                fail('')
              }}
            >
              {stale ? '载入最新设置' : '放弃修改'}
            </button>
            <button type="submit" className="primary" disabled={busy || !draft || invalid}>
              {busy ? '保存中…' : '保存设置'}
            </button>
          </div>
        </footer>
      </form>
    </Card>
  )
}
