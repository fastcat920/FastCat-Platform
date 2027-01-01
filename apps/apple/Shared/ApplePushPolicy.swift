import Foundation

// The OS permission and FastCat's explicit per-installation switch are
// independent. A previous "off" must survive relaunches and account changes.
enum ApplePushPolicy {
  static func shouldAsk(enabled: Bool?, active: Bool, undetermined: Bool) -> Bool {
    active && enabled == nil && undetermined
  }

  enum Route: Equatable {
    case unavailable, mismatched, generic, preview
  }

  static func route(_ status: Value, bundle: String) -> Route {
    guard status["configured"]["apns"].flag else { return .unavailable }
    let topic = status["apns_topic"].string
    guard topic.isEmpty || topic == bundle else { return .mismatched }
    return status["chat_preview_supported"].flag ? .preview : .generic
  }

  // A delayed or failed APNs callback must not cost the device an hour of alerts.
  static func requestDue(last: Date?, token: String, now: Date) -> Bool {
    guard let last else { return true }
    let age = now.timeIntervalSince(last)
    return age < 0 || age >= (token.isEmpty ? 30 : 3600)
  }
}
