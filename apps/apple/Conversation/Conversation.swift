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
private struct ChatViewport: PreferenceKey {
  struct Metrics: Equatable {
    var height: CGFloat = 0
    var bottom: CGFloat = 0
  }
  static let defaultValue = Metrics()
  static func reduce(value: inout Metrics, nextValue: () -> Metrics) {
    let next = nextValue()
    if next.height > 0 { value.height = next.height }
    if next.bottom != 0 { value.bottom = next.bottom }
  }
}
struct Conversation: View {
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
    @State private var handoff = CustomerHandoff()
    @State private var ratingRound: Int?
  #endif
  var takeDiagnostic: () -> String = { "" }
  var refresh: (Value) -> Void = { _ in }
  var failed: (Error) -> Void
  var onRead: () -> Void = {}
  var done: () -> Void = {}

  @Environment(\.scenePhase) private var phase
  @State private var chat = Value.none
  @State private var feed = [Value]()
  @State private var retry = false
  @State private var live = false
  @State private var busy = false
  @State private var selectingLog = false
  @State private var pending = ChatDraft()
  @State private var operationError = ""
  @State private var history = false
  @State private var assistanceOpen = false
  @State private var permit = ""
  @State private var approving = Value.none
  @State private var lastPrompt = 0
  @State private var checkResult = ""
  @State private var confirmation = ""
  @State private var refreshed = false
  @State private var viewportHeight: CGFloat = 0
  @State private var atTail = true
  @State private var unreadBelow = 0
  @State private var outgoing: ChatDraft?
  @State private var accepted = 0
  @State private var jump = 0
  @State private var highlight = 0
  @State private var locate = 0
  @State private var locating = false
  #if os(iOS)
    @State private var emoji = false
    @State private var dockInset: CGFloat = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var editorHeight: CGFloat = 40
    @State private var dismissal = 0
    @State private var toggle = 0

    private func dismissComposer() {
      emoji = false
      dismissal += 1
    }
  #endif
  @State private var lastSeen = 0
  var desk: Bool { !seatID.isEmpty }
  var now: Int { Int(Date().timeIntervalSince1970) }
  var canInspect: Bool { chat["diagnose_until"].int > now }
  var canRefresh: Bool { chat["refresh_until"].int > now }
  private var obscured: Bool {
    #if FCP_DESK
      detailPresented || tool != nil
    #else
      false
    #endif
  }
  private struct PollState: Equatable {
    let phase: ScenePhase
    let covered: Bool
  }
  var viewing: String {
    phase == .active && !retry && !obscured && atTail && !chat["closed"].flag ? chat.id : ""
  }
  func reportPresence(_ id: String, _ visible: Bool) async {
    guard !id.isEmpty else { return }
    _ = try? await api.call("supportPresence", ["thread": .string(id), "visible": .bool(visible)])
  }
  var body: some View {
    VStack(spacing: 12) {
      if chat.id.isEmpty && !retry { ProgressView() }
      if retry { Button(tr("消息同步失败，点此重试")) { Task { await read() } } }
      if !chat.id.isEmpty {
        #if !FCP_DESK
          #if os(iOS)
            VStack(alignment: .leading, spacing: 10) { memberTools }
              .contentShape(Rectangle())
              .simultaneousGesture(
                TapGesture().onEnded {
                  dismissComposer()
                }
              )
              .font(.subheadline).buttonStyle(.bordered).controlSize(.small)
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
        timeline
          #if os(iOS)
            .contentShape(Rectangle())
            .simultaneousGesture(
              TapGesture().onEnded {
                dismissComposer()
              })
          #endif
        #if FCP_DESK
          deskTools
            #if os(iOS)
              .simultaneousGesture(
                TapGesture().onEnded {
                  dismissComposer()
                })
            #endif
        #endif
        composer
      }
    }
    .padding(.horizontal, 18).padding(.vertical, 10)
    #if os(iOS) && !FCP_DESK
      .interactiveDismissDisabled()
    #endif
    #if os(iOS)
      .padding(.bottom, dockInset)
      .ignoresSafeArea(.keyboard, edges: .bottom)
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
        pending.edit(draft)
      }
    }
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
        while !Task.isCancelled {
          await read()
          await api.waitForChat(fallback: 3)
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
      let id = chat.id
      Task { await reportPresence(id, false) }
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
    @ViewBuilder private var memberTools: some View {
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
          if canInspect || canRefresh {
            Text(canInspect && canRefresh ? tr("已允许查询和刷新") : canInspect ? tr("已允许信息查询") : tr("已允许刷新一次"))
              .font(.caption).foregroundStyle(.secondary)
          }
        }
        Spacer(minLength: 0)
        if CustomerHandoff.available(in: chat) {
          Button(handoff.phase == .failed ? tr("重试转人工") : tr("转人工")) {
            Task { await requestHuman() }
          }.disabled(busy || handoff.phase == .refreshing || handoff.phase == .submitting)
        }
        if chat["member"].flag && (chat["assigned"].flag || automated) && !chat["closed"].flag {
          Button { assistanceOpen = true } label: {
            Label(chat["assigned"].flag ? tr("授权管理") : tr("智能排查"), systemImage: "checkmark.shield")
              .labelStyle(.titleOnly).fixedSize()
          }.disabled(busy || retry)
            .confirmationDialog(tr("排查协助"), isPresented: $assistanceOpen, titleVisibility: .visible) {
              if automated {
                Button(tr("检查套餐和线路")) { request("check") }
                Button(tr("刷新本机线路")) { request("local") }
              } else if chat["assigned"].flag {
                Button(canInspect ? tr("撤销诊断授权") : tr("允许信息查询")) {
                  request("diagnose", granted: canInspect)
                }
                Button(canRefresh ? tr("撤销刷新授权") : tr("允许刷新一次")) {
                  request("refresh", granted: canRefresh)
                }
              }
              Button(tr("取消"), role: .cancel) {}
            } message: { Text(assistanceStatus) }
        }
      }.frame(maxWidth: .infinity, alignment: .leading)
      if pending.text.isEmpty && !busy && automated {
        ScrollView(.horizontal, showsIndicators: false) {
          HStack {
            ForEach([tr("当前套餐"), tr("剩余流量"), tr("订单记录")], id: \.self) { query in
              Button(query) { field.wrappedValue = query }
            }
          }
        }
      }
      if chat["closed"].flag, chat["rating"].int > 0 {
        Text(tr("本次评价 · {0}/5", String(chat["rating"].int))).font(.footnote)
      } else if chat["closed"].flag && chat["can_rate"].flag {
        Button(tr("评价本次服务")) { ratingRound = chat["round"].int }
          .disabled(busy)
          .confirmationDialog(
            tr("请选择评分，提交后不可修改"),
            isPresented: Binding(
              get: { ratingRound != nil }, set: { if !$0 { ratingRound = nil } }),
            titleVisibility: .visible, presenting: ratingRound
          ) { round in
            ForEach((1...5).reversed(), id: \.self) { score in
              Button(String(repeating: "★", count: score) + "  \(score)/5") {
                Task { await rate(score, round: round) }
              }
            }
            Button(tr("取消"), role: .cancel) {}
          }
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
    private func rate(_ score: Int, round: Int) async {
      guard !busy, chat["can_rate"].flag, chat["round"].int == round else { return }
      busy = true
      defer { busy = false }
      do {
        _ = try await api.call(
          "supportRating",
          [
            "thread": chat["id"], "round": .number(round), "rating": .number(score),
          ])
      } catch let error as Failure where error.code == "conflict" {
        // The same round may already have been rated from another device.
      } catch { failed(error) }
      await read()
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
    if let post = outgoing ?? (pending.failed ? pending : nil) {
      HStack(spacing: 8) {
        if pending.failed && outgoing == nil {
          Button {
            Task { await send() }
          } label: {
            Image(systemName: "exclamationmark.circle.fill").foregroundStyle(.red)
          }.accessibilityLabel(Text(tr("重试发送"))).disabled(busy || (desk && retry))
        }
        VStack(alignment: .trailing, spacing: 4) {
          if post.quote.sequence > 0 { QuoteStrip(message: post.quote, sent: true) }
          if post.image != nil { Label(tr("附件"), systemImage: "paperclip") }
          if !post.text.isEmpty { Text(verbatim: post.text) }
          if pending.failed && outgoing == nil {
            Text(tr("发送失败")).font(.caption)
          } else {
            Image(systemName: accepted > 0 ? "checkmark" : "clock").font(.caption)
              .accessibilityLabel(Text(accepted > 0 ? tr("已发送") : tr("发送中")))
          }
        }.padding(12).foregroundStyle(.white).background(
          Color.indigo, in: ChatBubbleShape(own: true, tail: true))
      }.padding(.leading, 42).frame(maxWidth: .infinity, alignment: .trailing)
    }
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
        emoji = false
        toggle += 1
      }
    #endif
  }
  private func reveal(_ seq: Int) async {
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

  var timeline: some View {
    ScrollViewReader { proxy in
      ScrollView {
        VStack(spacing: 5) {
          if history { Button(tr("查看更早消息")) { Task { await older() } }.disabled(busy) }
          if feed.isEmpty {
            Text(tr("请勿发送账号密码和验证码")).foregroundStyle(.secondary)
          }
          ForEach(Array(feed.enumerated()), id: \.element.sequence) { index, item in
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
              reveal: { seq in Task { await reveal(seq) } }
            )
            .background(highlight == item.sequence ? Color.accentColor.opacity(0.17) : Color.clear,
              in: RoundedRectangle(cornerRadius: 14))
            .id(item.sequence)
            .contextMenu {
              if mayQuote(item) {
                Button { selectQuote(item) } label: {
                  Label(tr("引用回复"), systemImage: "arrowshape.turn.up.left")
                }.disabled(busy)
              }
            }
            #if os(iOS)
              .simultaneousGesture(DragGesture(minimumDistance: 24).onEnded { drag in
                let delta = drag.translation
                guard delta.width < -58, abs(delta.height) < -delta.width * 0.45,
                  mayQuote(item), !busy else { return }
                selectQuote(item)
              })
            #endif
          }
          sendingRow
          Color.clear.frame(height: 10).id("tail")
        }
        .padding(.horizontal, 8).padding(.top, 8)
        .background(GeometryReader { stack in
          Color.clear.preference(key: ChatViewport.self,
            value: .init(bottom: stack.frame(in: .named("chatScroll")).maxY))
        })
      }
      .coordinateSpace(name: "chatScroll")
      .background(GeometryReader { viewport in
        Color.clear.preference(key: ChatViewport.self, value: .init(height: viewport.size.height))
      })
      .onPreferenceChange(ChatViewport.self) { metrics in
        guard metrics.height > 0 else { return }
        let resized = viewportHeight != metrics.height
        if resized { viewportHeight = metrics.height }
        // Only follow the keyboard if we were reading the newest message.
        if resized && atTail && metrics.bottom > metrics.height + 1 {
          proxy.scrollTo("tail", anchor: .bottom)
          return
        }
        let visible = metrics.bottom <= metrics.height + 4
        if atTail != visible { atTail = visible }
        if visible && unreadBelow != 0 { unreadBelow = 0 }
      }
      .initialChatAnchor()
      .task(id: chat.id) {
        // The first page and the reader usually mount together. An onChange
        // alone misses the first jump, especially inside a presented sheet.
        guard !chat.id.isEmpty else { return }
        await Task.yield()
        guard !Task.isCancelled else { return }
        proxy.scrollTo("tail", anchor: .bottom)
      }
      .onValueChange(locate) { _, target in
        guard target > 0 else { return }
        locate = 0
        withAnimation(.easeInOut(duration: 0.24)) {
          proxy.scrollTo(target, anchor: .center)
          highlight = target
        }
      }
      .task(id: highlight) {
        guard highlight != 0 else { return }
        do { try await Task.sleep(nanoseconds: 1_500_000_000) } catch { return }
        withAnimation { highlight = 0 }
      }
      .onValueChange(jump) { _, _ in
        withAnimation(.easeOut(duration: 0.17)) { proxy.scrollTo("tail", anchor: .bottom) }
      }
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
    }
  }
  private var composerSpacing: CGFloat {
    #if os(iOS)
      2
    #else
      8
    #endif
  }

  @ViewBuilder var composer: some View {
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
        }
      }
    }
    HStack(alignment: .bottom, spacing: composerSpacing) {
      #if os(iOS)
        #if FCP_DESK
          Button {
            selectingLog = true
          } label: {
            Image(systemName: "paperclip").font(.title3).frame(width: 44, height: 44).contentShape(Rectangle())
          }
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
        ).font(.title3)
        HStack(alignment: .bottom, spacing: 0) {
          ChatEditor(text: field, height: $editorHeight, emoji: $emoji, dockInset: $dockInset,
            reduceMotion: reduceMotion, dismissal: dismissal, toggle: toggle)
            .frame(height: editorHeight)
            .overlay(alignment: .leading) {
              if pending.text.isEmpty {
                Text(tr("输入消息…")).foregroundStyle(.secondary).lineLimit(1)
                  .padding(.leading, 10).allowsHitTesting(false).accessibilityHidden(true)
              }
            }
            .padding(.leading, 3).padding(.vertical, 2)
          Button {
            emoji.toggle()
            toggle += 1
          } label: {
            Image(systemName: emoji ? "keyboard" : "face.smiling")
              .font(.title2).foregroundStyle(.secondary)
              .frame(width: 44, height: 44).contentShape(Rectangle())
          }
          .accessibilityLabel(Text(emoji ? tr("键盘") : tr("表情")))
          .accessibilityIdentifier("chat.mode")
        }
        .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 22))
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
          Image(systemName: "arrow.up.circle.fill").font(.system(size: 36))
            .frame(width: 44, height: 44).contentShape(Rectangle())
        #else
          Text(tr("发送"))
        #endif
      }.accessibilityLabel(tr("发送")).disabled(
        outgoing != nil || pending.empty || pending.text.utf8.count > 6000 || (desk && retry))
    }.disabled(busy)
      #if os(iOS)
        .buttonStyle(.plain).tint(Color.accentColor)
        .padding(.horizontal, -10).padding(.vertical, 2)
      #elseif !os(tvOS)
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

  func send() async {
    guard outgoing == nil, !busy, !pending.empty, pending.text.utf8.count <= 6000,
      !desk || (!retry && chat["mine"].flag)
    else { return }
    busy = true
    defer { busy = false }
    #if os(iOS)
      dismissComposer()
    #endif
    let post = pending
    let destination = chat
    outgoing = post
    accepted = 0
    pending = ChatDraft()
    jump += 1
    do {
      let result = try await api.call("supportSend", post.payload(for: destination, desk: desk))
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
      pending = post
      pending.failed = true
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
      let page = try await api.call(
        "supportMessages", ["thread": chat["id"], "before": .number(first.sequence)])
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
  func read() async {
    guard !live, phase == .active else { return }
    live = true
    defer { live = false }
    do {
      let id: String
      if desk {
        id = seatID
      } else if chat.id.isEmpty {
        id = try await api.call("supportOpen").id
      } else {
        id = chat.id
      }
      let received = try await api.call(
        "supportMessages", ["thread": .string(id), "after": .number(feed.last?.sequence ?? 0)])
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
            unreadBelow = 0
            lastSeen = 0
            page = try await api.call("supportMessages", ["thread": .string(id)])
            guard !Task.isCancelled, phase == .active else { return }
          }
          pending = deskDrafts?.restore(page["thread"]) ?? ChatDraft()
        }
      #else
        var page = received
      #endif
      chat = page["thread"]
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
      var catchUp = !feed.isEmpty
      while true {
        let cursor = feed.last?.sequence ?? 0
        let incoming = page.chatRows.filter { $0.sequence > cursor }
        if !incoming.isEmpty {
          let follow = feed.isEmpty || atTail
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
          if follow { jump += 1 } else { unreadBelow += incoming.filter { !owns($0) }.count }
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
        if previousSequence != feed.last?.sequence {
          deskModel.cache.store(chat, rows: localEarlier + feed, more: localEarlier.isEmpty ? history : remoteEarlier)
        }
      #else
        let seq = page["assistance_seq"].int
        let scope = page["assistance"].string
        if seq > lastPrompt, chat["assigned"].flag, !chat["closed"].flag,
          page["thread"]["owner_id"].string == chat["owner_id"].string,
          (scope == "diagnose" && !canInspect || scope == "refresh" && !canRefresh),
          permit.isEmpty, operationError.isEmpty, !assistanceOpen, checkResult.isEmpty {
          lastPrompt = seq
          request(scope)
        }
        handoff.sync(chat, through: feed.last?.sequence ?? 0)
      #endif
      if let last = feed.last, atTail, !obscured, chat["unread"].int > 0, lastSeen < last.sequence {
        _ = try await api.call(
          "supportRead", ["thread": chat["id"], "seq": .number(last.sequence)])
        lastSeen = last.sequence
        onRead()
      }
      if !desk && !chat["refresh_id"].string.isEmpty && canRefresh {
        let lines = try await api.call("supportAssist", ["id": chat["refresh_id"]])
        refresh(lines)
        refreshed = true
      }
    } catch {
      if Task.isCancelled { return }
      retry = true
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
  @ViewBuilder func initialChatAnchor() -> some View {
    if #available(iOS 18, macOS 15, tvOS 18, *) {
      defaultScrollAnchor(.bottom, for: .initialOffset)
        .defaultScrollAnchor(.bottom, for: .sizeChanges)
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
  @State private var logText: String?
  @State private var photo: ChatPhoto?
  @State private var fetching = false
  private var metadata: Text {
    let label = read ? tr("已读") : tr("已发送")
    let marks = own ? Text(verbatim: read ? " ✓✓" : " ✓").accessibilityLabel(Text(label)) : Text("")
    return (Text("  ") + Text(item.messageDate, style: .time) + marks).font(.caption2)
      .foregroundColor(own ? .white.opacity(0.86) : .secondary)
  }
  var body: some View {
    let system = item["source"].string == "system"
    VStack(alignment: system ? .center : own ? .trailing : .leading, spacing: 5) {
      VStack(alignment: system ? .center : item["quote"].sequence > 0 ? .leading : .trailing, spacing: 5) {
        if item["quote"].sequence > 0 {
          Button { reveal(item["quote"].sequence) } label: {
            QuoteStrip(message: item["quote"], sent: own)
          }.buttonStyle(.plain).accessibilityHint(Text(tr("查看原消息")))
        }
        if !item["text"].string.isEmpty {
          (Text(verbatim: item["text"].string)
            + (item["file"].string.isEmpty ? metadata : Text(""))).lineSpacing(3)
            .font(system ? .footnote : .body)
            .multilineTextAlignment(system ? .center : .leading)
            .fixedSize(horizontal: false, vertical: true)
            #if os(iOS)
              .textSelection(.enabled)
            #else
              .focusable()
            #endif
        }
        if let logText {
          ScrollView { Text(verbatim: logText) }.frame(maxHeight: 240)
        } else if let photo {
          Image(chatPhoto: photo).resizable().scaledToFit().frame(maxHeight: 300).clipShape(
            RoundedRectangle(cornerRadius: 16))
        } else if !item["file"].string.isEmpty {
          Button {
            Task { await load() }
          } label: {
            Label("查看图片或文本", systemImage: "photo")
          }.disabled(fetching)
        }
        if !item["file"].string.isEmpty || item["text"].string.isEmpty { metadata }
      }
      .padding(.horizontal, 13).padding(.vertical, 9)
      .foregroundStyle(system ? Color.secondary : own ? Color.white : Color.primary)
      .tint(own ? Color.white : Color.accentColor)
      .background(
        system
          ? Color.clear
          : own ? outgoingColor : Color.secondary.opacity(0.11),
        in: ChatBubbleShape(own: own, tail: tail && !system))
    }.padding(.top, grouped ? 0 : 7)
      .frame(maxWidth: 520, alignment: system ? .center : own ? .trailing : .leading)
      .padding(own ? .leading : .trailing, system ? 0 : 42)
      .frame(maxWidth: .infinity, alignment: system ? .center : own ? .trailing : .leading)
  }
  private var outgoingColor: Color {
    #if os(iOS) && !FCP_DESK
      Color(uiColor: .systemBlue)
    #else
      Color(red: 0.15, green: 0.30, blue: 0.78)
    #endif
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

  // One dock drives the entire chat. Custom input-view frame notifications
  // must never resize the transcript while the keyboard host swaps views.
  private final class ChatInput: UITextView, UITextViewDelegate {
    var update: ((String) -> Void)?
    var resize: ((CGFloat) -> Void)?
    var changedMode: ((Bool) -> Void)?
    var insetChanged: ((CGFloat, Double) -> Void)?
    private var dockHeight: CGFloat = 0
    private var keyboardHeight: CGFloat = 0
    private var measuredSize: CGSize = .zero
    private var awaitingKeyboard = false
    private var returningToKeyboard = false
    private var swapHeight: CGFloat = 0
    private lazy var panelHeight: NSLayoutConstraint = {
      let constraint = panel.heightAnchor.constraint(equalToConstant: 300)
      constraint.priority = .init(999)
      constraint.isActive = true
      return constraint
    }()
    private lazy var panel: UIInputView = {
      let board = UIInputView(
        frame: CGRect(x: 0, y: 0, width: 320, height: keyboardHeight > 0 ? keyboardHeight : 300),
        inputViewStyle: .keyboard)
      board.allowsSelfSizing = true
      let scroll = UIScrollView()
      scroll.translatesAutoresizingMaskIntoConstraints = false
      board.addSubview(scroll)
      let grid = UIStackView()
      grid.axis = .vertical
      grid.translatesAutoresizingMaskIntoConstraints = false
      scroll.addSubview(grid)
      NSLayoutConstraint.activate([
        scroll.topAnchor.constraint(equalTo: board.topAnchor, constant: 6),
        scroll.bottomAnchor.constraint(equalTo: board.safeAreaLayoutGuide.bottomAnchor),
        scroll.leadingAnchor.constraint(equalTo: board.safeAreaLayoutGuide.leadingAnchor),
        scroll.trailingAnchor.constraint(equalTo: board.safeAreaLayoutGuide.trailingAnchor),
        grid.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
        grid.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
        grid.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
        grid.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
        grid.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
      ])
      let glyphs =
        "😀 😃 😄 😁 😆 😅 😂 🤣 😊 🙂 🙃 😉 😍 🥰 😘 😎 🤔 🧐 😮 😯 😱 😢 😭 😓 😬 🥹 😔 😤 😡 🤯 😴 🫡 👍 👎 👌 🙌 👏 🤝 🙏 💪 👋 🤗 🤞 🫶 ❤️ 💙 💚 💛 🎉 🎊 ✨ 🔥 💡 ✅ ❌ ⚠️ ❓ 💬 📱 💻 🌐 🔗 🐱 🚀 ⌫"
        .split(separator: " ").map(String.init)
      for i in stride(from: 0, to: glyphs.count, by: 7) {
        let row = UIStackView()
        row.distribution = .fillEqually
        grid.addArrangedSubview(row)
        row.heightAnchor.constraint(equalToConstant: 46).isActive = true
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
              if symbol == "⌫" { self?.deleteBackward() } else { self?.insertText(symbol) }
            }, for: .touchUpInside)
          row.addArrangedSubview(b)
        }
      }
      return board
    }()
    @objc func keyboardFrame(_ note: Notification) {
      guard let window, let info = note.userInfo,
        let frame = info[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect else { return }
      let duration = (info[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.25
      let overlap = window.bounds.intersection(window.convert(frame, from: window.screen.coordinateSpace))
      let docked = overlap.height > 140 && overlap.width >= window.bounds.width * 0.9
        && abs(overlap.maxY - window.bounds.maxY) < 1
      guard isFirstResponder else {
        if !docked { setDock(0, duration: duration) }
        return
      }
      let resized = measuredSize != window.bounds.size
      if resized {
        measuredSize = window.bounds.size
        keyboardHeight = 0
        swapHeight = 0
        returningToKeyboard = false
      }
      if inputView != nil && !resized { return }
      guard docked else {
        if !returningToKeyboard && !awaitingKeyboard { setDock(0, duration: duration) }
        return
      }
      // Ignore intermediate frames (e.g. a missing prediction bar) during a swap.
      if returningToKeyboard && note.name != UIResponder.keyboardDidChangeFrameNotification { return }
      returningToKeyboard = false
      // iOS may drop the candidate strip after an emoji insertion. Keep
      // the original dock until dismissal, then measure the next session anew.
      if swapHeight > 0 { swapHeight = max(swapHeight, overlap.height) }
      keyboardHeight = max(swapHeight, overlap.height)
      setDock(max(0, keyboardHeight - window.safeAreaInsets.bottom), duration: duration)
      if awaitingKeyboard {
        DispatchQueue.main.async { [weak self] in
          guard let self, self.awaitingKeyboard, self.isFirstResponder else { return }
          self.showPanel()
        }
      }
    }
    private func setDock(_ height: CGFloat, duration: Double) {
      guard abs(dockHeight - height) > 0.5 else { return }
      dockHeight = height
      insetChanged?(height, duration)
    }
    private func showPanel() {
      guard let window else { return }
      awaitingKeyboard = false
      returningToKeyboard = false
      let target = keyboardHeight > 0 ? keyboardHeight : min(300, window.bounds.height * 0.42)
      measuredSize = window.bounds.size
      swapHeight = keyboardHeight
      setDock(max(0, target - window.safeAreaInsets.bottom), duration: 0.25)
      panelHeight.constant = target
      panel.frame.size = CGSize(width: window.bounds.width, height: target)
      inputView = panel
      if isFirstResponder { UIView.performWithoutAnimation { reloadInputViews() } } else { becomeFirstResponder() }
    }
    func toggle(_ emoji: Bool) {
      awaitingKeyboard = false
      if measuredSize != window?.bounds.size { keyboardHeight = 0 }
      if emoji && keyboardHeight > 0 { showPanel(); return }
      awaitingKeyboard = emoji
      returningToKeyboard = inputView != nil && isFirstResponder
      inputView = nil
      if returningToKeyboard { UIView.performWithoutAnimation { reloadInputViews() } }
      else if !isFirstResponder { becomeFirstResponder() }
      if emoji {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { [weak self] in
          guard let self, self.awaitingKeyboard, self.isFirstResponder else { return }
          self.showPanel()
        }
      }
    }
    func textViewDidBeginEditing(_ textView: UITextView) {
      // Build the grid once, before the first toggle.
      DispatchQueue.main.async { [weak self] in _ = self?.panel }
    }
    func textViewDidEndEditing(_ textView: UITextView) {
      awaitingKeyboard = false
      returningToKeyboard = false
      inputView = nil
      swapHeight = 0
      setDock(0, duration: 0.25)
      changedMode?(false)
    }
    func textViewDidChange(_ textView: UITextView) {
      update?(text)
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
      if height != bounds.height { resize?(height) }
    }
  }
  private struct ChatEditor: UIViewRepresentable {
    @Binding var text: String
    @Binding var height: CGFloat
    @Binding var emoji: Bool
    @Binding var dockInset: CGFloat
    var reduceMotion: Bool
    var dismissal: Int
    var toggle: Int
    final class Coordinator {
      var toggle = 0
      var dismissal = 0
    }
    func makeCoordinator() -> Coordinator { Coordinator() }
    func makeUIView(context: Context) -> ChatInput {
      let v = ChatInput()
      v.font = .preferredFont(forTextStyle: .body)
      v.adjustsFontForContentSizeCategory = true
      v.backgroundColor = .clear
      v.accessibilityLabel = tr("输入消息")
      v.accessibilityIdentifier = "chat.editor"
      v.textContainerInset = UIEdgeInsets(top: 9, left: 5, bottom: 9, right: 5)
      v.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
      v.delegate = v
      NotificationCenter.default.addObserver(
        v, selector: #selector(ChatInput.keyboardFrame(_:)),
        name: UIResponder.keyboardWillChangeFrameNotification, object: nil)
      NotificationCenter.default.addObserver(
        v, selector: #selector(ChatInput.keyboardFrame(_:)),
        name: UIResponder.keyboardDidChangeFrameNotification, object: nil)
      context.coordinator.toggle = toggle
      context.coordinator.dismissal = dismissal
      return v
    }
    func updateUIView(_ v: ChatInput, context: Context) {
      v.isEditable = context.environment.isEnabled
      v.update = { text = $0 }
      v.resize = { h in DispatchQueue.main.async { if height != h { height = h } } }
      v.insetChanged = { inset, duration in
        guard dockInset != inset else { return }
        withAnimation(reduceMotion || duration <= 0 ? nil : .timingCurve(0.17, 0.84, 0.35, 1, duration: duration)) {
          dockInset = inset
        }
      }
      v.changedMode = { mode in DispatchQueue.main.async { if emoji != mode { emoji = mode } } }
      if v.text != text && v.markedTextRange == nil {
        v.text = text
        v.measure()
      }
      if context.coordinator.toggle != toggle {
        context.coordinator.toggle = toggle
        let mode = emoji, revision = toggle, coordinator = context.coordinator
        DispatchQueue.main.async { [weak v] in
          guard revision == coordinator.toggle, mode == emoji else { return }
          v?.toggle(mode)
        }
      }
      if context.coordinator.dismissal != dismissal {
        context.coordinator.dismissal = dismissal
        // Let SwiftUI finish updating before UIKit animates the keyboard safe area.
        DispatchQueue.main.async { [weak v] in
          guard let v, v.isFirstResponder else { return }
          v.resignFirstResponder()
        }
      }
    }
  }
#endif
