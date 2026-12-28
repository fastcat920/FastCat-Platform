#if !os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL
  import Foundation
  import NetworkExtension

  @MainActor
  final class VPN {
    #if FCP_SYSTEM_TUNNEL
      private let activation = MacActivation()
    #endif
    private(set) var manager: NETunnelProviderManager?
    private var identifier: String { (Bundle.main.bundleIdentifier ?? "") + ".PacketTunnel" }
    var connected: Bool {
      manager?.connection.status == .connected || manager?.connection.status == .reasserting
    }
    func restore() async throws {
      let all = try await NETunnelProviderManager.loadAllFromPreferences()
      manager = all.first {
        ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier
          == identifier
      }
    }
    func start(line: String, group: String) async throws {
      try await restore()
      let m = manager ?? NETunnelProviderManager()
      let configuration = NETunnelProviderProtocol()
      configuration.providerBundleIdentifier = identifier
      // The extension reads the current preference from the signed-in session.
      // Keep the keys for an existing extension during a staged app upgrade.
      configuration.providerConfiguration = ["line": line, "group": group, "choice": "session"]
      configuration.serverAddress = "FastCat"
      m.protocolConfiguration = configuration
      m.localizedDescription = "FastCat"
      m.isEnabled = true
      try await m.saveToPreferences()
      try await m.loadFromPreferences()
      manager = m
      #if FCP_SYSTEM_TUNNEL
        let ticket = try await activation.prepare()
        do { try m.connection.startVPNTunnel(options: ["ticket":ticket as NSString]) }
        catch { activation.close(); throw error }
      #else
        try m.connection.startVPNTunnel()
      #endif
      do {
        for _ in 0..<100 {
          try await Task.sleep(nanoseconds: 250_000_000)
          if m.connection.status == .connected { return }
          if m.connection.status == .invalid { break }
        }
        throw Failure("timeout")
      } catch {
        m.connection.stopVPNTunnel()
        throw error
      }
    }
    // An extension may be in the middle of a system restart or be from an
    // older version. A missing reply must never block the main actor.
    func routeStatus(_ request: String = "route-status") async -> Value? {
      guard connected, let tunnel = manager?.connection as? NETunnelProviderSession else { return nil }
      return await withCheckedContinuation { continuation in
        let waiter = Locked<CheckedContinuation<Value?, Never>?>(continuation)
        let finish: @Sendable (Value?) -> Void = { value in
          let pending = waiter.withLock { current in
            defer { current = nil }
            return current
          }
          pending?.resume(returning: value)
        }
        do {
          try tunnel.sendProviderMessage(Data(request.utf8)) { data in
            finish(data.flatMap { try? JSONDecoder().decode(Value.self, from: $0) })
          }
          DispatchQueue.main.asyncAfter(deadline: .now() + 2) { finish(nil) }
        } catch { finish(nil) }
      }
    }

    func stopForSwitch() async throws {
      guard let manager else { return }
      disconnect()
      for _ in 0..<60 {
        let status = manager.connection.status
        if status == .disconnected || status == .invalid { return }
        try await Task.sleep(nanoseconds: 150_000_000)
      }
      throw Failure("timeout")
    }

    func refreshLines() {
      guard connected, let tunnel = manager?.connection as? NETunnelProviderSession else { return }
      // Send only an invalidation hint. The extension authenticates its own lookup.
      try? tunnel.sendProviderMessage(Data("sync-lines".utf8), responseHandler: nil)
    }
    func disconnect() {
      manager?.connection.stopVPNTunnel()
      #if FCP_SYSTEM_TUNNEL
        activation.close()
      #endif
    }
  }

#endif
