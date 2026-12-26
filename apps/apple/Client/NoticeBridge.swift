import SwiftUI
@preconcurrency import UserNotifications

#if FCP_DESK
  typealias InboxModel = DeskModel
#else
  typealias InboxModel = Member
#endif

// Push payloads are hints only. Always re-fetch from the current user's
// authenticated inbox before following a destination.
@MainActor final class NoticeBridge: NSObject, UNUserNotificationCenterDelegate {
  static let shared = NoticeBridge()
  weak var owner: InboxModel?
  private let setting = "FastCat.push.enabled"
  private let install = "FastCat.push.installation"
  private var pending: Int?
  #if !FCP_DESK
    private var pendingThread = ""
  #endif
  private var registration = ""
  private var accepted: Date?
  private var requested: Date?
  private var deviceToken = ""
  private var tokenInFlight = false
  private var localPermission = false
  var os: String {
    #if os(macOS)
      return "macos"
    #elseif os(tvOS)
      return "tvos"
    #else
      return "ios"
    #endif
  }
  private var device: String {
    if let id = UserDefaults.standard.string(forKey: install) { return id }
    let value = UUID().uuidString
    UserDefaults.standard.set(value, forKey: install)
    return value
  }
  func attach(_ model: InboxModel) {
    owner = model
    UNUserNotificationCenter.current().delegate = self
  }
  func clear() {
    registration = ""
    accepted = nil
    requested = nil
    pending = nil
    #if !FCP_DESK
      pendingThread = ""
    #endif
    #if !os(tvOS)
      UNUserNotificationCenter.current().removeAllDeliveredNotifications()
    #endif
    badge(0)
  }
  func unbind(_ model: InboxModel) async {
    if model.signedIn && model.pushOptIn {
      _ = try? await model.api.call("noticeUnregister", ["device_id": .string(device)])
    }
  }
  func change(_ model: InboxModel, enable: Bool) async {
    let generation = model.sessionGeneration
    if enable {
      do {
        #if os(tvOS)
          let allowed = try await UNUserNotificationCenter.current().requestAuthorization(options: [
            .badge
          ])
        #else
          let allowed = try await UNUserNotificationCenter.current().requestAuthorization(options: [
            .badge, .alert, .sound,
          ])
        #endif
        guard model.signedIn, generation == model.sessionGeneration else { return }
        guard allowed else {
          model.pushDescription = tr("系统通知未授权")
          return
        }
      } catch {
        model.pushDescription = tr("系统通知未授权")
        return
      }
    } else {
      do {
        _ = try await model.api.call("noticeUnregister", ["device_id": .string(device)])
      } catch {
        model.handle(error)
        return
      }
      guard generation == model.sessionGeneration else { return }
      clear()
      #if os(macOS)
        NSApplication.shared.unregisterForRemoteNotifications()
      #else
        UIApplication.shared.unregisterForRemoteNotifications()
      #endif
    }
    UserDefaults.standard.set(enable, forKey: setting)
    await refresh(model)
    await model.syncNotices()
  }
  func refresh(_ model: InboxModel) async {
    model.pushOptIn = UserDefaults.standard.bool(forKey: setting)
    guard model.pushOptIn else {
      model.localAlerts = false
      model.pushDescription = tr("本机已关闭通知")
      return
    }
    let generation = model.sessionGeneration
    let settings = await UNUserNotificationCenter.current().notificationSettings()
    guard model.signedIn, generation == model.sessionGeneration else { return }
    localPermission =
      settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional
    if !localPermission {
      if registration != "" || requested == nil {
        do {
          _ = try await model.api.call("noticeUnregister", ["device_id": .string(device)])
          registration = ""
          requested = Date()
        } catch { return }
      }
      model.localAlerts = false
      model.pushDescription = tr("系统通知未授权")
      return
    }
    model.localAlerts = registration.isEmpty
    if model.localAlerts { model.pushDescription = fallbackDescription }
    #if FCP_REMOTE_PUSH
      if requested == nil || Date().timeIntervalSince(requested ?? .distantPast) > 3600 {
        requested = Date()
        #if os(macOS)
          NSApplication.shared.registerForRemoteNotifications()
        #else
          UIApplication.shared.registerForRemoteNotifications()
        #endif
      }
      await bind()
    #endif
  }
  func token(_ value: Data) {
    deviceToken = value.map { String(format: "%02x", $0) }.joined()
    Task { await bind() }
  }
  private func bind() async {
    guard let owner, owner.signedIn, owner.pushOptIn, localPermission, !deviceToken.isEmpty,
      !tokenInFlight
    else { return }
    let lang = InterfaceLanguage.usesEnglish ? "en" : "zh"
    let key = deviceToken + lang + String(owner.sessionGeneration)
    guard registration != key || Date().timeIntervalSince(accepted ?? .distantPast) > 3600 else {
      return
    }
    tokenInFlight = true
    defer { tokenInFlight = false }
    let generation = owner.sessionGeneration
    #if DEBUG
      let environment = "sandbox"
    #else
      let environment = "production"
    #endif
    #if FCP_DESK
      let platform = ""
    #elseif FCP_MAC_TUNNEL
      let platform = "macos-vpn"
    #else
      let platform = os
    #endif
    do {
      let status = try await owner.api.call(
        "noticeRegister",
        [
          "device_id": .string(device), "provider": "apns", "platform": .string(platform),
          "token": .string(deviceToken), "environment": .string(environment),
          "language": .string(lang), "enabled": true,
        ])
      guard generation == owner.sessionGeneration, owner.pushOptIn else { return }
      if status["configured"]["apns"].flag {
        owner.localAlerts = false
        registration = key
        accepted = Date()
        owner.pushDescription = tr("推送已连接")
      } else {
        _ = try await owner.api.call("noticeUnregister", ["device_id": .string(device)])
        registration = ""
        owner.localAlerts = true
        owner.pushDescription = fallbackDescription
      }
    } catch { if generation == owner.sessionGeneration { owner.pushDescription = tr("推送待连接") } }
  }
  private var fallbackDescription: String {
    #if FCP_DESK
      tr("可在收件箱查看，暂未连接远程推送")
    #else
      tr("应用运行时接收")
    #endif
  }
  func badge(_ value: Int) {
    #if os(macOS)
      NSApplication.shared.dockTile.badgeLabel = value > 0 ? String(value) : nil
    #else
      if #available(iOS 16, tvOS 16, *) {
        UNUserNotificationCenter.current().setBadgeCount(value)
      } else {
        UIApplication.shared.applicationIconBadgeNumber = value
      }
    #endif
  }
  func localAlert(_ message: Int) async {
    guard localPermission, let owner, owner.signedIn, owner.pushOptIn else { return }
    let content = UNMutableNotificationContent()
    #if !os(tvOS)
      content.userInfo = ["messageId": String(message), "type": "notification"]
    #endif
    content.badge = NSNumber(value: owner.noticeUnread)
    #if !os(tvOS)
      content.title = "FastCat"
      content.body = tr("有一条新消息")
      content.sound = .default
    #endif
    try? await UNUserNotificationCenter.current().add(
      UNNotificationRequest(identifier: "notice-" + String(message), content: content, trigger: nil)
    )
  }
  #if !os(tvOS)
    nonisolated func userNotificationCenter(
      _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
      withCompletionHandler completionHandler: @escaping () -> Void
    ) {
      let info = response.notification.request.content.userInfo
      #if FCP_DESK
        let legacy = "conversation.message"
      #else
        let legacy = "support.reply"
        let thread = info["conversationId"] as? String ?? ""
      #endif
      let kind = info["type"] as? String
      let id =
        kind == legacy ? 0 : kind == "notification" ? Int(info["messageId"] as? String ?? "") : nil
      if let id, id >= 0 {
        Task { @MainActor in
          #if !FCP_DESK
            guard id > 0 || kind == legacy else { return }
            self.pendingThread = thread
          #endif
          self.pending = id
          await self.openPending()
        }
      }
      completionHandler()
    }
  #endif
  nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter, willPresent notification: UNNotification,
    withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
  ) {
    Task { @MainActor in await self.owner?.syncNotices() }
    #if os(tvOS)
      completionHandler([.badge])
    #else
      completionHandler([.banner, .badge])
    #endif
  }
  func openPending() async {
    guard let id = pending, let owner, owner.signedIn, owner.ready else { return }
    #if !FCP_DESK
      guard !owner.missingConfiguration, !owner.update["required"].flag else { return }
      let thread = pendingThread
      pendingThread = ""
    #endif
    pending = nil
    if id == 0 {
      #if FCP_DESK
        await owner.openStaffNotice(.none)
      #else
        await owner.openSupportNotice(thread: thread)
      #endif
      return
    }
    let generation = owner.sessionGeneration
    do {
      let response = try await owner.api.call("noticePage", ["message": .number(id)])
      guard generation == owner.sessionGeneration, owner.signedIn else { return }
      guard let target = response["items"].items.first, target["id"].int == id else {
        owner.sheet = .notices
        return
      }
      #if !FCP_DESK
        if target["destination"].string == "support" {
          await owner.openSupportNotice(thread: target["resource"].string)
          return
        }
        if target["destination"].string == "announcement", !target["resource"].string.isEmpty {
          owner.openAnnouncement(target["resource"].string)
          return
        }
      #endif
      try await owner.markNotices([target], read: true)
      guard generation == owner.sessionGeneration else { return }
      #if FCP_DESK
        await owner.openStaffNotice(target)
      #else
        owner.followNotice(target["destination"].string)
      #endif
    } catch { if generation == owner.sessionGeneration { owner.sheet = .notices } }
  }
}
#if !os(macOS)
  @MainActor final class MobileNoticeDelegate: NSObject, UIApplicationDelegate {
    func application(
      _ application: UIApplication,
      didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
      UNUserNotificationCenter.current().delegate = NoticeBridge.shared
      return true
    }
    func application(
      _ application: UIApplication,
      didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
    ) { NoticeBridge.shared.token(deviceToken) }
  }
#endif
