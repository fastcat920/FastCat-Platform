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

  @MainActor final class MacDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private var status: NSStatusItem?
    func applicationDidFinishLaunching(_ notification: Notification) {
      let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
      item.button?.image = NSImage(systemSymbolName:"shield", accessibilityDescription:"FastCat")
      let menu = NSMenu()
      menu.delegate = self
      item.menu = menu
      status = item
    }
    func menuNeedsUpdate(_ menu: NSMenu) {
      menu.removeAllItems()
      guard let m = Self.member, m.signedIn else {
        menu.addItem(withTitle:"FastCat", action:nil, keyEquivalent:"")
        return
      }
      menu.autoenablesItems = false
      let toggle = menu.addItem(withTitle:m.connected ? tr("断开连接") : tr("连接"), action:#selector(toggleLink), keyEquivalent:"")
      toggle.target = self
      toggle.isEnabled = !m.connecting && !m.changingMode && !m.update["required"].flag
      menu.addItem(.separator())
      for id in ["rule","global"] {
        let item = menu.addItem(withTitle:id == "rule" ? tr("规则模式") : tr("全局模式"), action:#selector(setMode(_:)), keyEquivalent:"")
        item.target = self
        item.representedObject = id
        item.state = m.routingMode == id ? .on : .off
        item.isEnabled = toggle.isEnabled
      }
    }
    @objc private func toggleLink() { Task { await Self.member?.toggle() } }
    @objc private func setMode(_ item: NSMenuItem) {
      if let id = item.representedObject as? String { Task { await Self.member?.setRoutingMode(id) } }
    }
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
          #if FCP_SYSTEM_TUNNEL
            owner.vpn.disconnect()
          #endif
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
