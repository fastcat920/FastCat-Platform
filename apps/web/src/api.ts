import type { Login, Session, Staff, StaffAuth } from './contracts'
import { TabSession } from './tab-session'

const encoder = new TextEncoder()
const hex = (bytes: Uint8Array) => Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
const base64 = (bytes: Uint8Array) => btoa(String.fromCharCode(...bytes))
const hash = async (value: string) =>
  hex(new Uint8Array(await crypto.subtle.digest('SHA-256', encoder.encode(value))))

// WebCrypto returns fixed-width r || s. The protocol uses X9.62 DER everywhere.
function der(bytes: Uint8Array) {
  if (bytes.length !== 64) throw new Error('签名长度无效')
  const integer = (part: Uint8Array) => {
    let i = 0
    while (i < 31 && part[i] === 0) i++
    const out = Array.from(part.slice(i))
    if ((out[0] & 128) !== 0) out.unshift(0)
    return [2, out.length, ...out]
  }
  const both = [...integer(bytes.slice(0, 32)), ...integer(bytes.slice(32))]
  return base64(new Uint8Array([48, both.length, ...both]))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '')
}
export const errors: Record<string, string> = {
  unauthorized: '登录信息已失效，请重新登录',
  invalid_input: '请检查填写内容',
  wrong_password: '当前密码不正确',
  invalid_invite: '请填写有效的邀请码',
  invalid_code: '验证码无效或已过期，请重新获取',
  mail_disabled: '邮件验证暂未开放，请联系客服',
  unsettled: '请先结清余额、佣金和待处理的订单或提现。',
  publishing_disabled: '请先配置发布公钥',
  untrusted_publication: '请检查配置签名、环境、有效期和修订号',
  immutable_build: '安装包信息有变化，请提高构建号。',
  batch_too_large: '发放范围超过五万人，请缩小范围',
  statement_too_large: '账单超过一万笔，请缩短时间范围',
  conflict: '记录已存在或状态已变化，请刷新后重试',
  machine_offline: '服务器未接入、已停用或心跳超时，请刷新后选择在线服务器。',
  machine_full: '该服务器的托管服务已满，请选择其他服务器。',
  port_taken: '端口已占用，请更换端口或留空自动分配。',
  invalid_policy: '请检查匹配规则、DNS、优先级和出口设置。',
  route_cycle: '前置、中继、落地和独立出口不能重复使用同一台服务器，请调整路径。',
  legacy_in_use: '该实例仍被线路或其他实例使用，请先解除关联。',
  machine_in_use: '请先迁移或归档关联线路，等待运维任务完成。',
  machine_in_pool: '请先从前置组移除此服务器。',
  machine_in_policy: '请先从分流策略中移除此出口。',
  machine_in_cloud: '请先到「云资源」解除服务器绑定。',
  machine_busy: '服务器正在发布线路或执行维护任务，请稍后重试。',
  worker_missing: '服务器运维服务未就绪，请检查安装组件和版本。',
  no_agent_update: '所选服务器没有可用的更高构建版本，请确认已发布对应架构的签名包。',
  no_agent_rollback: '所选服务器没有可回退的版本。',
  replan: '端口、版本或服务器设置已变化，请返回重新预览。',
  unavailable: '当前套餐不可购买，请检查续费条件',
  unknown_account: '没有找到该账户',
  unknown_account_or_plan: '账户或套餐不存在',
  reconfirm: '价格已变更，请重新确认',
  insufficient_balance: '可用余额不足',
  coupon_ineligible: '此优惠券不适用于当前订单',
  payments_disabled: '尚未开通在线支付',
  forbidden: '当前账户没有此权限',
  retry_later: '操作过于频繁，请稍后重试',
  remove_devices_first: '设备数超过目标套餐上限，请先移除设备',
}
export class Fault extends Error {
  constructor(readonly code: string) {
    super(errors[code] || '暂时无法完成，请稍后再试')
  }
}
export const describe = (e: unknown) =>
  e instanceof Fault ? e.message : '暂时无法连接服务，请检查网络后重试'
export interface Features {
  signup: boolean
  invite_required?: boolean
  verify_email?: boolean
  simulation: boolean
  payments: boolean
}
export const key = () => crypto.randomUUID()

export class API {
  readonly session: TabSession
  private identity?: CryptoKeyPair
  private token = ''
  constructor(
    readonly consoleMode: boolean,
    private expired: () => void,
  ) {
    this.session = new TabSession(consoleMode)
  }

  // Revalidate with the server on every boot. Never trust a cached identity,
  // role or plan. A failed network request must leave the tab ticket intact.
  async restore(): Promise<boolean> {
    const saved = await this.session.read()
    if (!saved) return false
    this.identity = saved.identity
    this.token = saved.token
    try {
      if (this.consoleMode) {
        const staff = await this.request<Staff>('/v1/admin/me')
        if (!staff?.enabled || !staff.id || !staff.role) throw new Fault('failed')
        this.staff = staff
      } else {
        const account = await this.request<{ id: string }>('/v1/account')
        if (!account?.id) throw new Fault('failed')
      }
      return true
    } catch (e) {
      if (!this.token) return false // An authenticated 401 cleared the ticket.
      this.token = ''
      this.identity = undefined
      throw e
    }
  }

  async request<T>(
    path: string,
    data?: unknown,
    method = data === undefined ? 'GET' : 'POST',
  ): Promise<T> {
    if (!/^\/v1\/[a-zA-Z0-9_/-]+$/.test(path)) throw new Fault('invalid_input')
    const headers = new Headers({ Accept: 'application/json' })
    const body = data === undefined ? '' : JSON.stringify(data)
    if (data !== undefined) headers.set('Content-Type', 'application/json')
    const token = this.token
    if (token) headers.set('Authorization', 'Bearer ' + token)
    // Logout clears the instance immediately. Keep the original request
    // credentials together across the asynchronous signing steps.
    const identity = this.identity
    if (identity) {
      const nonce = Math.floor(Date.now() / 1000) + '.' + hex(crypto.getRandomValues(new Uint8Array(16)))
      const proof = ['fcp-request-1', method, path, await hash(token), nonce, await hash(body)].join(
        '\n',
      )
      const raw = await crypto.subtle.sign(
        { name: 'ECDSA', hash: 'SHA-256' },
        identity.privateKey,
        encoder.encode(proof),
      )
      headers.set('X-FCP-Nonce', nonce)
      headers.set('X-FCP-Proof', der(new Uint8Array(raw)))
    }
    const response = await fetch(path, {
      method,
      headers,
      body: data === undefined ? undefined : body,
      cache: 'no-store',
      mode: 'same-origin',
      redirect: 'error',
      credentials: 'omit',
      signal: AbortSignal.timeout(20000),
    })
    const raw = await response.text()
    if (!response.ok) {
      const code = raw ? JSON.parse(raw)?.code : undefined
      if (
        response.status === 401 &&
        code === 'unauthorized' &&
        token &&
        this.token === token &&
        path !== '/v1/auth/password'
      ) {
        this.clear()
        this.expired()
      }
      throw new Fault(code || 'failed')
    }
    return (raw ? JSON.parse(raw) : null) as T
  }
  staff?: Staff
  private guest = false
  private async publicKey() {
    if (!window.isSecureContext || !crypto.subtle) throw new Error('HTTPS required')
    this.identity ??= await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, false, [
      'sign',
      'verify',
    ])
    return base64(new Uint8Array(await crypto.subtle.exportKey('spki', this.identity.publicKey)))
  }
  async visitor() {
    if (this.consoleMode || (this.token && !this.guest)) throw new Fault('forbidden')
    if (this.guest && this.token) return
    const session = await this.request<Session>('/v1/support/guest', {
      public_key: await this.publicKey(),
    })
    this.token = session.token
    this.guest = true
  }
  async login(email: string, password: string, invite?: string, code?: string) {
    const visitor = this.guest ? this.token : ''
    this.token = ''
    try {
      if (invite !== undefined && !this.consoleMode)
        await this.request('/v1/auth/register', { email, password, invite, code })
      const body: Login = {
        email,
        password,
        name: 'FastCat Web',
        public_key: await this.publicKey(),
      }
      const session = this.consoleMode
        ? await this.request<StaffAuth>('/v1/staff/login', body)
        : await this.request<Session>('/v1/auth/web', body)
      if ('staff' in session) this.staff = session.staff
      this.token = session.token
      await this.session.save(session.token, session.expires, this.identity!)
    } catch (e) {
      this.token = visitor
      throw e
    }
    this.guest = false
    if (visitor) {
      try {
        await this.request('/v1/support/link', { code: visitor })
      } catch (e) {
        if (!this.token) throw e
        return false
      }
    }
    return true
  }
  async logout() {
    const pending =
      this.token && !this.guest
        ? this.request(this.consoleMode ? '/v1/admin/logout' : '/v1/auth/logout', {})
        : null
    this.clear()
    await pending
  }
  clear() {
    this.session.clear()
    this.token = ''
    this.guest = false
    this.staff = undefined
    this.identity = undefined
  }
}
