import Network
import SwiftUI

private enum CheckTone {
  case passed, warning, failed, skipped
  init(_ status: String) {
    switch status {
    case "ok": self = .passed
    case "warning", "restricted", "verification", "uncertain", "originalsOnly": self = .warning
    case "skipped": self = .skipped
    default: self = .failed
    }
  }
  func tint(_ scheme: ColorScheme) -> Color {
    switch self {
    case .passed: ServiceStyle.success(scheme)
    case .warning: ServiceStyle.warning(scheme)
    case .failed: ServiceStyle.error(scheme)
    case .skipped: .secondary
    }
  }
  var title: String {
    switch self {
    case .passed: serviceText("正常")
    case .warning: tr("需留意")
    case .failed: tr("失败")
    case .skipped: tr("已跳过")
    }
  }
  var symbol: String {
    switch self {
    case .passed: "checkmark.circle.fill"
    case .warning: "exclamationmark.triangle.fill"
    case .failed: "xmark.circle.fill"
    case .skipped: "minus.circle"
    }
  }
}

struct ToolReport: View {
  let page: ToolPage
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var scheme
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var domain = "www.google.com"
  @State private var monitor = NWPathMonitor()
  @State private var interfaceType = ""
  @State private var progress = Value.none
  @State private var result = Value.none
  @State private var checkedRoute: [String]?
  @State private var services = [String]()
  @State private var selected = Set<String>()
  @State private var custom = false
  @State private var editing = false
  @State private var stopped = false
  @State private var pending = false
  @State private var preparing = false
  @State private var failed = false
  @State private var repairing = false
  @State private var confirm = false
  @State private var operation: Task<Void, Never>?
  @State private var message = ""
  @State private var node = ""

  private var media: Bool { page == .media }
  private var status: Bool { page == .status }
  private var op: String { status ? "toolStatus" : media ? "mediaCheck" : "lineCheck" }
  private var heading: String { media ? serviceText("流媒体与 AI 服务") : page.title }
  private var icon: String {
    media ? "live_tv_outlined" : status ? "health_and_safety_outlined" : "network_check_outlined"
  }
  private var items: [Value] { pending ? progress["Items"].items : result["items"].items }
  private var blocked: Bool {
    repairing || preparing
      || (!pending && !status && (!model.connected || (!media && !validDomain)))
  }
  private var validDomain: Bool {
    domain.utf8.count <= 253 && domain.contains(".") && domain.contains(where: { $0.isLetter })
      && domain.split(separator: ".", omittingEmptySubsequences: false).allSatisfy {
        !$0.isEmpty && $0.utf8.count <= 63 && $0.first != "-" && $0.last != "-"
          && $0.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-") }
      }
  }
  private var phase: String {
    if pending { return serviceText("正在检测") }
    if stopped { return serviceText("检测已停止") }
    if failed { return tr("检测失败") }
    if preparing && media { return tr("正在加载…") }
    return items.isEmpty ? serviceText("尚未检测") : tr("最近一次结果")
  }
  private var note: String {
    if status { return tr("仅检测当前使用的业务接口和网关接口。") }
    if media { return tr("通过当前节点检测服务可访问性；可访问不代表会员内容已解锁。") }
    return tr("本机项目使用系统路由，可能受 VPN 影响；节点项目经当前代理检测。")
  }
  private var routeKey: [String] {
    [
      model.connected ? model.actualID : "", model.connected ? "1" : "0", model.selected,
      model.group, model.network["version"].string,
    ]
  }

  var body: some View {
    ServicePage {
      overview
      checks
    }
    #if !os(tvOS)
      .toolbar {
        ToolbarItem(placement: .primaryAction) {
          Button {
            model.feedback.copy(result["report"].string)
          } label: {
            Label(tr("复制报告"), systemImage: "doc.on.doc")
              #if os(iOS)
                .labelStyle(.iconOnly)
              #else
                .labelStyle(.titleAndIcon)
              #endif
          }
          .disabled(pending || repairing || result["report"].string.isEmpty)
        }
      }
    #endif
    .onAppear {
      if page == .lines {
        monitor = NWPathMonitor()
        monitor.pathUpdateHandler = { path in
          let kind =
            path.usesInterfaceType(.wifi)
            ? "Wi-Fi"
            : path.usesInterfaceType(.cellular)
              ? "Mobile" : path.usesInterfaceType(.wiredEthernet) ? "Ethernet" : ""
          Task { @MainActor in interfaceType = kind }
        }
        monitor.start(queue: DispatchQueue.global(qos: .utility))
      }
      // Returning from a full-screen TV chooser must not cancel its save.
      if !preparing || operation?.isCancelled != false { prepare() }
    }
    .onDisappear {
      operation?.cancel()
      monitor.cancel()
    }
    .onValueChange(domain) { _, _ in if page == .lines { clear() } }
    .onValueChange(routeKey) { _, _ in
      // health() may itself update the link. SwiftUI can deliver that
      // notification just after a fast check completed for the new route.
      guard !repairing, checkedRoute != routeKey else { return }
      if !(pending && status && checkedRoute == nil) { prepare() }
    }
    .task(id: pending) {
      guard pending else { return }
      while !Task.isCancelled && pending {
        if let snapshot = model.api.runningTool.withLock({ $0 })?.progress(),
          !snapshot.fields.isEmpty
        {
          progress = snapshot
        }
        try? await Task.sleep(nanoseconds: 200_000_000)
      }
    }
    #if os(tvOS)
      .fullScreenCover(isPresented: $editing) { chooser }
    #else
      .sheet(isPresented: $editing) { chooser }
    #endif
    .alert(tr("一键修复"), isPresented: $confirm) {
      Button(tr("取消"), role: .cancel) {}
      Button(tr("继续")) { repair(true) }
    } message: {
      Text(tr("修复将重新建立 VPN 连接，网络可能短暂中断。"))
    }
  }

  private var chooser: some View {
    MediaChooser(services: services, draft: selected) { services in
      choose(custom: true, draft: services)
    }
  }

  private var overview: some View {
    VStack(alignment: .leading, spacing: ServiceStyle.size(12)) {
      HStack(spacing: ServiceStyle.size(8)) {
        ServiceIcon(icon, size: 28).foregroundStyle(ServiceStyle.accent(scheme))
        VStack(alignment: .leading, spacing: 4) {
          Text(heading).serviceFont(16)
          Text(phase).serviceFont(12).foregroundStyle(.secondary)
        }
      }
      if media { streamSelector }
      if !model.connected && !status {
        Label(tr("请先连接 VPN，再开始检测。"), systemImage: "network.slash").serviceFont(14).foregroundStyle(
          .secondary)
      }
      if page == .lines {
        TextField(tr("检测域名"), text: $domain)
          .accessibilityLabel(tr("检测域名"))
          #if os(iOS)
            .textInputAutocapitalization(.never).disableAutocorrection(true).keyboardType(.URL)
          #endif
          #if !os(tvOS)
            .textFieldStyle(.plain).padding(.horizontal, 10).padding(.vertical, 6)
            .overlay(
              RoundedRectangle(cornerRadius: 14).stroke(Color.secondary.opacity(0.35))
                .allowsHitTesting(false))
          #endif
          .disabled(pending)
        if !validDomain { Text(tr("请输入有效域名，不包含协议或路径。")).serviceFont(12).foregroundStyle(.red) }
      }
      if !node.isEmpty { Text(tr("当前节点：{0}", node)).serviceFont(14) }
      Text(note).serviceFont(12).foregroundStyle(.secondary).fixedSize(
        horizontal: false, vertical: true)
      if !items.isEmpty || pending { summary }
      Button(
        pending ? tr("停止检测") : items.isEmpty && !stopped ? serviceText("开始检测") : serviceText("重新检测")
      ) {
        if pending { stop() } else if media && services.isEmpty { prepare() } else { run() }
      }.clientPrimaryAction().disabled(blocked)
      if status { repairActions }
      if page == .lines {
        Text(tr("诊断会通过当前节点进行下载测速，最多持续 10 秒，可能消耗最多 100 MB 流量。")).serviceFont(12).foregroundStyle(
          .secondary)
      }
      if result["checkedAt"].int > 0 {
        Text(tr("检测时间：{0}", result["checkedAt"].serviceDate)).serviceFont(12).foregroundStyle(
          .secondary)
      }
    }.frame(maxWidth: .infinity, alignment: .leading).serviceCard()
  }
  private var summary: some View {
    let rows = items
    let total = max(rows.count, pending || stopped ? progress["Total"].int : 0)
    return VStack(spacing: ServiceStyle.size(12)) {
      ProgressView(value: Double(rows.count), total: Double(max(1, total))).accessibilityLabel(
        serviceText("检测进度")
      )
      .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: rows.count)
      Text(verbatim: "\(rows.count) / \(total)").serviceFont(12).monospacedDigit().frame(
        maxWidth: .infinity, alignment: .leading)
      HStack(spacing: ServiceStyle.size(12)) {
        ForEach([CheckTone.passed, .warning, .failed], id: \.self) { tone in
          VStack(spacing: 4) {
            Text(verbatim: String(rows.filter { CheckTone($0["status"].string) == tone }.count))
              .serviceFont(18, .medium).foregroundStyle(tone.tint(scheme))
            Text(tone.title).serviceFont(12).fixedSize(horizontal: false, vertical: true)
          }.frame(maxWidth: .infinity).padding(ServiceStyle.size(8)).background(
            tone.tint(scheme).opacity(0.08), in: RoundedRectangle(cornerRadius: 10))
        }
      }
    }.serviceFocus()
  }
  @ViewBuilder private var repairActions: some View {
    if !pending && (result["repair"].flag || repairing) {
      Button(repairing ? tr("正在修复…") : tr("一键修复")) {
        if result["repairAction"].string == "connect" { confirm = true } else { repair(false) }
      }.clientPrimaryAction(loading: repairing).disabled(repairing || model.connecting)
    }
    if !message.isEmpty { Text(message).serviceFont(12).foregroundStyle(.secondary) }
    if result["planBlocked"].flag && !model.remote["hide_store"].flag {
      Button(tr("查看套餐")) { model.sheet = .shop }.fcAction(.secondary)
    }
    if result["devicesBlocked"].flag {
      Button(tr("设备管理")) { model.sheet = .devices }.fcAction(.secondary)
    }
    if result["choose"].flag { Button(tr("选择线路")) { model.sheet = .lines }.fcAction(.secondary) }
  }
  private var streamSelector: some View {
    HStack(spacing: 4) {
      ForEach([false, true], id: \.self) { choice in
        let active = custom == choice
        Button {
          if choice {
            editing = true
          } else if custom {
            choose(custom: false)
          }
        } label: {
          Text(choice ? tr("自定义") : tr("完整")).serviceFont(14, .medium)
            .foregroundStyle(active ? Color.primary : Color.secondary)
            .frame(maxWidth: .infinity, minHeight: ServiceStyle.size(36))
            .background(active ? ServiceStyle.page(scheme) : .clear, in: Capsule())
            .contentShape(Rectangle())
        }.serviceLink().accessibilityAddTraits(active ? .isSelected : [])
      }
    }.padding(4).background(Color.secondary.opacity(0.12), in: Capsule())
      .disabled(pending || preparing || services.isEmpty)
  }
  private var checks: some View {
    let rows = items
    let groups = rows.indices.filter { $0 == 0 || rows[$0]["section"] != rows[$0 - 1]["section"] }
    return ForEach(groups.indices, id: \.self) { index in
      let start = groups[index]
      let end = index + 1 < groups.count ? groups[index + 1] : rows.count
      let section = rows[start]["section"].string
      ServiceGroup(title: section.isEmpty ? tr("检测结果") : tr(section)) {
        VStack(spacing: 0) {
          ForEach(start..<end, id: \.self) { row in
            if row > start { Divider() }
            CheckResultRow(item: rows[row], media: media)
          }
        }.serviceCard()
      }
    }
  }
  private func clear() {
    result = .none
    checkedRoute = nil
    progress = .none
    stopped = false
    failed = false
    node = ""
    message = ""
  }
  private func stop() {
    operation?.cancel()
    result = .object(["items": progress["Items"]])
    stopped = true
    pending = false
  }
  private var arguments: Fields {
    var fields: Fields = [
      "connected": .bool(model.connected), "actual": .string(model.connected ? model.actualID : ""),
    ]
    if page == .lines { fields["domain"] = .string(domain) }
    return fields
  }
  private func updateMedia(_ response: Value) {
    services = response["services"].items.map(\.string)
    selected = Set(response["selected"].items.map(\.string)).intersection(services)
    custom = response["custom"].flag && !selected.isEmpty
    if selected.isEmpty { selected = Set(services) }
  }
  private func prepare() {
    operation?.cancel()
    clear()
    editing = false
    pending = false
    preparing = true
    let generation = model.sessionGeneration
    let inputs = arguments
    operation = Task {
      defer { if !Task.isCancelled { preparing = false } }
      do {
        var input = inputs
        input["page"] = .string(op)
        let value: Value
        if media {
          value = try await model.api.runDiagnostic("mediaList", input)
        } else {
          value = try await model.api.call("diagnosticHistory", input)
        }
        guard !Task.isCancelled, generation == model.sessionGeneration, inputs == arguments else {
          return
        }
        if media {
          updateMedia(value)
          result = value["snapshot"]
        } else {
          result = value
        }
        if !items.isEmpty && model.connected { node = model.connectedRouteName }
      } catch { handle(error, generation) }
    }
  }
  private func choose(custom choice: Bool, draft: Set<String> = []) {
    let targets = services.filter { draft.contains($0) }
    guard !pending, !preparing, !choice || !targets.isEmpty else { return }
    editing = false
    let generation = model.sessionGeneration
    preparing = true
    operation = Task {
      defer { if !Task.isCancelled { preparing = false } }
      do {
        let response = try await model.api.call(
          "mediaChoice", ["custom": .bool(choice), "services": .array(targets.map(Value.string))])
        guard !Task.isCancelled, generation == model.sessionGeneration else { return }
        updateMedia(response)
        clear()
      } catch { handle(error, generation) }
    }
  }
  private func repair(_ reconnect: Bool) {
    let generation = model.sessionGeneration
    operation?.cancel()
    repairing = true
    operation = Task {
      defer { if !Task.isCancelled { repairing = false } }
      do {
        try await model.refresh()
        guard !Task.isCancelled, generation == model.sessionGeneration, model.signedIn else {
          return
        }
        if reconnect && model.selectionProblem.isEmpty {
          if model.connected { await model.applyToolChanges() } else { await model.toggle() }
        }
        guard !Task.isCancelled, generation == model.sessionGeneration, model.signedIn else {
          return
        }
        repairing = false
        run()
      } catch { handle(error, generation) }
    }
  }
  private func handle(_ error: Error, _ generation: Int) {
    guard !Task.isCancelled, generation == model.sessionGeneration else { return }
    failed = true
    if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
  }
  private func run() {
    guard !pending, !blocked else { return }
    clear()
    pending = true
    if model.connected { node = model.connectedRouteName }
    let generation = model.sessionGeneration
    operation = Task {
      defer { if !Task.isCancelled { pending = false } }
      do {
        if status { await model.health() }
        guard !Task.isCancelled, generation == model.sessionGeneration else { return }
        let checked = routeKey
        checkedRoute = checked
        node = model.connected ? model.connectedRouteName : ""
        var input = arguments
        if status {
          #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
            if model.tunnelActive && model.connected {
              let reply = await model.vpn.routeStatus()
              input["tunnelReply"] = .bool(reply != nil)
              input["actual"] = .string(reply?["line"].string ?? "")
              input["recovering"] = .bool(reply?["recovering"].flag ?? false)
            }
          #endif
        } else if media {
          input["services"] = .array(
            services.filter { !custom || selected.contains($0) }.map(Value.string))
        } else {
          input["full"] = true
          input["interface"] = .string(interfaceType)
          input["includeDownload"] = true
        }
        try Task.checkCancellation()
        let data = try await model.api.runDiagnostic(op, input)
        guard !Task.isCancelled, generation == model.sessionGeneration, checked == routeKey else {
          return
        }
        result = data
      } catch { handle(error, generation) }
    }
  }
}

private struct CheckResultRow: View {
  @Environment(\.colorScheme) private var scheme
  let item: Value
  let media: Bool
  private var tone: CheckTone { CheckTone(item["status"].string) }
  private var streamIcon: String {
    switch item["service"].string {
    case "YouTube Premium": "play.rectangle.fill"
    case "Apple TV+": "appletv"
    case "TikTok": "music.note"
    case "DAZN": "sportscourt"
    case "Crunchyroll": "play.circle"
    case "BBC iPlayer", "Prime Video": "tv"
    default: item["section"].string == "AI 服务" ? "sparkles" : "film"
    }
  }
  private var statusLabel: String {
    if item["stage"].string == "download" && tone == .passed { return item["value"].string }
    switch item["status"].string {
    case "timeout": return serviceText("超时")
    case "certificate": return tr("证书错误")
    default: return tone.title
    }
  }
  private var detail: String {
    let note = tr(item["detail"].string)
    var parts = [item["region"].string, note == statusLabel ? "" : note]
    if item["stage"].string != "download" {
      parts.append(item["value"].string)
      if item["ms"].int > 0 { parts.append("\(item["ms"].int) ms") }
    }
    if note.isEmpty && item["http"].int > 0 && tone != .passed {
      parts.append("HTTP \(item["http"].int)")
    }
    return parts.filter { !$0.isEmpty }.joined(separator: " · ")
  }
  var body: some View {
    HStack(alignment: .top, spacing: ServiceStyle.size(12)) {
      if media {
        Image(systemName: streamIcon).foregroundStyle(Color.accentColor).frame(
          width: ServiceStyle.size(22)
        ).accessibilityHidden(true)
      }
      VStack(alignment: .leading, spacing: ServiceStyle.size(6)) {
        Text(verbatim: media ? item["service"].string : tr(item["service"].string)).serviceFont(16)
        if !detail.isEmpty {
          Text(verbatim: detail).serviceFont(12).foregroundStyle(.secondary).fixedSize(
            horizontal: false, vertical: true
          )
          #if !os(tvOS)
            .textSelection(.enabled)
          #endif
        }
      }.frame(maxWidth: .infinity, alignment: .leading)
      HStack(spacing: 4) {
        Image(systemName: tone.symbol).accessibilityHidden(true)
        Text(statusLabel).multilineTextAlignment(.trailing)
      }.serviceFont(12).foregroundStyle(tone.tint(scheme))
        .frame(
          maxWidth: ServiceStyle.size(item["region"].string.isEmpty ? 132 : 120),
          alignment: .trailing)
    }.padding(.vertical, ServiceStyle.size(9)).accessibilityElement(children: .combine)
      .serviceFocus()
  }
}

private struct MediaChooser: View {
  let services: [String]
  @State var draft: Set<String>
  let save: (Set<String>) -> Void
  @Environment(\.dismiss) private var dismiss
  @Environment(\.colorScheme) private var scheme
  var body: some View {
    NavigationView {
      List {
        Toggle(
          tr("全选"),
          isOn: Binding(get: { draft == Set(services) }, set: { draft = $0 ? Set(services) : [] })
        )
        #if os(tvOS)
          .toggleStyle(TVServiceToggle())
        #endif
        chooserRows(tr("流媒体"), services.prefix(10))
        chooserRows(tr("AI 服务"), services.dropFirst(10).prefix(6))
        chooserRows(tr("面板检测项"), services.dropFirst(16))
      }
      .navigationTitle(tr("选择检测项目"))
      #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
      #endif
      .toolbar {
        ToolbarItem(placement: .cancellationAction) { Button(tr("取消")) { dismiss() } }
        ToolbarItem(placement: .confirmationAction) {
          Button(serviceText("确定")) { save(draft) }.disabled(draft.isEmpty)
        }
      }
    }
    #if os(iOS)
      .navigationViewStyle(.stack)
    #elseif os(macOS)
      .frame(minWidth: 360, minHeight: 440)
    #elseif os(tvOS)
      .background(ServiceStyle.page(scheme).ignoresSafeArea())
    #endif
  }
  @ViewBuilder private func chooserRows(_ title: String, _ rows: ArraySlice<String>) -> some View {
    if !rows.isEmpty {
      Section(title) {
        ForEach(rows, id: \.self) { name in
          Button {
            if !draft.insert(name).inserted { draft.remove(name) }
          } label: {
            HStack {
              Text(verbatim: name).serviceFont(16).foregroundStyle(.primary)
              Spacer()
              Image(systemName: draft.contains(name) ? "checkmark.circle.fill" : "circle")
            }.contentShape(Rectangle())
          }.accessibilityAddTraits(draft.contains(name) ? .isSelected : [])
            .accessibilityValue(draft.contains(name) ? tr("已选择") : tr("未选择"))
        }
      }
    }
  }
}
