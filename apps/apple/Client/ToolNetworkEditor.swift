import SwiftUI

struct ToolNetworkEditor: View {
  let page: ToolPage
  @EnvironmentObject private var model: Member
  @State private var prefs = Value.none
  @State private var busy = false
  @State private var overrideDNS = false
  @State private var primary = ""
  @State private var fallback = ""
  @State private var bootstrap = ""
  @State private var ipv6 = true
  @State private var aaaa = true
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
        Button(tr("重试")) { Task { await load() } }
      } else if prefs.fields.isEmpty {
        ProgressView()
      } else {
        if page == .dns { dns } else { rules }
        if busy { ProgressView() }
        if !note.isEmpty { Text(note).font(.callout).accessibilityLabel(note) }
        if changed && model.connected && page == .rules {
          Button(tr("应用并重连")) { reconnect() }.disabled(model.connecting)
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
      fill(prefs)
      await updateRoutingHint()
    } catch {
      if !Task.isCancelled {
        failed = true
        model.handle(error)
      }
    }
  }

  private func fill(_ settings: Value) {
    overrideDNS = !settings["dns"].string.isEmpty && !settings["dnsDisabled"].flag
    primary = settings["dns"].string.replacingOccurrences(of: ",", with: "\n")
    fallback = settings["fallback"].string.replacingOccurrences(of: ",", with: "\n")
    bootstrap = settings["bootstrap"].string.replacingOccurrences(of: ",", with: "\n")
    ipv6 = !settings["noIPv6"].flag
    aaaa = !settings["noAAAA"].flag
  }

  @ViewBuilder private func addresses(_ title: String, _ text: Binding<String>) -> some View {
    #if os(iOS)
      NavigationLink {
        Form {
          Section {
            TextEditor(text: text)
              .frame(minHeight: 150)
              .font(.body.monospaced())
              .disableAutocorrection(true)
              .textInputAutocapitalization(.never)
              .keyboardType(.URL)
              .accessibilityLabel(title)
          } footer: {
            Text(tr("每组最多 4 个地址，换行或逗号分隔。支持公网 IP、udp://、tcp://、tls://、https:// 和 quic://。"))
            Text(tr("返回后在 DNS 页面保存"))
          }
        }.navigationTitle(title)
      } label: {
        ToolValue(value: text.wrappedValue.replacingOccurrences(of: "\n", with: ", ")) {
          Text(title)
        }.lineLimit(2)
      }
    #else
      addressEditor(title, text)
    #endif
  }

  private func addressEditor(_ title: String, _ text: Binding<String>) -> some View {
    VStack(alignment: .leading, spacing: 8) {
      Text(title).font(.headline)
      #if os(tvOS)
        TextField(title, text: text)
      #else
        TextEditor(text: text).frame(minHeight: 76)
          .font(.body.monospaced()).disableAutocorrection(true)
          #if os(iOS)
            .textInputAutocapitalization(.never).keyboardType(.URL)
          #endif
          .padding(6).overlay {
            RoundedRectangle(cornerRadius: 10).stroke(.secondary.opacity(0.35))
          }
          .accessibilityLabel(title)
      #endif
    }
  }

  private var dns: some View {
    Group {
      ToolSection {
        Toggle(tr("允许 IPv6 流量"), isOn: $ipv6)
        Toggle(tr("返回 IPv6 地址"), isOn: $aaaa).disabled(!ipv6)
      }
      ToolSection(note: tr("关闭后由落地解析，保留已保存的地址。")) {
        Toggle(tr("覆盖 DNS"), isOn: $overrideDNS)
      }
      ToolSection(note: tr("引导服务器用于解析加密 DNS 的域名。所有自定义查询均经过隧道。")) {
        #if !os(iOS)
          Text(tr("每组最多 4 个地址，换行或逗号分隔。支持公网 IP、udp://、tcp://、tls://、https:// 和 quic://。")).font(
            .footnote)
        #endif
        addresses(tr("主 DNS"), $primary)
        addresses(tr("备用 DNS"), $fallback)
        addresses(tr("引导 DNS（仅 IP）"), $bootstrap)
      }.disabled(!overrideDNS)
      ToolSection {
        Button(tr("保存")) { saveDNS(false) }
        if model.connected {
          Button(tr("应用并重连")) { saveDNS(true) }.disabled(model.connecting)
        }
      }
      Button(tr("恢复默认"), role: .destructive) {
        fill(.none)
        note = tr("保存后生效")
      }
    }
  }

  private func saveDNS(_ apply: Bool) {
    if overrideDNS && primary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
      note = tr("请填写主 DNS")
      return
    }
    change(
      [
        "action": "dns", "dns": .string(primary), "fallback": .string(fallback),
        "bootstrap": .string(bootstrap), "dnsDisabled": .bool(!overrideDNS),
        "noIPv6": .bool(!ipv6), "noAAAA": .bool(!aaaa),
      ], apply: apply)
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
        }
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
                HStack(spacing: 16) {
                  Button(tr("编辑")) {
                    host = row["host"].string
                    direct = row["direct"].flag
                    editing = i
                    note = ""
                  }
                  if i > 0 { Button(tr("上移")) { move("up", i, row) } }
                  if i + 1 < rows.count { Button(tr("下移")) { move("down", i, row) } }
                  Spacer()
                  Button(tr("删除"), role: .destructive) { move("remove", i, row) }
                }
                #if os(iOS)
                  .buttonStyle(.borderless)
                #endif
                .disabled(editing != nil).frame(minHeight: 44)
              }
            }
          }
        }
      }
    }
  }

  private var editor: some View {
    Group {
      TextField(tr("域名、IP 或 CIDR"), text: $host).disableAutocorrection(true)
        #if os(iOS)
          .textInputAutocapitalization(.never).keyboardType(.URL)
        #endif
      Picker(tr("分流方式"), selection: $direct) {
        Text(tr("代理")).tag(false)
        Text(tr("直连")).tag(true)
      }.pickerStyle(.segmented)
      Button(editing == nil ? tr("添加规则") : tr("保存修改")) {
        var args: Fields = ["action": "add", "host": .string(host), "direct": .bool(direct)]
        if let i = editing {
          args["action"] = "edit"
          args["index"] = .number(i)
          args["previous"] = prefs["rules"].items[i]["host"]
        }
        change(args)
      }.disabled(host.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
      if editing != nil { Button(tr("取消编辑")) { reset() } }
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

  private func change(_ input: Fields, apply: Bool = false) {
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
        if page == .dns {
          let check = try await model.api.call("checkResolvers", input)
          if !check["ok"].flag {
            let field = [
              "dns": tr("主 DNS"), "fallback": tr("备用 DNS"), "bootstrap": tr("引导 DNS（仅 IP）"),
            ]
            note =
              (field[check["field"].string] ?? "DNS") + " · #" + String(check["index"].int) + " "
              + tr(check["reason"].string)
            busy = false
            return
          }
        }
        prefs = try await model.api.call("toolChange", input)
        #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
          if model.tunnelActive, model.connected, (await model.vpn.routeStatus("sync-tools"))?["ok"].flag != true {
            prefs = try await model.api.call("toolUndo")
            let restored = await model.vpn.routeStatus("sync-tools")
            note = restored?["ok"].flag == true ? tr("同步失败，已恢复原设置") : tr("已恢复本地设置，请重新连接以同步隧道")
            busy = false
            return
          }
        #endif
        if page == .dns { fill(prefs) } else { await updateRoutingHint() }
        if ["edit", "add"].contains(input["action"]?.string ?? "") { reset() }
        changed = true
        note = model.connected ? tr("已保存，对新连接生效") : tr("已保存，下次连接时生效")
        busy = false
        if apply { reconnect() }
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
