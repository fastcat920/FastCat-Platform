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
      Window(tr("快猫"), id: "main") {
        DesktopWindow()
      }.windowResizability(.contentSize)
    }
  }

  private struct MontereyApp: App {
    @NSApplicationDelegateAdaptor(MacDelegate.self) private var delegate
    var body: some Scene {
      WindowGroup(tr("快猫")) {
        DesktopWindow()
      }.commands { CommandGroup(replacing: .newItem) {} }
    }
  }

  private struct DesktopWindow: View {
    // Size the entire window, including the toolbar. Its height can change
    // between login, the split view and detail pages. Sheets are independent.
    @State private var chrome: CGFloat = 52
    @State private var work = NSScreen.main?.visibleFrame.size ?? CGSize(width: 860, height: 680)

    var body: some View {
      Root()
        .frame(width: min(860, work.width), height: max(1, min(680, work.height) - chrome))
        .background(WindowPolicy(chrome: $chrome, work: $work))
    }

    private struct WindowPolicy: NSViewRepresentable {
      @Binding var chrome: CGFloat
      @Binding var work: CGSize

      final class Anchor: NSView {
        var onChange: ((CGFloat, CGSize?) -> Void)?

        override func viewDidMoveToWindow() {
          super.viewDidMoveToWindow()
          let center = NotificationCenter.default
          center.removeObserver(self)
          guard let window else { return }
          window.styleMask.remove(.resizable)
          window.collectionBehavior.remove([.fullScreenPrimary, .fullScreenAuxiliary])
          window.collectionBehavior.insert(.fullScreenNone)
          window.standardWindowButton(.zoomButton)?.isEnabled = false
          for name in [NSWindow.didResizeNotification, NSWindow.didChangeScreenNotification] {
            center.addObserver(self, selector: #selector(measure), name: name, object: window)
          }
          center.addObserver(self, selector: #selector(measure),
            name: NSApplication.didChangeScreenParametersNotification, object: nil)
          DispatchQueue.main.async { [weak self] in self?.measure() }
        }

        @objc private func measure() {
          guard let window else { return }
          let height = window.frame.height - window.contentLayoutRect.height
          onChange?(height, window.screen?.visibleFrame.size)
        }
      }
      func makeNSView(context: Context) -> Anchor {
        let anchor = Anchor()
        anchor.onChange = { height, available in
          if height > 0, chrome != height { chrome = height }
          if let available, work != available { work = available }
        }
        return anchor
      }
      func updateNSView(_ view: Anchor, context: Context) {}
    }
  }

  @MainActor final class MacDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private var status: NSStatusItem?
    func applicationDidFinishLaunching(_ notification: Notification) {
      let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
      item.button?.image = NSImage(systemSymbolName:"shield", accessibilityDescription:tr("快猫"))
      let menu = NSMenu()
      menu.delegate = self
      item.menu = menu
      status = item
    }
    func menuNeedsUpdate(_ menu: NSMenu) {
      menu.removeAllItems()
      guard let m = Self.member, m.signedIn else {
        menu.addItem(withTitle:tr("快猫"), action:nil, keyEquivalent:"")
        return
      }
      menu.autoenablesItems = false
      let toggle = menu.addItem(withTitle:m.connected ? tr("断开连接") : tr("连接"), action:#selector(toggleLink), keyEquivalent:"")
      toggle.target = self
      toggle.isEnabled = !m.connecting && !m.changingMode && !m.update["required"].flag
      menu.addItem(.separator())
      for id in ["rule","global"] {
        let item = menu.addItem(withTitle:id == "rule" ? tr("智能分流") : tr("全局代理"), action:#selector(setMode(_:)), keyEquivalent:"")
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
