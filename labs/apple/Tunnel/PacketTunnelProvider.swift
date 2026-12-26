import Foundation
@preconcurrency import NetworkExtension

/// Installs only a single documentation address. Does not capture the
/// default route, change DNS or forward user traffic to the peer.
// No mutable state is shared by startup, the message handler and timeout.
final class PacketTunnelProvider: NEPacketTunnelProvider, @unchecked Sendable {
    override func startTunnel(options: [String : NSObject]?, completionHandler: @escaping @Sendable (Error?) -> Void) {
        let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: "192.0.2.1")
        let v4 = NEIPv4Settings(addresses: ["192.0.2.2"], subnetMasks: ["255.255.255.255"])
        v4.includedRoutes = [NEIPv4Route(destinationAddress: "192.0.2.9", subnetMask: "255.255.255.255")]
        settings.ipv4Settings = v4
        setTunnelNetworkSettings(settings, completionHandler: completionHandler)
        // Stop the lab even if its host process exits mid-test.
        DispatchQueue.main.asyncAfter(deadline: .now() + 45) { [weak self] in
            self?.cancelTunnelWithError(nil)
        }
    }

    override func handleAppMessage(_ messageData: Data) async -> Data? {
        await ProbeRequest.reply(to: messageData)
    }

    override func stopTunnel(with reason: NEProviderStopReason) async {}
}
