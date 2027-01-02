import { webText } from './web-language'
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
  telegram_webhook_active: '此机器人已配置 Webhook，请选择专用机器人',
  telegram_unavailable: '无法验证机器人，请检查密钥或连接',
  unauthorized: webText('登录已过期，请重新登录', 'Your session expired. Sign in again.'),
  invalid_input: webText('请检查填写内容', 'Check the information you entered.'),
  push_application: '请检查 Key ID、Team ID 和 Bundle ID',
  push_missing: '首次启用面板配置时，请上传凭据文件',
  push_key: '凭据无效，请重新选择 APNs 私钥或 Firebase 服务账号文件',
  push_unreadable: '凭据无法读取，请重新上传或恢复环境配置',
  push_disabled: '请先启用通道并配置凭据',
  push_file: webText('文件为空、格式错误或超过大小限制', 'The file is empty, invalid or too large.'),
  wrong_password: webText('当前密码不正确', 'Incorrect current password'),
  email_alias_blocked: webText(
    '邮箱 @ 前不能包含加号或英文句点，请使用主邮箱注册',
    'Use your primary email without plus signs or dots before the @.',
  ),
  email_domain_blocked: webText(
    '该邮箱后缀不在注册白名单内，请更换邮箱',
    'This email domain is not allowed. Try a different address.',
  ),
  invalid_email_domains: '请填写有效的邮箱后缀，用逗号或换行分隔',
  payment_method_required: webText('请选择支付方式', 'Choose a payment method.'),
  invalid_invite: webText('请填写有效的邀请码', 'Enter a valid invite code.'),
  invalid_code: webText('验证码无效或已过期，请重新获取', 'Invalid or expired code. Request a new one.'),
  smtp_config: '请检查 SMTP 地址、端口、加密方式、账号和发件地址',
  smtp_required: '注册需要邮箱验证，请先设置备用邮件服务或关闭注册邮箱验证',
  smtp_password: '首次配置或更换 SMTP 连接信息时，请重新填写授权码',
  smtp_failed: '发送失败，请检查网络、加密方式、SMTP 授权码和发件地址',
  mail_disabled: webText(
    '邮件验证暂未开放，请联系客服',
    'Email verification is currently unavailable. Contact support.',
  ),
  unsettled: webText(
    '请先结清余额和佣金，并处理未完成的订单、退款、提现或未激活的礼品卡。',
    'Settle any remaining balance, commission, orders, refunds, withdrawals and pending gift cards first.',
  ),
  publishing_disabled: '请先配置发布公钥',
  untrusted_publication: '请检查配置签名、环境、有效期和修订号',
  immutable_build: '安装包信息有变化，请提高构建号。',
  batch_too_large: '发放范围超过五万人，请缩小范围',
  statement_too_large: '账单超过一万笔，请缩短时间范围',
  conflict: webText(
    '记录已存在或状态已变化，请刷新后重试',
    'This record already exists or has changed. Refresh and try again.',
  ),
  machine_offline: '服务器未接入、已停用或心跳超时，请刷新后选择在线服务器。',
  machine_full: '该服务器的托管服务已满，请选择其他服务器。',
  port_taken: '端口已占用，请更换端口或留空自动分配。',
  invalid_policy: '请检查匹配规则、DNS、优先级和出口设置。',
  route_cycle: '前置、中继、落地和独立出口不能重复使用同一台服务器，请调整路径。',
  legacy_disable_first: '请先停用节点，再更换协议或父节点。',
  legacy_has_children: '此节点仍有关联子节点，请先转移或移除子节点。',
  legacy_duplicate_name: '该来源已有同名节点或重名入口，请更换名称。',
  legacy_parent: '请选择同一来源、类型和协议的独立父节点。',
  legacy_parent_disabled: '请先启用父节点，再启用子节点。',
  legacy_group: '请核对权限组。对用户展示的节点至少需要一个有效权限组。',
  legacy_invalid_node: '请检查协议参数、主入口、端口和客户端匹配策略。',
  legacy_ambiguous_token: '另一来源已使用相同类型、编号和通信密钥。请为当前节点单独设置密钥。',
  legacy_token: '请先设置至少 16 个字符的节点通信密钥，或绑定现有接入凭据。',
  legacy_private: '服务端配置格式不正确，请核对 JSON 字段和值类型。',
  legacy_meter: '旧节点的计量交接尚未核验，暂时不能启用。',
  legacy_inactive: '旧版节点服务未开启或已到期。可先保存，再完成服务配置。',
  legacy_source: '此来源还没有完成旧面板数据导入，请先完成数据迁移。',
  legacy_server_config: '服务端配置不完整，请核对证书、密钥、混淆密码和接入文件。',
  legacy_in_use: '该实例仍被线路或其他实例使用，请先解除关联。',
  machine_in_use: '请先迁移或归档关联线路，等待运维任务完成。',
  batch_size: '每批可选择 1 至 25 台落地服务器。',
  batch_capacity: '本次部署超过 256 个服务，请拆分批次或减少备用路径。',
  path_unavailable: '备用路径未通过检查，当前路径保持不变。请先检查关联服务器和端口。',
  gtm_domain: '请填写完整域名，不带协议、端口或路径。',
  gtm_disabled: '平台 GTM 服务未启用，可选择外部域名。',
  gtm_reserved: '该域名属于平台托管区域，请启用平台托管解析。',
  gtm_ip: '托管解析要求公网 IP，外部 GTM 域名不能与入口地址相同。',
  landing_incompatible: '所选落地不可复用，请检查服务状态、Agent 版本、端口和出口路由，或改用自动选择。',
  path_capacity: '主备路径组合超过 8 条，请减少中继、落地或出口分组的成员。',
  group_size: '引用整个分组时需有 1 到 8 台服务器，也可手动选择成员。',
  machine_in_pool: '请先从服务器分组移除此服务器。',
  machine_in_policy: '请先从分流策略中移除此出口。',
  machine_in_cloud: '请先在服务器详情中解除云主机关联。',
  machine_busy: '服务器正在发布线路或执行维护任务，请稍后重试。',
  worker_missing: '服务器运维服务未就绪，请检查安装组件和版本。',
  no_agent_update: '所选服务器没有可用的更高构建版本，请确认已发布对应架构的签名包。',
  no_agent_rollback: '所选服务器没有可回退的版本。',
  replan: '端口、版本或服务器设置已变化，请返回重新预览。',
  ai_key: '请填写有效的 API 密钥。修改服务地址后需重新输入密钥。',
  ai_url: '请填写公开的 HTTPS 地址，服务地址不能包含用户名、密钥或查询参数。',
  ai_protocol: '该模型类型与服务协议不匹配，请核对服务配置。',
  ai_referenced: '该记录仍被其他配置引用，请先解除关联后再删除。',
  ai_sensitive: '请移除账号、支付或诊断等敏感信息，改用通用问题生成草稿。',
  ai_disabled: '模型或服务未启用，请先检查模型管理中的配置。',
  ai_discovery: '未能获取模型列表，请检查地址和密钥，也可以手动输入模型标识。',
  ai_import: '问答格式有误。请使用包含 question 和 answer 的 JSON 数组或 CSV 文件，每次 1 至 100 条。',
  release_key: '面板尚未配置桌面更新公钥，请先启用签名验证。',
  release_signature: '安装包签名验证失败，请核对同目录的 .fcp.json 文件与版本、架构和构建号。',
  release_artifact: '下载地址验证失败，请确认外网可直接下载且文件大小和摘要一致。',
  release_build: '构建号已使用或过低。更换安装包或版本号时，请增加构建号。',
  ai_github: '无法读取 GitHub 项目，请检查公开仓库、分支和文件路径，或减少文件后重试。',
  ai_source: '网页没有可导入的正文或无法访问，请检查公开网址或改用手动粘贴。',
  ai_index: '知识索引尚未完成或模型已变更，请管理员在「管理知识库」中建立索引。',
  ai_scope: '检索范围过大，请选择更小的知识库。',
  ai_knowledge_miss: '没有可引用的资料，自主回答未开启，将转人工。',
  ai_unsafe_answer: '回复未通过安全或资料校验，将转人工。',
  ai_business_disabled: '该智能体未授权业务查询，将转人工。',
  ai_budget: '该模型今日估算费用已达到预算，请检查模型管理。',
  ai_model: '模型未能生成有效回复，请检查模型服务。',
  ai_timeout: '自动接待超时，请检查模型响应时间。',
  ai_failed: '模型调用失败，请检查接口地址、模型标识、密钥和服务可用性。',
  unavailable: webText(
    '当前套餐不可购买，请检查续费条件',
    'This plan is unavailable. Check the renewal terms.',
  ),
  unknown_account: webText('没有找到该账户', 'Account not found.'),
  unknown_account_or_plan: webText('账户或套餐不存在', 'Account or plan not found.'),
  reconfirm: webText(
    '价格或权益已变化，请刷新后重新确认',
    'Prices or benefits changed. Refresh and review the order again.',
  ),
  credit_unverified: webText(
    '原套餐记录不完整，请先联系客服核对折抵',
    'Contact support to check credit for your previous plan.',
  ),
  change_disabled: webText(
    '当前套餐不支持此变更，请选择其他套餐或续费',
    'This change is unavailable. Choose another plan or renew.',
  ),
  downgrade_disabled: webText(
    '当前套餐不支持降级，可在到期后购买',
    'Downgrades are unavailable. You can buy this plan after your current one expires.',
  ),
  insufficient_balance: webText('可用余额不足', 'Insufficient balance.'),
  transfer_disabled: webText('当前不可划转佣金', 'Commission transfer is unavailable'),
  withdrawal_disabled: webText('当前不可提现', 'Withdrawal is unavailable'),
  withdrawal_minimum: webText('未达到最低提现金额', 'Below the minimum withdrawal amount'),
  commission_debt: webText(
    '存在退款待抵扣，请先退回申请核对',
    'Review outstanding refund offsets before proceeding.',
  ),
  coupon_unavailable: webText(
    '优惠券已发完、过期或暂停领取',
    'No coupons are available. The offer may have ended or paused.',
  ),
  coupon_stock: '剩余数量不足，请缩小发放范围或检查模板状态',
  coupon_limit: webText(
    '已达到领取上限，请核对领取记录',
    'You have reached the claim limit. Check your history.',
  ),
  batch_card_limit: '每个批次最多生成 5000 张卡，请新建批次',
  gift_pending_order: webText(
    '请先完成或取消待支付订单，再兑换套餐或流量权益',
    'Complete or cancel pending orders before redeeming plan benefits or data.',
  ),
  gift_already_scheduled: webText(
    '已有预约生效的套餐卡，请等待生效后再兑换',
    'A plan card is scheduled. Wait for it to take effect before redeeming another.',
  ),
  gift_requires_plan: webText(
    '这张礼品卡需要有效套餐，请先开通或续费',
    'Activate or renew your plan to use this card.',
  ),
  gift_redeemed: webText(
    '你已兑换过此卡，可在礼品卡记录中查看',
    'Already redeemed. See your gift card history.',
  ),
  coupon_ineligible: webText('此优惠券不适用于当前订单', 'Coupon unavailable for this order.'),
  payments_disabled: webText('尚未开通在线支付', 'Online payments are unavailable.'),
  forbidden: webText('当前账户没有此权限', 'You do not have permission to do this.'),
  retry_later: webText('操作过于频繁，请稍后重试', 'Too many attempts. Try again later.'),
  plan_requires_line: '套餐必须保留一条启用的授权线路，请先配置替代线路',
  remove_devices_first: webText(
    '设备数超过目标套餐上限，请先移除设备',
    'Remove some devices to meet the new plan limit.',
  ),
}
export class Fault extends Error {
  constructor(
    readonly code: string,
    readonly objects?: string,
  ) {
    super(
      (errors[code] || webText('暂时无法完成，请稍后再试', 'Please try again later.')) +
        (objects ? '（' + objects + '）' : ''),
    )
  }
}
class CloudError extends Error {}
export const describe = (e: unknown) =>
  e instanceof Fault || e instanceof CloudError
    ? e.message
    : webText(
        '暂时无法连接服务，请检查网络后重试',
        'Unable to connect. Check your network and try again.',
      )
export interface EntryLinks {
  home: 'site' | 'console' | 'member'
  website: string
  member: string
}
export interface Features {
  client_features?: { links?: { privacy?: string; terms?: string } }
  entry?: EntryLinks
  signup: boolean
  invite_required?: boolean
  verify_email?: boolean
  simulation: boolean
  payments: boolean
}
export const key = () => crypto.randomUUID()

export class API {
  readonly session: TabSession
  // A non-secret, tab-local identity for short-lived UI state. Rotate on account change.
  chatScope: object = {}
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
    this.chatScope = {}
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

  async renew() {
    const id = this.session.id
    const result = await this.request<{ expires: number }>('/v1/admin/session/renew', {})
    if (id && this.session.id === id) await this.session.extend(result.expires)
  }
  private async sign(headers: Headers, method: string, path: string, body: string) {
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
  }
  async chatEvents(admin: boolean, signal: AbortSignal, notify: () => void) {
    // The composer can mount before a guest credential exists. Let the
    // stream retry after the handshake instead of issuing an anonymous GET.
    if (!this.token) throw new Error('offline')
    const path = admin ? '/v1/admin/support/events' : '/v1/support/events'
    const headers = new Headers({ Accept: 'text/event-stream' })
    await this.sign(headers, 'GET', path, '')
    const response = await fetch(path, {
      headers,
      signal,
      cache: 'no-store',
      mode: 'same-origin',
      redirect: 'error',
      credentials: 'omit',
    })
    if (
      !response.ok ||
      !response.body ||
      !response.headers.get('content-type')?.startsWith('text/event-stream')
    )
      throw new Error('offline')
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
    let pending = ''
    try {
      while (!signal.aborted) {
        const { done, value } = await reader.read()
        if (done) return
        pending += value
        const frames = pending.split('\n\n')
        pending = frames.pop() || ''
        if (frames.includes('data: sync')) notify()
      }
    } finally {
      await reader.cancel()
    }
  }
  async draftStream<T>(input: unknown, signal: AbortSignal, onText: (text: string) => void): Promise<T> {
    const path = '/v1/admin/support/ai/draft'
    const headers = new Headers({ Accept: 'application/x-ndjson', 'Content-Type': 'application/json' })
    const body = JSON.stringify(input)
    await this.sign(headers, 'POST', path, body)
    const res = await fetch(path, {
      method: 'POST',
      headers,
      body,
      signal,
      cache: 'no-store',
      mode: 'same-origin',
      redirect: 'error',
      credentials: 'omit',
    })
    if (!res.ok) throw new Fault((await res.json()).code || 'failed')
    if (!res.headers.get('content-type')?.startsWith('application/x-ndjson')) return res.json()
    const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
    let pending = '',
      text = ''
    try {
      for (;;) {
        const { done, value } = await reader.read()
        if (done) throw new Fault('failed')
        const lines = (pending + value).split('\n')
        pending = lines.pop() || ''
        for (const line of lines) {
          if (!line.trim()) continue
          const event = JSON.parse(line)
          if (event.error) throw new Fault(event.error)
          if (event.answer) return event.answer
          if (event.delta) text += event.delta
        }
        onText(text)
      }
    } finally {
      await reader.cancel()
    }
  }
  async downloadBackup(id: string) {
    if (!/^[a-f0-9]{48}$/.test(id)) throw new Fault('invalid_input')
    const path = '/v1/admin/backups/' + id + '/download'
    const headers = new Headers({ 'Content-Type': 'application/json' })
    await this.sign(headers, 'POST', path, '{}')
    const res = await fetch(path, {
      method: 'POST',
      headers,
      body: '{}',
      credentials: 'omit',
      mode: 'same-origin',
      redirect: 'error',
    })
    if (!res.ok) throw new Fault('not_found')
    const a = document.createElement('a')
    a.href = URL.createObjectURL(await res.blob())
    a.download = 'fastcat-' + id + '.dump.age'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 60000)
  }
  async previewMigration<T>(panel: File, devices?: File, extra?: File, avatars?: File): Promise<T> {
    const path = '/v1/admin/migration/preview'
    const form = new FormData()
    form.set('panel', panel)
    if (devices) form.set('devices', devices)
    if (extra) form.set('extra', extra)
    if (avatars) form.set('avatars', avatars)
    const hashes = []
    for (const file of avatars ? [panel, devices, extra, avatars] : [panel, devices, extra]) {
      hashes.push(
        hex(
          new Uint8Array(
            await crypto.subtle.digest('SHA-256', file ? await file.arrayBuffer() : new ArrayBuffer(0)),
          ),
        ),
      )
    }
    const body = hashes.join('')
    const headers = new Headers({ 'X-FCP-Files': body })
    await this.sign(headers, 'POST', path, body)
    const res = await fetch(path, {
      method: 'POST',
      headers,
      body: form,
      credentials: 'omit',
      mode: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
      signal: AbortSignal.timeout(1100000),
    })
    if (!res.ok) throw Error('备份上传失败，请检查文件大小、登录状态或反向代理限制')
    return res.json()
  }
  async request<T>(
    path: string,
    data?: unknown,
    method = data === undefined ? 'GET' : 'POST',
    verifying = false,
  ): Promise<T> {
    if (!/^\/v1\/[a-zA-Z0-9_/-]+$/.test(path)) throw new Fault('invalid_input')
    const headers = new Headers({ Accept: 'application/json' })
    const body = data === undefined ? '' : JSON.stringify(data)
    if (data !== undefined) headers.set('Content-Type', 'application/json')
    const token = this.token
    await this.sign(headers, method, path, body)
    const response = await fetch(path, {
      method,
      headers,
      body: data === undefined ? undefined : body,
      cache: 'no-store',
      mode: 'same-origin',
      redirect: 'error',
      credentials: path === '/v1/admin/backups/google' ? 'same-origin' : 'omit',
      signal: AbortSignal.timeout(
        path === '/v1/admin/migration/stage'
          ? 975000
          : path.startsWith('/v1/admin/cloud-desk/') || path.startsWith('/v1/admin/releases/')
            ? 165000
            : 20000,
      ),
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
        if (this.consoleMode && response.headers.get('X-FCP-Session') !== 'expired') {
          if (verifying) throw new Fault('failed')
          const check = await this.request<Staff>('/v1/admin/me', undefined, 'GET', true)
          if (path === '/v1/admin/me') return check as T
          throw new Fault('failed')
        }
        this.clear()
        this.expired()
      }
      if (response.status === 403 && this.consoleMode && path !== '/v1/admin/navigation')
        window.dispatchEvent(new Event('fastcat-permission'))
      if (code === 'cloud_request' && path.startsWith('/v1/admin/cloud-desk/')) {
        const failure = JSON.parse(raw)
        throw Object.assign(new CloudError(failure.message || '云资源操作未完成'), {
          details: failure.details,
        })
      }
      const names =
        code === 'plan_requires_line'
          ? JSON.parse(raw)
              ?.plans?.map((p: { name: string }) => p.name)
              .join('、')
          : undefined
      throw new Fault(code || 'failed', names)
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
    const scope = this.chatScope
    const session = await this.request<Session>('/v1/support/guest', {
      public_key: await this.publicKey(),
    })
    if (this.chatScope !== scope || this.token) throw new Fault('forbidden')
    this.token = session.token
    this.guest = true
  }
  async login(email: string, password: string, invite?: string, code?: string, remember = false) {
    const visitor = this.guest ? this.token : ''
    this.token = ''
    try {
      if (invite !== undefined && !this.consoleMode)
        await this.request('/v1/auth/register', { email, password, invite, code })
      const body: Login = {
        email,
        password,
        name: webText('快猫网页版', 'FastCat Web'),
        public_key: await this.publicKey(),
      }
      const session = this.consoleMode
        ? await this.request<StaffAuth>('/v1/staff/login', { ...body, browser: true, remember })
        : await this.request<Session>('/v1/auth/web', body)
      if ('staff' in session) this.staff = session.staff
      this.token = session.token
      await this.session.save(session.token, session.expires, this.identity!, remember)
    } catch (e) {
      this.token = visitor
      throw e
    }
    this.chatScope = {}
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
    this.chatScope = {}
    this.session.clear()
    this.token = ''
    this.guest = false
    this.staff = undefined
    this.identity = undefined
  }
}
