#if os(iOS)
  import SwiftUI
  import UIKit

  private struct NativeTallModePicker<Value: Equatable>: UIViewRepresentable {
    @ScaledMetric(relativeTo: .body) private var textSize: CGFloat = 14
    let titles: [String]
    let values: [Value]
    @Binding var selection: Value
    var enabled = true
    var compact = false

    final class Control: UISegmentedControl {
      var compact = false
      override var intrinsicContentSize: CGSize {
        let size = super.intrinsicContentSize
        return compact ? size : CGSize(width: size.width, height: 40)
      }
    }
    final class Coordinator: NSObject {
      var parent: NativeTallModePicker
      init(_ parent: NativeTallModePicker) { self.parent = parent }
      @objc func changed(_ sender: UISegmentedControl) {
        let index = sender.selectedSegmentIndex
        if parent.values.indices.contains(index) { parent.selection = parent.values[index] }
      }
    }
    func makeCoordinator() -> Coordinator { Coordinator(self) }
    func makeUIView(context: Context) -> Control {
      let view = Control(items: titles)
      view.compact = compact
      view.addTarget(context.coordinator, action: #selector(Coordinator.changed(_:)), for: .valueChanged)
      view.setContentHuggingPriority(.defaultLow, for: .horizontal)
      return view
    }
    func updateUIView(_ view: Control, context: Context) {
      context.coordinator.parent = self
      for (index, title) in titles.enumerated() { view.setTitle(title, forSegmentAt: index) }
      let font = UIFont.systemFont(ofSize: min(19.6, textSize), weight: .bold)
      var normal: [NSAttributedString.Key: Any] = [.foregroundColor: UIColor.label.withAlphaComponent(0.45)]
      var selected: [NSAttributedString.Key: Any] = [.foregroundColor: UIColor.label]
      if !compact {
        normal[.font] = font
        selected[.font] = font
      }
      view.setTitleTextAttributes(normal, for: .normal)
      view.setTitleTextAttributes(selected, for: .selected)
      view.selectedSegmentIndex = values.firstIndex(of: selection) ?? UISegmentedControl.noSegment
      view.isEnabled = enabled
    }
  }

  struct HomeConnection: View {
    @EnvironmentObject private var model: Member

    @Environment(\.dynamicTypeSize) private var typeSize
    let availableHeight: CGFloat

    private var compact: Bool {
      availableHeight < 740 || typeSize >= .xxLarge || !model.announcement.id.isEmpty
    }

    var body: some View {
      VStack(spacing: 10) {
        let diameter: CGFloat = compact ? 158 : 186
        ConnectionButton(compact: compact)
          .scaleEffect(0.8)
          .frame(width: diameter * 0.8, height: diameter * 0.8)
        VStack(spacing: compact ? 8 : 15) {
          Text(model.connectionTitle).font(.title2.bold())
          NativeTallModePicker(
            titles: [tr("规则模式"), tr("全局模式")],
            values: ["rule", "global"],
            selection: Binding(
              get: { model.routingMode },
              set: { next in
                guard next != model.routingMode else { return }
                Task { await model.setRoutingMode(next) }
              }),
            enabled: !model.changingMode && !model.connecting
          )
          .frame(height: 40)
          .frame(maxWidth: typeSize.isAccessibilitySize ? .infinity : 260)
          .accessibilityLabel(tr("分流方式"))
        }
        if model.local {
          Text(tr("本地演练 · 仅访问测试服务")).font(.footnote).foregroundStyle(.secondary)
        }
      }
      .multilineTextAlignment(.center)
      .frame(maxWidth: .infinity, minHeight: compact ? 0 : min(400, availableHeight * 0.36))
    }
  }

  struct HomeRouteButton: View {
    @EnvironmentObject private var model: Member

    var body: some View {
      Button {
        model.sheet = .lines
      } label: {
        HStack(spacing: 14) {
          Image(systemName: "globe").font(.title2).foregroundStyle(Color.accentColor)
            .accessibilityHidden(true)
          VStack(alignment: .leading, spacing: 4) {
            Text(tr(FCBrand.routes)).font(.subheadline).foregroundStyle(.secondary)
            Text(model.connected && !model.actualName.isEmpty ? model.actualName : model.chosen)
              .font(.headline).fixedSize(horizontal: false, vertical: true)
          }
          Spacer(minLength: 0)
          Image(systemName: "chevron.forward").font(.footnote.weight(.semibold))
            .foregroundStyle(.tertiary).accessibilityHidden(true)
        }.padding(.vertical, 5).contentShape(Rectangle())
      }.buttonStyle(.plain).disabled(model.connecting)
    }
  }

  struct PlanUsage: View {
    let account: Value
    let active: Bool
    let days: Int

    var body: some View {
      let quota = max(0, account["quota"].int)
      let used = max(0, account["used"].int)
      let expiry = tr("{0} 到期", account["expires"].date)
      let status = active ? tr("剩余 {0} 天", days) : tr("套餐已到期")
      VStack(alignment: .leading, spacing: 4) {
        Text(expiry + " · " + status)
          .foregroundStyle(active ? Color.primary : Color.red)
        if active && account["reset_at"].int > 0 {
          Text(tr("{0} 重置流量", account["reset_at"].date)).foregroundStyle(.secondary)
        }
      }.font(.subheadline)
      if quota > 0 {
        let fraction = min(1, Double(used) / Double(quota))
        let percent = fraction.formatted(
          .percent.precision(.fractionLength(0)).rounded(rule: .down))
        let color = used >= quota ? Color.red : Color.accentColor
        HStack(spacing: 10) {
          ProgressView(value: fraction).tint(color).accessibilityLabel(tr("已用流量"))
            .accessibilityValue(percent)
          Text(percent)
            .font(.footnote.bold()).monospacedDigit().foregroundStyle(color)
            .accessibilityHidden(true)
        }.padding(.top, 4)
      }
      let usage = Text(tr("已用 {0} / {1}", Value.number(used).bytes, account["quota"].bytes))
      let remaining = Text(tr("剩余流量") + " " + Value.number(max(0, quota - used)).bytes)
        .foregroundStyle(.secondary)
      PlanRow(leading: usage, trailing: remaining).font(.footnote).monospacedDigit()
    }
  }

  struct PlanRow<Leading: View, Trailing: View>: View {
    let leading: Leading
    let trailing: Trailing
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
      if #available(iOS 16, *) {
        ViewThatFits(in: .horizontal) {
          inline
          stacked
        }
      } else if typeSize >= .xxLarge {
        stacked
      } else {
        inline
      }
    }

    private var inline: some View {
      HStack {
        leading
        Spacer(minLength: 4)
        trailing
      }
    }

    private var stacked: some View {
      VStack(alignment: .leading, spacing: 4) {
        leading
        trailing
      }
    }
  }
#endif
