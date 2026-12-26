import SwiftUI

extension Member {
  var updateTitle: String {
    let name = updatePolicy["title"].string
    return name.isEmpty ? tr("发现新版本 {0}", update["version"].string) : name + " · " + update["version"].string
  }
  var updateDescription: String {
    var lines = [String]()
    if !update["required"].flag && updatePolicy["mode"].string == "recommended" { lines.append(tr("推荐更新")) }
    lines.append(update["notes"].string)
    #if os(macOS) && !FCP_MAC_TUNNEL
      lines.append(update["artifact"]["size"].bytes)
      let status = update["installation"].string
      #if canImport(Sparkle)
        if status == "verified", connected { lines.append(tr("安装时将短暂断开连接。")) }
      #endif
      if !status.isEmpty && status != "verified" {
        lines.append(Failure("update_" + status).localizedDescription)
        if status == "system" { lines.append(update["proof"]["minimum_os"].string) }
      }
    #endif
    return lines.filter { !$0.isEmpty }.joined(separator: "\n")
  }
}

#if os(macOS) && !FCP_MAC_TUNNEL
  import AppKit
  struct DesktopUpdateSettings: View {
    @AppStorage("updates.background") private var background = false
    @AppStorage("updates.idle") private var idle = false
    @AppStorage("updates.restore") private var restore = true
    var body: some View {
      DisclosureGroup(tr("更新设置")) {
        VStack(alignment: .leading, spacing: 10) {
          Toggle(tr("后台下载更新"), isOn: $background)
          Text(tr("后台下载可能使用当前网络的流量。")).foregroundStyle(.secondary)
          Toggle(tr("空闲且已断开连接时自动安装"), isOn: $idle).disabled(!background)
          Text(tr("仅自动安装经过签名验证且允许静默安装的更新。")).foregroundStyle(.secondary)
          Toggle(tr("更新后恢复原连接"), isOn: $restore)
        }.toggleStyle(.switch).frame(maxWidth: .infinity, alignment: .leading).padding(.top, 8).onValueChange(background) { _, value in if !value { idle = false } }
      }
    }
  }
  struct DesktopUpdateButton: View {
    @ObservedObject var model: Member
    var body: some View {
      let status = model.update["installation"].string
      if status.isEmpty || status == "verified" {
        #if canImport(Sparkle)
          if status == "verified" {
            Button(model.downloadedBuild == model.update["build"].int ? tr("安装并重启") : tr("下载并安装，重启应用")) {
              model.foregroundInstall = ["revision": model.remote["update_revision"], "build": model.update["build"]]
              model.showDownload = true
            }.disabled(model.connecting || model.installing)
          }
        #endif
        Button(model.downloadedBuild == model.update["build"].int ? tr("更新已下载") :
          status == "verified" ? tr("仅下载") : tr("下载更新")) {
          model.foregroundInstall = nil
          model.showDownload = true
        }
      } else if let url = URL(string: model.remote["sites"].items.first?.string ?? ""), url.scheme == "https" {
        SwiftUI.Link(tr("官网"), destination: url)
      }
    }
  }
  extension Member {
    var idleForInstall: Bool {
      let defaults = UserDefaults.standard
      return !pendingRestore && !NSApp.isActive && (MacDelegate.inactiveSince?.timeIntervalSinceNow ?? 0) <= -300
        && signedIn && !connected && !connecting && !recovering && sheet == nil && tab == 0
        && defaults.bool(forKey: "updates.background") && defaults.bool(forKey: "updates.idle")
    }
    func backgroundUpdate() async -> Bool {
      guard !pendingRestore && !showDownload && !installing else { return true }
      let policy = update["desktop"]
      let build = update["build"].int
      guard build > 0, update["installation"].string == "verified", remote["remind"].flag else { return false }
      let defaults = UserDefaults.standard
      let first = backgroundBuild != build
      if first && (!defaults.bool(forKey: "updates.background") || !policy["background"].flag) { return false }
      backgroundBuild = build
      let request = ["revision": remote["update_revision"], "build": update["build"]]
      guard let p = try? await api.call(first ? "updateStart" : "updateState", request),
        build == update["build"].int else { return false }
      if p["state"].string == "ready", downloadedBuild != build {
        downloadedBuild = build
        showedBuild = 0
      }
      #if canImport(Sparkle)
        if policy["mode"].string == "silent", policy["background"].flag,
          defaults.bool(forKey: "updates.idle"), !update["required"].flag, attemptedIdle != build, defaults.integer(forKey: "updates.failed") != build {
          if p["state"].string == "ready", idleForInstall {
            attemptedIdle = build
            await installer.install(self, request: request, silent: true)
            return true
          }
          return p["state"].string == "downloading" || p["state"].string == "ready" && !NSApp.isActive
        }
      #endif
      return false
    }
  }
#endif
