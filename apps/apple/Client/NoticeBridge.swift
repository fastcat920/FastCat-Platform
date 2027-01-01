import SwiftUI
import AudioToolbox
@preconcurrency import UserNotifications

#if FCP_DESK
  typealias InboxModel = DeskModel
#else
  typealias InboxModel = Member
#endif

// Push payloads are hints only. Always re-fetch from the current user's
// authenticated inbox before following a destination.
@MainActor final class NoticeBridge: NSObject, ObservableObject, UNUserNotificationCenterDelegate {
  static let shared = NoticeBridge()
  weak var owner: InboxModel?
  private let setting = "FastCat.push.enabled"
  private static let previewSetting = "FastCat.push.chatPreview"
  @Published private(set) var chatPreview =
    UserDefaults.standard.object(forKey: previewSetting) as? Bool ?? true
  @Published private(set) var previewSupported = false
  @Published private(set) var needsSettings = false
  @Published private(set) var changing = false
  private var retryAfter = Date.distantPast
  private var permissionRevoked = false
  private let install = "FastCat.push.installation"
  private var pending: Int?
  #if !FCP_DESK
    private var pendingThread = ""
  #endif
  private var registration = ""
  private var accepted: Date?
  private var requested: Date?
  private var sounds = NoticeSounds()
  private lazy var ping: SystemSoundID? = {
    guard let url = Bundle.main.url(forResource: "MessagePing", withExtension: "wav") else { return nil }
    var id: SystemSoundID = 0
    guard AudioServicesCreateSystemSoundID(url as CFURL, &id) == kAudioServicesNoError else { return nil }
    return id
  }()
  private func reading(_ thread: String) -> Bool {
    #if FCP_DESK
      owner?.path.last?.id == thread
    #else
      owner?.sheet == .support
    #endif
  }

  var inForeground: Bool {
    #if os(macOS)
      NSApplication.shared.isActive
    #else
      UIApplication.shared.applicationState == .active
    #endif
  }

  func foreground(_ delta: Value, hasSystemAlert: Bool = false) {
    guard sounds.advance(delta, reading: reading(delta["thread"].string)), !hasSystemAlert,
      let owner, owner.signedIn
    else { return }
    guard inForeground else { return }
    // Only inbox events without a system delivery reach this point.
    if let ping { AudioServicesPlaySystemSound(ping) }
  }
  private var deviceToken = ""
  @Published private(set) var tokenInFlight = false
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
    sounds = NoticeSounds()
    registration = ""
    accepted = nil
    requested = nil
    deviceToken = ""
    localPermission = false
    permissionRevoked = false
    previewSupported = false
    needsSettings = false
    retryAfter = .distantPast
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
    guard !changing, model.signedIn else { return }
    changing = true
    defer { changing = false }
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
          // The person just requested alerts. Re-check the OS switch when
          // they return from Settings, including after a previous in-app opt-out.
          #if os(iOS)
            UserDefaults.standard.removeObject(forKey: setting)
          #endif
          needsSettings = true
          model.pushDescription = tr("系统通知未授权")
          return
        }
      } catch {
        guard generation == model.sessionGeneration else { return }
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
    needsSettings = false
    retryAfter = .distantPast
    UserDefaults.standard.set(enable, forKey: setting)
    await refresh(model)
    await model.syncNotices()
  }
  func refresh(_ model: InboxModel) async {
    let generation = model.sessionGeneration
    var choice = UserDefaults.standard.object(forKey: setting) as? Bool
    #if os(iOS) && FCP_REMOTE_PUSH && !targetEnvironment(simulator)
      if choice == nil && model.signedIn && inForeground && !changing {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        guard model.signedIn, generation == model.sessionGeneration, !changing else { return }
        choice = UserDefaults.standard.object(forKey: setting) as? Bool
        if ApplePushPolicy.shouldAsk(
          enabled: choice, active: inForeground, undetermined: settings.authorizationStatus == .notDetermined
        ) {
          // Do not hold up the authenticated inbox while iOS asks permission.
          Task { [weak self] in
            guard let self, generation == model.sessionGeneration,
              UserDefaults.standard.object(forKey: self.setting) == nil else { return }
            await self.change(model, enable: true)
          }
          return
        }
        needsSettings = settings.authorizationStatus == .denied
        if choice == nil && (settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional) {
          UserDefaults.standard.set(true, forKey: setting)
          choice = true
        }
      }
    #endif
    model.pushOptIn = choice == true
    guard model.pushOptIn else {
      model.localAlerts = false
      model.pushDescription = needsSettings ? tr("系统通知未授权") : tr("本机已关闭通知")
      return
    }
    let settings = await UNUserNotificationCenter.current().notificationSettings()
    guard model.signedIn, generation == model.sessionGeneration, model.pushOptIn else { return }
    localPermission =
      settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional
    needsSettings = !localPermission
    if !localPermission {
      model.localAlerts = false
      model.pushDescription = tr("系统通知未授权")
      registration = ""
      requested = nil
      deviceToken = ""
      previewSupported = false
      if !permissionRevoked {
        do {
          _ = try await model.api.call("noticeUnregister", ["device_id": .string(device)])
          guard generation == model.sessionGeneration, !localPermission else { return }
          permissionRevoked = true
        } catch { return }
      }
      return
    }
    if permissionRevoked { retryAfter = .distantPast }
    permissionRevoked = false
    model.localAlerts = registration.isEmpty
    #if FCP_REMOTE_PUSH && !targetEnvironment(simulator)
      if ApplePushPolicy.requestDue(last: requested, token: deviceToken, now: Date()) {
        requested = Date()
        if deviceToken.isEmpty { model.pushDescription = tr("推送待连接") }
        #if os(macOS)
          NSApplication.shared.registerForRemoteNotifications()
        #else
          UIApplication.shared.registerForRemoteNotifications()
        #endif
      }
      await bind()
    #else
      if model.localAlerts { model.pushDescription = fallbackDescription }
    #endif
  }

  func token(_ value: Data) {
    guard localPermission, owner?.pushOptIn == true else { return }
    let next = value.map { String(format: "%02x", $0) }.joined()
    if deviceToken != next {
      deviceToken = next
      registration = ""
      retryAfter = .distantPast
    }
    Task { await bind() }
  }

  func registrationFailed() {
    guard let owner, owner.signedIn, owner.pushOptIn, localPermission else { return }
    requested = Date()
    if deviceToken.isEmpty {
      owner.pushDescription = tr("系统推送注册失败，将自动重试")
    }
  }

  func changePreview(_ enable: Bool) async {
    guard !tokenInFlight, !changing, previewSupported, enable != chatPreview,
      let owner, owner.signedIn, owner.pushOptIn, localPermission else { return }
    chatPreview = enable
    // A previous attempt may have reached the server without a response.
    // Always confirm the new choice, even if it matches the last receipt.
    accepted = nil
    owner.pushDescription = tr("正在同步通知偏好…")
    UserDefaults.standard.set(enable, forKey: Self.previewSetting)
    retryAfter = .distantPast
    await bind()
  }

  private func bind() async {
    guard let owner, owner.signedIn, owner.pushOptIn, localPermission, !deviceToken.isEmpty,
      !tokenInFlight, Date() >= retryAfter
    else { return }
    let lang = InterfaceLanguage.usesEnglish ? "en" : "zh"
    let token = deviceToken
    let generation = owner.sessionGeneration
    let preview = chatPreview
    let key = token + lang + String(generation) + (preview ? "/preview" : "/private")
    guard registration != key || Date().timeIntervalSince(accepted ?? .distantPast) > 3600 else {
      return
    }
    func valid() -> Bool {
      owner.signedIn && generation == owner.sessionGeneration && owner.pushOptIn &&
        localPermission && deviceToken == token
    }
    tokenInFlight = true
    defer {
      tokenInFlight = false
      if token != deviceToken || generation != owner.sessionGeneration {
        Task { await bind() }
      }
    }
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
      var fields: Fields = [
        "device_id": .string(device), "provider": "apns", "platform": .string(platform),
        "token": .string(token), "environment": .string(environment),
        "language": .string(lang), "enabled": true,
      ]
      #if os(iOS)
        // Older panels reject unknown request fields. Negotiate first and
        // never register a token with the other app's configured topic.
        let channel = try await owner.api.call("noticeStatus")
        guard valid() else { return }
        let route = ApplePushPolicy.route(channel, bundle: Bundle.main.bundleIdentifier ?? "")
        previewSupported = route == .preview
        if route == .unavailable || route == .mismatched {
          registration = ""
          owner.localAlerts = true
          owner.pushDescription = route == .mismatched
            ? tr("推送通道与当前应用不匹配") : tr("服务端未启用推送")
          retryAfter = Date().addingTimeInterval(60)
          _ = try? await owner.api.call("noticeUnregister", ["device_id": .string(device)])
          return
        }
        if previewSupported { fields["chat_preview"] = .bool(preview) }
      #endif
      let status = try await owner.api.call("noticeRegister", fields)
      guard valid() else { return }
      if status["configured"]["apns"].flag {
        owner.localAlerts = false
        registration = key
        accepted = Date()
        owner.pushDescription = tr("推送已连接")
      } else {
        registration = ""
        owner.localAlerts = true
        owner.pushDescription = fallbackDescription
        retryAfter = Date().addingTimeInterval(60)
        _ = try await owner.api.call("noticeUnregister", ["device_id": .string(device)])
      }
    } catch {
      guard valid() else { return }
      retryAfter = Date().addingTimeInterval(30)
      owner.pushDescription = previewSupported && !registration.isEmpty && accepted == nil
        ? tr("通知偏好尚未同步，仍可能显示原预览。") : tr("推送待连接")
    }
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
  func localAlert(_ message: Int, silent: Bool, support: Bool) async {
    guard !inForeground, localPermission, let owner, owner.signedIn, owner.pushOptIn else { return }
    if support && reading("") { return }
    let content = UNMutableNotificationContent()
    #if !os(tvOS)
      content.userInfo = ["messageId": String(message), "type": "notification", "support": support]
    #endif
    content.badge = NSNumber(value: owner.iconUnread)
    #if !os(tvOS)
      content.title = tr("快猫")
      content.body = tr("有一条新消息")
      if !silent { content.sound = .default }
    #else
      if !silent, UIApplication.shared.applicationState == .active, let ping {
        AudioServicesPlaySystemSound(ping)
      }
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
    _ center: UNUserNotificationCenter, willPresent notification: UNNotification
  ) async -> UNNotificationPresentationOptions {
    #if os(tvOS)
      await owner?.syncNotices()
      return [.badge]
    #else
      let content = notification.request.content
      let info = content.userInfo
      let type = info["type"] as? String ?? ""
      let support = type == "support.reply" || type == "conversation.message" || info["support"] as? Bool == true
      let id = info["messageId"] as? String ?? notification.request.identifier
      let thread = info["conversationId"] as? String ?? ""
      return await presentation(type: type, id: id, support: support, thread: thread, audible: content.sound != nil)
    #endif
  }

  #if !os(tvOS)
    private func presentation(type: String, id: String, support: Bool, thread: String, audible: Bool) -> UNNotificationPresentationOptions {
      guard let owner, owner.signedIn, owner.pushOptIn else { return [] }
      guard sounds.accept(type + "/" + id) else { return [] }
      Task {
        #if FCP_DESK
          if support { await owner.load() }
        #else
          if support { await owner.syncInbox() }
        #endif
        await owner.syncNotices()
      }
      // Foreground delivery only wakes the authenticated in-app feed.
      #if os(iOS)
        return []
      #else
      if inForeground { return [] }
      if support && reading(thread) { return [.badge] }
      return audible ? [.banner, .badge, .sound] : [.banner, .badge]
      #endif
    }
  #endif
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
    func application(
      _ application: UIApplication,
      didFailToRegisterForRemoteNotificationsWithError error: Error
    ) { NoticeBridge.shared.registrationFailed() }
  }
#endif
