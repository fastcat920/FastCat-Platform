import CoreGraphics
import Foundation

/// The chat may receive request metadata before the page containing the
/// explanatory message. A deferred request must be opened manually.
enum ChatAssistancePrompt {
  static func eligible(state: String, current: Bool, sequence: Int, through: Int, active: Bool) -> Bool {
    active && current && state == "pending" && sequence > 0 && sequence <= through
  }
}

/// Keep the measured height of the docked text keyboard, including the home
/// indicator. Both input surfaces live in the same UIKit keyboard window.
struct ChatDock {
  private var windowSize = CGSize.zero
  private var keyboardHeight: CGFloat = 0
  private(set) var emoji = false
  private var handoffHeight: CGFloat?
  private var keyboardLanguage: String?
  private var waitingForCandidates = false
  private static let candidateHeight: ClosedRange<CGFloat> = 1...88

  var needsCandidateRefresh: Bool {
    waitingForCandidates && keyboardLanguage?.hasPrefix("zh") == true
  }

  // Pinyin can expose a shorter keyboard for the first frames before the
  // candidate strip arrives. Keep the transcript and composer together.
  mutating func returnToText(available: CGFloat) {
    guard emoji else { return }
    emoji = false
    handoffHeight = available > 0 && keyboardHeight > 0 ? available : nil
  }

  func contentHeight(_ available: CGFloat) -> CGFloat {
    guard let handoffHeight, Self.candidateHeight.contains(available - handoffHeight) else { return available }
    return handoffHeight
  }

  mutating func finishHandoff() {
    handoffHeight = nil
    waitingForCandidates = false
  }

  mutating func inputModeChanged(to language: String?) {
    if let language, let keyboardLanguage, language != keyboardLanguage { finishHandoff() }
  }

  mutating func measure(_ keyboard: CGRect, in window: CGRect, language: String? = nil) {
    guard !emoji, window.width > 0, window.height > 0 else { return }
    let overlap = window.intersection(keyboard)
    guard !overlap.isNull, overlap.width >= window.width * 0.9,
      overlap.height > 120, abs(overlap.maxY - window.maxY) <= 1
    else { return }
    inputModeChanged(to: language)
    // A candidate strip can arrive well after the normal keyboard animation.
    // Ignore that intermediate frame until the strip returns or the user
    // changes the input mode, drags, resizes the window or dismisses the panel.
    if handoffHeight != nil {
      let delta = keyboardHeight - overlap.height
      if window.size == windowSize && Self.candidateHeight.contains(delta) {
        waitingForCandidates = true
        return
      }
      if waitingForCandidates || window.size != windowSize || abs(delta) >= 1 { finishHandoff() }
    }
    keyboardLanguage = language ?? keyboardLanguage
    windowSize = window.size
    keyboardHeight = overlap.height
  }

  mutating func showEmoji(in window: CGRect, bottomInset: CGFloat,
    replacingTextAt available: CGFloat? = nil
  ) -> CGFloat {
    finishHandoff()
    emoji = true
    if window.size == windowSize && keyboardHeight > 0 {
      // Resigning the text responder can retract the candidate bar before
      // UIKit presents the panel. Hold the same viewport in this direction.
      if let available, available > 0 { handoffHeight = available }
      return keyboardHeight
    }
    // A direct tap on Emoji can precede the first software keyboard in this window.
    return min(window.height * 0.5, 302 + bottomInset)
  }

  mutating func endEditing() {
    emoji = false
    finishHandoff()
  }
}

/// The backend advances a single cursor, so first find the entire unread boundary.
/// Sequence numbers are global. Never use a difference of two sequence numbers as a count.
struct ChatReadWindow: Equatable {
  struct Entry: Equatable {
    let sequence: Int
    let system: Bool
  }

  private(set) var entries: [Entry] = []
  private(set) var seen = 0
  // This is an initial layout choice. It must stay fixed when the user
  // scrolls, when a receipt arrives or when a new message is received.
  private(set) var initiallyAtTail: Bool?
  var opened: Bool { initiallyAtTail != nil }
  private(set) var firstUnread: Int?
  var badge: Int { entries.lazy.filter { !$0.system }.count }

  // A newly mounted stack can briefly report its tail while still resolving the
  // first unread row. A composer resize must not win that initial scroll.
  func mayFollowTail(placed: Bool, atTail: Bool) -> Bool {
    opened && placed && firstUnread == nil && atTail
  }

  mutating func replace(_ incoming: [Entry], through serverCursor: Int) {
    seen = max(seen, serverCursor)
    entries = incoming.filter { $0.sequence > seen }
    if !opened {
      initiallyAtTail = entries.isEmpty
      firstUnread = entries.first?.sequence
    } else if let firstUnread, firstUnread <= seen {
      self.firstUnread = nil
    }
  }

  mutating func reachedInitialPosition(_ range: ChatVisibleRange) {
    if let firstUnread, range.first <= firstUnread, firstUnread <= range.last {
      self.firstUnread = nil
    }
  }

  mutating func confirm(_ sequence: Int) {
    seen = max(seen, sequence)
    entries.removeAll { $0.sequence <= seen }
    if let firstUnread, firstUnread <= seen { self.firstUnread = nil }
  }

  static func needsEarlierPage(unread: Int, loaded: Int, oldest: Int, seen: Int, more: Bool) -> Bool {
    more && unread > loaded && oldest > seen
  }

  /// The button is above the oldest loaded row. Preserve that bubble's
  /// position within the scroll view when the preceding page is inserted.
  static func historyAnchor(_ frame: CGRect, height: CGFloat) -> CGFloat {
    guard height > frame.height else { return 0 }
    return min(1, max(0, frame.minY / (height - frame.height)))
  }

  static func atTail(markerEnd: CGFloat, height: CGFloat) -> Bool {
    height > 0 && markerEnd > 0 && markerEnd <= height + 4
  }

  /// A tall message only has to offer a readable piece. Fully covered rows never count.
  static func readable(_ frame: CGRect, height: CGFloat) -> Bool {
    guard height > 0, frame.height > 0 else { return false }
    let overlap = min(height, frame.maxY) - max(0, frame.minY)
    return overlap >= min(36, min(height, frame.height) * 0.7)
  }

  func receipt(visible: ChatVisibleRange, allowed: Bool) -> Int? {
    guard opened, allowed, visible.last > seen else { return nil }
    // During initial positioning a scroll view can briefly expose the newest row.
    if let firstUnread, visible.first > firstUnread || visible.last < firstUnread { return nil }
    return entries.last { $0.sequence <= visible.last }?.sequence
  }
}

/// Loading older pages and jumping to a quote can briefly put the tail
/// back in view. Only a user's scroll to the bottom abandons the return path.
struct ChatQuotePath {
  private var origins: [Int] = []
  private var manualScroll = false

  var isEmpty: Bool { origins.isEmpty }

  mutating func follow(from origin: Int?, to target: Int) {
    manualScroll = false
    guard let origin, origin > target, origins.last != origin else { return }
    origins.append(origin)
  }

  mutating func popLast() -> Int? {
    manualScroll = false
    return origins.popLast()
  }

  mutating func scrollBegan(atTail: Bool) {
    manualScroll = true
    if atTail { reachedTail() }
  }

  mutating func reachedTail() {
    if manualScroll { removeAll() }
  }

  mutating func removeAll() {
    origins.removeAll()
    manualScroll = false
  }
}

/// Opening at the latest message, explicit jumps, sends and resizes may start a scroll. A
/// lazy stack can revise its heights while scrolling, so a geometry change
/// must never issue a scroll synchronously or restart the correction budget.
struct ChatTailFollow {
  struct Request: Equatable {
    let revision: Int
    let sending: String?
    let animated: Bool
  }

  // Allow one frame, a lazy layout pass and the end of the bubble transition.
  static let correctionDelays: [UInt64] = [16_000_000, 50_000_000, 140_000_000]
  private(set) var active = false
  private var revision = 0
  private var animated = false

  mutating func begin(animated: Bool = false) {
    revision += 1
    active = true
    self.animated = animated
  }

  func request(sending: String?) -> Request? {
    active ? Request(revision: revision, sending: sending, animated: animated) : nil
  }

  mutating func finish(_ request: Request) {
    // Once the sending bubble is replaced, its final height gets one new
    // pass. There is no polling while we wait for the server.
    if request.revision == revision && request.sending == nil { stop() }
  }

  mutating func stop() { active = false }
}

struct ChatVisibleRange: Equatable, Sendable {
  var first = Int.max
  var last = 0

  mutating func include(_ range: ChatVisibleRange) {
    first = min(first, range.first)
    last = max(last, range.last)
  }
}

#if os(iOS)
  import SwiftUI

  // The lazy stack doesn't instantiate its final marker when reading history.
  // Losing it must also clear the visible state.
  struct ChatTailInView: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) {
      value = nextValue() || value
    }
  }

  struct ChatRowsInView: PreferenceKey {
    static let defaultValue = ChatVisibleRange()
    static func reduce(value: inout ChatVisibleRange, nextValue: () -> ChatVisibleRange) {
      value.include(nextValue())
    }
  }

  struct ChatPhotoCover: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) {
      value = value || nextValue()
    }
  }
#endif

/// Horizontal reply intent is independent of vertical scrolling. Latch the
/// haptic, but re-evaluate the final translation before accepting a reply.
struct ChatReplyDrag: Equatable {
  var distance: CGFloat = 0
  var crossed = false

  static func threshold(outgoing: Bool) -> CGFloat { outgoing ? 60 : 45 }

  static func isLeftward(_ delta: CGSize) -> Bool {
    delta.width < 0 && abs(delta.height) < -delta.width * 0.45
  }

  mutating func update(_ delta: CGSize, outgoing: Bool) {
    guard Self.isLeftward(delta) else { distance = 0; return }
    let pull = -delta.width
    let trigger = Self.threshold(outgoing: outgoing)
    if pull >= trigger { crossed = true }
    let extra = max(0, pull - trigger)
    distance = min(pull, trigger + 100 * extra / (250 + extra))
  }

  static func accepts(_ delta: CGSize, outgoing: Bool) -> Bool {
    isLeftward(delta) && -delta.width >= threshold(outgoing: outgoing)
  }
}
