import Foundation
import Security

// Only the previous user application in this sandbox / keychain access group.
// The support app and VPN extension never receive this source.
enum FCBoardUpgrade {
  static let finished = "client.legacy-login.finished.v1"

  static var available: Bool {
    if UserDefaults.standard.bool(forKey: finished) { return false }
    #if os(macOS)
      return UserDefaults.standard.object(forKey: "flutter.xboard_token") is String
    #else
      var query = sessionItem
      query[kSecReturnAttributes as String] = true
      var result: CFTypeRef?
      return SecItemCopyMatching(query as CFDictionary, &result) == errSecSuccess
    #endif
  }

  static func read() -> String? {
    #if os(macOS)
      return UserDefaults.standard.string(forKey: "flutter.xboard_token")
    #else
      var query = sessionItem
      query[kSecReturnData as String] = true
      var result: CFTypeRef?
      guard SecItemCopyMatching(query as CFDictionary, &result) == errSecSuccess,
        let data = result as? Data else { return nil }
      return String(data: data, encoding: .utf8)
    #endif
  }

  #if !os(macOS)
    private static var sessionItem: [String: Any] {
      #if os(iOS)
        let service = "com.fastcat.app.native-ios"
      #else
        let service = "com.fastcat.app.tv"
      #endif
      return [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: service,
        kSecAttrAccount as String: "auth-token",
        kSecMatchLimit as String: kSecMatchLimitOne,
      ]
    }
  #endif
}

extension Member {
  func continueLegacyLogin() async {
    guard !busy, !local, !signedIn, remote["legacy_login"].flag, !legacyUnavailable else { return }
    busy = true
    defer { busy = false }
    let expired = tr("旧版登录已失效，请使用邮箱和密码登录。")
    guard let old = FCBoardUpgrade.read(), !old.isEmpty else {
      legacyUnavailable = true
      message = expired
      return
    }
    do {
      let state = try await api.call("legacyLogin", ["credential": .string(old)])
      guard state["logged"].flag else { throw Failure("unauthorized") }
      // API.call returns only after the new session is written to the native vault.
      UserDefaults.standard.set(true, forKey: FCBoardUpgrade.finished)
      restoreUnread(state)
      restoreChoice(state)
      signedIn = true
      sheet = nil
      try await refresh()
    } catch let failure as Failure where failure.code == "unauthorized" && !signedIn {
      legacyUnavailable = true
      message = expired
    } catch { handle(error) }
  }
}
