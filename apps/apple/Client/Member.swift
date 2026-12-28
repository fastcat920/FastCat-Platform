import Combine
import Foundation

enum Sheet: String, Identifiable {
  case article, notices, support, documents, devices, shop, qr, signup, orders, lines, wallet, redeem, news, rewards, giftHistory,
    deposit, password, recovery, emailChange, closure, avatar,
    transfer, withdraw, withdrawals, coupons, ledger, checkout, account, inviteHistory, commission
  var id: String { rawValue }
  var title: String {
    switch self {
    case .support: tr("在线客服")
    case .documents: tr("文档")
    case .account: tr("账号信息")
    case .inviteHistory: tr("邀请记录")
    case .commission: tr("佣金明细")
    case .devices: tr("设备管理")
    case .shop: tr("商店")
    case .qr: tr("扫码登录")
    case .signup: tr("注册账号")
    case .recovery: tr("找回密码")
    case .emailChange: tr("修改邮箱")
    case .closure: tr("注销账户")
    case .avatar: tr("更换头像")
    case .orders: tr("订单记录")
    case .lines: tr("选择线路")
    case .wallet: tr("钱包余额")
    case .redeem: tr("兑换礼品卡")
    case .deposit: tr("余额充值")
    case .password: tr("修改密码")
    case .transfer: tr("划转到钱包")
    case .withdraw: tr("申请提现")
    case .withdrawals: tr("提现记录")
    case .coupons: tr("优惠券")
    case .news: tr("旧版权益消息")
    case .article: tr("公告")
    case .notices: tr("消息中心")
    case .rewards: tr("邀请奖励")
    case .giftHistory: tr("礼品卡记录")
    case .ledger: tr("收支明细")
    case .checkout: tr("确认订单")
    }
  }
}
@MainActor
final class Member: ObservableObject {
  let api = API()
  #if !os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL
    let vpn = VPN()
  #endif
  #if os(macOS) && !FCP_MAC_TUNNEL
    @Published var systemProxy = false
    @Published var endpoint = ""
  #endif
  @Published var remote = Value.none
  @Published var missingConfiguration = false
  var showedBuild = 0
  var offeredAt = Date.distantPast
  var updatePolicy: Value { update["desktop"].fields.isEmpty ? update["prompt"] : update["desktop"] }
  var offerDue: Bool {
    let hours = updatePolicy["reminder_hours"].int
    return remote["remind"].flag && (update["build"].int != showedBuild || Date().timeIntervalSince(offeredAt) >= Double(hours > 0 ? hours : 24) * 3600)
  }
  func deferUpdate(ignore: Bool) {
    let build = update["build"]
    Task {
      if let state = try? await api.call(ignore ? "updateIgnore" : "updateLater", ["build": build]) {
        remote = state
      }
    }
  }
  @Published var showingUpdate = false
  #if os(macOS) && !FCP_MAC_TUNNEL
    @Published var showDownload = false
    var foregroundInstall: Fields?
    @Published var installing = false
    @Published var pendingRestore = false
    var restoreTask: Task<Void, Never>?
    #if canImport(Sparkle)
      let installer = SparkleInstaller()
    #endif
    var attemptedIdle = 0
    var backgroundBuild = 0
    @Published var downloadedBuild = 0
  #endif
  @Published var checking = false
  #if FCP_SYSTEM_TUNNEL
    @Published var useTunnel = false
  #endif
  var tunnelActive: Bool {
    #if FCP_SYSTEM_TUNNEL
      guard #available(macOS 13, *) else { return false }
      return useTunnel && !local
    #elseif targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
      return false
    #else
      return true
    #endif
  }
  var mode: String {
    #if os(macOS) && !FCP_MAC_TUNNEL
      "proxy"
    #else
      "vpn"
    #endif
  }
  var update: Value { remote["update"] }
  var visibleTabs: [Int] {
    [0,1,2,3].filter { !($0 == 1 && remote["hide_store"].flag || $0 == 2 && remote["hide_invite"].flag) }
  }
  var diagnosticDraft = ""
  var supportEnabled: Bool { remote["features"]["support"].flag }
  func checkConfiguration(manual: Bool = false, pulse: Bool = false) async {
    guard !checking else { return }
    checking = true
    defer { checking = false }
    do {
      remote = try await api.call(manual ? "remote" : pulse ? "updatePulse" : "foreground")
      if !visibleTabs.contains(tab) { tab = 0 }
      if !supportEnabled { unread = 0; if sheet == .support { sheet = nil } }
      if manual && update.fields.isEmpty { message = tr("已是最新版本") }
    } catch {
      if manual || remote["expires"].int <= Int(Date().timeIntervalSince1970) { handle(error) }
    }
    #if os(macOS) && !FCP_MAC_TUNNEL
      if !manual, await backgroundUpdate() { return }
    #endif
    if !update.fields.isEmpty && (manual || offerDue) && sheet == nil {
      showedBuild = update["build"].int
      offeredAt = Date()
      showingUpdate = true
    }
  }
  @Published var unread = 0
  func syncInbox() async {
    guard supportEnabled, signedIn, sheet != .support else { return }
    let generation = sessionGeneration
    do {
      let info = try await api.call("supportStatus")
      if signedIn, !Task.isCancelled, generation == sessionGeneration, supportEnabled, sheet != .support {
        unread = info["unread"].int
      }
    } catch let failure as Failure where failure.code == "unauthorized" {
      if generation == sessionGeneration { handle(failure) }
    } catch {}
  }
  @Published var unifiedRewards = false
  var offerUnread: Int { unifiedRewards ? 0 : snapshot["marketing"]["unread"].int }
  @Published var storeAnnouncement = Value.none
  @Published var announcement = Value.none
  @Published var announcementVersion = ""
  @Published var selectedAnnouncement = ""
  @Published var noticeUnread = 0
  @Published var noticeLatest = 0
  @Published var pushOptIn = false
  @Published var pushDescription = tr("本机已关闭通知")
  var syncingNotices = false
  var localAlerts = false
  @Published var unreadByTab = Value.none
  func tabUnread(_ index: Int) -> Int {
    switch index {
    case 0:
      let assigned = unreadByTab["store"].int + unreadByTab["invite"].int + unreadByTab["profile"].int
      return max(0, noticeUnread - assigned) + offerUnread
    case 1: return unreadByTab["store"].int
    case 2: return unreadByTab["invite"].int
    case 3: return unreadByTab["profile"].int + (supportEnabled ? unread : 0)
    default: return 0
    }
  }
  private var syncingOffers = false
  func syncOffers() async {
    guard signedIn, !busy, sheet == nil, !syncingOffers, !missingConfiguration, !update["required"].flag else { return }
    let generation = sessionGeneration
    let version = snapshot["marketing"]["version"].string
    guard !version.isEmpty else { return }
    syncingOffers = true
    defer { syncingOffers = false }
    do {
      let delta = try await api.call("marketingSync", ["version": .string(version)])
      guard delta["changed"].flag, !Task.isCancelled, generation == sessionGeneration,
        signedIn, !busy, sheet == nil, version == snapshot["marketing"]["version"].string else { return }
      try await refresh()
    } catch let error as Failure where error.code == "unauthorized" {
      if signedIn && generation == sessionGeneration { handle(error) }
    } catch {}
  }

  private var syncingLines = false
  private(set) var sessionGeneration = 0
  private func reconcileLines(previous: String) {
    // Missing preferences can reappear. Do not silently switch to global automatic.
    if let groupInfo = network["groups"].items.first(where: { $0.id == group }) {
      savedName = groupInfo.name
    } else if !group.isEmpty, let legacy = network["lines"].items.first(where: { $0.id == group }) {
      selected = legacy.id
      group = ""
      savedName = legacy.name
    } else if let fixed = network["lines"].items.first(where: { $0.id == selected }) {
      savedName = fixed.name
    }
    #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
      if network["version"].string != previous { vpn.refreshLines() }
    #endif
  }
  func applyLines(_ fresh: Value) {
    guard signedIn else { return }
    let previous = network["version"].string
    var copy = snapshot.fields
    copy["network"] = fresh
    snapshot = .object(copy)
    reconcileLines(previous: previous)
  }
  func syncLines(force: Bool = false) async {
    guard signedIn, !syncingLines, !missingConfiguration, !update["required"].flag else { return }
    let version = network["version"].string
    let generation = sessionGeneration
    syncingLines = true
    defer { syncingLines = false }
    do {
      let delta = try await api.call(
        "networkSync", ["version": .string(version), "force": .bool(force)])
      guard !Task.isCancelled, generation == sessionGeneration, signedIn,
        version == network["version"].string, delta["changed"].flag
      else { return }
      applyLines(delta["network"])
    } catch let error as Failure where error.code == "unauthorized" {
      if generation == sessionGeneration && signedIn { handle(error) }
    } catch {}  // Keep the last authorized display on a transient outage.
  }
  @Published var ready = false
  @Published var signedIn = false
  @Published var local = false
  @Published var busy = false
  private(set) var connectedAt: Date?
  @Published var connected = false {
    didSet { if oldValue != connected { connectedAt = connected ? Date() : nil } }
  }
  @Published var connecting = false
  @Published var switchingTo = ""
  @Published var actualID = ""
  @Published var actualName = ""
  @Published var savedName = ""
  @Published var recovering = false
  @Published var failedGroup = false
  @Published var snapshot = Value.none
  @Published var message: String?
  @Published var sheet: Sheet?
  @Published var tab = 0
  @Published var routingMode = "rule"
  @Published var changingMode = false
  @Published var selected = ""
  @Published var group = ""
  @Published var product = Value.none
  @Published var coupon = ""
  private(set) var checkoutMonths = -1
  @Published var deposit = 0
  @Published var inboxTab: InboxTab = .all
  var profile: Value { snapshot["account"] }
  var wallet: Value { snapshot["wallet"] }
  var catalog: [Value] { snapshot["store"].items }
  var plan: Value { catalog.first(where: { $0["plan"].string == profile["plan"].string }) ?? .none }
  var network: Value { snapshot["network"] }
  func handle(_ e: Error) {
    if let failure = e as? Failure, failure.code == "unauthorized", signedIn { clear() }
    message = (e as? Failure)?.localizedDescription ?? tr("暂时无法完成，请重试")
  }
  func clear() {
    #if os(macOS) && !FCP_MAC_TUNNEL
      restoreTask?.cancel()
      restoreTask = nil
      pendingRestore = false
    #endif
    NoticeBridge.shared.clear()
    noticeUnread = 0
    unreadByTab = .none
    storeAnnouncement = .none
    announcement = .none
    announcementVersion = ""
    selectedAnnouncement = ""
    unifiedRewards = false
    noticeLatest = 0
    localAlerts = false
    sessionGeneration += 1
    #if os(macOS) && !FCP_MAC_TUNNEL
      endpoint = ""
    #endif
    #if !os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL
      vpn.disconnect()
    #endif
    unread = 0
    signedIn = false
    diagnosticDraft = ""
    connected = false
    actualID = ""
    actualName = ""
    savedName = ""
    routingMode = "rule"
    #if os(macOS) && !FCP_MAC_TUNNEL
      systemProxy = false
      #if FCP_SYSTEM_TUNNEL
        useTunnel = false
      #endif
    #endif
    recovering = false
    switchingTo = ""
    failedGroup = false
    sheet = nil
    snapshot = .none
    selected = ""
    group = ""
    tab = 0
    product = .none
    coupon = ""
    checkoutMonths = -1
    deposit = 0
    inboxTab = .all
  }
  #if os(macOS) && !FCP_MAC_TUNNEL
    @Published private(set) var keychainUnavailable = false
    private var starting = false
  #endif
  private var firstLaunch = true
  func start() async {
    #if os(macOS) && !FCP_MAC_TUNNEL
      guard !starting else { return }
      starting = true
      defer { starting = false }
      keychainUnavailable = false
    #endif
    let allowAuto = firstLaunch
    firstLaunch = false
    do {
      let state = try await api.call("status")
      remote = state["remote"]
      missingConfiguration = false
      if state["proxy_warning"].flag { message = tr("未恢复系统代理，请在系统设置中检查代理选项。") }
      if !remote["update"]["desktop"]["auto_install"].flag && !update.fields.isEmpty && offerDue {
        showingUpdate = true
        showedBuild = update["build"].int
        offeredAt = Date()
      }
      signedIn = state["logged"].flag
      restoreChoice(state)
      local = state["lab"].flag
      #if os(macOS) && !FCP_MAC_TUNNEL
        await consumeUpdateReceipt()
      #endif
      #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
        if tunnelActive {
          try await vpn.restore()
          connected = vpn.connected
          if signedIn && connected { await refreshTunnelStatus() }
          if !signedIn && connected {
            vpn.disconnect()
            connected = false
          }
        }
      #endif
      if signedIn { try await refresh() }
    } catch {
      #if os(macOS) && !FCP_MAC_TUNNEL
        keychainUnavailable = remote.fields.isEmpty && (error as? Failure)?.code == "storage"
      #endif
      missingConfiguration = remote.fields.isEmpty
      if !missingConfiguration { handle(error) }
    }
    ready = true
    if !missingConfiguration { await checkConfiguration() }
    #if !targetEnvironment(simulator)
    #if os(macOS) && !FCP_MAC_TUNNEL
    guard !pendingRestore else { return }
    #endif
    if allowAuto, signedIn, !local, !profile.fields.isEmpty, !update["required"].flag,
       !connected, !connecting, !missingConfiguration,
       let tools = try? await api.call("tools"), tools["auto"].flag, !connected {
      await toggle()
    }
    #endif
  }
  func refresh() async throws {
    let generation = sessionGeneration
    let next = try await api.call("overview")
    guard signedIn, generation == sessionGeneration else { return }
    let previous = network["version"].string
    snapshot = next
    reconcileLines(previous: previous)
  }
  func resumeAccount() async {
    guard signedIn else { return }
    // The foreground overview already includes this device's route version.
    // Keep the existing account refresh and avoid a second list download.
    do {
      try await refresh()
    } catch let error as Failure where error.code == "unauthorized" {
      handle(error)
      return
    } catch {
      await syncLines(force: true)
    }
    await health()
  }
  func reload() async {
    guard signedIn else { return }
    do { try await refresh() } catch { handle(error) }
  }
  func signIn(_ email: String, _ password: String, invite: String? = nil, code: String = "") async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    var values: Fields = [
      "email": .string(email.trimmingCharacters(in: .whitespacesAndNewlines)),
      "password": .string(password),
    ]
    do {
      if let invite {
        values["invite"] = .string(invite)
        values["code"] = .string(code)
        _ = try await api.call("register", values)
        values["invite"] = nil
        values["code"] = nil
      }
      restoreChoice(try await api.call("login", values))
      signedIn = true
      sheet = nil
      try await refresh()
    } catch { handle(error) }
  }
  func logout() async {
    #if !os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL
      vpn.disconnect()
    #endif
    do {
      _ = try await api.call("logout")
      clear()
    } catch { handle(error) }
  }
  func shop(_ plan: Value, coupon: String = "", deposit: Int = 0, months: Int = -1) {
    checkoutMonths = months
    self.product = plan
    self.coupon = coupon
    self.deposit = deposit
    sheet = .checkout
  }
}
