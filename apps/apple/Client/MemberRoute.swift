import Foundation

extension Member {
  func restoreChoice(_ state: Value) {
    selected = state["preferred_line"].string
    group = state["preferred_group"].string
    savedName = state["preferred_name"].string
  }

  private func preference(_ id: String, _ groupID: String) -> String {
    if !groupID.isEmpty {
      let name = network["groups"].items.first { $0.id == groupID }?.name ?? ""
      if !name.isEmpty { return name + " · " + tr(FCBrand.group) }
      if groupID == group, !savedName.isEmpty, savedName != groupID { return savedName + " · " + tr(FCBrand.group) }
      return tr("分组优选")
    }
    guard !id.isEmpty else { return tr(FCBrand.auto) }
    let name = network["lines"].items.first { $0.id == id }?.name ?? (id == selected ? savedName : "")
    return name.isEmpty ? tr(FCBrand.fixed) : tr(FCBrand.fixed) + " · " + name
  }

  var chosen: String { preference(selected, group) }
  var selectionMessage: String {
    if selectionProblem == "group_empty" && network["groups"].items.contains(where: {
      $0.id == group && $0["manual_only"].flag
    }) {
      return tr("选中的分组已关闭自动优选，请手动选择节点。")
    }
    return Failure(selectionProblem).localizedDescription
  }
  var selectionProblem: String {
    let code = network["unavailable"].string
    if !code.isEmpty { return code }
    if group.isEmpty && selected.isEmpty && network["manual_only"].flag { return "manual_only" }
    if !group.isEmpty && !network["sections"].items.contains(where: {
      $0.id == group && !$0["lines"].items.isEmpty
    }) {
      return "group_empty"
    }
    if !selected.isEmpty && !network["lines"].items.contains(where: { $0.id == selected }) {
      return "no_line"
    }
    return ""
  }
  var connectionTitle: String {
    #if os(macOS) && !FCP_MAC_TUNNEL
      if pendingRestore { return tr("正在恢复连接") }
    #endif
    if !switchingTo.isEmpty { return tr("正在切换线路…") }
    if connecting { return tr("请稍候…") }
    if recovering { return tr("正在恢复连接") }
    if !connected { return tr("未连接") }
    return actualName.isEmpty ? tr("已连接") : tr("已连接 · ") + actualName
  }

  func applyLink(_ response: Value) {
    connected = response["connected"].flag
    actualID = response["line"].string
    actualName = response["name"].string
    recovering = response["recovering"].flag
    #if os(macOS) && !FCP_MAC_TUNNEL
      endpoint = response["proxy"].string
      if response["proxy_warning"].flag { message = tr("代理设置发生变化，请检查系统代理。") }
    #endif
  }

  #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL)
    func refreshTunnelStatus() async {
      guard let info = await vpn.routeStatus(), signedIn, vpn.connected else { return }
      actualID = info["line"].string
      actualName = info["name"].string
      recovering = info["recovering"].flag
    }
  #endif

  func reportConnectionFailure(_ error: Error) async {
    guard signedIn, !Task.isCancelled else { return }
    if connected {
      message = actualName.isEmpty ? tr("切换未完成，原连接仍可用") : tr("切换未完成，仍连接至") + actualName
      return
    }
    actualID = ""
    actualName = ""
    recovering = false
    guard !group.isEmpty, let failure = error as? Failure,
      ["group_empty", "group_unreachable", "no_line", "unavailable", "timeout"].contains(failure.code)
    else { handle(error); return }
    // The OS VPN API can report a generic timeout. Check for a more specific
    // entitlement failure before suggesting a different group.
    if failure.code != "group_empty" && failure.code != "group_unreachable" {
      do {
        try await refresh()
      } catch let failure as Failure where failure.code == "unauthorized" {
        handle(failure)
        return
      } catch {}
      if !network["unavailable"].string.isEmpty {
        handle(Failure(network["unavailable"].string))
        return
      }
    }
    if signedIn && !group.isEmpty && !connected { failedGroup = true }
  }

  private func startLink() async throws {
    #if targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
      #if targetEnvironment(simulator)
        guard local else { throw Failure("simulator") }
      #endif
      var args: Fields = ["mode": .string(mode), "line": .string(selected), "group": .string(group)]
      #if os(macOS) && !FCP_MAC_TUNNEL
        args["system"] = .bool(!local && systemProxy)
      #endif
      let state = try await api.call("connect", args)
      applyLink(state)
    #else
      try await vpn.start(line: selected, group: group)
      guard signedIn else { vpn.disconnect(); return }
      connected = vpn.connected
      await refreshTunnelStatus()
    #endif
  }

  func toggle() async {
    guard signedIn, !connecting else { return }
    #if os(macOS) && !FCP_MAC_TUNNEL
      if pendingRestore { await cancelResume(); return }
    #endif
    connecting = true
    failedGroup = false
    defer { connecting = false }
    do {
      if !connected {
        try await startLink()
        return
      }
      #if targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
        applyLink(try await api.call("disconnect"))
      #else
        try await vpn.stopForSwitch()
        applyLink(.none)
      #endif
    } catch {
      if connected { handle(error) } else { await reportConnectionFailure(error) }
    }
  }

  func health() async {
    guard signedIn, !connecting else { return }
    let generation = sessionGeneration
    #if targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
      guard connected else { return }
      do {
        let status = try await api.call("health")
        guard generation == sessionGeneration, !connecting else { return }
        applyLink(status)
        if !connected { await reportConnectionFailure(Failure("no_line")) }
      } catch {
        guard generation == sessionGeneration, !connecting else { return }
        applyLink(.none)
        await reportConnectionFailure(error)
      }
    #else
      let lost = connected && !vpn.connected
      connected = vpn.connected
      if connected { await refreshTunnelStatus() }
      else if lost { await reportConnectionFailure(Failure("no_line")) }
    #endif
  }

  func choose(_ id: String, group newGroup: String = "", connect: Bool = false) async {
    guard signedIn, !connecting else { return }
    let live = connected
    #if os(macOS) && !FCP_MAC_TUNNEL
      if pendingRestore { await cancelResume() }
    #endif
    if selected == id, group == newGroup {
      sheet = nil
      if connect && !live { await toggle() }
      return
    }
    connecting = true
    failedGroup = false
    if live { switchingTo = preference(id, newGroup) }
    sheet = nil
    let generation = sessionGeneration
    defer { connecting = false; switchingTo = "" }
    do {
      // select validates the fresh device network first. An in-process
      // session switches transport in the SDK. A separate system provider
      // reads the saved choice only after the previous tunnel has stopped.
      let next = try await api.call("select", ["line": .string(id), "group": .string(newGroup)])
      guard generation == sessionGeneration, signedIn else { return }
      restoreChoice(next)
      #if targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
        applyLink(next)
      #else
        if live {
          try await vpn.stopForSwitch()
          applyLink(.none)
        }
      #endif
      if (live || connect) && !connected && signedIn && generation == sessionGeneration {
        try await startLink()
      }
    } catch {
      guard generation == sessionGeneration, signedIn else { return }
      if let status = try? await api.call("status") {
        restoreChoice(status)
        #if targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
          applyLink(status)
        #else
          connected = vpn.connected
        #endif
      }
      if (error as? Failure)?.code == "unauthorized" || (!live && !connect) { handle(error) }
      else { await reportConnectionFailure(error) }
    }
  }
}
