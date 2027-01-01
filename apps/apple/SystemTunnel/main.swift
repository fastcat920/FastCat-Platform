import Foundation
import XPC
import NetworkExtension

final class SystemSession: @unchecked Sendable {
  static let shared = SystemSession()
  private struct State: @unchecked Sendable {
    var pending: [String:TunnelChannel] = [:]
    var current: TunnelChannel?
    var stop: (@Sendable () -> Void)?
    var cache: Data?
  }
  private let state = Locked(State())
  func accept(_ peer: xpc_connection_t) {
    guard let channel = TunnelChannel(peer, expecting: Bridge.app) else { return }
    channel.start(onClose: { [self] channel in
      let stop = state.withLock { s -> (@Sendable () -> Void)? in
        s.pending = s.pending.filter { $0.value !== channel }
        guard s.current === channel else { return nil }
        defer { s.current = nil; s.stop = nil; s.cache = nil }
        return s.stop
      }
      stop?()
    }) { [self] channel, op, data in
      guard op == "register", data.count == 36 else { return nil }
      let ticket = String(decoding: data, as: UTF8.self)
      guard UUID(uuidString: ticket) != nil else { return nil }
      return state.withLock { s in
        guard s.pending.count < 16, s.pending[ticket] == nil, s.current !== channel,
              !s.pending.values.contains(where: { $0 === channel }) else { return nil }
        s.pending[ticket] = channel
        return Data([1])
      }
    }
  }
  func begin(_ ticket: String, stop: @escaping @Sendable () -> Void) throws {
    try state.withLock { s in
      guard s.current == nil, let channel = s.pending.removeValue(forKey: ticket) else { throw Failure("storage") }
      s.current = channel
      s.stop = stop
    }
  }
  func end() {
    let old = state.withLock { s in
      defer { s.current = nil; s.stop = nil; s.cache = nil }
      return s.current
    }
    old?.invalidate()
  }
  func cache(_ data: Data) { state.withLock { $0.cache = data } }
  func read(_ name: String) throws -> Data? {
    if name == "public-config-tunnel-v1" { return state.withLock { $0.cache } }
    return try ask("read", Data(name.utf8))
  }
  func ask(_ op: String, _ input: Data) throws -> Data? {
    guard let c = state.withLock({ $0.current }) else { throw Failure("storage") }
    let done = DispatchSemaphore(value: 0)
    let value = Locked<Data?>(nil)
    c.request(op, input) { data in value.withLock { $0 = data }; done.signal() }
    guard done.wait(timeout: .now() + 5) == .success else { throw Failure("timeout") }
    return value.withLock { $0 }
  }
}

enum Vault {
  static func read(_ name: String) throws -> Data? { try SystemSession.shared.read(name) }
  static func save(_ name: String, _ data: Data) throws {
    guard name == "public-config-tunnel-v1" else { throw Failure("storage") }
    SystemSession.shared.cache(data)
  }
}
final class Identity: Sendable {
  let publicKey: Data
  init(create: Bool) throws {
    guard !create, let key = try Vault.read("public") else { throw Failure("storage") }
    publicKey = key
  }
  func sign(_ data: Data) throws -> Data {
    guard let proof = try SystemSession.shared.ask("sign", data) else { throw Failure("storage") }
    return proof
  }
}
let listener = xpc_connection_create_mach_service(Bridge.service, nil, UInt64(XPC_CONNECTION_MACH_SERVICE_LISTENER))
xpc_connection_set_event_handler(listener) { peer in
  if xpc_get_type(peer) == XPC_TYPE_CONNECTION { SystemSession.shared.accept(peer) }
}
xpc_connection_resume(listener)
NEProvider.startSystemExtensionMode()
dispatchMain()
