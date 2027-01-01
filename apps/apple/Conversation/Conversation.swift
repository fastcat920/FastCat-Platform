import SwiftUI
import UniformTypeIdentifiers

#if os(macOS)
  import AppKit
  private typealias ChatPhoto = NSImage
  extension Image { fileprivate init(chatPhoto: NSImage) { self.init(nsImage: chatPhoto) } }
#else
  private typealias ChatPhoto = UIImage
  extension Image { fileprivate init(chatPhoto: UIImage) { self.init(uiImage: chatPhoto) } }
#endif
private struct ChatViewport: Equatable {
  let height: CGFloat
  let visible: Bool
  // Also observe equal-height swaps between optimistic and confirmed bubbles.
  let lastSequence: Int
  let sending: String?
}
private struct ChatRows: RandomAccessCollection {
  let rows: [Value]
  var startIndex: Int { rows.startIndex }
  var endIndex: Int { rows.endIndex }
  subscript(_ index: Int) -> (offset: Int, element: Value) { (index, rows[index]) }
}

#if os(iOS)
  private typealias ChatStack<Content: View> = LazyVStack<Content>
  private let chatControlOutset: CGFloat = 10

  struct ChatCircle: ButtonStyle {
    var send = false
    @Environment(\.isEnabled) private var enabled
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
      let active = send && enabled
      configuration.label
        .font(.system(size: 21, weight: send ? .semibold : .regular))
        .foregroundStyle(active ? Color.white : enabled ? Color.primary : Color.secondary)
        .frame(width: 44, height: 44)
        .background(FCGlassSurface(fill: active ? Color.fast : nil,
          pressed: configuration.isPressed))
        .contentShape(Circle())
        .scaleEffect(configuration.isPressed && !reduceMotion ? 1.04 : 1)
        .animation(reduceMotion ? nil : .spring(response: 0.26, dampingFraction: 0.78), value: configuration.isPressed)
    }
  }

  struct ChatJumpButton: View {
    let count: Int
    let returning: Bool
    let action: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduce

    var body: some View {
      Button(action: action) { Image(systemName: "chevron.down") }
        .buttonStyle(ChatCircle())
        .overlay(alignment: .top) {
          if count > 0 {
            Text(verbatim: count > 99 ? "99+" : String(count))
              .font(.system(size: 12, weight: .semibold)).monospacedDigit()
              .foregroundStyle(.white).fixedSize()
              .padding(.horizontal, 5).frame(minWidth: 20, minHeight: 20)
              .background(Color.fast, in: Capsule())
              .overlay(Capsule().stroke(Color(uiColor: .systemBackground), lineWidth: 2))
              .offset(y: -7).allowsHitTesting(false).accessibilityHidden(true)
              .transition(reduce ? .identity : .scale(scale: 0.7).combined(with: .opacity))
          }
        }
        .animation(reduce ? nil : .easeOut(duration: 0.2), value: min(count, 100))
        .accessibilityLabel(returning ? tr("返回引用位置") : tr("查看最新消息"))
        .accessibilityValue(count > 0 ? tr("{0} 条新消息", count) : "")
        .accessibilityIdentifier("chat.latest")
    }
  }
#else
  private typealias ChatStack<Content: View> = VStack<Content>
#endif

struct Conversation: View {
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  let api: API
  var seatID: String = ""
  var seatCapabilities: Set<String> = []
  #if FCP_DESK
    @EnvironmentObject private var deskModel: DeskModel
    @State private var localEarlier = [Value]()
    @State private var remoteEarlier = false
    var deskDrafts: DeskDrafts? = nil
    var detailPresented = false
    let openCustomer: () -> Void
    @State private var report = Value.none
    @State private var diagnosisGeneration = 0
    @State private var tool: DeskTool?
    @State private var note = ""
  #else
    #if os(iOS)
      @Environment(\.dynamicTypeSize) private var chatTextSize
    #endif
    @State private var handoff = CustomerHandoff()
  #endif
  var takeDiagnostic: () -> String = { "" }
  var refresh: (Value) -> Void = { _ in }
  var failed: (Error) -> Void
  var onUnreadChange: (Int) -> Void = { _ in }
  var done: () -> Void = {}

  @Environment(\.scenePhase) private var phase
  @State private var chat = Value.none
  @State private var feed = [Value]()
  @State private var retry = false
  @State private var live = false
  @State private var verified = false
  @State private var slowSync = false
  #if !FCP_DESK
    @State private var localLoaded = false
    @State private var restoredDraftID: String?
    @State private var diagnosticDraft = false
  #endif
  @State private var busy = false
  @State private var selectingLog = false
  @State private var pending = ChatDraft()
  @State private var operationError = ""
  @State private var history = false
  @State private var assistanceOpen = false
  @State private var remoteState = Value.none
  @State private var remoteOpen = false
  @State private var permit = ""
  @State private var approving = Value.none
  @State private var lastPrompt = 0
  @State private var promptTask: Task<Void, Never>?
  @State private var checkResult = ""
  @State private var confirmation = ""
  @State private var refreshed = false
  @State private var viewportHeight: CGFloat = 0
  @State private var atTail = true
  private var initialAnchor: UnitPoint {
    #if os(iOS)
      // The first page can mount before we finish loading the unread pages.
      let tail = reading.initiallyAtTail ?? (chat["unread"].int == 0)
      return tail ? .bottom : .top
    #else
      return .bottom
    #endif
  }
  private var followLatest: Bool {
    #if os(iOS)
      followKeyboardOpen || followKeyboardClose || tailFollow.active || reading.mayFollowTail(placed: placed, atTail: atTail)
    #else
      atTail
    #endif
  }
  #if os(iOS)
    @State private var tailFollow = ChatTailFollow()
    @State private var followKeyboardOpen = false
    @State private var followKeyboardClose = false
    private var tailRequest: ChatTailFollow.Request? {
      phase == .active ? tailFollow.request(sending: outgoing?.serial) : nil
    }
    @State private var reading = ChatReadWindow()
    @State private var visibleRows = ChatVisibleRange()
    @State private var photoCovered = false
    @State private var placed = false
    @State private var returnPath = ChatQuotePath()
    @State private var historyStart = CGRect.zero
    @State private var historySecond = CGRect.zero
    private struct HistoryPosition: Equatable {
      let head: Int
      let sequence: Int
      let anchor: CGFloat
    }
    @State private var restoreStart: HistoryPosition?
    @State private var sending = false
    @State private var failedPosts = [ChatDraft]()
    private var unreadBelow: Int { reading.badge }
    private var readableSequence: Int? {
      reading.receipt(visible: visibleRows, allowed: phase == .active && !obscured && !retry
        && placed && controlsHeight > 0 && verified && !chat.id.isEmpty)
    }
  #else
    @State private var jump = 0
    @State private var unseenSequences = [Int]()
    private var unreadBelow: Int { unseenSequences.count }
  #endif
  @State private var outgoing: ChatDraft?
  @State private var controlsHeight: CGFloat = 0
  @State private var accepted = 0
  @State private var highlight = 0
  @State private var locate = 0
  @State private var locating = false
  #if os(iOS)
    @State private var editorHeight: CGFloat = 40
    @State private var dock = ChatDock()
    @State private var editor = ChatEditorHandle()

    private func dismissComposer() {
      editor.emoji?.resignFirstResponder()
      editor.view?.resignFirstResponder()
      dock.endEditing()
    }

    private func showKeyboard() {
      // Capture the size before UIKit starts replacing the emoji input view.
      dock.returnToText(available: viewportHeight + controlsHeight)
      if editor.view?.becomeFirstResponder() != true { dock.endEditing() }
    }

    private func togglePanel() {
      if dock.emoji {
        showKeyboard()
      } else {
        guard let input = editor.view, let window = input.window else { return }
        if input.isFirstResponder {
          dock.measure(window.keyboardLayoutGuide.layoutFrame, in: window.bounds,
            language: input.textInputMode?.primaryLanguage)
        }
        let height = dock.showEmoji(in: window.bounds, bottomInset: window.safeAreaInsets.bottom,
          replacingTextAt: input.isFirstResponder ? viewportHeight + controlsHeight : nil)
        if editor.emoji?.present(height: height) != true { dock.endEditing() }
      }
    }
  #endif
  @State private var lastSeen = 0
  @State private var acknowledging = false
  @State private var retryReceipt = false
  var desk: Bool { !seatID.isEmpty }
  var now: Int { Int(Date().timeIntervalSince1970) }
  var canInspect: Bool { chat["diagnose_until"].int > now }
  var canRefresh: Bool { chat["refresh_until"].int > now }
  private var obscured: Bool {
    if remoteOpen { return true }
    #if os(iOS)
      if photoCovered || selectingLog || !operationError.isEmpty || !confirmation.isEmpty { return true }
    #endif
    #if FCP_DESK
      return detailPresented || tool != nil
    #else
      return assistanceOpen || !permit.isEmpty || !checkResult.isEmpty
    #endif
  }
  private struct PollState: Equatable {
    let phase: ScenePhase
    let covered: Bool
  }
  var viewing: String {
    #if os(iOS)
      guard placed else { return "" }
    #endif
    return verified && phase == .active && !retry && !obscured && atTail && !chat["closed"].flag ? chat.id : ""
  }
  func reportPresence(_ id: String, _ visible: Bool) async {
    guard !id.isEmpty else { return }
    _ = try? await api.call("supportPresence", ["thread": .string(id), "visible": .bool(visible)])
  }
  var body: some View {
    VStack(spacing: 12) {
      if desk && chat.id.isEmpty && !retry { ProgressView() }
      if retry { Button(tr("消息同步失败，点此重试")) { Task { await read() } }.fcAction(.secondary, size: .small) }
      if !chat.id.isEmpty || !desk {
        #if !FCP_DESK
          #if os(iOS)
            VStack(alignment: .leading, spacing: 10) { memberTools }
              .contentShape(Rectangle())
              .simultaneousGesture(
                TapGesture().onEnded {
                  dismissComposer()
                }
              )
              .font(.subheadline)
            Divider()
          #else
            memberTools
          #endif
        #endif
        if refreshed {
          Label(tr("线路已刷新"), systemImage: "checkmark.circle").foregroundStyle(.secondary).font(
            .footnote)
            .task {
              do { try await Task.sleep(nanoseconds: 4_000_000_000) } catch { return }
              refreshed = false
            }
        }
        #if os(iOS)
          floatingTimeline
        #else
          timeline(bottomExtension: 0)
          #if FCP_DESK
            deskTools
          #endif
          composer
        #endif
      }
    }
    .padding(.horizontal, 18).padding(.vertical, 10)
    #if os(iOS) && !FCP_DESK
      .interactiveDismissDisabled()
    #endif
    #if os(iOS)
      #if FCP_DESK
        // One continuous surface behind both the transcript and floating controls.
        .background {
          LinearGradient(colors: [Color.accentColor.opacity(0.025), Color.accentColor.opacity(0.085)],
            startPoint: .topLeading, endPoint: .bottomTrailing)
            .ignoresSafeArea(edges: [.horizontal, .bottom])
            .allowsHitTesting(false)
        }
      #else
        // Keep the composer and transcript on the sheet while recent messages load.
        .frame(maxWidth: .infinity, maxHeight: .infinity)
      #endif
      .background(
        Color.clear.contentShape(Rectangle()).onTapGesture {
          dismissComposer()
        })
    #endif
    #if FCP_DESK
      .customerToolbar(customerToolbarItem)
    #endif
    .onAppear {
      let draft = takeDiagnostic()
      if !desk && pending.empty && !draft.isEmpty && draft.utf8.count <= 6000 {
        #if !FCP_DESK
          diagnosticDraft = true
        #endif
        pending.edit(draft)
      }
    }
    #if os(iOS)
      .onPreferenceChange(ChatPhotoCover.self) { photoCovered = $0 }
      .task(id: readableSequence) {
        guard let target = readableSequence else { return }
        // Coalesce a fling. A cover or changed range cancels this work.
        do { try await Task.sleep(nanoseconds: 120_000_000) } catch { return }
        guard !Task.isCancelled, readableSequence == target else { return }
        await acknowledgeVisibleMessages()
      }
    #endif
    #if !FCP_DESK
      .task(id: pending.serial) {
        guard localLoaded, !chat.id.isEmpty else { return }
        do { try await Task.sleep(nanoseconds: 300_000_000) } catch { return }
        if !Task.isCancelled { saveMemberDraft() }
      }
      .task(id: live) {
        slowSync = false
        guard live, !verified else { return }
        do { try await Task.sleep(nanoseconds: 1_000_000_000) } catch { return }
        if !Task.isCancelled, live, !verified { slowSync = true }
      }
    #endif
    .task(id: PollState(phase: phase, covered: obscured)) {
      guard phase == .active else { return }
      #if FCP_DESK
        if chat.id.isEmpty, let verified = deskModel.verifiedChat(seatID),
          let local = await deskModel.cache.history(seatID, round: verified["round"].int),
          !Task.isCancelled, deskModel.verifiedChat(seatID)?["round"].int == local.round {
          chat = verified
          pending = deskDrafts?.restore(chat) ?? ChatDraft()
          feed = Array(local.rows.suffix(50))
          localEarlier = Array(local.rows.dropLast(feed.count))
          remoteEarlier = local.more
          history = !localEarlier.isEmpty || remoteEarlier
        }
        for await _ in await api.deskEvents() {
          if Task.isCancelled { return }
          await read()
        }
      #else
        if !localLoaded { await restoreMemberChat() }
        while !Task.isCancelled {
          await read()
          if Task.isCancelled { return }
          await api.waitForChat(fallback: 2, activeChat: true)
        }
      #endif
    }
    .task(id: viewing) {
      let id = viewing
      guard !id.isEmpty else { return }
      while !Task.isCancelled {
        await reportPresence(id, true)
        do { try await Task.sleep(nanoseconds: 15_000_000_000) } catch { return }
      }
    }
    .onValueChange(viewing) { previous, _ in
      if !previous.isEmpty { Task { await reportPresence(previous, false) } }
    }
    .onDisappear {
      #if !FCP_DESK
        promptTask?.cancel()
        saveMemberDraft()
      #endif
      let id = chat.id
      if verified { Task { await reportPresence(id, false) } }
    }
    .alert(
      tr("提示"),
      isPresented: Binding(
        get: { !operationError.isEmpty }, set: { if !$0 { operationError = "" } })
    ) {
      Button(tr("确定")) {}
    } message: {
      Text(operationError)
    }
    #if !FCP_DESK
      .alert(
        permitTitle, isPresented: Binding(get: { !permit.isEmpty }, set: { if !$0 { permit = "" } }),
        presenting: permit
      ) { scope in
        Button(scope == "diagnose" ? tr("允许 5 分钟") : tr("仅允许一次")) {
          let target = approving
          Task { await consent(scope, allow: true, target: target) }
        }
        Button(tr("暂不允许"), role: .cancel) {}
      } message: { scope in
        Text(permitMessage(scope))
      }
      .alert(tr("智能排查结果"), isPresented: Binding(
        get: { !checkResult.isEmpty }, set: { if !$0 { checkResult = "" } }
      )) { Button(tr("确定")) {} } message: { Text(checkResult) }
    #endif
    .confirmationDialog(
      confirmation == "deskHandback"
        ? (chat["waiting_since"].int > 0 ? tr("请先回复客户的待处理消息。") : tr("交回后清除草稿和授权，AI 从客户下一条消息开始回复。"))
        : tr("结束接待后，未发送的草稿和当前授权将被清除。"),
      isPresented: Binding(get: { !confirmation.isEmpty }, set: { if !$0 { confirmation = "" } }),
      titleVisibility: .visible, presenting: confirmation
    ) { op in
      if op != "deskHandback" || chat["waiting_since"].int == 0 {
        Button(
          op == "deskHandback" ? tr("交回 AI") : (op == "release" ? tr("退回队列") : tr("结束会话")),
          role: .destructive
        ) { Task { await operate(op) } }
      }
      Button(tr("取消"), role: .cancel) {}
    }
  }

  #if FCP_DESK
    private var customerToolbarItem: some ToolbarContent {
      ToolbarItem(placement: .topBarTrailing) {
        Button(action: openCustomer) {
          DeskAvatar(source: chat, size: 40)
            .overlay(Circle().strokeBorder(Color.primary.opacity(0.10), lineWidth: 1))
            .frame(width: 44, height: 44)
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(tr("客户资料")))
      }
    }
  #endif

  #if !FCP_DESK
    private var memberStatus: String {
      if slowSync && !verified && chat.id.isEmpty { return tr("正在同步消息…") }
      if chat.id.isEmpty { return tr("在线客服") }
      if chat["closed"].flag { return tr("会话已结束，可以发消息重新咨询") }
      if chat["assigned"].flag {
        let owner = chat["owner"].string
        return owner.isEmpty ? tr("人工客服接待中") : owner
      }
      if handoff.phase == .refreshing { return tr("正在同步接待状态…") }
      if chat["state"].string == "ai" { return tr("AI 助手接待中") }
      return chat["state"].string == "waiting" || chat["latest"].int > 0
        ? tr("已排队，等待人工客服接待") : tr("请描述遇到的问题")
    }
    private var memberIdentity: some View {
      HStack(spacing: 10) {
        if chat["assigned"].flag, !chat["closed"].flag,
          let bytes = Data(base64Encoded: chat["owner_avatar"].string), !bytes.isEmpty,
          let portrait = ChatPhoto(data: bytes)
        {
          Image(chatPhoto: portrait).resizable().scaledToFill()
            .frame(width: 36, height: 36).clipShape(Circle()).accessibilityHidden(true)
        } else {
          Image(systemName: chat["assigned"].flag ? "headphones" : chat["state"].string == "ai" ? "sparkles" : "bubble.left")
            .foregroundStyle(Color.accentColor).frame(width: 36, height: 36)
            .background(Color.accentColor.opacity(0.1), in: Circle())
        }
        VStack(alignment: .leading, spacing: 3) {
          Text(memberStatus).font(.subheadline.weight(.semibold)).lineLimit(2)
          if slowSync && !verified && !chat.id.isEmpty {
            Text(tr("正在同步消息…")).font(.caption).foregroundStyle(.secondary)
          } else if canInspect || canRefresh {
            Text(canInspect && canRefresh ? tr("已允许查询和刷新") : canInspect ? tr("已允许信息查询") : tr("已允许刷新一次"))
              .font(.caption).foregroundStyle(.secondary)
          }
        }
      }
    }

    @ViewBuilder private var memberActions: some View {
      if CustomerHandoff.available(in: chat) {
        Button(handoff.phase == .failed ? tr("重试转人工") : tr("转人工")) {
          Task { await requestHuman() }
        }.fcAction(.secondary, size: .small, loading: handoff.phase == .refreshing || handoff.phase == .submitting)
          .disabled(busy || handoff.phase == .refreshing || handoff.phase == .submitting)
      }
      if chat["member"].flag && !chat["closed"].flag && (automated || (chat["assigned"].flag && (canInspect || canRefresh))) {
        Button { assistanceOpen = true } label: {
          Label(chat["assigned"].flag ? tr("授权管理") : tr("智能排查"), systemImage: "checkmark.shield")
            .labelStyle(.titleOnly).fixedSize(horizontal: false, vertical: true)
        }.fcAction(.neutral, size: .small).disabled(busy || retry)
          .confirmationDialog(tr("排查协助"), isPresented: $assistanceOpen, titleVisibility: .visible) {
            if automated {
              Button(tr("检查套餐和线路")) { request("check") }
              Button(tr("刷新本机线路")) { request("local") }
            } else if chat["assigned"].flag {
              if canInspect {
                Button(tr("撤销诊断授权")) { request("diagnose", granted: true) }
              }
              if canRefresh {
                Button(tr("撤销刷新授权")) { request("refresh", granted: true) }
              }
            }
            Button(tr("取消"), role: .cancel) {}
          } message: { Text(assistanceStatus) }
      }
    }

    private var inlineMemberHeader: some View {
      HStack(spacing: 10) {
        memberIdentity
        Spacer(minLength: 0)
        memberActions
      }
    }

    @ViewBuilder private var memberHeader: some View {
      #if os(iOS)
        // Keep a single instance of each action and its confirmation dialog.
        if chatTextSize >= .xxLarge {
          VStack(alignment: .leading, spacing: 4) {
            memberIdentity
            memberActions
          }
        } else if InterfaceLanguage.usesEnglish || handoff.phase == .failed {
          VStack(alignment: .leading, spacing: 4) {
            memberIdentity
            HStack(spacing: FCDesignTokens.iconGap) { memberActions }
          }
        } else {
          inlineMemberHeader
        }
      #else
        inlineMemberHeader.frame(maxWidth: .infinity, alignment: .leading)
      #endif
    }

    @ViewBuilder private var memberTools: some View {
      memberHeader.disabled(!verified || retry)
      if verified, !retry, !chat["closed"].flag, !remoteState["grants"].items.isEmpty {
        MemberAssistance(api: api, chat: chat, state: $remoteState, through: feed.last?.sequence ?? 0, canPrompt: !busy && !obscured, refresh: read, presented: $remoteOpen)
          .id(chat.id + String(chat["round"].int))
      }
      if handoff.phase == .failed {
        Text(tr("未确认转人工请求，请重试。")).font(.footnote).foregroundStyle(.secondary)
          .frame(maxWidth: .infinity, alignment: .leading)
      }
    }
    private var automated: Bool { ["new", "ai"].contains(chat["state"].string) }
    private var assistanceStatus: String {
      if automated { return tr("每次操作单独确认，结果仅自己可见。") }
      var summary = [String]()
      if canInspect { summary.append(tr("信息查询至 {0}", expiry("diagnose_until"))) }
      if canRefresh { summary.append(tr("单次刷新至 {0}", expiry("refresh_until"))) }
      return summary.isEmpty ? tr("查询与刷新分别授权，可随时撤销。") : summary.joined(separator: "\n")
    }
    private func expiry(_ key: String) -> String {
      Date(timeIntervalSince1970: Double(chat[key].int)).formatted(date: .omitted, time: .standard)
    }
    private var permitTitle: String {
      switch permit {
      case "local": return tr("刷新本机线路？")
      case "check": return tr("允许智能排查一次？")
      case "refresh": return tr("授权刷新线路？")
      default: return tr("允许客服查询信息？")
      }
    }
    private func permitMessage(_ scope: String) -> String {
      let name = approving["owner"].string
      switch scope {
      case "check": return tr("系统只读检查套餐、流量、设备名额和线路可用性。结果仅自己可见，不发送给外部模型或人工客服。")
      case "local": return tr("立即更新本机线路列表，不会切换当前连接，也不会授予客服操作权限。")
      case "refresh": return tr("允许 {0} 在 5 分钟内刷新本机线路列表一次。不会切换当前连接，执行前可随时撤销。", name)
      default: return tr("允许 {0} 在 5 分钟内查看套餐、流量、设备数量和线路可用性。有订单权限的客服还可查看最近订单状态。仅限查询，可随时撤销。", name)
      }
    }
    private func requestHuman() async {
      guard !busy, let request = handoff.begin(in: chat) else { return }
      busy = true
      defer { busy = false }
      do {
        let sent = try await api.call("supportSend", request)
        handoff.refresh(after: sent.sequence)
      } catch let error as Failure where error.code == "conflict" {
        // Another signed-in device may already have requested a person.
        handoff.refresh(after: 0)
      } catch {
        handoff.fail()
        if (error as? Failure)?.code == "unauthorized" {
          failed(error)
          return
        }
      }
      await read()
    }
  #endif
  #if FCP_DESK
    @ViewBuilder private var deskTools: some View {
      HStack(spacing: 10) {
        ScrollView(.horizontal, showsIndicators: false) {
          HStack(spacing: 14) {
            Button(tr("快捷回复")) { tool = .replies }
            Button(tr("知识库")) { tool = .knowledge }
            if seatCapabilities.contains("ai") {
              Button(tr("AI 草稿")) { tool = .assistant }
            }
            if chat["member"].flag && seatCapabilities.contains("diagnose") {
              Button(tr("远程协助")) { remoteOpen = true }
                .sheet(isPresented: $remoteOpen) {
                  RemoteAssistance(api: api, thread: chat.id, round: chat["round"].int)
                }
              Button(canInspect ? tr("VPN 排查") : tr("请求诊断授权")) {
                if canInspect {
                  Task { await operate("diagnose") }
                } else if !insert(tr("为排查问题，请在会话中授权客服诊断。授权 5 分钟，可随时撤销。"), source: .none) {
                  operationError = tr("草稿过长，请先精简内容")
                }
              }
            }
          }.frame(minHeight: 44)
        }.fixedSize(horizontal: false, vertical: true)
        Menu {
          if seatCapabilities.contains("ai") {
            Button(tr("会话摘要")) { tool = .summary }
            Button(tr("交回 AI")) { confirmation = "deskHandback" }
          }
          if chat["member"].flag && seatCapabilities.contains("diagnose") {
            if !canRefresh {
              Button(tr("请求刷新授权")) {
                if !insert(tr("为排查问题，请在会话中授权客服刷新线路。授权 5 分钟，可随时撤销。"), source: .none) {
                  operationError = tr("草稿过长，请先精简内容")
                }
              }
            } else {
              Button(chat["refresh_id"].string.isEmpty ? tr("刷新线路") : tr("等待确认")) {
                Task { await operate("refresh") }
              }.disabled(!chat["refresh_id"].string.isEmpty)
            }
          }
          Divider()
          if chat["mine"].flag && chat["desk_revision"].int > 0 {
            Button(tr("会话设置")) { tool = .settings }
          }
          if seatCapabilities.contains("transfer") {
            Button(tr("转交会话")) { tool = .transfer }
          }
          Button(tr("退回队列")) { confirmation = "release" }
          Button(tr("结束会话"), role: .destructive) { confirmation = "close" }
        } label: {
          Label(tr("更多"), systemImage: "ellipsis.circle").labelStyle(.iconOnly)
            .frame(minWidth: 44, minHeight: 44)
        }
      }.disabled(busy || retry)
        .onValueChange(seatCapabilities) { _, _ in clearDiagnosis() }
        .onValueChange(phase) { _, next in
          if next != .active { clearDiagnosis() }
        }
        .sheet(item: $tool, onDismiss: { report = .none }) { option in
          switch option {
          case .diagnosis:
            DeskDiagnosisView(report: report, orders: seatCapabilities.contains("orders")) {
              insert($0, source: .none)
            }
          case .summary:
            DeskSummaryView(api: api, thread: chat, note: $note)
          case .settings:
            DeskCaseEditor(api: api, initial: chat)
          case .transfer:
            DeskTransferView(api: api, thread: chat, done: finish)
          default:
            DeskReplySheet(api: api, thread: chat, tool: option, insert: insert)
          }
        }
    }

    private func clearDiagnosis() {
      diagnosisGeneration += 1
      if tool == .diagnosis { tool = nil }
      report = .none
    }

    private func insert(_ body: String, source: Value) -> Bool {
      let combined =
        pending.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        ? body : pending.text + "\n" + body
      guard combined.utf8.count <= 6000 else { return false }
      pending.edit(combined)
      if combined == body && source["kind"].string == "reply" {
        pending.reply = source
      }
      persist()
      return true
    }

  #endif

  private var field: Binding<String> {
    Binding(
      get: { pending.text },
      set: { text in
        pending.edit(text)
        #if !FCP_DESK
          if text.isEmpty { diagnosticDraft = false }
        #endif
        persist()
      })
  }

  private func attach(_ image: Data?) {
    pending.attach(image)
    persist()
  }

  private func persist() {
    #if FCP_DESK
      deskDrafts?.save(pending, for: chat)
    #endif
  }

  #if !FCP_DESK
    private func restoreMemberChat() async {
      let local = await api.recentChat()
      guard !Task.isCancelled, !localLoaded else { return }
      localLoaded = true
      let thread = local["thread"]
      guard chat.id.isEmpty, !thread.id.isEmpty else { return }
      chat = thread
      feed = local.chatRows
      history = local["more"].flag
      let draft = local["draft"]
      if !diagnosticDraft, pending.empty, pending.quote.sequence == 0,
        draft["thread"] == thread["id"], draft["round"] == thread["round"] {
        pending.edit(draft["text"].string)
        if mayQuote(draft["quote"]) { pending.reference(draft["quote"]) }
        restoredDraftID = pending.serial
      }
      #if os(iOS)
        let entries = incomingEntries(feed)
        if !feed.isEmpty && entries.count >= thread["unread"].int {
          reading.replace(entries, through: thread["seen"].int)
        }
      #endif
    }

    private func saveMemberDraft() {
      guard localLoaded, !diagnosticDraft, !chat.id.isEmpty else { return }
      var fields: Fields = ["thread": chat["id"], "round": chat["round"],
        "text": .string(pending.text), "reply_to": .number(pending.quote.sequence)]
      if pending.quote.sequence > 0 { fields["quote"] = pending.quote }
      api.saveChatDraft(fields)
    }
  #endif

  private func previousPage(thread: Value, before: Int) async throws -> Value {
    let cursor: Fields = ["thread": thread["id"], "before": .number(before)]
    #if !FCP_DESK
      let local = await api.recentChat(cursor)
      try Task.checkCancellation()
      if local["thread"].id == thread.id && local["thread"]["round"] == thread["round"],
        !local["messages"].items.isEmpty { return local }
    #endif
    return try await api.call("supportMessages", cursor)
  }

  private func finish() {
    #if FCP_DESK
      clearDiagnosis()
      tool = nil
      note = ""
      deskModel.discard(seatID)
    #endif
    pending = ChatDraft()
    done()
  }

  private func owns(_ item: Value) -> Bool {
    if !desk { return !item["staff"].flag }
    if item["source"].string == "ai" || item["source"].string == "system" { return false }
    return item["staff"].flag
      && (item["actor"].string.isEmpty || item["actor"].string == chat["owner_id"].string)
  }

  @ViewBuilder private var sendingRow: some View {
    #if os(iOS)
      ForEach(failedPosts, id: \.serial) { post in
        pendingBubble(post, failedToSend: true)
      }
    #endif
    if let post = outgoing ?? (pending.failed ? pending : nil) {
      pendingBubble(post, failedToSend: outgoing == nil)
    }
  }

  private func pendingBubble(_ post: ChatDraft, failedToSend: Bool) -> some View {
    let item = Value.object(["at": .number(post.sentAt), "text": .string(post.text), "quote": post.quote])
    let grouped = feed.indices.last.map { !endsGroup($0) } ?? false
    return Bubble(api: api, item: item, own: true, grouped: grouped, tail: true,
      read: !failedToSend && accepted > 0 && chat["peer_seen"].int >= accepted, failed: failed,
      reveal: { seq in Task { await reveal(seq) } },
      sending: !failedToSend && accepted == 0, attachmentPending: post.image != nil,
      retrySend: failedToSend ? { Task { await send(retrying: post) } } : nil)
      .disabled(busy || retry)
  }
  private func mayQuote(_ item: Value) -> Bool {
    item.sequence > 0 && item["source"].string != "system" && !chat["closed"].flag
      && item["round"].int == chat["round"].int
  }
  private func selectQuote(_ item: Value) {
    pending.reference(item)
    persist()
    #if os(iOS)
      if item.sequence > 0 {
        showKeyboard()
      }
    #endif
  }
  private func reveal(_ seq: Int, from origin: Int? = nil) async {
    guard seq > 0, !locating else { return }
    locating = true
    defer { locating = false }
    while history, let first = feed.first?.sequence, first > seq {
      guard !Task.isCancelled, !busy else { return }
      await older()
      guard feed.first?.sequence != first else { break }
    }
    guard feed.contains(where: { $0.sequence == seq }) else {
      operationError = tr("原消息暂不可用")
      return
    }
    #if os(iOS)
      returnPath.follow(from: origin, to: seq)
    #endif
    locate = seq
  }
  private func sameGroup(_ a: Value, _ b: Value) -> Bool {
    a["source"].string != "system" && a["source"].string == b["source"].string
      && a["round"].int == b["round"].int && a["actor"].string == b["actor"].string
      && a.name == b.name && owns(a) == owns(b)
      && Calendar.current.isDate(a.messageDate, inSameDayAs: b.messageDate)
  }

  private func endsGroup(_ index: Int) -> Bool {
    let item = feed[index]
    if index + 1 < feed.count { return !sameGroup(item, feed[index + 1]) }
    return !owns(item) || (outgoing == nil && !pending.failed)
      || item["round"].int != chat["round"].int
      || !Calendar.current.isDateInToday(item.messageDate)
  }

  #if os(iOS)
    var floatingTimeline: some View {
      GeometryReader { area in
        let available = dock.contentHeight(area.size.height)
        GeometryReader { full in
          timeline(bottomExtension: max(0, full.size.height - available))
        }
        .ignoresSafeArea(.all, edges: .bottom)
        .padding(.bottom, -10)
        .contentShape(Rectangle())
        .simultaneousGesture(TapGesture().onEnded { dismissComposer() })
        .overlay(alignment: .top) {
          chatControls.frame(height: available, alignment: .bottom)
        }
        .onValueChange(area.size.width) { _, _ in
          dock.finishHandoff()
          guard dock.emoji, let window = editor.view?.window else { return }
          let height = dock.showEmoji(in: window.bounds, bottomInset: window.safeAreaInsets.bottom)
          editor.emoji?.resize(height: height)
        }
      }
      .task(id: dock.needsCandidateRefresh) {
        guard dock.needsCandidateRefresh else { return }
        // The strip normally arrives on the next few frames. If it is still
        // missing, ask UIKit to refresh once without replacing the text view,
        // changing its language or interrupting an active composition.
        do { try await Task.sleep(nanoseconds: 150_000_000) } catch { return }
        guard dock.needsCandidateRefresh, let input = editor.view, input.isFirstResponder,
          input.markedTextRange == nil, let window = input.window else { return }
        dock.measure(window.keyboardLayoutGuide.layoutFrame, in: window.bounds,
          language: input.textInputMode?.primaryLanguage)
        if dock.needsCandidateRefresh { input.reloadInputViews() }
      }
      .onReceive(NotificationCenter.default.publisher(for: UITextInputMode.currentInputModeDidChangeNotification)) { _ in
        if let input = editor.view, input.isFirstResponder {
          dock.inputModeChanged(to: input.textInputMode?.primaryLanguage)
        }
      }
      .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillShowNotification)) { note in
        // Snapshot the reading position before the first resize can hide the
        // tail. Changing responders while already docked must not start a scroll.
        guard let window = editor.view?.window,
          editor.view?.isFirstResponder == true || editor.emoji?.isFirstResponder == true,
          let start = note.userInfo?[UIResponder.keyboardFrameBeginUserInfoKey] as? CGRect,
          window.convert(start, from: window.screen.coordinateSpace).minY >= window.bounds.maxY - 1
        else { return }
        followKeyboardClose = false
        followKeyboardOpen = followLatest && !obscured
      }
      .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidShowNotification)) { _ in
        guard followKeyboardOpen else { return }
        followKeyboardOpen = false
        if !atTail && !tailFollow.active { requestTail() }
      }
      .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidChangeFrameNotification)) { note in
        guard let input = editor.view, input.isFirstResponder, let window = input.window,
          let frame = note.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect else { return }
        dock.measure(window.convert(frame, from: window.screen.coordinateSpace), in: window.bounds,
          language: input.textInputMode?.primaryLanguage)
      }
      .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillHideNotification)) { note in
        followKeyboardClose = followLatest && !obscured
        if followKeyboardClose { editor.animateDismissal(note) }
      }
      .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidHideNotification)) { _ in
        defer { followKeyboardClose = false }
        followKeyboardOpen = false
        if editor.emoji?.isFirstResponder != true { dock.endEditing() }
      }
    }

    private var chatControls: some View {
      VStack(spacing: 8) {
        #if FCP_DESK
          deskTools
            .padding(.leading, 12)
            .background(.regularMaterial, in: Capsule())
            .simultaneousGesture(TapGesture().onEnded { dismissComposer() })
        #endif
        composer
      }
      .background(GeometryReader { bounds in
        Color.clear
          .onAppear { controlsHeight = bounds.size.height }
          .onValueChange(bounds.size.height) { _, height in controlsHeight = height }
      })
    }
  #endif

  func timeline(bottomExtension: CGFloat) -> some View {
    let reserved = controlsHeight + bottomExtension
    return ScrollViewReader { proxy in
      GeometryReader { viewport in
        ScrollView {
          // Keep the variable composer clearance outside lazy row estimates.
          VStack(spacing: 5) {
            ChatStack(spacing: 5) {
              if history {
                Button(tr("查看更早消息")) {
                  #if os(iOS)
                    // The oldest row can lose its sender heading when a group
                    // grows. The adjacent row keeps its layout and is a better anchor.
                    guard let first = feed.first?.sequence, restoreStart == nil else { return }
                    let second = feed.count > 1 && historySecond.height > 0 &&
                      historySecond.minY > 0 && historySecond.maxY < viewport.size.height
                    let position = HistoryPosition(head: first, sequence: second ? feed[1].sequence : first,
                      anchor: ChatReadWindow.historyAnchor(second ? historySecond : historyStart,
                        height: viewport.size.height))
                    restoreStart = position
                    Task {
                      await older()
                      if restoreStart == position && first == feed.first?.sequence { restoreStart = nil }
                    }
                  #else
                    Task { await older() }
                  #endif
                }.fcAction(.neutral, size: .small).disabled(busy)
              }
              if feed.isEmpty {
                Text(tr("请勿发送账号密码和验证码")).foregroundStyle(.secondary)
              }
              ForEach(ChatRows(rows: feed), id: \.element.sequence) { index, item in
                let previous = index > 0 ? feed[index - 1] : Value.none
                let day =
                  index == 0
                  || !Calendar.current.isDate(item.messageDate, inSameDayAs: previous.messageDate)
                let grouped = index > 0 && sameGroup(previous, item)
                if day {
                  Text(item.messageDate, style: .date).font(.caption).foregroundStyle(.secondary)
                    .padding(.horizontal, 12).padding(.vertical, 5)
                    .background(Color.secondary.opacity(0.09), in: Capsule()).padding(.vertical, 8)
                }
                Bubble(
                  api: api, item: item, own: owns(item),
                  grouped: grouped, tail: endsGroup(index), read: chat["peer_seen"].int >= item.sequence, failed: failed,
                  reveal: { seq in Task { await reveal(seq, from: item.sequence) } }
                )
                .background(highlight == item.sequence ? Color.accentColor.opacity(0.17) : Color.clear,
                  in: RoundedRectangle(cornerRadius: 14))
                #if os(iOS)
                  .background {
                    if history && index <= 1 {
                      GeometryReader { row in
                        let frame = row.frame(in: .named("chatScroll"))
                        let saved = index == 0 ? $historyStart : $historySecond
                        Color.clear.onAppear { saved.wrappedValue = frame }
                          .onValueChange(frame) { _, current in saved.wrappedValue = current }
                      }
                    }
                    if reading.opened && item.sequence > reading.seen && item["staff"].flag != desk {
                      GeometryReader { row in
                        let frame = row.frame(in: .named("chatScroll"))
                        let visible = ChatReadWindow.readable(frame, height: viewport.size.height - reserved)
                        Color.clear.preference(key: ChatRowsInView.self, value: visible
                          ? ChatVisibleRange(first: item.sequence, last: item.sequence) : ChatVisibleRange())
                      }
                    }
                  }
                #endif
                .id(item.sequence)
                .contextMenu {
                  #if os(iOS)
                    if !item["text"].string.isEmpty {
                      Button { UIPasteboard.general.string = item["text"].string } label: {
                        Label(tr("复制"), systemImage: "doc.on.doc")
                      }
                    }
                  #endif
                  if mayQuote(item) {
                    Button { selectQuote(item) } label: {
                      Label(tr("引用回复"), systemImage: "arrowshape.turn.up.left")
                    }.disabled(busy)
                  }
                }
                #if os(iOS)
                  .modifier(ChatReplySwipe(outgoing: owns(item), enabled: mayQuote(item) && !busy) {
                    selectQuote(item)
                  })
                #endif
              }
              sendingRow
                .transition(reduceMotion ? .identity : .move(edge: .bottom).combined(with: .opacity))
            }
            Color.clear.frame(height: reserved + 10).id("tail")
              #if os(iOS)
                // LazyVStack may estimate its height even while the last bubble
                // is in view. The marker includes the space behind the composer.
                .background(GeometryReader { marker in
                  Color.clear.preference(key: ChatTailInView.self, value: ChatReadWindow.atTail(
                    markerEnd: marker.frame(in: .named("chatScroll")).maxY,
                    height: viewport.size.height))
                })
              #endif
          }
          .padding(.horizontal, 8).padding(.top, 8)
          #if os(iOS)
            .background(ChatScrollProbe(editor: editor))
          #endif
          #if !os(iOS)
            .background(GeometryReader { stack in
              observeViewport(height: viewport.size.height - reserved,
                visible: stack.frame(in: .named("chatScroll")).maxY <= viewport.size.height + 4, proxy)
            })
          #endif
        }
        #if os(iOS)
          .accessibilityIdentifier("chat.timeline")
          .backgroundPreferenceValue(ChatTailInView.self) { visible in
            observeViewport(height: viewport.size.height - reserved, visible: visible, proxy)
          }
        #endif
        .modifier(ChatKeyboardScroll())
        .coordinateSpace(name: "chatScroll")
        .initialChatAnchor(initialAnchor, follow: followLatest)
        #if os(iOS)
          .onChatScrollInteraction {
            dock.finishHandoff()
            followKeyboardOpen = false
            followKeyboardClose = false
            if !returnPath.isEmpty { returnPath.scrollBegan(atTail: atTail) }
            if tailFollow.active { tailFollow.stop() }
            if restoreStart != nil { restoreStart = nil }
          }
          // A yield inside the loader can still see the old lazy stack. Restore
          // from the view that contains the new page, once per changed head.
          .task(id: feed.first?.sequence) { [head = feed.first?.sequence] in
            guard let position = restoreStart, let head, head < position.head else { return }
            await Task.yield()
            guard !Task.isCancelled, restoreStart == position else { return }
            proxy.scrollTo(position.sequence, anchor: UnitPoint(x: 0.5, y: position.anchor))
            restoreStart = nil
          }
          .onPreferenceChange(ChatRowsInView.self) { range in
            visibleRows = range
            if placed { reading.reachedInitialPosition(range) }
          }
          .task(id: reading.opened && controlsHeight > 0 && viewport.size.height > reserved ? chat.id : "") {
            guard reading.opened, controlsHeight > 0, viewport.size.height > reserved, !placed else { return }
            await Task.yield()
            guard !Task.isCancelled else { return }
            if let first = reading.firstUnread {
              proxy.scrollTo(first, anchor: .top)
            } else {
              // The first lazy pass can still have the old composer inset. Use
              // the same cancellable, marker-checked placement as an explicit jump.
              requestTail()
            }
            placed = true
            reading.reachedInitialPosition(visibleRows)
          }
        #else
          .task(id: chat.id) {
            guard !chat.id.isEmpty else { return }
            await Task.yield()
            guard !Task.isCancelled else { return }
            proxy.scrollTo("tail", anchor: .bottom)
          }
        #endif
        .onValueChange(locate) { _, target in
          guard target > 0 else { return }
          #if os(iOS)
            followKeyboardOpen = false
            tailFollow.stop()
            restoreStart = nil
          #endif
          locate = 0
          withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.24)) {
            proxy.scrollTo(target, anchor: .center)
            highlight = target
          }
        }
        .task(id: highlight) {
          guard highlight != 0 else { return }
          do { try await Task.sleep(nanoseconds: 1_500_000_000) } catch { return }
          withAnimation { highlight = 0 }
        }
        #if os(iOS)
          .task(id: tailRequest) { [request = tailRequest] in
            if let request { await settleTail(request, proxy) }
          }
        #else
          .onValueChange(jump) { _, _ in
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.17)) { proxy.scrollTo("tail", anchor: .bottom) }
          }
          .onValueChange(atTail) { _, visible in
            if visible { Task { await acknowledgeVisibleMessages() } }
          }
        #endif
        #if os(iOS)
          .overlay(alignment: .bottomTrailing) {
            if !atTail {
              let control = ChatJumpButton(count: unreadBelow, returning: !returnPath.isEmpty) {
                if let source = returnPath.popLast() { locate = source }
                else { requestTail() }
              }
              Group {
                if returnPath.isEmpty {
                  control
                } else {
                  control.accessibilityAction(named: Text(tr("查看最新消息"))) {
                    returnPath.removeAll()
                    requestTail()
                  }
                }
              }
              .padding(.trailing, -chatControlOutset).padding(.bottom, reserved + 8)
            }
          }
        #else
          .overlay(alignment: .bottom) {
            if !atTail {
              Button {
                jump += 1
              } label: {
                Label(
                  unreadBelow > 0 ? tr("{0} 条新消息", unreadBelow) : tr("查看最新消息"), systemImage: "arrow.down")
                  .font(.footnote).padding(.horizontal, 12).padding(.vertical, 7)
                  .background(.regularMaterial, in: Capsule())
              }.padding(.bottom, 6)
            }
          }
        #endif
      }
    }
  }

  private func requestTail(animated: Bool = false) {
    #if os(iOS)
      if animated && tailFollow.active { return }
      if restoreStart != nil { restoreStart = nil }
      tailFollow.begin(animated: animated && atTail && !reduceMotion)
    #else
      jump += 1
    #endif
  }

  #if os(iOS)
    private func settleTail(_ request: ChatTailFollow.Request, _ proxy: ScrollViewProxy) async {
      await Task.yield()
      guard !Task.isCancelled, request == tailRequest else { return }
      withAnimation(request.animated ? .easeOut(duration: 0.17) : nil) {
        proxy.scrollTo("tail", anchor: .bottom)
      }
      for delay in ChatTailFollow.correctionDelays {
        do { try await Task.sleep(nanoseconds: delay) } catch { return }
        guard !Task.isCancelled, request == tailRequest else { return }
        if !atTail && (!request.animated || delay == ChatTailFollow.correctionDelays.last) {
          proxy.scrollTo("tail", anchor: .bottom)
        }
      }
      tailFollow.finish(request)
    }
  #endif

  private func observeViewport(height: CGFloat, visible: Bool, _ proxy: ScrollViewProxy) -> some View {
    let metrics = ChatViewport(height: height, visible: visible,
      lastSequence: feed.last?.sequence ?? 0, sending: outgoing?.serial)
    return Color.clear.allowsHitTesting(false)
      .onAppear { updateViewport(metrics, proxy) }
      .onValueChange(metrics) { _, value in updateViewport(value, proxy) }
  }

  private func updateViewport(_ metrics: ChatViewport, _ proxy: ScrollViewProxy) {
    guard metrics.height > 0 else { return }
    #if os(iOS)
      let expanding = viewportHeight > 0 && metrics.height > viewportHeight
    #endif
    let resized = viewportHeight != metrics.height
    if resized { viewportHeight = metrics.height }
    let visible = metrics.visible
    #if os(iOS)
      if expanding && followLatest && !obscured && restoreStart == nil {
        proxy.scrollTo("tail", anchor: .bottom)
        return
      }
    #endif
    // Only follow the keyboard if we were reading the newest message.
    if resized && followLatest && !visible {
      #if os(iOS)
        if !tailFollow.active { requestTail() }
      #else
        proxy.scrollTo("tail", anchor: .bottom)
        return
      #endif
    }
    if atTail != visible { atTail = visible }
    #if os(iOS)
      if visible && !returnPath.isEmpty { returnPath.reachedTail() }
    #else
      if visible && unreadBelow != 0 { unseenSequences.removeAll() }
    #endif
  }

  @ViewBuilder private var draftExtras: some View {
    if pending.quote.sequence > 0 {
      HStack(spacing: 8) {
        Image(systemName: "arrowshape.turn.up.left.fill").foregroundStyle(Color.accentColor)
        Button { Task { await reveal(pending.quote.sequence) } } label: {
          QuoteStrip(message: pending.quote, sent: false)
        }.buttonStyle(.plain)
        Spacer(minLength: 0)
        Button { selectQuote(.none) } label: {
          Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
            .frame(width: 44, height: 44)
        }.buttonStyle(.plain).accessibilityLabel(Text(tr("取消引用")))
      }
    }
    if pending.text.utf8.count > 6000 {
      Text(tr("草稿过长，请先精简内容")).foregroundStyle(.red).font(.footnote)
    }
    if pending.textFile {
      HStack {
        Text("TXT · 请先移除密码和密钥").font(.caption)
        Button("移除") { attach(nil) }
      }
    } else if let attachment = pending.image, let image = ChatPhoto(data: attachment) {
      HStack {
        Image(chatPhoto: image).resizable().scaledToFit().frame(height: 70)
        Button {
          attach(nil)
        } label: {
          Label(tr("移除图片"), systemImage: "xmark")
        }.fcAction(.destructive, size: .small)
      }
    }
  }

  @ViewBuilder var composer: some View {
    #if os(iOS)
      if pending.quote.sequence > 0 || pending.text.utf8.count > 6000 || pending.image != nil {
        VStack(spacing: 4) { draftExtras }
          .padding(.horizontal, 10).padding(.vertical, 4)
          .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16))
      }
    #else
      draftExtras
    #endif
    HStack(alignment: .bottom, spacing: 8) {
      #if os(iOS)
        #if FCP_DESK
          Button {
            selectingLog = true
          } label: {
            Image(systemName: "paperclip")
          }
          .buttonStyle(ChatCircle())
          .accessibilityIdentifier("chat.file")
          .accessibilityLabel("添加文本日志")
          .fileImporter(isPresented: $selectingLog, allowedContentTypes: [.plainText]) { result in
            do {
              let url = try result.get()
              let access = url.startAccessingSecurityScopedResource()
              defer { if access { url.stopAccessingSecurityScopedResource() } }
              let file = try FileHandle(forReadingFrom: url)
              defer { try? file.close() }
              guard let data = try file.read(upToCount: 524289), !data.isEmpty,
                data.count <= 524288,
                String(data: data, encoding: .utf8) != nil
              else { throw Failure("invalid_input") }
              pending.attach(data)
              pending.textFile = true
              persist()
            } catch { failed(error) }
          }
        #endif
        AttachmentPicker(
          accepted: { jpeg in
            attach(jpeg)
          }, failed: failed
        ).buttonStyle(ChatCircle()).accessibilityIdentifier("chat.image")
        HStack(alignment: .bottom, spacing: 0) {
          ChatEditor(text: field, height: $editorHeight, editor: editor) {
            dock.returnToText(available: viewportHeight + controlsHeight)
          }
            .frame(height: editorHeight)
            .background(ChatEmojiHost(editor: editor).frame(width: 0, height: 0))
            .overlay(alignment: .leading) {
              if pending.text.isEmpty {
                Text(tr("输入消息…")).foregroundStyle(.secondary).lineLimit(1)
                  .padding(.leading, 10).allowsHitTesting(false).accessibilityHidden(true)
              }
            }
            .padding(.leading, 3).padding(.vertical, 2)
          Button(action: togglePanel) {
            Image(systemName: dock.emoji ? "keyboard" : "face.smiling")
              .font(.title2).foregroundStyle(.secondary)
              .frame(width: 44, height: 44).contentShape(Rectangle())
          }
          .accessibilityLabel(Text(dock.emoji ? tr("键盘") : tr("表情")))
          .accessibilityIdentifier("chat.mode")
        }
        .background(FCGlassSurface(input: true))
      #elseif os(macOS)
        Button {
          let panel = NSOpenPanel()
          panel.allowedContentTypes = [.png, .jpeg]
          guard panel.runModal() == .OK, let url = panel.url else { return }
          guard let data = try? Data(contentsOf: url, options: .mappedIfSafe), data.count <= 524288,
            NSImage(data: data) != nil
          else {
            failed(Failure("image_size"))
            return
          }
          attach(data)
        } label: {
          Label(tr("添加图片"), systemImage: "photo")
        }.labelStyle(.iconOnly)
        messageField
        Button {
          NSApp.orderFrontCharacterPalette(nil)
        } label: {
          Image(systemName: "face.smiling")
        }.help(tr("表情"))
      #else
        TextField(tr("输入消息"), text: field)
      #endif
      Button {
        Task { await send() }
      } label: {
        #if os(iOS)
          Image(systemName: "arrow.up")
        #else
          Text(tr("发送"))
        #endif
      }
      #if os(iOS)
        .buttonStyle(ChatCircle(send: true))
      #endif
      .accessibilityLabel(tr("发送")).disabled(
        !verified || busy || outgoing != nil || pending.empty || pending.text.utf8.count > 6000 || retry)
    }
      #if os(iOS)
        .disabled(busy && !sending)
        .buttonStyle(.plain).tint(Color.accentColor)
        .padding(.horizontal, -chatControlOutset).padding(.vertical, 2)
      #else
        .disabled(busy)
      #endif
      #if !os(tvOS) && !os(iOS)
        .padding(6).background(
          Color.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 20))
      #endif
  }

  #if !os(tvOS)
    @ViewBuilder private var messageField: some View {
      if #available(iOS 16, macOS 13, *) {
        TextField(tr("输入消息…"), text: field, axis: .vertical).lineLimit(1...5)
          .textFieldStyle(.plain).padding(.horizontal, 10).padding(.vertical, 9).frame(
            minHeight: 40
          )
          #if os(iOS) && !FCP_DESK
            .background(
              Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 18))
          #else
            .background(.background, in: RoundedRectangle(cornerRadius: 15))
          #endif
      } else {
        // Keep a scrollable editor for long messages and multi-line pastes.
        Text(pending.text + " ").lineLimit(4).padding(.horizontal, 6).padding(.vertical, 9)
          .frame(maxWidth: .infinity, alignment: .leading).hidden()
          .overlay {
            TextEditor(text: field)
              .accessibilityLabel(tr("输入消息"))
              .overlay(alignment: .leading) {
                if pending.text.isEmpty {
                  Text(tr("输入消息…")).foregroundStyle(.secondary).padding(.leading, 6)
                    .allowsHitTesting(false).accessibilityHidden(true)
                }
              }
          }
          .font(.body).clipShape(RoundedRectangle(cornerRadius: 8))
          .overlay { RoundedRectangle(cornerRadius: 8).stroke(.secondary.opacity(0.35)) }
      }
    }
  #endif

  #if !FCP_DESK
    private func request(_ scope: String, granted: Bool = false) {
      let target = chat
      if granted {
        Task { await consent(scope, allow: false, target: target) }
      } else {
        approving = target
        permit = scope
      }
    }
    private func consent(_ scope: String, allow: Bool, target: Value) async {
      guard !busy else { return }
      guard target.id == chat.id, target["round"].int == chat["round"].int,
        target["owner_id"].string == chat["owner_id"].string, !chat["closed"].flag,
        (scope == "check" || scope == "local") ? automated : chat["assigned"].flag
      else { operationError = tr("接待状态已变化，请重新确认。"); return }
      busy = true
      defer { busy = false }
      do {
        if scope == "check" {
          let result = try await api.call("supportSelfCheck", ["thread": target["id"], "round": target["round"]])
          checkResult = result["finding"].string + "\n\n" + result["reply"].string
        } else if scope == "local" {
          refresh(try await api.call("network"))
          refreshed = true
        } else {
          _ = try await api.call(
            "supportConsent",
            ["thread": target["id"], "scope": .string(scope), "owner": target["owner_id"],
             "round": target["round"], "seconds": .number(allow ? 300 : 0)])
          if scope == "refresh" { refreshed = false }
        }
      } catch let error as Failure where ["conflict", "forbidden"].contains(error.code) {
        operationError = tr("接待状态或授权已变化，请核对当前授权后重试。")
      } catch { failed(error) }
      await read()
    }
  #endif
  func operate(_ operation: String) async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    do {
      #if FCP_DESK
        let generation = diagnosisGeneration
      #endif
      var args: Fields = ["id": chat["id"]]
      if ["close", "release", "deskHandback"].contains(operation) { args["round"] = chat["round"] }
      let v = try await api.call(operation, args)
      switch operation {
      #if FCP_DESK
        case "diagnose":
          guard canInspect, v["authorized_until"].int == chat["diagnose_until"].int,
            generation == diagnosisGeneration, phase == .active, chat["mine"].flag,
            seatCapabilities.contains("diagnose"), !retry
          else { return }
          report = v
          tool = .diagnosis
      #endif
      case "refresh": await read()
      default: finish()
      }
    } catch {
      if operation == "deskHandback", let code = (error as? Failure)?.code,
        code == "ai_disabled" || code == "conflict"
      {
        operationError =
          code == "ai_disabled" ? tr("当前接待策略或智能体不可用，请继续人工接待。") : tr("会话状态已变化，请先回复客户的待处理消息。")
        await read()
      } else {
        failed(error)
      }
    }
  }

  func send(retrying failedPost: ChatDraft? = nil) async {
    var post = failedPost ?? pending
    guard verified, !retry, outgoing == nil, !busy, !post.empty, post.text.utf8.count <= 6000,
      !desk || chat["mine"].flag
    else { return }
    #if os(iOS)
      if let failedPost, pending.serial != failedPost.serial {
        guard let index = failedPosts.firstIndex(where: { $0.serial == failedPost.serial }) else { return }
        failedPosts.remove(at: index)
      }
      sending = true
      defer { sending = false }
      returnPath.removeAll()
    #endif
    busy = true
    defer { busy = false }
    post.sentAt = now
    let destination = chat
    // Capture the request before yielding. A retry must not consume the next draft.
    let request = post.payload(for: destination, desk: desk)
    if pending.serial == post.serial { persist() }
    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
      outgoing = post
    }
    accepted = 0
    if pending.serial == post.serial {
      pending = ChatDraft()
      #if !FCP_DESK
        diagnosticDraft = false
        saveMemberDraft()
      #endif
    }
    requestTail()
    do {
      let result = try await api.call("supportSend", request)
      guard outgoing?.serial == post.serial else { return }
      accepted = result.sequence
      #if FCP_DESK
        deskDrafts?.sent(post.serial, in: destination, failed: false)
      #endif
      if accepted > 0 && feed.contains(where: { $0.sequence == accepted }) { outgoing = nil }
      await read()
    } catch {
      #if FCP_DESK
        deskDrafts?.sent(post.serial, in: destination, failed: true)
      #endif
      guard outgoing?.serial == post.serial else { return }
      outgoing = nil
      #if os(iOS)
        if chat.id == destination.id, chat["round"].int == destination["round"].int {
          post.failed = true
          failedPosts.append(post)
        }
      #else
        pending = post
        pending.failed = true
      #endif
      if let code = (error as? Failure)?.code,
        desk && (code == "forbidden" || code == "unauthorized" || code == "not_found")
      {
        finish()
        failed(error)
      } else if desk && (error as? Failure)?.code == "conflict" {
        operationError = tr("会话或快捷回复已更新，请重新核对草稿。")
        await read()
      } else if !desk {
        failed(error)
      }
    }
  }

  func older() async {
    guard !busy, let first = feed.first else { return }
    #if FCP_DESK
      if !localEarlier.isEmpty {
        let batch = Array(localEarlier.suffix(50))
        localEarlier.removeLast(batch.count)
        feed.insert(contentsOf: batch, at: 0)
        history = !localEarlier.isEmpty || remoteEarlier
        return
      }
    #endif
    busy = true
    defer { busy = false }
    do {
      let page = try await previousPage(thread: chat, before: first.sequence)
      guard !desk || page["thread"]["round"].int == chat["round"].int else { return }
      guard !Task.isCancelled else { return }
      feed.insert(contentsOf: page.chatRows, at: 0)
      history = page["more"].flag
      #if FCP_DESK
        remoteEarlier = history
        deskModel.cache.store(chat, rows: feed, more: history)
      #endif
    } catch { failed(error) }
  }
  #if os(iOS)
    private func incomingEntries(_ rows: [Value]) -> [ChatReadWindow.Entry] {
      let cursor = max(reading.seen, chat["seen"].int)
      return rows.compactMap { row in
        guard row.sequence > cursor, row["staff"].flag != desk else { return nil }
        return ChatReadWindow.Entry(sequence: row.sequence, system: row["source"].string == "system")
      }
    }

    private func prepareReading() async throws {
      // The first request returns the newest page. Find the unread boundary before
      // enabling receipts, including records already cached by the staff app.
      var entries = incomingEntries(feed)
      while !reading.opened, let oldest = feed.first?.sequence,
        ChatReadWindow.needsEarlierPage(unread: chat["unread"].int, loaded: entries.count,
          oldest: oldest, seen: chat["seen"].int, more: history)
      {
        try Task.checkCancellation()
        let previous: [Value]
        let more: Bool
        #if FCP_DESK
          if !localEarlier.isEmpty {
            previous = localEarlier
            localEarlier.removeAll()
            more = remoteEarlier
          } else {
            (previous, more) = try await earlierPage(before: oldest)
            remoteEarlier = more
          }
        #else
          (previous, more) = try await earlierPage(before: oldest)
        #endif
        guard feed.first?.sequence == oldest else { throw CancellationError() }
        history = more && !previous.isEmpty
        guard !previous.isEmpty else { break }
        entries.insert(contentsOf: incomingEntries(previous), at: 0)
        feed.insert(contentsOf: previous, at: 0)
      }
      let previousUnread = reading.opened ? reading.entries.count : nil
      reading.replace(entries, through: chat["seen"].int)
      if reading.entries.count != previousUnread { onUnreadChange(reading.entries.count) }
    }

    private func earlierPage(before oldest: Int) async throws -> ([Value], Bool) {
      let thread = chat
      let page = try await previousPage(thread: thread, before: oldest)
      try Task.checkCancellation()
      guard phase == .active, page["thread"].id == thread.id,
        page["thread"]["round"].int == thread["round"].int
      else { throw CancellationError() }
      return (page.chatRows.filter { $0.sequence < oldest }, page["more"].flag)
    }
  #endif

  private func acknowledgeVisibleMessages() async {
    guard !acknowledging else { retryReceipt = true; return }
    acknowledging = true
    defer { acknowledging = false }
    repeat {
      retryReceipt = false
      #if os(iOS)
        guard let target = readableSequence else { return }
      #else
        guard verified, phase == .active, atTail, !obscured, !retry, chat["unread"].int > 0,
          let target = feed.last?.sequence, target > lastSeen else { return }
      #endif
      let thread = chat
      do {
        _ = try await api.call("supportRead", ["thread": thread["id"], "seq": .number(target)])
      } catch {
        retryReceipt = true
        return
      }
      guard chat.id == thread.id, chat["round"].int == thread["round"].int else { return }
      lastSeen = max(lastSeen, target)
      #if os(iOS)
        reading.confirm(target)
        onUnreadChange(reading.entries.count)
      #else
        onUnreadChange(0)
      #endif
    } while retryReceipt
  }

  func read() async {
    guard !live, phase == .active else { return }
    live = true
    defer { live = false }
    do {
      let id: String
      if desk {
        id = seatID
      } else if chat.id.isEmpty {
        let opened = try await api.call("supportOpen")
        guard !Task.isCancelled else { return }
        chat = opened
        id = opened.id
      } else {
        id = chat.id
      }
      var after = feed.last?.sequence ?? 0
      // Revalidate unread prompts from the live thread. A prefetched message
      // must neither authorize an action nor skip the current seat’s request.
      if !desk, !verified, chat["unread"].int > 0, let first = feed.first {
        after = max(0, first.sequence - 1)
      }
      let received = try await api.call(
        "supportMessages", ["thread": .string(id), "after": .number(after)])
      guard !Task.isCancelled, phase == .active else { return }
      #if FCP_DESK
        var page = received
        if chat.id.isEmpty || chat["round"].int != page["thread"]["round"].int {
          if !chat.id.isEmpty {
            tool = nil
            note = ""
            clearDiagnosis()
            pending = ChatDraft()
            deskDrafts?.remove(chat)
            feed.removeAll()
            localEarlier.removeAll()
            remoteEarlier = false
            outgoing = nil
            accepted = 0
            reading = ChatReadWindow()
            visibleRows = ChatVisibleRange()
            placed = false
            failedPosts.removeAll()
            lastSeen = 0
            page = try await api.call("supportMessages", ["thread": .string(id)])
            guard !Task.isCancelled, phase == .active else { return }
          }
          pending = deskDrafts?.restore(page["thread"]) ?? ChatDraft()
        }
      #else
        var page = received
      #endif
      #if os(iOS) && !FCP_DESK
        if !chat.id.isEmpty && chat["round"].int != page["thread"]["round"].int {
          failedPosts.removeAll()
        }
      #endif
      #if os(iOS)
        if chat["round"] != page["thread"]["round"] {
          returnPath.removeAll()
          restoreStart = nil
          tailFollow.stop()
        }
      #endif
      #if !FCP_DESK
        // Retire untouched drafts from an earlier consultation. Preserve any
        // edits made while the first live request was in flight.
        if restoredDraftID == pending.serial, chat["round"] != page["thread"]["round"] {
          pending = ChatDraft()
        }
      #endif
      chat = page["thread"]
      #if !FCP_DESK
        remoteState = page["remote"]
      #endif
      verified = true
      #if !os(iOS)
        let seen = chat["seen"].int
        if let first = unseenSequences.first, first <= seen {
          unseenSequences.removeAll { $0 <= seen }
        }
      #endif
      if pending.quote.sequence > 0 && !mayQuote(pending.quote) { selectQuote(.none) }
      retry = false
      #if FCP_DESK
        if tool == .diagnosis
          && (!canInspect || !chat["mine"].flag
            || report["authorized_until"].int != chat["diagnose_until"].int)
        {
          clearDiagnosis()
        }
      #endif
      let initialPage = feed.isEmpty
      if initialPage { history = page["more"].flag }
      #if FCP_DESK
        let previousSequence = feed.last?.sequence
      #endif
      var catchUp = after > 0
      while true {
        let cursor = feed.last?.sequence ?? 0
        let incoming = page.chatRows.filter { $0.sequence > cursor }
        if !incoming.isEmpty {
          #if os(iOS)
            let follow = reading.mayFollowTail(placed: placed, atTail: atTail) && !obscured
            failedPosts.removeAll { failed in incoming.contains { $0["ownKey"].string == failed.serial } }
          #else
            let follow = feed.isEmpty || atTail
          #endif
          if let serial = outgoing?.serial ?? (pending.failed ? pending.serial : nil),
            incoming.contains(where: {
              $0["ownKey"].string == serial || (accepted > 0 && $0.sequence == accepted)
            })
          {
            outgoing = nil
            accepted = 0
            if pending.serial == serial { pending = ChatDraft() }
            #if FCP_DESK
              deskDrafts?.sent(serial, in: chat, failed: false)
            #endif
          }
          feed += incoming
          if follow {
            requestTail(animated: true)
          } else {
            #if !os(iOS)
              // The desk counts customer messages only, not another agent's replies.
              unseenSequences.append(contentsOf: incoming.compactMap { item in
                guard item.sequence > seen, item["staff"].flag != desk,
                  item["source"].string != "system" else { return nil }
                return item.sequence
              })
            #endif
          }
        }
        catchUp = catchUp && page["more"].flag && !incoming.isEmpty
        if !catchUp { break }
        page = try await api.call(
          "supportMessages",
          [
            "thread": .string(id), "after": .number(feed.last?.sequence ?? 0),
          ])
        guard !Task.isCancelled, phase == .active, page["thread"]["round"].int == chat["round"].int
        else { return }
      }
      #if FCP_DESK
        if initialPage && feed.count > 50 {
          localEarlier = Array(feed.dropLast(50))
          feed = Array(feed.suffix(50))
          remoteEarlier = history
          history = true
        }
        if !reading.opened || previousSequence != feed.last?.sequence || chat["seen"].int > reading.seen {
          try await prepareReading()
        }
        if previousSequence != feed.last?.sequence {
          deskModel.cache.store(chat, rows: localEarlier + feed, more: localEarlier.isEmpty ? history : remoteEarlier)
        }
      #else
        #if os(iOS)
          if !reading.opened || received["messages"].items.count > 0 || chat["seen"].int > reading.seen {
            try await prepareReading()
          }
        #endif
        let seq = page["assistance_seq"].int
        let scope = page["assistance"].string
        if seq > lastPrompt, chat["assigned"].flag, !chat["closed"].flag,
          page["thread"]["owner_id"].string == chat["owner_id"].string,
          (scope == "diagnose" && !canInspect || scope == "refresh" && !canRefresh),
          permit.isEmpty, operationError.isEmpty, !assistanceOpen, checkResult.isEmpty {
          lastPrompt = seq
          promptTask?.cancel()
          let target = chat
          promptTask = Task { @MainActor in
            do { try await Task.sleep(nanoseconds: 3_000_000_000) } catch { return }
            guard phase == .active, verified, !retry, !busy, !obscured,
              lastPrompt == seq, target.id == chat.id, chat["member"].flag,
              target["round"].int == chat["round"].int, !chat["closed"].flag,
              chat["assigned"].flag, target["owner_id"].string == chat["owner_id"].string,
              operationError.isEmpty, scope == "diagnose" ? !canInspect : !canRefresh
            else { return }
            request(scope)
          }
        }
        handoff.sync(chat, through: feed.last?.sequence ?? 0)
      #endif
      #if os(iOS)
        if retryReceipt { await acknowledgeVisibleMessages() }
      #else
        await acknowledgeVisibleMessages()
      #endif
      if !desk && !chat["refresh_id"].string.isEmpty && canRefresh {
        let lines = try await api.call("supportAssist", ["id": chat["refresh_id"]])
        refresh(lines)
        refreshed = true
      }
    } catch {
      if Task.isCancelled { return }
      retry = true
      #if !FCP_DESK
        if let code = (error as? Failure)?.code, ["unauthorized", "not_found", "forbidden", "disabled"].contains(code) {
          verified = false
          chat = .none
          feed.removeAll()
          pending = ChatDraft()
          history = false
          #if os(iOS)
            reading = ChatReadWindow()
            placed = false
            failedPosts.removeAll()
          #endif
        }
      #endif
      #if FCP_DESK
        clearDiagnosis()
      #endif
      if let code = (error as? Failure)?.code,
        code == "unauthorized" || (code == "forbidden" || code == "not_found") && desk
      {
        if desk { finish() }
        failed(error)
      }
    }
  }
}
#if FCP_DESK
  private extension View {
    @ViewBuilder func customerToolbar<Item: ToolbarContent>(_ item: Item) -> some View {
      if #available(iOS 26.0, *) {
        toolbar { item.sharedBackgroundVisibility(.hidden) }
      } else {
        toolbar { item }
      }
    }
  }
#endif

private extension View {
  #if os(iOS)
    // Observe intentional scrolling without registering another drag recognizer
    // on top of the scroll view and the per-message reply gesture.
    @ViewBuilder func onChatScrollInteraction(_ action: @escaping () -> Void) -> some View {
      if #available(iOS 18, *) {
        onScrollPhaseChange { _, phase in
          if phase == .interacting { action() }
        }
      } else {
        simultaneousGesture(DragGesture(minimumDistance: 5).onChanged { _ in action() })
      }
    }
  #endif

  @ViewBuilder func initialChatAnchor(_ initial: UnitPoint, follow: Bool) -> some View {
    if #available(iOS 18, macOS 15, tvOS 18, *) {
      // Don't jump to the first unread from a lazy stack's estimated bottom.
      defaultScrollAnchor(initial, for: .initialOffset)
        .defaultScrollAnchor(follow ? .bottom : nil, for: .sizeChanges)
    } else {
      self
    }
  }
}
extension Value {
  fileprivate var chatRows: [Value] {
    self["messages"].items.map { m in
      var row = m.fields
      let seq = String(m.sequence)
      row["quote"] = self["quotes"][seq]
      row["ownKey"] = self["own_keys"][seq]
      return .object(row)
    }
  }
  fileprivate var messageDate: Date { Date(timeIntervalSince1970: Double(self["at"].int)) }
  fileprivate var sequence: Int { self["seq"].int }
}
private struct QuoteStrip: View {
  let message: Value
  let sent: Bool
  var body: some View {
    let accent = sent ? Color.white : Color.accentColor
    let snippet = message["text"].string.split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
    VStack(alignment: .leading, spacing: 2) {
      Text(verbatim: message["source"].string == "ai" ? tr("AI 助手") : message.name)
        .font(.caption.bold()).foregroundStyle(accent).lineLimit(1)
      Text(verbatim: snippet.isEmpty ? tr("附件") : snippet)
        .font(.subheadline).foregroundStyle(sent ? Color.white : Color.primary)
        .lineLimit(1).truncationMode(.tail)
    }
    .multilineTextAlignment(.leading)
    .padding(.horizontal, 10).padding(.vertical, 6)
    .background(accent.opacity(sent ? 0.18 : 0.09))
    .overlay(alignment: .leading) { Rectangle().fill(accent).frame(width: 3) }
    .clipShape(RoundedRectangle(cornerRadius: 6))
  }
}
private struct ChatBubbleShape: Shape {
  let own: Bool
  let tail: Bool

  func path(in rect: CGRect) -> Path {
    let radius = min(16, rect.width / 2, rect.height / 2)
    guard tail else { return Path(roundedRect: rect, cornerRadius: radius) }
    // The tip extends into the timeline's side padding, outside the text area.
    let x = rect.maxX, y = rect.maxY
    var path = Path()
    path.move(to: CGPoint(x: x, y: y - radius))
    path.addCurve(to: CGPoint(x: x + 6, y: y - 1),
      control1: CGPoint(x: x, y: y - 7), control2: CGPoint(x: x + 1, y: y - 4))
    path.addQuadCurve(to: CGPoint(x: x - 6, y: y - 3), control: CGPoint(x: x, y: y + 1))
    path.addQuadCurve(to: CGPoint(x: x - radius, y: y), control: CGPoint(x: x - 10, y: y))
    path.addArc(tangent1End: CGPoint(x: rect.minX, y: y),
      tangent2End: CGPoint(x: rect.minX, y: rect.midY), radius: radius)
    path.addArc(tangent1End: rect.origin, tangent2End: CGPoint(x: x, y: rect.minY), radius: radius)
    path.addArc(tangent1End: CGPoint(x: x, y: rect.minY),
      tangent2End: CGPoint(x: x, y: y), radius: radius)
    path.closeSubpath()
    return own ? path : path.applying(CGAffineTransform(translationX: 2 * rect.midX, y: 0).scaledBy(x: -1, y: 1))
  }
}

#if os(iOS)
  // Keep both ticks together as one inline glyph, even at a line break.
  private let doubleTick = UIGraphicsImageRenderer(size: CGSize(width: 17, height: 11)).image { renderer in
    let pen = renderer.cgContext
    pen.setLineCap(.round)
    pen.setLineJoin(.round)
    pen.setLineWidth(1.6)
    pen.move(to: CGPoint(x: 1, y: 6))
    pen.addLine(to: CGPoint(x: 4, y: 9))
    pen.addLine(to: CGPoint(x: 11, y: 1.5))
    pen.move(to: CGPoint(x: 8, y: 8))
    pen.addLine(to: CGPoint(x: 9, y: 9))
    pen.addLine(to: CGPoint(x: 16, y: 1.5))
    pen.strokePath()
  }.withRenderingMode(.alwaysTemplate)
#endif

private struct Bubble: View {
  #if FCP_DESK
    @EnvironmentObject private var deskModel: DeskModel
  #endif
  let api: API
  let item: Value
  let own: Bool
  let grouped: Bool
  let tail: Bool
  let read: Bool
  let failed: (Error) -> Void
  let reveal: (Int) -> Void
  var sending = false
  var attachmentPending = false
  var retrySend: (() -> Void)? = nil
  @State private var logText: String?
  #if os(iOS)
    @State private var showingPhoto = false
  #endif
  @State private var photo: ChatPhoto?
  @State private var fetching = false
  private var timestamp: Text {
    Text(item.messageDate, style: .time).font(.caption2)
      .foregroundColor(own ? .white.opacity(0.86) : .secondary)
  }

  private var showsDelivery: Bool { own && retrySend == nil }
  private var deliveryLabel: String { sending ? tr("发送中") : read ? tr("已读") : tr("已发送") }
  private var deliveryFont: Font { .caption2.weight(sending ? .medium : .semibold) }
  private var deliveryColor: Color { .white.opacity(sending ? 0.85 : read ? 1 : 0.8) }

  #if os(iOS)
    private var deliverySymbol: Image {
      if sending { return Image(systemName: "clock") }
      return read ? Image(uiImage: doubleTick) : Image(systemName: "checkmark")
    }
  #endif

  // Inline probe and legacy text layout. Keep the space unbreakable.
  private var metadata: Text {
    guard showsDelivery else { return timestamp }
    #if os(iOS)
      let mark = Text(deliverySymbol)
    #else
      let mark = sending ? Text(Image(systemName: "clock")) : Text(verbatim: read ? "✓✓" : "✓")
    #endif
    return timestamp + Text(verbatim: " ") +
      mark.font(deliveryFont).foregroundColor(deliveryColor).accessibilityLabel(Text(deliveryLabel))
  }

  @ViewBuilder private var stamp: some View {
    #if os(iOS)
      HStack(alignment: .lastTextBaseline, spacing: 4) {
        timestamp
        if showsDelivery {
          deliverySymbol.font(deliveryFont).foregroundStyle(deliveryColor)
            .accessibilityLabel(deliveryLabel)
        }
      }
      .fixedSize()
      .accessibilityElement(children: .combine)
    #else
      metadata
    #endif
  }

  @ViewBuilder private func messageText(system: Bool) -> some View {
    let message = Text(verbatim: item["text"].string)
    let inline = item["file"].string.isEmpty
    #if os(iOS)
      if #available(iOS 16, *), inline, !system {
        ChatTrailingLayout {
          message.fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
          stamp
          (message + Text(verbatim: "  ") + metadata)
            .fixedSize(horizontal: false, vertical: true).hidden().accessibilityHidden(true)
            .allowsHitTesting(false)
        }
        .font(.body).lineSpacing(3)
      } else {
        (message + (inline ? Text(verbatim: "  ") + metadata : Text("")))
          .font(system ? .footnote : .body).lineSpacing(3)
          .multilineTextAlignment(system ? .center : .leading)
          .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
      }
    #else
      (message + (inline ? Text(verbatim: "  ") + metadata : Text("")))
        .font(system ? .footnote : .body).lineSpacing(3)
        .multilineTextAlignment(system ? .center : .leading)
        .fixedSize(horizontal: false, vertical: true).focusable()
    #endif
  }

  var body: some View {
    let system = item["source"].string == "system"
    VStack(alignment: system ? .center : own ? .trailing : .leading, spacing: 5) {
      #if !FCP_DESK
        if !system && !own && !grouped {
          Label(item["source"].string == "ai" ? tr("AI 助手") : item.name.isEmpty ? tr("客服") : item.name,
                systemImage: item["source"].string == "ai" ? "sparkles" : "headphones")
            .font(.caption.weight(.medium)).foregroundStyle(.secondary)
        }
      #endif
      VStack(alignment: system ? .center : item["quote"].sequence > 0 ? .leading : .trailing, spacing: 5) {
        if item["quote"].sequence > 0 {
          Button { reveal(item["quote"].sequence) } label: {
            QuoteStrip(message: item["quote"], sent: own)
          }.buttonStyle(.plain).accessibilityHint(Text(tr("查看原消息")))
        }
        if attachmentPending { Label(tr("附件"), systemImage: "paperclip") }
        if !item["text"].string.isEmpty {
          messageText(system: system)
        }
        if let logText {
          ScrollView { Text(verbatim: logText) }.frame(maxHeight: 240)
        } else if let photo {
          Image(chatPhoto: photo).resizable().scaledToFit().frame(maxHeight: 300).clipShape(
            RoundedRectangle(cornerRadius: 16))
            #if os(iOS)
              .onTapGesture { showingPhoto = true }
              .accessibilityAddTraits(.isButton)
              .accessibilityLabel(tr("查看图片"))
              .accessibilityAction { showingPhoto = true }
              .preference(key: ChatPhotoCover.self, value: showingPhoto)
              .sheet(isPresented: $showingPhoto) {
                ZStack(alignment: .topTrailing) {
                  Color.black.ignoresSafeArea()
                  ZoomPhoto(image: photo)
                  Button { showingPhoto = false } label: {
                    Image(systemName: "xmark.circle.fill").font(.title)
                      .foregroundStyle(.white, .black.opacity(0.6)).frame(width: 48, height: 48)
                  }.padding().accessibilityLabel(tr("关闭"))
                }
              }
            #endif
        } else if !item["file"].string.isEmpty {
          Button {
            Task { await load() }
          } label: {
            Label("查看图片或文本", systemImage: "photo")
          }.disabled(fetching)
        }
        if !item["file"].string.isEmpty || item["text"].string.isEmpty { stamp }
      }
      .padding(.horizontal, 13).padding(.vertical, 9)
      .foregroundStyle(system ? Color.secondary : own ? Color.white : Color.primary)
      .tint(own ? Color.white : Color.accentColor)
      .background(
        system
          ? Color.clear
          : own ? outgoingColor : Color.secondary.opacity(0.11),
        in: ChatBubbleShape(own: own, tail: tail && !system))
      .overlay(alignment: .leading) {
        if let retrySend {
          Button(action: retrySend) {
            Image(systemName: "exclamationmark.circle.fill")
              .font(.title3).foregroundStyle(.red)
              .frame(width: 44, height: 44).contentShape(Rectangle())
          }
          .buttonStyle(.plain)
          .accessibilityLabel(Text(tr("重试发送")))
          .accessibilityValue(Text(tr("发送失败")))
          .offset(x: -44)
        }
      }
    }.padding(.top, grouped ? 0 : 7)
      .frame(maxWidth: 520, alignment: system ? .center : own ? .trailing : .leading)
      .padding(own ? .leading : .trailing, system ? 0 : 42)
      .frame(maxWidth: .infinity, alignment: system ? .center : own ? .trailing : .leading)
  }
  private var outgoingColor: Color {
    .fast
  }

  func load() async {
    guard !fetching else { return }
    fetching = true
    defer { fetching = false }
    do {
      #if FCP_DESK
        let cacheKey = "file-" + item["file"].string
        if let saved = deskModel.cache.image(cacheKey) { photo = saved; return }
      #endif
      let media = try await api.call("supportImage", ["id": item["file"]])
      if media["type"].string == "text/plain", let data = Data(base64Encoded: media["image"].string)
      {
        logText = String(decoding: data, as: UTF8.self)
        return
      }
      guard let bytes = Data(base64Encoded: media["image"].string),
        let image = ChatPhoto(data: bytes)
      else { throw Failure("image_size") }
      #if FCP_DESK
        guard !Task.isCancelled else { return }
        _ = deskModel.cache.image(cacheKey, data: bytes)
      #endif
      photo = image
    } catch { failed(error) }
  }
}

#if os(iOS)
  import UIKit

  // The emoji grid belongs to the conversation. Keep the native text input and
  // its language, suggestions, selection and marked text under UIKit's control.
  private struct ChatScrollProbe: UIViewRepresentable {
    let editor: ChatEditorHandle
    func makeUIView(context: Context) -> UIView {
      let probe = UIView()
      probe.isUserInteractionEnabled = false
      editor.probe = probe
      return probe
    }
    func updateUIView(_ view: UIView, context: Context) {}
  }

  @MainActor private final class ChatEditorHandle {
    weak var probe: UIView?

    func animateDismissal(_ note: Notification) {
      guard let probe, let window = probe.window,
        let duration = note.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double,
        duration > 0,
        let curve = note.userInfo?[UIResponder.keyboardAnimationCurveUserInfoKey] as? UInt,
        let start = note.userInfo?[UIResponder.keyboardFrameBeginUserInfoKey] as? CGRect
      else { return }
      var parent = probe.superview
      while let current = parent, !(current is UIScrollView) { parent = current.superview }
      guard let scroll = parent as? UIScrollView, !scroll.isDragging, !scroll.isDecelerating else { return }
      let top = window.convert(start, from: window.screen.coordinateSpace).minY
      let distance = min(window.bounds.maxY - window.safeAreaInsets.bottom - top,
        scroll.contentOffset.y + scroll.adjustedContentInset.top)
      guard distance > 0 else { return }
      // The scroll view clamps to its new bottom immediately. Compensate
      // that displacement using the keyboard's own timing and curve.
      let layer = scroll.layer
      // Curve 7 is the system keyboard spring. UIView's fallback for
      // sublayerTransform trails the SwiftUI input bar. Match its measured
      // response in points, scaling the spring to the supplied duration.
      if curve == 7 {
        let spring = CASpringAnimation(keyPath: "sublayerTransform.translation.y")
        let speed = 0.35 / duration
        spring.mass = 1
        spring.stiffness = 510 * speed * speed
        spring.damping = 44 * speed
        spring.fromValue = -distance
        spring.toValue = 0
        spring.duration = duration
        spring.speed = 1.125
        layer.add(spring, forKey: "chat.dismiss")
      } else {
        UIView.performWithoutAnimation {
          layer.sublayerTransform = CATransform3DMakeTranslation(0, -distance, 0)
        }
        UIView.animate(withDuration: duration, delay: 0,
          options: [UIView.AnimationOptions(rawValue: curve << 16), .allowUserInteraction]) {
            layer.sublayerTransform = CATransform3DIdentity
          }
      }
    }

    weak var view: ChatInput?
    weak var emoji: ChatEmojiResponder?
  }

  private struct ChatEmojiHost: UIViewRepresentable {
    let editor: ChatEditorHandle

    func makeUIView(context: Context) -> ChatEmojiResponder {
      let responder = ChatEmojiResponder()
      responder.editor = editor
      editor.emoji = responder
      return responder
    }

    func updateUIView(_ view: ChatEmojiResponder, context: Context) {}
  }

  // Fit whole rows inside the keyboard's actual safe area, including after
  // rotation. The grid may scroll without changing the keyboard's own height.
  private final class ChatEmojiScroll: UIScrollView {
    let grid = UIStackView()

    override func layoutSubviews() {
      super.layoutSubviews()
      guard bounds.width > 0, bounds.height > 0 else { return }
      let height = max(44, bounds.height)
      let rowHeight = height / floor(height / 44)
      let size = CGSize(width: bounds.width, height: rowHeight * CGFloat(grid.arrangedSubviews.count))
      guard grid.frame.size != size else { return }
      grid.frame = CGRect(origin: .zero, size: size)
      contentSize = size
    }
  }

  // Keep the editor's inputView and input traits intact. A second responder
  // presents the original keyboard-style input view in UIKit's keyboard window.
  private final class ChatEmojiResponder: UIView {
    weak var editor: ChatEditorHandle?
    override var canBecomeFirstResponder: Bool { true }
    override var inputView: UIView? { panel }

    private var panel: UIInputView?
    private var panelSize = CGSize.zero

    func resize(height: CGFloat) {
      guard let window else { return }
      let size = CGSize(width: window.bounds.width, height: height)
      // UIKit can retain the old input view's size during rotation. Reuse the
      // panel (including its scroll position) until its actual size changes.
      guard panelSize != size else { return }
      panelSize = size
      panel = makePanel(size: size)
      if isFirstResponder { reloadInputViews() }
    }

    func present(height: CGFloat) -> Bool {
      guard window != nil else { return false }
      resize(height: height)
      return becomeFirstResponder()
    }

    private func makePanel(size: CGSize) -> UIInputView {
      let board = UIInputView(frame: CGRect(origin: .zero, size: size), inputViewStyle: .keyboard)
      board.allowsSelfSizing = true
      let height = board.heightAnchor.constraint(equalToConstant: size.height)
      height.priority = .init(999)
      height.isActive = true
      board.accessibilityIdentifier = "chat.emoji"
      let scroll = ChatEmojiScroll()
      scroll.contentInsetAdjustmentBehavior = .never
      scroll.translatesAutoresizingMaskIntoConstraints = false
      board.addSubview(scroll)
      let grid = scroll.grid
      grid.axis = .vertical
      grid.distribution = .fillEqually
      scroll.addSubview(grid)
      NSLayoutConstraint.activate([
        scroll.topAnchor.constraint(equalTo: board.topAnchor, constant: 6),
        scroll.bottomAnchor.constraint(equalTo: board.safeAreaLayoutGuide.bottomAnchor),
        scroll.leadingAnchor.constraint(equalTo: board.safeAreaLayoutGuide.leadingAnchor),
        scroll.trailingAnchor.constraint(equalTo: board.safeAreaLayoutGuide.trailingAnchor),
      ])
      let glyphs =
        "😀 😃 😄 😁 😆 😅 😂 🤣 😊 🙂 🙃 😉 😍 🥰 😘 😎 🤔 🧐 😮 😯 😱 😢 😭 😓 😬 🥹 😔 😤 😡 🤯 😴 🫡 👍 👎 👌 🙌 👏 🤝 🙏 💪 👋 🤗 🤞 🫶 ❤️ 💙 💚 💛 🎉 🎊 ✨ 🔥 💡 ✅ ❌ ⚠️ ❓ 💬 📱 💻 🌐 🔗 🐱 🚀 ⌫"
        .split(separator: " ").map(String.init)
      for i in stride(from: 0, to: glyphs.count, by: 7) {
        let row = UIStackView()
        row.distribution = .fillEqually
        grid.addArrangedSubview(row)
        for j in i..<(i + 7) {
          if j >= glyphs.count {
            row.addArrangedSubview(UIView())
            continue
          }
          let symbol = glyphs[j]
          let b = UIButton(type: .system)
          b.setTitle(symbol, for: .normal)
          b.titleLabel?.font = .systemFont(ofSize: 26)
          b.titleLabel?.adjustsFontSizeToFitWidth = true
          b.titleLabel?.minimumScaleFactor = 0.7
          if symbol == "⌫" { b.accessibilityLabel = tr("删除表情") }
          b.addAction(
            UIAction { [weak self] _ in
              guard let view = self?.editor?.view, view.isEditable else { return }
              if symbol == "⌫" { view.deleteBackward() } else { view.insertText(symbol) }
            }, for: .touchUpInside)
          row.addArrangedSubview(b)
        }
      }
      return board
    }
  }

  private final class ChatInput: UITextView, UITextViewDelegate {
    var update: ((String) -> Void)?
    var resize: ((CGFloat) -> Void)?
    var began: (() -> Void)?
    func textViewDidBeginEditing(_ textView: UITextView) { began?() }
    func textViewDidChange(_ textView: UITextView) {
      update?(text)
      measure()
    }
    private var measuredWidth: CGFloat = 0
    override func layoutSubviews() {
      super.layoutSubviews()
      guard bounds.width > 0, measuredWidth != bounds.width else { return }
      measuredWidth = bounds.width
      measure()
    }
    func measure() {
      guard bounds.width > 0 else { return }
      let height = min(
        124,
        max(
          40,
          ceil(
            sizeThatFits(CGSize(width: bounds.width, height: CGFloat.greatestFiniteMagnitude))
              .height)))
      resize?(height)
    }
  }
  private struct ChatEditor: UIViewRepresentable {
    @Binding var text: String
    @Binding var height: CGFloat
    let editor: ChatEditorHandle
    let began: () -> Void
    func makeUIView(context: Context) -> ChatInput {
      let v = ChatInput()
      // Keep UIKit's input aligned with the SwiftUI body size, including its upper bound.
      v.adjustsFontForContentSizeCategory = false
      v.backgroundColor = .clear
      v.accessibilityLabel = tr("输入消息")
      v.accessibilityIdentifier = "chat.editor"
      v.textContainerInset = UIEdgeInsets(top: 9, left: 5, bottom: 9, right: 5)
      v.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
      v.delegate = v
      editor.view = v
      return v
    }
    func updateUIView(_ v: ChatInput, context: Context) {
      let font = UIFontMetrics(forTextStyle: .body).scaledFont(
        for: .systemFont(ofSize: 17), maximumPointSize: 21, compatibleWith: UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(context.environment.dynamicTypeSize)))
      let fontChanged = v.font != font
      if fontChanged { v.font = font }
      v.isEditable = context.environment.isEnabled
      v.update = { text = $0 }
      v.resize = { [weak v] h in
        DispatchQueue.main.async { [weak v] in
          guard v?.window != nil, height != h else { return }
          height = h
        }
      }
      v.began = began
      if v.text != text && v.markedTextRange == nil {
        v.text = text
        v.measure()
      } else if fontChanged { v.measure() }
    }
  }
#endif

private struct ChatKeyboardScroll: ViewModifier {
  @ViewBuilder func body(content: Content) -> some View {
    #if os(iOS)
      if #available(iOS 16, *) {
        content.scrollDismissesKeyboard(.interactively)
      } else { content }
    #else
      content
    #endif
  }
}

#if os(iOS)
private struct ZoomPhoto: UIViewRepresentable {
  let image: UIImage
  final class Canvas: UIScrollView, UIScrollViewDelegate {
    let photo = UIImageView()
    private var lastSize = CGSize.zero
    override init(frame: CGRect) {
      super.init(frame: frame)
      delegate = self
      maximumZoomScale = 5
      photo.contentMode = .scaleAspectFit
      photo.isAccessibilityElement = true
      photo.accessibilityLabel = tr("查看图片")
      addSubview(photo)
      let tap = UITapGestureRecognizer(target: self, action: #selector(toggleZoom(_:)))
      tap.numberOfTapsRequired = 2
      addGestureRecognizer(tap)
    }
    required init?(coder: NSCoder) { nil }
    override func layoutSubviews() {
      super.layoutSubviews()
      if bounds.size != lastSize {
        lastSize = bounds.size
        zoomScale = 1
        photo.frame = CGRect(origin: .zero, size: lastSize)
        contentSize = lastSize
      }
    }
    func viewForZooming(in scrollView: UIScrollView) -> UIView? { photo }
    @objc private func toggleZoom(_ gesture: UITapGestureRecognizer) {
      let animate = !UIAccessibility.isReduceMotionEnabled
      if zoomScale > 1 { setZoomScale(1, animated: animate); return }
      let point = gesture.location(in: photo)
      let width = bounds.width / 2.5, height = bounds.height / 2.5
      zoom(to: CGRect(x: point.x - width/2, y: point.y - height/2, width: width, height: height), animated: animate)
    }
  }
  func makeUIView(context: Context) -> Canvas { Canvas(frame: .zero) }
  func updateUIView(_ view: Canvas, context: Context) { view.photo.image = image }
}
#endif
