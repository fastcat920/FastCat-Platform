#if os(macOS) && !FCP_MAC_TUNNEL && canImport(Sparkle)
  import AppKit
  import Security

  /// For direct distribution only. Sparkle performs installation. This
  /// additional watchdog handles a *successful* replacement that will not
  /// launch. It has no entitlements to change a protected Applications folder.
  enum UpdateGuard {
    private static let identifier = "com.fastcat.platform.mac"
    static let argument = "--fastcat-guard"
    private struct Record: Codable {
      let path: String
      let id: String
      let old: Int
      let build: Int
      let created: Date
    }
    private static func directory(_ id: String) -> URL? {
      guard id.count == 32, id.allSatisfy({ $0.isHexDigit }),
        let root = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
      else { return nil }
      return root.appendingPathComponent("FastCat/Recovery/" + id, isDirectory: true)
    }
    private static func matches(_ url: URL, _ build: Int, _ requirement: SecRequirement) -> Bool {
      var code: SecStaticCode?
      guard url.pathExtension == "app", url.resolvingSymlinksInPath().path == url.path,
        let data = try? Data(contentsOf: url.appendingPathComponent("Contents/Info.plist")),
        let info = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
        info["CFBundleIdentifier"] as? String == identifier,
        info["CFBundleVersion"] as? String == String(build),
        SecStaticCodeCreateWithPath(url as CFURL, [], &code) == errSecSuccess, let code else { return false }
      return SecStaticCodeCheckValidity(code, SecCSFlags(rawValue: kSecCSCheckAllArchitectures), requirement) == errSecSuccess
    }
    private static func requirement() throws -> SecRequirement {
      var code: SecCode?
      var req: SecRequirement?
      var disk: SecStaticCode?
      guard SecCodeCopySelf([], &code) == errSecSuccess, let code,
        SecCodeCopyStaticCode(code, [], &disk) == errSecSuccess, let disk,
        SecCodeCopyDesignatedRequirement(disk, [], &req) == errSecSuccess, let req
      else { throw Failure("update_untrusted") }
      return req
    }
    private static func writable(_ app: URL) -> Bool {
      let folder = app.deletingLastPathComponent()
      let roots = [URL(fileURLWithPath: "/Applications"), FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Applications")]
      return roots.contains { $0.standardizedFileURL.path == folder.standardizedFileURL.path }
        && FileManager.default.isWritableFile(atPath: folder.path) && FileManager.default.isWritableFile(atPath: app.path)
    }
    static func backup(id: String, old: Int, build: Int, silent: Bool) async throws -> URL? {
      let src = Bundle.main.bundleURL
      guard writable(src) else {
        if silent { throw Failure("update_permission") }
        return nil // Sparkle can still ask for system permission.
      }
      return try await Task.detached(priority: .utility) {
        let trust = try requirement()
        guard let root = directory(id), matches(src, old, trust), build > old else { throw Failure("update_untrusted") }
        let fm = FileManager.default
        try fm.createDirectory(at: root, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let copy = root.appendingPathComponent("Previous.app")
        try fm.copyItem(at: src, to: copy)
        guard matches(copy, old, trust) else { throw Failure("update_untrusted") }
        let record = Record(path: src.path, id: id, old: old, build: build, created: Date())
        try JSONEncoder().encode(record).write(to: root.appendingPathComponent("receipt.json"), options: .atomic)
        return copy.appendingPathComponent("Contents/MacOS/FastCatMac")
      }.value
    }
    static func arm(_ url: URL?) throws {
      guard let url else { return }
      let p = Process()
      p.executableURL = url
      p.arguments = [argument]
      try p.run()
    }
    static func mark(_ id: String, _ name: String) {
      guard let folder = directory(id), FileManager.default.fileExists(atPath: folder.path) else { return }
      try? Data().write(to: folder.appendingPathComponent(name), options: .atomic)
    }
    static func rolledBack(_ id: String) -> Bool {
      guard let folder = directory(id) else { return false }
      return FileManager.default.fileExists(atPath: folder.appendingPathComponent("reverted").path)
    }
    static func cleanExpired() {
      guard let base = directory(String(repeating: "0", count: 32))?.deletingLastPathComponent(),
        let entries = try? FileManager.default.contentsOfDirectory(at: base, includingPropertiesForKeys: [.isSymbolicLinkKey])
      else { return }
      for url in entries {
        guard directory(url.lastPathComponent)?.path == url.path,
          (try? url.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink) == false,
          let data = try? Data(contentsOf: url.appendingPathComponent("receipt.json")),
          let record = try? JSONDecoder().decode(Record.self, from: data),
          record.id == url.lastPathComponent, record.created.timeIntervalSinceNow < -604800
        else { continue }
        try? FileManager.default.removeItem(at: url)
      }
    }
    @MainActor static func watch() {
      let backup = Bundle.main.bundleURL
      let root = backup.deletingLastPathComponent()
      guard backup.lastPathComponent == "Previous.app",
        let data = try? Data(contentsOf: root.appendingPathComponent("receipt.json")),
        let record = try? JSONDecoder().decode(Record.self, from: data), record.old < record.build,
        directory(record.id)?.path == root.path,
        let trust = try? requirement(), matches(backup, record.old, trust),
        (-900...0).contains(record.created.timeIntervalSinceNow) else { return }
      let fm = FileManager.default
      let destination = URL(fileURLWithPath: record.path)
      let deadline = Date().addingTimeInterval(180)
      var installed: Date?
      while Date() < deadline {
        if fm.fileExists(atPath: root.appendingPathComponent("healthy").path) ||
          fm.fileExists(atPath: root.appendingPathComponent("cancelled").path) { return }
        if installed == nil, matches(destination, record.build, trust) { installed = Date() }
        if let installed, Date().timeIntervalSince(installed) > 60 {
          // Do not terminate a running app. An unhealthy network is not a crash.
          let alive = NSRunningApplication.runningApplications(withBundleIdentifier: identifier)
            .contains { !$0.isTerminated && $0.bundleURL?.path == record.path }
          guard !alive, writable(destination), matches(destination, record.build, trust),
            matches(backup, record.old, trust) else { return }
          do {
            let temp = try fm.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: destination, create: true)
            let copy = temp.appendingPathComponent("FastCat.app")
            try fm.copyItem(at: backup, to: copy)
            guard matches(copy, record.old, trust) else { return }
            _ = try fm.replaceItemAt(destination, withItemAt: copy, options: [.usingNewMetadataOnly])
            mark(record.id, "reverted")
            let start = Process()
            start.executableURL = URL(fileURLWithPath: "/usr/bin/open")
            start.arguments = [destination.path]
            try start.run()
          } catch { return }
          return
        }
        Thread.sleep(forTimeInterval: 1)
      }
    }
  }
#endif
