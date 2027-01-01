import SwiftUI

@main struct FastCatDeskApp: App {
  @UIApplicationDelegateAdaptor(MobileNoticeDelegate.self) private var delegate
  var body: some Scene { WindowGroup { DeskRoot().dynamicTypeSize(...DynamicTypeSize.xxLarge) } }
}
enum DeskTab: Hashable { case conversations, customers, replies, account }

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
  @AppStorage("desk.appearance") private var appearance = "auto"
  @AppStorage(InterfaceLanguage.key) private var language = "auto"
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

  @ViewBuilder private var navigation: some View {
    if !model.ready {
      ProgressView()
    } else if !model.logged {
      NavigationContainer { SeatLogin().navigationTitle(tr("快猫客服")) }
    } else {
      TabView(
        selection: Binding(
          get: { model.tab },
          set: { next in
            if next == .conversations && model.tab == next { model.unreadCycle += 1 }
            model.tab = next
          })
      ) {
        root(.conversations, title: tr("会话")) { DeskQueue(customers: false) }
          .tabItem { Label(tr("会话"), systemImage: "bubble.left.and.bubble.right") }
          .badge(model.chatUnread)
          .tag(DeskTab.conversations)
        root(.customers, title: tr("我的客户")) { DeskQueue(customers: true) }
          .tabItem { Label(tr("客户"), systemImage: "person.2") }
          .tag(DeskTab.customers)
        root(.replies, title: tr("快捷回复")) { DeskReplyLibrary() }
          .tabItem { Label(tr("快捷回复"), systemImage: "text.bubble") }
          .tag(DeskTab.replies)
        root(.account, title: tr("我的")) { DeskAccount() }
          .tabItem { Label(tr("我的"), systemImage: "person.crop.circle") }
          .tag(DeskTab.account)
      }
    }
  }

  @ViewBuilder private func root<Content: View>(
    _ tab: DeskTab, title: String, @ViewBuilder content: () -> Content
  ) -> some View {
    let page = content()
      .navigationTitle(title)
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .topBarLeading) {
          BrandLogo()
            .frame(width: 36, height: 36).accessibilityLabel(tr("快猫"))
        }
        ToolbarItemGroup(placement: .topBarTrailing) {
          if tab == .conversations {
            Button {
              model.sheet = .notices
            } label: {
              Image(systemName: "bell").overlay(alignment: .topTrailing) {
                if model.noticeUnread > 0 { Circle().fill(.red).frame(width: 9, height: 9) }
              }
            }.accessibilityLabel(tr("通知"))
          }
          if tab == .conversations || tab == .customers {
            Button {
              Task { await model.load() }
            } label: {
              Label(tr("刷新"), systemImage: "arrow.clockwise")
            }
          }
        }
      }
    // Retain a navigation host and toolbar per tab, independent of queue refreshes.
    let routes = Binding(
      get: { model.paths[tab] ?? [] },
      set: { next in
        if model.paths[tab] != next && model.logged { model.paths[tab] = next }
      })
    if #available(iOS 16, *) {
      NavigationStack(path: routes) {
        VStack(spacing: 0) { page }
          .navigationDestination(for: DeskRoute.self) { route in
            conversation(route).toolbar(.hidden, for: .tabBar)
          }
      }
    } else {
      NavigationContainer {
        page.background {
          NavigationLink(
            isActive: Binding(
              get: { !routes.wrappedValue.isEmpty }, set: { if !$0 { routes.wrappedValue = [] } })
          ) {
            if let route = routes.wrappedValue.first { conversation(route) }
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
      .preferredColorScheme(appearance == "light" ? .light : appearance == "dark" ? .dark : nil)
      .environment(\.locale, InterfaceLanguage.appLocale)
      .onValueChange(language) { _, _ in
        Task { await model.syncNotices() }
      }
      .tint(Color.fast).environmentObject(model)
      .alert(
        tr("快猫客服"),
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
          await model.refreshProfile()
          await model.syncLibrary()
          do { try await Task.sleep(nanoseconds: 15_000_000_000) } catch { return }
        }
      }
      .task(id: model.logged && phase == .active) {
        guard model.logged, phase == .active else { return }
        while !Task.isCancelled {
          await model.api.waitForChat(fallback: 3)
          guard !Task.isCancelled else { return }
          model.invalidateInactivePages()
          await model.api.publishDeskEvent()
        }
      }
      .task(id: model.logged && phase == .active ? model.request ?? DeskQuery() : nil) {
        guard model.logged, phase == .active else { return }
        var first = true
        for await _ in await model.api.deskEvents() {
          guard !Task.isCancelled else { return }
          await model.load(ifStale: first)
          first = false
        }
      }
      .onValueChange(model.path.isEmpty) { _, returned in
        if returned && model.logged { Task { await model.load() } }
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
          }.frame(maxWidth: .infinity, minHeight: 52).foregroundStyle(.white).tint(.white)
        }
        .fcAction(.primary)
        .listRowBackground(Color.clear)
        .listRowInsets(EdgeInsets())
        .disabled(
          email.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || password.isEmpty
            || model.busy)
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
  @Published var unreadCycle = 0
  @Published var tab = DeskTab.conversations
  @Published var conversations = DeskQuery()
  @Published var customers = DeskQuery(view: "mine", customers: true)
  let cache = DeskCache()
  var customerInfo = [String: Value]()
  @Published private(set) var library = DeskLibrary()
  @Published private(set) var libraryFailed = false
  @Published private(set) var libraryLoading = false
  private var replyVersion = ""
  private var reloadLibrary = false
  private var lastProfile = Date.distantPast

  func refreshProfile() async {
    guard logged, Date().timeIntervalSince(lastProfile) >= 60 else { return }
    let generation = serial
    lastProfile = Date()
    do {
      let fresh = try await api.call("staff")
      guard generation == serial, logged, fresh.id == person.id else { return }
      person = fresh
    } catch {
      if generation == serial && (error as? Failure)?.code == "unauthorized" { failure(error) }
    }
  }

  func syncLibrary(force: Bool = false) async {
    guard logged, !cacheScope.isEmpty else { return }
    if libraryLoading {
      if force { reloadLibrary = true }
      return
    }
    guard force || library.version != replyVersion || Date().timeIntervalSince(library.date) > 300 else { return }
    let generation = serial
    let version = replyVersion
    libraryLoading = true
    defer {
      if serial == generation {
        libraryLoading = false
        if reloadLibrary || replyVersion != version {
          reloadLibrary = false
          Task { await syncLibrary(force: true) }
        }
      }
    }
    do {
      let names = try await api.call("replyCategories").items.map(\.string)
      var rows = [Value]()
      var ids = Set<String>()
      repeat {
        guard generation == serial, logged else { return }
        try Task.checkCancellation()
        let data = try await api.call("snippets", [
          "conditions": .array([.object(["field": "kind", "op": "=", "value": "reply"])]),
          "offset": .number(rows.count)
        ])
        let batch = data["items"].items
        guard !batch.isEmpty || rows.count >= data["total"].int,
          batch.allSatisfy({ ids.insert($0.id).inserted }) else { throw Failure("conflict") }
        rows += batch
        if rows.count >= data["total"].int { break }
      } while true
      guard generation == serial, logged, version == replyVersion else { return }
      library = DeskLibrary(rows: rows, names: Array(Set(names + ["未分类"])).sorted(),
        date: Date(), version: version)
      libraryFailed = false
      cache.save(library, key: "replies")
    } catch {
      guard generation == serial, !Task.isCancelled else { return }
      libraryFailed = true
      if (error as? Failure)?.code == "unauthorized" { failure(error) }
    }
  }
  private var cacheScope = ""
  private var validated = [String: Value]()
  struct Snapshot: Codable, Sendable {
    let data: Value
    let offset: Int
    let date: Date
  }
  @Published private var pages = [DeskQuery: Snapshot]()
  @Published private(set) var failedQueries = Set<DeskQuery>()
  @Published private(set) var chatUnread = 0 {
    didSet { if chatUnread != oldValue && signedIn && pushOptIn { NoticeBridge.shared.badge(iconUnread) } }
  }
  var iconUnread: Int { noticeUnread + chatUnread }
  private var inFlight = Set<DeskQuery>()
  private var dirty = Set<DeskQuery>()
  private var supportsDelta = false
  private(set) var serial = 0
  private var checked = [DeskQuery: Date]()
  var request: DeskQuery? {
    switch tab {
    case .conversations: conversations
    case .customers: customers
    case .account, .replies: nil
    }
  }
  func data(for query: DeskQuery) -> Value { pages[query.key]?.data ?? .none }
  var queue: [Value] { request.map { data(for: $0)["items"].items } ?? [] }

  func prepareCache(_ duty: Value) async {
    guard logged, !person.id.isEmpty else { return }
    let scope = [person.id, person["role"].string, String(duty["supervisor"].flag), String(duty["seat_enabled"].flag),
      duty["capabilities"].items.map(\.string).sorted().joined(separator: ",")].joined(separator: "|")
    guard scope != cacheScope else { return }
    let changed = !cacheScope.isEmpty
    if changed {
      purge()
      path = []
    }
    cacheScope = scope
    cache.open(scope)
    if changed { Task { await load() } }
    let generation = serial
    if let saved = await cache.read(DeskLibrary.self, key: "replies"),
      generation == serial, saved.date > library.date { library = saved }
    if generation == serial { Task { await syncLibrary() } }
    if let stored = await cache.read([DeskQuery: Snapshot].self, key: "pages"), generation == serial {
      for (key, value) in stored where pages[key] == nil {
        pages[key] = Snapshot(data: value.data, offset: value.offset, date: .distantPast)
      }
    }
  }

  func verifiedChat(_ id: String) -> Value? { validated[id] }

  func discard(_ id: String) {
    customerInfo[id] = nil
    validated[id] = nil
    cache.forget(id)
    drafts.forget(thread: id)
  }

  func remember(_ data: Value, for query: DeskQuery) {
    let list = data["items"].items
    if query.key == DeskQuery(), list.count >= data["total"].int {
      let visible = Set(list.map(\.id))
      for id in Array(validated.keys) where !visible.contains(id) { discard(id) }
    }
    for row in list {
      if row["mine"].flag && !row["closed"].flag && row["owner_id"].string == person.id {
        validated[row.id] = row
      } else if validated[row.id] != nil { discard(row.id) }
    }
    pages[query.key] = Snapshot(data: data, offset: query.offset, date: Date())
    if pages.count > 16, let oldest = pages.filter({ $0.key != conversations.key && $0.key != customers.key })
      .min(by: { $0.value.date < $1.value.date })?.key {
      pages.removeValue(forKey: oldest)
      checked[oldest] = nil
    }
    if query.search.isEmpty {
      var persisted = [DeskQuery: Snapshot]()
      for (key, entry) in pages where key.search.isEmpty {
        var fields = entry.data.fields
        fields["items"] = .array(Array(entry.data["items"].items.prefix(200)))
        persisted[key] = Snapshot(data: .object(fields), offset: min(180, entry.offset), date: entry.date)
      }
      cache.save(persisted, key: "pages")
    }
  }
  var capabilities: Set<String> { Set(dutyState["capabilities"].items.map(\.string)) }
  @Published fileprivate var paths = [DeskTab: [DeskRoute]]()
  var path: [DeskRoute] {
    get { paths[tab] ?? [] }
    set { paths[tab] = newValue }
  }
  @Published var error: String?
  @Published var sheet: DeskSheet?
  @Published var dutyState = Value.none
  @Published var dutySyncFailed = false
  let deskView = UUID().uuidString
  var deskSequence = 0
  @Published var noticeUnread = 0 {
    didSet {
      if noticeUnread != oldValue && signedIn && pushOptIn && !syncingNotices {
        NoticeBridge.shared.badge(iconUnread)
      }
    }
  }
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
    pushOptIn = false
    noticeUnread = 0
    noticeLatest = 0
    pushDescription = ""
    path = []
    logged = false
    person = .none
    purge()
    tab = .conversations
    conversations = DeskQuery()
    customers = DeskQuery(view: "mine", customers: true)
    localAlerts = false
    error = nil
  }
  private func purge() {
    paths.removeAll()
    serial += 1
    cacheScope = ""
    cache.clear()
    validated.removeAll()
    customerInfo.removeAll()
    library = DeskLibrary()
    libraryFailed = false
    libraryLoading = false
    reloadLibrary = false
    replyVersion = ""
    lastProfile = .distantPast
    drafts.clear()
    chatUnread = 0
    supportsDelta = false
    inFlight.removeAll()
    dirty.removeAll()
    pages.removeAll()
    checked.removeAll()
    failedQueries.removeAll()
  }
  func failure(_ e: Error) {
    showFailure(e, submittingCredentials: false)
  }
  private func showFailure(_ e: Error, submittingCredentials: Bool) {
    let fault = e as? Failure
    if fault?.code == "unauthorized" { clear() }
    error = fault?.deskMessage(submittingCredentials: submittingCredentials) ?? tr("暂时无法连接服务")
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
    } catch {
      showFailure(error, submittingCredentials: true)
      return
    }
    do {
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

  // A chat event can change membership in any filter. Keep its rows on screen,
  // but revalidate on the next visit even inside the normal freshness window.
  func invalidateInactivePages() {
    let active = (request ?? DeskQuery()).key
    for key in pages.keys where key != active { checked[key] = .distantPast }
  }

  func load(ifStale: Bool = false) async {
    guard logged else { return }
    let query = request ?? DeskQuery()
    let key = query.key
    if ifStale, let page = pages[key], page.offset >= query.offset,
      Date().timeIntervalSince(checked[key] ?? page.date) < (query.customers ? 60 : 3) { return }
    guard inFlight.insert(key).inserted else {
      if !ifStale || (pages[key]?.offset ?? 0) < query.offset { dirty.insert(key) }
      return
    }
    let ticket = serial
    defer {
      if ticket == serial {
        inFlight.remove(key)
        if dirty.remove(key) != nil { Task { await load() } }
      }
    }
    do {
      let old = pages[key]
      let append = old.map { $0.offset + DeskQuery.limit == query.offset } ?? false
      let previous = old?.data["items"].items ?? []
      let lookup = Dictionary(previous.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
      var combined = append ? previous : []
      var versions = append ? old?.data["versions"].fields ?? [:] : [:]
      var fields = Fields()
      var start = append ? query.offset : 0
      let end = max(query.offset, old?.offset ?? 0) + DeskQuery.limit
      repeat {
        var args = query.fields
        let size = min(100, end - start)
        args["offset"] = .number(start)
        args["limit"] = .number(size)
        if supportsDelta {
          var known = Fields()
          for item in previous.dropFirst(start).prefix(size) {
            known[item.id] = old?.data["versions"].fields[item.id]
          }
          args["known"] = .object(known)
        }
        let page: Value
        do {
          page = try await api.call("deskQueue", args)
        } catch {
          guard ticket == serial, logged, (error as? Failure)?.code == "invalid_input",
            args.removeValue(forKey: "known") != nil else { throw error }
          supportsDelta = false
          page = try await api.call("deskQueue", args)
        }
        guard ticket == serial, logged else { return }
        let counts = page["counts"]
        if let version = counts.fields["reply_version"] {
          let key = String(version.int) + "-" + String(counts["reply_categories"].int)
          if replyVersion != key {
            replyVersion = key
            Task { await syncLibrary() }
          }
        }
        if let unread = page["counts"].fields["mine_unread"] {
          supportsDelta = true
          if unread.int != chatUnread { chatUnread = unread.int }
        }
        if start == 0 || fields.isEmpty { fields = page.fields }
        let changed = page["items"].items
        if !page["order"].items.isEmpty {
          let updates = Dictionary(changed.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
          for id in page["order"].items {
            guard let row = updates[id.string] ?? lookup[id.string] else { throw Failure("invalid_input") }
            combined.append(row)
          }
        } else { combined += changed }
        versions.merge(page["versions"].fields) { _, new in new }
        start += size
      } while start < end && start < (fields["total"]?.int ?? 0)
      var seen = Set<String>()
      let items = combined.filter { seen.insert($0.id).inserted }
      fields["items"] = .array(items)
      fields["versions"] = .object(versions)
      fields["order"] = nil
      if !supportsDelta && key == DeskQuery() {
        chatUnread = items.reduce(0) { $0 + $1["unread"].int }
      }
      if failedQueries.contains(key) { failedQueries.remove(key) }
      var stored = query
      stored.offset = min(end - DeskQuery.limit, max(0, items.count - 1) / DeskQuery.limit * DeskQuery.limit)
      checked[key] = (request ?? DeskQuery()).key == key ? Date() : .distantPast
      if old?.offset != stored.offset || old?.data != .object(fields) || old?.date == .distantPast {
        remember(.object(fields), for: stored)
      }
      if request == query && query.offset != stored.offset {
        if query.customers { customers.offset = stored.offset } else { conversations.offset = stored.offset }
      }
    } catch {
      guard ticket == serial, logged, !Task.isCancelled else { return }
      if (error as? Failure)?.code == "forbidden" {
        purge()
        path = []
      }
      failedQueries.insert(key)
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
      openCustomer: { customer = true },
      failed: model.failure,
      done: { if model.path.last == route { model.path = [] } }
    )
    .navigationTitle(route.label).navigationBarTitleDisplayMode(.inline)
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
