import SwiftUI

struct ToolNetworkEditor: View {
  let page: ToolPage
  @EnvironmentObject private var model: Member
  @State private var prefs = Value.none
  @State private var busy = false
  @State private var editing: Int?
  @State private var host = ""
  @State private var direct = false
  @State private var note = ""
  @State private var tunnelHint = ""
  @State private var failed = false
  @State private var changed = false

  var body: some View {
    ToolForm {
      if failed {
        Button(tr("重试")) { Task { await load() } }.fcAction(.secondary, size: .small)
      } else if prefs.fields.isEmpty {
        ProgressView()
      } else {
        rules
        if busy { ProgressView() }
        if !note.isEmpty { Text(note).font(.callout).accessibilityLabel(note) }
        if changed && model.connected && page == .rules {
          Button(tr("应用并重连")) { reconnect() }.fcAction(.primary).disabled(model.connecting)
        }
      }
    }.disabled(busy).task { if prefs.fields.isEmpty { await load() } }
  }

  private func updateRoutingHint() async {
    tunnelHint = ""
    #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
      if page == .rules && model.tunnelActive && model.connected {
        let info = await model.vpn.routeStatus()
        tunnelHint = info?["rulesHint"].string ?? ""
      }
    #endif
  }

  private func refreshRules() async {
    busy = true
    defer { busy = false }
    do {
      prefs = try await model.api.call("ruleCheck")
      await updateRoutingHint()
    } catch {
      if !Task.isCancelled { model.handle(error) }
    }
  }

  private func load() async {
    failed = false
    do {
      prefs = try await model.api.call("tools")
      await updateRoutingHint()
    } catch {
      if !Task.isCancelled {
        failed = true
        model.handle(error)
      }
    }
  }

  private var rules: some View {
    let rows = prefs["rules"].items
    return Group {
      ToolSection {
        let library = prefs["library"]
        let version = library["revision"].int
        let state = library["state"].string
        let label = state == "retry" ? tr("更新失败，稍后重试") : state == "updating" ? tr("正在更新") : version > 0 ? tr("已加载") : tr("内置规则")
        Text(tr("分流规则库") + (version > 0 ? " · V" + String(version) : ""))
        Text(label).foregroundStyle(.secondary)
        if library["updated"].int > 0 {
          Text(Date(timeIntervalSince1970: Double(library["updated"].int)), format: .dateTime.year().month().day().hour().minute()).font(.footnote)
        }
        Button(tr("检查规则更新")) {
          Task { await refreshRules() }
        }.fcAction(.secondary, size: .medium)
      }
      ToolSection(note: tr(tunnelHint.isEmpty ? prefs["rulesHint"].string : tunnelHint)) {
        if editing == nil { editor }
      }
      if rows.isEmpty {
        Text(tr("暂无自定义规则")).foregroundStyle(.secondary)
      } else {
        ToolSection {
          ForEach(rows.indices, id: \.self) { i in
            let row = rows[i]
            if editing == i {
              editor
            } else {
              VStack(alignment: .leading, spacing: 6) {
                ToolValue(value: row["direct"].flag ? tr("直连") : tr("代理")) {
                  Text(row["host"].string)
                }
                ruleActions(i, row, count: rows.count)
                  .disabled(editing != nil).frame(minHeight: 44)
              }
            }
          }
        }
      }
    }
  }

  @ViewBuilder private func ruleActions(_ i: Int, _ row: Value, count: Int) -> some View {
    FCButtonGroup { actionButtons(i, row, count: count) }
  }

  @ViewBuilder private func actionButtons(_ i: Int, _ row: Value, count: Int) -> some View {
    Button(tr("编辑")) {
      host = row["host"].string
      direct = row["direct"].flag
      editing = i
      note = ""
    }.fcAction(.secondary, size: .small, fullWidth: true)
    if i > 0 {
      Button(tr("上移")) { move("up", i, row) }.fcAction(.neutral, size: .small, fullWidth: true)
    }
    if i + 1 < count {
      Button(tr("下移")) { move("down", i, row) }.fcAction(.neutral, size: .small, fullWidth: true)
    }
    #if !os(iOS)
      Spacer()
    #endif
    Button(tr("删除"), role: .destructive) { move("remove", i, row) }
      .fcAction(.destructive, size: .small, fullWidth: true)
  }

  private var editor: some View {
    Group {
      TextField(tr("域名、IP 或 CIDR"), text: $host).disableAutocorrection(true)
        #if os(iOS)
          .textInputAutocapitalization(.never).keyboardType(.URL)
        #endif
      #if os(iOS)
        FCSegmentedPicker(label: tr("分流方式"), options: [(false, tr("代理")), (true, tr("直连"))], selection: $direct)
      #else
        Picker(tr("分流方式"), selection: $direct) {
          Text(tr("代理")).tag(false)
          Text(tr("直连")).tag(true)
        }.pickerStyle(.segmented)
      #endif
      Button(editing == nil ? tr("添加规则") : tr("保存修改")) {
        var args: Fields = ["action": "add", "host": .string(host), "direct": .bool(direct)]
        if let i = editing {
          args["action"] = "edit"
          args["index"] = .number(i)
          args["previous"] = prefs["rules"].items[i]["host"]
        }
        change(args)
      }.fcAction(.primary).disabled(host.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
      if editing != nil { Button(tr("取消编辑")) { reset() }.fcAction(.neutral, size: .medium) }
    }
  }

  private func reset() {
    editing = nil
    host = ""
    direct = false
  }
  private func move(_ action: String, _ index: Int, _ row: Value) {
    change(["action": .string(action), "index": .number(index), "host": row["host"]])
  }
  private func reconnect() {
    busy = true
    Task {
      defer { busy = false }
      await model.applyToolChanges()
      if model.connected && model.message == nil {
        changed = false
        note = tr("已应用并重新连接")
      } else {
        note = tr("已保存，下次连接时生效")
      }
    }
  }

  private func change(_ input: Fields) {
    busy = true
    note = ""
    Task {
      do {
        if ["add", "edit"].contains(input["action"]?.string ?? "") {
          let check = try await model.api.call("checkRule", input)
          if !check["ok"].flag {
            note = tr(check["reason"].string) + (check["index"].int > 0 ? " #\(check["index"].int)" : "")
            busy = false
            return
          }
        }
        let (newSettings, issue) = try await model.installToolSettings(input)
        prefs = newSettings
        if let issue {
          note = issue
          busy = false
          return
        }
        await updateRoutingHint()
        if ["edit", "add"].contains(input["action"]?.string ?? "") { reset() }
        changed = true
        note = model.connected ? tr("已保存，对新连接生效") : tr("已保存，下次连接时生效")
        busy = false
      } catch {
        busy = false
        if (error as? Failure)?.code == "invalid_input" {
          note = tr("请检查地址或重复规则")
        } else {
          model.handle(error)
        }
      }
    }
  }
}
