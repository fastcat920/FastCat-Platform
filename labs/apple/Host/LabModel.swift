import SwiftUI
@preconcurrency import NetworkExtension

@MainActor
final class LabModel: ObservableObject {
    @Published private(set) var status = "等待开始"
    @Published private(set) var running = false
    private let extensionID = "com.fastcat.platform.lab.PacketTunnel"

    private func note(_ line: String) {
        status += line + "\n"
        print("FCP-LAB " + line)
        do {
            let documents = try FileManager.default.url(for: .documentDirectory, in: .userDomainMask,
                                                        appropriateFor: nil, create: true)
            try status.write(to: documents.appendingPathComponent("result.txt"),
                             atomically: true, encoding: .utf8)
        } catch {
            print("Report unavailable", error.localizedDescription)
        }
    }

    func run() async {
        guard !running else { return }
        running = true
        defer { running = false }
        status = ""
        note("Started " + Date.now.ISO8601Format())
        do {
            guard let path = Bundle.main.url(forResource: "endpoint", withExtension: "txt") else {
                throw CocoaError(.fileNoSuchFile)
            }
            let endpoint = try String(contentsOf: path, encoding: .ascii).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !endpoint.isEmpty else { throw CocoaError(.fileReadCorruptFile) }
            note("Host " + (await LabKey.run("")))
            note("Host " + (await LabKey.run(endpoint)))
            if endpoint.hasPrefix("PAIR.") { return }
            #if targetEnvironment(simulator)
            guard await ProbeRequest.reply(to: Data()) == nil,
                  await ProbeRequest.reply(to: Data(repeating: 65, count: 4096)) == nil,
                  await ProbeRequest.reply(to: Data([255])) == nil,
                  let received = await ProbeRequest.reply(to: Data(endpoint.utf8)) else {
                throw CocoaError(.fileReadCorruptFile)
            }
            note("Provider handler (simulator process) " + String(decoding: received, as: UTF8.self))
            note("Malformed messages rejected. VPN launch and hardware key pending device.")
            #else
            try await testExtension(endpoint)
            #endif
        } catch {
            note("FAIL " + error.localizedDescription)
        }
    }

    private func testExtension(_ endpoint: String) async throws {
        let existing = try await NETunnelProviderManager.loadAllFromPreferences()
        let own = existing.first { ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier == extensionID }
        let manager = own ?? NETunnelProviderManager()
        if own != nil && manager.connection.status != .disconnected && manager.connection.status != .invalid {
            throw CocoaError(.userCancelled)
        }
        let configuration = NETunnelProviderProtocol()
        configuration.providerBundleIdentifier = extensionID
        configuration.serverAddress = "FastCat LAN Lab"
        manager.localizedDescription = "FastCat Lab (temporary)"
        manager.protocolConfiguration = configuration
        manager.isEnabled = true
        note("Waiting for system VPN approval")
        try await manager.saveToPreferences()
        do {
            try await manager.loadFromPreferences()
            guard let session = manager.connection as? NETunnelProviderSession else {
                throw CocoaError(.featureUnsupported)
            }
            try session.startTunnel()
            for _ in 0..<100 {
                if session.status == .connected { break }
                try await Task.sleep(nanoseconds: 150_000_000)
            }
            guard session.status == .connected else { throw URLError(.timedOut) }
            note("Provider connected")
            let reply = try await response(session, endpoint: endpoint)
            note("Provider " + reply)
        } catch {
            try await cleanUp(manager)
            throw error
        }
        try await cleanUp(manager)
    }

    private func response(_ session: NETunnelProviderSession, endpoint: String) async throws -> String {
        try await withCheckedThrowingContinuation { continuation in
            do {
                try session.sendProviderMessage(Data(endpoint.utf8)) { response in
                    if let response, let report = String(data: response, encoding: .utf8) {
                        continuation.resume(returning: report)
                    } else {
                        continuation.resume(throwing: URLError(.cannotDecodeContentData))
                    }
                }
            } catch {
                continuation.resume(throwing: error)
            }
        }
    }

    private func cleanUp(_ manager: NETunnelProviderManager) async throws {
        manager.connection.stopVPNTunnel()
        for _ in 0..<40 {
            if manager.connection.status == .disconnected || manager.connection.status == .invalid { break }
            try? await Task.sleep(nanoseconds: 125_000_000)
        }
        try await manager.removeFromPreferences()
        note("Lab VPN removed")
    }
}
