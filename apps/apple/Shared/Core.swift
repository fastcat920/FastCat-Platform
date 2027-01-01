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
    #if !FCP_DESK
      let manager = FileManager.default
      var storage = manager.urls(for: .cachesDirectory, in: .userDomainMask).first
      if create, let storage {
        // Conversations are private to the app, never the VPN app group.
        config["chat_dir"] = .string(storage.appendingPathComponent("FastCat/member-chat", isDirectory: true).path)
      }
      #if !os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL
        #if FCP_SYSTEM_TUNNEL || os(tvOS)
          let rulesGroup = "group.com.fastcat.app"
        #else
          let rulesGroup = "group.com.fastcat.platform.rules"
        #endif
        if let shared = manager.containerURL(
          forSecurityApplicationGroupIdentifier: rulesGroup
        ) {
          storage = shared.appendingPathComponent("Library/Caches", isDirectory: true)
        }
      #endif
      if let storage {
        config["rule_dir"] = .string(storage.appendingPathComponent("FastCat/rules", isDirectory: true).path)
      }
    #endif
    // Only the app writes reminder state. Store builds never download packages here.
    if create, let cache = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first {
      config["update_dir"] = .string(
        cache.appendingPathComponent("FastCat/updates", isDirectory: true).path)
    }
    let os = ProcessInfo.processInfo.operatingSystemVersion
    config["os_version"] = .string("\(os.majorVersion).\(os.minorVersion).\(os.patchVersion)")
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
    if create, let data = try Vault.read("tool-profiles-v1") {
      config["preferences"] = .string(String(decoding: data, as: UTF8.self))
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
  func progress() -> Value {
    guard let raw = FCInvoke(handle, "toolProgress", "{}") else { return .none }
    defer { free(raw) }
    return (try? JSONDecoder().decode(Value.self, from: Data(bytes: raw, count: strlen(raw)))) ?? .none
  }
  func chatSignal(_ op: String) -> Bool {
    guard let raw = FCInvoke(handle, op, "{}") else { return false }
    defer { free(raw) }
    return String(cString: raw) == "true"
  }
  func reportPresence(_ args: Fields) {
    guard let body = try? Self.encode(args),
      let raw = FCInvoke(handle, "devicePresence", String(decoding: body, as: UTF8.self)) else { return }
    free(raw)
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
  // Cache operations do not mutate the session, network configuration or vault.
  func localChat(_ op: String, _ args: Fields) -> Value {
    guard op == "supportCached" || op == "supportDraft",
      let body = try? Self.encode(args),
      let response = FCInvoke(handle, op, String(decoding: body, as: UTF8.self)) else { return .none }
    defer { free(response) }
    return (try? JSONDecoder().decode(Value.self, from: Data(bytes: response, count: strlen(response)))) ?? .none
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
      if let prefs = FCTools(handle) {
        defer { free(prefs) }
        let blob = Data(bytes: prefs, count: strlen(prefs))
        if !blob.isEmpty, try Vault.read("tool-profiles-v1") != blob { try Vault.save("tool-profiles-v1", blob) }
      }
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
  #if FCP_DESK
    // One transport reader per foreground session. Buffer one invalidation
    // per consumer so a signal received during a fetch is never lost.
    private var subscribers = [UUID: AsyncStream<Void>.Continuation]()
    func deskEvents() -> AsyncStream<Void> {
      let id = UUID()
      return AsyncStream(bufferingPolicy: .bufferingNewest(1)) { continuation in
        subscribers[id] = continuation
        continuation.onTermination = { [weak self] _ in
          Task { await self?.removeSubscriber(id) }
        }
        continuation.yield(())
      }
    }
    private func removeSubscriber(_ id: UUID) { subscribers[id] = nil }
    func publishDeskEvent() {
      for sink in subscribers.values { sink.yield(()) }
    }
  #endif
  func waitForChat(fallback: UInt64, activeChat: Bool = false) async {
    guard let link, !Task.isCancelled else { return }
    let synced = await withTaskCancellationHandler {
      await withCheckedContinuation { continuation in
        DispatchQueue.global(qos: .utility).async {
          continuation.resume(returning: link.chatSignal(activeChat ? "chatWaitActive" : "chatWait"))
        }
      }
    } onCancel: {
      _ = link.chatSignal("chatStop")
    }
    if !synced && !Task.isCancelled {
      try? await Task.sleep(nanoseconds: fallback * 1_000_000_000)
    }
  }
  nonisolated let runningTool = Locked<Link?>(nil)
  func runDiagnostic(_ op: String, _ data: Fields = [:]) async throws -> Value {
    if link == nil { link = try Link(create: true) }
    guard let link else { throw Failure("configuration") }
    runningTool.withLock { $0 = link }
    defer { runningTool.withLock { $0 = nil } }
    return try await withTaskCancellationHandler {
      try Task.checkCancellation()
      return try link.run(op, data)
    } onCancel: {
      _ = link.chatSignal("stopTool")
    }
  }
  private nonisolated let historyLink = Locked<Link?>(nil)
  private nonisolated let historyQueue = DispatchQueue(label: "fastcat.chat.history", qos: .userInitiated)
  private var link: Link? {
    didSet { historyLink.withLock { $0 = link } }
  }

  // Capture the session and transition time before dispatching. A slow reply
  // must not block a sign-in, VPN operation or the UI actor.
  nonisolated func reportPresence(_ foreground: Bool, scope: String) {
    guard !scope.isEmpty, let current = historyLink.withLock({ $0 }) else { return }
    let args: Fields = ["scope": .string(scope), "foreground": .bool(foreground),
      "at_ms": .number(Int(Date().timeIntervalSince1970 * 1000))]
    DispatchQueue.global(qos: .utility).async { current.reportPresence(args) }
  }

  nonisolated func recentChat(_ cursor: Fields = [:]) async -> Value {
    guard let history = historyLink.withLock({ $0 }) else { return .none }
    return await withCheckedContinuation { result in
      historyQueue.async { result.resume(returning: history.localChat("supportCached", cursor)) }
    }
  }

  nonisolated func saveChatDraft(_ draft: Fields) {
    guard let history = historyLink.withLock({ $0 }) else { return }
    historyQueue.async { _ = history.localChat("supportDraft", draft) }
  }
  func call(_ op: String, _ data: Fields = [:]) throws -> Value {
    if link == nil { link = try Link(create: true) }
    guard let link else { throw Failure("configuration") }
    return try link.run(op, data)
  }
}
