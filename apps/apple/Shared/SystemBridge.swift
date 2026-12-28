#if FCP_SYSTEM_TUNNEL
import Foundation

// System extensions run outside the user's login session. Only the signed
// host may service this request. The device signing key never leaves it.
@objc protocol FCSigning {
  func read(_ name: String, reply: @escaping (Data?) -> Void)
  func sign(_ data: Data, reply: @escaping (Data?) -> Void)
}
@objc protocol FCRegistration {
  func register(_ ticket: String, reply: @escaping (Bool) -> Void)
}
enum Bridge {
  static let app = "com.fastcat.platform.mac"
  static let provider = app + ".PacketTunnel"
  static let team = Bundle.main.object(forInfoDictionaryKey: "FCPTeam") as? String ?? ""
  static let service = team + "." + provider
  static func restrict(_ connection: NSXPCConnection, to identifier: String) -> Bool {
    guard #available(macOS 13, *), team.count == 10, team.allSatisfy({ $0.isLetter || $0.isNumber }) else { return false }
    connection.setCodeSigningRequirement("anchor apple generic and identifier \"\(identifier)\" and certificate leaf[subject.OU] = \"\(team)\"")
    return true
  }
}
#endif
