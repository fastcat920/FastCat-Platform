import Network
import SwiftUI

struct ToolReport: View {
  let page: ToolPage
  @EnvironmentObject private var model: Member
  @Environment(\.scenePhase) private var phase
  @State private var logSearch = ""
  @State private var tunnelLog = Value.none
  @State private var domain = "www.google.com"
  @State private var interfaceType = ""
  @State private var speed = Value.none
  @State private var monitor = NWPathMonitor()
  @State private var progress = Value.none
  @State private var recent = Value.none
  @State private var result = Value.none
  @State private var services: [String] = []
  @State private var selected: Set<String> = []
  @State private var custom = false
  @State private var pending = false
  @State private var failed = false
  @State private var completed: Date?
  @State private var onlyErrors = false
  @State private var operation: Task<Void, Never>?

  var body: some View {
    ToolForm {
      if page == .status || page == .lines {
        ToolSection {
          keyValue("VPN", model.connectionTitle)
          keyValue(
            tr("选择线路"),
            model.connected && !model.actualName.isEmpty ? model.actualName : model.chosen)
          if !model.selectionProblem.isEmpty {
            Text(model.selectionMessage).foregroundStyle(.secondary)
          }
        }
      }
      if page == .lines {
        ToolSection(note: tr("本机请求使用系统路由，可能经过 VPN。测速最多使用 4 MiB 流量。")) {
          TextField(tr("检测域名"), text: $domain)
            #if os(macOS)
              .textFieldStyle(.roundedBorder)
            #elseif os(iOS)
              .textInputAutocapitalization(.never).keyboardType(.URL)
            #endif
            .disableAutocorrection(true).disabled(pending)
          if !speed.fields.isEmpty { keyValue(tr("下载速度"), detail(speed)) }
          Button(tr("下载测速")) { request(measure: true) }.disabled(pending)
        }
      }
      if page == .media { mediaOptions }
      if pending {
        ToolSection {
          if progress["Total"].int > 0 {
            ProgressView(value: Double(progress["Done"].int), total: Double(progress["Total"].int))
            {
              Text((progress["Stage"].string == "download" ? "KiB" : tr("检测中")) + "  \(progress["Done"].int)/\(progress["Total"].int)")
            }
          } else {
            ProgressView(tr("检测中"))
          }
          let samples = progress["Items"].items
          ForEach(samples.indices, id: \.self) { i in
            let row = samples[i]
            keyValue(page == .media ? row["service"].string : tr(row["service"].string), detail(row))
          }
          if page != .log {
            Button(tr("停止"), role: .cancel) {
              operation?.cancel()
              pending = false
              clear()
            }
          }
        }
      } else {
        if failed { Text(tr("检测失败")).foregroundStyle(.secondary) }
        if page != .media || !services.isEmpty || failed {
          Button(page == .log ? tr("刷新") : completed == nil ? tr("开始检测") : tr("重新检测")) {
            request(initial: page == .media && services.isEmpty)
          }.disabled(page == .media && custom && selected.isEmpty)
        }
      }
      if page == .media { mediaHistory }
      if !result.fields.isEmpty {
        if page == .log {
          logs
        } else {
          checks
          if page == .status { serviceActions }
          if !result["report"].string.isEmpty {
            ToolSection {
              #if !os(tvOS)
                Button(tr("复制报告")) { copyText(result["report"].string) }
              #endif
              if model.supportEnabled {
                Button(tr("将报告填入客服对话")) {
                  model.diagnosticDraft = result["report"].string
                  model.message = nil
                  model.sheet = .support
                }
                Text(tr("报告可在输入框中编辑，点击发送后客服才能收到。")).font(.footnote).foregroundStyle(.secondary)
              }
            }
          }
        }
      }
    }
    #if os(iOS)
      .modifier(ToolLogSearch(enabled: page == .log, query: $logSearch))
    #endif
    .task(id: phase) {
      guard page == .log, phase == .active else { return }
      while !Task.isCancelled {
        try? await Task.sleep(nanoseconds: 2_000_000_000)
        guard !Task.isCancelled else { return }
        if pending || result["paused"].flag || !model.signedIn { continue }
        let generation = model.sessionGeneration
        guard let snapshot = try? await model.api.call("toolLog"), !Task.isCancelled,
          !pending, generation == model.sessionGeneration else { continue }
        result = snapshot
        #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
          if model.tunnelActive && model.connected {
            let vpnLog = await model.vpn.routeStatus("toolLog")
            guard !Task.isCancelled, !pending, generation == model.sessionGeneration else { continue }
            tunnelLog = vpnLog ?? .none
          }
        #endif
      }
    }
    .task(id: pending) {
      guard pending else {
        progress = .none
        return
      }
      while !Task.isCancelled {
        progress = model.api.runningTool.withLock { $0 }?.progress() ?? .none
        try? await Task.sleep(nanoseconds: 250_000_000)
      }
    }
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
      } else {
        request(initial: true)
      }
    }
    .onDisappear {
      operation?.cancel()
      monitor.cancel()
    }
    .onValueChange(model.actualID) { _, _ in
      if page == .media { request(initial: true) }
    }
    .onValueChange(model.chosen) { _, _ in
      if page == .media {
        request(initial: true)
      } else if page == .lines {
        operation?.cancel()
        pending = false
        clear()
        speed = .none
      }
    }
    .onValueChange(model.network["version"].string) { _, _ in
      if page == .lines {
        operation?.cancel()
        pending = false
        clear()
        speed = .none
      } else if page != .log {
        request(initial: true)
      }
    }
  }

  @ViewBuilder private var serviceActions: some View {
    if result["planBlocked"].flag && !model.remote["hide_store"].flag {
      Button(tr("查看套餐")) { model.sheet = .shop }
    } else if result["devicesBlocked"].flag {
      Button(tr("设备管理")) { model.sheet = .devices }
    } else if result["choose"].flag {
      Button(tr("选择线路")) { model.sheet = .lines }
    } else if result["repair"].flag {
      let reconnect = result["repairAction"].string == "connect"
      ToolSection(note: reconnect ? tr("刷新配置并重新连接 VPN，网络会短暂中断。") : tr("仅刷新配置并复检，保留当前连接。")) {
        Button(tr("一键修复并复检")) { repair(reconnect: reconnect) }.disabled(model.connecting)
      }
    }
  }

  @ViewBuilder private var mediaOptions: some View {
    if !services.isEmpty {
      ToolSection(note: tr("仅检测服务可达性，不代表可播放。")) {
        Picker(tr("检测模式"), selection: $custom) {
          Text(tr("完整")).tag(false)
          Text(tr("自定义")).tag(true)
        }.pickerStyle(.segmented)
          .onValueChange(custom) { _, _ in clear() }
        if custom {
          Button(selected.count == services.count ? tr("清空选择") : tr("全选")) {
            selected = selected.count == services.count ? [] : Set(services)
            clear()
          }
        }
      }.disabled(pending)
      if custom {
        mediaGroup(tr("流媒体"), services.prefix(10))
        mediaGroup(tr("AI 服务"), services.dropFirst(10).prefix(6))
        mediaGroup(tr("面板检测项"), services.dropFirst(16))
      }
    } else if !pending && !failed {
      Text(tr("面板暂未配置检测目标"))
    }
  }

  @ViewBuilder private var mediaHistory: some View {
    if !recent["recent"].items.isEmpty && completed == nil && !pending && !failed {
      ToolSection(title: tr("上次检测（10 分钟内）")) {
        ForEach(recent["recent"].items.indices, id: \.self) { i in
          let item = recent["recent"].items[i]
          keyValue(item["service"].string, detail(item))
        }
      }
    }
  }

  @ViewBuilder private func mediaGroup(_ title: String, _ names: ArraySlice<String>) -> some View {
    if !names.isEmpty {
      ToolSection(title: title) {
        ForEach(names, id: \.self) { name in
          Toggle(
            name,
            isOn: Binding(
              get: { selected.contains(name) },
              set: { on in
                if on { selected.insert(name) } else { selected.remove(name) }
                clear()
              }))
        }
      }.disabled(pending)
    }
  }

  #if !os(tvOS)
    private func copyText(_ text: String) {
      #if os(macOS)
        NSPasteboard.general.clearContents()
        model.message =
          NSPasteboard.general.setString(text, forType: .string) ? tr("已复制") : tr("复制失败")
      #else
        UIPasteboard.general.string = text
        model.message = tr("已复制")
      #endif
    }
  #endif

  private func repair(reconnect: Bool) {
    operation?.cancel()
    pending = true
    clear()
    operation = Task {
      do {
        let owner = model.sessionGeneration
        try await model.refresh()
        guard !Task.isCancelled, model.signedIn, owner == model.sessionGeneration else { return }
        if reconnect && model.selectionProblem.isEmpty {
          if model.connected { await model.applyToolChanges() } else { await model.toggle() }
        }
      } catch { model.handle(error) }
      if !Task.isCancelled { request() }
    }
  }

  private func clear() {
    result = .none
    completed = nil
    failed = false
  }

  private func request(
    initial: Bool = false, logOperation: String = "toolLog", measure: Bool = false
  ) {
    operation?.cancel()
    pending = true
    if !measure {
      clear()
    } else {
      speed = .none
      failed = false
    }
    operation = Task {
      defer { if !Task.isCancelled { pending = false } }
      do {
        let data: Value
        switch page {
        case .log:
          data = try await model.api.call(logOperation)
          #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
            let snapshot = await model.vpn.routeStatus(logOperation)
            try Task.checkCancellation()
            tunnelLog = snapshot ?? .none
          #endif
        case .status:
          await model.health()
          var input: Fields = ["connected": .bool(model.connected)]
          #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
            if model.tunnelActive && model.connected {
              let reply = await model.vpn.routeStatus()
              input["tunnelReply"] = .bool(reply != nil)
              input["actual"] = .string(reply?["line"].string ?? "")
              input["recovering"] = .bool(reply?["recovering"].flag ?? false)
            }
          #endif
          try Task.checkCancellation()
          data = try await model.api.runDiagnostic("toolStatus", input)
        case .media:
          if initial {
            let v = try await model.api.runDiagnostic("mediaList", ["actual": .string(model.connected ? model.actualID : "")])
            guard !Task.isCancelled else { return }
            recent = v
            services = v["services"].items.map(\.string)
            selected = Set(v["selected"].items.map(\.string)).intersection(services)
            custom = !selected.isEmpty
            if !custom { selected = Set(services) }
            return
          }
          data = try await model.api.runDiagnostic(
            "mediaCheck",
            [
              "remember": true, "actual": .string(model.connected ? model.actualID : ""),
              "services": .array(
                services.filter { !custom || selected.contains($0) }.map(Value.string)),
            ])
        default:
          data = try await model.api.runDiagnostic(
            "lineCheck",
            [
              "full": true, "connected": .bool(model.connected), "speed": .bool(measure),
              "domain": .string(domain), "interface": .string(interfaceType),
              "actual": .string(model.connected ? model.actualID : ""),
            ])
          if measure && !Task.isCancelled {
            speed = data["items"].items.first ?? .none
            return
          }
        }
        guard !Task.isCancelled else { return }
        recent = .none
        result = data
        if page != .log { completed = Date() }
      } catch {
        guard !Task.isCancelled else { return }
        failed = true
        if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
      }
    }
  }

  private func keyValue(_ name: String, _ value: String) -> some View {
    ToolValue(value: value) { Text(name) }
      .monospacedDigit()
      .accessibilityElement(children: .combine)
  }

  @ViewBuilder private var checks: some View {
    let items = result["items"].items
    if items.isEmpty {
      Text(page == .media ? tr("面板暂未配置检测目标") : tr("尚无可检测的线路"))
    } else {
      let summary = ["passed", "warning", "failed", "skipped"].enumerated().map { i, k in
        [tr("正常"), tr("需留意"), tr("失败"), tr("已跳过")][i] + " " + String(result[k].int)
      }.joined(separator: " · ")
      ToolSection(title: summary) {
        if let completed {
          keyValue(tr("检测时间"), completed.formatted(date: .omitted, time: .standard))
        }
        if page == .media {
          keyValue(
            tr("出口地区"), result["exitRegion"].string.isEmpty ? "—" : result["exitRegion"].string)
        }
        ForEach(items.indices, id: \.self) { i in
          let item = items[i]
          let section = item["section"].string
          if !section.isEmpty && (i == 0 || items[i-1]["section"].string != section) {
            Text(tr(section)).font(.headline)
          }
          keyValue(
            page == .media ? item["service"].string : tr(item["service"].string), detail(item))
        }
      }
    }
  }

  private func detail(_ row: Value) -> String {
    var status: String
    switch row["status"].string {
    case "ok": status = tr("正常")
    case "warning": status = tr("需留意")
    case "skipped": status = tr("已跳过")
    case "timeout": status = tr("超时")
    case "certificate": status = tr("证书错误")
    default: status = row["http"].int > 0 ? "HTTP " + String(row["http"].int) : tr("无法连接")
    }
    if !row["detail"].string.isEmpty { status = tr(row["detail"].string) }
    if !row["value"].string.isEmpty { status += " · " + row["value"].string }
    if !row["region"].string.isEmpty { status += " · " + row["region"].string }
    if row["ms"].int > 0 { status += " · " + String(row["ms"].int) + " ms" }
    return status
  }

  private func logLines(_ values: Value, prefix: String) -> [String] {
    values["events"].items.compactMap { e -> String? in
      if onlyErrors && e["ok"].flag { return nil }
      let code = e["code"].string
      let status = code.isEmpty ? tr("成功") : code
      let count = e["count"].int
      let line =
        e["at"].string + " · " + prefix + logTitle(e["action"].string) + " · " + status
        + (count > 1 ? " × \(count)" : "")
      return logSearch.isEmpty || line.localizedCaseInsensitiveContains(logSearch) ? line : nil
    }
  }

  @ViewBuilder private var logs: some View {
    let events = (logLines(result, prefix: "") + logLines(tunnelLog, prefix: "VPN · ")).sorted(
      by: >)
    let paused = result["paused"].flag
    let dropped = result["dropped"].int + tunnelLog["dropped"].int
    if dropped > 0 { Text(tr("已移除旧记录") + " · \(dropped)").font(.footnote) }
    #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
      if model.tunnelActive && model.connected && (tunnelLog.fields.isEmpty || tunnelLog["paused"].flag != paused) {
        Text(tr("隧道日志未同步，请重试")).foregroundStyle(.orange)
      }
    #endif
    ToolSection(note: tr("仅保留最近 100 条应用记录供下次启动查看，退出账号后清除。不记录访问地址。")) {
      #if !os(iOS)
        TextField(tr("搜索日志"), text: $logSearch).disableAutocorrection(true)
      #endif
      Toggle(tr("仅看失败"), isOn: $onlyErrors)
      Button(paused ? tr("恢复记录") : tr("暂停记录")) {
        request(logOperation: paused ? "toolLogResume" : "toolLogPause")
      }
    }
    if events.isEmpty {
      Text(tr("暂无记录"))
    } else {
      #if !os(tvOS)
        Button(tr("复制筛选结果")) { copyText(events.joined(separator: "\n")) }
      #endif
      ToolSection {
        ForEach(events.indices, id: \.self) { i in Text(events[i]).font(.callout.monospacedDigit())
        }
      }
    }
    if !result["events"].items.isEmpty || !tunnelLog["events"].items.isEmpty {
      Button(tr("清空日志"), role: .destructive) { request(logOperation: "toolLogClear") }
    }
  }

  private func logTitle(_ name: String) -> String {
    [
      "speed": tr("下载测速"), "syncTools": tr("同步设置"), "toolUndo": tr("恢复原设置"), "networkSync": tr("刷新配置"),
      "connect": tr("连接"), "disconnect": tr("断开"), "select": tr("选择线路"),
      "lineCheck": tr("网络连通性"), "mediaCheck": tr("流媒体检测"), "toolChange": tr("工具设置"),
      "network": tr("服务状态"), "toolStatus": tr("服务状态"), "health": tr("连接"), "remote": tr("检查更新"),
    ][name] ?? name
  }
}

#if os(iOS)
  private struct ToolLogSearch: ViewModifier {
    let enabled: Bool
    @Binding var query: String

    @ViewBuilder func body(content: Content) -> some View {
      if enabled {
        content.searchable(
          text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: tr("搜索日志"))
      } else {
        content
      }
    }
  }
#endif
