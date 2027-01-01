import SwiftUI

struct Root: View {
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @StateObject private var model = Member()
  @AppStorage("tools.theme") private var theme = "system"
  @AppStorage(InterfaceLanguage.key) private var language = "system"
  @Environment(\.scenePhase) private var phase
  @Environment(\.colorScheme) private var appearance

  private var closeButton: some View {
    Button {
      model.sheet = nil
    } label: {
      #if os(iOS)
        FCToolbarSymbol("xmark", side: 18).accessibilityLabel(tr("关闭"))
      #elseif os(tvOS)
        Image(systemName: "xmark").accessibilityLabel(tr("关闭"))
      #else
        Label(tr("关闭"), systemImage: "xmark")
      #endif
    }
  }

  private func titledSheet(_ page: Sheet) -> some View {
    SheetView(page: page)
      .navigationTitle(page.title)
      #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
      #endif
      #if os(iOS)
        .fcIconToolbar(placement: .navigationBarTrailing) { closeButton.buttonStyle(FCIconButton()) }
      #else
        .toolbar { ToolbarItem(placement: .confirmationAction) { closeButton } }
      #endif
  }

  @ViewBuilder private func sheetContent(_ page: Sheet) -> some View {
    #if os(macOS)
      if #available(macOS 13, *) {
        titledSheet(page)
      } else {
        VStack(spacing: 0) {
          HStack {
            Text(page.title).font(.headline)
            Spacer()
            closeButton.labelStyle(.iconOnly)
          }.padding()
          Divider()
          SheetView(page: page)
        }
      }
    #else
      titledSheet(page)
    #endif
  }

  @ViewBuilder private var configurationError: some View {
    Image(systemName: "wifi.exclamationmark").font(.largeTitle)
    Text(tr("暂时无法获取服务配置")).font(.title2)
    Text(tr("请检查网络和系统时间后重试。")).foregroundStyle(.secondary)
  }

  var body: some View {
    Group {
      if !model.ready {
        #if os(macOS) && !FCP_MAC_TUNNEL
          MacStartupStatus()
        #else
          ProgressView()
        #endif
      } else if model.missingConfiguration {
        ClientStatus {
          #if os(macOS) && !FCP_MAC_TUNNEL
            if model.keychainUnavailable {
              Image(systemName: "lock.trianglebadge.exclamationmark").font(.largeTitle)
              Text(tr("无法访问安全存储")).font(.title2)
              Text(tr("请确认登录钥匙串已解锁，再重试并处理系统授权提示。"))
                .foregroundStyle(.secondary)
            } else {
              configurationError
            }
          #else
            configurationError
          #endif
          Button(tr("重新获取")) {
            model.ready = false
            Task { await model.start() }
          }.clientPrimaryAction()
        }
      } else if model.update["required"].flag {
        RequiredUpdate()
      } else if !model.signedIn {
        #if os(iOS)
          NavigationContainer { SignIn() }
        #else
          SignIn()
        #endif
      } else if model.profile.fields.isEmpty {
        ClientStatus(spacing: 24) {
          Text(tr("暂时无法读取账户信息"))
          Button(tr("重试")) { Task { await model.reload() } }
            .fcAction(.secondary, size: .small)
          Button(tr("退出登录")) { Task { await model.logout() } }
            .fcAction(.destructive)
        }
      } else {
        MainTabs(language: language)
      }
    }
    #if !os(tvOS)
      .tint(Color.fastInk(in: appearance))
    #endif
    #if os(iOS)
      .animation(reduceMotion ? nil : .easeInOut(duration: 0.22), value: theme)
    #endif
    .environment(\.locale, InterfaceLanguage.appLocale)
    .onValueChange(language) { _, _ in
      Task { await model.syncNotices() }
    }
    .modifier(MemberFeedbackLayer(feedback: model.feedback, enabled: model.loginSheet == nil))
    .preferredColorScheme(theme == "dark" ? .dark : theme == "light" ? .light : nil)
    .environmentObject(model)
    .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    .task {
      #if os(macOS)
        MacDelegate.member = model
      #endif
      NoticeBridge.shared.attach(model)
      #if os(macOS) && !FCP_MAC_TUNNEL
        if !model.ready { await model.start() }
      #else
        await model.start()
      #endif
      #if DEBUG && (targetEnvironment(simulator) || os(macOS))
        if ProcessInfo.processInfo.arguments.contains("-FCPAcceptance") {
          await model.exercise()
        }
      #endif
      #if DEBUG && targetEnvironment(simulator)
        if ProcessInfo.processInfo.arguments.contains("-FCPSupportAcceptance") {
          await model.supportExercise()
        }
      #endif
      while !Task.isCancelled {
        do { try await Task.sleep(nanoseconds: 20_000_000_000) } catch { return }
        await model.health()
        if !model.missingConfiguration { await model.checkConfiguration(pulse: true) }
      }
    }
    .task(id: model.ready && model.signedIn && phase == .active) {
      if model.ready && model.signedIn && phase == .active { await NoticeBridge.shared.openPending() }
    }
    .task(id: model.signedIn && phase == .active ? model.unreadScope : "") {
      let scope = model.unreadScope
      guard !scope.isEmpty else { return }
      while !Task.isCancelled, model.signedIn, phase == .active, scope == model.unreadScope {
        model.api.reportPresence(true, scope: scope)
        do { try await Task.sleep(nanoseconds: 60_000_000_000) } catch { return }
      }
    }
    .task(id: model.signedIn && !model.missingConfiguration && phase == .active) {
      guard model.signedIn, !model.missingConfiguration, phase == .active else { return }
      await model.syncNotices()
      while !Task.isCancelled {
        do { try await Task.sleep(nanoseconds: 30_000_000_000) } catch { return }
        await model.syncNotices()
        await model.syncLines()
        await model.syncOffers()
      }
    }
    .task(id: model.signedIn && model.supportEnabled && phase == .active && model.sheet != .support) {
      guard model.signedIn, model.supportEnabled, phase == .active, model.sheet != .support else { return }
      // The conversation takes over the same event feed while its page is open.
      while !Task.isCancelled {
        await model.syncInbox()
        if !Task.isCancelled { await model.api.waitForChat(fallback: 3) }
      }
    }
    .onValueChange(phase) { previous, p in
      if previous == .active && p != .active && model.signedIn {
        model.api.reportPresence(false, scope: model.unreadScope)
      }
      if p == .active && model.ready {
        let returningSession = model.signedIn ? model.sessionGeneration : nil
        Task {
          if !model.missingConfiguration { await model.checkConfiguration() }
          guard let returningSession, returningSession == model.sessionGeneration else { return }
          await model.resumeAccount()
        }
      }
    }
    .alert(
      model.updateTitle,
      isPresented: Binding(
        get: {
          model.showingUpdate && !model.update.fields.isEmpty && !model.update["required"].flag
            && model.sheet == nil
        }, set: { model.showingUpdate = $0 })
    ) {
      #if os(macOS) && !FCP_MAC_TUNNEL
        DesktopUpdateButton(model: model)
      #else
        if let url = URL(string: model.update["artifact"]["url"].string) {
          SwiftUI.Link(tr("前往更新"), destination: url)
        }
      #endif
      if model.updatePolicy.fields.isEmpty || model.updatePolicy["ignore"].flag {
        Button(tr("忽略此版本")) { model.deferUpdate(ignore: true) }
      }
      Button(tr("稍后更新"), role: .cancel) { model.deferUpdate(ignore: false) }
    } message: {
      Text(model.updateDescription)
    }
    #if os(macOS) && !FCP_MAC_TUNNEL
      .disabled(model.installing)
      .overlay {
        if model.installing {
          ProgressView(tr("正在安装更新…")).padding(24).background(
            .regularMaterial, in: RoundedRectangle(cornerRadius: 16))
        }
      }
      .sheet(isPresented: $model.showDownload) {
        VerifiedInstaller(model: model)
      }
    #endif
    .alert(
      model.chosen + " · " + tr("连接失败"),
      isPresented: Binding(
        get: { model.failedGroup && model.sheet == nil && model.message == nil },
        set: { if !$0 { model.failedGroup = false } })
    ) {
      Button(tr("重试当前分组")) { Task { await model.toggle() } }
      if model.network["manual_only"].flag {
        Button(tr("选择线路")) { model.sheet = .lines }
      } else {
        Button(tr(FCBrand.auto)) { Task { await model.choose("", connect: true) } }
      }
      Button(tr("关闭"), role: .cancel) {}
    } message: {
      Text(
        model.selectionProblem == "group_empty"
          ? model.selectionMessage : tr("组内线路连接失败，未切换到其他地区。"))
    }
    #if os(iOS) || os(tvOS)
      .fullScreenCover(item: $model.loginSheet) { page in
        loginDestination(page)
      }
    #else
      .sheet(item: $model.loginSheet) { page in
        loginDestination(page)
      }
    #endif
    .alert(
      tr("快猫"),
      isPresented: Binding(
        get: { model.message != nil && model.loginSheet == nil }, set: { if !$0 { model.message = nil } }
      )
    ) {
      Button(tr("好")) { model.message = nil }
    } message: {
      Text(model.message ?? "")
    }
  }

  private func loginDestination(_ page: Sheet) -> some View {
    // SwiftUI can reuse the sheet host during a quick switch. Keep each
    // page's rows, navigation path and in-flight tasks scoped to its ID.
    NavigationContainer { sheetContent(page) }
      .id(page)
      #if !os(tvOS)
        .tint(Color.fastInk(in: appearance))
      #endif
      .modifier(MemberFeedbackLayer(feedback: model.feedback))
      #if os(macOS)
        .frame(minWidth: 480, idealWidth: 550, minHeight: 410, idealHeight: 565)
      #endif
      .environmentObject(model)
      .alert(
        tr("快猫"),
        isPresented: Binding(
          get: { model.message != nil }, set: { if !$0 { model.message = nil } })
      ) {
        Button(tr("好")) { model.message = nil }
      } message: {
        Text(model.message ?? "")
      }
  }
}

#if os(macOS) && !FCP_MAC_TUNNEL
  private struct MacStartupStatus: View {
    @EnvironmentObject private var model: Member
    @State private var waiting = false

    var body: some View {
      ClientStatus(spacing: 14) {
        if waiting {
          Image(systemName: "key.fill").font(.largeTitle).foregroundStyle(.secondary)
          Text(tr("正在等待钥匙串响应")).font(.title2)
          Text(tr("请查看 macOS 授权窗口，确认请求来自快猫。窗口可能在另一台显示器上。"))
            .foregroundStyle(.secondary)
            .multilineTextAlignment(.center)
            .frame(maxWidth: 350)
        } else {
          ProgressView(model.signedIn ? tr("正在获取账户…") : tr("正在读取服务配置…"))
        }
      }
      .task {
        // Most reads finish immediately. Avoid flashing an authorization message.
        while !Task.isCancelled {
          let pending = Vault.accessingKeychain
          do { try await Task.sleep(nanoseconds: 500_000_000) } catch { return }
          waiting = pending && Vault.accessingKeychain
        }
      }
    }
  }
#endif

struct ClientStatus<Content: View>: View {
  var spacing: CGFloat = 20
  @ViewBuilder var content: () -> Content

  var body: some View {
    #if os(iOS)
      Form {
        Section {
          VStack(spacing: spacing, content: content)
            .multilineTextAlignment(.center).frame(maxWidth: .infinity)
            .padding(.vertical, 16).buttonStyle(.borderless)
        }
      }
    #else
      ScrollView {
        VStack(spacing: spacing, content: content)
          .multilineTextAlignment(.center)
          .frame(maxWidth: .infinity)
          .padding(FCLayout.gap * 2)
          .background { FCPanelSurface() }
          .frame(maxWidth: panelWidth)
          .padding(FCLayout.gap)
          .frame(maxWidth: .infinity)
      }
    #endif
  }
}

struct SignIn: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @AppStorage(InterfaceLanguage.key) private var language = "system"
  @EnvironmentObject private var model: Member
  var register = false
  @State private var email = ""
  @State private var password = ""
  @State private var invite = ""
  @State private var registrationCode = ""
  @State private var sendingCode = false
  @State private var agreed = false
  @State private var legacyAvailable = false
  #if !os(tvOS)
    @AppStorage(RememberedLogin.preference) private var remember = false
    @State private var restored = false
    @State private var checkedKeychain = false

    private func restoreLogin() {
      guard !checkedKeychain, !register, !model.local, remember, email.isEmpty, password.isEmpty else { return }
      checkedKeychain = true
      do {
        if let saved = try RememberedLogin.load() {
          email = saved.email
          password = saved.password
          restored = true
        }
      } catch { model.handle(error) }
    }

    private var loginEmail: Binding<String> {
      Binding(get: { email }, set: { value in
        if restored && value != email {
          password = ""
          restored = false
        }
        email = value
      })
    }

  #endif
  #if os(iOS)
    @State private var passwordWidth: CGFloat = 0
    private var separatePasswordHint: Bool {
      guard register else { return false }
      guard typeSize < .xxLarge else { return true }
      guard passwordWidth > 0 else { return false }
      let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(typeSize))
      let font = UIFont.preferredFont(forTextStyle: .body, compatibleWith: traits)
      let width = (tr("密码至少 10 个字符") as NSString).size(withAttributes: [.font: font]).width
      return ceil(width) > passwordWidth
    }

    private var privacy: URL? { memberWebURL(model.remote["privacy"].string) }
    private var terms: URL? { memberWebURL(model.remote["terms"].string) }
    private var consentRequired: Bool { !agreed || privacy == nil || terms == nil }

    @ViewBuilder private var agreement: some View {
      if let privacy, let terms {
        HStack(spacing: 0) {
          Button {
            agreed.toggle()
          } label: {
            Image(systemName: agreed ? "checkmark.circle.fill" : "circle")
              .font(.title3).foregroundStyle(agreed ? Color.accentColor : .secondary)
              .frame(width: 44, height: 44).contentShape(Rectangle())
          }
          .buttonStyle(.plain)
          .accessibilityLabel(tr("我已阅读并同意"))
          .accessibilityAddTraits(agreed ? .isSelected : [])
          .accessibilityIdentifier("login.agree")
          Text(agreementText(privacy, terms)).font(.footnote)
            .fixedSize(horizontal: false, vertical: true)
        }.frame(maxWidth: .infinity, alignment: .leading)
      } else {
        Button(tr("重新获取")) { Task { await model.checkConfiguration() } }
          .fcAction(.secondary, size: .medium, loading: model.checking)
      }
    }

  #else
    private var consentRequired: Bool {
      !agreed || memberWebURL(model.remote["privacy"].string) == nil || memberWebURL(model.remote["terms"].string) == nil
    }
  #endif

  #if !os(tvOS)
    private func agreementText(_ privacy: URL, _ terms: URL) -> AttributedString {
      var policy = AttributedString(tr("隐私政策"))
      policy.link = privacy
      var conditions = AttributedString(tr("服务条款"))
      conditions.link = terms
      return AttributedString(tr("我已阅读并同意") + " ") + policy +
        AttributedString(" " + tr("和") + " ") + conditions
    }
  #endif

  var body: some View {
    #if os(iOS)
      Form {
        if !register {
          VStack(spacing: 10) {
            BrandLogo().frame(width: 72, height: 72).accessibilityHidden(true)
            Text(tr("快猫")).font(.largeTitle.bold())
            if model.local { Text(tr("本地演练")).foregroundStyle(.secondary) }
          }.frame(maxWidth: .infinity).padding(.vertical, 12).listRowBackground(Color.clear)
        }
        Section {
          Label {
            TextField(tr("邮箱"), text: loginEmail)
              .keyboardType(.emailAddress).textContentType(.username)
              .textInputAutocapitalization(.never).autocorrectionDisabled()
          } icon: {
            Image(systemName: "envelope")
          }
          Label {
            VStack(alignment: .leading, spacing: 6) {
              SecureField(tr("密码"), text: $password,
                prompt: Text(!register || separatePasswordHint ? tr("密码") : tr("密码至少 10 个字符")))
                .passwordPurpose(new: register)
                .frame(maxWidth: .infinity)
                .background(GeometryReader { proxy in
                  Color.clear.onAppear { passwordWidth = proxy.size.width }
                    .onValueChange(proxy.size.width) { _, width in passwordWidth = width }
                })
              if separatePasswordHint {
                Text(tr("密码至少 10 个字符")).font(.footnote).foregroundStyle(.secondary)
                  .fixedSize(horizontal: false, vertical: true)
              }
            }
          } icon: {
            Image(systemName: "lock")
          }
          registrationFields
        }
        Section {
          VStack(spacing: 0) {
            if !model.local {
              Button {
                remember.toggle()
                if !remember { model.forgetLogin() }
              } label: {
                HStack(spacing: 0) {
                  Image(systemName: remember ? "checkmark.circle.fill" : "circle")
                    .font(.title3).foregroundStyle(remember ? Color.accentColor : .secondary)
                    .frame(width: 44, height: 44)
                  Text(tr("记住账号和密码")).font(.footnote)
                }
                .frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
              }
              .buttonStyle(.plain).disabled(model.busy)
              .accessibilityAddTraits(remember ? .isSelected : [])
              .accessibilityIdentifier("login.remember")
            }
            agreement
            submitButton.padding(.top, 6)
          }.fcStandalone()
        }
        if !register {
          Section {
            FCButtonGroup {
              if model.remote["features"]["registration"].flag {
                Button(tr("注册账号")) { model.sheet = .signup }.fcAction(.secondary, size: .medium)
              }
              Button(tr("忘记密码")) { model.sheet = .recovery }.fcAction(.neutral, size: .medium)
            }
            .environment(\.fcGroupedGlass, true)
            .fcStandalone().disabled(model.busy)
          } footer: {
            MemberVersionLink()
          }
        }
      }
      .fcCardSpacing().id(language)
      .navigationBarTitleDisplayMode(.inline)
      .fcIconToolbar(placement: .navigationBarLeading) {
        if !register {
          let selector = Menu {
            Picker(tr("语言"), selection: $language) {
              Text(tr("跟随系统")).tag("system")
              Text("简体中文").tag("zh")
              Text("English").tag("en")
            }
          } label: {
            FCToolbarSymbol("globe").foregroundStyle(.primary)
              .frame(width: FCDesignTokens.touch, height: FCDesignTokens.touch)
              .modifier(FCIconSurface())
          }
          .tint(.primary).accessibilityLabel(tr("语言"))
          if #available(iOS 16, *) {
            selector.menuStyle(.button).buttonStyle(.plain)
          } else {
            selector
          }
        }
      }
      .fcIconToolbar(placement: .navigationBarTrailing) {
        if !register && model.supportEnabled {
          HStack(spacing: 0) { SupportShortcut() }.fixedSize()
        }
      }
      .onAppear { restoreLogin() }
      .onValueChange(model.loginRevision) { _, _ in
        if restored { password = ""; restored = false }
        agreed = false
      }
      .onValueChange(privacy) { _, _ in agreed = false }
      .onValueChange(terms) { _, _ in agreed = false }
    #else
      GeometryReader { viewport in
        ScrollView { form.frame(minHeight: viewport.size.height) }
          .onValueChange(model.remote["privacy"]) { _, _ in agreed = false }
          .onValueChange(model.remote["terms"]) { _, _ in agreed = false }
          #if os(macOS)
            .onAppear { restoreLogin() }
            .onValueChange(model.loginRevision) { _, _ in
              if restored { password = ""; restored = false }
              agreed = false
            }
          #endif
      }
    #endif
  }

  @ViewBuilder private var registrationFields: some View {
    if register {
      TextField(model.remote["invite_required"].flag ? tr("邀请码") : tr("邀请码（选填）"), text: $invite)
      if model.remote["verify_email"].flag {
        TextField(tr("六位验证码"), text: $registrationCode)
          #if os(iOS)
            .keyboardType(.numberPad).textContentType(.oneTimeCode)
          #endif
        Button(tr("发送验证码")) {
          Task {
            guard !sendingCode else { return }
            sendingCode = true
            defer { sendingCode = false }
            do {
              _ = try await model.api.call(
                "registerCode",
                ["email": .string(email.trimmingCharacters(in: .whitespacesAndNewlines))])
              model.feedback.show(tr("验证码已发送"))
            } catch { model.handle(error) }
          }
        }
        .fcAction(.secondary, size: .medium, loading: sendingCode)
        .disabled(email.isEmpty || model.busy || sendingCode)
      }
    }
  }
  @ViewBuilder private var submitButton: some View {
    Button {
      guard !consentRequired else { return }
      Task {
        await model.signIn(email, password, invite: register ? invite : nil, code: registrationCode)
      }
    } label: {
      #if os(iOS)
        Text(register ? tr("注册并登录") : tr("登录"))
      #else
        Text(model.busy ? tr("正在登录…") : register ? tr("注册并登录") : tr("登录")).frame(maxWidth: .infinity)
      #endif
    }
    .clientPrimaryAction(loading: model.busy, loadingTitle: tr("正在登录…")).disabled(
      consentRequired || !email.contains("@") || password.isEmpty || (register && password.count < 10) || model.busy || sendingCode)
      .task(id: model.remote["legacy_login"].flag) {
        legacyAvailable = !register && !model.local && model.remote["legacy_login"].flag && FCBoardUpgrade.available
      }
    if legacyAvailable && !register && !model.legacyUnavailable && model.remote["legacy_login"].flag {
      Button(tr("使用本机旧版账号登录")) {
        guard !consentRequired else { return }
        Task { await model.continueLegacyLogin() }
      }
      .fcAction(.secondary, size: .medium, fullWidth: true)
      .disabled(consentRequired || model.busy || sendingCode)
      .accessibilityIdentifier("login.legacy")
    }
  }

  #if !os(iOS)
    private var loginBrand: some View {
      VStack(spacing: 4) {
        #if os(tvOS)
          BrandLogo().frame(width: 112, height: 112).accessibilityHidden(true)
        #else
          BrandLogo().frame(width: 56, height: 56).accessibilityHidden(true)
        #endif
        Text(tr("快猫")).font(.title.bold())
        if model.local { Text(tr("本地演练")).foregroundStyle(.secondary) }
      }
    }

    private var loginLinks: some View {
      HStack(spacing: FCLayout.gap) {
        if let site = model.remote["sites"].items.first, let url = memberWebURL(site.string) {
          PublicPageLink(title: tr("官网"), url: url)
        }
        InterfaceLanguagePicker()
          #if os(macOS)
            .labelsHidden().fixedSize()
          #endif
        Spacer(minLength: 0)
        if model.supportEnabled { SupportShortcut() }
      }
    }

    private var loginOptions: some View {
      VStack(spacing: FCLayout.gap) {
        Button { model.sheet = .qr } label: {
          Label(tr("扫码登录"), systemImage: "qrcode")
        }.fcAction(.secondary, size: .medium, fullWidth: true).disabled(consentRequired)
        FCButtonGroup {
          if model.remote["features"]["registration"].flag {
            Button(tr("注册账号")) { model.sheet = .signup }
              .fcAction(.secondary, size: .medium, fullWidth: true)
          }
          Button(tr("忘记密码")) { model.sheet = .recovery }
            .fcAction(.neutral, size: .medium, fullWidth: true)
        }
        if let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String {
          Button { Task { await model.checkConfiguration(manual: true) } } label: {
            ClientVersionLabel(version: version)
          }
          #if os(macOS)
            .buttonStyle(.plain)
          #endif
          .accessibilityHint(tr("检查更新")).disabled(model.checking)
        }
      }
    }

    private var credentials: some View {
      Block {
        VStack(alignment: .leading, spacing: 8) {
          Label(tr("邮箱"), systemImage: "envelope").font(.subheadline).foregroundStyle(.secondary)
          #if os(tvOS) && targetEnvironment(simulator)
            TVLoginField(value: $email, label: tr("邮箱"), hint: "name@example.com", secure: false)
              .frame(height: 82)
          #else
            #if os(macOS)
              TextField(tr("邮箱"), text: loginEmail, prompt: Text(verbatim: "name@example.com"))
                .textContentType(.username)
            #else
              TextField(tr("邮箱"), text: $email, prompt: Text(verbatim: "name@example.com"))
                .textContentType(.username)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            #endif
          #endif
        }
        VStack(alignment: .leading, spacing: 8) {
          Label(tr("密码"), systemImage: "lock").font(.subheadline).foregroundStyle(.secondary)
          #if os(tvOS) && targetEnvironment(simulator)
            TVLoginField(
              value: $password, label: tr("密码"), hint: register ? tr("密码至少 10 个字符") : tr("密码"), secure: true,
              registering: register
            )
            .frame(height: 82)
          #else
            SecureField(tr("密码"), text: $password, prompt: Text(register ? tr("密码至少 10 个字符") : tr("密码"))).passwordPurpose(
              new: register)
          #endif
        }
        registrationFields
        #if os(macOS)
          if !register && !model.local {
            Toggle(tr("记住账号和密码"), isOn: $remember).toggleStyle(.checkbox)
              .onValueChange(remember) { _, enabled in if !enabled { model.forgetLogin() } }
          }
        #endif
        if memberWebURL(model.remote["privacy"].string) != nil && memberWebURL(model.remote["terms"].string) != nil {
          #if os(tvOS)
            Button { agreed.toggle() } label: {
              HStack(spacing: 14) {
                FCChoiceMark(selected: agreed)
                Text(tr("我已阅读并同意") + " " + tr("隐私政策") + " " + tr("和") + " " + tr("服务条款"))
                  .font(.callout).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
              }.frame(maxWidth: .infinity, alignment: .leading)
            }
            .accessibilityAddTraits(agreed ? .isSelected : [])
            .accessibilityIdentifier("login.agree")
            PolicyLinks()
          #else
            if let privacy = memberWebURL(model.remote["privacy"].string),
              let terms = memberWebURL(model.remote["terms"].string) {
              HStack(alignment: .firstTextBaseline, spacing: 6) {
                Toggle(tr("我已阅读并同意"), isOn: $agreed).toggleStyle(.checkbox).labelsHidden()
                  .accessibilityIdentifier("login.agree")
                Text(agreementText(privacy, terms)).font(.callout)
                  .fixedSize(horizontal: false, vertical: true)
              }
            }
          #endif
        } else {
          Button(tr("重新获取")) { Task { await model.checkConfiguration() } }
            .fcAction(.secondary, size: .medium, loading: model.checking)
        }
        submitButton
      }
      #if os(macOS)
        .textFieldStyle(.roundedBorder).controlSize(.large)
      #endif
    }

    private var form: some View {
      #if os(tvOS)
        VStack(spacing: 32) {
          if register {
            credentials.frame(maxWidth: panelWidth)
          } else {
            loginLinks.focusSection()
            HStack(spacing: 90) {
              VStack(spacing: 36) {
                loginBrand
                loginOptions
              }.frame(width: 600).focusSection()
              credentials.focusSection()
            }
          }
        }
        .frame(maxWidth: 1580).padding(32).frame(maxWidth: .infinity).id(language)
      #else
        VStack(spacing: FCLayout.gap) {
          if !register {
            loginLinks
            loginBrand
          }
          credentials
          if !register { loginOptions }
        }.frame(maxWidth: 460).padding(18).frame(maxWidth: .infinity).id(language)
      #endif
    }
  #endif
}
extension View {
  @ViewBuilder func passwordPurpose(new: Bool) -> some View {
    if #available(macOS 14, *) {
      textContentType(new ? .newPassword : .password)
    } else {
      // Do not ask AutoFill for the existing password in a new-password field.
      textContentType(new ? nil : .password)
    }
  }
}

#if os(tvOS)
  let panelWidth: CGFloat = 920
#else
  let panelWidth: CGFloat = 536
#endif

#if os(tvOS) && targetEnvironment(simulator)
  // Device Hub maps Return to Next/Done in the system keyboard. Keep
  // remote selections inside the editor until the user confirms.
  private struct TVLoginField: View {
    @Binding var value: String
    let label: String
    let hint: String
    let secure: Bool
    var registering = false
    @State private var editing = false
    @State private var draft = ""
    @State private var upper = false
    @State private var symbols = false
    @FocusState private var focus: Int?

    private func display(_ text: String) -> String {
      text.isEmpty ? hint : secure ? String(repeating: "•", count: min(text.count, 40)) : text
    }

    private var keys: [Character] {
      if symbols { return Array(##"!"#$%&'()*+,-./:;<=>?@[\]^_`{|}~"##) }
      let letters = "abcdefghijklmnopqrstuvwxyz"
      return Array((upper ? letters.uppercased() : letters) + "0123456789@._-")
    }

    var body: some View {
      Button {
        draft = value
        upper = false
        symbols = false
        editing = true
      } label: {
        Text(display(value)).lineLimit(1).truncationMode(.head)
          .frame(maxWidth: .infinity, alignment: .leading)
      }
      .accessibilityLabel(label)
      .fullScreenCover(isPresented: $editing, onDismiss: { draft = "" }) {
        VStack(spacing: 28) {
          Text(label).font(.title2.bold())
          Text(display(draft)).lineLimit(1).truncationMode(.head)
            .frame(maxWidth: .infinity, alignment: .leading).padding()
            .background(.secondary.opacity(0.16), in: RoundedRectangle(cornerRadius: 18))
          let chars = keys
          VStack(spacing: 20) {
            ForEach(0..<4, id: \.self) { row in
              HStack(spacing: 18) {
                ForEach(0..<10, id: \.self) { column in
                  let i = row * 10 + column
                  if i < chars.count {
                    Button {
                      draft.append(chars[i])
                    } label: {
                      Text(String(chars[i])).font(.title3.monospaced()).frame(width: 66)
                    }.focused($focus, equals: i)
                  }
                }
              }
            }
          }
          HStack(spacing: 22) {
            Button(upper ? "abc" : "ABC") {
              symbols = false
              upper.toggle()
            }
            Button(symbols ? "abc123" : "#+=") { symbols.toggle() }
            Button("␣") { draft.append(" ") }
            Button {
              if !draft.isEmpty { draft.removeLast() }
            } label: {
              Image(systemName: "delete.left")
            }
            Button(tr("取消")) { editing = false }
            Button(tr("确定")) {
              value = draft
              editing = false
            }.clientPrimaryAction()
          }
          if secure {
            SecureField(label, text: $draft).passwordPurpose(new: registering)
          } else {
            TextField(label, text: $draft).textContentType(.username)
              .textInputAutocapitalization(.never).autocorrectionDisabled()
          }
        }
        .frame(maxWidth: 1350)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(white: 0.105).ignoresSafeArea())
        .preferredColorScheme(.dark)
        .onAppear { focus = 0 }
        .onExitCommand { editing = false }
      }
    }
  }
#endif
