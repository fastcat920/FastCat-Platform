import SwiftUI

#if os(macOS)
  import ServiceManagement
#endif

enum ToolPage: Hashable {
  case documents, noticeSettings, traffic
  case menu, dns, rules, status, lines, media, log, about
  #if !os(iOS)
    case theme, language, startup
  #endif

  var title: String {
    switch self {
    case .documents: tr("使用文档")
    case .traffic: tr("流量明细")
    case .noticeSettings: tr("通知偏好")
    case .menu: tr("工具设置")
    #if !os(iOS)
      case .theme: tr("主题")
      case .language: tr("语言")
      case .startup: tr("启动设置")
    #endif
    case .dns: tr("DNS")
    case .rules: tr("自定义分流")
    case .status: tr("服务状态")
    case .lines: tr("网络诊断")
    case .media: tr("流媒体与 AI 检测")
    case .log: tr("运行日志")
    case .about: tr("关于")
    }
  }
}

struct ToolLink: View {
  let page: ToolPage
  let icon: String
  var iconBackground: Color? = nil
  var value = ""
  @EnvironmentObject private var model: Member

  var body: some View {
    #if os(macOS)
      Action(title: page.title, icon: icon, iconBackground: iconBackground, value: value) {
        model.visit(.tool(page))
      }
    #elseif os(iOS)
      if #available(iOS 16, *) {
        NavigationLink(value: MemberPage.tool(page)) { row }
      } else {
        NavigationLink { ToolScreen(page: page) } label: { row }
      }
    #else
      NavigationLink(value: MemberPage.tool(page)) {
        HStack(spacing: 12) {
          ToolValue(value: value) {
            SettingsLabel(title: page.title, symbol: icon, color: iconBackground ?? .fast)
          }
          if value.isEmpty { Spacer(minLength: 0) }
          Image(systemName: "chevron.forward").font(.footnote.weight(.semibold))
            .foregroundStyle(.secondary).accessibilityHidden(true)
        }.frame(minHeight: FCLayout.menu - 32).contentShape(Rectangle())
      }
    #endif
  }

  #if os(iOS)
    private var row: some View {
      ToolValue(value: value) {
        if let iconBackground {
          SettingsLabel(title: page.title, symbol: icon, color: iconBackground)
        } else {
          Label(page.title, systemImage: icon)
        }
      }
    }
  #endif
}

struct ToolScreen: View {
  let page: ToolPage
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var scheme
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
      case .about: about
      case .traffic: TrafficHistory()
      case .documents: SheetView(page: .documents)
      case .noticeSettings: NotificationPreferences()
      case .dns:
        #if os(macOS)
          DNSSettingsPage(form:model.dnsDraft)
        #else
          DNSMobilePage()
        #endif
      case .rules:
        ToolNetworkEditor(page: page)
      case .log: ToolLog()
      case .status, .lines, .media:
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
          default: EmptyView()
          }
          if failed { Button(tr("重试")) { Task { await reload() } }.fcAction(.secondary, size: .small) }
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
      MemberAboutPage()
    #else
      ToolForm {
        VStack(spacing: 8) {
          BrandLogo().frame(width: 68, height: 68).frame(width: 80, height: 80)
            .background(scheme == .dark ? Color.white.opacity(0.80) : Color.fast.opacity(0.1), in: Circle())
            .accessibilityHidden(true)
          Text(tr("快猫")).font(.title.bold())
          let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
            ?? model.remote["version"].string
          if !version.isEmpty {
            Text(verbatim: "V" + version).font(.body.monospacedDigit()).foregroundStyle(.secondary)
          }
        }.frame(maxWidth: .infinity)
        Block(menu: true) {
          PublicConfig(showLanguage: false, aboutPage: true)
          toolDivider
          ToolLink(page: .log, icon: "doc.text", iconBackground: .indigo)
        }
        PolicyLinks()
        Text(verbatim: "© " + tr("快猫")).font(.caption).foregroundStyle(.secondary).frame(maxWidth: .infinity)
      }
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
          Label(tr("浅色"), systemImage: "sun.max").tag("light")
          Label(tr("深色"), systemImage: "moon").tag("dark")
        } label: {
          SettingsLabel(title: tr("主题"), symbol: "circle.lefthalf.filled", color: .indigo)
        }.pickerStyle(.menu)
        Toggle(isOn: autoConnect) {
          SettingsLabel(title: tr("启动设置"), symbol: "power", color: .green)
        }.disabled(prefs.fields.isEmpty || busy)
      }
    #else
      ToolSection(title: tr("应用"), menu: true) {
        ToolLink(
          page: .language, icon: "globe", iconBackground: .blue,
          value: languages[["system", "zh", "en"].firstIndex(of: language) ?? 0])
        toolDivider
        ToolLink(
          page: .theme, icon: "circle.lefthalf.filled", iconBackground: .indigo,
          value: themes[["system", "light", "dark"].firstIndex(of: theme) ?? 0])
        toolDivider
        ToolLink(
          page: .startup, icon: "power", iconBackground: .green,
          value: prefs.fields.isEmpty ? "" : prefs["auto"].flag ? tr("已开启") : tr("已关闭"))
      }
    #endif
  }

  private var menu: some View {
    Group {
      applicationSettings
      ToolSection(title: tr("网络"), menu: true) {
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
      ToolSection(title: tr("其他"), menu: true) {
        ToolLink(page: .noticeSettings, icon: "bell.badge", iconBackground: .red,
          value: model.pushOptIn ? tr("本机已开启") : tr("本机已关闭"))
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
      Block(menu: true) {
        ForEach(keys.indices, id: \.self) { i in
          if i > 0 { Divider() }
          Button {
            choice.wrappedValue = keys[i]
          } label: {
            HStack {
              Text(values[i])
              Spacer()
              if choice.wrappedValue == keys[i] { Image(systemName: "checkmark") }
            }
            #if os(macOS)
              .frame(minHeight: FCLayout.menu)
            #else
              .frame(minHeight: FCLayout.menu - 32)
            #endif
            .contentShape(Rectangle())
          }
          #if os(macOS)
            .buttonStyle(.plain)
          #endif
          .accessibilityAddTraits(choice.wrappedValue == keys[i] ? .isSelected : [])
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

func memberWebURL(_ value: String) -> URL? {
    guard let url = URL(string: value), let scheme = url.scheme?.lowercased(),
          ["https", "http"].contains(scheme), let host = url.host, !host.isEmpty else { return nil }
    return url
  }

#if os(iOS)
private struct MemberAboutPage: View {
  @Environment(\.colorScheme) private var scheme
  @EnvironmentObject private var model: Member

  private var version: String {
    Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
      ?? model.remote["version"].string
  }

  var body: some View {
    GeometryReader { area in
      ScrollView {
        VStack(spacing: 0) {
          BrandLogo().frame(width: 68, height: 68)
            .frame(width: 80, height: 80)
            .background(scheme == .dark ? Color.white.opacity(0.80) : Color.fast.opacity(0.1), in: Circle())
            .accessibilityHidden(true)
          Text(tr("快猫")).font(.title.bold()).padding(.top, 12)
          if !version.isEmpty {
            Text(verbatim: "V" + version).font(.body.monospacedDigit())
              .foregroundStyle(.secondary).padding(.top, 4)
          }
          actions.padding(.top, 24)
          Spacer(minLength: 24)
          footer
        }
        .padding(20).frame(maxWidth: 680)
        .frame(maxWidth: .infinity, minHeight: area.size.height)
      }
      .tint(scheme == .dark ? Color(red: 0.58, green: 0.73, blue: 1) : .fast)
      .background(Color(uiColor: .systemGroupedBackground).ignoresSafeArea())
    }
  }

  private var actions: some View {
    VStack(spacing: 0) {
      Button {
        Task { await model.checkConfiguration(manual: true) }
      } label: {
        row(tr("检查更新"), symbol: "arrow.down.circle") {
          if model.checking {
            ProgressView()
          } else if !model.update.fields.isEmpty {
            HStack(spacing: 6) {
              Circle().fill(.red).frame(width: 7, height: 7).accessibilityHidden(true)
              Text(tr("新版 {0}", model.update["version"].string))
                .font(.subheadline).foregroundStyle(.tint)
            }
          } else { chevron }
        }
      }.disabled(model.checking)
      Divider().padding(.leading, 36)
      NavigationLink {
        ToolScreen(page: .log)
      } label: {
        row(ToolPage.log.title, symbol: "doc.text") { chevron }
      }
    }
    .buttonStyle(.plain)
    .padding(.horizontal, 16).padding(.vertical, 4)
    .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 22))
  }

  private var chevron: some View {
    Image(systemName: "chevron.forward").font(.footnote.bold())
      .foregroundStyle(.tertiary).accessibilityHidden(true)
  }

  private func row<T: View>(_ title: String, symbol: String, @ViewBuilder trailing: () -> T) -> some View {
    HStack(spacing: 12) {
      Image(systemName: symbol).font(.title3).frame(width: 24).accessibilityHidden(true)
      Text(title).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
      Spacer(minLength: 0)
      trailing()
    }
    .padding(.vertical, 8).frame(minHeight: 52).contentShape(Rectangle())
  }

  private var footer: some View {
    let privacy = memberWebURL(model.remote["privacy"].string)
    let terms = memberWebURL(model.remote["terms"].string)
    return VStack(spacing: 4) {
      HStack(spacing: 12) {
        if let privacy { SwiftUI.Link(tr("隐私政策"), destination: privacy).frame(minHeight: 44) }
        if privacy != nil && terms != nil {
          Text("|").foregroundStyle(.secondary).accessibilityHidden(true)
        }
        if let terms { SwiftUI.Link(tr("服务条款"), destination: terms).frame(minHeight: 44) }
      }
      .fixedSize(horizontal: false, vertical: true)
      Text(verbatim: "© " + tr("快猫")).font(.caption).foregroundStyle(.secondary)
    }
    .font(.caption.weight(.semibold)).multilineTextAlignment(.center)
  }
}
#endif
