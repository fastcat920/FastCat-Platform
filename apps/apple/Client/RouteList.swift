import SwiftUI

struct RouteList: View {
  @EnvironmentObject private var model: Member
  @Environment(\.scenePhase) private var phase
  @State private var samples: Fields = [:]
  @State private var measuring = true
  @State private var refresh = 0
  @State private var lastRefresh = 0
  @State private var expanded: [String: Bool] = [:]

  @State private var search = ""
  @State private var searchExpanded: [String: Bool] = [:]
  private var query: String { search.trimmingCharacters(in: .whitespacesAndNewlines) }

  private var version: String { model.network["version"].string }
  private var lines: [Value] { model.network["lines"].items }
  private var sections: [Value] { model.network["sections"].items }

  private var initialGroup: String {
    #if os(iOS)
    guard model.group.isEmpty, !model.selected.isEmpty else { return "" }
    return sections.first { section in
      section["primary"].items.contains { $0.string == model.selected }
    }?.id ?? ""
    #else
    let line = model.selected.isEmpty ? (model.connected ? model.actualID : "") : model.selected
    return sections.first {
      model.group.isEmpty
        ? $0["primary"].items.contains { $0.string == line } : $0.id == model.group
    }?.id ?? sections.first?.id ?? ""
    #endif
  }

  @State private var targets: [String] = []

  private func retest(_ ids: [String]) {
    guard !ids.isEmpty, !measuring else { return }
    targets = ids
    measuring = true
    refresh += 1
  }

  var body: some View {
    let indexed = Dictionary(lines.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
    let measurements = RouteMeasurements(
      samples: samples, measuring: measuring,
      icon: model.remote["features"]["latency"].string == "icon", retest: retest)
    let visible = lines.filter { query.isEmpty || $0.name.localizedCaseInsensitiveContains(query) }
    let results = sections.filter { section in
      query.isEmpty || section.name.localizedCaseInsensitiveContains(query) ||
        section["primary"].items.contains { indexed[$0.string]?.name.localizedCaseInsensitiveContains(query) == true }
    }
    RouteColumns {
      if model.connected {
        Text(
          model.connectionTitle == tr(FCBrand.connected) && !model.actualName.isEmpty
            ? tr("已连接 · ") + model.actualName : model.connectionTitle
        ).foregroundStyle(.secondary)
      }
      if !model.selectionProblem.isEmpty {
        Text(model.selectionMessage).foregroundStyle(.secondary)
      }
      #if os(iOS)
        if lines.isEmpty && model.selectionProblem.isEmpty {
          Text(tr("尚无可检测的线路")).foregroundStyle(.secondary)
        }
      #endif
      if !lines.isEmpty {
        if query.isEmpty && !model.network["manual_only"].flag {
          RouteSection {
            #if os(iOS)
              let excluded = Set(sections.filter { $0["manual_only"].flag }
                .flatMap { $0["primary"].items.map(\.string) })
              let candidates = lines.map(\.id).filter { !excluded.contains($0) }
              let current = model.connected ? model.actualID : model.selected
              let sample = current.isEmpty ? measurements.best(candidates) : samples[current]
              let autoTargets = current.isEmpty ? candidates : [current]
              let chosen = model.selected.isEmpty && model.group.isEmpty
              HStack(spacing: 0) {
                Button {
                  Task { await model.choose("") }
                } label: {
                  HStack(spacing: 8) {
                    RouteMark(selected: chosen)
                    Image(systemName: "bolt.fill").foregroundStyle(Color.fast)
                      .frame(width: 24).accessibilityHidden(true)
                    Text(tr(FCBrand.auto)).font(.headline)
                    Spacer(minLength: 0)
                  }
                  .frame(minHeight: 44).contentShape(Rectangle())
                  .accessibilityAddTraits(chosen ? .isSelected : [])
                }
                measurements.delayButton(sample, ids: autoTargets)
              }
              .buttonStyle(.plain)
              .routeRowStyle()
            #else
              RouteAuto(title: tr(FCBrand.auto), id: "")
            #endif
          }
        }
        #if !os(iOS)
          RouteFilters {
            #if os(macOS)
              Spacer(minLength: 0)
            #endif
            Button {
              refresh += 1
            } label: {
              Label(measuring ? tr("检测中") : tr("重新检测"), systemImage: "arrow.clockwise")
                .frame(minHeight: 44)
            }
            .disabled(measuring)
          }
          .font(.callout)
        #endif
      }
    } nodes: {
      if !query.isEmpty && visible.isEmpty && results.isEmpty {
        Text(tr("没有匹配的内容")).foregroundStyle(.secondary).padding()
      } else if !lines.isEmpty {
        if sections.isEmpty {
          RouteSection {
            RouteRows(lines: visible, measurements: measurements)
          }
        } else {
          ForEach(results, id: \.id) { section in
            let all = section["primary"].items.compactMap { indexed[$0.string] }
            let nodes = query.isEmpty || section.name.localizedCaseInsensitiveContains(query)
              ? all : all.filter { $0.name.localizedCaseInsensitiveContains(query) }
            if section.id.isEmpty {
              RouteSection {
                if sections.count > 1 {
                  Text(tr("其他节点")).font(.headline)
                    #if os(iOS)
                      .padding(14)
                    #endif
                  #if os(iOS)
                    Divider().padding(.leading, 14)
                  #endif
                }
                RouteRows(lines: nodes, measurements: measurements)
              }
            } else {
              RouteGroup(
                section: section, lines: nodes, measurements: measurements,
                open: query.isEmpty ? (expanded[section.id] ?? (initialGroup == section.id))
                  : (searchExpanded[section.id] ?? true)
              ) { open in
                withAnimation(.easeInOut(duration: 0.18)) {
                  if query.isEmpty { expanded[section.id] = open }
                  else { searchExpanded[section.id] = open }
                }
              }
            }
          }
        }
      }
    }
    #if os(iOS)
      .searchable(text: $search, placement: .navigationBarDrawer(displayMode: .always), prompt: Text(tr("搜索")))
      .onChange(of: search) { _ in searchExpanded.removeAll() }
      .toolbar {
        ToolbarItem(placement: .navigationBarLeading) {
          if !lines.isEmpty {
            Button {
              targets = []
              refresh += 1
            } label: {
              if measuring { ProgressView() } else { Image(systemName: "arrow.clockwise") }
            }
            .accessibilityLabel(measuring ? tr("检测中") : tr("重新检测"))
            .disabled(measuring)
          }
        }
      }
    #endif
    .task(id: "\(version)/\(refresh)/\(phase == .active)") { await measure() }
  }

  private func measure() async {
    guard phase == .active, !lines.isEmpty, model.signedIn else { return }
    let requested = version
    let generation = model.sessionGeneration
    let force = lastRefresh != refresh
    lastRefresh = refresh
    measuring = true
    let scope = force ? targets : []
    var request: Fields = ["version": .string(requested), "force": .bool(force)]
    if scope.isEmpty {
      samples = [:]
    } else {
      request["targets"] = .array(scope.map(Value.string))
      for id in scope { samples.removeValue(forKey: id) }
    }
    let retained = samples
    var run = Value.none
    do {
      var report = try await model.api.call(
        "latencyStart", request)
      run = report["run"]
      while !Task.isCancelled && model.signedIn && generation == model.sessionGeneration
        && requested == version
      {
        if !report["network"]["version"].string.isEmpty {
          model.applyLines(report["network"])
          return
        }
        samples = retained.merging(report["lines"].fields) { _, fresh in fresh }
        measuring = report["running"].flag
        if !measuring { return }
        try await Task.sleep(nanoseconds: 250_000_000)
        try Task.checkCancellation()
        report = try await model.api.call("latencyState", ["run": run])
      }
    } catch {
      if !Task.isCancelled && generation == model.sessionGeneration && requested == version {
        measuring = false
        if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
      }
    }
    if run.int > 0 { _ = try? await model.api.call("latencyCancel", ["run": run]) }
  }
}

private struct RouteFilters<Content: View>: View {
  @ViewBuilder let content: () -> Content

  var body: some View {
    #if os(tvOS)
      VStack(alignment: .leading, spacing: 34, content: content)
    #else
      HStack(spacing: 12, content: content)
    #endif
  }
}

private struct RouteColumns<Controls: View, Nodes: View>: View {
  @State private var positioned = false
  @ViewBuilder let controls: () -> Controls
  @ViewBuilder let nodes: () -> Nodes
  @EnvironmentObject private var model: Member

  var body: some View {
    #if os(tvOS)
      HStack(alignment: .top, spacing: 68) {
        VStack(alignment: .leading, spacing: 36) {
          Text(tr("选择线路")).font(.title)
          controls()
          Button(tr("返回")) { model.sheet = nil }
        }
        .frame(width: 500, alignment: .leading)
        .focusSection()
        ScrollView {
          VStack(alignment: .leading, spacing: 26) { nodes() }
            .padding(20)
        }
        .focusSection()
      }
      .padding(.vertical, 32)
      .frame(maxWidth: 1620)
    #elseif os(iOS)
      ScrollViewReader { proxy in
        ScrollView {
          VStack(alignment: .leading, spacing: 8) {
            controls()
            nodes()
          }
          .padding(.horizontal, 16).padding(.vertical, 12)
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .task(id: model.network["lines"].items.isEmpty) {
          guard !positioned, !model.network["lines"].items.isEmpty else { return }
          await Task.yield()
          guard !Task.isCancelled else { return }
          positioned = true
          if !model.group.isEmpty {
            proxy.scrollTo("group-" + model.group, anchor: .center)
          } else if !model.selected.isEmpty {
            proxy.scrollTo("line-" + model.selected, anchor: .center)
          }
        }
      }
    #else
      VStack(alignment: .leading, spacing: 16) {
        controls()
        nodes()
      }
    #endif
  }
}

private struct RouteAuto: View {
  @EnvironmentObject private var model: Member
  let title: String
  let id: String

  var body: some View {
    let chosen = model.selected.isEmpty && model.group == id
    Button {
      Task { await model.choose("", group: id) }
    } label: {
      HStack(spacing: 12) {
        Image(systemName: id.isEmpty ? "bolt.fill" : "network")
          .foregroundStyle(Color.fast).accessibilityHidden(true)
        Text(title).font(.headline)
        Spacer(minLength: 0)
        if chosen {
          Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.fast)
            .accessibilityHidden(true)
        }
      }
      .frame(maxWidth: .infinity, minHeight: 44)
      .contentShape(Rectangle())
    }
    .accessibilityAddTraits(chosen ? .isSelected : [])
    #if !os(tvOS)
      .buttonStyle(.plain)
    #endif
  }
}

private struct RouteGroup: View {
  @EnvironmentObject private var model: Member
  let section: Value
  let lines: [Value]
  let measurements: RouteMeasurements
  let open: Bool
  let toggle: (Bool) -> Void

  var body: some View {
    let choices = section["lines"].items.map(\.string)
    let count = Set(choices).union(section["primary"].items.map(\.string)).count
    let chosen = !choices.isEmpty && model.group == section.id
    #if os(iOS)
      let fallback = section.id
    #else
      let fallback = tr("分组优选")
    #endif
    let title = [section["icon"].string, section.name.isEmpty ? fallback : section.name]
      .filter { !$0.isEmpty }.joined(separator: "  ")
    let subtitle = [choices.isEmpty ? tr("仅手动选择") : "", section["description"].string]
      .filter { !$0.isEmpty }.joined(separator: " · ")
    RouteSection {
      #if os(iOS)
        HStack(spacing: 0) {
          Button {
            if choices.isEmpty { toggle(!open) }
            else { Task { await model.choose("", group: section.id) } }
          } label: {
            HStack(spacing: 8) {
              RouteMark(selected: chosen)
              Image(systemName: open ? "folder.fill" : "folder")
                .foregroundStyle(Color.fast).frame(width: 24).accessibilityHidden(true)
              VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                  Text(title).font(.headline)
                  Text(String(count)).font(.caption.bold()).foregroundStyle(.secondary)
                    .padding(.horizontal, 6).padding(.vertical, 2)
                    .background(Color.secondary.opacity(0.10), in: Capsule())
                }
                if !subtitle.isEmpty { Text(subtitle).font(.footnote).foregroundStyle(.secondary) }
              }
              .multilineTextAlignment(.leading)
              Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
          }
          .accessibilityAddTraits(chosen ? .isSelected : [])
          if !choices.isEmpty {
            let active = chosen && model.connected && choices.contains(model.actualID)
            let sample = active ? measurements.samples[model.actualID] : measurements.best(choices)
            measurements.delayButton(sample, ids: choices)
          }
          if !lines.isEmpty {
            Button { toggle(!open) } label: {
              Image(systemName: open ? "chevron.up" : "chevron.down")
                .font(.footnote.bold()).foregroundStyle(.secondary)
                .frame(width: RouteLayout.disclosureWidth, height: 44).contentShape(Rectangle())
            }
            .accessibilityLabel(open ? tr("收起分组") : tr("展开分组"))
          }
        }
        .buttonStyle(.plain)
        .routeRowStyle(disclosure: !lines.isEmpty)
        .id("group-" + section.id)
        if open && !lines.isEmpty {
          Divider().padding(.leading, 14)
          RouteRows(lines: lines, measurements: measurements)
        }
      #else
      Button {
        toggle(!open)
      } label: {
        HStack(spacing: 8) {
          VStack(alignment: .leading, spacing: 4) {
            Text(title + "  ·  \(count)").font(.headline)
            if !subtitle.isEmpty {
              Text(subtitle).font(.footnote).foregroundStyle(.secondary)
            }
          }
          .multilineTextAlignment(.leading)
          if chosen {
            Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.fast)
              .accessibilityLabel(tr("已选分组"))
          }
          Spacer(minLength: 0)
          if !choices.isEmpty {
            RouteDelay(
              sample: measurements.best(choices), measuring: measurements.measuring,
              icon: measurements.icon)
          }
          Image(systemName: open ? "chevron.up" : "chevron.down")
            .font(.footnote).foregroundStyle(.secondary).accessibilityHidden(true)
        }
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(Rectangle())
      }
      .accessibilityHint(open ? tr("收起分组") : tr("展开分组"))
      #if !os(tvOS)
        .buttonStyle(.plain)
      #endif
      if open {
        if !choices.isEmpty {
          #if !os(iOS)
            Divider()
          #endif
          RouteAuto(title: tr(FCBrand.group), id: section.id)
        }
        if !lines.isEmpty {
          #if !os(iOS)
            Divider()
          #endif
          RouteRows(lines: lines, measurements: measurements)
        }
      }
      #endif
    }
  }
}

private struct RouteRows: View {
  let lines: [Value]
  let measurements: RouteMeasurements

  var body: some View {
    ForEach(lines, id: \.id) { line in
      if line.id != lines.first?.id {
        Divider()
          #if os(iOS)
            .padding(.leading, 44)
          #endif
      }
      RouteRow(line: line, measurements: measurements)
    }
  }
}

private struct RouteRow: View {
  @EnvironmentObject private var model: Member
  let line: Value
  let measurements: RouteMeasurements

  var body: some View {
    let selected = model.group.isEmpty && model.selected == line.id
    let active = model.connected && model.actualID == line.id
    #if !os(iOS)
      let subtitle = [line["rate"].string, active ? tr("当前连接") : ""]
        .filter { !$0.isEmpty }.joined(separator: " · ")
    #endif
    HStack(spacing: 6) {
      Button {
        Task { await model.choose(line.id) }
      } label: {
        HStack(spacing: 8) {
          #if os(iOS)
            RouteMark(selected: selected)
            let flag = NativeNodeCountry.flag(line.name)
            Text(verbatim: flag).font(.system(size: 20)).frame(width: 24).accessibilityHidden(true)
          #else
          Image(systemName: selected ? "checkmark.circle.fill" : "globe")
            .foregroundStyle(selected ? Color.fast : .secondary)
            .accessibilityHidden(true)
          #endif
          VStack(alignment: .leading, spacing: 3) {
            #if os(iOS)
              let name = line.name.replacingOccurrences(of: flag, with: "").trimmingCharacters(in: .whitespaces)
              Text(name.isEmpty ? line.name : name).fontWeight(selected ? .semibold : .regular)
                .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
              let transport = model.network["protocol"].string
              RouteStatus(transport: transport.isEmpty ? "FCP/1" : transport,
                          selected: selected, active: active)
            #else
              Text(line.name).multilineTextAlignment(.leading)
              if !subtitle.isEmpty {
                Text(subtitle).font(.footnote).foregroundStyle(active ? Color.fast : .secondary)
              }
            #endif
          }
          Spacer(minLength: 0)
          #if !os(iOS)
            RouteDelay(
              sample: measurements.samples[line.id], measuring: measurements.measuring,
              icon: measurements.icon)
          #endif
        }
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(Rectangle())
      }
      .accessibilityAddTraits(selected ? .isSelected : [])
      #if !os(tvOS)
        .buttonStyle(.plain)
      #endif
      #if os(iOS)
        measurements.delayButton(measurements.samples[line.id], ids: [line.id])
      #endif
    }
    #if os(iOS)
      .routeRowStyle()
      .id("line-" + line.id)
    #endif
  }
}

// Header and row read the same probe run. Don't start extra probes while
// expanding a group.
private struct RouteMeasurements {
  let samples: Fields
  let measuring: Bool
  let icon: Bool

  let retest: @MainActor ([String]) -> Void

  #if os(iOS)
    @MainActor func delayButton(_ sample: Value?, ids: [String]) -> some View {
      Button {
        retest(ids)
      } label: {
        RouteDelay(sample: sample, measuring: measuring, icon: icon)
          .frame(minWidth: 44, minHeight: 44, alignment: .trailing)
          .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityHint(tr("重新检测"))
      .disabled(measuring || ids.isEmpty)
    }
  #endif

  func best(_ ids: [String]) -> Value? {
    let values = ids.compactMap { samples[$0] }
    if let fastest = values.filter({ $0["status"].string == "ok" && $0["ms"].int > 0 })
      .min(by: { $0["ms"].int < $1["ms"].int })
    {
      return fastest
    }
    if values.count != ids.count { return nil }
    return values.first(where: { $0["status"].string == "timeout" }) ?? values.first
  }
}

private struct RouteDelay: View {
  #if os(iOS)
    @Environment(\.colorScheme) private var scheme
    private func latencyInk(_ ms: Int) -> Color {
      if scheme == .dark { return ms >= 500 ? .orange : .green }
      return ms >= 500 ? Color(red: 0.59, green: 0.28, blue: 0.01)
        : Color(red: 0.02, green: 0.42, blue: 0.23)
    }
  #endif
  let sample: Value?
  let measuring: Bool
  let icon: Bool

  var body: some View {
    ZStack(alignment: .trailing) {
      Text(verbatim: "5000 ms").hidden().accessibilityHidden(true)
      Text(tr("无法连接")).hidden().accessibilityHidden(true)
      if let sample {
        let ms = sample["ms"].int
        if sample["status"].string == "ok" && ms > 0 {
          Group {
            if icon { Image(systemName: "bolt.fill") } else { Text("\(ms) ms") }
          }
          #if os(iOS)
            .foregroundStyle(latencyInk(ms))
          #endif
          .accessibilityLabel(tr("延迟 {0} 毫秒", ms))
        } else {
          Text(sample["status"].string == "timeout" ? tr("超时") : tr("无法连接"))
            .foregroundStyle(.red)
        }
      } else {
        Text(measuring ? "…" : tr("检测失败"))
          .accessibilityLabel(measuring ? tr("检测中") : tr("检测失败"))
          .foregroundStyle(.secondary)
      }
    }
    #if os(iOS)
      .font(.footnote.weight(.semibold)).monospacedDigit()
    #else
      .font(.callout.weight(.medium)).monospacedDigit()
    #endif
    .layoutPriority(1)
  }
}

private struct RouteSection<Content: View>: View {
  @ViewBuilder let content: () -> Content
  var body: some View {
    #if os(iOS)
      VStack(alignment: .leading, spacing: 0, content: content)
        .background(Color(uiColor: .secondarySystemGroupedBackground))
        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
    #else
      Block { content() }
    #endif
  }
}

#if os(iOS)
private struct RouteStatus: View {
  let transport: String
  let selected: Bool
  let active: Bool

  var body: some View {
    HStack(spacing: 5) {
      Text(verbatim: transport).fixedSize()
      if active {
        Circle().fill(.green).frame(width: 6, height: 6).accessibilityHidden(true)
        Text(tr("已连接"))
      } else if selected {
        Text(verbatim: "·").accessibilityHidden(true)
        Text(tr("已选择"))
      }
    }
    .foregroundStyle(.secondary)
    .font(.caption)
    .multilineTextAlignment(.leading)
    .fixedSize(horizontal: false, vertical: true)
  }
}

private struct RouteMark: View {
  let selected: Bool
  var body: some View {
    Image(systemName: "checkmark")
      .font(.system(size: 16, weight: .semibold))
      .foregroundStyle(Color.accentColor)
      .opacity(selected ? 1 : 0)
      .frame(width: 22).accessibilityHidden(true)
  }
}

private enum RouteLayout {
  static let disclosureWidth: CGFloat = 44
  static let edge: CGFloat = 2
}

private extension View {
  func routeRowStyle(disclosure: Bool = false) -> some View {
    // Reserve the disclosure column even on rows without a chevron.
    let inset = RouteLayout.edge + (disclosure ? 0 : RouteLayout.disclosureWidth)
    return padding(.leading, 14).padding(.trailing, inset).padding(.vertical, 6)
  }
}
private enum NativeNodeCountry {
  struct Rule: Decodable { let flag: String; let phrases: [String]; let codes: [String] }
  private static let rules: [Rule] = {
    guard let url = Bundle.main.url(forResource: "RouteCountries", withExtension: "json"), let data = try? Data(contentsOf: url) else { return [] }
    return (try? JSONDecoder().decode([Rule].self, from: data)) ?? []
  }()
  static func flag(_ name: String, rules: [Rule]? = nil) -> String {
    let scalars = Array(name.unicodeScalars)
    if scalars.count > 1 {
      for index in 0..<(scalars.count - 1) where (0x1f1e6...0x1f1ff).contains(scalars[index].value) && (0x1f1e6...0x1f1ff).contains(scalars[index + 1].value) {
        return String(scalars[index]) + String(scalars[index + 1])
      }
    }
    let normalized = name.uppercased().replacingOccurrences(of: "臺灣", with: "台灣")
    let tokens = Set(normalized.components(separatedBy: CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789").inverted).filter { !$0.isEmpty })
    // Match numbered locations (TW01, TWN2) without matching words like NETWORK.
    if tokens.contains(where: { token in
      let code = token.prefix(while: { $0.isLetter })
      return (code == "TW" || code == "TWN") && token.dropFirst(code.count).allSatisfy { $0.isNumber }
    }) { return "🇹🇼" }
    return (rules ?? self.rules).first { $0.phrases.contains(where: normalized.contains) || !$0.codes.filter(tokens.contains).isEmpty }?.flag ?? "🌐"
  }
}
#endif
