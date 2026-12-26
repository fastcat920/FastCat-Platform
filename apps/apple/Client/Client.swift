import SwiftUI
import UserNotifications

#if os(macOS)
  // SceneBuilder cannot switch between Window and WindowGroup at runtime.
  @main enum MacEntry {
    @MainActor static func main() {
      #if !FCP_MAC_TUNNEL && canImport(Sparkle)
        if CommandLine.arguments.dropFirst().first == UpdateGuard.argument { UpdateGuard.watch(); return }
        UpdateGuard.cleanExpired()
      #endif
      if #available(macOS 13, *) {
        FastCatMac.main()
      } else {
        MontereyApp.main()
      }
    }
  }

  @available(macOS 13, *)
  private struct FastCatMac: App {
    @NSApplicationDelegateAdaptor(MacDelegate.self) private var delegate
    var body: some Scene {
      Window("FastCat", id: "main") {
        Root().frame(minWidth: 590, minHeight: 540)
      }.defaultSize(width: 840, height: 730).windowResizability(.contentMinSize)
    }
  }

  private struct MontereyApp: App {
    @NSApplicationDelegateAdaptor(MacDelegate.self) private var delegate
    var body: some Scene {
      WindowGroup("FastCat") {
        Root().frame(minWidth: 590, idealWidth: 840, minHeight: 540, idealHeight: 730)
      }.commands { CommandGroup(replacing: .newItem) {} }
    }
  }

  @MainActor final class MacDelegate: NSObject, NSApplicationDelegate {
    static weak var member: Member?
    static var inactiveSince: Date?
    func applicationDidResignActive(_ notification: Notification) {
      Self.inactiveSince = Date()
      #if !FCP_MAC_TUNNEL
        Self.member?.foregroundInstall = nil
      #endif
    }
    func applicationDidBecomeActive(_ notification: Notification) { Self.inactiveSince = nil }
    func applicationWillFinishLaunching(_ notification: Notification) {
      UNUserNotificationCenter.current().delegate = NoticeBridge.shared
    }
    func application(_ application: NSApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
      NoticeBridge.shared.token(deviceToken)
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
      guard let owner = Self.member, owner.connected || owner.connecting else {
        return .terminateNow
      }
      Task {
        #if FCP_MAC_TUNNEL
          owner.vpn.disconnect()
        #else
          _ = try? await owner.api.call(owner.installing ? "updateShutdown" : "disconnect")
        #endif
        sender.reply(toApplicationShouldTerminate: true)
      }
      return .terminateLater
    }
  }
#else
  @main struct FastCatApp: App {
    @UIApplicationDelegateAdaptor(MobileNoticeDelegate.self) private var delegate
    var body: some Scene { WindowGroup { Root() } }
  }
#endif
