import Foundation
import NetworkExtension

final class SystemSession: NSObject, NSXPCListenerDelegate, FCRegistration, @unchecked Sendable {
  static let shared = SystemSession()
  private struct State: @unchecked Sendable {
    var pending: [String:NSXPCConnection] = [:]
    var current: NSXPCConnection?
    var stop: (@Sendable () -> Void)?
    var cache: Data?
  }
  private let state = Locked(State())
  func listener(_ listener: NSXPCListener, shouldAcceptNewConnection channel: NSXPCConnection) -> Bool {
    guard Bridge.restrict(channel, to: Bridge.app) else { return false }
    channel.remoteObjectInterface = NSXPCInterface(with: FCSigning.self)
    channel.exportedInterface = NSXPCInterface(with: FCRegistration.self)
    channel.exportedObject = self
    channel.interruptionHandler = { [weak channel] in channel?.invalidate() }
    channel.invalidationHandler = { [weak channel, weak self] in
      guard let channel, let self else { return }
      let stop = state.withLock { s -> (@Sendable () -> Void)? in
        s.pending = s.pending.filter { $0.value !== channel }
        guard s.current === channel else { return nil }
        defer { s.current = nil; s.stop = nil; s.cache = nil }
        return s.stop
      }
      stop?()
    }
    channel.resume()
    return true
  }
  func register(_ ticket: String, reply: @escaping (Bool) -> Void) {
    guard UUID(uuidString: ticket) != nil, let channel = NSXPCConnection.current() else { reply(false); return }
    reply(state.withLock { s in
      guard s.pending.count < 16, s.pending[ticket] == nil else { return false }
      s.pending[ticket] = channel
      return true
    })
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
    return try ask { $0.read(name, reply: $1) }
  }
  func ask(_ body: (FCSigning, @escaping @Sendable (Data?) -> Void) -> Void) throws -> Data? {
    guard let c = state.withLock({ $0.current }) else { throw Failure("storage") }
    let done = DispatchSemaphore(value: 0)
    let value = Locked<Data?>(nil)
    guard let remote = c.remoteObjectProxyWithErrorHandler({ _ in done.signal() }) as? FCSigning else { throw Failure("storage") }
    body(remote) { data in value.withLock { $0 = data }; done.signal() }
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
    guard let proof = try SystemSession.shared.ask({ $0.sign(data, reply: $1) }) else { throw Failure("storage") }
    return proof
  }
}
let listener = NSXPCListener(machServiceName: Bridge.service)
listener.delegate = SystemSession.shared
listener.resume()
NEProvider.startSystemExtensionMode()
dispatchMain()
