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
    #if !FCP_DESK
      let generation = sessionGeneration
    #endif
    let ids = items.filter { item in
      #if !FCP_DESK
        if read && inboxRead.confirmed.contains(item.noticeId) { return false }
      #endif
      return item[read ? "read" : "received"].int == 0
    }.map { $0["id"] }
    guard !ids.isEmpty else { return }
    _ = try await api.call("noticeReceipt", ["ids": .array(ids), "read": .bool(read)])
    #if !FCP_DESK
      if read && generation == sessionGeneration {
        inboxRead.acknowledge(ids.map(\.int))
        if syncingNotices { noticesPending = true }
      }
    #endif
  }
}
#if !FCP_DESK
    private extension Value {
      var eligibleForHome: Bool {
        self["pinned"].flag || (self["seen"].int == 0 && self["read"].int == 0)
      }
    }

    extension Member {
      var homeAnnouncements: [Value] {
        let now = Int(Date().timeIntervalSince1970)
        func visible(_ item: Value) -> Bool {
          !item.id.isEmpty && item.eligibleForHome && (item["ends"].int == 0 || item["ends"].int > now)
        }
        let cards = headlines.filter(visible)
        return cards.isEmpty && visible(announcement) ? [announcement] : cards
      }
    }

  extension Member {
    func syncNotices() async {
      guard signedIn, !syncingNotices, !missingConfiguration, !update["required"].flag else {
        return
      }
      let generation = sessionGeneration
      syncingNotices = true
      defer {
        syncingNotices = false
        if noticesPending {
          noticesPending = false
          Task { await syncNotices() }
        }
      }
      let bridge = NoticeBridge.shared
      await bridge.refresh(self)
      guard generation == sessionGeneration, signedIn, !Task.isCancelled else { return }
      do {
        let revision = inboxRead.revision
        let delta = try await api.call(
          "noticeSync",
          [
            "platform": .string(bridge.os), "local": .bool(localAlerts),
          ])
        guard generation == sessionGeneration, signedIn, !Task.isCancelled else { return }
        guard revision == inboxRead.revision else { noticesPending = true; return }
        unifiedRewards = delta["rewards"].flag
        let total = delta["unread"].int
        let messages: Int? = if case let .number(n) = delta["messageUnread"] { n } else { nil }
        // A simultaneous arrival can hide a remote receipt in the unread total.
        if noticeLatest != delta["latest"].int || total != noticeUnread ||
          inboxCounts?.messages != messages {
          inboxRead.remoteChange()
        }
        noticeUnread = total
        if let messages {
          inboxCounts = (messages, max(0, noticeUnread - messages))
        } else { inboxCounts = nil }
        noticeLatest = delta["latest"].int
        updateAppIcon()
        if announcementVersion != delta["announcementVersion"].string {
            var feed = delta["announcements"].items.filter(\.eligibleForHome)
            var retryHomeList = false
            // Closing the old banner suppresses prompts, not the passive home carousel.
            if feed.count < 5 {
              let list = try? await api.call("noticeAnnouncements")
              guard generation == sessionGeneration, signedIn, !Task.isCancelled else { return }
              if let list {
                let existing = Set(feed.map(\.id))
                for item in list.items where !existing.contains(item.id) && item["dismissed"].flag && item.eligibleForHome
                  && ["normal", "important", "maintenance", "urgent"].contains(item["level"].string) {
                  var fields = item.fields
                  fields["seen"] = item["read"]
                  feed.append(.object(fields))
                }
                feed.sort { lhs, rhs in
                  for field in ["pinned", "seen", "level", "starts", "number"] {
                    func score(_ item: Value) -> Int {
                      switch field {
                      case "pinned": return item[field].flag ? 1 : 0
                      case "seen": return item[field].int == 0 ? 1 : 0
                      case "level": return ["important": 1, "urgent": 2][item[field].string] ?? 0
                      default: return item[field].int
                      }
                    }
                    if score(lhs) != score(rhs) { return score(lhs) > score(rhs) }
                  }
                  return false
                }
              } else if feed.isEmpty {
                // Retry on the next sync instead of caching a failed empty list.
                retryHomeList = true
              }
            }
          let headline = delta["announcement"]
          announcement = ["normal", "urgent", "important", "maintenance"].contains(headline["level"].string)
            ? headline : .none
            headlines = Array(feed.prefix(5))

          storeAnnouncement = delta["storeAnnouncement"]
          announcementVersion = delta["announcementVersion"].string
          if retryHomeList { announcementVersion = "" }
        }
        let alert = localAlerts && !bridge.inForeground && sheet != .notices ? delta["alerts"].items.last : nil
        let silent = alert.map { delta["silentAlerts"].items.contains($0) } ?? false
        bridge.foreground(delta["sound"], hasSystemAlert: alert != nil && !silent)
        if let alert {
          await bridge.localAlert(alert.int, silent: silent, support: delta["supportAlerts"].items.contains(alert))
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
    private func caption(_ title: String, _ count: Int?) -> String {
      guard let count, count > 0 else { return tr(title) }
      return tr(title) + " " + (count > 99 ? "99+" : String(count))
    }
    @EnvironmentObject private var model: Member
    var body: some View {
      VStack(spacing: 0) {
        #if os(iOS)
          FCSegmentedPicker(
            label: tr("消息中心"),
            options: [
              (.all, caption("全部", model.noticeUnread)),
              (.messages, caption("消息", model.inboxCounts?.messages)),
              (.announcements, caption("公告", model.inboxCounts?.announcements)),
            ],
            selection: $model.inboxTab
          ).padding(FCDesignTokens.inset)
          TabView(selection: $model.inboxTab) {
            AccountNotices(messagesOnly: false).tag(InboxTab.all)
            AccountNotices(messagesOnly: true).tag(InboxTab.messages)
            AnnouncementView(id: "").tag(InboxTab.announcements)
          }
          .tabViewStyle(.page(indexDisplayMode: .never))
          .onValueChange(model.inboxTab) { _, _ in Feedback.select() }
        #else
          Picker(tr("消息中心"), selection: $model.inboxTab) {
            Text(caption("全部", model.noticeUnread)).tag(InboxTab.all)
            Text(caption("消息", model.inboxCounts?.messages)).tag(InboxTab.messages)
            Text(caption("公告", model.inboxCounts?.announcements)).tag(InboxTab.announcements)
          }.pickerStyle(.segmented).padding()
          if model.inboxTab == .announcements {
            AnnouncementView(id: "")
          } else {
            AccountNotices(messagesOnly: model.inboxTab == .messages).id(model.inboxTab)
          }
        #endif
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
  #if FCP_DESK
    @State private var readIDs: Set<Int> = []
  #else
    private var readIDs: Set<Int> { model.inboxRead.confirmed }
    @State private var reconciled = 0
    private var activePage: Bool { model.inboxTab == (messagesOnly ? .messages : .all) }
  #endif
  @State private var pendingRefresh = false
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var atTop = true
  private var unread: [Value] {
    rows.filter { $0["read"].int == 0 && !readIDs.contains($0.noticeId) }
  }
  @ViewBuilder private var inboxActions: some View {
    #if !FCP_DESK
      FCButtonGroup { inboxButtons }
    #else
      HStack { inboxButtons }
        #if os(iOS)
          .buttonStyle(.borderless)
        #endif
    #endif
  }

  @ViewBuilder private var inboxButtons: some View {
    Button(unseenOnly ? tr("全部消息") : tr("未读消息")) { unseenOnly.toggle() }
      .fcAction(.secondary, size: .small, fullWidth: true)
    #if !os(iOS) || FCP_DESK
      Spacer()
    #endif
    if !unread.isEmpty {
      Button(tr("本页标为已读")) { Task { await read(unread) } }
        .fcAction(.neutral, size: .small, fullWidth: true).disabled(loading)
    }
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
      inboxActions
      .onAppear { atTop = true }
      .onDisappear { atTop = false }
      if failed || pendingRefresh {
        Button(failed ? tr("重试") : tr("刷新消息")) { Task { await load(false) } }
          .fcAction(.secondary, size: .small)
      }
      if !loading && !failed && (unseenOnly ? unread : rows).isEmpty {
        Text(unseenOnly ? tr("无未读消息") : tr("暂无消息")).foregroundStyle(.secondary)
      }
      ForEach(unseenOnly ? unread : rows, id: \.noticeId) { item in
        let seen = item["read"].int > 0 || readIDs.contains(item.noticeId)
        Block {
          Action(
            title: item.localized("title"),
            icon: item["destination"].string == "announcement"
              ? (seen ? "megaphone" : "megaphone.fill") : (seen ? "envelope.open" : "envelope.fill"),
            value: item["created"].date
          ) { Task { await read([item], destination: item["destination"].string) } }
          .transition(reduceMotion ? .identity : .move(edge: .top).combined(with: .opacity))
          .accessibilityValue(seen ? tr("已读") : tr("未读")).disabled(loading)
          #if os(iOS) && !FCP_DESK
            .swipeActions(allowsFullSwipe: false) {
              if !seen {
                Button(tr("标为已读")) { Task { await read([item]) } }.tint(.accentColor)
              }
            }
            .previewMenu {
              Button(tr("复制")) { model.feedback.copy(item.localized("body")) }
            } preview: {
              VStack(alignment: .leading, spacing: 10) {
                Text(item.localized("title")).font(.headline)
                Text(item.localized("body")).lineLimit(12)
              }.padding()
            }
          #endif
          Text(item.localized("body")).foregroundStyle(.secondary)
        }
      }
      if loading {
        #if os(iOS) && !FCP_DESK
          if rows.isEmpty { LoadingRows() } else { ProgressView() }
        #else
          ProgressView()
        #endif
      }
      if more {
        Button(tr("加载更早消息")) { Task { await load(true) } }
          .fcAction(.neutral, size: .medium).disabled(loading)
          #if os(iOS) && !FCP_DESK
            .onAppear {
              if !failed && !loading && !unseenOnly && model.inboxTab == (messagesOnly ? .messages : .all) {
                Task { await load(true) }
              }
            }
          #endif
      }
    }
    #if os(iOS) && !FCP_DESK
      .task(id: model.inboxTab) {
        guard model.inboxTab == (messagesOnly ? .messages : .all) else { return }
        if rows.isEmpty || (pendingRefresh && atTop) { await load(false) }
      }
      .task(id: activePage && !loading && !rows.isEmpty ? model.inboxRead.remoteRevision : nil) {
        guard activePage, !loading, !rows.isEmpty, reconciled != model.inboxRead.remoteRevision else { return }
        await reconcileLoadedRows()
      }
      .refreshable { await load(false) }
    #else
      .task { await load(false) }
    #endif
    .onValueChange(model.noticeLatest) { _, new in
      if let first = rows.first, new > first.noticeId {
        pendingRefresh = true
        #if os(iOS) && !FCP_DESK
          if atTop && !loading && model.inboxTab == (messagesOnly ? .messages : .all) {
            Task { await load(false) }
          }
        #endif
      } else if rows.isEmpty && new > 0 && !loading {
        Task { await load(false) }
      }
    }
  }
  #if os(iOS) && !FCP_DESK
    // Refresh read flags for already loaded rows without replacing the list,
    // dropping earlier pages, or jumping to the top.
    private func reconcileLoadedRows() async {
      let revision = model.inboxRead.remoteRevision
      let generation = model.sessionGeneration
      let ids = unread.map(\.noticeId)
      guard let oldest = ids.min(), let newest = ids.max() else { reconciled = revision; return }
      // 'before' is exclusive. Skip notifications newer than this loaded range.
      var cursor = newest < Int.max ? newest + 1 : 0
      do {
        for _ in stride(from: 0, to: rows.count, by: 50) {
          let page = try await model.api.call("noticePage", [
            "before": .number(cursor), "messagesOnly": .bool(messagesOnly)
          ])
          guard !Task.isCancelled, generation == model.sessionGeneration, model.sheet == .notices,
            model.inboxRead.remoteRevision == revision else { return }
          let items = page["items"].items
          model.inboxRead.merge(items.filter { $0["read"].int > 0 }.map(\.noticeId))
          guard items.count == 50, let next = items.last?.noticeId, next > oldest,
            cursor == 0 || next < cursor else { break }
          cursor = next
        }
        reconciled = revision
      } catch {
        if !Task.isCancelled, generation == model.sessionGeneration { pendingRefresh = true }
      }
    }
  #endif

  private func load(_ append: Bool) async {
    guard !loading else { return }
    loading = true
    defer { loading = false }
    let generation = model.sessionGeneration
    do {
      let cursor = append ? rows.last?.noticeId ?? 0 : 0
      var query: Fields = ["before": .number(cursor)]
      #if !FCP_DESK
        let revision = model.inboxRead.revision
        let remote = model.inboxRead.remoteRevision
        query["messagesOnly"] = .bool(messagesOnly)
      #endif
      let page = try await model.api.call("noticePage", query)
      guard !Task.isCancelled, generation == model.sessionGeneration, model.sheet == .notices else {
        return
      }
      let items = page["items"].items.filter { !messagesOnly || $0["destination"].string != "announcement" }
      if append {
        rows += items
      } else {
        let animate = !reduceMotion && !rows.isEmpty && rows.first?.noticeId != items.first?.noticeId
        #if FCP_DESK
          readIDs = []
        #else
          reconciled = remote
        #endif
        pendingRefresh = false
        withAnimation(animate ? .easeOut(duration: 0.2) : nil) { rows = items }
      }
      #if !FCP_DESK
        model.unifiedRewards = page["rewards"].flag
        model.inboxRead.merge(items.filter { $0["read"].int > 0 }.map(\.noticeId))
        if revision == model.inboxRead.revision { model.noticeUnread = page["unread"].int }
      #else
        model.noticeUnread = page["unread"].int
      #endif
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
        #if FCP_DESK
          readIDs.formUnion(batch.map(\.noticeId))
        #endif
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

  #if os(iOS)
    extension EnvironmentValues {
      // A host can pause rotation without disabling gestures, layout or loading.
      @Entry var bulletinRotationDelay: UInt64? = 3_000_000_000
    }
  #endif

  struct AnnouncementBanner: View {
    @EnvironmentObject private var model: Member
    @Environment(\.scenePhase) private var phase
    var store = false
    var showHome = true
    @State private var prompt = false
    @State private var position = 0
    #if os(iOS) || os(macOS)
      @State private var pageWidth: CGFloat = 0
      #if os(iOS)
        @GestureState(resetTransaction: Transaction(animation: HomeStyle.slide)) private var legacyDrag: CGFloat = 0
        @State private var panX: CGFloat = 0
        private var dragX: CGFloat {
          if #available(iOS 18, *) { return panX }
          return legacyDrag
        }
        @Environment(\.bulletinRotationDelay) private var rotationDelay
      #else
        private let dragX: CGFloat = 0
        private let rotationDelay: UInt64? = 3_000_000_000
      #endif

      private func advance(_ step: Int) {
        withAnimation(reduce ? nil : HomeStyle.slide) { position += step }
      }

      private func carousel(_ cards: [Value]) -> some View {
        let progress = BulletinMotion.progress(page: position, drag: reduce ? 0 : dragX,
          stride: pageWidth + HomeStyle.pageGap)
        return VStack(spacing: 0) {
          pages(cards, progress: progress)
            .background {
              GeometryReader { size in
                Color.clear.onAppear { pageWidth = size.size.width }
                  .onValueChange(size.size.width) { _, width in pageWidth = width }
              }
            }
            .frame(minHeight: FCLayout.info - 20 - (cards.count > 1 ? 12 : 0))
          if cards.count > 1 {
            BulletinPages(count: cards.count, current: BulletinMotion.index(position, count: cards.count),
              progress: progress, advance: advance)
              .padding(.top, 6)
          }
        }
      }

      @ViewBuilder private func pages(_ cards: [Value], progress: CGFloat) -> some View {
        // Keep page identities stable across wraparound, even for a two-card loop.
        let radius = cards.count > 1 ? 1 : 0
        let strip = ZStack(alignment: .topLeading) {
          ForEach((position - radius)...(position + radius), id: \.self) { page in
            let item = cards[BulletinMotion.index(page, count: cards.count)]
            let key = previewKey(item)
            HomeBulletin(news: item, preview: previews[key] ?? (failedPreview == key ? tr("查看公告") : tr("加载中")))
              .frame(maxWidth: .infinity)
              .modifier(BulletinOffset(animatableData: CGFloat(page) - progress))
              .allowsHitTesting(page == position)
              .accessibilityHidden(page != position)
              .transition(.identity)
          }
        }
        .clipped()
        #if os(macOS)
          strip.simultaneousGesture(DragGesture(minimumDistance: 30).onEnded { drag in
            guard radius > 0, !closing else { return }
            let step = BulletinMotion.step(drag.translation)
            if step != 0 { advance(step) }
          })
        #else
          // A vertical drag on any part of the card should reach pull-to-refresh.
          if #available(iOS 18, *) {
            strip.gesture(FCHorizontalPan(enabled: radius > 0, accepts: BulletinMotion.isHorizontal) { delta in
              panX = delta.width
            } finished: { delta in
              withAnimation(reduce ? nil : HomeStyle.slide) {
                panX = 0
                if let delta, radius > 0 { position += BulletinMotion.step(delta) }
              }
            })
          } else {
            strip.simultaneousGesture(DragGesture(minimumDistance: 18, coordinateSpace: .global)
              .updating($legacyDrag) { value, offset, transaction in
                transaction.animation = nil
                guard radius > 0, BulletinMotion.isHorizontal(value.translation) else { return }
                offset = value.translation.width
              }
              .onEnded { value in
                if radius > 0 { advance(BulletinMotion.step(value.translation)) }
              })
          }
        #endif
      }
    #else
      private enum BulletinFocus { case detail, previous, next, list }
      @FocusState private var focus: BulletinFocus?
      private var rotationDelay: UInt64? { focus == nil ? 5_000_000_000 : nil }
      private let dragX: CGFloat = 0

      private func televisionBanner(_ news: Value, cards: [Value], key: String, active: Bool) -> some View {
        let count = cards.count
        let index = position % max(count, 1)
        return VStack(spacing: FCLayout.gap) {
          Button { model.openAnnouncement(news.id) } label: {
            VStack(alignment: .leading, spacing: 12) {
              HStack(spacing: 14) {
                Image(systemName: "megaphone.fill").accessibilityHidden(true)
                Text(news.localized("title")).font(.headline).lineLimit(2)
                if news["seen"].int == 0 {
                  Circle().fill(.red).frame(width: 12, height: 12).accessibilityLabel(tr("未读"))
                }
                Spacer(minLength: 0)
                Text(news["starts"].date).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                  .fixedSize()
                Image(systemName: "chevron.forward").accessibilityHidden(true)
              }
              Text(previews[key] ?? (failedPreview == key ? tr("查看公告") : tr("加载中")))
                .font(.callout).foregroundStyle(.secondary).lineLimit(2, reservesSpace: true)
            }
            .multilineTextAlignment(.leading).frame(maxWidth: .infinity, alignment: .leading)
            .id(key).transition(.opacity)
          }
          .buttonStyle(.bordered).buttonBorderShape(.roundedRectangle(radius: 22))
          .focused($focus, equals: .detail)
          .task(id: showHome && active ? key : "") {
            guard showHome && active else { return }
            await preview(news, key: key)
            if count > 1 && !Task.isCancelled {
              let next = cards[(index + 1) % count]
              await preview(next, key: previewKey(next), prefetch: true)
            }
          }
          HStack(spacing: FCLayout.gap) {
            if count > 1 {
              Button { position = (index + count - 1) % count } label: {
                Image(systemName: "chevron.left")
              }.focused($focus, equals: .previous).accessibilityLabel(tr("上一页"))
              HStack(spacing: 10) {
                if count <= 8 {
                  ForEach(cards.indices, id: \.self) { i in
                    Capsule().fill(i == index ? Color.accentColor : Color.secondary.opacity(0.4))
                      .frame(width: i == index ? 30 : 12, height: 12)
                  }
                } else {
                  Text("\(index + 1)/\(count)").monospacedDigit()
                }
              }
              .accessibilityElement(children: .ignore).accessibilityLabel("\(index + 1)/\(count)")
              Button { position = (index + 1) % count } label: {
                Image(systemName: "chevron.right")
              }.focused($focus, equals: .next).accessibilityLabel(tr("下一页"))
            }
            Spacer(minLength: 0)
            Button(tr("全部公告")) {
              model.inboxTab = .announcements
              model.sheet = .notices
            }.fcAction(.secondary, size: .small).focused($focus, equals: .list)
          }.buttonBorderShape(.capsule)
        }
      }
    #endif
    @State private var previews: [String: String] = [:]
    @State private var failedPreview = ""

    private func previewKey(_ item: Value) -> String {
      item.id + "/" + String(item["round"].int) + "/" + String(item["revision"].int) + (InterfaceLanguage.usesEnglish ? "/en" : "/zh")
    }

    private func preview(_ item: Value, key: String, prefetch: Bool = false) async {
      guard previews[key] == nil else { return }
      let generation = model.sessionGeneration
      if !prefetch { failedPreview = "" }
      do {
        // Only opening the detail screen sends the read receipt.
        let response = try await model.api.call("noticeArticle", ["id": item["id"]])
        guard !Task.isCancelled, generation == model.sessionGeneration else { return }
        guard let article = response.items.first, article.id == item.id,
              article["revision"] == item["revision"], article["round"] == item["round"] else {
          if !prefetch { failedPreview = key }
          return
        }
        let body = article.localized("body").split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
        if previews.count >= 5 {
          let keep = Set(model.homeAnnouncements.map(previewKey))
          previews = previews.filter { keep.contains($0.key) }
        }
        previews[key] = body.isEmpty ? tr("查看公告") : String(body.prefix(300))
      } catch {
        if !prefetch && !Task.isCancelled && generation == model.sessionGeneration { failedPreview = key }
      }
    }
    @Environment(\.accessibilityReduceMotion) private var reduce
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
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
        if !store { model.headlines.removeAll { $0.id == item.id && $0["round"].int == item["round"].int } }
        let current = store ? model.storeAnnouncement : model.announcement
        if current.id == item.id && current["round"].int == item["round"].int {
          if store { model.storeAnnouncement = .none } else { model.announcement = .none }
        }
        await model.syncNotices()
      } catch {
        if generation == model.sessionGeneration { model.handle(error) }
      }
    }

    private func standardBanner(_ news: Value, _ cards: [Value], _ key: String, _ active: Bool) -> some View {
        VStack(alignment: .leading, spacing: 6) {
          HStack(spacing: 8) {
            if store {
              Label(bulletinHeading(news), systemImage: "tag.fill")
                .font(.subheadline.weight(.medium)).foregroundStyle(Color.accentColor)
            } else {
              Button { model.openAnnouncement(news.id) } label: {
                #if os(macOS)
                  Label(news.localized("title"), systemImage: "megaphone").font(.headline).lineLimit(1)
                #else
                  Text(news.localized("title")).font(.headline).lineLimit(1)
                    .multilineTextAlignment(.leading).frame(minHeight: 44)
                #endif
              }
            }
            if !store && news["seen"].int == 0 {
              Text("NEW").font(.caption.bold()).foregroundStyle(Color.red).accessibilityLabel(tr("未读"))
            }
            Spacer(minLength: 0)
            if store {
              Button { Task { await dismiss(news) } } label: {
                Image(systemName: "xmark").frame(minWidth: 44, minHeight: 44)
              }.disabled(closing).accessibilityLabel(tr("收起公告"))
            } else {
              Button {
                model.inboxTab = .announcements
                model.sheet = .notices
              } label: {
                HStack(spacing: 5) {
                  #if os(macOS)
                    Text(news["starts"].date).foregroundStyle(.secondary)
                  #else
                    Text("\(position % max(1, cards.count) + 1)/\(max(1,cards.count))").monospacedDigit()
                  #endif
                  Image(systemName: "chevron.forward")
                }.font(.subheadline).frame(minWidth: 44, minHeight: 20).contentShape(Rectangle())
              }.accessibilityLabel(tr("全部公告"))
            }
          }
          Button { model.openAnnouncement(news.id) } label: {
            VStack(alignment: .leading, spacing: 5) {
              if store {
                Text(news.localized("title")).font(.headline).lineLimit(2)
              } else {
                Text(previews[key] ?? (failedPreview == key ? tr("查看公告") : tr("加载中")))
                  .font(.subheadline).foregroundStyle(.secondary).lineLimit(3)
                  .fixedSize(horizontal: false, vertical: true)
                  #if os(macOS)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                  #else
                    .frame(maxWidth: .infinity, minHeight: 60, alignment: .topLeading)
                  #endif
              }
            }.multilineTextAlignment(.leading).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
          }.id(key)
          .task(id: !store && showHome && active ? key : "") {
            if !store && showHome && active { await preview(news, key: key) }
          }
          if cards.count > 1 && showHome {
            HStack(spacing: 8) {
              ForEach(cards.indices, id: \.self) { index in
                Button { position = index } label: {
                  Circle().fill(index == position % cards.count ? Color.accentColor : Color.secondary.opacity(0.3))
                    .frame(width: 7,height: 7).frame(width: 24,height: 22).contentShape(Rectangle())
                }.accessibilityLabel("\(index+1)/\(cards.count)")
              }
            }.frame(maxWidth: .infinity)
          }
        }
    }

    var body: some View {
      #if os(iOS) || os(macOS)
        let cards = store ? [] : model.homeAnnouncements
        let news = store ? model.storeAnnouncement
          : cards.isEmpty ? Value.none : cards[BulletinMotion.index(position, count: cards.count)]
      #else
        let cards = store ? [] : model.homeAnnouncements
        let news = store ? model.storeAnnouncement : cards.isEmpty ? Value.none : cards[position % cards.count]
      #endif
      let urgent = news["level"].string == "urgent"
      let active = phase == .active && model.tab == (store ? 1 : 0) && model.sheet == nil
      let key = previewKey(news)
      if !news.id.isEmpty && (news["ends"].int == 0 || news["ends"].int > Int(Date().timeIntervalSince1970)) {
        Group {
          #if os(iOS) || os(macOS)
            if !store {
              carousel(cards)
                .task(id: showHome && active ? key : "") {
                  guard showHome && active else { return }
                  await preview(news, key: key)
                  // Warm adjacent pages without recording an impression or a read.
                  for step in [1, -1].prefix(min(2, cards.count - 1)) {
                    guard !Task.isCancelled else { return }
                    let item = cards[BulletinMotion.index(position + step, count: cards.count)]
                    await preview(item, key: previewKey(item), prefetch: true)
                  }
                }
            } else {
              standardBanner(news, cards, key, active)
            }
          #else
            if store {
              standardBanner(news, cards, key, active)
            } else {
              televisionBanner(news, cards: cards, key: key, active: active)
            }
          #endif
        }
        #if os(tvOS)
          .animation(reduce ? nil : .easeInOut(duration: 0.30), value: key)
        #endif
        #if !os(tvOS)
          .buttonStyle(.plain)
        #endif
          .onValueChange(model.announcementVersion) { _, _ in position = 0 }
          .task(id: "\(showHome)/\(key)/\(active)/\(prompt)/\(closing)/\(voiceOver)/\(reduce)/\(dragX != 0)/\(cards.count)/\(rotationDelay ?? 0)") {
            guard let delay = rotationDelay, delay > 0, dragX == 0, showHome, cards.count > 1,
              active, !prompt, !closing, !voiceOver, !reduce else { return }
            do { try await Task.sleep(nanoseconds: delay) } catch { return }
            guard !Task.isCancelled else { return }
            #if os(iOS) || os(macOS)
              advance(1)
            #else
              withAnimation(.easeOut(duration: 0.2)) { position = (position + 1) % cards.count }
            #endif
          }
        .task(id: active && (store || showHome || urgent) ? key : "") {
          guard active, !news["dismissed"].flag, store || showHome || urgent else { return }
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
        } message: { Text(news.localized("title")) }
      }
    }
  }

  struct AnnouncementView: View {
    private enum Receipt { case ready, sending, delivered, failed }
    @EnvironmentObject private var model: Member
    @Environment(\.scenePhase) private var phase
    let id: String
    @State private var rows: [Value]?
    @State private var failed = false
    @State private var receipt = Receipt.ready
    private var reading: Bool {
      !id.isEmpty && phase == .active && model.sheet == .article && model.selectedAnnouncement == id
    }
    var body: some View {
      ToolForm {
        if failed {
          Text(tr("暂时无法完成，请重试")).foregroundStyle(.secondary)
          Button(tr("重试")) { Task { await load() } }.fcAction(.secondary, size: .small)
        } else if let rows {
          if rows.isEmpty {
            Text(id.isEmpty ? tr("暂无公告") : tr("公告已下架或不可见"))
          }
          ForEach(rows, id: \.id) { item in
            Block {
              if id.isEmpty {
                Action(title: item.localized("title"), icon: item["read"].int == 0 ? "envelope.fill" : "envelope.open",
                  value: bulletinHeading(item) + " · " + item["starts"].date) { model.openAnnouncement(item.id) }
              } else {
                Text(item.localized("title")).font(.title2.bold())
                Text(bulletinHeading(item) + " · " + item["starts"].date).font(.footnote).foregroundStyle(.secondary)
                let key = InterfaceLanguage.usesEnglish && item.fields["runs_en"] != nil ? "runs_en" : "runs"
                if item.fields[key] != nil {
                  PlanDescription(runs: item[key].items, article: true)
                } else {
                  #if os(tvOS)
                    PlanDescription(runs: [.object(["text": .string(item.localized("body"))])], article: true)
                  #else
                    Text(item.localized("body")).fixedSize(horizontal: false, vertical: true)
                  #endif
                }
                if receipt == .failed {
                  Text(tr("已读状态同步失败")).foregroundStyle(.secondary)
                  Button(tr("重试")) { Task { await confirm(item) } }.fcAction(.secondary, size: .small)
                }
              }
            }
            .task(id: reading) {
              // Only the mounted detail page can acknowledge the displayed version.
              if reading && receipt == .ready {
                await Task.yield()
                await confirm(item)
              }
            }
          }
        } else {
          LoadingRows()
        }
        if !id.isEmpty {
          Button(tr("全部公告")) {
            model.inboxTab = .announcements
            model.sheet = .notices
          }.fcAction(.secondary, size: .medium)
        }
      }.task(id: id.isEmpty ? model.announcementVersion : id) { await load() }
    }
    private func confirm(_ item: Value) async {
      guard reading, !Task.isCancelled, item.id == id, receipt == .ready || receipt == .failed,
        item["opened"].int == 0 || item["read"].int == 0,
        item["ends"].int == 0 || item["ends"].int > Int(Date().timeIntervalSince1970) else { return }
      let generation = model.sessionGeneration
      receipt = .sending
      do {
        try await model.acknowledgeAnnouncement(item)
        guard generation == model.sessionGeneration else { return }
        receipt = .delivered
        let seen = Value.number(Int(Date().timeIntervalSince1970))
        func matches(_ card: Value) -> Bool {
          card.id == item.id && card["round"] == item["round"] && card["revision"] == item["revision"]
        }
        func markRead(_ card: Value) -> Value {
          guard matches(card) else { return card }
          var fields = card.fields
          fields["seen"] = seen
          return .object(fields)
        }
        model.headlines = model.headlines.map(markRead)
        model.announcement = markRead(model.announcement)
        if matches(model.storeAnnouncement) { model.storeAnnouncement = .none }
        await model.syncNotices()
      } catch {
        if generation == model.sessionGeneration {
          receipt = Task.isCancelled ? .ready : (item["read"].int == 0 ? .failed : .delivered)
        }
      }
    }

    private func load() async {
      let generation = model.sessionGeneration
      failed = false
      do {
        let response = try await model.api.call(id.isEmpty ? "noticeAnnouncements" : "noticeArticle",
          id.isEmpty ? [:] : ["id": .string(id)])
        guard generation == model.sessionGeneration, !Task.isCancelled else { return }
        let available = response.items.filter { item in
          (id.isEmpty || item.id == id) &&
            (item["ends"].int == 0 || item["ends"].int > Int(Date().timeIntervalSince1970))
        }
        rows = available
      } catch {
        if generation == model.sessionGeneration && !Task.isCancelled {
          failed = true
          if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
        }
      }
    }
  }
#endif
