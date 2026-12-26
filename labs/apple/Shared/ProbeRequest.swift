import Foundation

/// Shared verbatim by the packet tunnel and its simulator harness.
enum ProbeRequest {
    static func reply(to messageData: Data) async -> Data? {
        guard messageData.count < 4096, !messageData.isEmpty,
              let endpoint = String(data: messageData, encoding: .ascii) else { return nil }
        let result = await LabKey.run(endpoint)
        return Data(result.utf8)
    }
}
