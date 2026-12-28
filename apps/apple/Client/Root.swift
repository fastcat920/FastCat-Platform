import SwiftUI

struct Root: View {
  @StateObject private var model = Member()
  @AppStorage("tools.theme") private var theme = "system"
  @AppStorage(InterfaceLanguage.key) private var language = "system"
  @Environment(\.scenePhase) private var phase
  @Environment(\.colorScheme) private var appearance

  private var closeButton: some View {
    Button {
      model.sheet = nil
    } label: {
      #if os(tvOS)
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
      .toolbar {
        #if os(iOS)
          ToolbarItem(placement: .navigationBarTrailing) { closeButton }
        #else
          ToolbarItem(placement: .confirmationAction) { closeButton }
        #endif
      }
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

  private var detailSheet: Binding<Sheet?> {
    #if os(tvOS)
      Binding(
        get: { model.sheet == .lines ? nil : model.sheet },
        set: { if model.sheet != .lines { model.sheet = $0 } })
    #else
      $model.sheet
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
        SignIn()
      } else if model.profile.fields.isEmpty {
        ClientStatus(spacing: 24) {
          Text(tr("暂时无法读取账户信息"))
          Button(tr("重试")) { Task { await model.reload() } }
          Button(tr("退出登录")) { Task { await model.logout() } }
        }
      } else {
        MainTabs(language: language)
      }
    }
    #if !os(tvOS)
      .tint(appearance == .dark ? Color(red: 173 / 255, green: 190 / 255, blue: 1) : .fast)
    #endif
    .preferredColorScheme(theme == "dark" ? .dark : theme == "light" ? .light : nil)
    .environmentObject(model)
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
      guard model.ready, model.signedIn, phase == .active else { return }
      await NoticeBridge.shared.openPending()
      await model.syncNotices()
      while !Task.isCancelled {
        do { try await Task.sleep(nanoseconds: 30_000_000_000) } catch { return }
        await model.syncLines()
        await model.syncOffers()
        await model.syncNotices()
      }
    }
    .task(id: model.signedIn && phase == .active && model.sheet != .support) {
      guard model.signedIn, phase == .active, model.sheet != .support else { return }
      while !Task.isCancelled {
        await model.syncInbox()
        do { try await Task.sleep(nanoseconds: 18_000_000_000) } catch { return }
      }
    }
    .onValueChange(phase) { _, p in
      if p == .active && model.ready {
        Task {
          if !model.missingConfiguration { await model.checkConfiguration() }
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
    #if os(tvOS)
      .fullScreenCover(
        isPresented: Binding(
          get: { model.sheet == .lines },
          set: { if !$0 && model.sheet == .lines { model.sheet = nil } })
      ) {
        ZStack {
          Color(white: appearance == .dark ? 0.105 : 0.94).ignoresSafeArea()
          RouteList()
        }
        .environmentObject(model)
        .onExitCommand { model.sheet = nil }
        .alert(
          "FastCat",
          isPresented: Binding(
            get: { model.message != nil }, set: { if !$0 { model.message = nil } })
        ) {
          Button(tr("好")) { model.message = nil }
        } message: {
          Text(model.message ?? "")
        }
      }
    #endif
    .sheet(item: detailSheet) { page in
      NavigationContainer { sheetContent(page) }
        #if os(macOS)
          .frame(minWidth: 480, idealWidth: 550, minHeight: 410, idealHeight: 565)
        #endif
        .environmentObject(model)
        .alert(
          "FastCat",
          isPresented: Binding(
            get: { model.message != nil }, set: { if !$0 { model.message = nil } })
        ) {
          Button(tr("好")) { model.message = nil }
        } message: {
          Text(model.message ?? "")
        }
    }
    .alert(
      "FastCat",
      isPresented: Binding(
        get: { model.message != nil && model.sheet == nil }, set: { if !$0 { model.message = nil } }
      )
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
          Text(tr("请查看 macOS 授权窗口，确认请求来自 FastCat。窗口可能在另一台显示器上。"))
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
      VStack(spacing: spacing, content: content)
    #endif
  }
}

struct SignIn: View {
  @AppStorage(InterfaceLanguage.key) private var language = "system"
  @EnvironmentObject private var model: Member
  var register = false
  @State private var email = ""
  @State private var password = ""
  @State private var invite = ""
  @State private var registrationCode = ""
  var body: some View {
    #if os(iOS)
      Form {
        if !register {
          VStack(spacing: 10) {
            BrandLogo().frame(width: 72, height: 72).accessibilityHidden(true)
            Text("FastCat").font(.largeTitle.bold())
            if model.local { Text(tr("本地演练")).foregroundStyle(.secondary) }
          }.frame(maxWidth: .infinity).padding(.vertical, 12).listRowBackground(Color.clear)
        }
        Section {
          Label {
            TextField(tr("邮箱"), text: $email)
              .keyboardType(.emailAddress).textContentType(.username)
              .textInputAutocapitalization(.never).autocorrectionDisabled()
          } icon: {
            Image(systemName: "envelope")
          }
          Label {
            SecureField(tr("密码"), text: $password, prompt: Text(tr("密码至少 10 个字符")))
              .passwordPurpose(new: register)
          } icon: {
            Image(systemName: "lock")
          }
          registrationFields
        }
        Section {
          submitButton.controlSize(.large)
            .listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
        }
        if !register {
          Section {
            if model.remote["features"]["registration"].flag {
              Button(tr("注册账号")) { model.sheet = .signup }
            }
            Button(tr("忘记密码")) { model.sheet = .recovery }
          }
          PublicConfig()
        }
      }.id(language)
    #else
      GeometryReader { viewport in
        ScrollView { form.frame(minHeight: viewport.size.height) }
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
            do {
              _ = try await model.api.call(
                "registerCode",
                ["email": .string(email.trimmingCharacters(in: .whitespacesAndNewlines))])
              model.message = tr("验证码已发送")
            } catch { model.handle(error) }
          }
        }.disabled(email.isEmpty || model.busy)
      }
    }
  }
  private var submitButton: some View {
    Button {
      Task {
        await model.signIn(email, password, invite: register ? invite : nil, code: registrationCode)
      }
    } label: {
      Text(model.busy ? tr("正在登录…") : register ? tr("注册并登录") : tr("登录")).frame(
        maxWidth: .infinity)
    }
    .clientPrimaryAction().disabled(
      !email.contains("@") || password.count < 10 || model.busy)
  }

  #if !os(iOS)
    private var form: some View {
      VStack(spacing: 16) {
        if !register {
          HStack(spacing: 12) {
            BrandLogo()
              .frame(width: 60, height: 60).accessibilityHidden(true)
            Text("FastCat").font(.largeTitle.bold())
          }.padding(.bottom, 8)
          if model.local { Text(tr("本地演练")).foregroundStyle(.secondary) }
        }
        VStack(alignment: .leading, spacing: 8) {
          Label(tr("邮箱"), systemImage: "envelope").font(.subheadline).foregroundStyle(.secondary)
          #if os(tvOS) && targetEnvironment(simulator)
            TVLoginField(value: $email, label: tr("邮箱"), hint: "name@example.com", secure: false)
              .frame(height: 82)
          #else
            TextField(tr("邮箱"), text: $email, prompt: Text("name@example.com")).textContentType(
              .username
            )
            #if !os(macOS)
              .textInputAutocapitalization(.never)
            #endif
            .autocorrectionDisabled()
          #endif
        }
        VStack(alignment: .leading, spacing: 8) {
          Label(tr("密码"), systemImage: "lock").font(.subheadline).foregroundStyle(.secondary)
          #if os(tvOS) && targetEnvironment(simulator)
            TVLoginField(
              value: $password, label: tr("密码"), hint: tr("密码至少 10 个字符"), secure: true,
              registering: register
            )
            .frame(height: 82)
          #else
            SecureField(tr("密码"), text: $password, prompt: Text(tr("密码至少 10 个字符"))).passwordPurpose(
              new: register)
          #endif
        }
        registrationFields
        submitButton
        if !register {
          #if !os(iOS)
            Button {
              model.sheet = .qr
            } label: {
              Label(tr("扫码登录"), systemImage: "qrcode").frame(maxWidth: .infinity)
            }.buttonStyle(.bordered)
          #endif
          HStack {
            if model.remote["features"]["registration"].flag {
              Button(tr("注册账号")) { model.sheet = .signup }
            }
            Spacer()
            Button(tr("忘记密码")) { model.sheet = .recovery }
          }
          #if !os(tvOS)
            .buttonStyle(.borderless)
          #endif
          Divider().padding(.vertical, 4)
          PublicConfig()
        }
      }
      #if !os(tvOS)
        .textFieldStyle(.roundedBorder).controlSize(.large)
        .frame(maxWidth: 396)
        .padding(22)
        .background(.background, in: RoundedRectangle(cornerRadius: 24))
        .overlay { RoundedRectangle(cornerRadius: 24).stroke(.secondary.opacity(0.18)) }
      #endif
      .id(language)
      .frame(maxWidth: panelWidth).padding(16).frame(maxWidth: .infinity)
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

extension Color {
  static let fast = Color(red: 40 / 255, green: 76 / 255, blue: 202 / 255)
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
