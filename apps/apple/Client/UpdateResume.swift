#if os(macOS) && !FCP_MAC_TUNNEL
  import Foundation

  extension Member {
    func consumeUpdateReceipt() async {
      let prefs = UserDefaults.standard
      guard let receipt = prefs.dictionary(forKey: "updates.ticket") else { return }
      prefs.removeObject(forKey: "updates.ticket")
      guard let id = receipt["id"] as? String, let build = receipt["build"] as? Int else { return }
      var reverted = false
      #if canImport(Sparkle)
        reverted = UpdateGuard.rolledBack(id)
        if reverted {
          prefs.set(build, forKey: "updates.failed")
          message = tr("新版本启动异常，已恢复旧版本。")
        } else if build == remote["build"].int {
          UpdateGuard.mark(id, "healthy")
        }
      #endif
      guard build == remote["build"].int || reverted else {
        _ = try? await api.call("updateDiscard")
        return
      }
      guard signedIn else { return }
      let response = try? await api.call("updateResume", ["transaction": .string(id), "rollback": .bool(reverted)])
      guard response?["pending"].flag == true else { return }
      pendingRestore = true
      let generation = sessionGeneration
      restoreTask = Task {
        while !Task.isCancelled && signedIn && generation == sessionGeneration && pendingRestore {
          do {
            let result = try await api.call("updateReconnect")
            guard !Task.isCancelled, generation == sessionGeneration, pendingRestore else { return }
            let delay = result["retry"].int
            if delay > 0 {
              try await Task.sleep(nanoseconds: UInt64(delay) * 1_000_000_000)
              continue
            }
            pendingRestore = false
            systemProxy = result["system"].flag
            applyLink(result["state"])
            restoreChoice(result["state"])
            return
          } catch {
            guard !Task.isCancelled, generation == sessionGeneration, pendingRestore else { return }
            pendingRestore = false
            await reportConnectionFailure(error)
            return
          }
        }
      }
    }
    func cancelResume() async {
      restoreTask?.cancel()
      restoreTask = nil
      pendingRestore = false
      // A connection may have completed just before cancellation.
      _ = try? await api.call("disconnect")
      applyLink(.none)
    }
  }
#endif
