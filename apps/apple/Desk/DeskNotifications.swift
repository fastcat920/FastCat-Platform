import SwiftUI

enum DeskSheet: String {
  case notices, noticeSettings, duty, queueDuty

  var title: String {
    switch self {
    case .notices: tr("后台收件箱")
    case .noticeSettings: tr("通知偏好")
    case .duty, .queueDuty: tr("在线状态")
    }
  }
}

extension DeskModel {
  func handle(_ error: Error) { failure(error) }

  func heartbeat(visible: Bool) async {
    guard logged, !Task.isCancelled else { return }
    let generation = sessionGeneration
    deskSequence += 1
    let sequence = deskSequence
    do {
      let value = try await api.call(
        "deskHeartbeat",
        ["view": .string(deskView), "sequence": .number(sequence), "visible": .bool(visible)])
      guard visible, sequence == deskSequence, generation == sessionGeneration, !Task.isCancelled
      else { return }
      await prepareCache(value)
      guard sequence == deskSequence, generation == sessionGeneration, logged else { return }
      dutyState = value
      if !value["supervisor"].flag && (conversations.view == "all" || !conversations.owner.isEmpty)
      {
        conversations = DeskQuery()
      }
      dutySyncFailed = false
    } catch {
      guard visible, sequence == deskSequence, generation == sessionGeneration, !Task.isCancelled
      else { return }
      dutySyncFailed = true
      if (error as? Failure)?.code == "unauthorized" { failure(error) }
    }
  }

  var dutyLabel: String {
    if dutySyncFailed { return tr("在线状态同步失败") }
    if dutyState["settings"]["mode"].string == "busy" { return tr("忙碌") }
    return dutyState["active"].flag ? tr("在线") : tr("离线")
  }

  func syncNotices() async {
    guard ready, logged, !syncingNotices else { return }
    syncingNotices = true
    defer { syncingNotices = false }
    let generation = sessionGeneration
    let bridge = NoticeBridge.shared
    await bridge.refresh(self)
    guard logged, generation == sessionGeneration, !Task.isCancelled else { return }
    do {
      let inbox = try await api.call("noticeFeed")
      guard logged, generation == sessionGeneration, !Task.isCancelled else { return }
      bridge.foreground(inbox["sound"])
      noticeUnread = inbox["unread"].int
      noticeLatest = inbox["items"].items.first?["id"].int ?? 0
      if pushOptIn { bridge.badge(iconUnread) }
      await bridge.openPending()
    } catch let e as Failure where e.code == "unauthorized" {
      if generation == sessionGeneration { failure(e) }
    } catch {
      // The queue remains available during a temporary inbox outage.
    }
  }

  // Use the authorized preview endpoint rather than relying on the active queue page.
  func openStaffNotice(_ item: Value) async {
    guard logged, !busy else { return }
    if !item.fields.isEmpty && item["destination"].string != "desk" {
      sheet = .notices
      return
    }
    let id = item["resource"].string
    if let current = path.last {
      sheet = current.id == id ? nil : .notices
      return
    }
    guard !id.isEmpty else {
      sheet = nil
      tab = .conversations
      await load()
      return
    }
    let generation = sessionGeneration
    do {
      let page = try await api.call("deskPreview", ["id": .string(id)])
      guard logged, generation == sessionGeneration, !Task.isCancelled,
        page["thread"].id == id, path.isEmpty, !busy
      else { return }
      sheet = nil
      tab = .conversations
      open(page["thread"])
    } catch {
      guard generation == sessionGeneration, !Task.isCancelled else { return }
      failure(error)
    }
  }
}

struct DeskNotifications: View {
  @EnvironmentObject private var model: DeskModel
  var body: some View {
    NavigationContainer {
      ScrollView {
        VStack(alignment: .leading, spacing: 18) {
          switch model.sheet {
          case .noticeSettings: NotificationPreferences()
          case .duty, .queueDuty: DeskDuty()
          default: AccountNotices()
          }
        }.padding(18)
      }
      .id(model.sheet)
      .navigationTitle(model.sheet?.title ?? "")
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          if model.sheet == .noticeSettings || model.sheet == .duty {
            Button(tr("返回")) { model.sheet = model.tab == .account ? nil : .notices }
          }
        }
        ToolbarItem(placement: .confirmationAction) {
          Button(tr("关闭")) { model.sheet = nil }
        }
      }
      .alert(
        tr("快猫客服"),
        isPresented: Binding(
          get: { model.error != nil }, set: { if !$0 { model.error = nil } })
      ) {
        Button(tr("好")) { model.error = nil }
      } message: {
        Text(model.error ?? "")
      }
    }
  }
}

struct DeskShiftRow: View {
  @EnvironmentObject private var model: DeskModel
  @Environment(\.scenePhase) private var phase
  @State private var changing = false

  var body: some View {
    let state = model.dutyState
    let mode = state["settings"]["mode"].string
    if model.dutySyncFailed {
      Button(tr("在线状态同步失败")) { Task { await model.heartbeat(visible: true) } }
        .accessibilityHint(tr("重试"))
    } else if state["allowed"].flag {
      HStack {
        Button {
          model.sheet = .queueDuty
        } label: {
          Label(tr("在线状态"), systemImage: "slider.horizontal.3")
        }
        Spacer()
        Menu {
          Button(tr("在线（跟随前台）")) { Task { await change(state["settings"], "auto") } }
          Button(tr("忙碌")) { Task { await change(state["settings"], "busy") } }
          Button(tr("离线")) { Task { await change(state["settings"], "off") } }
          Button(tr("接待设置")) { model.sheet = .queueDuty }
        } label: {
          HStack(spacing: 6) {
            Circle().fill(
              mode == "busy" ? Color.orange : state["active"].flag ? Color.green : Color.gray
            ).frame(width: 9, height: 9)
            Text(model.dutyLabel)
            Image(systemName: "chevron.down").font(.caption2)
          }.padding(.horizontal, 11).padding(.vertical, 7).background(
            Color.secondary.opacity(0.1), in: Capsule())
        }
      }.buttonStyle(.borderless).disabled(changing)
    } else if !state.fields.isEmpty && !state["seat_enabled"].flag {
      Text(tr("坐席已停用，请联系主管")).foregroundStyle(.secondary)
    }
  }

  private func change(_ settings: Value, _ mode: String) async {
    guard !changing else { return }
    changing = true
    defer { changing = false }
    let generation = model.sessionGeneration
    var config = settings.fields
    config["mode"] = .string(mode)
    do {
      _ = try await model.api.call("saveDuty", config)
    } catch {
      if generation == model.sessionGeneration { model.failure(error) }
    }
    if generation == model.sessionGeneration && phase == .active {
      await model.heartbeat(visible: true)
    }
  }
}

private struct DeskDuty: View {
  @EnvironmentObject private var model: DeskModel
  @Environment(\.scenePhase) private var phase
  @State private var settings = Value.none
  @State private var mode = "auto"
  @State private var start = 540
  @State private var end = 1080
  @State private var assign = false
  @State private var capacity = 5
  @State private var busy = false
  @State private var failed = false

  private func time(_ name: String, _ value: Binding<Int>) -> some View {
    HStack {
      Text(name)
      Spacer()
      Picker(name, selection: value) {
        ForEach(
          Array(Set(Array(stride(from: 0, to: 1440, by: 30)) + [value.wrappedValue])).sorted(),
          id: \.self
        ) { minute in
          Text(String(format: "%02d:%02d", minute / 60, minute % 60)).tag(minute)
        }
      }.labelsHidden().accessibilityLabel(name)
    }
  }

  var body: some View {
    Group {
      if settings.fields.isEmpty {
        if failed { Button(tr("重试")) { Task { await load() } } } else { ProgressView() }
      } else if !settings["allowed"].flag {
        Text(tr("仅接待人员可调整在线状态。")).foregroundStyle(.secondary)
      } else {
        Block {
          let state = model.dutyState.fields.isEmpty ? settings : model.dutyState
          Text(model.dutyLabel).font(.headline)
          Text(state["pushable"].flag ? tr("已登记推送") : tr("未登记推送"))
            .font(.footnote).foregroundStyle(.secondary)
          Picker(tr("接待状态"), selection: $mode) {
            Text(tr("在线（跟随前台）")).tag("auto")
            Text(tr("始终在线")).tag("on")
            Text(tr("忙碌")).tag("busy")
            Text(tr("离线")).tag("off")
            Text(tr("定时在线")).tag("schedule")
          }.pickerStyle(.menu)
          if mode == "busy" {
            Text(tr("暂停新派单，保留已有会话和消息提醒。")).font(.footnote).foregroundStyle(.secondary)
          }
          if mode == "auto" {
            Text(tr("离开前台后停止自动接单，仍可接收已开启的推送。"))
              .font(.footnote).foregroundStyle(.secondary)
          }
          if mode == "schedule" {
            time(tr("开始时间"), $start)
            time(tr("结束时间"), $end)
            Text(tr("按北京时间排班，支持跨天。")).font(.footnote).foregroundStyle(.secondary)
          }
        }
        Block {
          Toggle(tr("自动接待"), isOn: $assign)
          if assign && !settings["dispatch_enabled"].flag {
            Text(tr("全局派单已暂停，仍可手动接单。")).font(.footnote).foregroundStyle(.secondary)
          }
          let limit = max(1, settings["max_capacity"].int)
          Stepper(tr("最多同时接待 {0} 人", capacity), value: $capacity, in: 1...limit)
          Text(tr("主管设置的接待上限为 {0} 人", limit)).font(.footnote).foregroundStyle(.secondary)
        }
        let stale =
          model.dutyState["settings"]["revision"].int > settings["settings"]["revision"].int
        if stale {
          Button(tr("设置已变更，载入最新设置")) { Task { await load() } }
        }
        Button(tr("保存")) { Task { await save() } }
          .fcAction(.primary)
          .disabled(busy || stale || (mode == "schedule" && start == end))
      }
    }.task { await load() }
  }

  private func load() async {
    let generation = model.sessionGeneration
    do {
      let value = try await model.api.call("duty")
      guard generation == model.sessionGeneration, !Task.isCancelled else { return }
      let config = value["settings"]
      mode = config["mode"].string
      start = config["start"].int
      end = config["end"].int
      assign = config["autoAssign"].flag
      capacity = config["capacity"].int
      settings = value
      model.dutyState = value
    } catch { if generation == model.sessionGeneration { failed = true } }
  }

  private func save() async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    let generation = model.sessionGeneration
    do {
      _ = try await model.api.call(
        "saveDuty",
        [
          "mode": .string(mode), "start": .number(start), "end": .number(end),
          "autoAssign": .bool(assign), "capacity": .number(capacity),
          "revision": settings["settings"]["revision"],
        ])
      guard generation == model.sessionGeneration else { return }
      if model.sheet == .queueDuty {
        model.sheet = nil
      } else if model.sheet == .duty {
        model.sheet = .notices
      }
    } catch { if generation == model.sessionGeneration { model.failure(error) } }
    if generation == model.sessionGeneration && phase == .active {
      await model.heartbeat(visible: true)
    }
  }
}
