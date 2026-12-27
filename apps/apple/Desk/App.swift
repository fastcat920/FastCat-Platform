import SwiftUI

@main struct FastCatDeskApp: App {
  @UIApplicationDelegateAdaptor(MobileNoticeDelegate.self) private var delegate
  var body: some Scene { WindowGroup { DeskRoot() } }
}
enum DeskTab: Hashable { case conversations, customers, notices, account }

struct DeskRoute: Hashable {
  enum Kind: Hashable { case chat, preview, customer }
  let id: String
  let label: String
  let kind: Kind

  init(_ route: DeskRoute, kind: Kind) {
    id = route.id
    label = route.label
    self.kind = kind
  }
  init(_ item: Value, kind: Kind? = nil) {
    id = item.id
    label = item["label"].string
    self.kind = kind ?? (item["mine"].flag && !item["closed"].flag ? .chat : .preview)
  }
}

struct DeskRoot: View {
  @StateObject private var model = DeskModel()
  @Environment(\.scenePhase) private var phase

  @ViewBuilder private func conversation(_ route: DeskRoute) -> some View {
    switch route.kind {
    case .chat:
      DeskConversation(route: route)
    case .preview:
      DeskPreview(route: route)
    case .customer:
      DeskCustomer(route: route)
    }
  }

  @ViewBuilder private var queue: some View {
    if !model.ready {
      ProgressView()
    } else if !model.logged {
      SeatLogin().navigationTitle(tr("FastCat 客服"))
    } else {
      TabView(selection: $model.tab) {
        DeskQueue(customers: false)
          .tabItem { Label(tr("会话"), systemImage: "bubble.left.and.bubble.right") }
          .tag(DeskTab.conversations)
        DeskQueue(customers: true)
          .tabItem { Label(tr("客户"), systemImage: "person.2") }
          .tag(DeskTab.customers)
        ScrollView {
          VStack(alignment: .leading, spacing: 18) { AccountNotices() }.padding(18)
        }
        .tabItem { Label(tr("通知"), systemImage: "bell") }
        .badge(model.noticeUnread)
        .tag(DeskTab.notices)
        DeskAccount()
          .tabItem { Label(tr("我的"), systemImage: "person.crop.circle") }
          .tag(DeskTab.account)
      }
      .navigationTitle(
        model.tab == .conversations ? tr("接待队列") : model.tab == .customers ? tr("我的客户") : model.tab == .notices ? tr("通知") : tr("我的")
      )
      .toolbar {
        ToolbarItem(placement: .topBarLeading) {
          BrandLogo()
            .frame(width: 36, height: 36).accessibilityLabel("FastCat")
        }
        ToolbarItemGroup(placement: .topBarTrailing) {
          if model.tab == .conversations || model.tab == .customers {
            Button {
              Task { await model.load() }
            } label: {
              Label(tr("刷新"), systemImage: "arrow.clockwise")
            }
          }
        }
      }
    }
  }

  @ViewBuilder private var navigation: some View {
    if #available(iOS 16, *) {
      NavigationStack(path: $model.path) {
        // Keep one destination attached while the queue switches between loading, login and list.
        VStack(spacing: 0) { queue }
          .navigationDestination(for: DeskRoute.self) { route in conversation(route) }
      }
    } else {
      NavigationContainer {
        queue.background {
          NavigationLink(
            isActive: Binding(
              get: { !model.path.isEmpty }, set: { if !$0 { model.path = [] } })
          ) {
            if let route = model.path.first { conversation(route) }
          } label: {
            EmptyView()
          }.hidden()
        }
      }
    }
  }

  var body: some View {
    navigation
      .sheet(
        isPresented: Binding(get: { model.sheet != nil }, set: { if !$0 { model.sheet = nil } })
      ) {
        DeskNotifications().environmentObject(model)
      }
      .tint(.indigo).environmentObject(model)
      .alert(
        tr("FastCat 客服"),
        isPresented: Binding(get: { model.error != nil }, set: { if !$0 { model.error = nil } })
      ) {
        Button(tr("好")) { model.error = nil }
      } message: {
        Text(model.error ?? "")
      }
      .task {
        NoticeBridge.shared.attach(model)
        await model.restore()
        #if DEBUG && targetEnvironment(simulator)
          if ProcessInfo.processInfo.arguments.contains("-FCPSupportAcceptance") {
            await model.exercise()
          }
        #endif
      }
      .task(id: model.ready && phase == .active) {
        guard model.ready, phase == .active else { return }
        while !Task.isCancelled {
          _ = try? await model.api.call("foreground")
          do { try await Task.sleep(nanoseconds: 30_000_000_000) } catch { return }
        }
      }
      .task(id: model.ready && model.logged && phase == .active) {
        guard model.ready, model.logged else { return }
        guard phase == .active else {
          await model.heartbeat(visible: false)
          return
        }
        while !Task.isCancelled {
          await model.heartbeat(visible: true)
          do { try await Task.sleep(nanoseconds: 30_000_000_000) } catch { return }
        }
      }
      .task(id: model.ready && model.logged && phase == .active) {
        guard model.ready, model.logged, phase == .active else { return }
        while !Task.isCancelled {
          await model.syncNotices()
          do { try await Task.sleep(nanoseconds: 15_000_000_000) } catch { return }
        }
      }
      .task(id: model.logged && model.path.isEmpty && phase == .active ? model.request : nil) {
        guard model.logged, model.path.isEmpty, phase == .active, model.request != nil else {
          return
        }
        while !Task.isCancelled {
          await model.load()
          await model.api.waitForChat(fallback: 6)
        }
      }
  }
}

struct SeatLogin: View {
  @EnvironmentObject private var model: DeskModel
  @State private var email = ""
  @State private var password = ""
  var body: some View {
    Form {
      Section {
        BrandLogo()
          .frame(width: 76, height: 76).frame(maxWidth: .infinity)
          .listRowBackground(Color.clear).accessibilityHidden(true)
      }
      Section(tr("员工登录")) {
        TextField(tr("工作邮箱"), text: $email).keyboardType(.emailAddress).textInputAutocapitalization(
          .never
        ).autocorrectionDisabled().textContentType(.username)
        SecureField(tr("密码"), text: $password).textContentType(.password)
      }
      Section {
        Button {
          Task {
            await model.login(email, password)
            password = ""
          }
        } label: {
          HStack {
            if model.busy { ProgressView() }
            Text(model.busy ? tr("正在登录…") : tr("登录"))
          }.frame(maxWidth: .infinity)
        }.disabled(email.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || password.isEmpty || model.busy)
      } footer: {
        Text(tr("仅客服和管理员可登录。完成接待后请结束会话或退回队列。"))
      }
    }
  }
}

@MainActor final class DeskModel: ObservableObject {
  let api = API()
  @Published var person = Value.none
  @Published var logged = false
  @Published var ready = false
  @Published var busy = false
  let drafts = DeskDrafts()
  @Published var tab = DeskTab.conversations
  @Published var conversations = DeskQuery()
  @Published var customers = DeskQuery(view: "mine", customers: true)
  @Published private var result = Value.none
  @Published private var resultFor: DeskQuery?
  @Published private(set) var queueFailed = false
  private var serial = 0
  var request: DeskQuery? {
    switch tab {
    case .conversations: conversations
    case .customers: customers
    case .account, .notices: nil
    }
  }
  var queueData: Value { resultFor == request ? result : .none }
  var queue: [Value] { queueData["items"].items }
  var capabilities: Set<String> { Set(dutyState["capabilities"].items.map(\.string)) }
  @Published var path: [DeskRoute] = []
  @Published var error: String?
  @Published var sheet: DeskSheet?
  @Published var dutyState = Value.none
  @Published var dutySyncFailed = false
  let deskView = UUID().uuidString
  var deskSequence = 0
  @Published var noticeUnread = 0
  @Published var noticeLatest = 0
  @Published var pushOptIn = false
  @Published var pushDescription = ""
  private(set) var sessionGeneration = 0
  var localAlerts = false
  var syncingNotices = false
  var signedIn: Bool { logged }
  func clear() {
    sessionGeneration += 1
    NoticeBridge.shared.clear()
    sheet = nil
    dutyState = .none
    dutySyncFailed = false
    noticeUnread = 0
    noticeLatest = 0
    pushOptIn = false
    pushDescription = ""
    path = []
    logged = false
    person = .none
    drafts.clear()
    serial += 1
    result = .none
    resultFor = nil
    queueFailed = false
    tab = .conversations
    conversations = DeskQuery()
    customers = DeskQuery(view: "mine", customers: true)
    localAlerts = false
    error = nil
  }
  func failure(_ e: Error) {
    if (e as? Failure)?.code == "unauthorized" { clear() }
    error = (e as? Failure)?.localizedDescription ?? tr("暂时无法连接服务")
  }
  func restore() async {
    defer { ready = true }
    do {
      _ = try await api.call("foreground")
      if try await api.call("status")["logged"].flag {
        person = try await api.call("staff")
        logged = true
      }
    } catch { failure(error) }
  }
  func login(_ email: String, _ password: String) async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    do {
      _ = try await api.call(
        "login",
        [
          "email": .string(email.trimmingCharacters(in: .whitespacesAndNewlines)),
          "password": .string(password),
        ])
      person = try await api.call("staff")
      logged = true
    } catch { failure(error) }
  }
  func logout() async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    await heartbeat(visible: false)
    await NoticeBridge.shared.unbind(self)
    _ = try? await api.call("logout")
    clear()
  }

  func load() async {
    guard logged, let query = request else { return }
    serial += 1
    let ticket = serial
    do {
      let data = try await api.call("deskQueue", query.fields)
      guard ticket == serial, !Task.isCancelled, logged, request == query else { return }
      queueFailed = false
      if query.offset > 0 && query.offset >= data["total"].int {
        let last = max(0, data["total"].int - 1) / DeskQuery.limit * DeskQuery.limit
        if query.customers { customers.offset = last } else { conversations.offset = last }
        return
      }
      resultFor = query
      result = data
    } catch {
      guard ticket == serial, !Task.isCancelled, logged, request == query else { return }
      queueFailed = true
      if (error as? Failure)?.code == "unauthorized" { failure(error) }
    }
  }

  func open(_ item: Value) {
    guard logged, !busy, !item.id.isEmpty else { return }
    path = [DeskRoute(item)]
  }

  // Explicit acceptance only. Viewing the queue, opening a notice or
  // inspecting another seat's chat must never mutate its assignment.
  func receive(_ t: Value) async {
    guard logged, !busy, !t.id.isEmpty, !t["closed"].flag else { return }
    let generation = sessionGeneration
    let previous = path
    busy = true
    defer { busy = false }
    do {
      if !t["mine"].flag { _ = try await api.call("claim", ["id": t["id"], "round": t["round"]]) }
      guard logged, generation == sessionGeneration, previous == path else { return }
      path = [DeskRoute(t, kind: .chat)]
    } catch {
      guard generation == sessionGeneration else { return }
      failure(error)
      if path == previous { path = [] }
      await load()
    }
  }
}

private struct DeskConversation: View {
  @EnvironmentObject private var model: DeskModel
  let route: DeskRoute
  @State private var customer = false

  var body: some View {
    Conversation(
      api: model.api, seatID: route.id,
      seatCapabilities: model.capabilities, deskDrafts: model.drafts, detailPresented: customer,
      failed: model.failure,
      done: { if model.path.last == route { model.path = [] } }
    )
    .navigationTitle(route.label).navigationBarTitleDisplayMode(.inline)
    .toolbar {
      ToolbarItem(placement: .topBarTrailing) {
        Button {
          customer = true
        } label: {
          Label(tr("客户资料"), systemImage: "person.text.rectangle")
        }
      }
    }
    .sheet(isPresented: $customer) {
      NavigationContainer {
        DeskCustomer(route: route)
          .toolbar {
            ToolbarItem(placement: .cancellationAction) {
              Button(tr("关闭")) { customer = false }
            }
          }
      }.environmentObject(model)
    }
  }
}
