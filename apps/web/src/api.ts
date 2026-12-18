import type { Login, Session, Staff, StaffAuth } from './contracts'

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

// Tokens and request signing keys are scoped to this tab's in-memory API instance.
export class API {
  private identity?: CryptoKeyPair
  private token = ''
  constructor(
    readonly consoleMode: boolean,
    private expired: () => void,
  ) {}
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
    if (this.identity) {
      const nonce = Math.floor(Date.now() / 1000) + '.' + hex(crypto.getRandomValues(new Uint8Array(16)))
      const proof = ['fcp-request-1', method, path, await hash(token), nonce, await hash(body)].join(
        '\n',
      )
      const raw = await crypto.subtle.sign(
        { name: 'ECDSA', hash: 'SHA-256' },
        this.identity.privateKey,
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
      if (response.status === 401 && token && this.token === token && path !== '/v1/auth/password') {
        this.clear()
        this.expired()
      }
      throw new Fault(raw ? JSON.parse(raw).code : 'failed')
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
      if (this.consoleMode) {
        const session = await this.request<StaffAuth>('/v1/staff/login', body)
        this.staff = session.staff
        this.token = session.token
      } else {
        const session = await this.request<Session>('/v1/auth/web', body)
        this.token = session.token
      }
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
    this.token = ''
    this.guest = false
    this.staff = undefined
    this.identity = undefined
  }
}
