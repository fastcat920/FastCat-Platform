import SwiftUI

// Both routing and DNS use the same extension transaction. A rejected update
// must leave the keychain and the active tunnel on the same configuration.
extension Member {
  func installToolSettings(_ input: Fields) async throws -> (Value, String?) {
    let session = sessionGeneration
    let settings = try await api.call("toolChange", input)
    guard session == sessionGeneration else { throw CancellationError() }
    #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
      if tunnelActive, connected, (await vpn.routeStatus("sync-tools"))?["ok"].flag != true {
        guard session == sessionGeneration else { throw CancellationError() }
        let previous = try await api.call("toolUndo")
        let restored = await vpn.routeStatus("sync-tools")
        return (
          previous, restored?["ok"].flag == true ? tr("同步失败，已恢复原设置") : tr("已恢复本地设置，请重新连接以同步隧道")
        )
      }
    #endif
    return (settings, nil)
  }
}

enum DNSGroup: String, CaseIterable, Identifiable, Hashable {
  case dns, proxyDNS, bootstrap, fallback
  var id: String { rawValue }
  var title: String {
    switch self {
    case .dns: tr("域名服务器")
    case .proxyDNS: tr("代理域名服务器")
    case .bootstrap: tr("默认域名服务器")
    case .fallback: "Fallback"
    }
  }
  var hint: String {
    switch self {
    case .dns: tr("用于解析域名")
    case .proxyDNS: tr("用于解析代理节点的域名")
    case .bootstrap: tr("用于解析DNS服务器")
    case .fallback: tr("一般情况下使用境外DNS")
    }
  }
}

@MainActor final class DNSDraft: ObservableObject {
  @Published var saved: Fields = [:]
  @Published var draft: Fields = [:] {
    didSet {
      if oldValue != draft {
        message = ""
        issue = ""
      }
    }
  }
  @Published var message = ""
  @Published var issue = ""
  var overriding: Bool { draft["dnsDisabled"]?.flag == false }
  func addresses(_ group: DNSGroup) -> [String] {
    (draft[group.id]?.string ?? "").split(separator: ",").map(String.init)
  }
  func summary(_ group: DNSGroup) -> String {
    let items = addresses(group)
    guard let first = items.first else { return group.hint }
    return first + (items.count > 1 ? "  (+\(items.count-1))" : "")
  }
  func positive(_ key: String) -> Binding<Bool> {
    Binding(get: { self.draft[key]?.flag == false }, set: { self.draft[key] = .bool(!$0) })
  }
  var mode: Binding<String> {
    Binding(
      get: { self.draft["dnsMode"]?.string ?? "fake-ip" },
      set: { self.draft["dnsMode"] = .string($0) })
  }
}

#if !os(macOS)
  struct DNSMobilePage: View {
    @StateObject private var draft = DNSDraft()
    var body: some View { DNSSettingsPage(form: draft) }
  }
#endif

struct DNSSettingsPage: View {
  @EnvironmentObject private var model: Member
  @ObservedObject var form: DNSDraft
  @State private var busy = false
  @State private var reset = false
  @State private var confirm = false
  @State private var failed = false
  @State private var applying = false

  var body: some View {
    ServicePage(spacing: 16) {
      if failed {
        Button(tr("重试")) { Task { await read() } }.fcAction(.secondary)
      } else if form.saved.isEmpty {
        ProgressView().frame(maxWidth: .infinity)
      } else {
        options
        servers
        if !form.issue.isEmpty { Text(form.issue).foregroundStyle(.red).serviceFocus() }
        if !form.message.isEmpty { Text(form.message).foregroundStyle(.secondary).serviceFocus() }
      }
    }
    .disabled(busy)
    .toolbar {
      ToolbarItem(placement: .primaryAction) {
        Button(tr("重置")) { reset = true }.disabled(busy || form.saved.isEmpty)
      }
    }
    .safeAreaInset(edge: .bottom) {
      if form.draft != form.saved {
        Button(applying ? tr("正在应用…") : tr("设置待生效 · 立即应用")) {
          if model.connected { confirm = true } else { Task { await apply() } }
        }.clientPrimaryAction(loading: applying).disabled(busy || model.connecting)
          .frame(maxWidth: ServiceStyle.size(728)).padding(16).frame(maxWidth: .infinity)
          .background(.regularMaterial)
      }
    }
    .alert(tr("应用 DNS 设置？"), isPresented: $confirm) {
      Button(tr("取消"), role: .cancel) {}
      Button(tr("立即应用")) { Task { await apply() } }
    } message: {
      Text(tr("将应用新的 DNS 设置，网络可能短暂中断。"))
    }
    .alert(tr("恢复默认 DNS 设置？"), isPresented: $reset) {
      Button(tr("取消"), role: .cancel) {}
      Button(tr("重置")) { Task { await read(defaults: true) } }
    }
    #if os(iOS)
      .navigationBarBackButtonHidden(applying)
    #endif
    .task { if form.saved.isEmpty { await read() } }
  }

  private var options: some View {
    ServiceGroup(title: tr("选项")) {
      VStack(spacing: ServiceStyle.size(10)) {
        toggle(tr("IPv6 流量"), tr("允许 VPN/TUN 接收并转发 IPv6 流量"), "public_outlined", "noIPv6")
        Divider()
        toggle(tr("覆写DNS"), tr("开启后将覆盖配置中的DNS选项"), "layers_outlined", "dnsDisabled")
        Divider()
        toggle("DNS IPv6", tr("允许 DNS 返回 IPv6（AAAA）解析结果"), "language_outlined", "noAAAA")
          .disabled(!form.overriding)
        HStack(spacing: ServiceStyle.size(16)) {
          ServiceIcon("route_outlined")
          Text(tr("DNS模式")).serviceFont(16)
          Spacer(minLength: 0)
          Picker(tr("DNS模式"), selection: form.mode) {
            Text(verbatim: "fake-ip").tag("fake-ip")
            Text(verbatim: "redir-host").tag("redir-host")
          }.labelsHidden().fixedSize()
        }.frame(minHeight: ServiceStyle.size(44)).disabled(!form.overriding)
      }.serviceCard()
    }
  }
  private func toggle(_ title: String, _ hint: String, _ icon: String, _ key: String) -> some View {
    Toggle(isOn: form.positive(key)) {
      HStack(spacing: ServiceStyle.size(16)) {
        ServiceIcon(icon)
        VStack(alignment: .leading, spacing: 4) {
          Text(verbatim: title).serviceFont(16)
          Text(verbatim: hint).serviceFont(12).foregroundStyle(.secondary).fixedSize(
            horizontal: false, vertical: true)
        }.frame(maxWidth: .infinity, alignment: .leading)
      }
    }.frame(minHeight: ServiceStyle.size(44)).accessibilityLabel(title).accessibilityHint(hint)
      #if os(tvOS)
        .toggleStyle(TVServiceToggle())
      #elseif os(macOS)
        .toggleStyle(.switch)
      #endif
  }
  private var servers: some View {
    ServiceGroup(title: tr("服务器")) {
      VStack(spacing: 0) {
        ForEach(DNSGroup.allCases) { group in
          if group != .dns { Divider() }
          let item = ServiceItem(
            icon: "storage_outlined", title: group.title, subtitle: form.summary(group),
            tint: .primary)
          #if os(macOS)
            Button {
              model.visit(.resolver(group))
            } label: {
              item
            }.serviceLink()
          #else
            NavigationLink {
              DNSAddressPage(group: group, form: form)
            } label: {
              item
            }.serviceLink()
          #endif
        }
      }.padding(.horizontal, ServiceStyle.size(10)).serviceCard(6)
    }.disabled(!form.overriding)
  }
  private func read(defaults: Bool = false) async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    let session = model.sessionGeneration
    do {
      let prefs = try await model.api.call("dnsPreferences", ["defaults": .bool(defaults)])
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      if !defaults { form.saved = prefs.fields }
      form.draft = prefs.fields
      form.issue = ""
      form.message = ""
      failed = false
    } catch {
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      failed = form.saved.isEmpty
      model.handle(error)
    }
  }

  private func apply() async {
    guard !busy, !model.connecting, form.draft != form.saved else { return }
    let session = model.sessionGeneration
    busy = true
    applying = true
    form.message = ""
    form.issue = ""
    defer {
      busy = false
      applying = false
    }
    do {
      var input = form.draft
      input["action"] = "dns"
      let check = try await model.api.call("checkResolvers", input)
      guard session == model.sessionGeneration else { return }
      if !check["ok"].flag {
        let name = DNSGroup(rawValue: check["field"].string)?.title ?? "DNS"
        form.issue =
          name + " · " + tr("第 {0} 行地址无效。", check["index"].int) + " " + tr(check["reason"].string)
        return
      }
      let (_, issue) = try await model.installToolSettings(input)
      guard session == model.sessionGeneration else { return }
      if let issue {
        form.issue = issue
        return
      }
      form.saved = form.draft
      if model.connected { await model.applyToolChanges() }
      guard session == model.sessionGeneration else { return }
      form.message = model.connected ? tr("DNS 设置已应用") : serviceText("已保存，下次连接时生效")
    } catch { if session == model.sessionGeneration { model.handle(error) } }
  }
}

struct DNSAddressPage: View {
  let group: DNSGroup
  @ObservedObject var form: DNSDraft
  @EnvironmentObject private var model: Member
  @Environment(\.dismiss) private var dismiss
  @Environment(\.colorScheme) private var scheme
  @FocusState private var focused: Bool
  @State private var lines = ["", "", "", ""]
  @State private var text = ""
  @State private var issue = ""
  @State private var busy = false
  @State private var entered = false

  var body: some View {
    ServicePage {
      VStack(alignment: .leading, spacing: ServiceStyle.size(12)) {
        Text(tr("每行一个地址")).foregroundStyle(.secondary)
        #if os(tvOS)
          ForEach(lines.indices, id: \.self) { i in
            TextField(group.title, text: $lines[i]).autocorrectionDisabled()
              .textInputAutocapitalization(.never)
          }
        #else
          TextEditor(text: $text).focused($focused).serviceFont(16).frame(minHeight: 150)
            .padding(12).background(
              ServiceStyle.card(scheme), in: RoundedRectangle(cornerRadius: 14)
            )
            .overlay {
              RoundedRectangle(cornerRadius: 14).stroke(
                focused ? ServiceStyle.accent(scheme) : ServiceStyle.outline(scheme),
                lineWidth: focused ? 1.5 : 1)
            }
            .accessibilityLabel(group.title)
            #if os(iOS)
              .textInputAutocapitalization(.never).disableAutocorrection(true).keyboardType(.URL)
            #endif
        #endif
        if !issue.isEmpty { Text(issue).foregroundStyle(.red).serviceFocus() }
        Button(tr("保存")) { Task { await save() } }.clientPrimaryAction(loading: busy)
      }.frame(maxWidth: ServiceStyle.size(480)).frame(maxWidth: .infinity)
    }.navigationTitle(group.title).disabled(busy)
      #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
      #endif
      .onAppear {
        guard !entered else { return }
        let initial = form.addresses(group)
        text = initial.joined(separator: "\n")
        for i in lines.indices where i < initial.count { lines[i] = initial[i] }
        entered = true
      }.onDisappear { entered = false }
  }
  private func save() async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    let session = model.sessionGeneration
    #if os(tvOS)
      let raw = lines.joined(separator: "\n")
    #else
      let raw = text
    #endif
    let values = raw.components(separatedBy: .newlines).map {
      $0.trimmingCharacters(in: .whitespacesAndNewlines)
    }.filter { !$0.isEmpty }
    if let i = values.firstIndex(where: { $0.contains(",") }) {
      issue = tr("第 {0} 行地址无效。", i + 1)
      return
    }
    let servers = Value.string(values.joined(separator: ","))
    var request: Fields = [
      "dns": "1.1.1.1", "dnsMode": "fake-ip", "noIPv6": form.draft["noIPv6"] ?? false,
    ]
    request[group.id] = servers
    do {
      let check = try await model.api.call("checkResolvers", request)
      guard entered, session == model.sessionGeneration else { return }
      guard check["ok"].flag else {
        issue = tr("第 {0} 行地址无效。", check["index"].int) + " " + tr(check["reason"].string)
        return
      }
      form.draft[group.id] = servers
      #if os(macOS)
        model.back(from: .resolver(group))
      #else
        dismiss()
      #endif
    } catch { if entered, session == model.sessionGeneration { model.handle(error) } }
  }
}
