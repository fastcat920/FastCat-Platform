import Foundation

/// Synchronous critical sections for the app and Packet Tunnel state. This
/// keeps both callers on the same locking semantics down to iOS 15 / macOS 12.
final class Locked<State: Sendable>: @unchecked Sendable {
  private let lock = NSLock()
  private var state: State

  init(_ initial: State) { state = initial }

  func withLock<Result>(_ work: (inout State) throws -> Result) rethrows -> Result {
    lock.lock()
    defer { lock.unlock() }
    return try work(&state)
  }
}
