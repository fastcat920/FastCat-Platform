#if os(iOS)
import SwiftUI

private struct GroupedGlassKey: EnvironmentKey {
  static let defaultValue = false
}

extension EnvironmentValues {
  var fcGroupedGlass: Bool {
    get { self[GroupedGlassKey.self] }
    set { self[GroupedGlassKey.self] = newValue }
  }
}

/// Shared surface for member and staff controls. The label stays above the light layers.
struct FCGlassSurface: View {
  var fill: Color? = nil
  var tint: Color = .clear
  var pressed = false
  var sweep = false
  var input = false
  @Environment(\.colorScheme) private var scheme
  @Environment(\.colorSchemeContrast) private var contrast
  @Environment(\.accessibilityReduceTransparency) private var opaque
  @Environment(\.accessibilityReduceMotion) private var reduce
  @Environment(\.isEnabled) private var enabled
  @Environment(\.fcGroupedGlass) private var grouped
  @State private var illuminated = false

  private func layers<S: InsettableShape>(in shape: S) -> some View {
    let strong = contrast == .increased
    let dark = scheme == .dark
    return ZStack {
      if let fill {
        shape.fill(fill)
        if !strong {
          shape.fill(LinearGradient(colors: [
            .white.opacity(pressed ? 0.14 : 0.065), .clear, .black.opacity(0.09)
          ], startPoint: .topLeading, endPoint: .bottomTrailing))
        }
      } else if opaque || strong {
        shape.fill(Color(uiColor: .secondarySystemBackground))
      } else if #available(iOS 26, *) {
        shape.fill(.clear).glassEffect(.regular, in: shape)
      } else {
        shape.fill(.regularMaterial)
      }
      shape.fill(tint)
      if sweep && enabled && !reduce && !opaque && !strong && !ProcessInfo.processInfo.isLowPowerModeEnabled {
        GeometryReader { bounds in
          LinearGradient(colors: [.clear, .white.opacity(0.13), .clear],
            startPoint: .leading, endPoint: .trailing)
            .frame(width: bounds.size.width * 0.36)
            .rotationEffect(.degrees(18))
            .offset(x: bounds.size.width * (illuminated ? 1.1 : -0.46))
        }
        .clipShape(shape)
        .onAppear { withAnimation(.easeInOut(duration: 1.45).delay(0.25)) { illuminated = true } }
      }
      shape.strokeBorder(LinearGradient(colors: [
        .white.opacity(dark ? 0.43 : 0.82), .white.opacity(0.09),
        .black.opacity(dark ? 0.28 : 0.12), .white.opacity(0.34)
      ], startPoint: .top, endPoint: .bottom), lineWidth: 1)
      if strong { shape.strokeBorder(.primary.opacity(0.55), lineWidth: 1) }
    }
  }

  var body: some View {
    Group {
      if input { layers(in: RoundedRectangle(cornerRadius: 22, style: .continuous)) }
      else { layers(in: Capsule()) }
    }
    .shadow(color: enabled && !grouped && !input ? (fill ?? .black).opacity(fill == nil ? 0.055 : 0.20) : .clear,
      radius: pressed ? 2 : fill == nil ? 5 : 8, y: pressed ? 1 : fill == nil ? 2 : 4)
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }
}

/// Read the first contact without ever claiming the gesture. Button and ScrollView
/// keep their native cancellation, focus, keyboard and accessibility handling.
@available(iOS 18, *)
private struct FCContact: UIGestureRecognizerRepresentable {
  final class Reader: UIGestureRecognizer {
    var sample: (() -> Void)?
    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
      sample?()
      state = .failed
    }
  }

  var onContact: (CGPoint) -> Void

  func makeUIGestureRecognizer(context: Context) -> Reader {
    let reader = Reader()
    reader.cancelsTouchesInView = false
    reader.delaysTouchesEnded = false
    updateUIGestureRecognizer(reader, context: context)
    return reader
  }

  func updateUIGestureRecognizer(_ reader: Reader, context: Context) {
    reader.sample = { [converter = context.converter] in onContact(converter.location(in: .local)) }
  }
}

private struct FCPressSurface: ViewModifier {
  let prominent: Bool
  let tint: Color
  let pressed: Bool
  let sweep: Bool
  @Environment(\.accessibilityReduceMotion) private var reduce
  @Environment(\.accessibilityReduceTransparency) private var opaque
  @Environment(\.colorSchemeContrast) private var contrast
  @Environment(\.isEnabled) private var enabled
  @State private var touch: CGPoint?

  @ViewBuilder func body(content: Content) -> some View {
    let surface = FCGlassSurface(fill: prominent ? Color.fast : nil, tint: tint,
      pressed: pressed, sweep: sweep)
    if prominent && enabled && !reduce && !opaque && contrast != .increased &&
      !ProcessInfo.processInfo.isLowPowerModeEnabled {
      let illuminated = content.background {
        surface.overlay {
          GeometryReader { bounds in
            let origin = touch ?? CGPoint(x: bounds.size.width / 2, y: bounds.size.height / 2)
            let radius = max(48, bounds.size.height * 1.4)
            RadialGradient(colors: [.white.opacity(0.18), .clear],
              center: .center, startRadius: 0, endRadius: radius)
              .frame(width: radius * 2, height: radius * 2)
              .position(origin)
          }
          .clipShape(Capsule()).allowsHitTesting(false)
          .opacity(pressed ? 1 : 0)
        }
      }
      if #available(iOS 18, *) {
        illuminated.gesture(FCContact { touch = $0 })
          .onValueChange(pressed) { _, down in if !down { touch = nil } }
      } else {
        illuminated
      }
    } else {
      content.background(surface)
    }
  }
}

struct FCGlassPress: ButtonStyle {
  var prominent = false
  var staffAction = false
  var tint: Color = .clear
  var sweep = false
  @Environment(\.accessibilityReduceMotion) private var reduce
  @Environment(\.isEnabled) private var enabled

  func makeBody(configuration: Configuration) -> some View {
    let pressed = enabled && configuration.isPressed
    configuration.label
      .padding(.horizontal, staffAction ? 12 : 0)
      .frame(minHeight: staffAction ? (prominent ? 52 : 34) : nil)
      .modifier(FCPressSurface(prominent: prominent, tint: tint, pressed: pressed, sweep: sweep))
      .frame(minWidth: 44, minHeight: 44)
      .contentShape(Rectangle())
      .opacity(staffAction && !enabled ? 0.48 : 1)
      .brightness(pressed ? 0.045 : 0)
      .scaleEffect(pressed && !reduce ? 1.025 : 1)
      .animation(reduce ? nil : .spring(response: 0.26, dampingFraction: 0.78), value: pressed)
  }
}
#endif
