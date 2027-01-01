#if os(iOS)
import SwiftUI
import UIKit

// Reject vertical drags before the recognizer starts. Ignoring a vertical
// translation after DragGesture begins can still block the parent ScrollView.
@available(iOS 18, *)
struct FCHorizontalPan: UIGestureRecognizerRepresentable {
  let enabled: Bool
  let accepts: (CGSize) -> Bool
  let changed: (CGSize) -> Void
  let finished: (CGSize?) -> Void

  final class Coordinator: NSObject, UIGestureRecognizerDelegate {
    var accepts: (CGSize) -> Bool

    init(accepts: @escaping (CGSize) -> Bool) { self.accepts = accepts }

    func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
      guard let pan = gestureRecognizer as? UIPanGestureRecognizer else { return false }
      let delta = pan.translation(in: nil)
      return accepts(CGSize(width: delta.x, height: delta.y))
    }
  }

  func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator(accepts: accepts) }

  func makeUIGestureRecognizer(context: Context) -> UIPanGestureRecognizer {
    let pan = UIPanGestureRecognizer()
    pan.delegate = context.coordinator
    pan.maximumNumberOfTouches = 1
    pan.isEnabled = enabled
    return pan
  }

  func updateUIGestureRecognizer(_ pan: UIPanGestureRecognizer, context: Context) {
    context.coordinator.accepts = accepts
    if pan.isEnabled != enabled { pan.isEnabled = enabled }
  }

  func handleUIGestureRecognizerAction(_ pan: UIPanGestureRecognizer, context: Context) {
    let delta = pan.translation(in: nil)
    let travel = CGSize(width: delta.x, height: delta.y)
    switch pan.state {
    case .began, .changed: changed(travel)
    case .ended: finished(travel)
    case .cancelled, .failed: finished(nil)
    default: break
    }
  }
}
#endif
