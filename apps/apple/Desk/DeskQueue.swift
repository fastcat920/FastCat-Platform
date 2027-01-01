import SwiftUI

struct DeskAvatar: View {
  @EnvironmentObject private var model: DeskModel
  let source: Value
  var size: CGFloat = 42
  var body: some View {
    Group {
      if let photo = model.cache.avatar(source["avatar"].string)
      {
        Image(uiImage: photo).resizable().scaledToFill()
      } else {
        Image(
          systemName: source["member"].flag || !source["email"].string.isEmpty
            ? "person.fill" : "person")
      }
    }
    .frame(width: size, height: size)
    .background(Color.accentColor.opacity(0.1))
    .clipShape(Circle())
    .accessibilityHidden(true)
  }
}

struct DeskQuery: Hashable, Codable {
  var key: Self {
    var copy = self
    copy.offset = 0
    return copy
  }

  static let limit = 20
  var view = "mine"
  var search = ""
  var offset = 0
  var customers = false

  var since = 0
  var until = 0
  var owner = ""
  var status = "open"
  var filters = Set<String>()
  var fields: Fields {
    [
      "scope": .string(view), "since": .number(since), "until": .number(until),
      "owner": .string(owner),
      "status": .string(["ai", "waiting"].contains(view) ? "open" : status),
      "filters": .array(filters.sorted().map(Value.string)), "q": .string(search),
      "offset": .number(offset),
      "limit": .number(Self.limit),
    ]
  }
}

private let queueFilters = [
  ["awaiting", "replied"], ["active", "customer", "follow", "resolved"],
  ["urgent", "important", "normal", "low"], ["member", "guest"], ["web", "account", "client"],
  ["overdue"], ["unread"], ["handoff"],
]
private let queueNames = [
  "awaiting": "待回复", "replied": "已回复", "active": "接待中", "customer": "待用户回复", "follow": "待跟进",
  "resolved": "已解决", "urgent": "紧急", "important": "重要", "normal": "普通", "low": "低", "member": "会员",
  "guest": "访客", "web": "官网", "account": "会员中心", "client": "客户端", "overdue": "超时未回复",
  "unread": "仅未读", "handoff": "等待转人工",
]
struct DeskQueue: View {
  @EnvironmentObject private var model: DeskModel
  let customers: Bool
  @State private var input = ""
  @FocusState private var searching: Bool
  @State private var closing = Value.none
  @State private var editing = Value.none
  @State private var transferring = Value.none
  @State private var unreadIndex = -1
  @State private var advanced = false
  @State private var start = Date()
  @State private var end = Date()
  @State private var restrictDates = false
  @State private var owner = ""

  private var query: DeskQuery {
    get { customers ? model.customers : model.conversations }
    nonmutating set {
      if customers { model.customers = newValue } else { model.conversations = newValue }
    }
  }

  private func find(_ text: String) {
    searching = false
    let term = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard term.utf8.count <= 320 else {
      model.failure(Failure("invalid_input"))
      return
    }
    input = term
    if query.search == term && query.offset == 0 {
      Task { await model.load() }
      return
    }
    var next = query
    next.search = term
    next.offset = 0
    query = next
  }

  private var searchBar: some View {
    HStack {
      Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
      TextField(
        model.capabilities.contains("profile") ? tr("ID、会员号、邮箱、主题或消息") : tr("会话 ID 或前 6 位"),
        text: $input
      )
      .textInputAutocapitalization(.never).autocorrectionDisabled().focused($searching)
      .submitLabel(.search).onSubmit { find(input) }
      if !input.isEmpty || !query.search.isEmpty {
        Button {
          find("")
        } label: {
          Label(tr("清除搜索"), systemImage: "xmark.circle.fill").labelStyle(.iconOnly)
        }
      }
      Button(tr("搜索")) { find(input) }.disabled(input.utf8.count > 320)
    }.buttonStyle(.borderless)
  }

  private var data: Value { model.data(for: query) }
  private var rows: [Value] { data["items"].items }

  private func countLabel(_ title: String, _ key: String) -> String {
    let n = data["counts"][key].int
    return tr(title) + (n > 0 ? " " + (n > 99 ? "99+" : String(n)) : "")
  }
  private var emptyTitle: String {
    if !query.search.isEmpty || !query.filters.isEmpty || query.since > 0
      || query.until > 0 || !query.owner.isEmpty || query.offset > 0 {
      return tr("没有匹配的会话")
    }
    if customers { return tr("暂无客户") }
    if query.view == "waiting" { return tr("暂无等待接待的会话") }
    if query.view == "ai" { return tr("暂无 AI 接待的会话") }
    if query.status == "closed" { return tr("暂无已结束会话") }
    if query.view == "mine" { return tr("暂无我负责的会话") }
    return query.status == "open" ? tr("暂无进行中的会话") : tr("暂无会话")
  }

  @ViewBuilder private var emptyQueue: some View {
    let waiting = data["counts"]["waiting"].int
    Label(emptyTitle, systemImage: "bubble.left.and.bubble.right")
      .foregroundStyle(.secondary)
    if !customers, query.view == "mine", query.status == "open", waiting > 0,
       query.search.isEmpty, query.filters.isEmpty, query.owner.isEmpty,
       query.since == 0, query.until == 0, query.offset == 0,
       !model.failedQueries.contains(query.key) {
      Button {
        var next = query
        next.view = "waiting"
        next.offset = 0
        query = next
      } label: {
        VStack(alignment: .leading, spacing: 6) {
          Text(tr("有 {0} 人等待接待", waiting)).foregroundStyle(.primary)
          Text(tr("查看待接待"))
        }
      }.disabled(model.busy)
    }
  }

  private var filter: some View {
    VStack(spacing: 10) {
      Picker(tr("会话范围"), selection: $model.conversations.view) {
        Text(countLabel("我负责", "mine")).tag("mine")
        Text(countLabel("待接待", "waiting")).tag("waiting")
        Text(countLabel("AI 接待", "ai")).tag("ai")
        if model.dutyState["supervisor"].flag { Text(countLabel("全部", "all")).tag("all") }
      }.pickerStyle(.segmented)
        .onValueChange(query.view) { _, _ in query.offset = 0 }
      HStack {
        if ["waiting", "ai"].contains(query.view) {
          Text(tr("进行中")).foregroundStyle(.secondary)
        } else {
          Picker(tr("状态"), selection: $model.conversations.status) {
            Text(tr("进行中")).tag("open")
            Text(tr("已结束")).tag("closed")
            Text(tr("全部状态")).tag("any")
          }.labelsHidden().pickerStyle(.menu).onValueChange(query.status) { _, _ in query.offset = 0
          }
        }
        Spacer()
        Menu {
          Button(tr("更多筛选")) {
            owner = query.owner
            restrictDates = query.since > 0
            start = restrictDates ? Date(timeIntervalSince1970: Double(query.since)) : Date()
            end = restrictDates ? Date(timeIntervalSince1970: Double(query.until - 1)) : Date()
            advanced = true
          }
          Button(tr("重置筛选")) {
            query.since = 0
            query.until = 0
            query.owner = ""
            query.filters = []
            query.offset = 0
          }
          ForEach(queueFilters.indices, id: \.self) { i in
            Section {
              ForEach(queueFilters[i], id: \.self) { k in
                Button {
                  var next = query
                  next.filters.subtract(queueFilters[i])
                  if !query.filters.contains(k) { next.filters.insert(k) }
                  next.offset = 0
                  query = next
                } label: {
                  Label(
                    tr(queueNames[k] ?? k),
                    systemImage: query.filters.contains(k) ? "checkmark.circle.fill" : "circle")
                }
              }
            }
          }
        } label: {
          Label(
            tr("筛选")
              + (query.filters.isEmpty && query.owner.isEmpty && query.since == 0
                ? ""
                : " · "
                  + String(
                    query.filters.count + (query.owner.isEmpty ? 0 : 1) + (query.since == 0 ? 0 : 1)
                  )),
            systemImage: "line.3.horizontal.decrease.circle")
        }
      }.buttonStyle(.borderless)
    }
  }

  private func closeThread(_ thread: Value) async {
    guard thread["mine"].flag, !model.busy else { return }
    model.busy = true
    defer { model.busy = false }
    do {
      _ = try await model.api.call("close", ["id": thread["id"], "round": thread["round"]])
      model.discard(thread.id)
      await model.load()
    } catch { model.failure(error) }
  }
  var body: some View {
    ScrollViewReader { proxy in
      List {
        Section {
          searchBar
          if !customers {
            filter
          } else {
            Picker(
              tr("客户范围"),
              selection: Binding(
                get: {
                  query.filters.contains("follow")
                    ? "follow" : query.status == "any" ? "recent" : "mine"
                },
                set: { next in
                  var q = query
                  q.offset = 0
                  q.status = next == "recent" ? "any" : "open"
                  q.filters = next == "follow" ? ["follow"] : []
                  query = q
                })
            ) {
              Text(tr("我的客户")).tag("mine")
              Text(tr("待跟进")).tag("follow")
              Text(tr("最近接待")).tag("recent")
            }.pickerStyle(.segmented)
          }
        } footer: {
          if customers && query.status == "any" { Text(tr("已结束会话仅可预览。")) }
        }
        if model.failedQueries.contains(query.key) {
          Button(tr("同步失败，点此重试")) { Task { await model.load() } }
        }
        if data.fields.isEmpty {
          if !model.failedQueries.contains(query.key) { ProgressView().frame(maxWidth: .infinity) }
        } else if rows.isEmpty {
          if !model.failedQueries.contains(query.key) { emptyQueue }
        } else {
          ForEach(rows, id: \.id) { thread in
            Button {
              if customers && !thread["closed"].flag {
                model.path = [DeskRoute(thread, kind: .customer)]
              } else {
                model.open(thread)
              }
            } label: {
              DeskRow(thread: thread, flat: !customers)
            }.buttonStyle(.plain).disabled(model.busy).id(thread.id)
              .listRowSeparator(customers ? .hidden : .visible)
              .listRowInsets(customers
                ? EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12)
                : EdgeInsets())
              .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if thread["mine"].flag && !thread["closed"].flag {
                  Button(role: .destructive) {
                    closing = thread
                  } label: {
                    Text(tr("结束"))
                  }
                  if model.capabilities.contains("transfer") {
                    Button(tr("转交")) { transferring = thread }.tint(Color.fast)
                  }
                  Button(tr("进度")) { editing = thread }.tint(.orange)
                }
              }
          }
          if data["total"].int > query.offset + DeskQuery.limit {
            ProgressView().frame(maxWidth: .infinity).onAppear { query.offset += DeskQuery.limit }
          }
        }
      }
      .listStyle(.plain)
      .sheet(isPresented: $advanced) {
        NavigationContainer {
          Form {
            if model.dutyState["supervisor"].flag {
              TextField(tr("负责人 ID"), text: $owner).textInputAutocapitalization(.never)
            }
            Toggle(tr("最后消息时间"), isOn: $restrictDates)
            if restrictDates {
              DatePicker(tr("开始日期"), selection: $start, displayedComponents: .date)
              DatePicker(
                tr("结束日期"), selection: $end, in: Calendar.current.startOfDay(for: start)...,
                displayedComponents: .date)
            }
            Button(tr("应用筛选")) {
              var next = query
              let cal = Calendar.current
              next.owner =
                model.dutyState["supervisor"].flag
                ? owner.trimmingCharacters(in: .whitespacesAndNewlines) : ""
              next.since = restrictDates ? Int(cal.startOfDay(for: start).timeIntervalSince1970) : 0
              next.until =
                restrictDates
                ? Int(
                  (cal.date(byAdding: .day, value: 1, to: cal.startOfDay(for: end)) ?? end)
                    .timeIntervalSince1970) : 0
              next.offset = 0
              query = next
              advanced = false
            }.disabled(restrictDates && end < Calendar.current.startOfDay(for: start))
          }.navigationTitle(tr("更多筛选"))
        }
      }
      .onValueChange(model.unreadCycle) { _, _ in
        let list = rows.filter { $0["unread"].int > 0 && !$0["closed"].flag }
        guard !customers, !list.isEmpty else { return }
        unreadIndex = (unreadIndex + 1) % list.count
        withAnimation { proxy.scrollTo(list[unreadIndex].id, anchor: .top) }
      }
      .refreshable {
        query.offset = 0
        await model.load()
      }
      .confirmationDialog(
        tr("结束会话？"),
        isPresented: Binding(get: { !closing.id.isEmpty }, set: { if !$0 { closing = .none } })
      ) {
        Button(tr("结束会话"), role: .destructive) {
          let item = closing
          Task { await closeThread(item) }
        }
      }
      .sheet(
        isPresented: Binding(get: { !editing.id.isEmpty }, set: { if !$0 { editing = .none } }),
        onDismiss: { Task { await model.load() } }
      ) {
        DeskCaseEditor(api: model.api, initial: editing)
      }
      .sheet(
        isPresented: Binding(
          get: { !transferring.id.isEmpty }, set: { if !$0 { transferring = .none } }),
        onDismiss: { Task { await model.load() } }
      ) {
        DeskTransferView(api: model.api, thread: transferring) {
          model.discard(transferring.id)
          transferring = .none
        }
      }
      .onAppear { input = query.search }
    }
  }
}

private struct DeskRow: View {
  let thread: Value
  let flat: Bool
  private var state: String {
    if thread["closed"].flag { return tr("已结束") }
    if thread["mine"].flag {
      switch thread["progress"].string {
      case "customer": return tr("待用户回复")
      case "follow": return tr("待跟进")
      case "resolved": return tr("已解决")
      default: return tr("已回复")
      }
    }
    if thread["assigned"].flag { return tr("接待坐席 {0}", thread["owner"].string) }
    if thread["state"].string == "ai" { return tr("AI 接待中") }
    return tr("等待接单")
  }
  var body: some View {
    let date = Date(timeIntervalSince1970: Double(thread["latest"].int))
    let badge = thread["closed"].flag ? 0 : thread["unread"].int
    let hint =
      thread["overdue"].flag
      ? tr("超时未回复")
      : thread["state"].string == "waiting"
        ? tr("待接待") : thread["awaiting"].flag ? tr("待回复") : state
    let pending = thread["awaiting"].flag || thread["state"].string == "waiting"
    let tint: Color =
      thread["closed"].flag
      ? .green
      : thread["overdue"].flag
        ? .red : thread["state"].string == "ai" ? .purple : pending ? .indigo : .orange
    let icon =
      thread["closed"].flag
      ? "checkmark"
      : thread["state"].string == "ai" ? "sparkles" : pending ? "ellipsis" : "arrow.turn.up.left"
    let preview =
      thread["preview"].string.isEmpty ? thread["subject"].string : thread["preview"].string
    HStack(spacing: 12) {
      DeskAvatar(source: thread, size: 56)
      VStack(alignment: .leading, spacing: 6) {
        HStack(alignment: .firstTextBaseline, spacing: 5) {
          Text(verbatim: thread["label"].string).font(.headline)
            .fixedSize(horizontal: false, vertical: true).foregroundStyle(.primary)
          Spacer(minLength: 2)
          Text(
            Calendar.current.isDateInToday(date)
              ? date.formatted(date: .omitted, time: .shortened)
              : Calendar.current.isDateInYesterday(date)
                ? tr("昨天") : date.formatted(date: .numeric, time: .omitted)
          )
          .font(.caption2).foregroundStyle(.secondary).fixedSize()
        }
        HStack(spacing: 8) {
          Text(preview.isEmpty ? tr("暂无消息") : preview)
            .font(.subheadline).lineLimit(2).fixedSize(horizontal: false, vertical: true)
            .foregroundStyle(pending ? Color.primary : Color.secondary)
            .frame(maxWidth: .infinity, alignment: .leading)
          Group {
            if badge > 0 {
              Text(badge > 99 ? "99+" : String(badge)).monospacedDigit()
            } else {
              Image(systemName: icon)
            }
          }.font(.caption2.bold()).foregroundStyle(.white).frame(minWidth: 22, minHeight: 22)
            .background(badge > 0 ? Color.fast : tint, in: Capsule()).accessibilityHidden(badge == 0)
        }
        HStack(spacing: 6) {
          Text(hint).fontWeight(.medium).foregroundStyle(flat && pending ? tint : Color.secondary)
          if thread["priority"].int >= 2 {
            Text(thread["priority"].int == 3 ? tr("紧急") : tr("重要")).foregroundStyle(.orange)
          }
          Spacer(minLength: 0)
          if thread["due"].int > 0 && !thread["closed"].flag {
            Text(thread["due"].date)
          } else if thread["awaiting"].flag && thread["waiting_since"].int > 0 {
            Text(Date(timeIntervalSince1970: Double(thread["waiting_since"].int)), style: .timer)
              .monospacedDigit().fixedSize()
          }
        }.font(.caption).foregroundStyle(.secondary)
      }
    }.multilineTextAlignment(.leading)
      .padding(.horizontal, flat ? 16 : 12).padding(.vertical, 12)
      .frame(maxWidth: .infinity, alignment: .leading)
      .background {
        if !flat {
          RoundedRectangle(cornerRadius: 15).fill(tint.opacity(pending ? 0.11 : 0.045))
        }
      }
      .overlay(alignment: .leading) {
        if !flat && pending { Capsule().fill(tint).frame(width: 4).padding(.vertical, 13) }
      }
      .contentShape(Rectangle())
  }
}

struct DeskAccount: View {
  @EnvironmentObject private var model: DeskModel
  @State private var confirm = false
  @AppStorage("desk.appearance") private var appearance = "auto"
  @AppStorage(InterfaceLanguage.key) private var language = "auto"
  var body: some View {
    List {
      Section {
        HStack(spacing: 12) {
          DeskAvatar(source: model.person, size: 48)
          VStack(alignment: .leading, spacing: 4) {
            Text(verbatim: model.person.name).font(.headline)
            if !model.person["email"].string.isEmpty {
              Text(verbatim: model.person["email"].string).font(.subheadline).foregroundStyle(.secondary)
            }
          }
        }.padding(.vertical, 4)
        if model.dutyState["supervisor"].flag {
          Text(tr("可查看团队会话")).font(.footnote).foregroundStyle(.secondary)
        }
      }
      Section { DeskShiftRow() }
      Section {
        Button {
          model.sheet = .notices
        } label: {
          HStack {
            Label(tr("后台收件箱"), systemImage: "bell")
            Spacer()
            if model.noticeUnread > 0 {
              Text(verbatim: model.noticeUnread > 99 ? "99+" : String(model.noticeUnread))
                .font(.caption.bold()).monospacedDigit().foregroundStyle(.white)
                .padding(.horizontal, 6).padding(.vertical, 2).background(Color.fast, in: Capsule())
            }
          }
        }
        Button {
          model.sheet = .noticeSettings
        } label: {
          Label(tr("通知偏好"), systemImage: "gearshape")
        }
      } footer: {
        Text(model.dutyState["pushable"].flag ? tr("已登记推送") : tr("未登记推送"))
      }
      Section(tr("通用设置")) {
        Picker(tr("外观"), selection: $appearance) {
          Text(tr("跟随系统")).tag("auto")
          Text(tr("浅色")).tag("light")
          Text(tr("深色")).tag("dark")
        }
        Picker(tr("语言"), selection: $language) {
          Text(tr("跟随系统")).tag("auto")
          Text("简体中文").tag("zh")
          Text("English").tag("en")
        }
        HStack {
          Text(tr("快猫客服"))
          Spacer()
          Text(Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "—")
            .foregroundStyle(.secondary)
        }
      }
      Button(tr("退出登录"), role: .destructive) { confirm = true }
        .disabled(model.busy)
        .confirmationDialog(tr("退出登录"), isPresented: $confirm) {
          Button(tr("退出登录"), role: .destructive) { Task { await model.logout() } }
          Button(tr("取消"), role: .cancel) {}
        } message: {
          Text(tr("退出前请先转交或结束仍在接待的会话。"))
        }
    }
  }
}

struct DeskLibrary: Codable, Sendable {
  var rows = [Value]()
  var names = [String]()
  var date = Date.distantPast
  var version = ""

  func matches(_ term: String, category: String) -> [Value] {
    let text = term.trimmingCharacters(in: .whitespacesAndNewlines)
    return rows.filter { row in
      let label = row["category"].string.isEmpty ? "未分类" : row["category"].string
      guard category.isEmpty || label == category else { return false }
      return text.isEmpty || [row["title"].string, row["body"].string, label].contains {
        $0.localizedCaseInsensitiveContains(text)
      }
    }
  }
}

struct DeskReplyLibrary: View {
  @EnvironmentObject private var model: DeskModel
  @State private var query = ""
  @State private var category = ""
  private var names: [String] { model.library.names }
  private var rows: [Value] { model.library.matches(query, category: category) }
  @State private var copied = ""
  @State private var edit = Value.none
  @State private var presenting = false
  private var manager: Bool {
    model.person["role"].string == "manager"
      || model.person["roles"].items.contains { $0.string == "manager" }
  }

  var body: some View {
    List {
      Section {
        TextField(tr("搜索回复内容"), text: $query)
        Picker(tr("分类"), selection: $category) {
          Text(tr("全部分类")).tag("")
          ForEach(names, id: \.self) { Text($0).tag($0) }
        }
        if manager {
          Button(tr("新建快捷回复")) {
            edit = .none
            presenting = true
          }
        }
      }
      if model.libraryFailed {
        Button(tr("同步失败，点此重试")) { Task { await model.syncLibrary(force: true) } }
      }
      if rows.isEmpty && !model.libraryFailed {
        if model.libraryLoading { ProgressView() }
        else { Text(tr("没有匹配的内容")).foregroundStyle(.secondary) }
      }
      ForEach(rows, id: \.id) { item in
        VStack(alignment: .leading, spacing: 10) {
          Text(item["body"].string).textSelection(.enabled)
          HStack {
            Text(item["category"].string.isEmpty ? tr("未分类") : item["category"].string).font(
              .caption
            ).foregroundStyle(.secondary)
            Spacer()
            Button(copied == item.id ? tr("已复制") : tr("复制")) {
              UIPasteboard.general.string = item["body"].string
              copied = item.id
            }
            if manager {
              Button(tr("编辑")) {
                edit = item
                presenting = true
              }
            }
          }.buttonStyle(.borderless)
        }.padding(.vertical, 4)
      }
    }
    .task { await model.syncLibrary() }
    .refreshable { await model.syncLibrary(force: true) }
    .sheet(isPresented: $presenting, onDismiss: { Task { await model.syncLibrary(force: true) } }) {
      DeskReplyEditor(api: model.api, item: edit, categories: names)
    }
  }
}

private struct DeskReplyEditor: View {
  let api: API
  let item: Value
  let categories: [String]
  @Environment(\.dismiss) private var dismiss
  @State private var content = ""
  @State private var category = ""
  @State private var newName = ""
  @State private var busy = false
  @State private var warning = ""
  @State private var newID = UUID().uuidString
  var body: some View {
    NavigationContainer {
      Form {
        Picker(tr("分类"), selection: $category) {
          Text(tr("未分类")).tag("")
          ForEach(categories.filter { $0 != "未分类" }, id: \.self) { Text($0).tag($0) }
        }
        TextField(tr("新建分类"), text: $newName)
        Section(tr("回复内容")) { TextEditor(text: $content).frame(minHeight: 160) }
        if !warning.isEmpty { Text(warning).foregroundStyle(.red) }
        Button(tr("保存")) { Task { await save() } }.disabled(
          content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || content.utf8.count > 4800)
      }.disabled(busy).navigationTitle(tr("快捷回复"))
        .onAppear {
          content = item["body"].string
          category = item["category"].string
        }
    }.interactiveDismissDisabled(busy)
  }
  private func save() async {
    busy = true
    defer { busy = false }
    do {
      let name = newName.trimmingCharacters(in: .whitespacesAndNewlines)
      if !name.isEmpty { _ = try await api.call("addDeskCategory", ["name": .string(name)]) }
      var fields: Fields = [
        "kind": "reply", "id": .string(item.id.isEmpty ? newID : item.id), "body": .string(content),
        "published": true, "revision": .number(item["revision"].int),
        "category": .string(name.isEmpty ? category : name),
      ]
      for k in ["locale", "audience", "personal", "starts"] {
        if let v = item.fields[k] { fields[k] = v }
      }
      _ = try await api.call("saveDeskReply", fields)
      dismiss()
    } catch { warning = error.localizedDescription }
  }
}
