import { useState, useEffect } from 'react'
import { Settings2 } from 'lucide-react'
import { field, Modal, useApp, useLoad, useTask } from './ui'
import { useSpace } from './workspace'
import { CoverageEditor, type Plan } from './plan-access'

export function RegistrationButton() {
  const { can, target } = useSpace()
  const [visible, show] = useState(false)
  useEffect(() => {
    show(target.filter === 'registration')
  }, [target])
  if (!can('settings')) return null
  function close() {
    show(false)
    if (target.filter === 'registration') history.replaceState(history.state, '', '#/console/members')
  }
  return (
    <>
      <button type="button" aria-haspopup="dialog" onClick={() => show(true)}>
        <Settings2 />
        注册设置
      </button>
      {visible && <Registration close={close} />}
    </>
  )
}

function Registration({ close }: { close: () => void }) {
  const { visit, can } = useSpace()
  const { api, notify, reload } = useApp()
  const { data, message } = useLoad<{
    revision: number
    enabled: boolean
    invite: boolean
    verify: boolean
    block_aliases: boolean
    whitelist_enabled: boolean
    email_domains: string
    plan: string
    days: number
    mail: boolean
  }>('/v1/admin/registration')
  const plans = useLoad<Plan[]>('/v1/admin/catalog')
  const { submit, busy } = useTask()
  const [chosen, choose] = useState<string>()
  const [open, enable] = useState<boolean>()
  const [whitelist, setWhitelist] = useState<boolean>()
  const gift = chosen ?? data?.plan ?? ''
  const selected = plans.data?.find((p) => p.plan === gift)
  return (
    <Modal
      title="注册设置"
      close={close}
      locked={busy}
      actions={
        <div className="chainActions">
          <button
            type="submit"
            form="registrationSettings"
            className="primary"
            disabled={
              busy ||
              !data ||
              !plans.data ||
              !!((open ?? data.enabled) && gift && !selected?.enabled_lines)
            }
          >
            保存设置
          </button>
        </div>
      }
    >
      {!data || !plans.data ? (
        message || plans.message
      ) : (
        <form
          id="registrationSettings"
          key={data.revision}
          className="stack"
          onSubmit={submit(async (f) => {
            await api.request('/v1/admin/registration', {
              revision: data.revision,
              enabled: f.has('enabled'),
              invite: f.has('invite'),
              verify: f.has('verify'),
              block_aliases: f.has('block_aliases'),
              whitelist_enabled: f.has('whitelist_enabled'),
              email_domains: field(f, 'email_domains'),
              plan: gift,
              days: gift ? Number(field(f, 'days')) : 0,
            })
            close()
            reload()
            notify('注册设置已保存')
          })}
        >
          <label className="check">
            <input
              type="checkbox"
              name="enabled"
              checked={open ?? data.enabled}
              onChange={(e) => enable(e.target.checked)}
            />
            开放用户注册
          </label>
          <label className="check">
            <input type="checkbox" name="invite" defaultChecked={data.invite} />
            注册必须填写邀请码
          </label>
          <label className="check">
            <input
              type="checkbox"
              name="verify"
              disabled={!data.mail && !data.verify}
              defaultChecked={data.verify}
            />
            邮箱验证（注册时发送验证码）
          </label>
          {!data.mail && <p className="caption">尚未配置邮件服务，暂时无法发送验证码。</p>}
          {can('mail') && (
            <div className="actions">
              <small>跳转将关闭当前表单，请先保存修改。</small>
              <button type="button" onClick={() => visit('mail')}>
                前往邮件自检
              </button>
            </div>
          )}
          <label className="check">
            <input type="checkbox" name="block_aliases" defaultChecked={data.block_aliases} />
            禁止使用多别名
          </label>
          <small>开启后，所有邮箱 @ 前含加号或英文句点的地址均无法注册。</small>
          <label className="check">
            <input
              type="checkbox"
              name="whitelist_enabled"
              checked={whitelist ?? data.whitelist_enabled}
              onChange={(e) => setWhitelist(e.target.checked)}
            />
            邮箱后缀白名单
          </label>
          <label
            hidden={!(whitelist ?? data.whitelist_enabled)}
            style={(whitelist ?? data.whitelist_enabled) ? undefined : { display: 'none' }}
          >
            允许注册的邮箱后缀
            <textarea
              name="email_domains"
              defaultValue={data.email_domains}
              rows={3}
              required={whitelist ?? data.whitelist_enabled}
              placeholder="qq.com, gmail.com"
              maxLength={8192}
            />
            <small>用逗号或换行分隔。仅匹配完整域名，子域名需单独填写。</small>
          </label>
          <label>
            注册赠送套餐
            <select value={gift} onChange={(e) => choose(e.target.value)}>
              <option value="">不赠送套餐</option>
              {plans.data.map((p) => (
                <option key={p.plan} value={p.plan}>
                  {p.name}（{p.plan}）
                </option>
              ))}
            </select>
          </label>
          {selected && (
            <div className="impact">
              <strong>
                {selected.name} · {selected.enabled_lines} 条启用线路
              </strong>
              {!selected.enabled_lines && (
                <p role="alert">请先配置一条启用线路，授权保存后再开启注册赠送。</p>
              )}
              <details>
                <summary>配置赠送套餐线路</summary>
                <CoverageEditor key={selected.plan} plan={selected} />
              </details>
            </div>
          )}
          {gift ? (
            <label>
              赠送有效期（天）
              <input
                name="days"
                type="number"
                min={1}
                max={3650}
                required
                defaultValue={data.days || 7}
              />
            </label>
          ) : (
            <p className="caption">新用户可以登录和购买套餐，开通前无法连接线路。</p>
          )}
          <p className="caption">仅对新注册的用户生效。关闭注册不会影响已有账号登录。</p>
        </form>
      )}
    </Modal>
  )
}
