import SwiftUI

private func countText(_ count: Int) -> String {
  count > 99 ? "99+" : String(count)
}

private struct UnreadBubble: View {
  let count: Int
  var rootMenu = false
  var body: some View {
    if count > 0 {
      Text(verbatim: countText(count)).changingNumber(count)
        .font(.caption.bold()).monospacedDigit().fixedSize()
        .foregroundStyle(.white).padding(.horizontal, 6).padding(.vertical, 2)
        .background(rootMenu ? Color.fastAttention : Color.fast, in: Capsule())
        .accessibilityLabel(tr("{0} 条未读", count))
    }
  }
}

extension Member {
  var startingConnection: Bool {
    connecting && !connected && !recovering && switchingTo.isEmpty
  }
}

#if os(macOS)
private struct MacShortcut: View {
  let icon: String
  let count: Int
  var body: some View {
    Image(systemName: icon).font(.system(size: 16, weight: .medium))
      .frame(width: FCLayout.icon, height: FCLayout.icon).background(.regularMaterial, in: Circle())
      .overlay(alignment: .topTrailing) {
        UnreadBubble(count: count).scaleEffect(0.85).offset(x: 5, y: -3).allowsHitTesting(false)
      }.contentShape(Circle())
  }
}

private struct MacHomeMenu: View {
  @EnvironmentObject private var model: Member
  @State private var presented = false

  var body: some View {
    Button { presented.toggle() } label: { MacShortcut(icon: "ellipsis", count: 0) }
      .accessibilityLabel(tr("更多")).help(tr("更多"))
      .popover(isPresented: $presented, arrowEdge: .bottom) {
        VStack(alignment: .leading, spacing: 12) {
          #if FCP_SYSTEM_TUNNEL
            if !model.local {
              Toggle(tr("系统隧道 (TUN)"), isOn: Binding(
                get: { model.useTunnel },
                set: { value in Task { await model.changeTransport(value ? "tun" : "proxy") } }
              ))
              .toggleStyle(.switch)
              .disabled(model.connected || model.connecting || model.changingMode || model.pendingRestore || model.recovering)
              .help(tr("接管系统流量，连接失败时不切换到代理。"))
              Divider()
            }
          #endif
          #if !FCP_MAC_TUNNEL
            if !model.local && !model.tunnelActive && model.connected && !model.endpoint.isEmpty {
              Text(tr("本地 HTTP 代理  {0}", model.endpoint)).font(.footnote).textSelection(.enabled)
            }
          #endif
          Button {
            presented = false
            Task { await model.reload() }
          } label: {
            Label(tr("刷新账户"), systemImage: "arrow.clockwise")
              .frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
          }
          .buttonStyle(.plain)
          .disabled(model.connecting || model.changingMode)
        }
        .padding(16).frame(minWidth: 220)
      }
  }
}

private struct MacHomeMode: View {
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var scheme
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    HStack(spacing: 0) {
      ForEach(["rule", "global"], id: \.self) { mode in
        let selected = mode == model.routingMode
        Button {
          if !selected { Task { await model.setRoutingMode(mode) } }
        } label: {
          Text(mode == "rule" ? tr("智能分流") : tr("全局代理"))
            .font(.system(size: 14, weight: selected ? .semibold : .medium))
            .foregroundStyle(selected ? Color.primary : Color.secondary)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
      }
    }
    .background(alignment: model.routingMode == "global" ? .trailing : .leading) {
      Capsule().fill(scheme == .dark ? Color.white.opacity(0.18) : Color.white)
        .frame(width: 128).shadow(color: .black.opacity(0.1), radius: 2, y: 1)
    }
    .padding(2)
    .frame(width: 260, height: FCLayout.icon)
    .background(Color.primary.opacity(0.08), in: Capsule())
    .animation(reduceMotion ? nil : .easeOut(duration: 0.18), value: model.routingMode)
    .disabled(model.changingMode || model.connecting)
    .accessibilityElement(children: .contain)
    .accessibilityLabel(tr("分流方式"))
  }
}

private struct MacHomeCard<Content: View>: View {
  var radius: CGFloat = 26
  @ViewBuilder let content: () -> Content
  var body: some View {
    VStack(alignment: .leading, spacing: 8, content: content)
      .frame(maxWidth: .infinity, alignment: .leading)
      .background { FCPanelSurface(radius: radius) }
  }
}
#endif

struct MainTabs: View {
  #if !os(iOS)
    @Environment(\.colorScheme) private var scheme
  #endif
  var language: String = "system"
  @EnvironmentObject private var model: Member
  @ViewBuilder private func shortcut(_ index: Int) -> some View {
    if index == 0 {
      let count = model.inboxBadge
      Button {
        model.inboxTab = .all
        model.sheet = .notices
      } label: {
        #if os(iOS)
          FCToolbarSymbol("bell", side: 20)
        #elseif os(macOS)
          MacShortcut(icon: "bell", count: count)
        #else
          HStack(spacing: 4) {
            Image(systemName: "bell")
            UnreadBubble(count: count)
          }
        #endif
      }
      #if os(iOS)
        .buttonStyle(FCIconButton(badge: count > 0 ? countText(count) : ""))
      #endif
      .accessibilityLabel(tr(FCBrand.inbox))
        .accessibilityValue(count > 0 ? tr("{0} 条未读", count) : "")
      #if !os(iOS)
        if model.supportEnabled { SupportShortcut() }
      #endif
    } else if index == 1 {
      let count = model.snapshot["coupons"].items.filter(\.isAvailableCoupon).count
      Button {
        model.sheet = .coupons
      } label: {
        #if os(iOS)
          FCToolbarSymbol("ticket", side: 20)
        #elseif os(macOS)
          MacShortcut(icon: "ticket", count: count)
        #else
          HStack(spacing: 4) {
            Image(systemName: "ticket")
            UnreadBubble(count: count)
          }
        #endif
      }
      #if os(iOS)
        .buttonStyle(FCIconButton(badge: count > 0 ? countText(count) : ""))
      #endif
      .accessibilityLabel(tr("优惠券")).accessibilityValue(String(count))
    }
  }
  private func tabName(_ index: Int) -> String {
    return [tr(FCBrand.home), tr(FCBrand.store), tr(FCBrand.invite), tr(FCBrand.account)][index]
  }
  private func tabContent(_ index: Int, padding: CGFloat) -> some View {
    #if os(tvOS)
      let limit: CGFloat = index == 0 ? 1480 : panelWidth
    #else
      let limit = panelWidth
    #endif
    return VStack(alignment: .leading, spacing: FCLayout.gap) {
      switch index {
      case 0: Landing()
      case 1: Store()
      case 2: Referral()
      default: Profile()
      }
    }.frame(maxWidth: index == 1 ? .infinity : limit).padding(padding).frame(maxWidth: .infinity)
  }

  #if os(macOS)
    private var sidebar: some View {
      List(selection: Binding<Int?>(get: { model.tab }, set: { selection in
        if let selection { model.tab = selection }
      })) {
        ForEach(model.visibleTabs, id: \.self) { i in
          HStack(spacing: 4) {
            Label {
              Text(tabName(i))
            } icon: {
              Image(systemName: ["house", "bag", "person.2", "person"][i])
                .foregroundStyle(model.tab == i ? Color.primary : Color.fastInk(in: scheme))
            }
            Spacer(minLength: 0)
            UnreadBubble(count: model.tabUnread(i), rootMenu: true)
          }.tag(i)
        }
      }.listStyle(.sidebar).accentColor(.fast).navigationTitle("")
    }

    @ViewBuilder private var detail: some View {
      let content = Group {
        if let page = model.memberPath.last {
          VStack(spacing: 0) {
            HStack {
              Button { model.back(from: page) } label: {
                Label(tr("返回"), systemImage: "chevron.left")
              }
              .fcAction(.neutral, size: .small)
              .keyboardShortcut("[", modifiers: .command)
              Spacer()
            }.padding(.horizontal, 24).padding(.top, 12)
            destination(page)
              .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
          }
          .navigationTitle(page.title)
        } else if model.tab == 0 {
          GeometryReader { geo in
            ScrollView {
              VStack(spacing: 0) { Landing() }
                .frame(maxWidth: 520, minHeight: max(0, geo.size.height - 28))
                .padding(.horizontal, 24).padding(.vertical, 14)
                .frame(maxWidth: .infinity)
            }
            .background(Color(nsColor: .windowBackgroundColor))
            .accentColor(Color.fastInk(in: scheme))
          }.navigationTitle("")
        } else {
          ScrollView { tabContent(model.tab, padding: 24) }.navigationTitle(tabName(model.tab))
        }
      }
      let brand = ToolbarItem(placement: .navigation) {
        if model.memberPath.isEmpty && model.tab == 0 {
          HStack(spacing: 6) {
            BrandLogo().frame(width: 36, height: 36).accessibilityHidden(true)
            Text(verbatim: tr("快猫")).font(.system(size: 17, weight: .semibold))
          }.fixedSize()
        }
      }
      let item = ToolbarItem(placement: .primaryAction) {
        if model.memberPath.isEmpty {
          if model.tab == 0 {
            HStack(spacing: 10) {
              shortcut(0)
              MacHomeMenu()
            }.padding(.horizontal, 6).buttonStyle(.plain)
          } else if model.tab == 1 { shortcut(1).buttonStyle(.plain) }
        }
      }
      if #available(macOS 26, *) {
        content.toolbar {
          brand.sharedBackgroundVisibility(.hidden)
          item.sharedBackgroundVisibility(.hidden)
        }
      } else {
        content.toolbar { brand; item }
      }
    }
  #elseif os(iOS)
    @ViewBuilder private func scrollableTab(_ index: Int, centerY: CGFloat) -> some View {
      if index == 0 {
        GeometryReader { area in
          List {
            Landing(availableHeight: area.size.height, centerY: centerY - area.frame(in: .global).minY)
          }
          .listStyle(.plain)
          .modifier(HomeBackground())
        }
        .navigationBarTitleDisplayMode(.inline)
      } else {
        List {
          switch index {
          case 1: Store()
          case 2: Referral()
          default: Profile()
          }
        }.listStyle(.insetGrouped).environment(\.defaultMinListRowHeight, FCLayout.menu)
          .fcCardSpacing().coordinateSpace(name: "memberScroll")
      }
    }
    private var phoneTabs: some View {
      GeometryReader { window in
        let centerY = window.frame(in: .global).midY
          + (window.safeAreaInsets.bottom - window.safeAreaInsets.top) / 2
        TabView(selection: $model.tab) {
          ForEach(model.visibleTabs, id: \.self) { i in
            scrollableTab(i, centerY: centerY)
              .modifier(FCRootEdges())
              .refreshable { await model.reload() }
              .badge(model.tabUnread(i) > 0 ? Text(verbatim: countText(model.tabUnread(i))) : nil)
              .tabItem {
                Label(tabName(i), systemImage: ["house", "bag", "person.2", "person"][i])
              }
              .tag(i)
          }
        }
      }
      .navigationTitle(model.tab == 0 ? "" : tabName(model.tab))
      .navigationBarTitleDisplayMode(model.tab == 0 ? .inline : .large)
      .fcIconToolbar(placement: .navigationBarLeading) {
        if model.tab == 0 {
          HStack(spacing: 6) {
            BrandLogo().frame(width: 36, height: 36).accessibilityHidden(true)
            Text(verbatim: tr("快猫")).font(.headline).foregroundStyle(.primary)
              .lineLimit(1).dynamicTypeSize(...DynamicTypeSize.xxLarge)
          }
          .fixedSize()
          .labelStyle(.titleAndIcon)
        }
      }
      .fcIconToolbar(placement: .navigationBarTrailing) {
        if model.tab == 0 {
          HStack(spacing: 10) {
            shortcut(0)
            if model.supportEnabled { SupportShortcut() }
          }
        } else {
          shortcut(model.tab)
        }
      }
      .onValueChange(model.tab) { _, _ in Task { await model.reloadIfStale() } }
    }
  #endif

  @ViewBuilder private func destination(_ route: MemberPage) -> some View {
    switch route {
    case .tool(let page): ToolScreen(page: page).id(route)
    #if os(macOS)
      case .guide(let document): document.reader.id(route)
      case .order(let id): ServiceReceipt(id:id).id(route)
      case .resolver(let group): DNSAddressPage(group:group,form:model.dnsDraft).id(route)
    #endif
    #if os(tvOS)
      case .screen(.lines): RouteList()
    #endif
    case .screen(let page):
      SheetView(page: page).id(route)
        .navigationTitle(page.title)
        #if os(iOS)
          .navigationBarTitleDisplayMode(.inline)
        #endif
    }
  }

  var body: some View {
    #if os(macOS)
      Group {
        if #available(macOS 13, *) {
          NavigationSplitView {
            sidebar.navigationSplitViewColumnWidth(min: 136, ideal: 168, max: 200)
          } detail: {
            detail
          }
        } else {
          NavigationView {
            sidebar.listStyle(.sidebar).frame(minWidth: 136, idealWidth: 168, maxWidth: 200)
            detail
          }
        }
      }.onValueChange(model.tab) { _, _ in
        Task { await model.reloadIfStale() }
      }
    #elseif os(tvOS)
      NavigationStack(path: $model.memberPath) {
        // A focusable native row allows badge views on tvOS, where SwiftUI
        // tab items only render the title and icon.
        VStack(spacing: 20) {
          HStack(spacing: 22) {
            HStack(spacing: 14) {
              BrandLogo().frame(width: 52, height: 52)
              Text(verbatim: tr("快猫")).font(.title3.bold())
            }.frame(width: 328, alignment: .leading)
            Spacer(minLength: 0)
            ForEach(model.visibleTabs, id: \.self) { i in
              Button { model.tab = i } label: {
                HStack(spacing: 8) {
                  Label(tabName(i), systemImage: ["house", "bag", "person.2", "person"][i])
                  UnreadBubble(count: model.tabUnread(i), rootMenu: true)
                }.lineLimit(1).minimumScaleFactor(0.76)
              }
              .accessibilityAddTraits(model.tab == i ? .isSelected : [])
              .overlay(alignment: .bottom) {
                if model.tab == i {
                  Capsule().fill(Color.fastInk(in: scheme)).frame(width: 52, height: 5).offset(y: 8)
                }
              }
            }
            Spacer(minLength: 0)
            // Reserve both edges even on pages without shortcuts to keep the focus row stable.
            HStack(spacing: 22) { shortcut(model.tab) }
              .frame(width: 328, alignment: .trailing)
          }
          .font(.system(size: 32, weight: .semibold))
          .padding(.vertical, 14)
          .focusSection()
          ScrollView { tabContent(model.tab, padding: 20) }
            .id(model.tab)
            .refreshable { await model.reload() }
        }
        .navigationDestination(for: MemberPage.self, destination: destination)
        .onValueChange(model.tab) { _, _ in Task { await model.reloadIfStale() } }
      }
    #else
      // The tab bar belongs to the root only. Native pushes, including
      // nested NavigationLinks in tools, cover it without hiding UIKit views.
      if #available(iOS 16, *) {
        NavigationStack(path: $model.memberPath) {
          phoneTabs.navigationDestination(for: MemberPage.self, destination: destination)
        }
      } else {
        NavigationContainer { phoneTabs }
          .fullScreenCover(isPresented: Binding(
            get: { !model.memberPath.isEmpty },
            set: { if !$0 { model.memberPath.removeAll() } }
          )) {
            NavigationContainer {
              if let route = model.memberPath.last {
                destination(route).navigationBarItems(leading: Button {
                  model.back(from: route)
                } label: { Label(tr("返回"), systemImage: "chevron.left") })
              }
            }
          }
      }
    #endif
  }
}
struct SupportShortcut: View {
  @EnvironmentObject private var model: Member
  var body: some View {
    Button {
      model.sheet = .support
    } label: {
      #if os(iOS)
        FCToolbarSymbol("headphones", side: 20)
      #elseif os(macOS)
        MacShortcut(icon: "headphones", count: model.unread)
      #else
        HStack(spacing: 4) {
          Image(systemName: "headphones")
          UnreadBubble(count: model.unread)
        }
      #endif
    }
    #if os(iOS)
      .buttonStyle(FCIconButton(badge: model.unread > 0 ? countText(model.unread) : ""))
    #elseif os(macOS)
      .buttonStyle(.plain)
    #endif
    .accessibilityLabel(tr("在线客服"))
    .accessibilityValue(model.unread > 0 ? tr("{0} 条未读", model.unread) : "")
  }
}
#if os(tvOS)
  private struct TVPowerPress: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.isFocused) private var focused
    let connected: Bool

    func makeBody(configuration: Configuration) -> some View {
      configuration.label
        .overlay {
          if focused {
            Circle().strokeBorder(Color.accentColor, lineWidth: 5)
              .padding(connected ? 0 : 22).allowsHitTesting(false)
          }
        }
        .scaleEffect(reduceMotion ? 1 : configuration.isPressed ? 0.97 : focused ? 1.05 : 1)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.18), value: focused)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: configuration.isPressed)
    }
  }
#endif

struct ConnectionButton: View {
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var colorScheme
  var compact = false

  #if os(iOS) || os(macOS)
    private var powerLabelFont: Font { HomeStyle.detail }
    private var iconSize: CGFloat { (compact ? 40 : 48) * HomeStyle.powerScale }
  #else
    private var iconSize: CGFloat { 74 }
    private var powerLabelFont: Font { .callout.weight(.semibold) }
  #endif

  private var diameter: CGFloat {
    #if os(tvOS)
      return 320
    #else
      return HomeStyle.powerDiameter(compact: compact)
    #endif
  }

  private var inTransition: Bool {
    #if os(macOS) && !FCP_MAC_TUNNEL
      if model.pendingRestore { return true }
    #endif
    return model.connecting || model.recovering || !model.switchingTo.isEmpty
  }

  private var ink: Color {
      if model.recovering { return .orange }
      if inTransition && !model.startingConnection { return .secondary }
      if model.connected { return .fast }
      return colorScheme == .dark
        ? Color(red: 0.22, green: 0.27, blue: 0.36)
        : Color(red: 0.88, green: 0.91, blue: 0.96)
  }

  var body: some View {
      let foreground: Color = model.connected || (inTransition && !model.startingConnection) || colorScheme == .dark
        ? .white : Color(red: 0.24, green: 0.31, blue: 0.43)
    Button {
      #if os(iOS)
        Feedback.press()
      #endif
      Task {
        let wasConnected = model.connected
        await model.toggle()
        #if os(iOS)
          if !wasConnected && !model.connected && (model.failedGroup || model.message != nil) {
            Feedback.result(.error)
          }
        #endif
      }
    } label: {
      ZStack {
        #if !os(tvOS)
          let inset: CGFloat = (compact ? 16 : 22) * HomeStyle.powerScale
          let captionWidth = (diameter - 2 * inset) * 0.8
        #else
          let inset: CGFloat = 36
        #endif
        if model.connected && !inTransition {
          Circle().fill(ink.opacity(0.07))
          Circle().fill(ink.opacity(0.12)).padding(inset / 2)
        }
        #if os(iOS)
          FCGlassSurface(fill: ink)
            .environment(\.isEnabled, model.startingConnection || !model.connecting)
            .shadow(color: !model.connected && (!inTransition || model.startingConnection) ? Color.fast.opacity(0.24) : .clear,
                    radius: 12, y: 5)
            .padding(inset)
        #elseif os(macOS)
          Circle().fill(ink)
            .overlay(Circle().stroke(.white.opacity(0.14), lineWidth: 1))
            .shadow(color: !model.connected && (!inTransition || model.startingConnection) ? Color.fast.opacity(0.24) : .clear,
                    radius: 12, y: 5).padding(inset)
        #else
          Circle().fill(ink).padding(inset)
            .shadow(color: model.connected ? .clear : Color.fast.opacity(0.22), radius: 12, y: 5)
        #endif
        if model.connecting {
          #if !os(tvOS)
            if model.startingConnection {
              VStack(spacing: 7) {
                ProgressView().controlSize(.large).tint(foreground)
                  .frame(width: iconSize, height: iconSize)
                Text(tr("连接中···"))
                  .font(powerLabelFont).lineLimit(1).minimumScaleFactor(0.7)
                  .frame(maxWidth: captionWidth)
                  .foregroundStyle(foreground)
              }
            } else {
              ProgressView().tint(foreground)
            }
          #else
            VStack(spacing: 7) {
              ProgressView().tint(foreground)
              if model.startingConnection { Text(tr("连接中···")).font(.callout.bold()).foregroundStyle(foreground) }
            }
          #endif
        } else {
          VStack(spacing: 7) {
            Image(systemName: "power").resizable().scaledToFit()
              .font(.footnote.weight(.semibold))
              .frame(width: iconSize, height: iconSize)
            if !inTransition {
              if model.connected, let start = model.connectedAt {
                TimelineView(.periodic(from: start, by: 1)) { tick in
                  let n = max(0, Int(tick.date.timeIntervalSince(start)))
                  Text(verbatim: String(format: "%02d:%02d:%02d", n / 3600, n / 60 % 60, n % 60))
                    .monospacedDigit().changingNumber(n)
                }
              } else if !model.connected {
                #if os(iOS)
                  if #available(iOS 16, *) {
                    ViewThatFits(in: .horizontal) {
                      Text(tr("点击连接")).fixedSize()
                      Text(tr("连接"))
                    }
                  } else {
                    Text(InterfaceLanguage.usesEnglish ? tr("连接") : tr("点击连接"))
                  }
                #else
                  Text(InterfaceLanguage.usesEnglish ? tr("连接") : tr("点击连接"))
                #endif
              }
            }
          }
          .font(powerLabelFont)
          #if !os(tvOS)
            .minimumScaleFactor(0.7)
            .frame(maxWidth: captionWidth)
          #endif
          .foregroundStyle(foreground)
          .lineLimit(1)
        }
      }
      .frame(width: diameter, height: diameter)
      .contentShape(Circle())
    }
    .accessibilityLabel(model.connected ? tr("断开连接") : tr("点击连接"))
    .accessibilityValue(model.startingConnection ? tr("连接中···") : model.connectionTitle)
    #if os(iOS)
      .buttonStyle(PowerPress())
      .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: ink)
      .onValueChange(model.connected) { old, new in
        if new && !old { Feedback.result(.success) }
      }
    #elseif os(tvOS)
      .buttonStyle(TVPowerPress(connected: model.connected))
      .buttonBorderShape(.capsule)
      .focusEffectDisabled()
    #else
      .buttonStyle(PowerPress())
      .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: ink)
    #endif
    .disabled(model.connecting)
  }
}

struct Landing: View {
  @EnvironmentObject private var model: Member
  #if os(iOS)
    var availableHeight: CGFloat = 0
    var centerY: CGFloat = 0
  #endif

  var body: some View {
    #if os(iOS)
      HomeDashboard(availableHeight: availableHeight, centerY: centerY) {
        HomeInformation()
      }
      .listRowBackground(Color(uiColor: .systemGroupedBackground))
      .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 16))
      .listRowSeparator(.hidden)
    #elseif os(macOS)
      HomeInformation()
      Spacer(minLength: 12)
      connection
      Spacer(minLength: 12)
      MacHomeMode()
      Spacer(minLength: 12)
      MacHomeCard(radius: 24) {
        HomeRouteButton().padding(.horizontal, 16).padding(.vertical, 6)
          .frame(minHeight: FCLayout.node)
      }
      Spacer(minLength: 12)
      if !model.selectionProblem.isEmpty { selectionHelp }
    #else
      // Keep the power control and the current selection in the same focus area
      // even when the plan contains several lines of renewal information.
      HStack(spacing: 80) {
        connection.frame(width: 440).focusSection()
        VStack(alignment: .leading, spacing: 40) {
          HomeInformation()
          Picker(selection: Binding(get: { model.routingMode },
            set: { next in Task { await model.setRoutingMode(next) } })) {
            Text(tr("智能分流")).tag("rule")
            Text(tr("全局代理")).tag("global")
          } label: { Text(tr("分流方式")) }
            .pickerStyle(.segmented).labelsHidden()
            .disabled(model.changingMode || model.connecting)
          HomeRouteButton()
          selectionHelp
        }.focusSection()
      }.frame(minHeight: 610)
    #endif
    #if os(iOS)
      Block { selectionHelp }
    #endif
    FeaturedOffer()
  }

  #if !os(iOS)
    private var connection: some View {
      VStack(spacing: FCLayout.gap) {
        ConnectionButton()
        #if os(macOS) && !FCP_MAC_TUNNEL
          if model.pendingRestore {
            Button(tr("取消恢复")) { Task { await model.cancelResume() } }.fcAction(.neutral, size: .medium)
          }
        #endif
        Text(model.startingConnection ? tr("未连接") : model.connectionTitle)
          #if os(macOS)
            .font(HomeStyle.heading)
          #else
            .font(.title2.bold())
          #endif
          .foregroundStyle(model.recovering ? Color.orange : model.connected ? Color.green : Color.primary)
        if model.local { Text(tr("本地演练 · 仅访问测试服务")).font(.footnote).foregroundStyle(.secondary) }
      }.frame(maxWidth: .infinity)
    }
  #endif

  @ViewBuilder private var selectionHelp: some View {
    if !model.selectionProblem.isEmpty {
        Text(model.selectionMessage)
          .font(.footnote).foregroundStyle(.secondary)
        if model.selectionProblem == "no_authorized_line" {
          Button(tr("刷新账户")) { Task { await model.reload() } }.fcAction(.secondary, size: .medium)
          if model.supportEnabled { Button(tr("在线客服")) { model.sheet = .support }.fcAction(.neutral, size: .medium) }
        } else if model.selectionProblem == "group_empty" && !model.connected
          && !model.network["manual_only"].flag
        {
          Button(tr(FCBrand.auto)) { Task { await model.choose("", connect: true) } }.fcAction(.primary)
        }
    }
  }
}
private struct PlanActions: View {
  @EnvironmentObject private var model: Member
  let renew: Bool
  let canAdvance: Bool
  @Binding var advance: Bool

  var body: some View {
    FCButtonGroup {
      if renew { renewButton.fcAction(.primary) }
      if canAdvance { advanceButton.fcAction(renew ? .secondary : .primary) }
    }
  }

  private var renewButton: some View {
    Button { model.shop(model.plan) } label: {
      Text(tr("续费套餐"))
    }
  }

  private var advanceButton: some View {
    Button { advance = true } label: {
      Text(tr("开启新周期"))
    }
  }
}

private struct HomeInformation: View {
  @EnvironmentObject private var model: Member
  @Environment(\.accessibilityReduceMotion) private var reduce
  var body: some View {
    #if os(iOS)
      cards
    #elseif os(macOS)
      MacHomeCard {
        cards.fixedSize(horizontal: false, vertical: true)
          .padding(.horizontal, 16).padding(.vertical, 10).frame(minHeight: 146)
      }
    #else
      Block { cards.frame(minHeight: FCLayout.info - 40) }
    #endif
  }

  @ViewBuilder private var cards: some View {
    let account = model.profile
    let remaining = account["expires"].int - Int(Date().timeIntervalSince1970)
    let healthy = remaining > 3 * 86400 && account["used"].int < account["quota"].int
    let offline = !model.connected && !model.recovering && model.switchingTo.isEmpty
    let visible = healthy && offline && !model.homeAnnouncements.isEmpty
    ZStack {
      Membership(showActions: false)
        #if !os(iOS)
          .frame(height: visible ? 0 : nil)
        #endif
        .opacity(visible ? 0 : 1).accessibilityHidden(visible).allowsHitTesting(!visible)
      AnnouncementBanner(showHome: visible)
        #if !os(iOS)
          .frame(height: visible ? nil : 0)
        #endif
        .opacity(visible ? 1 : 0).accessibilityHidden(!visible).allowsHitTesting(visible)
    }
    .frame(maxWidth: .infinity)
    .animation(reduce ? nil : .easeInOut(duration: 0.2), value: visible)
  }
}

private struct MembershipContainer<Content: View>: View {
  let wrap: Bool
  @ViewBuilder let content: () -> Content
  var body: some View {
    if wrap { ClientActionCard { content() } }
    else { VStack(alignment: .leading, spacing: 6) { content() }.frame(maxWidth: .infinity, alignment: .leading) }
  }
}

private struct HomePlanSummary: View {
  @EnvironmentObject private var model: Member
  @State private var refreshing = false
  let name: String
  let account: Value
  let active: Bool
  let days: Int
  var refreshable = true

  var body: some View {
    let quota = max(0, account["quota"].int)
    let used = max(0, account["used"].int)
    let fraction = quota > 0 ? min(1, Double(used) / Double(quota)) : 0
    let tint: Color = fraction >= 1 ? .red : fraction >= 0.9 ? .orange : .accentColor
    let expiry = Date(timeIntervalSince1970: Double(account["expires"].int))
    let reset = Date(timeIntervalSince1970: Double(account["reset_at"].int))
    let calendar = Calendar.current
    let untilReset = calendar.dateComponents([.day], from: calendar.startOfDay(for: Date()),
                                             to: calendar.startOfDay(for: reset)).day ?? 0
    let summary = VStack(alignment: .leading, spacing: 4) {
      HStack {
        Text(name).font(.headline).fixedSize(horizontal: false, vertical: true)
        Spacer(minLength: 4)
        if refreshing { ProgressView().controlSize(.small) }
      }
      let date = account["expires"].date + " " + expiry.formatted(.dateTime.hour().minute().locale(InterfaceLanguage.appLocale))
      Text(account["expires"].int == 253402271999 ? tr("长期有效") :
        (active ? tr("{0} 到期", date) + " · " + tr("剩余 {0} 天", days) : tr("套餐已到期") + " · " + date))
        .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
        .font(.footnote.weight(!active || days < 7 ? .semibold : .regular))
        .foregroundStyle(!active ? Color.red : days < 7 ? Color.orange : Color.primary)
      if active && reset > Date() && reset < expiry {
        Text(untilReset == 0 ? tr("今天重置流量") : tr("{0} 天后重置流量", untilReset))
          .font(.footnote).foregroundStyle(.secondary)
      }
      if quota > 0 {
        HStack(spacing: 8) {
          ProgressView(value: fraction).tint(tint).accessibilityLabel(tr("已用流量"))
          Text(fraction.formatted(.percent.precision(.fractionLength(0)).rounded(rule: .down)))
            .font(.caption.bold()).foregroundStyle(tint).accessibilityHidden(true)
        }.padding(.top, 6)
        Text(tr("已用流量 {0} / 总流量 {1}", Value.number(used).bytes, account["quota"].bytes))
          .font(.footnote.weight(.medium)).foregroundStyle(fraction >= 0.9 ? tint : Color.primary)
      }
    }.monospacedDigit().frame(maxWidth: .infinity, alignment: .leading)
      .multilineTextAlignment(.leading).contentShape(Rectangle())
    if refreshable {
      Button {
        guard !refreshing else { return }
        refreshing = true
        Task {
          defer { refreshing = false }
          await model.reload()
        }
      } label: { summary }
      #if os(tvOS)
        .buttonStyle(.bordered)
      #else
        .buttonStyle(.plain)
      #endif
      .accessibilityHint(tr("刷新套餐信息"))
    } else {
      summary
    }
  }
}

struct Membership: View {
  var showActions = true
  @EnvironmentObject private var model: Member
  @State private var advance = false

  private var browsePlans: some View {
    Button(tr(FCBrand.plans)) { model.tab = 1 }.fcAction(.primary)
  }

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
    let name = a.localized("plan_name").isEmpty ? p.localized("name") : a.localized("plan_name")
    MembershipContainer(wrap: showActions) {
      if a["expires"].int > 0 {
        HomePlanSummary(name: name.isEmpty ? tr("当前套餐") : name, account: a,
                        active: active, days: days, refreshable: !showActions)
          .padding(.vertical, showActions ? 0 : 4)
        #if !os(iOS)
          if showActions {
            let left = max(0, a["quota"].int - max(0, a["used"].int))
            Text(tr("剩余流量") + " " + Value.number(left).bytes + " · " + a.planBandwidth)
              .font(.footnote).foregroundStyle(.secondary)
          }
        #endif
        let canAdvance = model.snapshot["can_advance"].flag
        if renew || canAdvance {
          if showActions {
            PlanActions(renew: renew, canAdvance: canAdvance, advance: $advance)
          }
        } else if !active && model.visibleTabs.contains(1) {
          browsePlans
        }
      } else {
        Text(tr("尚未开通套餐")).font(.headline)
        if model.visibleTabs.contains(1) { browsePlans }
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
  @State private var available: CGFloat = 0

  // Measure the full content area outside the capped grid. Resizing a window,
  // sidebar or Split View must be able to increase the number of columns again.
  private struct Width: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
      value = max(value, nextValue())
    }
  }

  var body: some View {
    AnnouncementBanner(store: true)
    let products = model.catalog.filter { $0["visible"].flag }
    if products.isEmpty {
      Text(tr("暂无可购买的套餐")).foregroundStyle(.secondary)
    } else {
      let gap = FCLayout.gap
      let count = min(products.count, max(1, Int((available + gap) / (FCLayout.planMin + gap))))
      let column = GridItem(.flexible(minimum: 0, maximum: FCLayout.planMax), spacing: gap, alignment: .top)
      LazyVGrid(columns: Array(repeating: column, count: count), spacing: gap) {
        ForEach(products, id: \.planID) { product in
          PlanTile(product: product)
        }
      }
      .frame(maxWidth: CGFloat(count) * (FCLayout.planMax + gap) - gap)
      .frame(maxWidth: .infinity)
      .background(GeometryReader { proxy in
        Color.clear.preference(key: Width.self, value: proxy.size.width)
      })
      .onPreferenceChange(Width.self) { available = $0 }
      #if os(iOS)
        .listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Color.clear)
      #endif
    }
  }
}

// A grid may contain several plans in one List row. Each plan needs its
// own background, hit targets and insets rather than another nested Section.
private struct PlanSurface<Content: View>: View {
  @ViewBuilder var content: () -> Content
  var body: some View {
    #if os(iOS)
      VStack(alignment: .leading, spacing: FCDesignTokens.actionGap, content: content)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(FCDesignTokens.inset)
        .background(Color(uiColor: .secondarySystemGroupedBackground),
                    in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        .buttonStyle(.plain)
    #else
      Block(content: content)
    #endif
  }
}

struct PlanDescription: View {
  @Environment(\.colorScheme) private var scheme
  let runs: [Value]
  var article = false

  @State private var naturalWidth: CGFloat?

  private struct DescriptionWidth: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
      value = max(value, nextValue())
    }
  }

  private struct ParagraphGroup {
    let alignment: TextAlignment
    var text = AttributedString()
  }

  #if os(tvOS)
    // A full article may be a single run. Give the remote shorter reading
    // stops, retaining the original attributes, alignment and graphemes.
    private func readingBlocks(_ group: ParagraphGroup) -> [ParagraphGroup] {
      let characters = group.text.characters
      var start = characters.startIndex
      var blocks = [ParagraphGroup]()
      while start < characters.endIndex {
        let limit = characters.index(start, offsetBy: 144, limitedBy: characters.endIndex) ?? characters.endIndex
        var end = limit
        if limit < characters.endIndex {
          let chunk = characters[start..<limit]
          if let split = chunk.lastIndex(where: { $0.isNewline })
              ?? chunk.lastIndex(where: { $0.isWhitespace || "。！？；".contains($0) }) {
            end = characters.index(after: split)
          }
        }
        blocks.append(ParagraphGroup(alignment: group.alignment, text: AttributedString(group.text[start..<end])))
        start = end
      }
      return blocks
    }
  #endif

  private var groups: [ParagraphGroup] {
    var result = [ParagraphGroup]()
    let fonts: [Font] = [article ? .body : .subheadline, .largeTitle, .title, .title2, .title3, .headline, .footnote]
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
      let align = run["align"].string
      let alignment: TextAlignment = align == "right" ? .trailing : align == "center" ? .center : .leading
      if result.last?.alignment != alignment {
        // The SDK appends the paragraph separator to the preceding styled run.
        if let last = result.indices.last, result[last].text.characters.last == "\n" {
          result[last].text.characters.removeLast()
        }
        result.append(ParagraphGroup(alignment: alignment))
      }
      result[result.count - 1].text.append(part)
    }
    #if os(tvOS)
      if article { return result.flatMap(readingBlocks) }
    #endif
    return result
  }

  var body: some View {
    let paragraphs = groups
    VStack(spacing: 0) {
      ForEach(paragraphs.indices, id: \.self) { index in
        let group = paragraphs[index]
        Text(group.text)
          .multilineTextAlignment(group.alignment)
          .fixedSize(horizontal: false, vertical: true)
          .background {
            if !article {
            // Measure the unwrapped rich text so editing, rotation and Dynamic Type can grow the block.
            Text(group.text).fixedSize().hidden()
              .background(GeometryReader { proxy in
                Color.clear.preference(key: DescriptionWidth.self, value: proxy.size.width)
              })
              .allowsHitTesting(false).accessibilityHidden(true)
            }
          }
          .frame(maxWidth: .infinity, alignment: group.alignment == .trailing ? .trailing :
            group.alignment == .center ? .center : .leading)
          #if os(tvOS)
            .tvReadingFocus(article)
            .padding(.vertical, article ? 12 : 0)
          #endif
      }
    }
    .frame(maxWidth: naturalWidth)
    .onPreferenceChange(DescriptionWidth.self) { width in
      naturalWidth = width > 0 ? ceil(width) : nil
    }
    .padding(.vertical, 8)
    .frame(maxWidth: .infinity, minHeight: article ? 0 : FCLayout.description, alignment: .center)
  }
}

private struct PlanTile: View {
  #if os(iOS)
    private let cardSpacing = FCDesignTokens.actionGap
  #else
    private let cardSpacing: CGFloat = 6
  #endif
  @EnvironmentObject private var model: Member
  let product: Value
  private var offer: Value { product["offer"] }
  private var labelPrice: Value? {
    product["prices"].items.filter { $0["months"].int > 0 }.min {
      $0["months"].int < $1["months"].int
    }
  }

  @Environment(\.dynamicTypeSize) private var typeSize

  @Environment(\.colorScheme) private var scheme
  private var featureBackground: Color {
    #if os(iOS)
      Color(uiColor: .tertiarySystemGroupedBackground)
    #else
      Color.primary.opacity(0.07)
    #endif
  }

  private func feature(_ icon: String, _ title: String, _ value: String) -> some View {
    VStack(spacing: 6) {
      Image(systemName: icon).font(.title3).foregroundStyle(Color.fastInk(in: scheme))
      Text(value).font(.footnote.bold()).multilineTextAlignment(.center)
    }.frame(maxWidth: .infinity, minHeight: FCLayout.feature - 20)
      .padding(.vertical, 10).padding(.horizontal, 4)
      .background(featureBackground, in: RoundedRectangle(cornerRadius: 12))
      .accessibilityElement(children: .ignore).accessibilityLabel(title + ", " + value)
  }

  private func priceRow(_ price: String, _ cycle: String) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: 5) {
      #if os(iOS)
        Text(price).font(.title.bold()).foregroundStyle(Color.fastInk(in: scheme))
        Text("/ " + cycle).font(.subheadline).foregroundStyle(.secondary)
      #else
        Text(verbatim: price).font(.title.bold()).foregroundStyle(Color.fastInk(in: scheme))
          .monospacedDigit().lineLimit(1).minimumScaleFactor(0.72).layoutPriority(1)
        Text(verbatim: "/ " + cycle).font(.subheadline).foregroundStyle(.secondary)
          .fixedSize(horizontal: false, vertical: true)
      #endif
    }.fixedSize(horizontal: false, vertical: true)
  }

  @ViewBuilder private func estimate(_ lead: Value) -> some View {
    if !lead["campaign"].string.isEmpty {
      VStack(alignment: .leading, spacing: 4) { CampaignInfo(offer: lead) }
        .frame(maxWidth: .infinity, alignment: .leading).padding(12)
        .background(Color.fast.opacity(0.08), in: RoundedRectangle(cornerRadius: 12))
    }
    priceRow(lead["total"].price, lead["months"].cycle)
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
    PlanSurface {
      VStack(alignment: .leading, spacing: cardSpacing) {
        Text(product.localized("name")).font(.title3.weight(.medium))
        if let lead = offer["periods"].items.first {
          VStack(alignment: .leading, spacing: 8) { estimate(lead) }
        } else if let labelPrice {
          #if os(iOS)
            priceRow(tr("标价") + " " + labelPrice["amount"].price, labelPrice["months"].cycle)
          #else
            VStack(alignment: .leading, spacing: 2) {
              Text(tr("标价")).font(.footnote).foregroundStyle(.secondary)
              priceRow(labelPrice["amount"].price, labelPrice["months"].cycle)
            }
          #endif
        }
        let speed = product["bandwidth_mbps"].int
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: typeSize >= .xxLarge ? 1 : 3), spacing: 10) {
          feature("cloud", tr("套餐流量"), product["quota"].bytes)
          feature("speedometer", tr("单设备带宽"), speed > 0 ? "\(speed) Mbps" : tr("不限速"))
          feature("desktopcomputer", tr("设备数量"), tr("{0} 台", product["devices"].int))
        }
        let englishRuns = model.snapshot["planTextEN"][product.planID].items
        let runs = InterfaceLanguage.usesEnglish && !englishRuns.isEmpty
          ? englishRuns : model.snapshot["planText"][product.planID].items
        if !runs.isEmpty {
          PlanDescription(runs: runs)
        }
      }
      #if !os(iOS)
        .padding(.vertical, 4)
      #endif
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
      if !offer["blocked"].string.isEmpty && offer["blocked"].string != "credit_unverified" {
        Text(Failure(offer["blocked"].string).localizedDescription).foregroundStyle(.secondary)
      } else if labelPrice == nil {
        Text(tr("此套餐暂无可用周期")).foregroundStyle(.secondary)
      } else {
        Button {
          model.shop(product)
        } label: {
          Label(tr("立即购买"), systemImage: "cart")
            #if !os(iOS)
              .frame(maxWidth: .infinity)
            #endif
        }.clientPrimaryAction(sweep: true)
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
  #if os(iOS)
    @State private var compactHeader = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
  #endif
  @Environment(\.dynamicTypeSize) private var typeSize

  @ViewBuilder private var accountSummary: some View {
    let address = Text(verbatim: model.profile["email"].string)
      .font(.subheadline).foregroundStyle(.secondary)
      .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
    #if os(tvOS)
      let side: CGFloat = 80
    #else
      let side: CGFloat = 52
    #endif
    let avatar = ProfilePicture(encoded: model.profile["avatar"].string, side: side)
      .overlay(Circle().strokeBorder(Color.primary.opacity(0.08), lineWidth: 0.5))
    let title = Text(tr("账号信息")).font(.headline)
    let arrow = Image(systemName: "chevron.forward").foregroundStyle(.secondary).accessibilityHidden(true)
    let inline = HStack(spacing: 20) {
      avatar
      VStack(alignment: .leading, spacing: 4) {
        title
        address
      }.frame(maxWidth: .infinity, alignment: .leading)
      arrow
    }
    let stacked = VStack(alignment: .leading, spacing: 8) {
      HStack(spacing: 20) {
        avatar
        title.frame(maxWidth: .infinity, alignment: .leading)
        arrow
      }
      address
    }
    if #available(iOS 16, macOS 13, *) {
      ViewThatFits(in: .horizontal) {
        inline
        stacked
      }
    } else if typeSize >= .xxLarge {
      stacked
    } else {
      inline
    }
  }
  @EnvironmentObject private var model: Member
  var body: some View {
    Block {
      Button {
        model.sheet = .account
      } label: {
        accountSummary.frame(minHeight: FCLayout.detail).contentShape(Rectangle())
      }
      #if os(iOS)
        .buttonStyle(.plain)
        .background(GeometryReader { proxy in
          let hidden = proxy.frame(in: .named("memberScroll")).maxY < 4
          Color.clear.onValueChange(hidden) { _, value in compactHeader = value }
            .onAppear { compactHeader = hidden }
        })
        .onDisappear { compactHeader = true }
        .contextMenu {
          Button(tr("复制邮箱")) { model.feedback.copy(model.profile["email"].string, confirmation: FCInteraction.email) }
        }
      #elseif os(macOS)
        .buttonStyle(.plain)
        .contextMenu {
          Button(tr("复制邮箱")) { model.feedback.copy(model.profile["email"].string, confirmation: FCInteraction.email) }
        }
      #endif
    }
    #if os(iOS)
      .toolbar {
        ToolbarItem(placement: .principal) {
          if compactHeader && typeSize < .xxLarge {
            HStack(spacing: 6) {
              ProfilePicture(encoded: model.profile["avatar"].string, side: 26)
              Text(model.profile["email"].string).lineLimit(1).truncationMode(.middle).font(.subheadline.weight(.medium))
            }.transition(reduceMotion ? .identity : .opacity)
          }
        }
      }
    #endif
    Membership()
    ToolSection(title: tr("我的服务"), menu: true) {
      Action(title: tr("订单记录"), icon: "doc.text", iconBackground: .orange) { model.sheet = .orders }
      Action(title: tr("设备管理"), icon: "desktopcomputer", iconBackground: .blue) { model.sheet = .devices }
      ToolLink(page: .traffic, icon: "chart.bar.fill", iconBackground: .indigo)
      Action(title: tr("钱包余额"), icon: "wallet.pass", iconBackground: .green, value: model.wallet["balance"].price) {
        model.sheet = .wallet
      }
      ToolLink(page: .documents, icon: "book", iconBackground: .orange)
      Action(title: tr("兑换礼品卡"), icon: "gift", iconBackground: .red) { model.sheet = .redeem }
    }
    #if os(iOS)
      Section {
        ToolLink(page: .menu, icon: "gearshape", iconBackground: .gray)
      } footer: {
        MemberVersionLink()
      }
    #else
      Block(menu: true) { ToolLink(page: .menu, icon: "gearshape", iconBackground: .gray) }
      MemberVersionLink()
    #endif
  }
}

struct AccountDetails: View {
  @EnvironmentObject private var model: Member
  @State private var exit = false
  var body: some View {
    Block(menu: true) {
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
    #if os(iOS)
      VStack(spacing: FCDesignTokens.pairGap) { accountActions }
        .environment(\.fcGroupedGlass, true)
        .fcStandalone()
    #else
      VStack(spacing: FCLayout.gap) { accountActions }
    #endif
  }

  private func accountButton(_ title: String, action: @escaping () -> Void) -> some View {
    Button(title, role: .destructive, action: action).fcAction(.destructive)
  }

  @ViewBuilder private var accountActions: some View {
    accountButton(tr("退出登录")) { exit = true }
      .alert(tr("退出登录？"), isPresented: $exit) {
        Button(tr("取消"), role: .cancel) {}
        Button(tr("退出登录"), role: .destructive) { Task { await model.logout() } }
      } message: {
        Text(tr("本机将断开连接。退出成功后释放设备名额。"))
      }
    accountButton(tr("注销账户")) { model.sheet = .closure }
  }
}

extension Value {
  var planBandwidth: String {
    let speed = self["bandwidth_mbps"].int
    return tr("单设备带宽") + "  " + (speed > 0 ? "\(speed) Mbps" : tr("不限速"))
  }
}

struct MemberVersionLink: View {
  @EnvironmentObject private var model: Member

  var body: some View {
    if let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String {
      #if os(macOS)
        Button { model.visit(.tool(.about)) } label: { label(version) }.buttonStyle(.plain)
      #else
        NavigationLink(destination: ToolScreen(page: .about)) { label(version) }
          #if os(iOS)
            .buttonStyle(.plain)
          #endif
      #endif
    }
  }

  private func label(_ version: String) -> some View {
    ClientVersionLabel(version: version)
  }
}

struct ClientVersionLabel: View {
  let version: String
  @EnvironmentObject private var model: Member

  var body: some View {
    HStack(spacing: 6) {
      Text(tr("当前版本：V{0}", version)).font(.caption).foregroundStyle(.secondary)
      if !model.update.fields.isEmpty {
        Circle().fill(.red).frame(width: 7, height: 7)
          .accessibilityLabel(tr("发现新版本 {0}", model.update["version"].string))
      }
    }.frame(maxWidth: .infinity, minHeight: FCLayout.icon).contentShape(Rectangle())
  }
}
