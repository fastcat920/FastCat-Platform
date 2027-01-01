import SwiftUI

struct TrafficHistory: View {
  @EnvironmentObject private var model: Member
  @Environment(\.dynamicTypeSize) private var typeSize
  @Environment(\.colorScheme) private var scheme
  @State private var days = [Value]()
  @State private var loading = false
  @State private var failed = false
  @State private var limit = 10

  var body: some View {
    ServicePage {
      if failed {
        Button(tr("重试")) { Task { await load() } }.fcAction(.secondary)
      } else if days.isEmpty {
        if loading {
          ProgressView().frame(maxWidth: .infinity)
        } else {
          ServiceEmpty(icon: "bar_chart_outlined", title: serviceText("暂无流量记录"))
        }
      }
      LazyVStack(spacing: ServiceStyle.size(12)) {
        ForEach(days.prefix(limit), id: \.serviceDay) { day in
          VStack(alignment: .leading, spacing: ServiceStyle.size(12)) {
            HStack(spacing: 6) {
              ServiceIcon("calendar_today_outlined", size: 16)
              Text(verbatim: day.serviceDay).serviceFont(14, .medium)
            }.foregroundStyle(ServiceStyle.accent(scheme))
            if typeSize.isAccessibilitySize {
              VStack(spacing: 12) { stats(day) }
            } else {
              HStack(spacing: 12) { stats(day) }
            }
          }.serviceCard(14).serviceFocus()
            .onAppear {
              if limit < days.count && days[limit - 1].serviceDay == day.serviceDay { limit += 10 }
            }
        }
      }
      if !days.isEmpty && limit >= days.count {
        Text(tr("仅显示近一个月的流量明细")).serviceFont(12).foregroundStyle(.secondary).frame(
          maxWidth: .infinity)
      }
    }
    .task { await load() }
    .serviceRefresh { await load() }
  }
  @ViewBuilder private func stats(_ day: Value) -> some View {
    let up = day["up"].int
    let down = day["down"].int
    stat("upload_outlined", tr("上传"), up, .blue)
    stat("download_outlined", tr("下载"), down, ServiceStyle.success(scheme))
    stat("data_usage_outlined", tr("总计"), up > Int.max - down ? Int.max : up + down, .purple)
  }
  private func stat(_ icon: String, _ title: String, _ amount: Int, _ color: Color) -> some View {
    VStack(spacing: 4) {
      HStack(spacing: 4) {
        ServiceIcon(icon, size: 14)
        Text(title).serviceFont(12)
      }.foregroundStyle(color)
      Text(verbatim: Value.number(amount).trafficAmount).serviceFont(14, .medium)
    }.frame(maxWidth: .infinity).accessibilityElement(children: .combine)
  }
  private func load() async {
    guard !loading else { return }
    loading = true
    defer { loading = false }
    let generation = model.sessionGeneration
    do {
      let data = try await model.api.call("traffic")
      guard !Task.isCancelled, generation == model.sessionGeneration else { return }
      days = data["days"].items.sorted { $0.serviceDay > $1.serviceDay }
      limit = 10
      failed = false
    } catch {
      guard !Task.isCancelled, generation == model.sessionGeneration else { return }
      failed = true
      if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
    }
  }
}

extension Value {
  fileprivate var serviceDay: String { self["day"].string }
}

extension View {
  @ViewBuilder func serviceRefresh(_ refresh: @escaping @MainActor @Sendable () async -> Void)
    -> some View
  {
    #if os(iOS)
      self.refreshable { await refresh() }
    #else
      self.toolbar {
        ToolbarItem(placement: .primaryAction) {
          Button {
            Task { await refresh() }
          } label: {
            #if os(tvOS)
              Text(tr("刷新"))
            #else
              Label(tr("刷新"), systemImage: "arrow.clockwise")
            #endif
          }
        }
      }
    #endif
  }
}

struct GuideDirectory: View {
  @EnvironmentObject private var model: Member
  let guides: [Value]
  let loading: Bool
  let failed: Bool
  let reload: @MainActor @Sendable () async -> Void
  private var categories: [(name: String, articles: [Value])] {
    var order = [String]()
    var groups = [String: [Value]]()
    for item in guides {
      let name = item["category"].string.isEmpty ? tr("未分类") : item["category"].string
      if groups[name] == nil { order.append(name) }
      groups[name, default: []].append(item)
    }
    return order.map { ($0, groups[$0] ?? []) }
  }
  var body: some View {
    ServicePage {
      if failed {
        Button(tr("重试")) { Task { await reload() } }.fcAction(.secondary)
      } else if guides.isEmpty {
        if loading {
          ProgressView().frame(maxWidth: .infinity)
        } else {
          ServiceEmpty(icon: "menu_book_outlined", title: serviceText("暂无文档"))
        }
      }
      ForEach(categories, id: \.name) { group in
        ServiceGroup(title: group.name) {
          LazyVStack(spacing: ServiceStyle.size(4)) {
            ForEach(group.articles, id: \.id) { item in
              #if os(macOS)
                Button {
                  model.visit(.guide(GuideDestination(item: item)))
                } label: {
                  row(item)
                }.serviceLink()
              #else
                NavigationLink {
                  #if os(tvOS)
                    televisionArticle(item).navigationTitle(tr("使用文档"))
                  #else
                    GuideReader(item: item).navigationTitle(tr("使用文档"))
                      .navigationBarTitleDisplayMode(.inline)
                  #endif
                } label: {
                  row(item)
                }.serviceLink()
              #endif
            }
          }.padding(.horizontal, ServiceStyle.size(10)).serviceCard(6)
        }
      }
    }.serviceRefresh(reload)
  }
  private func row(_ item: Value) -> some View {
    ServiceItem(
      icon: "article_outlined", title: item["title"].string,
      subtitle: item["updated"].int > 0 ? tr("更新：{0}", item["updated"].serviceDate) : "")
  }
  #if os(tvOS)
    private func televisionArticle(_ item: Value) -> some View {
      var seen = Set<String>()
      let links = item["runs"].items.map { $0["link"].string }.filter {
        !$0.isEmpty && $0.utf8.count < 2000 && seen.insert($0).inserted
      }
      return ServicePage {
        Text(verbatim: item["title"].string).serviceFont(22, .semibold).serviceFocus()
        if item["updated"].int > 0 {
          Text(tr("更新时间：{0}", item["updated"].serviceDate)).serviceFont(13).foregroundStyle(
            .secondary)
        }
        PlanDescription(runs: item["runs"].items, article: true)
        ForEach(links, id: \.self) { link in
          if let url = URL(string: link), let image = paymentImage(url) {
            HStack(spacing: 28) {
              Image(decorative: image, scale: 1).resizable().interpolation(.none).frame(
                width: 220, height: 220
              ).padding(16).background(.white)
              Text(verbatim: link).font(.callout)
            }.tvReadingFocus()
          }
        }
      }
    }
  #endif
}
