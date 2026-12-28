#if FCP_SYSTEM_TUNNEL
import Foundation
import SystemExtensions

private final class Signing: NSObject, FCSigning {
  let identity: Identity
  init(identity: Identity) { self.identity = identity }
  func read(_ name: String, reply: @escaping (Data?) -> Void) {
    switch name {
    case "public": reply(identity.publicKey)
    case "session-v1", "public-config-v1": reply(try? Vault.read(name))
    default: reply(nil)
    }
  }
  func sign(_ data: Data, reply: @escaping (Data?) -> Void) {
    reply(data.count > 0 && data.count < 65536 ? try? identity.sign(data) : nil)
  }
}

@MainActor final class MacActivation: NSObject, @preconcurrency OSSystemExtensionRequestDelegate {
  private var waiting: CheckedContinuation<Void, Error>?
  private var connection: NSXPCConnection?
  func close() {
    waiting?.resume(throwing: Failure("unavailable"))
    waiting = nil
    connection?.invalidate()
    connection = nil
  }
  func prepare() async throws -> String {
    guard waiting == nil else { throw Failure("unavailable") }
    try await withCheckedThrowingContinuation { continuation in
      waiting = continuation
      let request = OSSystemExtensionRequest.activationRequest(forExtensionWithIdentifier: Bridge.provider, queue: .main)
      request.delegate = self
      OSSystemExtensionManager.shared.submitRequest(request)
    }
    try Task.checkCancellation()
    close()
    let channel = NSXPCConnection(machServiceName: Bridge.service, options: .privileged)
    guard Bridge.restrict(channel, to: Bridge.provider) else { throw Failure("configuration") }
    channel.remoteObjectInterface = NSXPCInterface(with: FCRegistration.self)
    channel.exportedInterface = NSXPCInterface(with: FCSigning.self)
    channel.exportedObject = Signing(identity: try Identity(create: false))
    connection = channel
    channel.resume()
    let ticket = UUID().uuidString
    let ok = await withCheckedContinuation { (c: CheckedContinuation<Bool, Never>) in
      let pending = Locked<CheckedContinuation<Bool, Never>?>(c)
      let finish: @Sendable (Bool) -> Void = { result in
        let once = pending.withLock { v in defer { v = nil }; return v }
        once?.resume(returning: result)
      }
      let remote = channel.remoteObjectProxyWithErrorHandler { _ in finish(false) } as? FCRegistration
      remote?.register(ticket, reply: finish)
      DispatchQueue.main.asyncAfter(deadline: .now() + 5) { finish(false) }
    }
    guard ok, channel === connection else { close(); throw Failure("unavailable") }
    return ticket
  }
  func requestNeedsUserApproval(_ request: OSSystemExtensionRequest) {
    MacDelegate.member?.message = tr("请在系统设置中允许 FastCat 网络扩展")
  }
  func request(_ request: OSSystemExtensionRequest, actionForReplacingExtension current: OSSystemExtensionProperties, withExtension extensionInfo: OSSystemExtensionProperties) -> OSSystemExtensionRequest.ReplacementAction {
    current.bundleVersion.compare(extensionInfo.bundleVersion, options: .numeric) == .orderedDescending ? .cancel : .replace
  }
  func request(_ request: OSSystemExtensionRequest, didFinishWithResult result: OSSystemExtensionRequest.Result) {
    defer { waiting = nil }
    if result == .completed { waiting?.resume() }
    else { waiting?.resume(throwing: Failure("unavailable")) }
  }
  func request(_ request: OSSystemExtensionRequest, didFailWithError error: Error) {
    waiting?.resume(throwing: error)
    waiting = nil
  }
}
#endif
