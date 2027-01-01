import Foundation

/// The page index stays unbounded, so the last page can slide to the first
/// without rewinding across all of the intervening pages.
enum BulletinMotion {
  static func isHorizontal(_ delta: CGSize) -> Bool {
    abs(delta.width) > abs(delta.height) * 2
  }

  static func step(_ delta: CGSize) -> Int {
    guard isHorizontal(delta), abs(delta.width) >= 30 else { return 0 }
    return delta.width < 0 ? 1 : -1
  }

  static func index(_ page: Int, count: Int) -> Int {
    guard count > 0 else { return 0 }
    return (page % count + count) % count
  }

  static func progress(page: Int, drag: CGFloat, stride: CGFloat) -> CGFloat {
    let fraction = stride > 0 ? min(1, max(-1, drag / stride)) : 0
    return CGFloat(page) - fraction
  }

  static func weight(page: Int, count: Int, progress: CGFloat) -> CGFloat {
    guard count > 1 else { return 1 }
    let lower = Int(floor(progress))
    let fraction = progress - CGFloat(lower)
    if page == index(lower, count: count) { return 1 - fraction }
    if page == index(lower + 1, count: count) { return fraction }
    return 0
  }
}

/// Passive tab changes share an in-flight or recently completed overview.
/// Explicit refreshes still issue a new request, whose result takes precedence.
struct OverviewRefresh {
  private var latest = 0
  private var pending = false
  private var fetchedAt: TimeInterval?

  func needsRefresh(now: TimeInterval, foreground: Bool = false) -> Bool {
    // Foreground events bypass the tab cooldown, but must not supersede
    // a sign-in or purchase whose caller is waiting for its new snapshot.
    guard !pending else { return false }
    guard !foreground, let fetchedAt else { return true }
    return now < fetchedAt || now - fetchedAt >= 15
  }

  mutating func begin() -> Int {
    latest += 1
    pending = true
    return latest
  }

  mutating func complete(_ id: Int, success: Bool, now: TimeInterval) -> Bool {
    guard id == latest, pending else { return false }
    pending = false
    fetchedAt = success ? now : nil
    return true
  }
}
