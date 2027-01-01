#if os(iOS) || os(macOS)
import SwiftUI

struct PowerPress: ButtonStyle {
  @Environment(\.accessibilityReduceMotion) private var reduce
  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .scaleEffect(configuration.isPressed && !reduce ? 0.95 : 1)
      .opacity(configuration.isPressed ? 0.85 : 1)
      .animation(reduce ? nil : .easeOut(duration: configuration.isPressed ? 0.1 : 0.2), value: configuration.isPressed)
  }
}

#endif

import SwiftUI
#if os(tvOS)
  import UIKit
#endif
extension View {
  @ViewBuilder func changingNumber(_ number: Int) -> some View {
    #if os(iOS)
      if #available(iOS 17, *) {
        modifier(NumberMotion(number: number))
      } else { self }
    #else
      self
    #endif
  }
}
#if os(iOS)
@available(iOS 17, *)
private struct NumberMotion: ViewModifier {
  @Environment(\.accessibilityReduceMotion) private var reduce
  let number: Int
  func body(content: Content) -> some View {
    content.contentTransition(.numericText(value: Double(number)))
      .animation(reduce ? nil : .easeOut(duration: 0.2), value: number)
  }
}
#endif

#if os(iOS)
@MainActor enum Feedback {
  static func select() { UISelectionFeedbackGenerator().selectionChanged() }
  static func press() { UIImpactFeedbackGenerator(style: .light).impactOccurred() }
  static func result(_ kind: UINotificationFeedbackGenerator.FeedbackType) {
    UINotificationFeedbackGenerator().notificationOccurred(kind)
  }
}

#endif

#if os(macOS)
  import AppKit
#endif

// A window owns one feedback slot. Never broadcast copied values between windows.
@MainActor
final class MemberFeedback: ObservableObject {
  struct Message: Equatable {
    let text: String
    let error: Bool
  }
  @Published private(set) var current: Message?
  private var dismissal: Task<Void, Never>?

  func clear() {
    dismissal?.cancel()
    dismissal = nil
    if current != nil { current = nil }
  }

  func show(_ text: String, error: Bool = false) {
    guard !text.isEmpty else { return }
    dismissal?.cancel()
    let item = Message(text: text, error: error)
    if current != item {
      current = item
      #if os(iOS) || os(tvOS)
        UIAccessibility.post(notification: .announcement, argument: text)
      #elseif os(macOS)
        if let window = NSApp.keyWindow {
          NSAccessibility.post(element: window, notification: .announcementRequested,
            userInfo: [.announcement: text, .priority: NSAccessibilityPriorityLevel.medium.rawValue])
        }
      #endif
    }
    let delay = error ? FCInteraction.errorMs : FCInteraction.toastMs
    dismissal = Task { [weak self] in
      do { try await Task.sleep(nanoseconds: UInt64(delay) * 1_000_000) } catch { return }
      if !Task.isCancelled { self?.current = nil }
    }
  }

  #if !os(tvOS)
    func copy(_ text: String, confirmation: String = FCInteraction.copied) {
      guard !text.isEmpty else { return }
      #if os(macOS)
        NSPasteboard.general.clearContents()
        guard NSPasteboard.general.setString(text, forType: .string) else {
          show(tr(FCInteraction.failed), error: true)
          return
        }
      #else
        UIPasteboard.general.string = text
        Feedback.result(.success)
      #endif
      show(tr(confirmation))
    }
  #endif
}

struct MemberFeedbackLayer: ViewModifier {
  @ObservedObject var feedback: MemberFeedback
  @Environment(\.accessibilityReduceMotion) private var reduce
  var enabled = true

  func body(content: Content) -> some View {
    content.overlay(alignment: .bottom) {
      if enabled, let item = feedback.current {
        Label(item.text, systemImage: item.error ? "exclamationmark.circle.fill" : "checkmark.circle.fill")
          .font(.callout.weight(.medium))
          .multilineTextAlignment(.center)
          .padding(.horizontal, 18).padding(.vertical, 12)
          .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
          .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).stroke(.secondary.opacity(0.18)))
          .shadow(color: .black.opacity(0.09), radius: 9, y: 3)
          .padding(.horizontal, 16)
          .padding(.bottom, FCLayout.action + 24)
          .allowsHitTesting(false)
          .accessibilityElement(children: .ignore)
          .accessibilityLabel(item.text)
          .accessibilityIdentifier("client.feedback")
          .transition(reduce ? .identity : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .animation(reduce ? nil : .easeOut(duration: Double(FCInteraction.feedbackMs) / 1000),
               value: feedback.current != nil)
  }
}

struct LoadingRows: View {
  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      ForEach([0.75, 1.0, 0.55], id: \.self) { width in
        GeometryReader { proxy in
          Capsule().fill(.secondary.opacity(0.14)).frame(width: proxy.size.width * width)
        }.frame(height: 12)
      }
    }.padding(.vertical, 8).accessibilityElement(children: .ignore)
      .accessibilityLabel(tr("加载中"))
  }
}

#if os(iOS) && !FCP_DESK
extension View {
  @ViewBuilder func previewMenu<M: View, P: View>(
    @ViewBuilder actions: () -> M, @ViewBuilder preview: () -> P
  ) -> some View {
    if #available(iOS 16, *) {
      contextMenu(menuItems: actions, preview: preview)
    } else {
      contextMenu(menuItems: actions)
    }
  }
}
#endif
