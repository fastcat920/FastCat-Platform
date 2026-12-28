import SwiftUI

#if os(macOS)
  import ServiceManagement
#endif

enum ToolPage: Hashable {
  case documents, noticeSettings
  case menu, dns, rules, status, lines, media, log, about
  #if !os(iOS)
    case theme, language, startup
  #endif

  var title: String {
    switch self {
    case .documents: tr("文档")
    case .noticeSettings: tr("通知偏好")
    case .menu: tr("工具设置")
    #if !os(iOS)
      case .theme: tr("主题")
      case .language: tr("语言")
      case .startup: tr("启动设置")
    #endif
    case .dns: tr("DNS 设置")
    case .rules: tr("自定义分流")
    case .status: tr("服务状态")
    case .lines: tr("网络连通性")
    case .media: tr("流媒体检测")
    case .log: tr("运行日志")
    case .about: tr("关于")
    }
  }
}

// macOS 12 uses the existing split view's detail column.
final class ToolNavigation: ObservableObject {
  @Published var stack: [ToolPage] = []
}

struct ToolLink: View {
  let page: ToolPage
  let icon: String
  var iconBackground: Color? = nil
  var value = ""
  #if os(macOS)
    @EnvironmentObject private var navigation: ToolNavigation
  #endif
  var body: some View {
    #if os(macOS)
      Action(title: page.title, icon: icon, value: value) { navigation.stack.append(page) }
        .frame(minHeight: 36)
    #elseif os(iOS)
      NavigationLink {
        ToolScreen(page: page)
      } label: {
        ToolValue(value: value) {
          if let iconBackground {
            SettingsLabel(title: page.title, symbol: icon, color: iconBackground)
          } else {
            Label(page.title, systemImage: icon)
          }
        }
      }

    #else
      NavigationLink {
        ToolScreen(page: page)
      } label: {
        HStack(spacing: 12) {
          Image(systemName: icon).frame(width: 26).foregroundStyle(Color.accentColor)
          Text(page.title)
          Spacer()
          if !value.isEmpty { Text(value).foregroundStyle(.secondary).font(.subheadline) }
          Image(systemName: "chevron.right").font(.footnote).foregroundStyle(.secondary)
        }.frame(minHeight: 44).contentShape(Rectangle())
      }
    #endif
  }
}

struct ToolScreen: View {
  let page: ToolPage
  @EnvironmentObject private var model: Member
  @AppStorage(InterfaceLanguage.key) private var language = "system"
  @AppStorage("tools.theme") private var theme = "system"
  @State private var prefs = Value.none
  @State private var failed = false
  @State private var busy = false
  #if os(macOS)
    @State private var login = false
  #endif
  #if !os(iOS)
    private var themes: [String] { [tr("跟随系统"), tr("浅色"), tr("深色")] }
    private var languages: [String] { [tr("跟随系统"), "简体中文", "English"] }

  #endif

  var body: some View {
    Group {
      switch page {
      case .documents: SheetView(page: .documents)
      case .noticeSettings: NotificationPreferences()
      case .dns, .rules:
        ToolNetworkEditor(page: page)
      case .status, .lines, .media, .log:
        ToolReport(page: page)
      default:
        ToolForm {
          switch page {
          case .menu: menu
          #if !os(iOS)
            case .language: choices(["system", "zh", "en"], languages, $language)
            case .theme: choices(["system", "light", "dark"], themes, $theme)
            case .startup: startup.task { await reload() }
          #endif
          case .about: about
          default: EmptyView()
          }
          if failed { Button(tr("重试")) { Task { await reload() } } }
        }
      }
    }.navigationTitle(page.title)
      #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
      #endif
      .task { if page == .menu { await reload() } }
  }

  private func reload() async {
    do {
      prefs = try await model.api.call("tools")
      failed = false
    } catch {
      if !Task.isCancelled {
        failed = true
        model.handle(error)
      }
    }
  }

  @ViewBuilder private var about: some View {
    #if os(iOS)
      PublicConfig(showLanguage: false, showLog: true)
    #else
      Block {
        Text("FastCat").font(.title2.bold())
        PublicConfig(showLanguage: false)
      }
      Block { ToolLink(page: .log, icon: "list.bullet.rectangle") }
    #endif
  }

  @ViewBuilder private var toolDivider: some View {
    #if !os(iOS)
      Divider()
    #endif
  }

  private var applicationSettings: some View {
    #if os(iOS)
      ToolSection(title: tr("应用"), note: tr("下次启动应用时，使用上次选择的线路自动连接。")) {
        Picker(selection: $language) {
          Text(tr("跟随系统")).tag("system")
          Text("简体中文").tag("zh")
          Text("English").tag("en")
        } label: {
          SettingsLabel(title: tr("语言"), symbol: "globe", color: .blue)
        }.pickerStyle(.menu)
        Picker(selection: $theme) {
          Text(tr("跟随系统")).tag("system")
          Text(tr("浅色")).tag("light")
          Text(tr("深色")).tag("dark")
        } label: {
          SettingsLabel(title: tr("主题"), symbol: "circle.lefthalf.filled", color: .indigo)
        }.pickerStyle(.menu)
        Toggle(isOn: autoConnect) {
          SettingsLabel(title: tr("启动设置"), symbol: "power", color: .green)
        }.disabled(prefs.fields.isEmpty || busy)
      }
    #else
      ToolSection(title: tr("应用")) {
        ToolLink(
          page: .language, icon: "globe",
          value: languages[["system", "zh", "en"].firstIndex(of: language) ?? 0])
        toolDivider
        ToolLink(
          page: .theme, icon: "circle.lefthalf.filled",
          value: themes[["system", "light", "dark"].firstIndex(of: theme) ?? 0])
        toolDivider
        ToolLink(
          page: .startup, icon: "power",
          value: prefs.fields.isEmpty ? "" : prefs["auto"].flag ? tr("已开启") : tr("已关闭"))
      }
    #endif
  }

  private var menu: some View {
    Group {
      applicationSettings
      ToolSection(title: tr("网络")) {
        ToolLink(
          page: .dns, icon: "network", iconBackground: .blue,
          value: prefs.fields.isEmpty
            ? "" : (prefs["dns"].string.isEmpty || prefs["dnsDisabled"].flag ? tr("自动") : tr("自定义"))
        )
        toolDivider
        ToolLink(
          page: .rules, icon: "arrow.triangle.branch", iconBackground: .purple,
          value: prefs.fields.isEmpty ? "" : String(prefs["rules"].items.count))
        toolDivider
        ToolLink(page: .status, icon: "checkmark.shield", iconBackground: .green)
        toolDivider
        ToolLink(page: .lines, icon: "waveform.path.ecg", iconBackground: .teal)
        toolDivider
        ToolLink(page: .media, icon: "play.tv", iconBackground: .pink)
      }
      ToolSection(title: tr("其他")) {
        ToolLink(page: .noticeSettings, icon: "bell.badge", iconBackground: .red)
        toolDivider
        ToolLink(
          page: .about, icon: "info.circle", iconBackground: .gray,
          value: model.update.fields.isEmpty
            ? model.remote["version"].string : tr("新版 {0}", model.update["version"].string))
      }
    }
  }

  private var autoConnect: Binding<Bool> {
    Binding(
      get: { prefs["auto"].flag },
      set: { value in
        guard !busy, !prefs.fields.isEmpty, value != prefs["auto"].flag else { return }
        busy = true
        Task {
          defer { busy = false }
          do {
            prefs = try await model.api.call(
              "toolChange", ["action": "auto", "auto": .bool(value)])
          } catch { model.handle(error) }
        }
      })
  }

  #if !os(iOS)
    private func choices(_ keys: [String], _ values: [String], _ choice: Binding<String>)
      -> some View
    {
      Block {
        ForEach(keys.indices, id: \.self) { i in
          if i > 0 { Divider() }
          Button {
            choice.wrappedValue = keys[i]
          } label: {
            HStack {
              Text(values[i])
              Spacer()
              if choice.wrappedValue == keys[i] { Image(systemName: "checkmark") }
            }.frame(minHeight: 44).contentShape(Rectangle())
          }.accessibilityAddTraits(choice.wrappedValue == keys[i] ? .isSelected : [])
        }
      }
    }

    private var startup: some View {
      ToolSection(note: tr("下次启动应用时，使用上次选择的线路自动连接。")) {
        #if os(macOS)
          if #available(macOS 13, *) {
            Toggle(
              tr("登录系统时启动"),
              isOn: Binding(
                get: { login },
                set: { flag in
                  do {
                    if flag {
                      try SMAppService.mainApp.register()
                    } else {
                      try SMAppService.mainApp.unregister()
                    }
                    login = SMAppService.mainApp.status == .enabled
                    if flag && !login { SMAppService.openSystemSettingsLoginItems() }
                  } catch { model.handle(error) }
                })
            ).onAppear { login = SMAppService.mainApp.status == .enabled }
          }
        #endif
        Toggle(tr("启动时自动连接"), isOn: autoConnect).disabled(prefs.fields.isEmpty || busy)
      }
    }
  #endif
}
