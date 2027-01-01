import SwiftUI

// Transaction state and action labels use the service-page wording here only.
func serviceText(_ label: String) -> String {
  guard InterfaceLanguage.usesEnglish else { return label }
  return InterfaceLanguage.english["服务页·" + label] ?? tr(label)
}

// Same layout metrics as FastCatAPP native. TV enlarges the type and focus
// targets for a ten-foot display. The desktop keeps its detail column.
enum ServiceStyle {
  static func size(_ pt: CGFloat) -> CGFloat {
    #if os(tvOS)
      return pt * 2
    #else
      return pt
    #endif
  }
  static func color(_ rgb: Int) -> Color {
    Color(
      red: Double(rgb >> 16 & 255) / 255, green: Double(rgb >> 8 & 255) / 255,
      blue: Double(rgb & 255) / 255)
  }
  static func accent(_ scheme: ColorScheme) -> Color {
    color(scheme == .dark ? 0xB0C6FF : 0x2A4D94)
  }
  static func page(_ scheme: ColorScheme) -> Color { color(scheme == .dark ? 0x121318 : 0xFAFBFD) }
  static func card(_ scheme: ColorScheme) -> Color { scheme == .dark ? color(0x1A1B20) : .white }
  static func outline(_ scheme: ColorScheme) -> Color {
    scheme == .dark ? color(0x8E909C).opacity(0.18) : color(0xEEF0F4)
  }
  static func success(_ scheme: ColorScheme) -> Color {
    color(scheme == .dark ? 0x66BB6A : 0x4CAF50)
  }
  static func warning(_ scheme: ColorScheme) -> Color {
    color(scheme == .dark ? 0xFFB74D : 0xFF9800)
  }
  static func error(_ scheme: ColorScheme) -> Color { color(scheme == .dark ? 0xEF5350 : 0xF44336) }
  static func refund(_ scheme: ColorScheme) -> Color {
    color(scheme == .dark ? 0x42A5F5 : 0x2196F3)
  }
  static let chevron = color(0xBCC3CE)
}

private struct ServiceType: ViewModifier {
  let points: CGFloat
  let weight: Font.Weight
  @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1
  func body(content: Content) -> some View {
    content.font(.system(size: ServiceStyle.size(points) * min(1.4, scale), weight: weight))
  }
}

private struct ServiceCardSurface: ViewModifier {
  let padding: CGFloat
  @Environment(\.colorScheme) private var scheme
  func body(content: Content) -> some View {
    let shape = RoundedRectangle(cornerRadius: ServiceStyle.size(24))
    content.padding(ServiceStyle.size(padding))
      .frame(maxWidth: .infinity, alignment: .leading)
      .background(ServiceStyle.card(scheme), in: shape)
      .overlay { shape.stroke(ServiceStyle.outline(scheme), lineWidth: 1).allowsHitTesting(false) }
      .contentShape(shape)
  }
}

extension View {
  func serviceFont(_ size: CGFloat, _ weight: Font.Weight = .regular) -> some View {
    modifier(ServiceType(points: size, weight: weight))
  }
  func serviceCard(_ padding: CGFloat = 16) -> some View {
    modifier(ServiceCardSurface(padding: padding))
  }
  @ViewBuilder func serviceFocus() -> some View {
    #if os(tvOS)
      self.accessibilityElement(children: .combine).tvReadingFocus()
    #else
      self
    #endif
  }
  @ViewBuilder func serviceLink() -> some View {
    #if os(tvOS)
      self.buttonStyle(TVServiceButtonStyle())
    #else
      self.buttonStyle(.plain)
    #endif
  }
}

struct ServicePage<Content: View>: View {
  var spacing: CGFloat = 12
  @ViewBuilder var content: () -> Content
  @Environment(\.colorScheme) private var scheme
  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: ServiceStyle.size(spacing), content: content)
        .padding(.horizontal, ServiceStyle.size(16))
        .padding(.top, ServiceStyle.size(12))
        .padding(.bottom, ServiceStyle.size(24))
        .frame(maxWidth: ServiceStyle.size(760))
        .frame(maxWidth: .infinity)
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .serviceFont(14)
    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
    #if os(tvOS)
      // A view-wide tint also colors bordered tvOS button backgrounds.
      .clipped()
    #else
      .tint(ServiceStyle.accent(scheme))
    #endif
    .background(ServiceStyle.page(scheme).ignoresSafeArea())
  }
}

#if os(tvOS)
  // The system TV card scales into neighboring rows. Draw the same focus
  // outline as the read-only cards without moving the content.
  private struct TVServiceButtonStyle: ButtonStyle {
    @Environment(\.isFocused) private var focused
    @Environment(\.colorScheme) private var scheme
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
      configuration.label
        .contentShape(Rectangle())
        .opacity(enabled ? (configuration.isPressed ? 0.7 : 1) : 0.48)
        .overlay {
          if focused {
            RoundedRectangle(cornerRadius: 22, style: .continuous)
              .stroke(ServiceStyle.accent(scheme), lineWidth: 4)
              .padding(-3).allowsHitTesting(false)
          }
        }
    }
  }

  // Native TV toggles can discard complex labels. Keep the leading label
  // visible and expose the switch value to VoiceOver separately.
  struct TVServiceToggle: ToggleStyle {
    @Environment(\.colorScheme) private var scheme
    func makeBody(configuration: Configuration) -> some View {
      Button {
        configuration.isOn.toggle()
      } label: {
        HStack(spacing: 24) {
          configuration.label.frame(maxWidth: .infinity, alignment: .leading)
          Capsule()
            .fill(configuration.isOn ? ServiceStyle.accent(scheme) : Color.secondary.opacity(0.3))
            .frame(width: 92, height: 52)
            .overlay(alignment: configuration.isOn ? .trailing : .leading) {
              Circle().fill(.white).frame(width: 44, height: 44).padding(4)
            }
            .accessibilityHidden(true)
        }.frame(minHeight: ServiceStyle.size(44))
      }.serviceLink()
        .accessibilityValue(configuration.isOn ? tr("已开启") : tr("已关闭"))
    }
  }
#endif

struct ServiceGroup<Content: View>: View {
  let title: String
  @ViewBuilder var content: () -> Content
  var body: some View {
    VStack(alignment: .leading, spacing: ServiceStyle.size(10)) {
      Text(title).serviceFont(14, .semibold).foregroundStyle(.secondary)
        .accessibilityAddTraits(.isHeader)
      content()
    }
  }
}

struct ServicePill: View {
  let text: String
  let color: Color
  var order = false
  var body: some View {
    Text(text).serviceFont(12, order ? .medium : .semibold).foregroundStyle(color)
      .padding(.horizontal, ServiceStyle.size(8)).padding(
        .vertical, ServiceStyle.size(order ? 3 : 4)
      )
      .background(color.opacity(0.12), in: RoundedRectangle(cornerRadius: ServiceStyle.size(8)))
      .fixedSize(horizontal: false, vertical: true)
  }
}

struct ServiceEmpty: View {
  let icon: String
  let title: String
  var body: some View {
    VStack(spacing: ServiceStyle.size(16)) {
      ServiceIcon(icon, size: 64)
      Text(title).serviceFont(16)
    }.foregroundStyle(.secondary).frame(maxWidth: .infinity, minHeight: ServiceStyle.size(240))
      .serviceFocus()
  }
}

struct ServiceItem: View {
  let icon: String
  let title: String
  var subtitle = ""
  var tint: Color?
  var chevron = true

  @Environment(\.colorScheme) private var scheme
  var body: some View {
    HStack(spacing: ServiceStyle.size(16)) {
      ServiceIcon(icon).foregroundStyle(tint ?? ServiceStyle.accent(scheme))
      VStack(alignment: .leading, spacing: ServiceStyle.size(4)) {
        Text(verbatim: title).serviceFont(16).foregroundStyle(.primary)
        if !subtitle.isEmpty {
          Text(verbatim: subtitle).serviceFont(13).foregroundStyle(.secondary)
        }
      }.fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
      if chevron { ServiceIcon("chevron_right").foregroundStyle(ServiceStyle.chevron) }
    }.frame(minHeight: ServiceStyle.size(62)).contentShape(Rectangle())
  }
}

// Paths are bundled, normalized 24-unit Material glyphs. Decode once, without
// registering a global font or rendering an HTML view in a native list.
struct ServiceIcon: View {
  let name: String
  let size: CGFloat
  init(_ name: String, size: CGFloat = 24) {
    self.name = name
    self.size = size
  }
  private static let paths: [String: Path] = {
    guard let url = Bundle.main.url(forResource: "ServiceIcons", withExtension: "json"),
      let data = try? Data(contentsOf: url),
      let shapes = try? JSONDecoder().decode([String: String].self, from: data)
    else { return [:] }
    return shapes.compactMapValues { commands -> Path? in
      var words = commands.split(separator: " ").makeIterator()
      func point() -> CGPoint? {
        guard let x = words.next().flatMap({ Double($0) }),
          let y = words.next().flatMap({ Double($0) })
        else { return nil }
        return CGPoint(x: x, y: y)
      }
      var path = Path()
      while let op = words.next() {
        switch op {
        case "M":
          guard let p = point() else { return nil }
          path.move(to: p)
        case "L":
          guard let p = point() else { return nil }
          path.addLine(to: p)
        case "C":
          guard let a = point(), let b = point(), let end = point() else { return nil }
          path.addCurve(to: end, control1: a, control2: b)
        case "Z": path.closeSubpath()
        default: return nil
        }
      }
      return path
    }
  }()
  var body: some View {
    let side = ServiceStyle.size(size)
    Group {
      if let path = Self.paths[name] {
        path.applying(CGAffineTransform(scaleX: side / 24, y: side / 24)).fill()
      } else {
        Image(systemName: "circle").resizable().scaledToFit()
      }
    }.frame(width: side, height: side).accessibilityHidden(true)
  }
}

extension Value {
  var serviceDate: String {
    guard int > 0 else { return "—" }
    let c = Calendar(identifier: .gregorian).dateComponents(
      [.year, .month, .day, .hour, .minute], from: Date(timeIntervalSince1970: Double(int)))
    return String(
      format: "%04d-%02d-%02d %02d:%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0, c.hour ?? 0,
      c.minute ?? 0)
  }
  var orderQuota: String {
    guard int > 0 else { return "—" }
    let gigabyte = 1 << 30
    return int % gigabyte == 0 ? "\(int / gigabyte) GB" : trafficAmount
  }
  var trafficAmount: String {
    guard int > 0 else { return "0 B" }
    var value = Double(int)
    let units = ["B", "KB", "MB", "GB"]
    var i = 0
    while value >= 1024 && i < 3 {
      value /= 1024
      i += 1
    }
    return String(
      format: value >= 100 ? "%.0f %@" : value >= 10 ? "%.1f %@" : "%.2f %@", value, units[i])
  }
}
