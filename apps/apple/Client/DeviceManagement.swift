import SwiftUI

struct DeviceManagement: View {
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var scheme
  @State private var removing: Value?
  @State private var expanded = false
  @State private var busy = false

  var body: some View {
    let all = model.snapshot["devices"].items
    let devices = all.filter { !$0.isRemovedDevice }.sorted(by: deviceOrder)
    let removed = (model.snapshot["removed_devices"].items + all.filter(\.isRemovedDevice))
      .sorted { $0["removed_at"].int > $1["removed_at"].int }
    let limit = model.profile["devices"].int
    ServicePage(spacing: 0) {
      HStack(spacing: ServiceStyle.size(12)) {
        let accent = ServiceStyle.accent(scheme)
        ServiceIcon("devices_outlined").foregroundStyle(accent)
          .frame(width: ServiceStyle.size(44), height: ServiceStyle.size(44))
          .background(
            accent.opacity(0.1), in: RoundedRectangle(cornerRadius: ServiceStyle.size(12)))
        VStack(alignment: .leading, spacing: 4) {
          Text(serviceText("当前设备")).serviceFont(16, .semibold)
          Text(tr("活跃 {0} 台 · 限额 {1}", devices.count, limit > 0 ? String(limit) : tr("无限制")))
            .serviceFont(12)
          Text(tr("离线超过30天的设备会被自动移除")).serviceFont(12).foregroundStyle(.secondary).padding(.top, 2)
        }.fixedSize(horizontal: false, vertical: true)
      }.serviceCard().serviceFocus().padding(.bottom, ServiceStyle.size(16))
      if devices.isEmpty && removed.isEmpty {
        VStack(spacing: 12) {
          ServiceIcon("devices_other_outlined", size: 64).foregroundStyle(.secondary)
          Text(tr("暂无设备记录")).serviceFont(16, .semibold)
          Text(tr("登录过的设备会显示在这里，方便你随时移除。")).serviceFont(14).foregroundStyle(.secondary)
        }.multilineTextAlignment(.center).frame(maxWidth: .infinity).padding(.top, 72)
          .serviceFocus()
      }
      ForEach(devices, id: \.id) { device in
        DeviceRecord(device: device, remove: { removing = device })
          .disabled(busy || device.id.isEmpty)
          .padding(.bottom, ServiceStyle.size(10))
      }
      if !removed.isEmpty {
        VStack(alignment: .leading, spacing: 12) {
          Button {
            expanded.toggle()
          } label: {
            HStack {
              VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                  ServiceIcon("history_outlined", size: 20).foregroundStyle(.secondary)
                  Text(tr("历史设备")).serviceFont(16, .semibold)
                  Text(verbatim: String(removed.count)).serviceFont(12)
                    .padding(.horizontal, 8).padding(.vertical, 3).background(
                      Color.secondary.opacity(0.12), in: Capsule())
                }
                Text(tr("仅保留 90 天内的移除记录，超期设备将自动清理")).serviceFont(12)
                  .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
              }
              Spacer(minLength: 0)
              ServiceIcon("chevron_right").foregroundStyle(.secondary).rotationEffect(
                .degrees(expanded ? 90 : 0))
            }.frame(minHeight: ServiceStyle.size(44)).contentShape(Rectangle())
          }.serviceLink().accessibilityValue(expanded ? tr("已展开") : tr("已收起"))
          if expanded {
            LazyVStack(spacing: ServiceStyle.size(10)) {
              ForEach(removed, id: \.id) { device in
                DeviceRecord(device: device, remove: nil).serviceFocus()
              }
            }
          }
        }.serviceCard(14).padding(.top, ServiceStyle.size(8))
      }
      if (devices + removed).contains(where: { $0["located_at"].int > 0 }) {
        Text("IP by DB-IP").serviceFont(12).foregroundStyle(.secondary)
          .frame(maxWidth: .infinity).padding(.top, 12)
      }
    }
    .task { await model.reload() }
    .serviceRefresh { await model.reload() }
    #if os(iOS)
      .toolbar {
        ToolbarItem(placement: .navigationBarTrailing) {
          NavigationLink {
            Scanner().navigationTitle(tr("扫一扫登录设备"))
          } label: {
            ServiceIcon("qr_code_scanner")
          }
          .accessibilityLabel(tr("扫一扫登录设备"))
        }
      }
    #endif
    .alert(
      tr("移除设备"),
      isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      presenting: removing
    ) { device in
      Button(tr("取消"), role: .cancel) {}
      Button(tr("移除"), role: .destructive) {
        guard !busy else { return }
        busy = true
        let generation = model.sessionGeneration
        Task {
          defer { busy = false }
          do {
            _ = try await model.api.call("revoke", ["id": device["id"]])
            guard generation == model.sessionGeneration else { return }
            if device["current"].flag {
              // The shared engine already erased this session after DELETE.
              model.clear()
            } else {
              try await model.refresh()
              model.feedback.show(tr("设备已移除"))
            }
          } catch { if generation == model.sessionGeneration { model.handle(error) } }
        }
      }
    } message: { device in
      Text(
        device["current"].flag
          ? tr("这台设备是当前登录设备，移除后会立即退出登录。") : tr("移除 \"{0}\"?", device.deviceTitle))
    }
  }
}

private func deviceOrder(_ lhs: Value, _ rhs: Value) -> Bool {
  func rank(_ item: Value) -> Int { item["current"].flag ? 0 : item.isOnlineDevice ? 1 : 2 }
  if rank(lhs) != rank(rhs) { return rank(lhs) < rank(rhs) }
  if lhs.lastContact.int != rhs.lastContact.int { return lhs.lastContact.int > rhs.lastContact.int }
  return lhs.id < rhs.id
}

extension Value {
  fileprivate var isRemovedDevice: Bool {
    self["state"].string == "removed"
      || ["expired", "signed_out"].contains(self["session_state"].string)
  }
  fileprivate var isOnlineDevice: Bool {
    self["state"].string == "online" || self["vpn_state"].string == "online"
  }
  fileprivate var lastContact: Value {
    self["last_online"].int > 0 ? self["last_online"] : self["last_seen"]
  }
  @MainActor fileprivate var deviceTitle: String {
    let display = name.trimmingCharacters(in: .whitespacesAndNewlines)
    #if os(iOS)
      if self["current"].flag {
        let local = UIDevice.current.name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !local.isEmpty && local != UIDevice.current.model { return local }
        if display.isEmpty || display.lowercased() == "ios" {
          return local.isEmpty ? UIDevice.current.model : local
        }
      }
    #endif
    if self["platform"].string.lowercased() == "ios"
      && (display.isEmpty || display.lowercased() == "ios")
    {
      return tr("苹果移动设备")
    }
    return display.isEmpty ? tr("未知设备") : display
  }
}

private struct DeviceRecord: View {
  let device: Value
  let remove: (() -> Void)?
  @Environment(\.colorScheme) private var scheme

  private var platform: String {
    let key = device["platform"].string
    return [
      "ios": "iOS", "android": "Android", "macos": "macOS", "tvos": "tvOS", "windows": "Windows",
      "linux": "Linux",
    ][key] ?? (key.isEmpty ? tr("未知") : key)
  }
  private var version: String {
    let build = device["build"].int
    let version = device["version"].string
    return version.isEmpty ? tr("未知版本") : version + (build > 0 ? " (\(build))" : "")
  }
  private var source: String {
    switch device["removed_by"].string {
    case "idle": tr("自动移除")
    case "expired": tr("登录过期")
    case "logout": tr("退出登录")
    case "member": tr("用户移除")
    case "admin": tr("管理员移除")
    case "account": tr("账号变更")
    default: ""
    }
  }

  var body: some View {
    let expired =
      device["session_state"].string == "expired" || device["removed_by"].string == "expired"
    let active = remove != nil
    let status =
      active ? device.isOnlineDevice ? tr("在线") : tr("离线占用") : expired ? tr("已过期") : tr("已移除")
    let tint: Color =
      active
      ? device.isOnlineDevice ? ServiceStyle.success(scheme) : ServiceStyle.warning(scheme)
      : expired ? ServiceStyle.accent(scheme) : ServiceStyle.error(scheme)
    VStack(alignment: .leading, spacing: ServiceStyle.size(4)) {
      HStack(spacing: 8) {
        Text(verbatim: device.deviceTitle).serviceFont(16, .semibold).fixedSize(
          horizontal: false, vertical: true
        )
        .frame(maxWidth: .infinity, alignment: .leading)
        ServicePill(text: status, color: tint).layoutPriority(1)
        if let remove {
          Button(role: .destructive, action: remove) {
            ServiceIcon("delete_outline").foregroundStyle(ServiceStyle.error(scheme))
              .frame(width: ServiceStyle.size(44), height: ServiceStyle.size(44)).contentShape(
                Rectangle())
          }.serviceLink().accessibilityLabel(tr("移除 {0}", device.deviceTitle))
            .accessibilityIdentifier(
              device["current"].flag ? "device.removeCurrent" : "device.removeOther")
        }
      }
      HStack(spacing: 8) {
        chip("phone_android_outlined", platform)
        chip("monitor_heart_outlined", version)
      }.padding(.top, 6)
      chip("schedule_outlined", tr("最后在线") + " " + device.lastContact.serviceDate).padding(
        .vertical, 4)
      info(tr("设备标识"), device.id)
      info(tr("系统版本"), device["os_version"].string)
      info(
        tr("归属地"),
        [device.localized("location"), device.localized("isp")].filter { !$0.isEmpty }.joined(
          separator: " · "))
      if device["removed_at"].int > 0 {
        info(serviceText("移除时间"), device["removed_at"].serviceDate)
      }
      info(tr("移除来源"), source)
      if device["current"].flag {
        Text(serviceText("当前设备")).serviceFont(12, .semibold).foregroundStyle(
          ServiceStyle.accent(scheme)
        )
        .padding(.top, 4)
      }
    }.serviceCard(14)
  }
  private func chip(_ icon: String, _ value: String) -> some View {
    HStack(spacing: 6) {
      ServiceIcon(icon, size: 14).foregroundStyle(.secondary)
      Text(verbatim: value).serviceFont(12).fixedSize(horizontal: false, vertical: true)
    }.padding(.horizontal, 10).padding(.vertical, 8)
      .background(Color.secondary.opacity(0.09), in: RoundedRectangle(cornerRadius: 10))
  }
  @ViewBuilder private func info(_ key: String, _ value: String) -> some View {
    if !value.isEmpty {
      Text(verbatim: key + ": " + value).serviceFont(12).foregroundStyle(.secondary).fixedSize(
        horizontal: false, vertical: true
      )
      #if !os(tvOS)
        .textSelection(.enabled)
      #endif
    }
  }
}
