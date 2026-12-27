import SwiftUI

struct RouteList: View {
  @EnvironmentObject private var model: Member
  @Environment(\.scenePhase) private var phase
  @State private var samples: Fields = [:]
  @State private var measuring = true
  @State private var refresh = 0
  @State private var lastRefresh = 0
  @State private var expanded: [String: Bool] = [:]

  private var version: String { model.network["version"].string }
  private var lines: [Value] { model.network["lines"].items }
  private var sections: [Value] { model.network["sections"].items }

  private var initialGroup: String {
    let line = model.selected.isEmpty ? (model.connected ? model.actualID : "") : model.selected
    return sections.first {
      model.group.isEmpty ? $0["primary"].items.contains { $0.string == line } : $0.id == model.group
    }?.id ?? sections.first?.id ?? ""
  }

  var body: some View {
    let indexed = Dictionary(lines.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
    let measurements = RouteMeasurements(samples: samples, measuring: measuring,
      icon: model.remote["features"]["latency"].string == "icon")
    RouteColumns {
      if model.connected { Text(model.connectionTitle == tr(FCBrand.connected) && !model.actualName.isEmpty ? tr("已连接 · ") + model.actualName : model.connectionTitle).foregroundStyle(.secondary) }
      if !model.selectionProblem.isEmpty {
        Text(model.selectionMessage).foregroundStyle(.secondary)
      }
      if !lines.isEmpty {
        if !model.network["manual_only"].flag {
          Block {
            RouteAuto(title: tr(FCBrand.auto), id: "")
          }
        }
        RouteFilters {
          #if !os(tvOS)
            Spacer(minLength: 0)
          #endif
          Button { refresh += 1 } label: {
            Label(measuring ? tr("检测中") : tr("重新检测"), systemImage: "arrow.clockwise")
              .frame(minHeight: 44)
          }
          .disabled(measuring)
        }
        .font(.callout)
      }
    } nodes: {
      if !lines.isEmpty {
        if sections.isEmpty {
          Block {
            RouteRows(lines: lines, measurements: measurements)
          }
        } else {
          ForEach(sections, id: \.id) { section in
            let nodes = section["primary"].items.compactMap { indexed[$0.string] }
            if section.id.isEmpty {
              Block {
                if sections.count > 1 { Text(tr("其他节点")).font(.headline) }
                RouteRows(lines: nodes, measurements: measurements)
              }
            } else {
              RouteGroup(section: section, lines: nodes, measurements: measurements,
                open: expanded[section.id] ?? (initialGroup == section.id)) { open in
                expanded[section.id] = open
              }
            }
          }
        }
      }
    }
    .task(id: "\(version)/\(refresh)/\(phase == .active)") { await measure() }
  }

  private func measure() async {
    guard phase == .active, !lines.isEmpty, model.signedIn else { return }
    let requested = version
    let generation = model.sessionGeneration
    let force = lastRefresh != refresh
    lastRefresh = refresh
    measuring = true
    samples = [:]
    var run = Value.none
    do {
      var report = try await model.api.call(
        "latencyStart", ["version": .string(requested), "force": .bool(force)])
      run = report["run"]
      while !Task.isCancelled && model.signedIn && generation == model.sessionGeneration
        && requested == version {
        if !report["network"]["version"].string.isEmpty {
          model.applyLines(report["network"])
          return
        }
        samples = report["lines"].fields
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
    let count = Set(choices).union(lines.map(\.id)).count
    let chosen = !choices.isEmpty && model.group == section.id
    let title = [section["icon"].string, section.name.isEmpty ? tr("分组优选") : section.name]
      .filter { !$0.isEmpty }.joined(separator: "  ")
    let subtitle = [choices.isEmpty ? tr("仅手动选择") : "", section["description"].string]
      .filter { !$0.isEmpty }.joined(separator: " · ")
    Block {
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
            RouteDelay(sample: measurements.best(choices), measuring: measurements.measuring,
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
          Divider()
          RouteAuto(title: tr(FCBrand.group), id: section.id)
        }
        if !lines.isEmpty {
          Divider()
          RouteRows(lines: lines, measurements: measurements)
        }
      }
    }
  }
}

private struct RouteRows: View {
  let lines: [Value]
  let measurements: RouteMeasurements

  var body: some View {
    ForEach(lines, id: \.id) { line in
      if line.id != lines.first?.id { Divider() }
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
    let subtitle = [line["rate"].string, active ? tr("当前连接") : ""]
      .filter { !$0.isEmpty }.joined(separator: " · ")
    HStack(spacing: 6) {
      Button {
        Task { await model.choose(line.id) }
      } label: {
        HStack(spacing: 8) {
          Image(systemName: selected ? "checkmark.circle.fill" : "globe")
            .foregroundStyle(selected ? Color.fast : .secondary)
            .accessibilityHidden(true)
          VStack(alignment: .leading, spacing: 3) {
            Text(line.name).multilineTextAlignment(.leading)
            if !subtitle.isEmpty {
              Text(subtitle).font(.footnote).foregroundStyle(active ? Color.fast : .secondary)
            }
          }
          Spacer(minLength: 0)
          RouteDelay(sample: measurements.samples[line.id], measuring: measurements.measuring,
                     icon: measurements.icon)
        }
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(Rectangle())
      }
      .accessibilityAddTraits(selected ? .isSelected : [])
      #if !os(tvOS)
        .buttonStyle(.plain)
      #endif
    }
  }
}

// Header and row read the same probe run. Don't start extra probes while
// expanding a group.
private struct RouteMeasurements {
  let samples: Fields
  let measuring: Bool
  let icon: Bool

  func best(_ ids: [String]) -> Value? {
    let values = ids.compactMap { samples[$0] }
    if let fastest = values.filter({ $0["status"].string == "ok" && $0["ms"].int > 0 })
      .min(by: { $0["ms"].int < $1["ms"].int }) { return fastest }
    if values.count != ids.count { return nil }
    return values.first(where: { $0["status"].string == "timeout" }) ?? values.first
  }
}

private struct RouteDelay: View {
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
            if icon { Image(systemName: "bolt.fill") }
            else { Text("\(ms) ms") }
          }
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
    .font(.callout.weight(.medium)).monospacedDigit()
    .layoutPriority(1)
  }
}
