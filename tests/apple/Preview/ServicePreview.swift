import SwiftUI

/// Offline fixtures for the eight service screens. Never call the production SDK.
struct ServicePreview: View {
  let scenario: String

  var body: some View {
    Group {
      switch scenario {
      case "service-devices": DeviceManagement().navigationTitle(tr("设备管理"))
      case "service-orders": SheetView(page: .orders).navigationTitle(tr("订单记录"))
      case "service-traffic": ToolScreen(page: .traffic)
      case "service-guides": ToolScreen(page: .documents)
      case "service-dns": ToolScreen(page: .dns)
      case "service-status": ToolScreen(page: .status)
      case "service-network", "service-network-offline": ToolScreen(page: .lines)
      case "service-media", "service-media-saved": ToolScreen(page: .media)
      default: EmptyView()
      }
    }.navigationBarTitleDisplayMode(.inline)
  }

  nonisolated static var overview: Value {
    var fields = API.overview.fields
    var account = API.overview["account"].fields
    account["devices"] = 5
    fields["account"] = .object(account)
    fields["devices"] = .array([
      .object(["current": true, "id": "demo1001", "name": "iPhone", "platform": "ios", "version": "1.2.0",
               "state": "online", "last_online": 1_798_620_000, "last_seen": 1_798_620_000, "vpn_state": "online",
               "os_version": "18.3", "location": "测试区域", "location_en": "Example region", "isp": "Example ISP",
               "located_at": 1_798_618_000]),
      .object(["id": "demo1004", "name": "Office PC", "platform": "windows", "version": "1.2.0",
               "state": "online", "last_online": 1_798_620_000, "vpn_state": "offline"]),
      .object(["id": "demo1002", "name": "MacBook Pro 14-inch", "platform": "macos", "version": "1.1.0",
               "state": "offline", "last_online": 1_798_600_000, "vpn_state": "offline"]),
    ])
    fields["removed_devices"] = .array([
      .object(["id": "demo1003", "name": "Living Room TV", "platform": "tvos", "state": "removed", "removed_at": 1_798_500_000]),
    ])
    return .object(fields)
  }

  nonisolated static func reply(_ op: String, _ args: Fields = [:]) -> Value? {
    switch op {
    case "overview": return overview
    case "order": return reply("orders")?.items.first { $0.id == args["id"]?.string }
    case "paymentMethods": return .array([.object(["name":"Example","channel":"test","revision":1])])
    case "orders":
      return .array([
        .object(["id": "demo-1", "order_no": "FC20261231000001", "created": 1_798_620_000, "state": "pending",
                 "quote": .object(["plan_name": "家庭共享套餐", "plan_name_en": "Family subscription with additional devices",
                                    "kind": "renew", "action": "purchase", "months": 12, "original": 25000, "plan_quota": 53_687_091_200, "coupon":1100, "final": 23900, "payable": 23900])]),
        .object(["id": "demo-2", "order_no": "FC20261230000002", "created": 1_798_600_000, "state": "paid",
                 "quote": .object(["action": "deposit", "final": 5000, "payable": 5000])]),
      ])
    case "traffic":
      return .object(["quota": 53_687_091_200, "used": 8_589_934_592, "days": .array([
        .object(["day": "2026-12-30", "up": 104_857_600, "down": 1_073_741_824, "billed": 2_357_198_848]),
        .object(["day": "2026-12-29", "up": 2_000_000, "down": 4_100_000, "billed": 6_100_000]),
      ])])
    case "content":
      return .array([
        .object(["kind": "guide", "id": "1", "category": "使用教程", "title": "第一次连接", "reader":"<h1>第一次连接</h1><p>示例正文</p>", "updated": 1_798_620_000]),
        .object(["kind": "guide", "id": "2", "category": "使用教程", "title": "如何在其他设备使用同一账号登录", "updated": 1_798_610_000]),
        .object(["kind": "guide", "id": "3", "category": "常见问题", "title": "连接缓慢怎么办？"]),
      ])
    case "tools","dnsPreferences":
      return .object(["dns":"https://dns.example.invalid/query,1.1.1.1","noAAAA":true,"dnsDisabled":.bool(args["defaults"]?.flag ?? false),"noIPv6":false,"dnsMode":"fake-ip","proxyDNS":"https://proxy.example.invalid/query","bootstrap":"1.1.1.1","fallback":"tls://8.8.4.4"])
    case "checkResolvers": return .object(["ok":true])
    case "toolChange":return .object(args)
    case "diagnosticHistory":return .object([:])
    case "mediaList", "mediaChoice":
      let names=Value.array(["Netflix","Disney+","YouTube Premium","Prime Video","Max","Apple TV+","BBC iPlayer","DAZN","Crunchyroll","TikTok","ChatGPT","Claude","Gemini","Microsoft Copilot","Grok","Google AI Studio"])
      let old=UserDefaults.standard.string(forKey:"Scenario") == "service-media-saved"
      let custom=args["custom"]?.flag ?? old
      return .object(["services":names,"custom":.bool(custom),
        "selected":custom && args["services"] != nil ? args["services"]! : .array(["Netflix","Disney+","Old target"]),
        "snapshot":old && op=="mediaList" ? (reply("mediaCheck") ?? .none) : .none])
    case "toolStatus", "lineCheck", "mediaCheck":
      let media = op == "mediaCheck"
      let first: Value = media ? "Netflix" : "VPN"
      let second: Value = media ? "Disney+" : "DNS"
      let group:Value = media ? "流媒体" : op == "lineCheck" ? "网络类型" : "代理与系统"
      return .object(["report":"Example only", "passed": 1, "warning": 1, "failed": 0, "skipped": 0, "checkedAt": 1_798_620_000,
                      "items": .array([
                        .object(["service": first, "status": "ok", "ms": 18, "section": group]),
                        .object(["service": second, "status": "restricted", "detail": "访问受限", "ms": 81, "section": group]),
                      ])])
    default: return nil
    }
  }
}
