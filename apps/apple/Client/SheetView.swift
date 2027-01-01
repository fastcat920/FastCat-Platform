import SwiftUI

#if os(macOS)
  import AppKit
  import WebKit
  import UniformTypeIdentifiers
#else
  import UIKit
  #if os(iOS)
    import WebKit
  #endif
#endif

#if os(macOS)
  // A reader uses the same detail column and back action as the directory.
  // Identify it by document ID without hashing the HTML payload.
  struct GuideDestination: Hashable {
    let item: Value
    var title: String { tr("使用文档") }
    static func == (lhs: Self, rhs: Self) -> Bool { lhs.item.id == rhs.item.id }
    func hash(into hasher: inout Hasher) { hasher.combine(item.id) }
    @MainActor var reader: some View { GuideReader(item: item) }
  }
#endif

struct SheetView: View {
  let page: Sheet
  @EnvironmentObject private var model: Member
  @State private var rows = [Value]()
  @State private var loading = false
  @State private var failed = false
  var body: some View {
    Group {
      switch page {
      case .documents:
        GuideDirectory(guides:rows,loading:loading,failed:failed,reload:load)
          .task(id:page) { if rows.isEmpty {await load()} }
      case .orders: ServiceOrders()
      case .support:
        Conversation(
          api: model.api, takeDiagnostic: {
            defer { model.diagnosticDraft = "" }
            return model.signedIn && model.supportEnabled ? model.diagnosticDraft : ""
          }, refresh: { model.applyLines($0) }, failed: { model.handle($0) },
          onUnreadChange: { remaining in
            guard model.signedIn, model.sheet == .support else { return }
            let decreased = remaining < model.unread
            model.unread = remaining
            if decreased && model.noticeUnread > 0 { Task { await model.syncNotices() } }
          })
      case .signup: SignIn(register: true)
      case .qr: LoginCode()
      case .checkout: Checkout()
      case .inviteHistory: InviteHistory()
      case .recovery, .emailChange, .closure: AccountVerification(page: page)
      case .devices: DeviceManagement()
      case .notices: MessageCenter()
      case .article: AnnouncementView(id: model.selectedAnnouncement).id(model.selectedAnnouncement)
      case .giftHistory: GiftHistory()
      case .rewards: RewardHistory()
      case .password, .deposit, .transfer, .withdraw: Editor(page: page)
      #if !os(macOS)
        case .lines: RouteList()
      #endif
      default:
        ToolForm {
          switch page {
          case .account: AccountDetails()
          case .avatar: AvatarEditor()
          case .shop: Store()
          #if os(macOS)
            case .lines: RouteList()
          #endif
          case .wallet:
            ClientActionCard {
              VStack(alignment: .leading, spacing: 5) {
                Text(tr("可用余额")).foregroundStyle(.secondary)
                Text(model.wallet["balance"].price).font(.title.bold())
              }.padding(.vertical, 4)
              Button { model.sheet = .deposit } label: {
                Text(tr("充值"))
                  #if os(macOS)
                    .frame(maxWidth: .infinity)
                  #endif
              }.clientPrimaryAction()
                #if os(macOS)
                  .controlSize(.large)
                #endif
            }
            Action(title: tr("收支明细"), icon: "list.bullet") { model.sheet = .ledger }
          case .news: MarketingInbox()
          case .redeem: GiftRedemption()
          case .coupons: coupons
          case .ledger, .commission, .withdrawals: records
          default: EmptyView()
          }
        }.task(id: page) { await load() }
      }
    }
  }
  private func load() async {
    guard
      let op =
        ([
          Sheet.ledger: "history", .commission: "history", .documents: "content",
          .withdrawals: "withdrawals",
        ])[page]
    else { return }
    let session = model.sessionGeneration
    loading = true
    failed = false
    defer { loading = false }
    do {
      #if os(tvOS)
        let args: Fields = page == .documents ? ["guideNative": true, "english": .bool(InterfaceLanguage.usesEnglish)] : [:]
      #else
        let args: Fields = page == .documents ? ["guideReader": true, "english": .bool(InterfaceLanguage.usesEnglish)] : [:]
      #endif
      let list = try await model.api.call(op, args).items
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      if op == "history" {
        let pocket = page == .commission ? "commission" : "balance"
        rows = list.filter { $0["pocket"].string == pocket }
      } else {
        rows = page == .documents ? list.filter { $0["kind"].string == "guide" } : list
      }
    } catch {
      if !Task.isCancelled && session == model.sessionGeneration {
        failed = true
        model.handle(error)
      }
    }
  }
  @ViewBuilder private var records: some View {
    if loading {
      ProgressView().frame(maxWidth: .infinity)
    } else if failed {
      Button(tr("重试")) { Task { await load() } }
        .fcAction(.secondary, size: .small)
    } else if rows.isEmpty {
      Text(tr("暂无记录")).foregroundStyle(.secondary)
    } else {
      ForEach(Array(rows.enumerated()), id: \.offset) { _, item in
        switch page {
        case .withdrawals:
          Block {
            DetailRow(item["amount"].price, value: item["state"].status)
            Text(item["created"].date).foregroundStyle(.secondary)
          }
          #if os(tvOS)
            .tvReadingFocus()
          #endif
        default:
          Block {
            let pocket = item["pocket"].string == "commission" ? tr("佣金") : tr("余额")
            if item["event"].string == "change_return" {
              Text(tr("套餐变更差额退回")).foregroundStyle(.secondary)
            }
            DetailRow(pocket, value: item["change"].price)
            Text(tr("{0} · 结余 {1}", item["created"].date, item["after"].price)).foregroundStyle(
              .secondary)
          }
          #if os(tvOS)
            .tvReadingFocus()
          #endif
        }
      }
    }
  }
  @ViewBuilder private var coupons: some View {
    let all = model.snapshot["coupons"].items
    if all.isEmpty { Text(tr("暂无优惠券")).foregroundStyle(.secondary) }
    ForEach(all, id: \.id) { item in
      let s = item["state"].string
      let ready = s == "available"
      let d = item["discount"]
      ClientActionCard {
        HStack {
          Text(
            d["type"].string == "amount"
              ? d["value"].price : String(format: "−%g%%", Double(d["value"].int) / 100)
          ).font(.title.bold())
          Spacer()
          Text(s == "pending" ? tr("待生效") : item["state"].status).font(.subheadline)
        }
        .foregroundStyle(ready ? Color.accentColor : Color.secondary)
        Text(item["title"].string).font(.headline)
        if item["first_only"].flag { Text(tr("仅限首单")) }
        Text(tr("有效期至 {0}", item["until"].date)).foregroundStyle(.secondary)
        if item["minimum"].int > 0 {
          Text(tr("最低消费 {0}", item["minimum"].price)).font(.subheadline)
        }
        if ready { CouponDestinations(item: item) }
      }
      .opacity(ready || s == "pending" ? 1 : 0.55)
      #if os(tvOS)
        .tvReadingFocus(!ready)
      #endif
    }
  }
}

/// iOS Form already groups these rows. Other clients use the same card
/// and spacing as account details, leaving the submit action outside.
private struct AccountFields<Content: View>: View {
  @ViewBuilder var content: () -> Content
  var body: some View {
    #if os(iOS)
      content()
    #else
      Block(content: content)
        #if os(macOS)
          .textFieldStyle(.roundedBorder).controlSize(.large)
        #endif
    #endif
  }
}

struct Editor: View {
  @State private var confirming = false
  let page: Sheet
  @EnvironmentObject private var model: Member
  @State private var text = ""
  @State private var extra = ""
  @State private var key = UUID().uuidString
  @State private var saving = false
  private var amount: Int? {
    let raw = text.replacingOccurrences(of: ",", with: ".")
    guard raw.range(of: "^[0-9]{1,8}(\\.[0-9]{1,2})?$", options: .regularExpression) != nil,
      let value = Decimal(string: raw, locale: Locale(identifier: "en_US_POSIX")), value > 0
    else { return nil }
    return NSDecimalNumber(decimal: value * 100).intValue
  }
  private var allowed: Bool {
    switch page {
    case .password: !text.isEmpty && extra.count >= 10 && text != extra
    case .withdraw: amount != nil && !extra.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    default: amount != nil
    }
  }
  func submit() async {
    guard allowed, !saving else { return }
    saving = true
    defer { saving = false }
    do {
      var data: Fields = [:]
      switch page {
      case .deposit:
        model.shop(.none, deposit: amount ?? 0)
        return
      case .password: data = ["old": .string(text), "new": .string(extra)]
      case .transfer, .withdraw:
        if let amount { data = ["amount": .number(amount), "key": .string(key)] }
        if page == .withdraw {
          data["method"] = "manual"
          data["destination"] = .string(extra)
        }
      default: return
      }
      _ = try await model.api.call(page.rawValue, data)
      if page == .password {
        #if !os(tvOS)
          model.forgetLogin()
        #endif
        model.clear()
        model.message = tr("密码已更新，请重新登录。")
        return
      }
      if model.sheet == page { model.sheet = nil }
      await model.reload()
    } catch {
      if page == .password && (error as? Failure)?.code == "unauthorized" {
        model.message = tr("请检查当前密码")
      } else {
        model.handle(error)
      }
    }
  }
  var body: some View {
    ToolForm {
      AccountFields {
        if page == .password {
          SecureField(tr("当前密码"), text: $text).textContentType(.password)
          SecureField(tr("新密码（至少 10 个字符）"), text: $extra).passwordPurpose(new: true)
          Text(tr("更改后所有设备均需重新登录。")).font(.footnote).foregroundStyle(.secondary)
        } else {
          if page != .deposit {
            DetailRow(tr("可用佣金"), value: model.wallet["commission"].price)
          }
          TextField(tr("金额（元）"), text: $text)
            #if os(iOS)
              .keyboardType(.decimalPad)
            #endif
          if page == .withdraw {
            DetailRow(tr("提现方式"), value: tr("人工审核"))
            TextField(tr("收款账号"), text: $extra)
            Text(tr("请核对收款账号，提交后等待审核。")).font(.footnote).foregroundStyle(.secondary)
          }
        }
      }
      Button {
        if page == .transfer || page == .withdraw {
          confirming = true
        } else {
          Task { await submit() }
        }
      } label: {
        #if os(iOS)
          Text(page.title)
        #else
          Text(saving ? tr("正在提交…") : page.title).frame(maxWidth: .infinity)
        #endif
      }.clientPrimaryAction(loading: saving).disabled(!allowed)
    }
    .disabled(saving)
    .alert(page.title, isPresented: $confirming) {
      Button(tr("取消"), role: .cancel) {}
      Button(tr("确认")) { Task { await submit() } }
    } message: {
      let destination = page == .transfer ? tr("钱包余额") : extra
      Text(Value.number(amount ?? 0).price + " · " + destination)
    }
    .onValueChange(text) { _, _ in key = UUID().uuidString }
    .onValueChange(extra) { _, _ in key = UUID().uuidString }
  }
}

struct ProfilePicture: View {
  let encoded: String
  var side: CGFloat = 52
  private var avatar: Image? {
    guard !encoded.isEmpty, let bytes = Data(base64Encoded: encoded) else { return nil }
    #if os(macOS)
      guard let image = NSImage(data: bytes) else { return nil }
      return Image(nsImage: image)
    #else
      guard let image = UIImage(data: bytes) else { return nil }
      return Image(uiImage: image)
    #endif
  }
  var body: some View {
    Group {
      if let avatar {
        avatar.resizable().scaledToFill()
      } else {
        Image(systemName: "person.crop.circle.fill").resizable().foregroundStyle(.secondary)
      }
    }.frame(width: side, height: side).clipShape(Circle()).accessibilityHidden(true)
  }
}
private struct AvatarEditor: View {
  @EnvironmentObject private var model: Member
  @State private var draft: Data?
  private enum Change { case save, restore }
  @State private var change: Change?
  private var saving: Bool { change != nil }
  var body: some View {
    let current = model.profile["avatar"].string
    VStack(spacing: 16) {
      ProfilePicture(encoded: draft?.base64EncodedString() ?? current, side: 112)
      #if os(iOS)
        AttachmentPicker(title: tr("选择照片"), accepted: { draft = $0 }, failed: { model.handle($0) })
          .fcAction(.secondary, size: .medium)
      #elseif os(macOS)
        Button(tr("选择照片")) {
          let panel = NSOpenPanel()
          panel.allowedContentTypes = [.jpeg, .png]
          guard panel.runModal() == .OK, let url = panel.url else { return }
          guard let data = try? Data(contentsOf: url, options: .mappedIfSafe), data.count <= 524288,
            NSImage(data: data) != nil
          else {
            model.handle(Failure("image_size"))
            return
          }
          draft = data
        }.fcAction(.secondary, size: .medium, fullWidth: true)
      #endif
      Button(tr("保存头像")) { if let draft { Task { await save(draft) } } }
        .clientPrimaryAction(loading: change == .save).disabled(draft == nil)
      if !current.isEmpty {
        Button(tr("恢复默认头像")) { Task { await save(Data()) } }
          .fcAction(.neutral, size: .medium, loading: change == .restore)
      }
    }.frame(maxWidth: .infinity).disabled(saving)
      #if os(iOS)
        .padding(.vertical, 12)
      #endif
  }
  private func save(_ data: Data) async {
    guard !saving else { return }
    change = data.isEmpty ? .restore : .save
    defer { change = nil }
    do {
      _ = try await model.api.call("avatar", ["image": .string(data.base64EncodedString())])
      if model.sheet == .avatar { model.sheet = nil }
      await model.reload()
    } catch { model.handle(error) }
  }
}

private struct AccountVerification: View {
  let page: Sheet
  @EnvironmentObject private var model: Member
  @State private var email = ""
  @State private var password = ""
  @State private var code = ""
  @State private var sent = ""
  @State private var wait = 0
  private enum Operation { case send, submit }
  @State private var operation: Operation?
  private var busy: Bool { operation != nil }
  @State private var confirming = false
  private var reset: Bool { page == .recovery }
  private var closing: Bool { page == .closure }
  private var address: String { email.trimmingCharacters(in: .whitespacesAndNewlines) }
  private var canSend: Bool { address.contains("@") && (reset || !password.isEmpty) }
  private var canSave: Bool {
    if closing { return !password.isEmpty }
    return canSend && code.count == 6 && (!reset || password.count >= 10)
  }
  var body: some View {
    ToolForm {
      AccountFields {
        if !closing {
          TextField(reset ? tr("登录邮箱") : tr("新邮箱"), text: $email)
            .textContentType(.username)
            #if !os(macOS)
              .textInputAutocapitalization(.never)
                #if os(iOS)
                  .keyboardType(.emailAddress)
                #endif
            #endif
            .autocorrectionDisabled()
            .onValueChange(email) { _, _ in code = "" }
        }
        if !reset { SecureField(tr("当前密码"), text: $password).passwordPurpose(new: false) }
        if !closing {
          TextField(tr("六位验证码"), text: $code)
            #if os(iOS)
              .keyboardType(.numberPad).textContentType(.oneTimeCode)
            #endif
          Button(wait == 0 ? tr("发送验证码") : tr("{0} 秒后重发", wait)) { Task { await send() } }
            .fcAction(.secondary, size: .medium, loading: operation == .send)
            .disabled(!canSend || wait > 0)
          if sent == address && !sent.isEmpty {
            Text(reset ? tr("若邮箱已注册，请查收验证码，10 分钟内有效。") : tr("请前往新邮箱查看验证码，10 分钟内有效。")).font(.footnote)
              .foregroundStyle(.secondary)
          }
        }
        if reset { SecureField(tr("新密码（至少 10 个字符）"), text: $password).passwordPurpose(new: true) }
        Text(closing ? tr("注销后无法恢复，剩余套餐权益失效。系统将移除邮箱和头像，保留交易、审计及服务记录。") : tr("更改后将退出所有设备，需要重新登录。"))
          .font(.footnote).foregroundStyle(.secondary)
      }
      if closing {
        Button(tr("注销账户"), role: .destructive) { confirming = true }
          .fcAction(.destructive, loading: operation == .submit)
          .disabled(!canSave)
          .alert(tr("确认永久注销？"), isPresented: $confirming) {
            Button(tr("取消"), role: .cancel) {}
            Button(tr("确认注销"), role: .destructive) { Task { await submit() } }
          }
      } else {
        Button(reset ? tr("重置密码") : tr("确认修改邮箱")) { Task { await submit() } }
          .clientPrimaryAction(loading: operation == .submit).disabled(!canSave)
      }
    }
    .disabled(busy)
    .task(id: wait) {
      guard wait > 0 else { return }
      try? await Task.sleep(nanoseconds: 1_000_000_000)
      if !Task.isCancelled { wait = max(0, wait - 1) }
    }
  }
  private func send() async {
    guard !busy, wait == 0, canSend else { return }
    operation = .send
    defer { operation = nil }
    var fields: Fields = ["email": .string(address)]
    if !reset { fields["password"] = .string(password) }
    do {
      _ = try await model.api.call(reset ? "recoverCode" : "emailCode", fields)
      sent = address
      code = ""
      wait = 60
    } catch { model.handle(error) }
  }
  private func submit() async {
    guard !busy, canSave else { return }
    operation = .submit
    defer { operation = nil }
    let fields: Fields =
      closing
      ? ["confirm": true, "password": .string(password)]
      : ["email": .string(address), "code": .string(code), "password": .string(password)]
    do {
      _ = try await model.api.call(
        closing ? "closeAccount" : (reset ? "recover" : "emailChange"), fields)
      #if !os(tvOS)
        model.forgetLogin(matching: reset ? address : nil)
      #endif
      if !reset { model.clear() }
      if model.sheet == page { model.sheet = nil }
      model.message = closing ? tr("账户已注销") : (reset ? tr("密码已更新，请重新登录。") : tr("邮箱已修改，请重新登录。"))
    } catch { model.handle(error) }
  }
}

#if !os(tvOS)
  #if os(macOS)
    typealias GuideRepresentable = NSViewRepresentable
  #else
    typealias GuideRepresentable = UIViewRepresentable
  #endif

  struct GuideReader: GuideRepresentable {
    let item: Value

    final class Delegate: NSObject, WKNavigationDelegate {
      func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                   decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url else { decisionHandler(.cancel); return }
        let scheme = url.scheme?.lowercased()
        if action.navigationType == .linkActivated, scheme == "https" || scheme == "http",
           url.host != nil, url.user == nil {
          #if os(macOS)
            NSWorkspace.shared.open(url)
          #else
            UIApplication.shared.open(url)
          #endif
          decisionHandler(.cancel)
          return
        }
        let local = ["about:blank", "about:srcdoc"].contains(url.absoluteString.components(separatedBy: "#")[0])
        let embed = action.targetFrame?.isMainFrame == false && scheme == "https"
        decisionHandler(local || embed ? .allow : .cancel)
      }
    }

    func makeCoordinator() -> Delegate { Delegate() }

    private func reader(_ context: Context) -> WKWebView {
      let config = WKWebViewConfiguration()
      config.websiteDataStore = .nonPersistent()
      config.preferences.javaScriptCanOpenWindowsAutomatically = false
      let view = WKWebView(frame: .zero, configuration: config)
      view.navigationDelegate = context.coordinator
      #if os(iOS)
        view.isOpaque = false
        view.backgroundColor = .systemBackground
        view.allowsLinkPreview = false
      #endif
      view.loadHTMLString(item["reader"].string, baseURL: nil)
      return view
    }

    #if os(macOS)
      func makeNSView(context: Context) -> WKWebView { reader(context) }
      func updateNSView(_ view: WKWebView, context: Context) {}
    #else
      func makeUIView(context: Context) -> WKWebView { reader(context) }
      func updateUIView(_ view: WKWebView, context: Context) {}
    #endif
  }
#endif
