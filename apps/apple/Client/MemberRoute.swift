import Foundation

extension Member {
  func setRoutingMode(_ mode: String) async {
    guard signedIn, !connecting, !changingMode, ["rule","global"].contains(mode) else { return }
    changingMode = true
    defer { changingMode = false }
    let generation = sessionGeneration
    do {
      let prefs = try await api.call("toolChange", ["action": "mode", "mode": .string(mode)])
      guard generation == sessionGeneration, signedIn else { return }
      #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
        if tunnelActive && connected {
          let reply = await vpn.routeStatus("sync-tools")
          guard generation == sessionGeneration, signedIn else { return }
          if reply?["ok"].flag != true {
            _ = try await api.call("toolUndo")
            let restored = await vpn.routeStatus("sync-tools")
            message = restored?["ok"].flag == true ? tr("同步失败，已恢复原设置") : tr("已恢复本地设置，请重新连接以同步隧道")
            return
          }
        }
      #endif
      routingMode = prefs["mode"].string
    } catch { if generation == sessionGeneration { handle(error) } }
  }

  #if FCP_SYSTEM_TUNNEL
    private func restoreTransport(_ value: String) {
      useTunnel = value == "tun"
    }
    func changeTransport(_ transport: String) async {
      guard signedIn, !local, !connected, !connecting, !changingMode, !pendingRestore, !recovering else { return }
      let generation = sessionGeneration
      changingMode = true
      defer { changingMode = false }
      do {
        let result = try await api.call("toolChange", ["action":"transport", "transport":.string(transport)])
        if generation == sessionGeneration { restoreTransport(result["transport"].string) }
      } catch { if generation == sessionGeneration { handle(error) } }
    }
  #endif

  func restoreChoice(_ state: Value) {
    #if FCP_SYSTEM_TUNNEL
      if !connected { restoreTransport(state["transport"].string) }
    #endif
    if !state["route_mode"].string.isEmpty { routingMode = state["route_mode"].string }
    selected = state["preferred_line"].string
    group = state["preferred_group"].string
    savedName = state["preferred_name"].string
  }

  private func preference(_ id: String, _ groupID: String) -> String {
    if !groupID.isEmpty {
      let names = [
        network["groups"].items.first { $0.id == groupID }?.name,
        network["sections"].items.first { $0.id == groupID }?.name,
        groupID == group ? savedName : nil,
      ]
      let name = names.compactMap { $0 }.first { !$0.isEmpty && $0 != groupID }
      return [tr(FCBrand.group), name].compactMap { $0 }.joined(separator: " · ")
    }
    guard !id.isEmpty else { return tr(FCBrand.auto) }
    let name = network["lines"].items.first { $0.id == id }?.name ?? (id == selected ? savedName : "")
    return name.isEmpty || name == id ? tr(FCBrand.fixed) : tr(FCBrand.fixed) + " · " + name
  }

  var chosen: String { preference(selected, group) }
  // Report the negotiated node only while the link is established.
  var connectedRouteName: String {
    guard connected, !connecting, !recovering, switchingTo.isEmpty else { return "" }
    #if os(macOS) && !FCP_MAC_TUNNEL
      if pendingRestore { return "" }
    #endif
    return actualName
  }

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
    return tr(FCBrand.connected)
  }

  func applyLink(_ response: Value) {
    connected = response["connected"].flag
    if !response["route_mode"].string.isEmpty { routingMode = response["route_mode"].string }
    actualID = response["line"].string
    actualName = response["name"].string
    recovering = response["recovering"].flag
    #if os(macOS) && !FCP_MAC_TUNNEL
      endpoint = response["proxy"].string
      if response["proxy_warning"].flag { message = tr("代理设置发生变化，请检查系统代理。") }
    #endif
  }

  #if !targetEnvironment(simulator) && (!os(macOS) || FCP_MAC_TUNNEL || FCP_SYSTEM_TUNNEL)
    func refreshTunnelStatus() async {
      guard let info = await vpn.routeStatus(), signedIn, vpn.connected else { return }
      if !changingMode && !info["route_mode"].string.isEmpty { routingMode = info["route_mode"].string }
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
    guard signedIn, !connected else { return }
    if failure.code == "group_empty" || failure.code == "group_unreachable" {
      failedGroup = true
    } else {
      handle(error)
    }
  }

  private func startLink() async throws {
    #if FCP_SYSTEM_TUNNEL
      if tunnelActive {
        try await vpn.start(line: selected, group: group)
        guard signedIn else { vpn.disconnect(); return }
        connected = vpn.connected
        await refreshTunnelStatus()
        return
      }
    #endif
    #if targetEnvironment(simulator) || (os(macOS) && !FCP_MAC_TUNNEL)
      #if targetEnvironment(simulator)
        guard local else { throw Failure("simulator") }
      #endif
      var args: Fields = ["mode": .string(mode), "line": .string(selected), "group": .string(group)]
      #if os(macOS) && !FCP_MAC_TUNNEL
        args["system"] = .bool(!local)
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

  func applyToolChanges() async {
    guard signedIn, connected, !connecting else { return }
    let generation = sessionGeneration
    await toggle()
    guard signedIn, generation == sessionGeneration, !connected, !connecting else { return }
    await toggle()
  }

  func toggle() async {
    guard signedIn, !changingMode, !connecting else { return }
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
        #if FCP_SYSTEM_TUNNEL
          if tunnelActive { try await vpn.stopForSwitch(); applyLink(.none); return }
        #endif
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
      #if FCP_SYSTEM_TUNNEL
        if tunnelActive {
          let lost = connected && !vpn.connected
          connected = vpn.connected
          if connected { await refreshTunnelStatus() }
          else if lost { await reportConnectionFailure(Failure("tunnel_interrupted")) }
          return
        }
      #endif
      guard connected else { return }
      do {
        let status = try await api.call("health")
        guard generation == sessionGeneration, !connecting else { return }
        applyLink(status)
        if !connected { await reportConnectionFailure(Failure("tunnel_interrupted")) }
      } catch {
        guard generation == sessionGeneration, !connecting else { return }
        applyLink(.none)
        await reportConnectionFailure(error)
      }
    #else
      let lost = connected && !vpn.connected
      connected = vpn.connected
      if connected { await refreshTunnelStatus() }
      else if lost { await reportConnectionFailure(Failure("tunnel_interrupted")) }
    #endif
  }

  func choose(_ id: String, group newGroup: String = "", connect: Bool = false) async {
    guard signedIn, !connecting, !changingMode else { return }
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
        #if FCP_SYSTEM_TUNNEL
          if live && tunnelActive { try await vpn.stopForSwitch() }
        #endif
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
          #if FCP_SYSTEM_TUNNEL
            if tunnelActive { connected = vpn.connected; await refreshTunnelStatus() }
          #endif
        #else
          connected = vpn.connected
        #endif
      }
      if (error as? Failure)?.code == "unauthorized" || (!live && !connect) { handle(error) }
      else { await reportConnectionFailure(error) }
    }
  }
}
