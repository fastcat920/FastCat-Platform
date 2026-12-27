import SwiftUI

#if os(macOS)
  import AppKit
  import UniformTypeIdentifiers
#else
  import UIKit
#endif

struct SheetView: View {
  let page: Sheet
  @EnvironmentObject private var model: Member
  @State private var rows = [Value]()
  @State private var loading = false
  @State private var removing: Value?
  @State private var failed = false
  var body: some View {
    Group {
      switch page {
      case .support:
        Conversation(
          api: model.api, refresh: { model.applyLines($0) }, failed: { model.handle($0) },
          onRead: {
            guard model.signedIn, model.sheet == .support else { return }
            model.unread = 0
            if model.noticeUnread > 0 { Task { await model.syncNotices() } }
          })
      case .signup: SignIn(register: true)
      case .qr: LoginCode()
      case .scanner:
        #if os(iOS)
          Scanner()
        #else
          EmptyView()
        #endif
      default:
        ScrollView {
          VStack(alignment: .leading, spacing: 18) {
            switch page {
            case .checkout: Checkout()
            case .account: AccountDetails()
            case .inviteHistory: InviteHistory()
            case .recovery, .emailChange, .closure: AccountVerification(page: page)
            case .avatar: AvatarEditor()
            case .devices: devices
            case .shop: Store()
            case .lines: RouteList()
            case .wallet:
              Block {
                Text(tr("可用余额")).foregroundStyle(.secondary)
                Text(model.wallet["balance"].price).font(.title.bold())
                Button(tr("充值")) { model.sheet = .deposit }.buttonStyle(.borderedProminent)
              }
              Action(title: tr("兑换礼品卡"), icon: "gift") { model.sheet = .redeem }
              Action(title: tr("礼品卡记录"), icon: "list.bullet.rectangle") { model.sheet = .giftHistory }
              Action(title: tr("收支明细"), icon: "list.bullet") { model.sheet = .ledger }
            case .news: MarketingInbox()
            case .notices: AccountNotices()
            case .announcements: AnnouncementView(id: "")
            case .article: AnnouncementView(id: model.selectedAnnouncement).id(model.selectedAnnouncement)
            case .noticeSettings: NotificationPreferences()
            case .giftHistory: GiftHistory()
            case .rewards: RewardHistory()
            case .redeem: GiftRedemption()
            case .password, .deposit, .transfer, .withdraw: Editor(page: page)
            case .coupons: coupons
            case .help:
              Action(title: tr("全部公告"), icon: "megaphone") { model.sheet = .announcements }
              records
            case .orders, .ledger, .commission, .withdrawals: records
            default: EmptyView()
            }
          }
          .frame(maxWidth: panelWidth).padding(20).frame(maxWidth: .infinity)
        }.task(id: page) { await load() }
      }
    }
  }
  private func load() async {
    guard
      let op =
        ([
          Sheet.ledger: "history", .commission: "history", .help: "content", .orders: "orders", .withdrawals: "withdrawals",
        ])[page]
    else { return }
    loading = true
    failed = false
    defer { loading = false }
    do {
      let list = try await model.api.call(op).items
      try Task.checkCancellation()
      if op == "history" {
        let pocket = page == .commission ? "commission" : "balance"
        rows = list.filter { $0["pocket"].string == pocket }
      } else { rows = page == .help ? list.filter { $0["kind"].string != "notice" } : list }
    } catch {
      if !Task.isCancelled {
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
    } else if rows.isEmpty {
      Text(tr("暂无记录")).foregroundStyle(.secondary)
    } else {
      ForEach(Array(rows.enumerated()), id: \.offset) { index, item in
        switch page {
        case .help:
          let category = item["category"].string
          if index == 0 || rows[index - 1]["category"].string != category {
            Text(category.isEmpty ? tr("指南") : category).font(.headline)
          }
          Block {
            Text(item["title"].string).font(.headline)
            Text(item["body"].string)
            Text(item["updated"].date).font(.footnote).foregroundStyle(.secondary)
          }
        case .orders: OrderView(order: item) { await load() }
        case .withdrawals:
          Block {
            DetailRow(item["amount"].price, value: item["state"].status)
            Text(item["created"].date).foregroundStyle(.secondary)
          }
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
        }
      }
    }
  }
  private var devices: some View {
    ForEach(model.snapshot["devices"].items, id: \.id) { d in
      Block {
        HStack {
          Label(d.name, systemImage: "display")
          Spacer()
          if d["current"].flag {
            Text(tr("本机")).foregroundStyle(.secondary)
          } else {
            Button(tr("移除"), role: .destructive) { removing = d }
          }
        }
      }
    }
    .alert(
      tr("移除这台设备？"),
      isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      presenting: removing
    ) { d in
      Button(tr("取消"), role: .cancel) {}
      Button(tr("移除"), role: .destructive) {
        Task {
          do {
            _ = try await model.api.call("revoke", ["id": d["id"]])
            try await model.refresh()
          } catch { model.handle(error) }
        }
      }
    } message: { d in
      Text(tr("移除后，{0} 将失去连接权限。", d.name))
    }
  }
  @ViewBuilder private var coupons: some View {
    CouponClaim()
    let all = model.snapshot["coupons"].items
    if all.isEmpty { Text(tr("暂无优惠券")).foregroundStyle(.secondary) }
    ForEach(all, id: \.id) { item in
      let s = item["state"].string
      let ready = s == "available"
      let d = item["discount"]
      Block {
        HStack {
          Text(
            d["type"].string == "amount"
              ? d["value"].price : String(format: "−%g%%", Double(d["value"].int) / 100)
          ).font(.title.bold())
          Spacer()
          Text(s == "pending" ? tr("待生效") : item["state"].status).font(.subheadline)
        }
        .foregroundStyle(.white).padding(14).background(
          Color.fast, in: RoundedRectangle(cornerRadius: 14))
        Text(item["title"].string).font(.headline)
        if item["first_only"].flag { Text(tr("仅限首单")) }
        Text(tr("有效期至 {0}", item["until"].date)).foregroundStyle(.secondary)
        if item["minimum"].int > 0 { Text(tr("最低消费 {0}", item["minimum"].price)).font(.subheadline) }
        if ready { CouponDestinations(item: item) }
      }
      .opacity(ready || s == "pending" ? 1 : 0.55)
    }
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
    VStack(alignment: .leading, spacing: 18) {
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
      Button {
        if page == .transfer || page == .withdraw { confirming = true }
        else { Task { await submit() } }
      } label: {
        Text(saving ? tr("正在提交…") : page.title).frame(maxWidth: .infinity)
      }.buttonStyle(.borderedProminent).disabled(!allowed)
    }
    #if os(iOS)
      .controlSize(.large).textFieldStyle(.roundedBorder)
    #endif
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
  @State private var saving = false
  var body: some View {
    let current = model.profile["avatar"].string
    VStack(spacing: 16) {
      ProfilePicture(encoded: draft?.base64EncodedString() ?? current, side: 112)
      #if os(iOS)
        HStack {
          AttachmentPicker(accepted: { draft = $0 }, failed: { model.handle($0) })
          Text(tr("选择照片"))
        }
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
        }
      #endif
      Button(tr("保存头像")) { if let draft { Task { await save(draft) } } }.buttonStyle(
        .borderedProminent
      ).disabled(draft == nil)
      if !current.isEmpty { Button(tr("恢复默认头像")) { Task { await save(Data()) } } }
    }.frame(maxWidth: .infinity).disabled(saving)
  }
  private func save(_ data: Data) async {
    guard !saving else { return }
    saving = true
    defer { saving = false }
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
  @State private var busy = false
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
    VStack(alignment: .leading, spacing: 16) {
      if !closing {
        TextField(reset ? tr("登录邮箱") : tr("新邮箱"), text: $email)
          .textContentType(.username)
          #if !os(macOS)
            .textInputAutocapitalization(.never)
          #endif
          .autocorrectionDisabled()
          .onChange(of: email) { _ in code = "" }
      }
      if !reset { SecureField(tr("当前密码"), text: $password).passwordPurpose(new: false) }
      if !closing {
        TextField(tr("六位验证码"), text: $code)
          #if os(iOS)
            .keyboardType(.numberPad).textContentType(.oneTimeCode)
          #endif
        Button(wait == 0 ? tr("发送验证码") : tr("{0} 秒后重发", wait)) { Task { await send() } }.disabled(
          !canSend || wait > 0)
        if sent == address && !sent.isEmpty {
          Text(reset ? tr("若邮箱已注册，请查收验证码，10 分钟内有效。") : tr("请前往新邮箱查看验证码，10 分钟内有效。")).font(.footnote)
            .foregroundStyle(.secondary)
        }
      }
      if reset { SecureField(tr("新密码（至少 10 个字符）"), text: $password).passwordPurpose(new: true) }
      Text(closing ? tr("注销后无法恢复，剩余套餐权益失效。系统将移除邮箱和头像，保留交易、审计及服务记录。") : tr("更改后将退出所有设备，需要重新登录。"))
        .font(.footnote).foregroundStyle(.secondary)
      if closing {
        Button(tr("注销账户"), role: .destructive) { confirming = true }.disabled(!canSave)
          .alert(tr("确认永久注销？"), isPresented: $confirming) {
            Button(tr("取消"), role: .cancel) {}
            Button(tr("确认注销"), role: .destructive) { Task { await submit() } }
          }
      } else {
        Button(reset ? tr("重置密码") : tr("确认修改邮箱")) { Task { await submit() } }.buttonStyle(
          .borderedProminent
        ).disabled(!canSave)
      }
      if busy { ProgressView() }
    }
    #if !os(tvOS)
      .textFieldStyle(.roundedBorder).controlSize(.large)
    #endif
    .disabled(busy)
    .task(id: wait) {
      guard wait > 0 else { return }
      try? await Task.sleep(nanoseconds: 1_000_000_000)
      if !Task.isCancelled { wait = max(0, wait - 1) }
    }
  }
  private func send() async {
    guard !busy, wait == 0, canSend else { return }
    busy = true
    defer { busy = false }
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
    busy = true
    defer { busy = false }
    let fields: Fields =
      closing
      ? ["confirm": true, "password": .string(password)]
      : ["email": .string(address), "code": .string(code), "password": .string(password)]
    do {
      _ = try await model.api.call(
        closing ? "closeAccount" : (reset ? "recover" : "emailChange"), fields)
      if !reset { model.clear() }
      if model.sheet == page { model.sheet = nil }
      model.message = closing ? tr("账户已注销") : (reset ? tr("密码已更新，请重新登录。") : tr("邮箱已修改，请重新登录。"))
    } catch { model.handle(error) }
  }
}
