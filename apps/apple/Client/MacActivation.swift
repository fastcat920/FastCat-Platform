#if FCP_SYSTEM_TUNNEL
import Foundation
import SystemExtensions

import XPC

@MainActor final class MacActivation: NSObject, @preconcurrency OSSystemExtensionRequestDelegate {
  private var waiting: CheckedContinuation<Void, Error>?
  private var connection: TunnelChannel?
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
    let identity = try Identity(create: false)
    let peer = xpc_connection_create_mach_service(Bridge.service, nil, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED))
    guard let channel = TunnelChannel(peer, expecting: Bridge.provider) else { throw Failure("configuration") }
    connection = channel
    channel.start(onClose: { _ in }) { _, op, data in
      switch op {
      case "read":
        let name = String(decoding: data, as: UTF8.self)
        switch name {
        case "public": return identity.publicKey
        case "session-v1", "public-config-v1": return try? Vault.read(name)
        default: return nil
        }
      case "sign": return !data.isEmpty && data.count < 65536 ? try? identity.sign(data) : nil
      default: return nil
      }
    }
    let ticket = UUID().uuidString
    let ok = await withCheckedContinuation { (c: CheckedContinuation<Bool, Never>) in
      let pending = Locked<CheckedContinuation<Bool, Never>?>(c)
      let finish: @Sendable (Bool) -> Void = { result in
        let once = pending.withLock { v in defer { v = nil }; return v }
        once?.resume(returning: result)
      }
      channel.request("register", Data(ticket.utf8)) { finish($0 == Data([1])) }
      DispatchQueue.main.asyncAfter(deadline: .now() + 5) { finish(false) }
    }
    guard ok, channel === connection else { close(); throw Failure("unavailable") }
    return ticket
  }
  func requestNeedsUserApproval(_ request: OSSystemExtensionRequest) {
    MacDelegate.member?.message = tr("请在系统设置中允许快猫网络扩展")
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
