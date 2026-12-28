import SwiftUI
import UserNotifications

#if !FCP_DESK
  extension Member {
    // Never open a conversation solely on the strength of a pushed identifier.
    // supportRead acknowledges both the transcript and its inbox entries.
    func openSupportNotice(thread: String) async {
      guard signedIn, ready, !missingConfiguration, !update["required"].flag else { return }
      guard supportEnabled else {
        sheet = .notices
        message = tr("在线客服暂未开放")
        return
      }
      let generation = sessionGeneration
      let origin = sheet
      do {
        let current = try await api.call("supportStatus")
        guard !Task.isCancelled, signedIn, generation == sessionGeneration, sheet == origin,
          supportEnabled, !update["required"].flag else { return }
        guard !current.id.isEmpty, thread.isEmpty || thread == current.id else {
          sheet = .notices
          return
        }
        sheet = .support
      } catch {
        guard !Task.isCancelled, signedIn, generation == sessionGeneration, sheet == origin else { return }
        sheet = .notices
        handle(error)
      }
    }
    func followNotice(_ destination: String) {
      guard signedIn else { return }
      switch destination {
      case "orders": sheet = .orders
      case "devices": sheet = .devices
      case "coupons": sheet = .coupons
      case "gifts": sheet = .giftHistory
      case "support" where supportEnabled: sheet = .support
      case "home", "store", "invite":
        sheet = nil
        tab = destination == "store" ? 1 : (destination == "invite" ? 2 : 0)
      default: sheet = .notices
      }
    }
  }
#endif

extension InboxModel {
  func markNotices(_ items: [Value], read: Bool) async throws {
    let ids = items.filter { $0[read ? "read" : "received"].int == 0 }.map { $0["id"] }
    guard !ids.isEmpty else { return }
    _ = try await api.call("noticeReceipt", ["ids": .array(ids), "read": .bool(read)])
  }
}
#if !FCP_DESK
  extension Member {
    func syncNotices() async {
      guard signedIn, !syncingNotices, !missingConfiguration, !update["required"].flag else {
        return
      }
      let generation = sessionGeneration
      syncingNotices = true
      defer { syncingNotices = false }
      let bridge = NoticeBridge.shared
      await bridge.refresh(self)
      guard generation == sessionGeneration, signedIn, !Task.isCancelled else { return }
      do {
        let delta = try await api.call(
          "noticeSync",
          [
            "platform": .string(bridge.os), "local": .bool(localAlerts),
          ])
        guard generation == sessionGeneration, signedIn, !Task.isCancelled else { return }
        unifiedRewards = delta["rewards"].flag
        if announcementVersion != delta["announcementVersion"].string {
          let headline = delta["announcement"]
          announcement = ["urgent", "important", "maintenance"].contains(headline["level"].string)
            ? headline : .none
          storeAnnouncement = delta["storeAnnouncement"]
          announcementVersion = delta["announcementVersion"].string
        }
        unreadByTab = delta["unreadByTab"]
        noticeUnread = delta["unread"].int
        noticeLatest = delta["latest"].int
        if pushOptIn { bridge.badge(noticeUnread) }
        if let alert = delta["alerts"].items.last, localAlerts && sheet != .notices {
          await bridge.localAlert(alert.int)
        }
        await bridge.openPending()
      } catch let error as Failure where error.code == "unauthorized" {
        if sessionGeneration == generation && signedIn { handle(error) }
      } catch { /* Continue using the existing inbox on intermittent failure. */  }
    }
  }

#endif

extension Value {
  fileprivate var noticeId: Int { self["id"].int }
}
#if !FCP_DESK
  enum InboxTab { case all, messages, announcements }

  struct MessageCenter: View {
    @EnvironmentObject private var model: Member
    var body: some View {
      VStack(spacing: 0) {
        Picker(tr("消息中心"), selection: $model.inboxTab) {
          Text(tr("全部")).tag(InboxTab.all)
          Text(tr("消息")).tag(InboxTab.messages)
          Text(tr("公告")).tag(InboxTab.announcements)
        }
        .pickerStyle(.segmented)
        .padding()
        if model.inboxTab == .announcements {
          AnnouncementView(id: "")
        } else {
          AccountNotices(messagesOnly: model.inboxTab == .messages).id(model.inboxTab)
        }
      }
    }
  }
#endif

struct AccountNotices: View {
  var messagesOnly = true
  @EnvironmentObject private var model: InboxModel
  @State private var rows: [Value] = []
  @State private var loading = false
  @State private var failed = false
  @State private var more = false
  @State private var unseenOnly = false
  @State private var readIDs: Set<Int> = []
  @State private var pendingRefresh = false
  private var unread: [Value] {
    rows.filter { $0["read"].int == 0 && !readIDs.contains($0.noticeId) }
  }
  var body: some View {
    InboxPage {
      #if FCP_DESK
        Block {
          Action(title: tr("通知偏好"), icon: "bell.badge") { model.sheet = .noticeSettings }
          Action(title: tr("值班设置"), icon: "clock") { model.sheet = .duty }
        }
      #else
        if !model.unifiedRewards && !model.snapshot["marketing"]["items"].items.isEmpty {
          Block {
            Action(
              title: tr("旧版权益消息"), icon: "gift",
              value: model.offerUnread > 0 ? tr("{0} 条未读", model.offerUnread) : ""
            ) { model.sheet = .news }
          }
        }
      #endif
      HStack {
        Button(unseenOnly ? tr("全部消息") : tr("未读消息")) { unseenOnly.toggle() }
        Spacer()
        if !unread.isEmpty {
          Button(tr("本页标为已读")) { Task { await read(unread) } }.disabled(loading)
        }
      }
      #if os(iOS)
        .buttonStyle(.borderless)
      #endif
      if failed || pendingRefresh {
        Button(failed ? tr("重试") : tr("刷新消息")) { Task { await load(false) } }
      }
      if !loading && !failed && (unseenOnly ? unread : rows).isEmpty {
        Text(unseenOnly ? tr("无未读消息") : tr("暂无消息")).foregroundStyle(.secondary)
      }
      ForEach(unseenOnly ? unread : rows, id: \.noticeId) { item in
        let seen = item["read"].int > 0 || readIDs.contains(item.noticeId)
        Block {
          Action(
            title: item["title"].string,
            icon: item["destination"].string == "announcement"
              ? (seen ? "megaphone" : "megaphone.fill") : (seen ? "envelope.open" : "envelope.fill"),
            value: item["created"].date
          ) { Task { await read([item], destination: item["destination"].string) } }
          .accessibilityValue(seen ? tr("已读") : tr("未读")).disabled(loading)
          Text(item["body"].string).foregroundStyle(.secondary)
        }
      }
      if loading { ProgressView() }
      if more { Button(tr("加载更早消息")) { Task { await load(true) } }.disabled(loading) }
    }
    .task { await load(false) }
    .onValueChange(model.noticeLatest) { _, new in
      if let first = rows.first, new > first.noticeId {
        pendingRefresh = true
      } else if rows.isEmpty && new > 0 && !loading {
        Task { await load(false) }
      }
    }
  }
  private func load(_ append: Bool) async {
    guard !loading else { return }
    loading = true
    defer { loading = false }
    let generation = model.sessionGeneration
    do {
      let cursor = append ? rows.last?.noticeId ?? 0 : 0
      var query: Fields = ["before": .number(cursor)]
      #if !FCP_DESK
        query["messagesOnly"] = .bool(messagesOnly)
      #endif
      let page = try await model.api.call("noticePage", query)
      guard !Task.isCancelled, generation == model.sessionGeneration, model.sheet == .notices else {
        return
      }
      let items = page["items"].items.filter { !messagesOnly || $0["destination"].string != "announcement" }
      if !append {
        rows = []
        readIDs = []
        pendingRefresh = false
      }
      rows += items
      #if !FCP_DESK
        model.unifiedRewards = page["rewards"].flag
        model.unreadByTab = page["unreadByTab"]
      #endif
      model.noticeUnread = page["unread"].int
      more = items.count == 50
      failed = false
      try await model.markNotices(items, read: false)
    } catch {
      if generation == model.sessionGeneration && !Task.isCancelled {
        failed = true
        model.handle(error)
      }
    }
  }
  private func read(_ items: [Value], destination: String? = nil) async {
    guard !loading else { return }
    #if !FCP_DESK
      if destination == "support", let item = items.first {
        loading = true
        defer { loading = false }
        await model.openSupportNotice(thread: item["resource"].string)
        return
      }
      if destination == "announcement", let item = items.first, !item["resource"].string.isEmpty {
        model.openAnnouncement(item["resource"].string)
        return
      }
    #endif
    loading = true
    defer { loading = false }
    let generation = model.sessionGeneration
    do {
      for begin in stride(from: 0, to: items.count, by: 50) {
        guard generation == model.sessionGeneration, model.sheet == .notices else { return }
        let batch = Array(items[begin..<min(begin + 50, items.count)])
        try await model.markNotices(batch, read: true)
        guard generation == model.sessionGeneration else { return }
        readIDs.formUnion(batch.map(\.noticeId))
      }
      #if FCP_DESK
        if destination != nil, let item = items.first, model.sheet == .notices {
          await model.openStaffNotice(item)
        }
      #else
        if let destination, model.sheet == .notices {
          if items.first?["kind"].string == "client.update" {
            model.sheet = nil
            await model.checkConfiguration(manual: true)
          } else { model.followNotice(destination) }
        }
      #endif
      await model.syncNotices()
    } catch { if generation == model.sessionGeneration { model.handle(error) } }
  }
}

#if !FCP_DESK
  extension Member {
    func openAnnouncement(_ id: String) {
      guard signedIn, !id.isEmpty else { return }
      selectedAnnouncement = id
      sheet = .article
    }
    func acknowledgeAnnouncement(_ article: Value) async throws {
      _ = try await api.call("noticeArticleRead", [
        "id": article["id"], "revision": article["revision"], "round": article["round"], "read": true
      ])
    }
  }

  private func bulletinHeading(_ article: Value) -> String {
    switch article["level"].string {
    case "urgent": tr("紧急公告")
    case "important": tr("重要公告")
    case "maintenance": tr("节点维护")
    case "marketing": tr("优惠活动")
    default: tr("普通公告")
    }
  }

  struct AnnouncementBanner: View {
    @EnvironmentObject private var model: Member
    @Environment(\.scenePhase) private var phase
    var store = false
    @State private var prompt = false
    @State private var closing = false

    private func dismiss(_ item: Value) async {
      let generation = model.sessionGeneration
      closing = true
      defer { closing = false }
      do {
        _ = try await model.api.call("noticeArticleRead", [
          "id": item["id"], "round": item["round"], "revision": item["revision"], "dismiss": true
        ])
        guard generation == model.sessionGeneration else { return }
        let current = store ? model.storeAnnouncement : model.announcement
        if current.id == item.id && current["round"].int == item["round"].int {
          if store { model.storeAnnouncement = .none } else { model.announcement = .none }
        }
        await model.syncNotices()
      } catch {
        if generation == model.sessionGeneration { model.handle(error) }
      }
    }

    var body: some View {
      let news = store ? model.storeAnnouncement : model.announcement
      let urgent = news["level"].string == "urgent"
      let active = phase == .active && model.tab == (store ? 1 : 0) && model.sheet == nil
      let key = news.id + "/" + String(news["round"].int) + "/" + String(news["revision"].int)
      if !news.id.isEmpty && (news["ends"].int == 0 || news["ends"].int > Int(Date().timeIntervalSince1970)) {
        HStack(spacing: 4) {
          Button {
            model.openAnnouncement(news.id)
          } label: {
            HStack(spacing: 8) {
              Image(systemName: urgent ? "exclamationmark.triangle.fill" : store ? "tag.fill" : "megaphone.fill")
              Text(news["title"].string).lineLimit(1).truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
              Image(systemName: "chevron.right").font(.caption)
            }
            .frame(minHeight: 44).contentShape(Rectangle())
          }
          .accessibilityLabel(bulletinHeading(news) + " · " + news["title"].string)
          Button {
            Task { await dismiss(news) }
          } label: {
            Image(systemName: "xmark").font(.subheadline)
              .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
          }
          .disabled(closing)
          .accessibilityLabel(tr("收起公告"))
        }
        .font(.subheadline.weight(.medium))
        .foregroundStyle(urgent ? Color.red : Color.accentColor)
        #if os(tvOS)
          .buttonStyle(.card)
        #else
          .buttonStyle(.plain)
          .padding(.leading, 14)
          .background((urgent ? Color.red : Color.accentColor).opacity(0.08), in: RoundedRectangle(cornerRadius: 12))
          #if os(iOS)
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
          #endif
        #endif
        .id(key)
        .task(id: active ? key : "") {
          guard active else { return }
          let generation = model.sessionGeneration
          while !Task.isCancelled && generation == model.sessionGeneration {
            do {
              let verdict = try await model.api.call("noticeArticleView", [
                "id": news["id"], "revision": news["revision"], "round": news["round"]
              ])
              guard !Task.isCancelled, generation == model.sessionGeneration else { return }
              let retry = verdict["retry"].int
              if retry <= 0 {
                prompt = urgent && verdict["prompt"].flag
                return
              }
              let wait = max(1, retry - Int(Date().timeIntervalSince1970))
              try await Task.sleep(nanoseconds: UInt64(wait) * 1_000_000_000)
            } catch { return }
          }
        }
        .alert(tr("紧急公告"), isPresented: $prompt) {
          Button(tr("查看公告")) { model.openAnnouncement(news.id) }
          Button(tr("稍后查看"), role: .cancel) {}
        } message: { Text(news["title"].string) }
      }
    }
  }

  struct AnnouncementView: View {
    @EnvironmentObject private var model: Member
    let id: String
    @State private var rows: [Value]?
    @State private var failed = false
    @State private var readError = false
    var body: some View {
      ToolForm {
        if failed {
          Button(tr("重试")) { Task { await load() } }
        } else if let rows {
          if rows.isEmpty {
            Text(id.isEmpty ? tr("暂无公告") : tr("公告已下架或不可见"))
          }
          ForEach(rows, id: \.id) { item in
            Block {
              if id.isEmpty {
                Action(title: item["title"].string, icon: item["read"].int == 0 ? "envelope.fill" : "envelope.open",
                  value: bulletinHeading(item) + " · " + item["starts"].date) { model.openAnnouncement(item.id) }
              } else {
                Text(item["title"].string).font(.title2.bold())
                Text(bulletinHeading(item) + " · " + item["starts"].date).font(.footnote).foregroundStyle(.secondary)
                Text(item["body"].string).fixedSize(horizontal: false, vertical: true)
                if readError { Button(tr("已读状态同步失败")) { Task { await load() } } }
              }
            }
          }
        } else {
          ProgressView()
        }
        if !id.isEmpty {
          Button(tr("全部公告")) {
            model.inboxTab = .announcements
            model.sheet = .notices
          }
        }
      }.task(id: id.isEmpty ? model.announcementVersion : id) { await load() }
    }
    private func load() async {
      let generation = model.sessionGeneration
      failed = false
      readError = false
      do {
        let response = try await model.api.call(id.isEmpty ? "noticeAnnouncements" : "noticeArticle",
          id.isEmpty ? [:] : ["id": .string(id)])
        guard generation == model.sessionGeneration, !Task.isCancelled else { return }
        rows = response.items
        if !id.isEmpty, let item = response.items.first, item["opened"].int == 0 {
          do {
            try await model.acknowledgeAnnouncement(item)
            if generation == model.sessionGeneration {
              if model.announcement.id == item.id && model.announcement["round"].int == item["round"].int {
                model.announcement = .none
              }
              if model.storeAnnouncement.id == item.id && model.storeAnnouncement["round"].int == item["round"].int {
                model.storeAnnouncement = .none
              }
              await model.syncNotices()
            }
          } catch { readError = item["read"].int == 0 }
        }
      } catch {
        if generation == model.sessionGeneration && !Task.isCancelled {
          failed = true
          model.handle(error)
        }
      }
    }
  }
#endif
