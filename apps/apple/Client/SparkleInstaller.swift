#if os(macOS) && !FCP_MAC_TUNNEL && canImport(Sparkle)
  import AppKit
  import Sparkle

  // FastCat owns discovery, user consent and transport. Sparkle handles
  // the signed DMG, code identity, atomic installation and the relaunch.
  @MainActor
  final class SparkleInstaller: NSObject, SPUUpdaterDelegate, SPUUserDriver {
    private weak var member: Member?
    private var updater: SPUUpdater?
    private var feed = ""
    private var file = ""
    private var version = ""
    private var expected: Fields = [:]
    private var unattended = false
    private var authorized = false
    private var ticket = ""

    func install(_ owner: Member, request: Fields, silent: Bool) async {
      guard Bundle.main.bundleIdentifier == "com.fastcat.platform.mac",
        !owner.installing, owner.update["installation"].string == "verified",
        request["build"]?.int == owner.update["build"].int else { return }
      member = owner
      owner.installing = true
      owner.showDownload = false
      owner.showingUpdate = false
      unattended = silent
      authorized = false
      expected = request
      version = owner.update["version"].string
      do {
        let source = try await owner.api.call("updateFeed", request)
        feed = source["feed"].string
        file = source["file"].string
        guard feed.hasPrefix("http://127.0.0.1:"), file.hasPrefix("http://127.0.0.1:") else {
          throw Failure("update_changed")
        }
        if updater == nil {
          let engine = SPUUpdater(hostBundle: .main, applicationBundle: .main,
                                  userDriver: self, delegate: self)
          engine.clearFeedURLFromUserDefaults()
          try engine.start()
          engine.automaticallyChecksForUpdates = false
          engine.automaticallyDownloadsUpdates = false
          engine.sendsSystemProfile = false
          updater = engine
        }
        guard let updater, updater.canCheckForUpdates else { throw Failure("update_busy") }
        updater.checkForUpdates()
      } catch { fail(error) }
    }
    private func valid(_ item: SUAppcastItem) -> Bool {
      item.versionString == String(expected["build"]?.int ?? 0)
        && item.displayVersionString == version && item.fileURL?.absoluteString == file
        && !file.isEmpty && member?.installing == true
    }
    private func fail(_ error: Error) {
      guard let owner = member, owner.installing else { return }
      owner.installing = false
      if !ticket.isEmpty {
        UpdateGuard.mark(ticket, "cancelled")
        UserDefaults.standard.removeObject(forKey: "updates.ticket")
        ticket = ""
      }
      let request = expected
      let cause = error as NSError
      let cancelled = (cause.domain == NSCocoaErrorDomain && cause.code == NSUserCancelledError)
        || (cause.domain == SUSparkleErrorDomain && cause.code == 4007) // SUInstallationCanceledError
      let failed = !cancelled && ((error as? Failure)?.code == "update_untrusted" || !(error is Failure))
      feed = ""
      file = ""
      owner.message = (error as? Failure)?.localizedDescription ?? tr("更新程序启动失败，原版本仍可使用。")
      Task {
        if failed { _ = try? await owner.api.call("updateFailed", request) }
        _ = try? await owner.api.call("updateDiscard")
        _ = try? await owner.api.call("updateFeedClose")
        if (error as? Failure)?.code == "update_changed" { await owner.checkConfiguration() }
      }
    }
    func feedURLString(for updater: SPUUpdater) -> String? { feed }
    func updaterShouldPromptForPermissionToCheck(forUpdates updater: SPUUpdater) -> Bool { false }
    func updater(_ updater: SPUUpdater, shouldDownloadReleaseNotesForUpdate updateItem: SUAppcastItem) -> Bool { false }
    func updater(_ updater: SPUUpdater, shouldProceedWithUpdate item: SUAppcastItem,
                 updateCheck: SPUUpdateCheck) throws {
      if !valid(item) { throw Failure("update_changed") }
    }
    func updater(_ updater: SPUUpdater, didAbortWithError error: Error) { fail(error) }
    func show(_ request: SPUUpdatePermissionRequest, reply: @escaping (SUUpdatePermissionResponse) -> Void) {
      reply(SUUpdatePermissionResponse(automaticUpdateChecks: false, sendSystemProfile: false))
    }
    func showUserInitiatedUpdateCheck(cancellation: @escaping () -> Void) {}
    func showUpdateFound(with item: SUAppcastItem, state: SPUUserUpdateState,
                         reply: @escaping (SPUUserUpdateChoice) -> Void) {
      guard valid(item) else { reply(.dismiss); fail(Failure("update_changed")); return }
      reply(.install)
    }
    func showUpdateReleaseNotes(with downloadData: SPUDownloadData) {}
    func showUpdateReleaseNotesFailedToDownloadWithError(_ error: Error) {}
    func showUpdateNotFoundWithError(_ error: Error, acknowledgement: @escaping () -> Void) {
      fail(Failure("update_changed"))
      acknowledgement()
    }
    func showUpdaterError(_ error: Error, acknowledgement: @escaping () -> Void) {
      fail(error)
      acknowledgement()
    }
    func showDownloadInitiated(cancellation: @escaping () -> Void) {}
    func showDownloadDidReceiveExpectedContentLength(_ expectedContentLength: UInt64) {}
    func showDownloadDidReceiveData(ofLength length: UInt64) {}
    func showDownloadDidStartExtractingUpdate() {}
    func showExtractionReceivedProgress(_ progress: Double) {}
    func showReady(toInstallAndRelaunch reply: @escaping (SPUUserUpdateChoice) -> Void) {
      Task {
        guard let owner = member, owner.installing else { reply(.dismiss); return }
        do {
          if owner.connecting || (unattended && !owner.idleForInstall) { throw Failure("update_busy") }
          var intent = expected
          let prefs = UserDefaults.standard
          ticket = UUID().uuidString.lowercased().replacingOccurrences(of: "-", with: "")
          intent["transaction"] = .string(ticket)
          intent["restore"] = .bool((prefs.object(forKey: "updates.restore") as? Bool) ?? true)
          intent["silent"] = .bool(unattended)
          let worker = try await UpdateGuard.backup(id: ticket, old: owner.remote["build"].int,
            build: expected["build"]?.int ?? 0, silent: unattended)
          _ = try await owner.api.call("updateArm", intent)
          if unattended && !owner.idleForInstall { throw Failure("update_busy") }
          prefs.set(["id": ticket, "build": expected["build"]?.int ?? 0], forKey: "updates.ticket")
          try UpdateGuard.arm(worker)
          authorized = true
          reply(.install)
        } catch {
          reply(.dismiss)
          fail(error)
        }
      }
    }
    func showInstallingUpdate(withApplicationTerminated applicationTerminated: Bool,
                              retryTerminatingApplication: @escaping () -> Void) {}
    func showUpdateInstalledAndRelaunched(_ relaunched: Bool, acknowledgement: @escaping () -> Void) {
      acknowledgement()
    }
    func dismissUpdateInstallation() {
      if !authorized && member?.installing == true { fail(Failure("update_changed")) }
    }
  }
#endif
