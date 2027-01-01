import CryptoKit
import Foundation
import Security

enum Vault {
  #if os(macOS)
    #if DEBUG
      static let service: String = {
        let base = "com.fastcat.platform.mac.development"
        if ProcessInfo.processInfo.arguments.contains("-FCPAcceptance") {
          let run = ProcessInfo.processInfo.environment["FCP_TEST_RUN"] ?? "local"
          return base + ".acceptance." + String(run.prefix(48))
        }
        return base
      }()
    #else
      static let service = "com.fastcat.platform.mac"
    #endif
  #elseif FCP_DESK
    static let service = "com.fastcat.platform.desk"
  #else
    static let service = "com.fastcat.platform.client"
  #endif
  #if os(macOS) && !FCP_MAC_TUNNEL
    // The system may wait for user approval inside a synchronous keychain call.
    // Keep only a count. Never hold this lock while calling Security.framework.
    private static let accesses = Locked(0)
    static var accessingKeychain: Bool { accesses.withLock { $0 > 0 } }
  #endif

  #if !os(tvOS)
    static let rememberedLogin = "member-login-v1"
  #endif

  static func query(_ key: String) -> [String: Any] {
    var base: [String: Any] = [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: key,
    ]
    #if !targetEnvironment(simulator)
      if let group = Bundle.main.object(forInfoDictionaryKey: "KeychainGroup") as? String {
        base[kSecAttrAccessGroup as String] = group
        #if !os(tvOS)
          // Keep the login out of the group shared with the packet tunnel.
          if key == rememberedLogin, let identifier = Bundle.main.bundleIdentifier {
            let prefix = group.prefix { $0 != "." }
            base[kSecAttrAccessGroup as String] = String(prefix) + "." + identifier
          }
        #endif
        #if FCP_MAC_TUNNEL
          base[kSecUseDataProtectionKeychain as String] = true
        #endif
      }
    #endif
    return base
  }
  static func read(_ name: String) throws -> Data? {
    #if os(macOS) && !FCP_MAC_TUNNEL
      accesses.withLock { $0 += 1 }
      defer { accesses.withLock { $0 -= 1 } }
    #endif
    var query = query(name)
    query[kSecReturnData as String] = true
    var result: CFTypeRef?
    let status = SecItemCopyMatching(query as CFDictionary, &result)
    if status == errSecItemNotFound { return nil }
    guard status == errSecSuccess, let value = result as? Data else { throw Failure("storage") }
    return value
  }
  static func save(_ name: String, _ data: Data) throws {
    #if os(macOS) && !FCP_MAC_TUNNEL
      accesses.withLock { $0 += 1 }
      defer { accesses.withLock { $0 -= 1 } }
    #endif
    let entry = query(name)
    if data.isEmpty {
      let s = SecItemDelete(entry as CFDictionary)
      guard s == errSecSuccess || s == errSecItemNotFound else { throw Failure("storage") }
      return
    }
    var accessibility = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
    #if !os(tvOS)
      if name == rememberedLogin { accessibility = kSecAttrAccessibleWhenUnlockedThisDeviceOnly }
    #endif
    let fields: [String: Any] = [
      kSecValueData as String: data,
      kSecAttrAccessible as String: accessibility,
    ]
    let status = SecItemUpdate(entry as CFDictionary, fields as CFDictionary)
    if status == errSecItemNotFound {
      guard
        SecItemAdd(entry.merging(fields, uniquingKeysWith: { _, new in new }) as CFDictionary, nil)
          == errSecSuccess
      else { throw Failure("storage") }
    } else if status != errSecSuccess {
      throw Failure("storage")
    }
  }
}

final class Identity: Sendable {
  #if targetEnvironment(simulator) || os(tvOS) || os(macOS)
    // TV and Mac hardware vary. Store this identity in the system keychain.
    private let key: P256.Signing.PrivateKey
  #else
    private let key: SecureEnclave.P256.Signing.PrivateKey
  #endif

  init(create: Bool) throws {
    let stored = try Vault.read("identity-v1")
    guard stored != nil || create else { throw Failure("storage") }
    #if targetEnvironment(simulator) || os(tvOS) || os(macOS)
      if let stored {
        key = try P256.Signing.PrivateKey(rawRepresentation: stored)
      } else {
        key = P256.Signing.PrivateKey()
        try Vault.save("identity-v1", key.rawRepresentation)
      }
    #else
      if let stored {
        key = try SecureEnclave.P256.Signing.PrivateKey(dataRepresentation: stored)
      } else {
        guard
          let access = SecAccessControlCreateWithFlags(
            nil, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly, .privateKeyUsage, nil)
        else { throw Failure("storage") }
        key = try SecureEnclave.P256.Signing.PrivateKey(accessControl: access)
        try Vault.save("identity-v1", key.dataRepresentation)
      }
    #endif
  }
  var publicKey: Data { key.publicKey.derRepresentation }
  func sign(_ data: Data) throws -> Data { try key.signature(for: data).derRepresentation }
}
