import SwiftUI

struct RouteList: View {
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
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
      samples: samples, measuring: measuring, targets: targets,
      icon: model.remote["features"]["latency"].string == "icon", retest: retest)
    let visible = lines.filter { query.isEmpty || $0.name.localizedCaseInsensitiveContains(query) }
    let results = sections.filter { section in
      query.isEmpty || section.name.localizedCaseInsensitiveContains(query) ||
        section["primary"].items.contains { indexed[$0.string]?.name.localizedCaseInsensitiveContains(query) == true }
    }
    RouteColumns {
      VStack(alignment: .leading, spacing: 4) {
        Text(tr("选择方式") + " · " + model.chosen)
          .font(.subheadline).fixedSize(horizontal: false, vertical: true)
        if !model.connectedRouteName.isEmpty {
          Text(tr("实际连接") + " · " + model.connectedRouteName)
            .font(.subheadline).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        } else if model.connected || model.connecting || model.recovering {
          Text(model.connectionTitle).foregroundStyle(.secondary)
        }
      }.accessibilityElement(children: .combine)
      if !model.selectionProblem.isEmpty {
        Text(model.selectionMessage).foregroundStyle(.secondary)
      }
      if lines.isEmpty && model.selectionProblem.isEmpty {
        Text(tr("尚无可检测的线路")).foregroundStyle(.secondary)
      }
      #if !os(iOS)
        if !lines.isEmpty {
          HStack(spacing: FCLayout.gap) {
            TextField(tr("搜索"), text: $search)
              #if os(macOS)
                .textFieldStyle(.roundedBorder).controlSize(.large)
              #else
                .autocorrectionDisabled().textInputAutocapitalization(.never)
              #endif
              .onValueChange(search) { _, _ in searchExpanded.removeAll() }
            if !search.isEmpty {
              Button { search = "" } label: { Image(systemName: "xmark.circle.fill") }
                .accessibilityLabel(tr("清除搜索")).fcAction(.neutral, size: .small)
            }
          }
        }
      #endif
      if !lines.isEmpty {
        #if !os(iOS)
          RouteFilters {
            #if os(macOS)
              Spacer(minLength: 0)
            #endif
            Button {
              targets = []
              refresh += 1
            } label: {
              Label(measuring ? tr("检测中") : tr("重新检测"), systemImage: "arrow.clockwise")
            }
            .fcAction(.secondary, size: .medium)
            .disabled(measuring)
          }
          .font(.callout)
        #endif
      }
    } nodes: {
      if !lines.isEmpty {
        if query.isEmpty && !model.network["manual_only"].flag {
          RouteSection {
            let excluded = Set(sections.filter { $0["manual_only"].flag }
              .flatMap { $0["primary"].items.map(\.string) })
            let candidates = lines.map(\.id).filter { !excluded.contains($0) }
            let current = model.connected ? model.actualID : model.selected
            let sample = current.isEmpty ? measurements.best(candidates) : samples[current]
            let autoTargets = current.isEmpty ? candidates : [current]
            let chosen = model.selected.isEmpty && model.group.isEmpty
            HStack(spacing: RouteLayout.actionGap) {
              Button {
                Task { await model.choose("") }
              } label: {
                HStack(spacing: 8) {
                  FCChoiceMark(selected: chosen)
                  Image(systemName: "bolt.fill").foregroundStyle(.tint)
                    .frame(width: 24).accessibilityHidden(true)
                  Text(tr(FCBrand.auto)).font(.headline)
                  Spacer(minLength: 0)
                }
                .frame(minHeight: 44).contentShape(Rectangle())
                .accessibilityAddTraits(chosen ? .isSelected : [])
              }
              measurements.delayButton(sample, ids: autoTargets)
            }
            .routeButtons()
            .routeRowStyle()
          }
        }
      }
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
                withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.23)) {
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
      .refreshable {
        guard !measuring, !lines.isEmpty else { return }
        targets = []
        measuring = true
        refresh += 1
        while measuring && phase == .active {
          do { try await Task.sleep(nanoseconds: 150_000_000) } catch { return }
        }
      }
      .searchable(text: $search, placement: .navigationBarDrawer(displayMode: .automatic), prompt: Text(tr("搜索")))
      .onChange(of: search) { _ in searchExpanded.removeAll() }
      .fcIconToolbar(placement: .navigationBarTrailing) {
        if !lines.isEmpty {
          Button {
            targets = []
            refresh += 1
          } label: {
            if measuring { ProgressView() } else { FCToolbarSymbol("arrow.clockwise", side: 19) }
          }
          .buttonStyle(FCIconButton())
          .accessibilityLabel(measuring ? tr("检测中") : tr("重新检测"))
          .disabled(measuring)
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
    targets = scope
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
        if requested == version {
          model.homeSampleVersion = requested
          model.homeSamples = samples
        }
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
        ScrollView {
          VStack(alignment: .leading, spacing: 36) {
            Text(tr("选择线路")).font(.title2.bold()).fixedSize(horizontal: false, vertical: true)
            controls()
            Button(tr("返回")) { model.back(from: .screen(.lines)) }.fcAction(.neutral, size: .medium)
          }
          .frame(maxWidth: .infinity, alignment: .leading)
          .padding(.horizontal, 24).padding(.vertical, 20)
        }
        .frame(width: 496, alignment: .leading)
        .focusSection()
        ScrollView {
          VStack(alignment: .leading, spacing: 26) { nodes() }
            .padding(20)
        }
        .focusSection()
      }
      .padding(.vertical, 32)
      .frame(maxWidth: 1680)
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
    let fallback = tr("线路分组")
    let title = [section["icon"].string, section.name.isEmpty ? fallback : section.name]
      .filter { !$0.isEmpty }.joined(separator: "  ")
    let subtitle = [choices.isEmpty ? tr("仅手动选择") : "", section["description"].string]
      .filter { !$0.isEmpty }.joined(separator: " · ")
    RouteSection {
      HStack(spacing: RouteLayout.actionGap) {
        Button {
          if choices.isEmpty { toggle(!open) }
          else { Task { await model.choose("", group: section.id) } }
        } label: {
          HStack(spacing: 8) {
            FCChoiceMark(selected: chosen)
            Image(systemName: open ? "folder.fill" : "folder")
              .foregroundStyle(.tint).frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
              HStack(spacing: 6) {
                Text(title).font(.headline)
                Text(String(count)).font(.caption.bold()).foregroundStyle(.white).fixedSize()
                  .padding(.horizontal, 6).padding(.vertical, 2)
                  .background(Color.fast, in: Capsule())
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
          RouteDisclosure(open: open) { toggle(!open) }
        }
      }
      .routeButtons()
      .routeRowStyle(disclosure: !lines.isEmpty)
      .id("group-" + section.id)
      if open && !lines.isEmpty {
        Divider().padding(.leading, 14)
        RouteRows(lines: lines, measurements: measurements)
      }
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
      RouteRow(line: line, measurements: measurements).equatable()
    }
  }
}

private struct RouteRow: View, Equatable {
  // The probe run publishes a dictionary. Ignore unrelated rows' updates.
  nonisolated static func == (lhs: Self, rhs: Self) -> Bool {
    let a = lhs.measurements, b = rhs.measurements
    return lhs.line == rhs.line && a.icon == b.icon && a.measuring == b.measuring
      && a.samples[lhs.line.id] == b.samples[rhs.line.id] && a.targets == b.targets
  }

  @EnvironmentObject private var model: Member
  let line: Value
  let measurements: RouteMeasurements

  var body: some View {
    let selected = model.group.isEmpty && model.selected == line.id
    let active = !model.connectedRouteName.isEmpty && model.actualID == line.id
    HStack(spacing: max(6, RouteLayout.actionGap)) {
      Button {
        #if os(iOS)
          if !selected { Feedback.select() }
        #endif
        Task { await model.choose(line.id) }
      } label: {
        HStack(spacing: 8) {
          FCChoiceMark(selected: selected)
          let flag = NativeNodeCountry.flag(line.name)
          Text(verbatim: flag).font(.system(size: RouteLayout.flagSide))
            .frame(width: RouteLayout.flagSide + 4).accessibilityHidden(true)
          VStack(alignment: .leading, spacing: 3) {
            let name = line.name.replacingOccurrences(of: flag, with: "").trimmingCharacters(in: .whitespaces)
            Text(name.isEmpty ? line.name : name).fontWeight(selected ? .semibold : .regular)
              .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
            let transport = model.network["protocol"].string
            RouteStatus(transport: transport.isEmpty ? "FCP/1" : transport,
                        selected: selected, active: active)
          }
          Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(Rectangle())
      }
      .accessibilityAddTraits(selected ? .isSelected : [])
      .routeButtons()
      #if os(iOS)
        .previewMenu {
          Button { measurements.retest([line.id]) } label: {
            Label(tr("重新检测"), systemImage: "speedometer")
          }.disabled(measurements.measuring)
          Button { model.feedback.copy(line.name) } label: {
            Label(tr("复制"), systemImage: "doc.on.doc")
          }
        } preview: {
          VStack(alignment: .leading, spacing: 12) {
            Label(line.name, systemImage: "network").font(.headline)
            let transport = model.network["protocol"].string
            RouteStatus(transport: transport.isEmpty ? "FCP/1" : transport, selected: selected, active: active)
            RouteDelay(sample: measurements.samples[line.id], measuring: measurements.measuring,
              icon: measurements.icon)
          }.padding()
        }
      #endif
      #if os(macOS)
        .contextMenu {
          Button(tr("重新检测")) { measurements.retest([line.id]) }.disabled(measurements.measuring)
          Button(tr("复制")) { model.feedback.copy(line.name) }
        }
      #endif
      measurements.delayButton(measurements.samples[line.id], ids: [line.id])
    }
    .routeRowStyle()
    .id("line-" + line.id)
  }
}

// Header and row read the same probe run. Don't start extra probes while
// expanding a group.
private struct RouteMeasurements {
  let samples: Fields
  let measuring: Bool
  let targets: [String]
  let icon: Bool

  let retest: @MainActor ([String]) -> Void

  @MainActor func delayButton(_ sample: Value?, ids: [String]) -> some View {
    Button {
      retest(ids)
    } label: {
      RouteDelay(sample: sample, measuring: measuring && (targets.isEmpty || ids.contains(where: targets.contains)), icon: icon)
        .frame(minWidth: 44, minHeight: 44, alignment: .trailing)
        .contentShape(Rectangle())
    }
    .routeButtons()
    .accessibilityHint(tr("重新检测"))
    .disabled(measuring || ids.isEmpty)
  }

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

struct RouteDelay: View {
  @Environment(\.colorScheme) private var scheme
  @Environment(\.isFocused) private var focused
  private func latencyInk(_ ms: Int) -> Color {
    if scheme == .dark && !focused { return ms >= 500 ? .orange : .green }
    return ms >= 500 ? Color(red: 0.59, green: 0.28, blue: 0.01)
      : Color(red: 0.02, green: 0.42, blue: 0.23)
  }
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
            if icon { Image(systemName: "bolt.fill") } else { Text("\(ms) ms").changingNumber(ms) }
          }
          .foregroundStyle(latencyInk(ms))
          .accessibilityLabel(tr("延迟 {0} 毫秒", ms))
        } else {
          Text(sample["status"].string == "timeout" ? tr("超时") : tr("无法连接"))
            .foregroundStyle(.red)
        }
      } else {
        Group {
          if measuring {
            ProgressView().controlSize(.small)
          } else { Text(tr("检测失败")) }
        }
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
      Block(menu: true) { content() }
    #endif
  }
}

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

private struct RouteDisclosure: View {
  let open: Bool
  let toggle: () -> Void

  var body: some View {
    Button(action: toggle) {
      Image(systemName: "chevron.down").rotationEffect(.degrees(open ? 180 : 0))
        .font(.footnote.bold()).foregroundStyle(.secondary)
        .frame(width: RouteLayout.disclosureWidth, height: 44).contentShape(Rectangle())
    }
    .accessibilityLabel(open ? tr("收起分组") : tr("展开分组"))
  }
}

private enum RouteLayout {
  #if os(tvOS)
    static let disclosureWidth: CGFloat = 116
    static let actionGap: CGFloat = FCLayout.gap
    static let flagSide: CGFloat = 36
  #else
    static let disclosureWidth: CGFloat = 44
    static let actionGap: CGFloat = 0
    static let flagSide: CGFloat = 20
  #endif
  static let edge: CGFloat = 2
}

private extension View {
  @ViewBuilder func routeButtons() -> some View {
    #if os(tvOS)
      self.buttonStyle(.bordered).buttonBorderShape(.roundedRectangle(radius: 18))
    #else
      self.buttonStyle(.plain)
    #endif
  }

  @ViewBuilder func routeRowStyle(disclosure: Bool = false) -> some View {
    #if os(tvOS)
      // tvOS adds its own insets outside a bordered button's label. Measure
      // the same control so the latency column stays aligned at all text sizes.
      HStack(spacing: RouteLayout.actionGap) {
        self
        if !disclosure {
          RouteDisclosure(open: false) {}.routeButtons()
            .disabled(true).hidden().accessibilityHidden(true).allowsHitTesting(false)
        }
      }
      .padding(.trailing, RouteLayout.edge).frame(minHeight: FCLayout.node)
    #else
      let inset = RouteLayout.edge + (disclosure ? 0 : RouteLayout.disclosureWidth)
      #if os(iOS)
        padding(.leading, 14).padding(.trailing, inset).padding(.vertical, 6)
      #else
        padding(.trailing, inset).frame(minHeight: FCLayout.node)
      #endif
    #endif
  }
}
enum NativeNodeCountry {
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
