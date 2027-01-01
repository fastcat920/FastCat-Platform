import Combine
import Foundation

#if !os(tvOS)
  struct RememberedLogin: Codable {
    let email: String
    let password: String
    static let preference = "login.remember"
    static var enabled: Bool { UserDefaults.standard.bool(forKey: preference) }

    static func load() throws -> Self? {
      guard let data = try Vault.read(Vault.rememberedLogin) else { return nil }
      return try JSONDecoder().decode(Self.self, from: data)
    }

    func save() throws {
      try Vault.save(Vault.rememberedLogin, JSONEncoder().encode(self))
    }

    static func forget() throws {
      try Vault.save(Vault.rememberedLogin, Data())
    }
  }
#endif

enum Sheet: String, Identifiable {
  case article, notices, support, documents, devices, shop, qr, signup, orders, lines, wallet, redeem, news, rewards, giftHistory,
    deposit, password, recovery, emailChange, closure, avatar,
    transfer, withdraw, withdrawals, coupons, ledger, checkout, account, inviteHistory, commission
  var id: String { rawValue }
  var title: String {
    switch self {
    case .support: tr("在线客服")
    case .documents: tr("使用文档")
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
// Native stacks on iPhone / Apple TV and the detail column on Mac use the
// same routes. A repeated destination unwinds to its existing instance.
enum MemberPage: Hashable {
  case screen(Sheet)
  case tool(ToolPage)
  #if os(macOS)
    case guide(GuideDestination)
    case order(String)
    case resolver(DNSGroup)
  #endif

  var title: String {
    switch self {
    case .screen(let page): page.title
    case .tool(let page): page.title
    #if os(macOS)
      case .guide(let document): document.title
      case .order: tr("订单详情")
      case .resolver(let group):group.title
    #endif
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
    @Published var endpoint = ""
  #endif
  @Published var remote = Value.none {
    didSet { if oldValue["features"]["support"].flag != supportEnabled { updateAppIcon() } }
  }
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
      if manual && update.fields.isEmpty { feedback.show(tr("已是最新版本")) }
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
  private(set) var unreadScope = ""
  private let unreadKey = "FastCat.unread.v1"

  // A single snapshot, scoped to the authenticated session. Never store message content.
  func restoreUnread(_ state: Value) {
    let scope = state["unreadScope"].string
    guard !scope.isEmpty, scope != unreadScope else { return }
    if let data = UserDefaults.standard.data(forKey: unreadKey),
       let cached = try? JSONDecoder().decode(Value.self, from: data), cached["scope"].string == scope {
      unifiedRewards = cached["unified"].flag
      noticeUnread = max(0, cached["notices"].int)
      unread = supportEnabled ? max(0, cached["support"].int) : 0
    }
    unreadScope = scope
    updateAppIcon()
  }

  var iconUnread: Int { tabUnread(0) }

  func updateAppIcon() {
    guard signedIn, !unreadScope.isEmpty else { return }
    #if !os(macOS)
      guard pushOptIn else { return }
    #endif
    NoticeBridge.shared.badge(iconUnread)
  }

  private func persistUnread() {
    guard signedIn, !unreadScope.isEmpty else { return }
    updateAppIcon()
    let snapshot = Value.object(["scope": .string(unreadScope), "support": .number(unread),
                                 "notices": .number(noticeUnread), "unified": .bool(unifiedRewards)])
    if let data = try? JSONEncoder().encode(snapshot) {
      UserDefaults.standard.set(data, forKey: unreadKey)
    }
  }

  @Published var unread = 0 { didSet { if oldValue != unread { persistUnread() } } }
  private var inboxBusy = false
  private var inboxPending = false
  func syncInbox() async {
    if inboxBusy { inboxPending = true; return }
    inboxBusy = true
    defer { inboxBusy = false }
    repeat {
      inboxPending = false
      if !(await fetchInbox()), !Task.isCancelled, !inboxPending {
        do { try await Task.sleep(nanoseconds: 1_000_000_000) } catch { return }
        _ = await fetchInbox()
      }
    } while inboxPending
  }

  private func fetchInbox() async -> Bool {
    guard supportEnabled, signedIn, sheet != .support, !Task.isCancelled else { return true }
    let generation = sessionGeneration
    do {
      let info = try await api.call("supportStatus")
      if signedIn, !Task.isCancelled, generation == sessionGeneration, supportEnabled, sheet != .support {
        unread = info["unread"].int
      }
    } catch let failure as Failure where failure.code == "unauthorized" {
      if generation == sessionGeneration { handle(failure) }
    } catch { return false }
    return true
  }
  @Published var unifiedRewards = false { didSet { if oldValue != unifiedRewards { persistUnread() } } }
  var offerUnread: Int { unifiedRewards ? 0 : snapshot["marketing"]["unread"].int }
  @Published var storeAnnouncement = Value.none
  @Published var headlines: [Value] = []
  @Published var announcement = Value.none
  @Published var announcementVersion = ""
  @Published var selectedAnnouncement = ""
  @Published var inboxCounts: (messages: Int, announcements: Int)?
  @Published var noticeUnread = 0 { didSet { if oldValue != noticeUnread { persistUnread() } } }
  @Published var noticeLatest = 0
  @Published var inboxRead = InboxReadState()
  var noticesPending = false
  @Published var pushOptIn = false
  @Published var pushDescription = tr("本机已关闭通知")
  var syncingNotices = false
  var localAlerts = false
  var inboxBadge: Int { noticeUnread + offerUnread }

  func tabUnread(_ index: Int) -> Int {
    // The inbox owns these notifications. Their deep-link destinations are not extra unread items.
    index == 0 ? inboxBadge + (supportEnabled ? unread : 0) : 0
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
  private var overview = OverviewRefresh()

  func reloadIfStale() async {
    guard signedIn, overview.needsRefresh(now: ProcessInfo.processInfo.systemUptime) else { return }
    await reload()
  }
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
      let previousLine = selected, previousGroup = group
      let delta = try await api.call(
        "networkSync", ["version": .string(version), "force": .bool(force),
                        "line": .string(previousLine), "group": .string(previousGroup)])
      guard !Task.isCancelled, generation == sessionGeneration, signedIn,
        version == network["version"].string, delta["changed"].flag
      else { return }
      if delta["reset_selection"].flag, selected == previousLine, group == previousGroup {
        selected = ""
        group = ""
        savedName = ""
      }
      applyLines(delta["network"])
    } catch let error as Failure where error.code == "unauthorized" {
      if generation == sessionGeneration && signedIn { handle(error) }
    } catch {}  // Keep the last authorized display on a transient outage.
  }
  @Published var ready = false
  @Published var signedIn = false
  @Published var legacyUnavailable = false
  @Published var local = false
  @Published var busy = false
  private(set) var connectedAt: Date?
  @Published var connected = false {
    didSet { if oldValue != connected { connectedAt = connected ? Date() : nil } }
  }
  @Published var connecting = false
  @Published var switchingTo = ""
  @Published var homeSamples: Fields = [:]
  var homeSampleVersion = ""
  @Published var actualID = ""
  @Published var actualName = ""
  @Published var savedName = ""
  @Published var recovering = false
  @Published var failedGroup = false
  @Published var snapshot = Value.none {
    didSet { if !unifiedRewards && oldValue["marketing"]["unread"].int != offerUnread { updateAppIcon() } }
  }
  let feedback = MemberFeedback()
  @Published var message: String?
  #if os(macOS)
    var dnsDraft = DNSDraft()
  #endif
  @Published var memberPath: [MemberPage] = [] {
    didSet {
      if oldValue != memberPath { feedback.clear() }
      #if os(macOS)
        if oldValue.contains(.tool(.dns)) && !memberPath.contains(.tool(.dns)) { dnsDraft = DNSDraft() }
      #endif
    }
  }
  @Published var loginSheet: Sheet? {
    didSet { if oldValue != loginSheet { feedback.clear() } }
  }

  // Keep the existing account, notification and tunnel entry points. Login
  // dialogs must not become destinations in the next account's navigation.
  var sheet: Sheet? {
    get {
      if !signedIn { return loginSheet }
      if case .screen(let page) = memberPath.last { return page }
      return nil
    }
    set {
      guard let page = newValue else {
        if !memberPath.isEmpty { memberPath.removeAll() }
        loginSheet = nil
        return
      }
      if signedIn { visit(.screen(page)) }
      else { loginSheet = page }
    }
  }

  func visit(_ page: MemberPage) {
    if let index = memberPath.firstIndex(of: page) {
      memberPath.removeSubrange((index + 1)...)
    } else {
      memberPath.append(page)
    }
  }

  func back(from page: MemberPage) {
    if memberPath.last == page { memberPath.removeLast() }
  }

  @Published var tab = 0 {
    didSet {
      guard tab != oldValue else { return }
      feedback.clear()
      if !memberPath.isEmpty { memberPath.removeAll() }
    }
  }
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
    feedback.clear()
    unreadScope = ""
    UserDefaults.standard.removeObject(forKey: unreadKey)
    #if os(macOS) && !FCP_MAC_TUNNEL
      restoreTask?.cancel()
      restoreTask = nil
      pendingRestore = false
    #endif
    NoticeBridge.shared.clear()
    inboxCounts = nil
    noticeUnread = 0
    storeAnnouncement = .none
    overview = OverviewRefresh()
    homeSamples = [:]
    homeSampleVersion = ""
    headlines = []
    announcement = .none
    announcementVersion = ""
    selectedAnnouncement = ""
    unifiedRewards = false
    noticeLatest = 0
    inboxRead = InboxReadState()
    noticesPending = false
    inboxTab = .all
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
    #if FCP_SYSTEM_TUNNEL
      useTunnel = false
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
      restoreUnread(state)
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
    let id = overview.begin()
    let next: Value
    do {
      next = try await api.call("overview")
    } catch {
      guard generation == sessionGeneration,
        overview.complete(id, success: false, now: ProcessInfo.processInfo.systemUptime) else { return }
      throw error
    }
    guard signedIn, generation == sessionGeneration,
      overview.complete(id, success: true, now: ProcessInfo.processInfo.systemUptime) else { return }
    let previous = network["version"].string
    snapshot = next
    reconcileLines(previous: previous)
  }
  func resumeAccount() async {
    guard signedIn else { return }
    guard overview.needsRefresh(now: ProcessInfo.processInfo.systemUptime, foreground: true) else {
      await health()
      return
    }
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
  #if !os(tvOS)
    @Published var loginRevision = 0

    func forgetLogin(matching email: String? = nil) {
      guard !local else { return }
      do {
        if let email, let login = try RememberedLogin.load(),
          login.email.caseInsensitiveCompare(email.trimmingCharacters(in: .whitespacesAndNewlines)) != .orderedSame {
          return
        }
        try RememberedLogin.forget()
        loginRevision += 1
      } catch { handle(error) }
    }
  #endif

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
      let state = try await api.call("login", values)
      restoreUnread(state)
      restoreChoice(state)
      #if !os(tvOS)
        if !local && RememberedLogin.enabled {
          do {
            try RememberedLogin(email: email.trimmingCharacters(in: .whitespacesAndNewlines),
                                password: password).save()
          } catch { handle(error) }
        }
      #endif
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
      let result = try await api.call("logout")
      clear()
      if result["logout_unconfirmed"].flag {
        message = tr("本机已退出，暂未确认名额释放。可在官网或其他设备上移除本机。")
      }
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
