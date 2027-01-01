import SwiftUI

/// The button is only attached to a live, round-bound conversation. All
/// state fetched here is transient and is dropped when the sheet closes.
struct RemoteAssistance: View {
  let api: API
  let thread: String
  let round: Int
  @Environment(\.dismiss) private var dismiss
  @Environment(\.scenePhase) private var phase
  @State private var state = Value.none
  @State private var target = ""
  @State private var working = false
  @State private var readGeneration = 0
  @State private var failed = false
  @State private var staged = Value.none

  private var grants: [Value] {
    state["grants"].items.filter { ["pending", "later", "granted"].contains($0["state"].string) }
  }

  var body: some View {
    VStack(spacing: 12) {
      HStack {
        Text(tr("远程协助")).font(.headline)
        Spacer()
        Button(tr("刷新")) { Task { await update() } }.disabled(working)
        Button(tr("关闭")) { dismiss() }
      }.padding(.horizontal)
      if failed {
        Text(tr("协助状态已改变，请刷新后重试。")).foregroundStyle(.secondary)
      }
      if working || (state == .none && !failed) { ProgressView().accessibilityLabel(tr("正在同步消息…")) }
      ScrollView {
        VStack(alignment: .leading, spacing: 18) {
          ForEach(grants, id: \.id) { grant in
            VStack(alignment: .leading, spacing: 8) {
              Text(verbatim: grant.localized("title")).font(.headline)
              Text(verbatim: grant["name"].string + " · " + String(grant.targetKey.prefix(6)))
              Text(verbatim: grant.localized("explanation")).font(.subheadline).foregroundStyle(.secondary)
              Text((grant["state"].string == "granted" ? tr("授权到期") : tr("确认期限")) + "  " + time(grant["expires"].int)).font(.footnote).monospacedDigit()
              decisions(grant)
            }
            Divider()
          }
          #if FCP_DESK
            deviceOptions
          #endif
          ForEach(state["tasks"].items, id: \.id) { task in
            VStack(alignment: .leading, spacing: 6) {
              Text(verbatim: task.localized("title")).font(.headline)
              Text(verbatim: task["source"].string + "  " + time(task["created"].int)).font(.caption).foregroundStyle(.secondary)
              if !task.localized("detail").isEmpty {
                Text(verbatim: task.localized("detail")).font(.subheadline).fixedSize(horizontal: false, vertical: true)
              }
            }
            Divider()
          }
          if !state["events"].items.isEmpty {
            Text(tr("协助记录")).font(.headline)
            ForEach(Array(state["events"].items.prefix(30).enumerated()), id: \.offset) { _, item in
              Text(time(item["at"].int) + "  " + item.localized("title")).font(.footnote).foregroundStyle(.secondary)
            }
          } else if !working && state != .none { Text(tr("暂无协助记录")).foregroundStyle(.secondary) }
        }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal).disabled(working)
      }
    }
    .padding(.vertical)
    #if os(macOS)
      .frame(minWidth: 430, idealWidth: 490, minHeight: 390, idealHeight: 560)
    #endif
    .task(id: phase) {
      guard phase == .active else { return }
      while !Task.isCancelled {
        await update(background: true)
        do { try await Task.sleep(nanoseconds: 5_000_000_000) } catch { return }
      }
    }
    .alert(tr("协助授权"), isPresented: Binding(get: { !staged.id.isEmpty }, set: { if !$0 { staged = .none } }), presenting: staged) { g in
      Button(tr("允许本次操作")) { submit("allow", g.id) }
      Button(tr("拒绝"), role: .destructive) { submit("decline", g.id) }
      Button(tr("稍后处理"), role: .cancel) { submit("later", g.id) }
    } message: { g in Text(g["name"].string + "\n" + g.localized("explanation")) }
  }

  private func time(_ value: Int) -> String {
    Date(timeIntervalSince1970: TimeInterval(value)).formatted(
      .dateTime.year().month(.twoDigits).day(.twoDigits).hour().minute()
        .locale(Locale(identifier: InterfaceLanguage.usesEnglish ? "en_GB" : "zh_CN")))
  }

  @ViewBuilder private func decisions(_ grant: Value) -> some View {
    #if FCP_DESK
      if grant["state"].string == "granted" && grant["scope"].string != "repair"
        && !state["tasks"].items.contains(where: { $0["request"].string == grant.id && (["queued","running"].contains($0["state"].string) || state["now"].int - $0["created"].int < 15) }) {
        Button(tr("重新诊断")) { submit("run", grant.id) }
      }
      Button(tr("停止协助"), role: .destructive) { submit("cancel", grant.id) }
    #else
      if grant["current"].flag && grant["state"].string != "granted" {
        Button(tr("授权请求")) { staged = grant }.disabled(state["now"].int < grant["created"].int + 3)
      } else {
        Button(tr("撤销授权"), role: .destructive) { submit("revoke", grant.id) }
      }
    #endif
  }

  #if FCP_DESK
    private func deviceRow(_ device: Value) -> some View {
      let selected = device.targetKey == target
      let label = device["platform"].string + " · " + String(device.targetKey.prefix(6))
      return Button {
        target = device.targetKey
      } label: {
        HStack(spacing: 12) {
          Image(systemName: selected ? "checkmark.circle.fill" : "circle")
            .font(.title3).foregroundStyle(selected ? Color.accentColor : Color.secondary)
            .accessibilityHidden(true)
          VStack(alignment: .leading, spacing: 3) {
            Text(verbatim: label).font(.body.weight(.medium))
            Text(tr("最近在线") + "  " + time(device["seen"].int))
              .font(.footnote).foregroundStyle(.secondary).monospacedDigit()
          }
          Spacer(minLength: 0)
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .background((selected ? Color.accentColor : Color.secondary).opacity(0.09),
          in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func option(_ name: String, _ hint: String, icon: String, scope: String, op: String = "") -> some View {
      Button { request(scope, op) } label: {
        HStack(spacing: 12) {
          Image(systemName: icon)
            .font(.body.weight(.medium)).frame(width: 24).foregroundStyle(Color.accentColor)
          VStack(alignment: .leading, spacing: 4) {
            Text(name).font(.subheadline.weight(.semibold))
            Text(hint).font(.footnote).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
          }
          Spacer(minLength: 0)
          Image(systemName: "paperplane").font(.subheadline).foregroundStyle(Color.accentColor)
        }
        .multilineTextAlignment(.leading).frame(minHeight: 44)
        .padding(.vertical, 6).contentShape(Rectangle())
      }.buttonStyle(.plain)
        .accessibilityLabel(Text(name)).accessibilityHint(Text(hint))
        .disabled(blocked(scope))
        .opacity(blocked(scope) ? 0.45 : 1)
    }

    @ViewBuilder private var deviceOptions: some View {
      let devices = state["devices"].items
      if state != .none {
        deviceContent(devices)
      }
    }

    @ViewBuilder private func deviceContent(_ devices: [Value]) -> some View {
      if devices.isEmpty {
        Text(tr("在需要协助的设备上打开此会话。")).foregroundStyle(.secondary)
      } else {
        VStack(alignment: .leading, spacing: 8) {
          Text(tr("选择协助设备")).font(.headline)
          ForEach(devices, id: \.targetKey) { device in deviceRow(device) }
        }
        if state["scopes"].items.isEmpty {
          Text(tr("管理员已暂停远程协助。")).font(.subheadline).foregroundStyle(.secondary)
        } else {
          let waiting = target.isEmpty || grants.contains { $0.targetKey == target && $0["state"].string != "granted" }
          VStack(alignment: .leading, spacing: 6) {
            Text(tr("仅发送授权请求，用户同意后才会执行。")).font(.footnote).foregroundStyle(.secondary)
            Text(tr("只读诊断")).font(.headline).padding(.top, 8)
            option(tr("请求基础诊断"), tr("核对套餐、线路和连接状态，不读取日志。"),
              icon: "stethoscope", scope: "basic")
            Divider()
            option(tr("请求深入诊断"), tr("增加 DNS、握手和最近 30 分钟的脱敏事件。"),
              icon: "waveform.path.ecg", scope: "deep")
            Text(tr("单次修复")).font(.headline).padding(.top, 12)
            option(tr("请求一次刷新线路"), tr("更新列表，保留当前选择和连接。"),
              icon: "arrow.clockwise", scope: "repair", op: "refresh_routes")
            Divider()
            option(tr("请求恢复自动选线"), tr("仅清除失效的手动选择，下次连接生效。"),
              icon: "arrow.triangle.branch", scope: "repair", op: "reset_selection")
          }.disabled(waiting).opacity(waiting ? 0.6 : 1)
        }
        Divider()
      }
    }

    private func blocked(_ scope: String) -> Bool {
      !state["scopes"].items.contains { $0.string == scope } || grants.contains { $0.targetKey == target && $0["scope"].string == scope }
    }

    private func request(_ scope: String, _ operation: String = "") {
      var input: Fields = ["target": .string(target), "scope": .string(scope), "key": .string(UUID().uuidString)]
      if scope == "repair" { input["operation"] = .string(operation) }
      let body = input
      Task { await update("request", body) }
    }
  #endif

  private func submit(_ action: String, _ id: String) {
    Task {
      var data: Fields = ["request": .string(id)]
      if action == "run" { data["key"] = .string(UUID().uuidString) }
      await update(action, data)
    }
  }

  @MainActor private func update(_ action: String = "state", _ fields: Fields = [:], background: Bool = false) async {
    guard !working, !Task.isCancelled, !thread.isEmpty, round > 0 else { return }
    readGeneration += 1
    let generation = readGeneration
    if !background { working = true }
    defer { if !background { working = false } }
    var input = fields
    input["round"] = .number(round)
    input["action"] = .string(action)
    do {
      #if FCP_DESK
        input["id"] = .string(thread)
        let next = try await api.call("deskAssist", input)
      #else
        input["thread"] = .string(thread)
        let next = try await api.call("supportRemote", input)
      #endif
      guard !Task.isCancelled, generation == readGeneration else { return }
      state = next
      failed = false
      if !next["devices"].items.contains(where: { $0.targetKey == target }) {
        target = next["devices"].items.count == 1 ? next["devices"].items[0].targetKey : ""
      }
      if !grants.contains(where: { $0.id == staged.id && $0["state"].string != "granted" && $0["current"].flag }) { staged = .none }
    } catch {
      if !Task.isCancelled, generation == readGeneration { state = .none; failed = true; staged = .none }
    }
  }
}

private extension Value {
  var targetKey: String { self["target"].string }
}
