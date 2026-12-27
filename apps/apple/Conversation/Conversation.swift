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
struct Conversation: View {
  let api: API
  var seatID: String = ""
  var seatCapabilities: Set<String> = []
  #if FCP_DESK
    var deskDrafts: DeskDrafts? = nil
    var detailPresented = false
    @State private var report = Value.none
    @State private var diagnosisGeneration = 0
    @State private var tool: DeskTool?
    @State private var note = ""
  #else
    @State private var handoff = CustomerHandoff()
    @State private var ratingRound: Int?
  #endif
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
  @State private var permit = ""
  @State private var approvingOwner = ""
  @State private var confirmation = ""
  @State private var refreshed = false
  @State private var atTail = true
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
        #if FCP_DESK
          deskTools
        #else
          memberTools
        #endif
        if refreshed {
          Label(tr("线路已刷新"), systemImage: "checkmark.circle").foregroundStyle(.secondary).font(
            .footnote)
        }
        timeline
        composer
      }
    }
    .padding(.horizontal, 18).padding(.vertical, 10)
    .task(id: PollState(phase: phase, covered: obscured)) {
      guard phase == .active else { return }
      while !Task.isCancelled {
        await read()
        await api.waitForChat(fallback: 3)
      }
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
    .alert(
      permit == "refresh" ? tr("授权刷新线路？") : tr("授权查看诊断？"),
      isPresented: Binding(get: { !permit.isEmpty }, set: { if !$0 { permit = "" } }),
      presenting: permit
    ) { scope in
      Button(tr("允许 5 分钟")) { Task { await consent(scope, allow: true) } }
      Button(tr("取消"), role: .cancel) {}
    } message: { scope in
      Text(
        scope == "refresh"
          ? tr("允许当前坐席在 5 分钟内让本机刷新一次线路列表，不会切换当前连接。可随时撤销。")
          : tr("允许当前坐席查看套餐、用量、设备数、线路数及最近订单状态。有效期 5 分钟，随时可撤销。"))
    }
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

  #if !FCP_DESK
    private var memberStatus: String {
      if chat["closed"].flag { return tr("会话已结束，可以发消息重新咨询") }
      if chat["assigned"].flag {
        let owner = chat["owner"].string
        return owner.isEmpty ? tr("人工客服接待中") : tr("人工客服 · {0}", owner)
      }
      if handoff.phase == .refreshing { return tr("正在同步接待状态…") }
      if chat["state"].string == "ai" { return tr("AI 助手接待中") }
      return chat["state"].string == "waiting" || chat["latest"].int > 0
        ? tr("已排队，等待人工客服接待") : tr("请描述遇到的问题")
    }
    @ViewBuilder private var memberTools: some View {
      if pending.text.isEmpty && !busy && ["ai", "new"].contains(chat["state"].string) {
        ScrollView(.horizontal, showsIndicators: false) {
          HStack {
            ForEach([tr("当前套餐"), tr("剩余流量"), tr("订单记录")], id: \.self) { query in
              Button(query) { field.wrappedValue = query }
            }
          }
        }
      }
      HStack {
        Label(memberStatus, systemImage: chat["state"].string == "ai" ? "sparkles" : "headphones")
          .foregroundStyle(.secondary)
        Spacer()
        if CustomerHandoff.available(in: chat) {
          Button(handoff.phase == .failed ? tr("重试转人工") : tr("转人工")) {
            Task { await requestHuman() }
          }.disabled(busy || handoff.phase == .refreshing || handoff.phase == .submitting)
        }
      }
      if chat["closed"].flag, chat["rating"].int > 0 {
        Text(tr("本次评价 · {0}/5", String(chat["rating"].int))).font(.footnote)
      } else if chat["closed"].flag && chat["can_rate"].flag {
        Button(tr("评价本次服务")) { ratingRound = chat["round"].int }
          .disabled(busy)
          .confirmationDialog(
            tr("请选择评分，提交后不可修改"),
            isPresented: Binding(get: { ratingRound != nil }, set: { if !$0 { ratingRound = nil } }),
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
      if chat["assigned"].flag {
        HStack {
          Button(canInspect ? tr("撤销诊断授权") : tr("授权诊断")) {
            request("diagnose", granted: canInspect)
          }
          Button(canRefresh ? tr("撤销刷新授权") : tr("授权刷新线路")) {
            request("refresh", granted: canRefresh)
          }
        }.disabled(busy)
      }
    }
    private func rate(_ score: Int, round: Int) async {
      guard !busy, chat["can_rate"].flag, chat["round"].int == round else { return }
      busy = true
      defer { busy = false }
      do {
        _ = try await api.call("supportRating", [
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
      HStack(spacing: 16) {
        Button(tr("快捷回复")) { tool = .replies }
        Button(tr("知识库")) { tool = .knowledge }
        if seatCapabilities.contains("ai") {
          Button(tr("AI 草稿")) { tool = .assistant }
        }
        Spacer(minLength: 0)
        Menu {
          if seatCapabilities.contains("ai") {
            Button(tr("会话摘要")) { tool = .summary }
            Button(tr("交回 AI")) { confirmation = "deskHandback" }
          }
          if chat["member"].flag && seatCapabilities.contains("diagnose") {
            if canInspect {
              Button(tr("VPN 排查")) { Task { await operate("diagnose") } }
            } else {
              Button(tr("填入诊断授权请求")) {
                if !insert(tr("为排查问题，请在会话中授权客服诊断。授权 5 分钟，可随时撤销。"), source: .none) {
                  operationError = tr("草稿过长，请先精简内容")
                }
              }
            }
            Button(chat["refresh_id"].string.isEmpty ? tr("刷新线路") : tr("等待确认")) {
              Task { await operate("refresh") }
            }.disabled(!canRefresh || !chat["refresh_id"].string.isEmpty)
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
      deskDrafts?.forget(thread: seatID)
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

  var timeline: some View {
    ScrollViewReader { proxy in
      ScrollView {
        LazyVStack(spacing: 16) {
          if history { Button(tr("查看更早消息")) { Task { await older() } }.disabled(busy) }
          if feed.isEmpty {
            Text(tr("请勿发送账号密码和验证码")).foregroundStyle(.secondary)
          }
          ForEach(feed, id: \.sequence) { item in
            Bubble(
              api: api, item: item, own: owns(item),
              read: chat["peer_seen"].int >= item.sequence, failed: failed)
              .contextMenu {
                if !item["text"].string.isEmpty {
                  Button("引用") {
                    let quote = item["text"].string.prefix(120).split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
                    field.wrappedValue = "> " + quote + "\n" + pending.text
                  }.disabled(busy)
                }
              }
          }
          Color.clear.frame(height: 2).id("tail")
            .onAppear { atTail = true }.onDisappear { atTail = false }
        }.padding(8)
      }
      .onValueChange(feed.last?.sequence) { previous, _ in
        if previous == nil || atTail || feed.last.map(owns) == true {
          proxy.scrollTo("tail", anchor: .bottom)
        }
      }
      if !atTail { Button(tr("查看最新消息")) { proxy.scrollTo("tail", anchor: .bottom) } }
    }
  }
  @ViewBuilder var composer: some View {
    if pending.text.utf8.count > 6000 {
      Text(tr("草稿过长，请先精简内容")).foregroundStyle(.red).font(.footnote)
    }
    if pending.failed {
      HStack {
        Label(tr("发送失败，已保留草稿"), systemImage: "exclamationmark.circle").font(.footnote)
          .foregroundStyle(.red)
        Spacer()
        Button(tr("重试发送")) { Task { await send() } }.disabled(busy || (desk && retry))
      }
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
    HStack(spacing: 12) {
      #if os(iOS)
        #if FCP_DESK
        Button { selectingLog = true } label: { Image(systemName: "paperclip") }
          .accessibilityLabel("添加文本日志")
          .fileImporter(isPresented: $selectingLog, allowedContentTypes: [.plainText]) { result in
            do {
              let url = try result.get()
              let access = url.startAccessingSecurityScopedResource()
              defer { if access { url.stopAccessingSecurityScopedResource() } }
              let file = try FileHandle(forReadingFrom: url)
              defer { try? file.close() }
              guard let data = try file.read(upToCount: 524289), !data.isEmpty, data.count <= 524288,
                    String(data: data, encoding: .utf8) != nil else { throw Failure("invalid_input") }
              pending.attach(data)
              pending.textFile = true
              persist()
            } catch { failed(error) }
          }
        #endif
        AttachmentPicker(
          accepted: { jpeg in
            attach(jpeg)
          }, failed: failed)
        messageField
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
      #else
        TextField(tr("输入消息"), text: field)
      #endif
      Button(tr("发送")) { Task { await send() } }.buttonStyle(.borderedProminent).disabled(
        pending.empty || pending.text.utf8.count > 6000 || (desk && retry))
    }.disabled(busy)
  }

  #if !os(tvOS)
    @ViewBuilder private var messageField: some View {
      if #available(iOS 16, macOS 13, *) {
        TextField(tr("输入消息…"), text: field, axis: .vertical).lineLimit(1...4)
          .textFieldStyle(.roundedBorder)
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

  func request(_ scope: String, granted: Bool) {
    if granted {
      Task { await consent(scope, allow: false) }
    } else {
      approvingOwner = chat["owner_id"].string
      permit = scope
    }
  }
  func consent(_ scope: String, allow: Bool) async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    do {
      _ = try await api.call(
        "supportConsent",
        [
          "thread": chat["id"], "scope": .string(scope), "owner": .string(approvingOwner),
          "seconds": .number(allow ? 300 : 0),
        ])
      if scope == "refresh" { refreshed = false }
      await read()
    } catch { failed(error) }
  }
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
            seatCapabilities.contains("diagnose"), !retry else { return }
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
    guard !busy, !pending.empty, pending.text.utf8.count <= 6000,
      !desk || (!retry && chat["mine"].flag)
    else { return }
    busy = true
    defer { busy = false }
    let post = pending
    let destination = chat
    do {
      _ = try await api.call("supportSend", post.payload(for: destination, desk: desk))
      #if FCP_DESK
        deskDrafts?.sent(post.serial, in: destination, failed: false)
      #endif
      if pending.serial == post.serial { pending = ChatDraft() }
      await read()
    } catch {
      #if FCP_DESK
        deskDrafts?.sent(post.serial, in: destination, failed: true)
      #endif
      if pending.serial == post.serial { pending.failed = true }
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
    busy = true
    defer { busy = false }
    do {
      let page = try await api.call(
        "supportMessages", ["thread": chat["id"], "before": .number(first.sequence)])
      guard !desk || page["thread"]["round"].int == chat["round"].int else { return }
      feed.insert(contentsOf: page["messages"].items, at: 0)
      history = page["more"].flag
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
      retry = false
      #if FCP_DESK
        if tool == .diagnosis && (!canInspect || !chat["mine"].flag
          || report["authorized_until"].int != chat["diagnose_until"].int) {
          clearDiagnosis()
        }
      #endif
      if feed.isEmpty { history = page["more"].flag }
      var catchUp = !feed.isEmpty
      while true {
        let cursor = feed.last?.sequence ?? 0
        let incoming = page["messages"].items.filter { $0.sequence > cursor }
        feed += incoming
        catchUp = catchUp && page["more"].flag && !incoming.isEmpty
        if !catchUp { break }
        page = try await api.call("supportMessages", [
          "thread": .string(id), "after": .number(feed.last?.sequence ?? 0)])
        guard !Task.isCancelled, phase == .active, page["thread"]["round"].int == chat["round"].int else { return }
      }
      #if !FCP_DESK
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
extension Value {
  fileprivate var sequence: Int { self["seq"].int }
}
private struct Bubble: View {
  let api: API
  let item: Value
  let own: Bool
  let read: Bool
  let failed: (Error) -> Void
  @State private var logText: String?
  @State private var photo: ChatPhoto?
  @State private var fetching = false
  var body: some View {
    VStack(alignment: own ? .trailing : .leading, spacing: 6) {
      HStack {
        if own {
          Text(tr("我"))
        } else if item["source"].string == "ai" {
          Label(tr("AI 助手"), systemImage: "sparkles")
        } else if item["source"].string == "system" {
          Label(tr("系统提示"), systemImage: "info.circle")
        } else if item["staff"].flag {
          #if FCP_DESK
            Text(tr("客服 · {0}", item.name))
          #else
            Text(tr("人工客服 · {0}", item.name))
          #endif
        } else {
          Text(item.name)
        }
        Text(Date(timeIntervalSince1970: Double(item["at"].int)), style: .time)
        if own && read { Image(systemName: "checkmark.circle").accessibilityLabel(tr("已读")) }
      }.font(.caption).foregroundStyle(.secondary)
      if !item["text"].string.isEmpty {
        Text(item["text"].string).padding(14)
          .foregroundStyle(own ? Color.white : Color.primary)
          .background(
            own ? Color.indigo : Color.secondary.opacity(0.11),
            in: RoundedRectangle(cornerRadius: 16)
          )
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
    }.frame(maxWidth: .infinity, alignment: own ? .trailing : .leading)
  }
  func load() async {
    guard !fetching else { return }
    fetching = true
    defer { fetching = false }
    do {
      let media = try await api.call("supportImage", ["id": item["file"]])
      if media["type"].string == "text/plain", let data = Data(base64Encoded: media["image"].string) {
        logText = String(decoding: data, as: UTF8.self)
        return
      }
      guard let bytes = Data(base64Encoded: media["image"].string),
        let image = ChatPhoto(data: bytes)
      else { throw Failure("image_size") }
      photo = image
    } catch { failed(error) }
  }
}
