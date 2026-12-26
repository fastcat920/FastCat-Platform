import SwiftUI

struct MainTabs: View {
  @EnvironmentObject private var model: Member
  private var hasCoupon: Bool {
    model.snapshot["coupons"].items.contains { $0["state"].string == "available" }
  }
  private func tabName(_ index: Int) -> String {
    #if os(tvOS)
      if index == 3 && model.totalUnread > 0 { return tr("我的 ({0})", model.totalUnread) }
    #endif
    return [tr(FCBrand.home), tr(FCBrand.store), tr(FCBrand.invite), tr(FCBrand.account)][index]
  }
  private func tabContent(_ index: Int, padding: CGFloat) -> some View {
    VStack(alignment: .leading, spacing: 18) {
      switch index {
      case 0: Landing()
      case 1: Store()
      case 2: Referral()
      default: Profile()
      }
    }.frame(maxWidth: panelWidth).padding(padding).frame(maxWidth: .infinity)
  }

  #if os(macOS)
    private var sidebar: some View {
      List(selection: Binding<Int?>(get: { model.tab }, set: { model.tab = $0 ?? model.tab })) {
        ForEach(model.visibleTabs, id: \.self) { i in
          Label(tabName(i), systemImage: ["house", "bag", "person.2", "person"][i]).tag(i)
        }
      }.navigationTitle("FastCat")
    }

    private var detail: some View {
      ScrollView { tabContent(model.tab, padding: 24) }
        .navigationTitle(tabName(model.tab)).toolbar {
          if model.tab == 3 && model.supportEnabled { SupportShortcut() }
          if model.tab == 1 { OrderShortcut() }
          if model.tab <= 1 && (hasCoupon || model.tab == 1) {
            Button {
              model.sheet = .coupons
            } label: {
              Label(tr("优惠券"), systemImage: "ticket.fill")
            }.tint(.orange)
          }
          Button {
            Task { await model.reload() }
          } label: {
            Label(tr("刷新"), systemImage: "arrow.clockwise")
          }
        }
    }
  #else
    @ViewBuilder private func scrollableTab(_ index: Int) -> some View {
      #if os(tvOS)
        ScrollView { tabContent(index, padding: 20) }
      #else
        if #available(iOS 16, *) {
          ScrollView { tabContent(index, padding: 20) }
        } else {
          // Use List for iOS 15 pull-to-refresh. Borderless styling keeps
          // each button independently tappable within the same row.
          List {
            tabContent(index, padding: 20)
              .buttonStyle(.borderless)
              .listRowInsets(EdgeInsets())
              .listRowSeparator(.hidden)
          }.listStyle(.plain)
        }
      #endif
    }
  #endif

  var body: some View {
    #if os(macOS)
      Group {
        if #available(macOS 13, *) {
          NavigationSplitView {
            sidebar.navigationSplitViewColumnWidth(min: 136, ideal: 158, max: 200)
          } detail: {
            detail
          }
        } else {
          NavigationView {
            sidebar.listStyle(.sidebar).frame(minWidth: 136, idealWidth: 158, maxWidth: 200)
            detail
          }
        }
      }.onValueChange(model.tab) { _, _ in Task { await model.reload() } }
    #else
      TabView(selection: $model.tab) {
        ForEach(model.visibleTabs, id: \.self) { i in
          NavigationContainer {
            scrollableTab(i)
              .refreshable { await model.reload() }
              .navigationTitle(["FastCat", tr(FCBrand.store), tr(FCBrand.invite), tr(FCBrand.account)][i])
              .toolbar {
                ToolbarItemGroup(placement: .primaryAction) {
                  if i == 3 && model.supportEnabled { SupportShortcut() }
                  if i == 1 { OrderShortcut() }
                  if i <= 1 && (hasCoupon || i == 1) {
                    Button {
                      model.sheet = .coupons
                    } label: {
                      Label(tr("优惠券"), systemImage: "ticket.fill")
                    }.tint(.orange)
                  }
                  Button {
                    Task { await model.reload() }
                  } label: {
                    Label(tr("刷新"), systemImage: "arrow.clockwise")
                  }
                }
              }
          }
          .tabItem {
            Label(
              tabName(i), systemImage: ["house", "bag", "person.2", "person"][i])
          }
          #if os(iOS)
            .badge(i == 3 ? model.totalUnread : 0)
          #endif
          .tag(i)
        }
      }.onValueChange(model.tab) { _, _ in Task { await model.reload() } }
    #endif
  }
}
private struct SupportShortcut: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    Button { model.sheet = .support } label: {
      HStack(spacing: 4) {
        Image(systemName: "message")
        if model.unread > 0 {
          Text(model.unread > 99 ? "99+" : String(model.unread)).font(.caption).bold()
            .foregroundStyle(.white).padding(.horizontal, 6).padding(.vertical, 2)
            .background(.red, in: Capsule())
        }
      }
    }
    .accessibilityLabel(tr("在线客服"))
    .accessibilityValue(model.unread > 0 ? tr("{0} 条未读", model.unread) : "")
  }
}
private struct OrderShortcut: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    Button { model.sheet = .orders } label: {
      Label(tr("订单记录"), systemImage: "list.bullet.rectangle")
    }
  }
}

struct Landing: View {
  @Environment(\.colorScheme) private var colorScheme
  @EnvironmentObject private var model: Member
  var body: some View {
    AnnouncementBanner()
    Membership()
    VStack(spacing: 8) {
      Button {
        Task { await model.toggle() }
      } label: {
        ZStack {
          Circle().stroke(lineWidth: 1.5).foregroundStyle(
            ink.opacity(0.3))
          Circle().fill(ink.opacity(0.08)).padding(5)
          Circle().fill(ink).padding(22)
          if model.connecting {
            ProgressView().tint(.white)
          } else {
            Image(systemName: "power").resizable().scaledToFit().padding(57)
              .foregroundStyle(model.connected && colorScheme == .dark ? Color.black : .white)
          }
        }
        #if os(tvOS)
          .frame(width: 224, height: 224)
        #else
          .frame(width: 186, height: 186)
        #endif
      }
      .accessibilityLabel(model.connected ? tr("断开连接") : tr("点击连接"))
      #if os(tvOS)
        .buttonStyle(.card)
      #else
        .buttonStyle(.plain)
      #endif
      .disabled(model.connecting)
      #if os(macOS) && !FCP_MAC_TUNNEL
        if model.pendingRestore {
          Button(tr("取消恢复")) { Task { await model.cancelResume() } }
        }
      #endif
      Text(model.connectionTitle)
      .font(.title2.bold())
      if model.local { Text(tr("本地演练 · 仅访问测试服务")).font(.footnote).foregroundStyle(.secondary) }
    }.frame(maxWidth: .infinity)
    Block {
      Action(title: tr(FCBrand.routes), icon: "globe", value: model.chosen) { model.sheet = .lines }
        .disabled(model.connecting)
      if !model.selectionProblem.isEmpty {
        Text(model.selectionMessage)
          .font(.footnote).foregroundStyle(.secondary)
        if model.selectionProblem == "no_authorized_line" {
          Button(tr("刷新账户")) { Task { await model.reload() } }
          if model.supportEnabled { Button(tr("在线客服")) { model.sheet = .support } }
        } else if model.selectionProblem == "group_empty" && !model.connected && !model.network["manual_only"].flag {
          Button(tr(FCBrand.auto)) { Task { await model.choose("", connect: true) } }
        }
      }
    }
    FeaturedOffer()
    #if os(macOS) && !FCP_MAC_TUNNEL
      if !model.local {
        Block {
          Toggle(
            tr("自动设置系统代理"),
            isOn: Binding(get: { model.systemProxy }, set: { model.systemProxy = $0 })
          ).disabled(model.connected || model.connecting || model.pendingRestore)
          if model.connected && !model.endpoint.isEmpty {
            Text(tr("本地 HTTP 代理  {0}", model.endpoint)).textSelection(.enabled)
          } else {
            Text(tr("关闭后仅提供本地 HTTP 代理，连接后可复制地址。")).foregroundStyle(.secondary)
          }
        }
      }
    #endif
  }
  var ink: Color {
    if model.connected && !model.recovering && model.switchingTo.isEmpty {
      return colorScheme == .dark
        ? Color(red: 87 / 255, green: 215 / 255, blue: 160 / 255)
        : Color(red: 4 / 255, green: 133 / 255, blue: 105 / 255)
    }
    return .fast
  }
}
struct Membership: View {
  @EnvironmentObject private var model: Member
  var detail = false
  @State private var advance = false
  private var resetSymbol: String {
    if #available(iOS 16, macOS 13, *) { return "gauge.with.dots.needle.33percent" }
    return "gauge"
  }
  var body: some View {
    let p = model.plan
    let a = model.profile
    let summary = model.snapshot["summary"]
    let legacy = summary.fields.isEmpty
    let remaining = max(0, a["expires"].int - Int(Date().timeIntervalSince1970))
    let days = legacy ? (remaining + 86399) / 86400 : summary["days"].int
    let active = legacy ? remaining > 0 : summary["active"].flag
    let renew = !p.planID.isEmpty && (legacy ? p["renewable"].flag && active : summary["renew"].flag)
    let soon = legacy ? renew && days <= 7 : summary["soon"].flag
    let name = a["plan_name"].string.isEmpty ? p.name : a["plan_name"].string
    Block {
      if a["expires"].int > 0 {
        HStack {
          Text(name.isEmpty ? tr("当前套餐") : name).font(.headline)
          Spacer()
          if renew && (detail || soon) {
            Button { model.shop(p) } label: {
              Label(detail ? tr("续费套餐") : tr("立即续费"), systemImage: "arrow.clockwise")
            }.buttonStyle(.borderedProminent)
          } else if !active {
            if model.visibleTabs.contains(1) { Button(tr(FCBrand.plans)) { model.tab = 1 } }
          } else if !detail {
            Button(tr("套餐详情")) { model.tab = 3 }
          }
        }
        let left = max(0, a["quota"].int - max(0, a["used"].int))
        if a["quota"].int > 0 {
          ProgressView(value: Double(left) / Double(a["quota"].int))
            .accessibilityLabel(tr("剩余流量"))
        }
        let status = active ? tr("剩余 {0} 天", days) : tr("套餐已到期")
        Text(tr("剩余 {0} / {1}", Value.number(left).bytes, a["quota"].bytes) + "   ·   " + status)
          .font(.subheadline)
        Group {
          Text(tr("{0} 到期", a["expires"].date))
          if active && a["reset_at"].int > 0 {
            Text(tr("{0} 重置流量", a["reset_at"].date)).foregroundStyle(.secondary)
          }
        }.font(.footnote).foregroundStyle(.secondary)
        if detail {
          let reset = legacy ? p["prices"].items.contains { $0["months"].int == 0 } : summary["reset"].flag
          if active && reset && !p.planID.isEmpty {
            Button { model.shop(p, reset: true) } label: {
              Label(tr("重置流量"), systemImage: resetSymbol)
            }
          }
          if model.snapshot["can_advance"].flag {
            Button { advance = true } label: {
              Label(tr("提前开启新周期"), systemImage: "forward.end")
            }
          }
        }
      } else {
        Text(tr("尚未开通套餐")).font(.headline)
        if model.visibleTabs.contains(1) { Button(tr(FCBrand.plans)) { model.tab = 1 } }
      }
    }
    .alert(tr("提前开启新周期？"), isPresented: $advance) {
      Button(tr("取消"), role: .cancel) {}
      Button(tr("确认开启"), role: .destructive) {
        Task {
          do {
            _ = try await model.api.call(
              "advance", ["period": a["period"], "key": .string(UUID().uuidString)])
            try await model.refresh()
          } catch { model.handle(error) }
        }
      }
    } message: {
      Text(tr("本期剩余时间将扣除，流量立即重置。"))
    }
  }
}
struct Store: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    let products = model.catalog.filter { $0["visible"].flag }
    if products.isEmpty { Text(tr("暂无可购买的套餐")).foregroundStyle(.secondary) }
    ForEach(products, id: \.planID) { product in
      PlanTile(product: product)
    }
  }
}

private struct PlanTile: View {
  @EnvironmentObject private var model: Member
  let product: Value
  private var offer: Value { product["offer"] }
  private var labelPrice: Value? {
    product["prices"].items.filter { $0["months"].int > 0 }.min { $0["months"].int < $1["months"].int }
  }

  @ViewBuilder private func estimate(_ lead: Value) -> some View {
    CampaignInfo(offer: lead)
    Text(lead["total"].price + " / " + lead["months"].cycle)
      .font(.title2).foregroundStyle(.tint)
    if lead["original"].int > lead["total"].int {
      HStack {
        Text(lead["original"].price).strikethrough().foregroundStyle(.secondary)
        if lead["member"].int > 0 { Text(tr("会员折扣")) }
        if lead["coupon"].int > 0 { Text(tr("已含券优惠")) }
      }.font(.footnote)
    }
    let best = offer["lowest"]
    if best["months"].int > 0 {
      let prefix = best["months"].int == lead["months"].int
        ? "" : best["months"].cycle + " " + best["total"].price + " · "
      Text(prefix + tr("折合月价") + " " + best["monthly"].price)
        .font(.footnote).foregroundStyle(.secondary)
    }
  }

  var body: some View {
    Block {
      Text(product.name).font(.headline)
      if let lead = offer["periods"].items.first {
        estimate(lead)
        if let other = offer["periods"].items.dropFirst().first(where: {
          !$0["campaign"].string.isEmpty && $0["campaign"].string != lead["campaign"].string
        }) {
          Action(title: other["campaign"].string, icon: "tag", value: other["months"].cycle + " · " + other["total"].price) {
            model.shop(product, months: other["months"].int)
          }
        }
      } else if let labelPrice {
        Text(tr("标价") + " " + labelPrice["amount"].price + " / " + labelPrice["months"].cycle)
          .font(.title2)
      }
      Text(tr("{0} / 月   ·   {1} 台设备", product["quota"].bytes, product["devices"].int))
      if !product["description"].string.isEmpty {
        Text(product["description"].string).font(.subheadline).foregroundStyle(.secondary)
      }
      if !offer["blocked"].string.isEmpty {
        Text(Failure(offer["blocked"].string).localizedDescription).foregroundStyle(.secondary)
      } else if labelPrice == nil {
        Text(tr("此套餐暂无可用周期")).foregroundStyle(.secondary)
      } else {
        Button { model.shop(product) } label: {
          Label(tr("立即购买"), systemImage: "cart").frame(maxWidth: .infinity)
        }.buttonStyle(.borderedProminent)
      }
    }
  }
}
extension Value {
  var planID: String { self["plan"].string }
  var cycle: String {
    [0: tr("重置流量"), 1: tr("月付"), 3: tr("季付"), 6: tr("半年付"), 12: tr("年付")][int] ?? tr("{0} 个月", int)
  }
  var status: String {
    [
      "paid": tr("已支付"), "pending": tr("待支付"), "expired": tr("已失效"), "used": tr("已使用"),
      "cancelled": tr("已取消"),
      "available": tr("可使用"), "reserved": tr("已锁定"), "approved": tr("已通过"), "declined": tr("已退回"),
      "requested": tr("审核中"), "void": tr("已作废"), "held": tr("已锁定"), "future": tr("待生效"),
    ][string] ?? string
  }
}
struct Profile: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    Block {
      Button { model.sheet = .account } label: {
        HStack(spacing: 14) {
          ProfilePicture(encoded: model.profile["avatar"].string)
          VStack(alignment: .leading, spacing: 5) {
            Text(tr("账号信息")).font(.headline)
            Text(model.profile["email"].string).foregroundStyle(.secondary).font(.subheadline)
          }
          Spacer()
          Image(systemName: "chevron.right").foregroundStyle(.secondary)
        }.contentShape(Rectangle())
      }
      #if !os(tvOS)
        .buttonStyle(.plain)
      #endif
    }
    Membership(detail: true)
    Text(tr("我的服务")).font(.subheadline).foregroundStyle(.secondary)
    Block {
      Action(
        title: tr("设备管理"), icon: "desktopcomputer",
        value: "\(model.snapshot["devices"].items.count) / \(model.profile["devices"].int)"
      ) { model.sheet = .devices }
      #if os(iOS)
        Action(title: tr("扫码登录"), icon: "qrcode.viewfinder") { model.sheet = .scanner }
      #endif
      Action(title: tr("钱包余额"), icon: "wallet.pass", value: model.wallet["balance"].price) {
        model.sheet = .wallet
      }
      Action(title: tr("订单记录"), icon: "doc.text") { model.sheet = .orders }
      Action(title: tr("优惠券"), icon: "ticket") { model.sheet = .coupons }
      Action(title: tr("兑换礼品卡"), icon: "gift") { model.sheet = .redeem }
    }
    Text(tr("帮助与设置")).font(.subheadline).foregroundStyle(.secondary)
    Block {
      #if os(tvOS)
        if model.supportEnabled {
          Action(title: tr("在线客服"), icon: "message",
            value: model.unread > 0 ? tr("{0} 条未读", model.unread) : "") { model.sheet = .support }
        }
      #endif
      Action(title: tr("消息中心"), icon: "bell",
             value: model.offerUnread + model.noticeUnread > 0 ? tr("{0} 条未读", model.offerUnread + model.noticeUnread) : "") { model.sheet = .notices }
      Action(title: tr("公告与指南"), icon: "book") { model.sheet = .help }
    }
    Block { PublicConfig() }
  }
}

struct AccountDetails: View {
  @EnvironmentObject private var model: Member
  @State private var exit = false
  var body: some View {
    Block {
      #if !os(tvOS)
        Action(title: tr("更换头像"), icon: "person.crop.circle") { model.sheet = .avatar }
      #endif
      Action(title: tr("修改邮箱"), icon: "envelope") { model.sheet = .emailChange }
      Action(title: tr("修改密码"), icon: "lock") { model.sheet = .password }
    }
    Button(tr("退出登录"), role: .destructive) { exit = true }
      .alert(tr("退出登录？"), isPresented: $exit) {
        Button(tr("取消"), role: .cancel) {}
        Button(tr("退出登录"), role: .destructive) { Task { await model.logout() } }
      } message: {
        Text(tr("本机连接将断开，设备名额会保留。"))
      }
    Button(tr("注销账户"), role: .destructive) { model.sheet = .closure }
  }
}
