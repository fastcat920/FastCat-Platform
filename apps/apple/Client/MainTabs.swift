import SwiftUI

private func countText(_ count: Int) -> String {
  count > 99 ? "99+" : String(count)
}

private struct UnreadBubble: View {
  let count: Int
  var body: some View {
    if count > 0 {
      Text(verbatim: countText(count))
        .font(.caption.bold()).monospacedDigit().fixedSize()
        .foregroundStyle(.white).padding(.horizontal, 6).padding(.vertical, 2)
        .background(Color(red: 0.8, green: 0.12, blue: 0.21), in: Capsule())
        .accessibilityLabel(tr("{0} 条未读", count))
    }
  }
}

struct MainTabs: View {
  var language: String = "system"
  @EnvironmentObject private var model: Member
  @StateObject private var tools = ToolNavigation()
  @ViewBuilder private func shortcut(_ index: Int) -> some View {
    if index == 0 {
      let count = model.noticeUnread + model.offerUnread
      Button {
        model.inboxTab = .all
        model.sheet = .notices
      } label: {
        HStack(spacing: 4) {
          Image(systemName: "bell")
          UnreadBubble(count: count)
        }
      }.accessibilityLabel(tr(FCBrand.inbox))
        .accessibilityValue(count > 0 ? tr("{0} 条未读", count) : "")
    } else if index == 1 {
      let count = model.snapshot["coupons"].items.filter {
        $0["state"].string == "available" && !$0["blocked"].flag
      }.count
      Button {
        model.sheet = .coupons
      } label: {
        HStack(spacing: 4) {
          Image(systemName: "ticket")
          if count > 0 { Text(String(count)).font(.caption.bold()) }
        }
      }.accessibilityLabel(tr("优惠券")).accessibilityValue(String(count))
    } else if index == 3 && model.supportEnabled {
      SupportShortcut()
    }
  }
  private func tabName(_ index: Int) -> String {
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
          HStack(spacing: 4) {
            Label(tabName(i), systemImage: ["house", "bag", "person.2", "person"][i])
            Spacer(minLength: 0)
            UnreadBubble(count: model.tabUnread(i))
          }.tag(i)
        }
      }.navigationTitle("FastCat")
    }

    private var detail: some View {
      Group {
        if model.tab == 3, let page = tools.stack.last {
          VStack(spacing: 0) {
            HStack {
              Button {
                tools.stack.removeLast()
              } label: {
                Label(tr("返回"), systemImage: "chevron.left")
              }
              .keyboardShortcut("[", modifiers: .command)
              Spacer()
            }.padding(.horizontal, 24).padding(.top, 12)
            ToolScreen(page: page).id(page)
          }
        } else {
          ScrollView { tabContent(model.tab, padding: 24) }.navigationTitle(tabName(model.tab))
        }
      }.environmentObject(tools).toolbar {
        ToolbarItem(placement: .primaryAction) { shortcut(model.tab) }
      }
    }
  #elseif os(iOS)
    @ViewBuilder private func scrollableTab(_ index: Int) -> some View {
      if index == 0 {
        GeometryReader { area in
          List { Landing(availableHeight: area.size.height) }
            .listStyle(.insetGrouped)
        }
        .navigationBarTitleDisplayMode(.inline)
      } else {
        List {
          switch index {
          case 1: Store()
          case 2: Referral()
          default: Profile()
          }
        }.listStyle(.insetGrouped)
      }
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
      }.onValueChange(model.tab) { _, _ in
        tools.stack = []
        Task { await model.reload() }
      }
    #elseif os(tvOS)
      // A focusable native row allows badge views on tvOS, where SwiftUI
      // tab items only render the title and icon.
      VStack(spacing: 20) {
        HStack(spacing: 26) {
          Text("FastCat").font(.title2.bold())
          Spacer()
          ForEach(model.visibleTabs, id: \.self) { i in
            Button { model.tab = i } label: {
              HStack(spacing: 8) {
                Label(tabName(i), systemImage: ["house", "bag", "person.2", "person"][i])
                UnreadBubble(count: model.tabUnread(i))
              }
            }
            .accessibilityAddTraits(model.tab == i ? .isSelected : [])
            .overlay(alignment: .bottom) {
              if model.tab == i {
                Capsule().fill(Color.accentColor).frame(width: 52, height: 5).offset(y: 8)
              }
            }
          }
          Spacer()
          shortcut(model.tab)
        }
        .font(.headline)
        .padding(.vertical, 14)
        .focusSection()
        NavigationContainer {
          ScrollView { tabContent(model.tab, padding: 20) }
            .id(model.tab)
            .refreshable { await model.reload() }
        }
      }
      .onValueChange(model.tab) { _, _ in Task { await model.reload() } }
    #else
      TabView(selection: $model.tab) {
        ForEach(model.visibleTabs, id: \.self) { i in
          NavigationContainer {
            scrollableTab(i)
              .refreshable { await model.reload() }
              .navigationTitle(
                ["FastCat", tr(FCBrand.store), tr(FCBrand.invite), tr(FCBrand.account)][i]
              )
              .toolbar {
                ToolbarItemGroup(placement: .primaryAction) {
                  shortcut(i)
                }
              }
          }
          .badge(model.tabUnread(i) > 0 ? Text(verbatim: countText(model.tabUnread(i))) : nil)
          .tabItem {
            Label(
              tabName(i), systemImage: ["house", "bag", "person.2", "person"][i])
          }
          .tag(i)
        }
      }.onValueChange(model.tab) { _, _ in Task { await model.reload() } }
    #endif
  }
}
private struct SupportShortcut: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    Button {
      model.sheet = .support
    } label: {
      HStack(spacing: 4) {
        Image(systemName: "message")
        UnreadBubble(count: model.unread)
      }
    }
    .accessibilityLabel(tr("在线客服"))
    .accessibilityValue(model.unread > 0 ? tr("{0} 条未读", model.unread) : "")
  }
}
struct ConnectionButton: View {
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var colorScheme
  var compact = false

  private var diameter: CGFloat {
    #if os(tvOS)
      return 224
    #else
      return compact ? 158 : 186
    #endif
  }

  private var inTransition: Bool {
    #if os(macOS) && !FCP_MAC_TUNNEL
      if model.pendingRestore { return true }
    #endif
    return model.connecting || model.recovering || !model.switchingTo.isEmpty
  }

  private var ink: Color {
    guard model.connected && !inTransition else { return .fast }
    return colorScheme == .dark
      ? Color(red: 87 / 255, green: 215 / 255, blue: 160 / 255)
      : Color(red: 4 / 255, green: 133 / 255, blue: 105 / 255)
  }

  var body: some View {
    let foreground: Color = model.connected && !inTransition && colorScheme == .dark ? .black : .white
    Button {
      Task { await model.toggle() }
    } label: {
      ZStack {
        Circle().stroke(ink.opacity(0.3), lineWidth: 1.5)
        Circle().fill(ink.opacity(0.08)).padding(5)
        Circle().fill(ink).padding(compact ? 16 : 22)
        if model.connecting {
          ProgressView().tint(foreground)
        } else {
          VStack(spacing: 7) {
            Image(systemName: "power").resizable().scaledToFit()
              .frame(width: compact ? 40 : 48, height: compact ? 40 : 48)
            if !inTransition {
              if model.connected, let start = model.connectedAt {
                TimelineView(.periodic(from: start, by: 1)) { tick in
                  let n = max(0, Int(tick.date.timeIntervalSince(start)))
                  Text(verbatim: String(format: "%02d:%02d:%02d", n / 3600, n / 60 % 60, n % 60))
                    .monospacedDigit()
                }
              } else if !model.connected {
                Text(tr("点击连接"))
              }
            }
          }
          .font(.system(size: compact ? 14 : 15, weight: .semibold))
          .foregroundStyle(foreground)
          .lineLimit(1)
        }
      }
      .frame(width: diameter, height: diameter)
      .contentShape(Circle())
    }
    .accessibilityLabel(model.connected ? tr("断开连接") : tr("点击连接"))
    .accessibilityValue(model.connectionTitle)
    #if os(tvOS)
      .buttonStyle(.card)
    #else
      .buttonStyle(.plain)
    #endif
    .disabled(model.connecting)
  }
}

struct Landing: View {
  @EnvironmentObject private var model: Member
  #if os(iOS)
    var availableHeight: CGFloat = 0
  #endif

  var body: some View {
    AnnouncementBanner()
    Membership(showActions: false)
    #if os(iOS)
      Section {
        HomeConnection(availableHeight: availableHeight)
          .listRowBackground(Color.clear)
          .listRowInsets(EdgeInsets())
      }
    #else
      VStack(spacing: 8) {
        ConnectionButton()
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
        Picker(selection: Binding(get: { model.routingMode },
          set: { next in Task { await model.setRoutingMode(next) } })) {
          Text(tr("规则模式")).tag("rule")
          Text(tr("全局模式")).tag("global")
        } label: { Text(tr("分流方式")) }
        .pickerStyle(.segmented)
        .labelsHidden()
        .frame(maxWidth: .infinity)
        .disabled(model.changingMode || model.connecting)
      }
    #endif
    Block {
      #if os(iOS)
        HomeRouteButton()
      #else
        Action(
          title: tr(FCBrand.routes), icon: "globe",
          value: model.connected && !model.actualName.isEmpty ? model.actualName : model.chosen
        ) { model.sheet = .lines }
        .disabled(model.connecting)
      #endif
      if !model.selectionProblem.isEmpty {
        Text(model.selectionMessage)
          .font(.footnote).foregroundStyle(.secondary)
        if model.selectionProblem == "no_authorized_line" {
          Button(tr("刷新账户")) { Task { await model.reload() } }
          if model.supportEnabled { Button(tr("在线客服")) { model.sheet = .support } }
        } else if model.selectionProblem == "group_empty" && !model.connected
          && !model.network["manual_only"].flag
        {
          Button(tr(FCBrand.auto)) { Task { await model.choose("", connect: true) } }
        }
      }
    }
    FeaturedOffer()
    #if os(macOS) && !FCP_MAC_TUNNEL
      if !model.local {
        Block {
          #if FCP_SYSTEM_TUNNEL
            if #available(macOS 13, *) {
              Toggle(tr("系统隧道 (TUN)"), isOn: Binding(get: { model.useTunnel }, set: { value in Task { await model.changeTransport(value ? "tun" : "proxy") } }))
                .disabled(model.connected || model.connecting || model.changingMode || model.pendingRestore)
            }
          #endif
          if !model.tunnelActive {
          Toggle(
            tr("自动设置系统代理"),
            isOn: Binding(get: { model.systemProxy }, set: { value in Task { await model.changeTransport(value ? "system" : "proxy") } })
          ).disabled(model.connected || model.connecting || model.changingMode || model.pendingRestore)
          if model.connected && !model.endpoint.isEmpty {
            Text(tr("本地 HTTP 代理  {0}", model.endpoint)).textSelection(.enabled)
          } else {
            Text(tr("关闭后仅提供本地 HTTP 代理，连接后可复制地址。")).foregroundStyle(.secondary)
          }
          }
        }
      }
    #endif
  }
}
private struct PlanActions: View {
  @EnvironmentObject private var model: Member
  @Environment(\.dynamicTypeSize) private var typeSize
  let renew: Bool
  let canAdvance: Bool
  @Binding var advance: Bool

  var body: some View {
    #if os(iOS)
      Group {
        if typeSize >= .xxLarge {
          VStack(spacing: 0) { buttons }
        } else {
          HStack(spacing: 8) {
            if renew { renewButton }
            if renew && canAdvance { Divider().frame(height: 20) }
            if canAdvance { advanceButton }
          }
        }
      }
      .buttonStyle(.borderless)
      .listRowInsets(EdgeInsets(top: 0, leading: 12, bottom: 0, trailing: 12))
    #else
      HStack(spacing: 16) { buttons }
    #endif
  }

  @ViewBuilder private var buttons: some View {
    if renew { renewButton }
    if canAdvance { advanceButton }
  }

  private var renewButton: some View {
    Button { model.shop(model.plan) } label: {
      Text(tr("续费套餐")).frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
    }
  }

  private var advanceButton: some View {
    Button { advance = true } label: {
      Text(tr("开启新周期")).frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
    }
  }
}

struct Membership: View {
  var showActions = true
  @EnvironmentObject private var model: Member
  @State private var advance = false
  var body: some View {
    let p = model.plan
    let a = model.profile
    let summary = model.snapshot["summary"]
    let legacy = summary.fields.isEmpty
    let remaining = max(0, a["expires"].int - Int(Date().timeIntervalSince1970))
    let days = legacy ? (remaining + 86399) / 86400 : summary["days"].int
    let active = legacy ? remaining > 0 : summary["active"].flag
    let renew =
      !p.planID.isEmpty && (legacy ? p["renewable"].flag && active : summary["renew"].flag)
    let name = a["plan_name"].string.isEmpty ? p.name : a["plan_name"].string
    Block {
      if a["expires"].int > 0 {
        let title = Text(name.isEmpty ? tr("当前套餐") : name).font(.headline)
        #if os(iOS)
          VStack(alignment: .leading, spacing: 6) {
            title
            PlanUsage(account: a, active: active, days: days)
          }.padding(.vertical, 5)
        #else
          title
          VStack(alignment: .leading, spacing: 8) {
            let left = max(0, a["quota"].int - max(0, a["used"].int))
            if a["quota"].int > 0 {
              ProgressView(value: Double(left) / Double(a["quota"].int))
                .accessibilityLabel(tr("剩余流量"))
            }
            let status = active ? tr("剩余 {0} 天", days) : tr("套餐已到期")
            Text(
              tr("剩余 {0} / {1}", Value.number(left).bytes, a["quota"].bytes) + "   ·   " + status
            )
            .font(.subheadline)
            Group {
              Text(tr("{0} 到期", a["expires"].date))
              if active && a["reset_at"].int > 0 {
                Text(tr("{0} 重置流量", a["reset_at"].date)).foregroundStyle(.secondary)
              }
            }.font(.footnote).foregroundStyle(.secondary)
          }
        #endif
        let canAdvance = model.snapshot["can_advance"].flag
        if renew || canAdvance {
          if showActions {
            PlanActions(renew: renew, canAdvance: canAdvance, advance: $advance)
          }
        } else if !active && model.visibleTabs.contains(1) {
          Button(tr(FCBrand.plans)) { model.tab = 1 }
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
    AnnouncementBanner(store: true)
    let products = model.catalog.filter { $0["visible"].flag }
    if products.isEmpty { Text(tr("暂无可购买的套餐")).foregroundStyle(.secondary) }
    ForEach(products, id: \.planID) { product in
      PlanTile(product: product)
    }
  }
}

private struct PlanDescription: View {
  @Environment(\.colorScheme) private var scheme
  let runs: [Value]

  private var descriptionText: AttributedString {
    var result = AttributedString()
    let fonts: [Font] = [.subheadline, .largeTitle, .title, .title2, .title3, .headline, .footnote]
    for run in runs {
      var part = AttributedString(run["text"].string)
      let level = run["heading"].int
      var font = fonts.indices.contains(level) ? fonts[level] : fonts[0]
      if run["bold"].flag { font = font.bold() }
      if run["italic"].flag { font = font.italic() }
      part.font = font
      let color = run[scheme == .dark ? "dark" : "light"].string
      if color.count == 7, let rgb = UInt32(color.dropFirst(), radix: 16) {
        part.foregroundColor = Color(
          red: Double(rgb >> 16) / 255,
          green: Double((rgb >> 8) & 255) / 255,
          blue: Double(rgb & 255) / 255)
      }
      #if !os(tvOS)
        if let url = URL(string: run["link"].string), ["https", "http"].contains(url.scheme ?? "") {
          part.link = url
        }
      #endif
      result.append(part)
    }
    return result
  }

  var body: some View {
    Text(descriptionText)
      .multilineTextAlignment(.center)
      .fixedSize(horizontal: false, vertical: true)
      .padding(.vertical, 8)
      .frame(maxWidth: .infinity, minHeight: 72, alignment: .center)
  }
}

private struct PlanTile: View {
  @EnvironmentObject private var model: Member
  let product: Value
  private var offer: Value { product["offer"] }
  private var labelPrice: Value? {
    product["prices"].items.filter { $0["months"].int > 0 }.min {
      $0["months"].int < $1["months"].int
    }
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
      let prefix =
        best["months"].int == lead["months"].int
        ? "" : best["months"].cycle + " " + best["total"].price + " · "
      Text(prefix + tr("折合月价") + " " + best["monthly"].price)
        .font(.footnote).foregroundStyle(.secondary)
    }
  }

  var body: some View {
    Block {
      VStack(alignment: .leading, spacing: 6) {
        Text(product.name).font(.headline)
        if let lead = offer["periods"].items.first {
          estimate(lead)
        } else if let labelPrice {
          Text(tr("标价") + " " + labelPrice["amount"].price + " / " + labelPrice["months"].cycle)
            .font(.title2)
        }
        Text(tr("{0} / 月   ·   {1} 台设备", product["quota"].bytes, product["devices"].int))
        let runs = model.snapshot["planText"][product.planID].items
        if !runs.isEmpty {
          PlanDescription(runs: runs)
        }
      }.padding(.vertical, 4)
      if let lead = offer["periods"].items.first {
        if let other = offer["periods"].items.dropFirst().first(where: {
          !$0["campaign"].string.isEmpty && $0["campaign"].string != lead["campaign"].string
        }) {
          Action(
            title: other["campaign"].string, icon: "tag",
            value: other["months"].cycle + " · " + other["total"].price
          ) {
            model.shop(product, months: other["months"].int)
          }
        }
      }
      if !offer["blocked"].string.isEmpty {
        Text(Failure(offer["blocked"].string).localizedDescription).foregroundStyle(.secondary)
      } else if labelPrice == nil {
        Text(tr("此套餐暂无可用周期")).foregroundStyle(.secondary)
      } else {
        Button {
          model.shop(product)
        } label: {
          Label(tr("立即购买"), systemImage: "cart").frame(maxWidth: .infinity)
        }.clientPrimaryAction()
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
      Button {
        model.sheet = .account
      } label: {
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
    Membership()
    ToolSection(title: tr("我的服务")) {
      Action(
        title: tr("设备管理"), icon: "desktopcomputer", iconBackground: .blue,
        value: "\(model.snapshot["devices"].items.count) / \(model.profile["devices"].int)"
      ) { model.sheet = .devices }
      Action(
        title: tr("钱包余额"), icon: "wallet.pass", iconBackground: .green,
        value: model.wallet["balance"].price
      ) {
        model.sheet = .wallet
      }
      Action(title: tr("订单记录"), icon: "doc.text", iconBackground: .orange) { model.sheet = .orders }
      Action(title: tr("兑换礼品卡"), icon: "gift", iconBackground: .red) { model.sheet = .redeem }
      ToolLink(page: .documents, icon: "book", iconBackground: .orange)
    }
    Block {
      ToolLink(page: .menu, icon: "gearshape", iconBackground: .gray)
    }
  }
}

struct AccountDetails: View {
  @EnvironmentObject private var model: Member
  @State private var exit = false
  var body: some View {
    Block {
      #if !os(tvOS)
        Action(title: tr("更换头像"), icon: "person.crop.circle", iconBackground: .indigo) {
          model.sheet = .avatar
        }
      #endif
      Action(title: tr("修改邮箱"), icon: "envelope", iconBackground: .blue) {
        model.sheet = .emailChange
      }
      Action(title: tr("修改密码"), icon: "lock", iconBackground: .gray) { model.sheet = .password }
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
