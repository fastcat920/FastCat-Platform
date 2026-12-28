import SwiftUI

struct DeviceManagement: View {
  @EnvironmentObject private var model: Member
  @State private var removing: Value?
  @State private var busy = false

  var body: some View {
    let devices = model.snapshot["devices"].items
    let limit = model.profile["devices"].int
    let others = devices.filter { !$0["current"].flag }.sorted {
      let a = $0["session_state"].string == "active"
      let b = $1["session_state"].string == "active"
      return a != b ? a : $0["last_seen"].int > $1["last_seen"].int
    }
    ToolForm {
      ToolSection(note: tr("退出登录仍占用名额，移除设备后释放。")) {
        VStack(alignment: .leading, spacing: 10) {
          HStack {
            Label(tr("设备名额"), systemImage: "rectangle.on.rectangle")
              .font(.headline)
            Spacer()
            Text(limit > 0 ? "\(devices.count) / \(limit)" : "\(devices.count)")
              .font(.headline.monospacedDigit())
          }
          if limit > 0 {
            ProgressView(value: Double(min(devices.count, limit)), total: Double(limit))
              .tint(devices.count >= limit ? .orange : .accentColor)
              .accessibilityHidden(true)
          }
        }.padding(.vertical, 6)
        #if os(iOS)
          NavigationLink {
            Scanner().navigationTitle(tr("扫码登录"))
          } label: {
            SettingsLabel(title: tr("扫码登录"), symbol: "qrcode.viewfinder", color: .indigo)
          }
        #endif
      }
      if let local = devices.first(where: { $0["current"].flag }) {
        ToolSection(title: tr("本机")) {
          DeviceRecord(device: local) {}
        }
      }
      if !others.isEmpty {
        ToolSection(title: tr("其他设备")) {
          ForEach(others, id: \.id) { device in
            #if !os(iOS)
              if device.id != others.first?.id { Divider() }
            #endif
            DeviceRecord(device: device) { removing = device }
              .disabled(busy || device.id.isEmpty)
          }
        }
      }
      if devices.isEmpty {
        Text(tr("暂无已登记设备")).foregroundStyle(.secondary)
      }
    }
    .task { await model.reload() }
    #if os(iOS)
      .refreshable { await model.reload() }
    #endif
    .alert(
      tr("移除这台设备？"),
      isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      presenting: removing
    ) { device in
      Button(tr("取消"), role: .cancel) {}
      Button(tr("移除"), role: .destructive) {
        guard !busy else { return }
        busy = true
        Task {
          defer { busy = false }
          do {
            _ = try await model.api.call("revoke", ["id": device["id"]])
            try await model.refresh()
          } catch { model.handle(error) }
        }
      }
    } message: { device in
      Text(tr("移除后，{0} 将退出登录并失去连接权限。", device.deviceTitle + " · #" + device.id.suffix(8)))
    }
  }
}

private extension Value {
  var deviceTitle: String { name.isEmpty ? tr("未知设备") : name }
}

private struct DeviceRecord: View {
  let device: Value
  let remove: () -> Void

  private var platform: (name: String, icon: String) {
    switch device["platform"].string {
    case "ios": return ("iOS", "iphone")
    case "android": return ("Android", "smartphone")
    case "macos": return ("macOS", "laptopcomputer")
    case "tvos": return ("tvOS", "tv")
    case "windows": return ("Windows", "desktopcomputer")
    case "linux": return ("Linux", "terminal")
    default: return (tr("未知平台"), "display")
    }
  }

  private var status: String {
    switch device["session_state"].string {
    case "active": return tr("登录有效")
    case "expired": return tr("登录已过期")
    case "signed_out": return tr("未登录")
    default: return device["current"].flag ? tr("登录有效") : tr("已登记")
    }
  }

  private var software: String {
    let version = device["version"].string
    let build = device["build"].int
    guard !version.isEmpty else { return platform.name }
    return platform.name + " · FastCat " + version + (build > 0 ? " (\(build))" : "")
  }

  private var activity: String {
    let seconds = device["last_seen"].int
    guard seconds > 0 else { return tr("暂无记录") }
    return Date(timeIntervalSince1970: Double(seconds)).formatted(date: .numeric, time: .shortened)
  }

  var body: some View {
    HStack(alignment: .top, spacing: 12) {
      Image(systemName: platform.icon)
        .font(.title3).foregroundStyle(Color.accentColor)
        .frame(width: 36, height: 36)
        .background(Color.accentColor.opacity(0.11), in: RoundedRectangle(cornerRadius: 10))
        .accessibilityHidden(true)
      VStack(alignment: .leading, spacing: 5) {
        Text(device.deviceTitle).font(.headline)
        Text(software).font(.subheadline).foregroundStyle(.secondary)
        Text(tr("最近活跃") + "  " + activity).font(.footnote).foregroundStyle(.secondary)
        HStack(spacing: 8) {
          HStack(spacing: 5) {
            Circle()
              .fill(device["session_state"].string == "active" || device["current"].flag
                ? Color.green : Color.secondary)
              .frame(width: 7, height: 7).accessibilityHidden(true)
            Text(status).fontWeight(.medium)
          }
          Text("#" + device.id.suffix(8)).font(.system(.caption, design: .monospaced)).foregroundStyle(.secondary)
        }.font(.caption)
      }
      .fixedSize(horizontal: false, vertical: true)
      .frame(maxWidth: .infinity, alignment: .leading)
      .accessibilityElement(children: .combine)
      if !device["current"].flag {
        Button(role: .destructive, action: remove) {
          #if os(iOS)
            Image(systemName: "trash").frame(width: 44, height: 44).contentShape(Rectangle())
          #else
            Label(tr("移除"), systemImage: "trash")
          #endif
        }
        .accessibilityLabel(tr("移除 {0}", device.deviceTitle))
        #if os(iOS)
          .buttonStyle(.borderless)
        #endif
      }
    }.padding(.vertical, 6)
  }
}
