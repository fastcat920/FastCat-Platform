import Foundation
import NetworkExtension

final class PacketTunnelProvider: NEPacketTunnelProvider, @unchecked Sendable {
  private struct Current {
    var link: Link?
    var timer: Task<Void, Never>?
  }
  private let current = Locked(Current())
  override func startTunnel(
    options: [String: NSObject]?, completionHandler: @escaping @Sendable (Error?) -> Void
  ) {
    Task {
      do {
        try await start()
        completionHandler(nil)
      } catch { completionHandler(error) }
    }
  }
  private func start() async throws {
    let settings = (protocolConfiguration as? NETunnelProviderProtocol)?.providerConfiguration
    let line = settings?["line"] as? String ?? ""
    let group = settings?["group"] as? String ?? ""
    let link = try Link(create: false)
    // The user may have changed group while disconnected. A saved system
    // profile must not silently restore an old line outside that group.
    let args: Fields = settings?["choice"] as? String == "session"
      ? ["mode": "vpn"] : ["mode": "vpn", "line": .string(line), "group": .string(group)]
    let info = try link.run("connect", args)
    guard info["connected"].flag else { throw Failure("no_line") }
    let config = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: "100.69.0.2")
    config.mtu = 1400
    let v4 = NEIPv4Settings(addresses: ["100.69.0.1"], subnetMasks: ["255.255.255.255"])
    let v6 = NEIPv6Settings(addresses: ["fd52:fc::1"], networkPrefixLengths: [128])
    if link.local {
      v4.includedRoutes = [
        NEIPv4Route(destinationAddress: "100.69.0.2", subnetMask: "255.255.255.255"),
        NEIPv4Route(destinationAddress: "198.18.0.1", subnetMask: "255.255.255.255"),
      ]
      v6.includedRoutes = [
        NEIPv6Route(destinationAddress: "fd52:fc:1::1", networkPrefixLength: 128)
      ]
    } else {
      v4.includedRoutes = [.default()]
      v6.includedRoutes = [.default()]
      let dns = NEDNSSettings(servers: ["100.69.0.2"])
      dns.matchDomains = [""]
      config.dnsSettings = dns
    }
    config.ipv4Settings = v4
    config.ipv6Settings = v6
    try await setTunnelNetworkSettings(config)
    try Task.checkCancellation()
    current.withLock { s in
      s.link = link
      s.timer = Task.detached { [weak self] in
        while !Task.isCancelled {
          do {
            try await Task.sleep(nanoseconds: 20_000_000_000)
            let status = try link.run("health")
            if !status["connected"].flag { throw Failure("no_line") }
          } catch {
            if !Task.isCancelled { self?.cancelTunnelWithError(Failure("no_line")) }
            return
          }
        }
      }
    }
    receive(link)
    DispatchQueue(label: "fastcat.out").async { [weak self] in
      var spare = Data()
      var batch = [Data]()
      var families = [NSNumber]()
      let ipv4 = NSNumber(value: AF_INET)
      let ipv6 = NSNumber(value: AF_INET6)
      batch.reserveCapacity(8)
      families.reserveCapacity(8)
      while let packet = link.read(spare: &spare), let self,
        self.current.withLock({ $0.link === link })
      {
        batch.append(packet)
        while batch.count < 8, let next = link.read(spare: &spare, wait: false) {
          batch.append(next)
        }
        for data in batch {
          families.append(data.first.map { $0 >> 4 == 6 } == true ? ipv6 : ipv4)
        }
        if !self.packetFlow.writePackets(batch, withProtocols: families) {
          self.cancelTunnelWithError(Failure("unavailable"))
          return
        }
        batch.removeAll(keepingCapacity: true)
        families.removeAll(keepingCapacity: true)
      }
    }
  }
  override func handleAppMessage(
    _ messageData: Data, completionHandler: (@Sendable (Data?) -> Void)? = nil
  ) {
    if messageData == Data("route-status".utf8), let link = current.withLock({ $0.link }) {
      Task.detached {
        guard let state = try? link.run("status") else { completionHandler?(nil); return }
        let result: Fields = ["line": state["line"], "name": state["name"], "recovering": state["recovering"]]
        completionHandler?(try? JSONEncoder().encode(result))
      }
      return
    }
    if messageData == Data("sync-lines".utf8), let link = current.withLock({ $0.link }) {
      Task.detached {
        _ = try? link.run("networkSync", ["force": .bool(true)])
      }
    }
    completionHandler?(nil)
  }
  private func receive(_ link: Link) {
    packetFlow.readPackets { [weak self, weak link] packets, _ in
      guard let self, let link, self.current.withLock({ $0.link === link }) else { return }
      for p in packets { link.send(p) }
      self.receive(link)
    }
  }
  override func stopTunnel(with reason: NEProviderStopReason) async {
    let session = current.withLock { item in
      let old = item
      item = Current()
      return old
    }
    session.timer?.cancel()
    session.link?.stop()
  }
}
