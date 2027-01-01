#if os(iOS)
import SwiftUI
import UIKit

struct ChatReplySwipe: ViewModifier {
  let outgoing: Bool
  let enabled: Bool
  let reply: () -> Void
  @Environment(\.accessibilityReduceMotion) private var reduce
  @GestureState(resetTransaction: Transaction(animation: .spring(response: 0.23, dampingFraction: 0.85)))
  private var legacyPull = ChatReplyDrag()
  @State private var panPull = ChatReplyDrag()
  private var pull: ChatReplyDrag {
    if #available(iOS 18, *) { return panPull }
    return legacyPull
  }

  func body(content: Content) -> some View {
    let fraction = min(1, pull.distance / ChatReplyDrag.threshold(outgoing: outgoing))
    let bubble = content
      .offset(x: reduce ? 0 : -pull.distance)
      .background(alignment: .trailing) {
        if fraction > 0 {
          Image(systemName: "arrowshape.turn.up.left.fill")
            .font(.body).foregroundStyle(fraction >= 1 ? Color.white : .fast)
            .frame(width: 32, height: 32).background(Color.fast.opacity(fraction >= 1 ? 1 : 0.12), in: Circle())
            .scaleEffect(reduce ? 1 : 0.6 + 0.4 * fraction)
            .opacity(fraction)
            .allowsHitTesting(false).accessibilityHidden(true)
        }
      }
      .onValueChange(pull.crossed) { _, crossed in
        if crossed { UISelectionFeedbackGenerator().selectionChanged() }
      }

    if #available(iOS 18, *) {
      bubble.gesture(FCHorizontalPan(enabled: enabled, accepts: ChatReplyDrag.isLeftward) { delta in
        panPull.update(delta, outgoing: outgoing)
      } finished: { delta in
        withAnimation(reduce ? nil : .spring(response: 0.23, dampingFraction: 0.85)) {
          panPull = ChatReplyDrag()
        }
        if enabled, let delta, ChatReplyDrag.accepts(delta, outgoing: outgoing) { reply() }
      })
    } else {
      bubble.simultaneousGesture(
        DragGesture(minimumDistance: 24, coordinateSpace: .global)
          .updating($legacyPull) { drag, state, transaction in
            guard enabled else { return }
            transaction.animation = nil
            state.update(drag.translation, outgoing: outgoing)
          }
          .onEnded { drag in
            if enabled && ChatReplyDrag.accepts(drag.translation, outgoing: outgoing) { reply() }
          }
      )
    }
  }
}

/// Measure the original SwiftUI text and a hidden candidate with the whole
/// footer appended. The displayed body never contains a breakable timestamp.
@available(iOS 16, *)
struct ChatTrailingLayout: Layout {
  private let gap: CGFloat = 6

  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    let body = subviews[0].sizeThatFits(.init(width: proposal.width, height: nil))
    let stamp = subviews[1].sizeThatFits(.unspecified)
    let inlineWidth = body.width + gap + stamp.width
    guard let width = proposal.width, inlineWidth > width else {
      return CGSize(width: inlineWidth, height: max(body.height, stamp.height))
    }
    let measured = subviews[2].sizeThatFits(.init(width: width, height: nil))
    let separate = measured.height > body.height + 0.5
    return CGSize(width: max(width, stamp.width), height: body.height + (separate ? stamp.height + 2 : 0))
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    let body = ProposedViewSize(width: bounds.width, height: nil)
    subviews[0].place(at: bounds.origin, anchor: .topLeading, proposal: body)
    subviews[1].place(at: CGPoint(x: bounds.maxX, y: bounds.maxY), anchor: .bottomTrailing, proposal: .unspecified)
    subviews[2].place(at: bounds.origin, anchor: .topLeading, proposal: body)
  }
}
#endif
