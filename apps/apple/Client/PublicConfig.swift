import SwiftUI

struct PublicConfig: View {
  var showLanguage = true
  var aboutPage = false
  @EnvironmentObject private var model: Member
  var body: some View {
    #if os(iOS)
      if showLanguage { Section { InterfaceLanguagePicker() } }
      Section {
        ToolValue(value: "\(model.remote["version"].string) (\(model.remote["build"].int))") {
          Text(tr("快猫"))
        }
        Button {
          Task { await model.checkConfiguration(manual: true) }
        } label: {
          if !model.update.fields.isEmpty {
            Text(tr("检查更新") + " · " + tr("新版 {0}", model.update["version"].string))
          } else {
            Text(tr("检查更新"))
          }
        }.fcAction(.secondary, size: .medium, loading: model.checking)
      }
      Section {
        if let site = model.remote["sites"].items.first, let url = URL(string: site.string) {
          SwiftUI.Link(tr("官网"), destination: url)
        }
        if let url = URL(string: model.remote["privacy"].string) {
          SwiftUI.Link(tr("隐私政策"), destination: url)
        }
        if let url = URL(string: model.remote["terms"].string) {
          SwiftUI.Link(tr("服务条款"), destination: url)
        }
      }
    #else
      if showLanguage { InterfaceLanguagePicker() }
      Button {
        Task { await model.checkConfiguration(manual: true) }
      } label: {
        HStack(spacing: FCLayout.gap) {
          SettingsLabel(title: tr("检查更新"), symbol: "arrow.down.circle", color: .blue)
          Spacer(minLength: 0)
          if model.checking {
            ProgressView()
          } else if !model.update.fields.isEmpty {
            Circle().fill(.red).frame(width: 8, height: 8)
            Text(tr("新版 {0}", model.update["version"].string)).font(.subheadline)
          } else {
            Image(systemName: "chevron.forward").font(.footnote).foregroundStyle(.secondary)
          }
        }.frame(minHeight: FCLayout.menu).contentShape(Rectangle())
      }.disabled(model.checking)
        #if os(macOS)
          .buttonStyle(.plain)
        #endif
      #if os(macOS) && !FCP_MAC_TUNNEL
        DesktopUpdateSettings()
      #endif
    #endif
  }
}

#if !os(iOS)
  /// Only public panel links are represented here. A TV can hand them off to
  /// a phone without requiring a browser or transferring any session state.
  struct PublicPageLink: View {
    let title: String
    let url: URL
    #if os(tvOS)
      @State private var presented = false
    #endif

    var body: some View {
      #if os(tvOS)
        Button(title) { presented = true }
          .fcAction(.secondary, size: .small)
          .fullScreenCover(isPresented: $presented) {
            VStack(spacing: FCLayout.gap) {
              Text(title).font(.title2.bold())
              if let image = paymentImage(url) {
                Image(decorative: image, scale: 1).interpolation(.none).resizable()
                  .frame(width: 340, height: 340).padding(46)
                  .background(Color.white, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
              }
              Text(verbatim: url.absoluteString).font(.callout).multilineTextAlignment(.center)
                .frame(maxWidth: 1100).lineLimit(3).truncationMode(.middle)
              Button(tr("关闭")) { presented = false }.fcAction(.neutral, size: .medium)
            }.onExitCommand { presented = false }
          }
      #else
        SwiftUI.Link(title, destination: url)
      #endif
    }
  }

  struct PolicyLinks: View {
    @EnvironmentObject private var model: Member
    var body: some View {
      HStack(spacing: FCLayout.gap) {
        if let url = memberWebURL(model.remote["privacy"].string) {
          PublicPageLink(title: tr("隐私政策"), url: url)
        }
        if let url = memberWebURL(model.remote["terms"].string) {
          PublicPageLink(title: tr("服务条款"), url: url)
        }
      }.font(.footnote.weight(.semibold)).frame(maxWidth: .infinity)
    }
  }
#endif

struct RequiredUpdate: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    ClientStatus {
      Image(systemName: "arrow.down.app").font(.largeTitle)
      Text(model.updatePolicy["title"].string.isEmpty ? tr("请更新快猫") : model.updateTitle).font(
        .title)
      Text(model.updateDescription)
      #if os(macOS) && !FCP_MAC_TUNNEL
        DesktopUpdateButton(model: model).clientPrimaryAction()
      #else
        if let url = URL(string: model.update["artifact"]["url"].string) {
          SwiftUI.Link(tr("前往更新"), destination: url).clientPrimaryAction()
        }
      #endif
      Button(tr("重新检查")) { Task { await model.checkConfiguration(manual: true) } }
        .fcAction(.secondary, size: .medium, loading: model.checking).disabled(model.checking)
      if model.connected { Button(tr("断开连接")) { Task { await model.toggle() } }.fcAction(.neutral, size: .medium) }
      if model.signedIn { Button(tr("退出登录")) { Task { await model.logout() } }.fcAction(.destructive, size: .medium) }
    }
    #if !os(iOS)
      .padding(24)
    #endif
  }
}

#if os(macOS) && !FCP_MAC_TUNNEL
  import AppKit
  struct VerifiedInstaller: View {
    @ObservedObject var model: Member
    @State private var expected: Fields = [:]
    @State private var version = ""
    @State private var total = 0
    @State private var received = 0
    @State private var attempt = 0
    @State private var ready = false
    @State private var closing = false
    @State private var failure = ""
    @State private var changed = false
    var body: some View {
      VStack(alignment: .leading, spacing: 16) {
        Label(tr("快猫") + " " + version, systemImage: "arrow.down.app").font(.title2)
        if !failure.isEmpty {
          Text(failure).foregroundColor(.secondary)
        } else if ready {
          Label(tr("已验证安装包"), systemImage: "checkmark.shield").foregroundColor(.green)
          if model.update["installation"].string != "verified" {
            Text(tr("安装包已校验。打开文件夹后，请按系统提示安装。")).foregroundStyle(.secondary)
          } else if model.connected {
            Text(tr("安装时将短暂断开连接。")).foregroundStyle(.secondary)
          }
        } else {
          ProgressView(value: Double(received), total: Double(max(1, total)))
          Text(
            received >= total && total > 0
              ? tr("正在校验安装包") : tr("正在下载 {0}%", received * 100 / max(1, total))
          )
          .font(.callout).monospacedDigit().foregroundColor(.secondary)
        }
        HStack {
          Spacer()
          Button(!ready && failure.isEmpty ? tr("取消下载") : tr("关闭")) {
            Task { await finish() }
          }.keyboardShortcut(.cancelAction).fcAction(.neutral, size: .medium)
          if !ready && failure.isEmpty && !model.update["required"].flag {
            Button(tr("在后台继续")) {
              closing = true
              model.foregroundInstall = nil
              model.showDownload = false
            }.fcAction(.secondary, size: .medium)
          }
          if ready {
            Button(tr("打开安装包所在文件夹")) { Task { await reveal() } }
              .fcAction(.secondary, size: .medium)
            #if canImport(Sparkle)
              if model.update["installation"].string == "verified" {
                Button(tr("安装并重启")) {
                  Task { await model.installer.install(model, request: expected, silent: false) }
                }.fcAction(.primary, size: .medium, loading: model.installing)
                  .disabled(model.connecting || model.installing)
              }
            #endif
          } else if !failure.isEmpty && !changed {
            Button(tr("重新下载")) { attempt += 1 }
              .fcAction(.primary, size: .medium)
          }
        }.disabled(closing)
      }.frame(minWidth: 380, idealWidth: 440, alignment: .leading).padding(24)
        .interactiveDismissDisabled()
        .task(id: attempt) { await run() }
    }
    private func reason(_ p: Value) -> String {
      switch p["reason"].string {
      case "size", "digest": return tr("文件校验失败，请重新下载。")
      case "certificate": return tr("下载服务的证书无效。")
      case "storage": return tr("无法保存安装包，请检查可用空间。")
      case "http": return tr("下载失败 · HTTP {0}", p["http"].int)
      default: return tr("下载失败，请检查网络后重试。")
      }
    }
    private func run() async {
      if expected.isEmpty {
        expected = ["revision": model.remote["update_revision"], "build": model.update["build"]]
        version = model.update["version"].string
        model.backgroundBuild = model.update["build"].int
      }
      ready = false
      failure = ""
      do {
        var p = try await model.api.call("updateStart", expected)
        while !Task.isCancelled && !closing {
          total = p["total"].int
          received = p["received"].int
          switch p["state"].string {
          case "ready":
            ready = true
            model.downloadedBuild = expected["build"]?.int ?? 0
            #if canImport(Sparkle)
              if let consent = model.foregroundInstall, model.showDownload, NSApp.isActive,
                consent["build"]?.int == expected["build"]?.int,
                consent["revision"]?.int == expected["revision"]?.int, !model.connecting
              {
                model.foregroundInstall = nil
                Task { await model.installer.install(model, request: consent, silent: false) }
              }
            #endif
            return
          case "downloading":
            try await Task.sleep(nanoseconds: 450_000_000)
            if Task.isCancelled || closing { return }
            p = try await model.api.call("updateState", expected)
          default:
            model.foregroundInstall = nil
            failure = reason(p)
            return
          }
        }
      } catch {
        guard !Task.isCancelled else { return }
        model.foregroundInstall = nil
        failure = error.localizedDescription
        changed = (error as? Failure)?.code == "update_changed"
      }
    }
    private func finish() async {
      model.foregroundInstall = nil
      closing = true
      if !ready { _ = try? await model.api.call("updateCancel", expected) }
      model.showDownload = false
      if changed { await model.checkConfiguration() }
    }
    private func reveal() async {
      closing = true
      defer { closing = false }
      do {
        let p = try await model.api.call("updateReady", expected)
        let path = p["path"].string
        guard !path.isEmpty, p["state"].string == "ready" else { throw Failure("update_changed") }
        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
        model.showDownload = false
      } catch {
        ready = false
        failure = error.localizedDescription
        changed = (error as? Failure)?.code == "update_changed"
      }
    }
  }
#endif
