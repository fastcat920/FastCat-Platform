import SwiftUI

struct ToolLog: View {
  @EnvironmentObject private var model: Member
  @Environment(\.scenePhase) private var phase
  @State private var logSearch = ""
  @State private var tunnelLog = Value.none
  @State private var result = Value.none
  @State private var pending = false
  @State private var failed = false
  @State private var onlyErrors = false
  @State private var operation: Task<Void, Never>?

  var body: some View {
    ToolForm {
      if pending {
        ProgressView(tr("检测中"))
      } else {
        if failed { Text(tr("检测失败")).foregroundStyle(.secondary) }
        Button(tr("刷新")) { request() }.fcAction(.primary)
      }
      if !result.fields.isEmpty { logs }
    }
    #if os(iOS)
      .modifier(ToolLogSearch(enabled: true, query: $logSearch))
    #endif
    .onAppear { request() }
    .onDisappear { operation?.cancel() }
    .task(id: phase) {
      guard phase == .active else { return }
      while !Task.isCancelled {
        try? await Task.sleep(nanoseconds: 2_000_000_000)
        guard !Task.isCancelled else { return }
        if pending || result["paused"].flag || !model.signedIn { continue }
        let generation = model.sessionGeneration
        guard let snapshot = try? await model.api.call("toolLog"), !Task.isCancelled,
          !pending, generation == model.sessionGeneration
        else { continue }
        result = snapshot
        #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
          if model.tunnelActive && model.connected {
            let vpnLog = await model.vpn.routeStatus("toolLog")
            guard !Task.isCancelled, !pending, generation == model.sessionGeneration else {
              continue
            }
            tunnelLog = vpnLog ?? .none
          }
        #endif
      }
    }

  }
  #if !os(tvOS)
    private func copyText(_ text: String) { model.feedback.copy(text) }
  #endif
  private func request(logOperation: String = "toolLog") {
    operation?.cancel()
    pending = true
    failed = false
    operation = Task {
      let generation = model.sessionGeneration
      defer { if !Task.isCancelled { pending = false } }
      do {
        let data: Value
        data = try await model.api.call(logOperation)
        #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
          let snapshot = await model.vpn.routeStatus(logOperation)
          try Task.checkCancellation()
          tunnelLog = snapshot ?? .none
        #endif

        guard !Task.isCancelled, generation == model.sessionGeneration else { return }
        result = data
      } catch {
        guard !Task.isCancelled, generation == model.sessionGeneration else { return }
        failed = true
        if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
      }
    }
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
      if model.tunnelActive && model.connected
        && (tunnelLog.fields.isEmpty || tunnelLog["paused"].flag != paused)
      {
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
      }.fcAction(.secondary, size: .medium)
    }
    if events.isEmpty {
      Text(tr("暂无记录"))
    } else {
      #if !os(tvOS)
        Button(tr("复制筛选结果")) { copyText(events.joined(separator: "\n")) }.fcAction(
          .neutral, size: .small)
      #endif
      ToolSection {
        ForEach(events.indices, id: \.self) { i in Text(events[i]).font(.callout.monospacedDigit())
        }
      }
    }
    if !result["events"].items.isEmpty || !tunnelLog["events"].items.isEmpty {
      Button(tr("清空日志"), role: .destructive) { request(logOperation: "toolLogClear") }.fcAction(
        .destructive, size: .medium)
    }
  }

  private func logTitle(_ name: String) -> String {
    [
      "speed": tr("下载测速"), "syncTools": tr("同步设置"), "toolUndo": tr("恢复原设置"),
      "networkSync": tr("刷新配置"),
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
