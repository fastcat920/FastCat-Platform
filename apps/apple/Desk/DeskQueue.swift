import SwiftUI

struct DeskQuery: Hashable {
  static let limit = 20
  var view = "open"
  var search = ""
  var offset = 0
  var customers = false

  var fields: Fields {
    [
      "view": .string(view), "q": .string(search), "offset": .number(offset),
      "limit": .number(Self.limit),
    ]
  }
}

private enum DeskFilter: String, CaseIterable {
  case open, waiting, mine, urgent, follow, customer, resolved, ai, overdue, unread, member, guest, closed, all

  var title: String {
    switch self {
    case .open: tr("进行中")
    case .waiting: tr("待接待")
    case .mine: tr("我的会话")
    case .urgent: tr("紧急")
    case .follow: tr("待跟进")
    case .customer: tr("待用户回复")
    case .resolved: tr("已解决")
    case .ai: tr("AI 接待中")
    case .overdue: tr("超时未回复")
    case .unread: tr("未读")
    case .member: tr("会员")
    case .guest: tr("访客")
    case .closed: tr("已结束")
    case .all: tr("全部会话")
    }
  }
}

struct DeskQueue: View {
  @EnvironmentObject private var model: DeskModel
  let customers: Bool
  @State private var input = ""
  @FocusState private var searching: Bool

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
    query = DeskQuery(view: query.view, search: term, customers: customers)
  }

  private var searchBar: some View {
    HStack {
      Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
      TextField(
        model.capabilities.contains("profile") ? tr("会话 ID、会员号或邮箱") : tr("会话 ID 或前 6 位"),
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

  private var filter: some View {
    Picker(tr("会话分类"), selection: $model.conversations.view) {
      ForEach(
        DeskFilter.allCases.filter { $0 != .all || model.dutyState["supervisor"].flag },
        id: \.rawValue
      ) { view in
        let count = model.queueData["counts"][view.rawValue]
        Text(model.queueData.fields.isEmpty ? view.title : "\(view.title) · \(count.int)").tag(
          view.rawValue)
      }
    }.pickerStyle(.menu)
      .onValueChange(model.conversations.view) { _, _ in model.conversations.offset = 0 }
  }

  private var pagination: some View {
    let total = model.queueData["total"].int
    return HStack {
      Button(tr("上一页")) { query.offset = max(0, query.offset - DeskQuery.limit) }.disabled(
        query.offset == 0)
      Spacer()
      Text(tr("第 {0} 页 · 共 {1} 条", 1 + query.offset / DeskQuery.limit, total))
        .font(.footnote).foregroundStyle(.secondary)
      Spacer()
      Button(tr("下一页")) { query.offset += DeskQuery.limit }.disabled(
        query.offset + DeskQuery.limit >= total)
    }.buttonStyle(.borderless)
  }

  var body: some View {
    List {
      if !customers { DeskShiftRow() }
      Section {
        if !customers { filter }
        searchBar
      } footer: {
        if customers { Text(tr("仅显示当前由我接待的客户。")) }
      }
      if model.queueFailed {
        Button(tr("同步失败，点此重试")) { Task { await model.load() } }
      } else if model.request != query || model.queueData.fields.isEmpty {
        ProgressView().frame(maxWidth: .infinity)
      } else if model.queue.isEmpty {
        Label(
          query.search.isEmpty ? tr("暂无会话") : tr("没有匹配的会话"),
          systemImage: "bubble.left.and.bubble.right"
        )
        .foregroundStyle(.secondary)
      } else {
        ForEach(model.queue, id: \.id) { thread in
          Button {
            if customers {
              model.path = [DeskRoute(thread, kind: .customer)]
            } else {
              model.open(thread)
            }
          } label: {
            DeskRow(thread: thread)
          }.disabled(model.busy)
        }
        if model.queueData["total"].int > DeskQuery.limit { pagination }
      }
    }
    .refreshable { await model.load() }
    .onAppear { input = query.search }
  }
}

private struct DeskRow: View {
  let thread: Value
  private var state: String {
    if thread["closed"].flag { return tr("已结束") }
    if thread["mine"].flag {
      switch thread["progress"].string {
      case "customer": return tr("待用户回复")
      case "follow": return tr("待跟进")
      case "resolved": return tr("已解决")
      default: return tr("正在接待")
      }
    }
    if thread["assigned"].flag { return tr("接待坐席 {0}", thread["owner"].string) }
    if thread["state"].string == "ai" { return tr("AI 接待中") }
    return tr("等待接单")
  }
  var body: some View {
    HStack(spacing: 12) {
      Image(systemName: thread["member"].flag ? "person.crop.circle.fill" : "person.crop.circle")
        .font(.title2)
      VStack(alignment: .leading, spacing: 6) {
        Text(thread["label"].string).font(.headline).foregroundStyle(.primary)
        Text(state).font(.subheadline).foregroundStyle(.secondary)
        if !thread["subject"].string.isEmpty {
          Text(thread["subject"].string).lineLimit(1).font(.subheadline)
        }
        if thread["priority"].int >= 2 {
          Text(thread["priority"].int == 3 ? tr("紧急") : tr("重要")).foregroundStyle(.orange).font(.caption.bold())
        }
        if thread["due"].int > 0 && !thread["closed"].flag {
          Label(Date(timeIntervalSince1970: Double(thread["due"].int)).formatted(), systemImage: "clock").font(.caption)
        }
        let waiting = thread["waiting_since"].int
        if waiting > 0 {
          HStack {
            Text(tr("等待中"))
            Text(Date(timeIntervalSince1970: Double(waiting)), style: .timer).monospacedDigit()
          }.font(.caption).foregroundStyle(.orange)
        } else {
          Text(
            Date(timeIntervalSince1970: Double(thread["latest"].int)),
            format: .dateTime.month().day().hour().minute()
          )
          .font(.caption).foregroundStyle(.secondary)
        }
      }
      Spacer()
      if thread["unread"].int > 0 {
        Text("\(thread["unread"].int)").font(.caption.bold()).padding(7)
          .foregroundStyle(.white).background(.red, in: Capsule())
          .accessibilityLabel(tr("{0} 条未读", thread["unread"].int))
      }
      Image(systemName: "chevron.right").font(.footnote).foregroundStyle(.tertiary)
    }.padding(.vertical, 4)
  }
}

struct DeskAccount: View {
  @EnvironmentObject private var model: DeskModel
  @State private var confirm = false
  var body: some View {
    List {
      Section {
        Label(model.person.name, systemImage: "person.crop.circle").font(.headline)
        if !model.person["email"].string.isEmpty {
          Text(model.person["email"].string).foregroundStyle(.secondary)
        }
        if model.dutyState["supervisor"].flag {
          Text(tr("可查看团队会话")).font(.footnote).foregroundStyle(.secondary)
        }
      }
      Section(tr("值班设置")) { DeskShiftRow() }
      Section {
        Button {
          model.sheet = .notices
        } label: {
          Label(tr("后台收件箱"), systemImage: "bell").badge(model.noticeUnread)
        }
        Button {
          model.sheet = .noticeSettings
        } label: {
          Label(tr("通知偏好"), systemImage: "gearshape")
        }
      } footer: {
        Text(model.dutyState["pushable"].flag ? tr("已登记推送") : tr("未登记推送"))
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
