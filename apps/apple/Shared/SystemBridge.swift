#if FCP_SYSTEM_TUNNEL
import Foundation
import XPC

enum Bridge {
  static let app = "com.fastcat.app"
  static let provider = app + ".PacketTunnel"
  static let team = Bundle.main.object(forInfoDictionaryKey: "FCPTeam") as? String ?? ""
  static let service = team + "." + provider
}

// Both endpoints enforce the peer requirement before activation. Only requests
// for the current session traverse XPC. Private signing keys stay in the host.
final class TunnelChannel: @unchecked Sendable {
  private let peer: xpc_connection_t
  init?(_ peer: xpc_connection_t, expecting identifier: String) {
    self.peer = peer
    let team = Bridge.team
    guard team.count == 10, team.allSatisfy({ $0.isLetter || $0.isNumber }) else { return nil }
    let requirement = "anchor apple generic and identifier \"\(identifier)\" and certificate leaf[subject.OU] = \"\(team)\""
    guard xpc_connection_set_peer_code_signing_requirement(peer, requirement) == 0 else { return nil }
  }
  func invalidate() { xpc_connection_cancel(peer) }

  private static func data(_ event: xpc_object_t) -> Data? {
    guard xpc_get_type(event) == XPC_TYPE_DICTIONARY else { return nil }
    var count = 0
    guard let bytes = xpc_dictionary_get_data(event, "data", &count) else { return nil }
    return Data(bytes: bytes, count: count)
  }
  func start(onClose: @escaping @Sendable (TunnelChannel) -> Void,
             handle: @escaping @Sendable (TunnelChannel, String, Data) -> Data?) {
    xpc_connection_set_event_handler(peer) { [self] event in
      if xpc_get_type(event) == XPC_TYPE_ERROR {
        invalidate()
        onClose(self)
        return
      }
      guard let input = Self.data(event), let op = xpc_dictionary_get_string(event, "op"),
            let response = xpc_dictionary_create_reply(event) else { return }
      if let output = handle(self, String(cString: op), input) {
        output.withUnsafeBytes { xpc_dictionary_set_data(response, "data", $0.baseAddress, $0.count) }
      }
      xpc_connection_send_message(peer, response)
    }
    xpc_connection_resume(peer)
  }
  func request(_ op: String, _ data: Data, reply: @escaping @Sendable (Data?) -> Void) {
    let message = xpc_dictionary_create(nil, nil, 0)
    xpc_dictionary_set_string(message, "op", op)
    data.withUnsafeBytes { xpc_dictionary_set_data(message, "data", $0.baseAddress, $0.count) }
    xpc_connection_send_message_with_reply(peer, message, nil) { reply(Self.data($0)) }
  }
}
#endif
