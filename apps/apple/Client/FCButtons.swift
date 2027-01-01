import SwiftUI

#if os(iOS)
  import UIKit
#endif

extension Color {
  static func fastInk(in scheme: ColorScheme) -> Color {
    scheme == .dark ? Color(red: 176 / 255, green: 199 / 255, blue: 247 / 255) : .fast
  }
}

// tvOS draws a light surface around the focused control, even in dark mode.
struct FCSelectionInk: ViewModifier {
  let active: Bool
  var systemFocusSurface = true
  @Environment(\.colorScheme) private var scheme
  #if os(tvOS)
    @Environment(\.isFocused) private var focused
  #endif

  func body(content: Content) -> some View {
    #if os(tvOS)
      let ink = focused && systemFocusSurface ? Color.fast : Color.fastInk(in: scheme)
    #else
      let ink = Color.fastInk(in: scheme)
    #endif
    content.foregroundStyle(active ? ink : Color.secondary)
  }
}

struct FCChoiceMark: View {
  let selected: Bool

  var body: some View {
    Image(systemName: selected ? "checkmark.circle.fill" : "circle")
      #if os(iOS)
        .font(.system(size: 22))
      #else
        .font(.title3)
      #endif
      .modifier(FCSelectionInk(active: selected))
      .accessibilityHidden(true)
  }
}

extension FCDesignTokens.Size {
  var height: CGFloat {
    switch self {
    case .regular: FCLayout.action
    case .medium: FCLayout.medium
    case .small: FCLayout.small
    }
  }
}

/// Allocate equal columns from the widest title, reducing their number for long translations and large text.
struct FCButtonGroup<Content: View>: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  let content: Content

  init(@ViewBuilder content: () -> Content) { self.content = content() }

  var body: some View {
    if #available(iOS 16, macOS 13, *) {
      FCActionLayout(stacked: typeSize >= .xxLarge) { content }
    } else {
      // Earlier systems lack Layout. Never squeeze long labels into a narrow row.
      VStack(spacing: FCLayout.gap) { content }
    }
  }
}

@available(iOS 16, macOS 13, *)
private struct FCActionLayout: Layout {
  let stacked: Bool
  private let gap = FCLayout.gap

  private func metrics(_ views: Subviews, _ width: CGFloat?) -> (columns: Int, cell: CGSize) {
    let count = max(views.count, 1)
    let ideal = views.map { $0.sizeThatFits(.unspecified).width }.max() ?? 0
    let required = ideal * CGFloat(count) + gap * CGFloat(count - 1)
    let available = width.flatMap { $0.isFinite ? $0 : nil } ?? (stacked ? ideal : required)
    let columns: Int
    if stacked { columns = 1 }
    else if available >= required { columns = count }
    else { columns = count > 2 && available >= ideal * 2 + gap ? 2 : 1 }
    let cell = max(0, (available - gap * CGFloat(columns - 1)) / CGFloat(columns))
    let height = views.map { $0.sizeThatFits(.init(width: cell, height: nil)).height }.max() ?? 0
    return (columns, CGSize(width: cell, height: height))
  }

  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    guard !subviews.isEmpty else { return .zero }
    let (columns, cell) = metrics(subviews, proposal.width)
    let rows = (subviews.count + columns - 1) / columns
    return CGSize(width: (cell.width + gap) * CGFloat(columns) - gap, height: (cell.height + gap) * CGFloat(rows) - gap)
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    let (columns, cell) = metrics(subviews, bounds.width)
    for (index, view) in subviews.enumerated() {
      let point = CGPoint(
        x: bounds.minX + CGFloat(index % columns) * (cell.width + gap),
        y: bounds.minY + CGFloat(index / columns) * (cell.height + gap)
      )
      view.place(at: point, proposal: ProposedViewSize(cell))
    }
  }
}

#if os(iOS)
  extension FCDesignTokens {
    static let inset: CGFloat = 16
    static let cardGap: CGFloat = 16
    static let actionGap: CGFloat = 16
    static let pairGap = FCLayout.gap
    static let iconGap: CGFloat = 8
    static let touch = FCLayout.icon
    static let symbol: CGFloat = 18
    static let segment: CGFloat = 40
  }

  extension FCDesignTokens.Size {
    var verticalInset: CGFloat { self == .small ? 5 : 7 }
    var font: CGFloat {
      switch self {
      case .regular: 16
      case .medium: 14
      case .small: 13
      }
    }
  }

  extension FCDesignTokens.Tone {
    func ink(in scheme: ColorScheme) -> Color {
      switch self {
      case .primary: .white
      case .secondary: scheme == .dark ? Color(red: 0.64, green: 0.76, blue: 1) : .fast
      case .neutral: .primary
      case .destructive: scheme == .dark ? Color(red: 1, green: 0.54, blue: 0.52) : Color(red: 0.79, green: 0.11, blue: 0.13)
      }
    }

    func tint(in scheme: ColorScheme) -> Color {
      switch self {
      case .primary: .fast
      case .secondary: ink(in: scheme)
      case .neutral: .gray
      case .destructive: .red
      }
    }
  }

  private struct FCActionLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
      HStack(spacing: FCDesignTokens.iconGap) {
        configuration.icon
        configuration.title
      }
    }
  }

  struct FCButton: PrimitiveButtonStyle {
    let tone: FCDesignTokens.Tone
    let size: FCDesignTokens.Size
    let fullWidth: Bool
    let progress: String?
    var sweep = false
    @Environment(\.isEnabled) private var enabled
    @Environment(\.colorScheme) private var scheme
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1

    func makeBody(configuration: Configuration) -> some View {
      let role: FCDesignTokens.Tone = configuration.role == .destructive ? .destructive : tone
      let foreground = role.ink(in: scheme)
      let button = Button(role: configuration.role) {
        guard enabled, progress == nil else { return }
        configuration.trigger()
      } label: {
        configuration.label
          .labelStyle(FCActionLabel())
          .font(.system(size: size.font * scale, weight: size == .small ? .medium : .semibold))
          .multilineTextAlignment(.center)
          .lineLimit(nil)
          .fixedSize(horizontal: false, vertical: true)
          .foregroundStyle(foreground)
          .frame(minWidth: 24, maxWidth: fullWidth ? .infinity : nil, minHeight: size.height - 2 * size.verticalInset)
          .padding(.vertical, size.verticalInset).padding(.horizontal, size == .small ? 10 : 14)
          .opacity(progress == nil ? 1 : 0)
          .overlay {
            if let progress {
              indicator(progress).tint(foreground).foregroundStyle(foreground).accessibilityHidden(true)
            }
          }
      }
      button
      .buttonStyle(FCGlassPress(prominent: role == .primary,
        tint: role == .primary || role == .neutral ? .clear : role.tint(in: scheme).opacity(0.1),
        sweep: sweep && progress == nil))
      .opacity(!enabled && progress == nil ? 0.45 : 1)
      .frame(minWidth: FCDesignTokens.touch, minHeight: max(size.height, FCDesignTokens.touch))
      .contentShape(Rectangle())
    }

    @ViewBuilder private func indicator(_ title: String) -> some View {
      if #available(iOS 16, *), size == .regular {
        ViewThatFits {
          HStack(spacing: FCDesignTokens.iconGap) {
            ProgressView()
            Text(title).font(.system(size: size.font * scale, weight: .semibold))
          }.fixedSize()
          ProgressView()
        }
      } else {
        ProgressView().controlSize(.small)
      }
    }
  }

  extension View {
    @ViewBuilder func fcIconToolbar<Content: View>(
      placement: ToolbarItemPlacement, @ViewBuilder content: () -> Content
    ) -> some View {
      let item = ToolbarItem(placement: placement, content: content)
      if #available(iOS 26, *) {
        toolbar { item.sharedBackgroundVisibility(.hidden) }
      } else {
        toolbar { item }
      }
    }
  }

  // Bound the actual symbol instead of letting the navigation bar scale its font.
  struct FCToolbarSymbol: View {
    let name: String
    let side: CGFloat
    init(_ name: String, side: CGFloat = 20) {
      self.name = name
      self.side = side
    }
    var body: some View {
      Image(systemName: name).resizable().scaledToFit()
        .frame(width: side, height: side)
    }
  }

  // Independent circles: a shared toolbar glass container can draw its surface
  // above the badges on iOS 26. Keep each badge outside its own glass layer.
  struct FCIconSurface: ViewModifier {
    var prominent = false
    var pressed = false
    @Environment(\.accessibilityReduceTransparency) private var opaque
    @Environment(\.accessibilityReduceMotion) private var reduce
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.isEnabled) private var enabled

    @ViewBuilder func body(content: Content) -> some View {
      if #available(iOS 26, *), !prominent, !opaque, contrast != .increased {
        content.contentShape(Rectangle())
          .glassEffect(.regular.interactive(enabled && !reduce), in: Circle())
          .opacity(reduce && pressed ? 0.78 : 1)
      } else {
        content.background {
          if prominent {
            Circle().fill(Color.fast)
          } else if opaque || contrast == .increased {
            Circle().fill(Color(uiColor: .secondarySystemBackground))
              .overlay(Circle().strokeBorder(.primary.opacity(0.25), lineWidth: 1))
          } else {
            Circle().fill(.regularMaterial)
              .shadow(color: .black.opacity(0.07), radius: 4, y: 2)
          }
        }
        .contentShape(Rectangle())
        .opacity(pressed ? 0.78 : 1)
        .scaleEffect(pressed && !reduce ? 1.025 : 1)
        .animation(reduce ? nil : .easeOut(duration: 0.15), value: pressed)
      }
    }
  }

  private struct FCIconGlass: ButtonStyle {
    let prominent: Bool
    func makeBody(configuration: Configuration) -> some View {
      configuration.label.modifier(FCIconSurface(prominent: prominent, pressed: configuration.isPressed))
    }
  }

  struct FCIconButton: PrimitiveButtonStyle {
    var badge = ""
    var prominent = false
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
      let button = Button(role: configuration.role) { configuration.trigger() } label: {
        configuration.label
          .labelStyle(.iconOnly)
          .font(.system(size: FCDesignTokens.symbol, weight: .regular))
          .imageScale(.medium)
          .fixedSize()
          .foregroundStyle(configuration.role == .destructive ? Color.red : prominent ? .white : .primary)
          .frame(width: FCDesignTokens.touch, height: FCDesignTokens.touch)
      }
      button.buttonStyle(FCIconGlass(prominent: prominent))
      .opacity(prominent && !enabled ? 0.45 : 1)
      .contentShape(Rectangle())
      .overlay(alignment: .topTrailing) {
        if !badge.isEmpty {
          Text(verbatim: badge).font(.system(size: 11, weight: .semibold)).monospacedDigit()
            .foregroundStyle(.white).fixedSize()
            .padding(.horizontal, 4).frame(minWidth: 18, minHeight: 18)
            .background(Color.fast, in: Capsule())
            .overlay(Capsule().stroke(Color(uiColor: .systemBackground), lineWidth: 2))
            .offset(x: 4, y: -4).accessibilityHidden(true).allowsHitTesting(false)
        }
      }
    }
  }

  extension View {
    /// Use the Form's outer margin without a second background or padding around a standalone action.
    func fcStandalone() -> some View {
      listRowInsets(EdgeInsets()).listRowBackground(Color.clear).listRowSeparator(.hidden)
    }

    @ViewBuilder func fcCardSpacing() -> some View {
      if #available(iOS 17, *) {
        listSectionSpacing(FCDesignTokens.cardGap)
      } else {
        self
      }
    }
  }

  /// A SwiftUI Menu sizes its trigger from its label, independently of a surrounding ButtonStyle.
  struct FCMenuLabel: View {
    let title: String
    @Environment(\.colorScheme) private var scheme
    @ScaledMetric(relativeTo: .body) private var fontSize = FCDesignTokens.Size.medium.font

    var body: some View {
      let ink = FCDesignTokens.Tone.secondary.ink(in: scheme)
      HStack(spacing: FCDesignTokens.iconGap) {
        Text(title).fixedSize(horizontal: false, vertical: true)
        Image(systemName: "chevron.down").imageScale(.small).accessibilityHidden(true)
      }
      .font(.system(size: fontSize, weight: .semibold))
      .foregroundStyle(ink)
      .padding(.vertical, 6).padding(.horizontal, 12)
      .frame(maxWidth: .infinity, minHeight: FCDesignTokens.Size.medium.height)
      .background(FCGlassSurface(tint: ink.opacity(0.1)))
      .frame(minHeight: FCDesignTokens.touch)
      .contentShape(Rectangle())
    }
  }

  struct FCSegmentedPicker<Value: Hashable>: View {
    let label: String
    let options: [(Value, String)]
    @Binding var selection: Value
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .body) private var fontSize = FCDesignTokens.Size.medium.font

    private var segments: some View {
      FCNativeSegments(options: options, selection: $selection, fontSize: fontSize)
        .frame(height: FCDesignTokens.touch)
        .accessibilityLabel(label)
    }

    private var choices: some View {
      VStack(spacing: FCDesignTokens.iconGap) {
        ForEach(options, id: \.0) { value, title in
          Button { selection = value } label: {
            if selection == value { Label(title, systemImage: "checkmark") } else { Text(title) }
          }
          .fcAction(selection == value ? .secondary : .neutral, size: .medium)
          .accessibilityAddTraits(selection == value ? .isSelected : [])
        }
      }
      .accessibilityElement(children: .contain)
      .accessibilityLabel(label)
    }

    var body: some View {
      if typeSize.isAccessibilitySize {
        choices
      } else if #available(iOS 16, *) {
        ViewThatFits(in: .horizontal) {
          segments
          choices
        }
      } else if typeSize >= .xxLarge || options.count > 2 {
        choices
      } else {
        segments
      }
    }
  }

  private struct FCNativeSegments<Value: Hashable>: UIViewRepresentable {
    let options: [(Value, String)]
    @Binding var selection: Value
    let fontSize: CGFloat
    @Environment(\.isEnabled) private var enabled

    final class Control: UIView {
      let picker = UISegmentedControl()
      var appliedFontSize: CGFloat = 0

      override init(frame: CGRect) {
        super.init(frame: frame)
        addSubview(picker)
      }
      required init?(coder: NSCoder) { nil }

      override var intrinsicContentSize: CGSize {
        CGSize(width: picker.intrinsicContentSize.width, height: FCDesignTokens.touch)
      }
      override func layoutSubviews() {
        super.layoutSubviews()
        picker.frame = bounds.insetBy(dx: 0, dy: (bounds.height - FCDesignTokens.segment) / 2)
      }
      override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        guard bounds.contains(point), picker.isEnabled, isUserInteractionEnabled, !isHidden else { return nil }
        return picker
      }
    }

    @MainActor final class Coordinator: NSObject {
      var parent: FCNativeSegments
      init(_ parent: FCNativeSegments) { self.parent = parent }
      @objc func changed(_ sender: UISegmentedControl) {
        let index = sender.selectedSegmentIndex
        if parent.options.indices.contains(index) { parent.selection = parent.options[index].0 }
      }
    }

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> Control {
      let view = Control(frame: .zero)
      view.picker.addTarget(context.coordinator, action: #selector(Coordinator.changed(_:)), for: .valueChanged)
      view.setContentHuggingPriority(.defaultLow, for: .horizontal)
      view.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
      return view
    }

    func updateUIView(_ view: Control, context: Context) {
      context.coordinator.parent = self
      let picker = view.picker
      var sizeChanged = false
      if picker.numberOfSegments != options.count {
        sizeChanged = true
        picker.removeAllSegments()
        for (index, option) in options.enumerated() { picker.insertSegment(withTitle: option.1, at: index, animated: false) }
      }
      for (index, option) in options.enumerated() where picker.titleForSegment(at: index) != option.1 {
        picker.setTitle(option.1, forSegmentAt: index)
        sizeChanged = true
      }
      if view.appliedFontSize != fontSize {
        view.appliedFontSize = fontSize
        let font = UIFont.systemFont(ofSize: fontSize, weight: .semibold)
        picker.setTitleTextAttributes([.font: font, .foregroundColor: UIColor.secondaryLabel], for: .normal)
        picker.setTitleTextAttributes([.font: font, .foregroundColor: UIColor.label], for: .selected)
        sizeChanged = true
      }
      let index = options.firstIndex { $0.0 == selection } ?? UISegmentedControl.noSegment
      if picker.selectedSegmentIndex != index { picker.selectedSegmentIndex = index }
      picker.isEnabled = enabled
      if sizeChanged { view.invalidateIntrinsicContentSize() }
    }
  }
#endif


#if os(macOS)
  // Keep Button (including keyboard shortcuts and roles) as the control.
  struct FCDesktopButton: ButtonStyle {
    let tone: FCDesignTokens.Tone
    let size: FCDesignTokens.Size
    let fullWidth: Bool
    let loading: Bool
    @Environment(\.colorScheme) private var scheme
    @Environment(\.isEnabled) private var enabled
    @Environment(\.isFocused) private var focused
    @Environment(\.colorSchemeContrast) private var contrast

    func makeBody(configuration: Configuration) -> some View {
      let role = configuration.role == .destructive ? FCDesignTokens.Tone.destructive : tone
      let color: Color = switch role {
      case .primary: .white
      case .secondary: Color.fastInk(in: scheme)
      case .neutral: .primary
      case .destructive: scheme == .dark
          ? Color(red: 1, green: 0.63, blue: 0.62) : Color(red: 0.71, green: 0.10, blue: 0.12)
      }
      let tint = role == .neutral ? Color.primary : color
      configuration.label
        .font(size == .regular ? .body.weight(.semibold) : .callout.weight(.medium))
        .multilineTextAlignment(.center)
        .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
        .foregroundStyle(color)
        .padding(.horizontal, size == .small ? 10 : 16).padding(.vertical, 5)
        .frame(maxWidth: fullWidth ? .infinity : nil, minHeight: size.height)
        .opacity(loading ? 0 : 1)
        .overlay {
          if loading { ProgressView().controlSize(.small).tint(color).accessibilityHidden(true) }
        }
        .background {
          if role == .primary {
            Capsule().fill(LinearGradient(colors: [Color.fast, Color.fast, Color.fast.opacity(0.96)],
              startPoint: .top, endPoint: .bottom))
              .overlay(Capsule().strokeBorder(.white.opacity(0.18), lineWidth: 1))
          } else {
            Capsule().fill(tint.opacity(scheme == .dark ? 0.13 : 0.08))
          }
        }
        .overlay {
          if focused || contrast == .increased {
            Capsule().strokeBorder(focused ? Color.accentColor : tint, lineWidth: focused ? 2 : 1)
          }
        }
        .contentShape(Capsule())
        .opacity(enabled || loading ? (configuration.isPressed ? 0.76 : 1) : 0.45)
    }
  }
#elseif os(tvOS)
  // The focused tvOS surface turns light, including in dark appearance.
  private struct FCTVActionInk: ViewModifier {
    let destructive: Bool
    @Environment(\.isFocused) private var focused

    @ViewBuilder func body(content: Content) -> some View {
      if destructive {
        content.foregroundStyle(focused ? Color(white: 0.06) : Color.white)
      } else {
        content
      }
    }
  }

  // Keep tvOS responsible for the focus surface, movement and scaling.
  struct FCTelevisionButton: PrimitiveButtonStyle {
    let tone: FCDesignTokens.Tone
    let size: FCDesignTokens.Size
    let fullWidth: Bool
    let loading: Bool
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
      let role = configuration.role == .destructive ? FCDesignTokens.Tone.destructive : tone
      let inactive = !enabled && !loading
      let actionRole: ButtonRole? = role == .destructive ? .destructive : configuration.role
      let button = Button(role: inactive ? nil : actionRole) {
        if !loading { configuration.trigger() }
      } label: {
        configuration.label
          .multilineTextAlignment(.center)
          .fixedSize(horizontal: false, vertical: true)
          .frame(maxWidth: fullWidth ? .infinity : nil, minHeight: size.height - 32)
          .modifier(FCTVActionInk(destructive: role == .destructive && !inactive))
          .opacity(loading ? 0 : 1)
          .overlay { if loading { ProgressView().accessibilityHidden(true) } }
      }
      .buttonBorderShape(.capsule)
      // A prominent fill stays saturated even when tvOS dims the disabled title.
      if inactive {
        button.buttonStyle(.bordered)
      } else if role == .primary {
        button.buttonStyle(.borderedProminent).tint(.fast)
      } else if role == .destructive {
        button.buttonStyle(.borderedProminent).tint(Color(red: 0.70, green: 0.11, blue: 0.18))
      } else {
        button.buttonStyle(.bordered)
      }
    }
  }
#endif
