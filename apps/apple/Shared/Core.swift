import Foundation

private func signMessage(
  _ address: UInt, _ data: UnsafePointer<UInt8>?, _ count: Int32,
  _ output: UnsafeMutablePointer<UInt8>?, _ capacity: Int32
) -> Int32 {
  guard let data, count > 0, count < 65536, let output,
    let ptr = UnsafeRawPointer(bitPattern: address)
  else { return 0 }
  let identity = Unmanaged<Identity>.fromOpaque(ptr).takeUnretainedValue()
  guard let proof = try? identity.sign(Data(bytes: data, count: Int(count))),
    proof.count <= Int(capacity)
  else { return 0 }
  proof.copyBytes(to: output, count: proof.count)
  return Int32(proof.count)
}

// A stable C handle is immutable. The Go engine serializes all calls and the
// packet queue allows read/write and shutdown on separate threads.
final class Link: Sendable {
  private let identity: Identity
  private let handle: UInt
  // A late extension heartbeat must never overwrite the app's envelope, or
  // restore its logged-out session. Each process writes a separate item.
  private let ownCache: String
  private let peerCache: String?
  private let ownsSession: Bool
  private let persisted = Locked(Int64(0))
  let local: Bool
  init(create: Bool) throws {
    guard let resource = Bundle.main.url(forResource: "client", withExtension: "json") else {
      throw Failure("configuration")
    }
    var config = try JSONDecoder().decode(Fields.self, from: Data(contentsOf: resource))
    #if FCP_DESK
      config["name"] = "FastCat Desk"
      config["desk"] = true
    #else
      config["desk"] = false
      #if os(macOS)
        config["name"] = "macOS"
      #elseif os(tvOS)
        config["name"] = "tvOS"
      #else
        config["name"] = "iOS"
      #endif
    #endif
    local = config["test_target"] != nil
    #if !DEBUG
      guard !local, config["base"] == nil, config["root"] == nil else {
        throw Failure("configuration")
      }
    #endif
    guard config["oss"] != nil,
      let version = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String,
      let number = Bundle.main.infoDictionary?["CFBundleVersion"] as? String,
      let build = Int(number)
    else { throw Failure("configuration") }
    #if os(macOS)
      let platform = "macos"
    #elseif os(tvOS)
      let platform = "tvos"
    #else
      let platform = "ios"
    #endif
    // Only the app writes reminder state. Store builds never download packages here.
    if create, let cache = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first {
      config["update_dir"] = .string(
        cache.appendingPathComponent("FastCat/updates", isDirectory: true).path)
    }
    config["target"] = .object([
      "version": .string(version), "build": .number(build), "platform": .string(platform),
    ])
    #if FCP_MAC_TUNNEL
      config["system_tunnel"] = true
    #endif
    let app = "public-config-v1"
    ownsSession = create
    #if (os(macOS) && !FCP_MAC_TUNNEL) || FCP_DESK
      ownCache = app
      peerCache = nil
    #else
      let tunnel = "public-config-tunnel-v1"
      ownCache = create ? app : tunnel
      peerCache = create ? tunnel : app
    #endif
    if let peerCache, let cache = try Vault.read(peerCache) {
      config["peer_cache"] = .string(String(decoding: cache, as: UTF8.self))
    }
    if let cache = try Vault.read(ownCache) {
      config["remote_cache"] = .string(String(decoding: cache, as: UTF8.self))
    }
    let settings = String(decoding: try JSONEncoder().encode(config), as: UTF8.self)
    let key = try Identity(create: create)
    identity = key
    let raw = String(decoding: try Vault.read("session-v1") ?? Data(), as: UTF8.self)
    let der = key.publicKey
    let ref = UInt(bitPattern: Unmanaged.passUnretained(key).toOpaque())
    let id = der.withUnsafeBytes { ptr in
      FCNew(
        settings, raw, ptr.bindMemory(to: UInt8.self).baseAddress, Int32(der.count), ref,
        signMessage)
    }
    guard id != 0 else { throw Failure("configuration") }
    handle = id
  }
  deinit { FCClose(handle) }
  func stop() { FCStop(handle) }
  func chatSignal(_ op: String) -> Bool {
    guard let raw = FCInvoke(handle, op, "{}") else { return false }
    defer { free(raw) }
    return String(cString: raw) == "true"
  }
  func send(_ data: Data) {
    data.withUnsafeBytes { p in
      _ = FCWrite(handle, p.bindMemory(to: UInt8.self).baseAddress, Int32(p.count))
    }
  }
  // Keep the empty read's storage on the packet queue. On success transfer
  // ownership to the caller before the next read can modify the buffer.
  func read(spare: inout Data, wait: Bool = true) -> Data? {
    if spare.count != 1400 { spare = Data(count: 1400) }
    let n = spare.withUnsafeMutableBytes { p in
      let address = p.bindMemory(to: UInt8.self).baseAddress
      return wait ? FCRead(handle, address, 1400) : FCTryRead(handle, address, 1400)
    }
    if n <= 0 { return nil }
    var packet = Data()
    swap(&packet, &spare)
    packet.count = Int(n)
    return packet
  }
  private static func encode(_ data: Fields) throws -> Data {
    let encoder = JSONEncoder()
    encoder.outputFormatting = .withoutEscapingSlashes
    return try encoder.encode(data)
  }
  func run(_ op: String, _ args: Fields = [:]) throws -> Value {
    let sync = ["status", "remote", "foreground", "connect", "health", "networkSync", "login"].contains(op)
    if sync, let peerCache, let cached = try Vault.read(peerCache) {
      FCObserveRemote(handle, String(decoding: cached, as: UTF8.self))
    }
    let body = String(decoding: try Self.encode(args), as: UTF8.self)
    guard let response = FCInvoke(handle, op, body) else { throw Failure("unavailable") }
    defer { free(response) }
    // An ordinary API request can be the first operation after an OSS change.
    try persisted.withLock { saved in
      let revision = FCRevision(handle)
      guard revision > 0, saved != revision else { return }
      guard let cached = FCRemote(handle) else { throw Failure("storage") }
      defer { free(cached) }
      let envelope = Data(bytes: cached, count: strlen(cached))
      if !envelope.isEmpty, try Vault.read(ownCache) != envelope {
        try Vault.save(ownCache, envelope)
      }
      saved = revision
    }
    if ownsSession {
      guard let saved = FCSession(handle) else { throw Failure("storage") }
      defer { free(saved) }
      let raw = Data(bytes: saved, count: strlen(saved))
      if try Vault.read("session-v1") ?? Data() != raw { try Vault.save("session-v1", raw) }
    }
    let v = try JSONDecoder().decode(
      Value.self, from: Data(bytes: response, count: strlen(response)))
    if !v["error"].string.isEmpty { throw Failure(v["error"].string) }
    return v
  }
}

actor API {
  func waitForChat(fallback: UInt64) async {
    guard let link, !Task.isCancelled else { return }
    let synced = await withTaskCancellationHandler {
      await withCheckedContinuation { continuation in
        DispatchQueue.global(qos: .utility).async {
          continuation.resume(returning: link.chatSignal("chatWait"))
        }
      }
    } onCancel: {
      _ = link.chatSignal("chatStop")
    }
    if !synced && !Task.isCancelled {
      try? await Task.sleep(nanoseconds: fallback * 1_000_000_000)
    }
  }
  private var link: Link?
  func call(_ op: String, _ data: Fields = [:]) throws -> Value {
    if link == nil { link = try Link(create: true) }
    guard let link else { throw Failure("configuration") }
    return try link.run(op, data)
  }
}
