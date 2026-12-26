import CryptoKit
import Foundation
import Probe

/// This disposable key is created inside the process performing the signature.
/// The test never exports key material, even to the host application.
final class LabKey: NSObject, ProbeDeviceKeyProtocol {
    #if targetEnvironment(simulator)
    private let key = P256.Signing.PrivateKey()
    #else
    private let key: SecureEnclave.P256.Signing.PrivateKey
    #endif

    init(newKey: Void) throws {
        #if !targetEnvironment(simulator)
        key = try SecureEnclave.P256.Signing.PrivateKey()
        #endif
        super.init()
    }

    func publicDER() -> Data? { key.publicKey.derRepresentation }

    func signMessage(_ message: Data?) -> Data? {
        guard let message else { return nil }
        return try? key.signature(for: message).derRepresentation
    }

    static func run(_ endpoint: String) async -> String {
        await Task.detached {
            do {
                let signer = try LabKey(newKey: ())
                if endpoint.hasPrefix("PAIR.") { return ProbePair(endpoint, "iOS", signer) }
                return ProbeRun(endpoint, signer)
            } catch {
                return "FAIL key " + error.localizedDescription
            }
        }.value
    }
}
