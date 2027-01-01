import Foundation

enum Value: Equatable, Sendable, Codable, ExpressibleByStringLiteral, ExpressibleByIntegerLiteral,
  ExpressibleByBooleanLiteral
{
  case none
  case object([String: Value])
  case array([Value])
  case string(String)
  case number(Int)
  case double(Double)
  case bool(Bool)

  init(stringLiteral value: String) { self = .string(value) }
  init(integerLiteral value: Int) { self = .number(value) }
  init(booleanLiteral value: Bool) { self = .bool(value) }
  init(from decoder: Decoder) throws {
    let c = try decoder.singleValueContainer()
    if c.decodeNil() {
      self = .none
    } else if let b = try? c.decode(Bool.self) {
      self = .bool(b)
    } else if let n = try? c.decode(Int.self) {
      self = .number(n)
    } else if let n = try? c.decode(Double.self) {
      self = .double(n)
    } else if let v = try? c.decode(String.self) {
      self = .string(v)
    } else if let v = try? c.decode([Value].self) {
      self = .array(v)
    } else {
      self = .object(try c.decode([String: Value].self))
    }
  }
  func encode(to encoder: Encoder) throws {
    var c = encoder.singleValueContainer()
    switch self {
    case .none: try c.encodeNil()
    case .object(let o): try c.encode(o)
    case .array(let a): try c.encode(a)
    case .number(let n): try c.encode(n)
    case .double(let n): try c.encode(n)
    case .string(let s): try c.encode(s)
    case .bool(let b): try c.encode(b)
    }
  }
  var string: String {
    if case .string(let s) = self { return s }
    return ""
  }
  var int: Int {
    if case .number(let n) = self { return n }
    return 0
  }
  var flag: Bool {
    if case .bool(let b) = self { return b }
    return false
  }
  var items: [Value] {
    if case .array(let a) = self { return a }
    return []
  }
  var fields: [String: Value] {
    if case .object(let d) = self { return d }
    return [:]
  }
  subscript(key: String) -> Value { fields[key] ?? .none }
  var id: String { self["id"].string }
  var name: String { self["name"].string }
  var price: String { String(format: "¥%.2f", Double(int) / 100) }
  var bytes: String {
    int == 0 ? "0 KB" : ByteCountFormatter.string(fromByteCount: Int64(int), countStyle: .binary)
  }
  var date: String {
    guard int > 0 else { return tr("未开通") }
    return Date(timeIntervalSince1970: Double(int)).formatted(
      .dateTime.year().month(.twoDigits).day(.twoDigits).locale(
        Locale(identifier: InterfaceLanguage.usesEnglish ? "en_GB" : "zh_CN")
      )
    )
  }
}
typealias Fields = [String: Value]
struct Failure: LocalizedError, Sendable {
  let code: String
  init(_ code: String) { self.code = code }
  func deskMessage(submittingCredentials: Bool) -> String {
    guard code == "unauthorized" else { return localizedDescription }
    return submittingCredentials ? tr("账号或密码错误") : tr("登录已过期，请重新登录")
  }
  var errorDescription: String? {
    [
      "update_permission": tr("安装目录不可写，请确认权限或手动安装。"),
      "update_busy": tr("更新程序正在运行。"),
      "update_key": tr("此版本需要更新的安装程序，请从官网下载。"),
      "update_updater": tr("此版本需要更新的安装程序，请从官网下载。"),
      "update_untrusted": tr("无法验证安装包签名，请联系管理员。"),
      "update_system": tr("当前系统版本过低"),
      "invalid_promo_code": tr("优惠码无效"),
      "coupon_unavailable": tr("优惠券已领完、暂停或过期"),
      "coupon_limit": tr("已达到领取上限"),
      "gift_pending_order": tr("请先完成或取消待支付订单"),
      "gift_requires_plan": tr("需要有效套餐"),
      "gift_redeemed": tr("你已兑换过此卡"),
      "gift_already_scheduled": tr("已有预约套餐"),
      "withdrawal_minimum": tr("未达到最低提现金额"),
      "transfer_disabled": tr("当前不可划转佣金"),
      "withdrawal_disabled": tr("当前不可提现"),
      "email_alias_blocked": tr("请使用不含加号或英文句点的邮箱前缀"),
      "email_domain_blocked": tr("该邮箱后缀暂不支持注册"),
      "payment_method_required": tr("选择支付方式"),
      "invalid_code": tr("验证码无效或已过期"), "mail_disabled": tr("邮件验证暂未开放，请联系客服"),
      "wrong_password": tr("当前密码不正确"), "unsettled": tr("请先结清余额、佣金和待处理的订单或提现。"),
      "no_reply": tr("没有匹配的已发布回复"), "forbidden": tr("当前没有此操作权限或授权已失效"),
      "image_size": tr("请使用不超过 512 KB 的图片"),
      "unauthorized": tr("登录信息无效，请重新登录"), "invalid_input": tr("请检查输入内容"),
      "device_limit": tr("已达到设备上限，请先在网页移除一台设备"), "timeout": tr("连接超时，请重试"),
      "tunnel_interrupted": tr("VPN 连接已中断，请重新连接。"),
      "no_line": tr("线路暂时不可用，请稍后刷新。"),
      "temporarily_unavailable": tr("线路暂时不可用，请稍后刷新。"),
      "manual_only": tr("当前节点仅支持手动选择，请指定一个节点。"),
      "group_empty": tr("该分组暂无可用线路"),
      "group_unreachable": tr("组内线路连接失败，未切换到其他地区。"),
      "no_authorized_line": tr("当前套餐尚未分配线路，请刷新或联系在线客服。"),
      "no_plan": tr("尚未开通套餐"), "expired": tr("套餐已到期"),
      "quota_exhausted": tr("本周期流量已用完"),
      "qr_expired": tr("二维码已失效，请在待登录设备上刷新。"),
      "credit_unverified": tr("原套餐记录不完整，请先联系客服核对折抵。"),
      "change_disabled": tr("当前套餐不支持此变更。"),
      "downgrade_disabled": tr("当前套餐不支持降级，请在到期后购买。"),
      "reconfirm": tr("报价已变化，请重新确认"), "pending": tr("请在手机上确认登录"), "storage": tr("无法访问安全存储"),
      "configuration": tr("暂时无法取得可信的服务配置，请检查网络并重试。"),
      "config_unavailable": tr("暂时无法获取更新，已保留上次有效配置。"),
      "config_expired": tr("服务配置已过期，请联网重试。"), "config_invalid": tr("服务配置验签未通过。"),
      "config_rollback": tr("服务配置版本过旧，已忽略。"), "config_conflict": tr("多个来源的配置版本冲突。"),
      "update_changed": tr("更新信息已变更，请重新检查。"),
      "update_required": tr("请更新应用后继续。"), "proxy_conflict": tr("无法启用系统代理。请检查已有代理设置和系统权限后重试。"),
      "disabled": tr("此功能未开放"), "coupon_ineligible": tr("优惠券不适用于当前订单"), "conflict": tr("状态已变化，请刷新"),
      "payments_disabled": tr("暂未开放在线支付"), "simulator": tr("当前模拟器仅支持受控的连接演练"),
      "remove_devices_first": tr("请先移除超过新套餐上限的设备"),
    ][code] ?? tr("操作未完成，请稍后再试。")
  }
}

// The first sync establishes a baseline. A silent or already viewed item
// still advances it, so changing preferences cannot replay earlier sounds.
struct NoticeSounds {
  private var cursor: Int?
  private var delivered: [String] = []

  mutating func advance(_ delta: Value, reading: Bool) -> Bool {
    guard case .number(let next) = delta["cursor"] else { return false }
    defer { cursor = max(cursor ?? 0, next) }
    guard let cursor else { return false }
    return delta["message"].int > cursor || (!reading && delta["support"].int > cursor)
  }

  mutating func accept(_ id: String) -> Bool {
    guard !delivered.contains(id) else { return false }
    if delivered.count >= 64 { delivered.removeFirst() }
    delivered.append(id)
    return true
  }
}
