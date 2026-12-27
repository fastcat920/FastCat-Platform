#if FCP_DESK
  import SwiftUI

  struct DeskDiagnosisView: View {
    let report: Value
    let orders: Bool
    let insert: (String) -> Bool

    @Environment(\.dismiss) private var dismiss
    @State private var tooLong = false
    private var deadline: Int { report["authorized_until"].int }
    private var valid: Bool { deadline > Int(Date().timeIntervalSince1970) }

    private var orderStatus: String {
      switch report["last_order"].string {
      case "pending": tr("待支付")
      case "paid": tr("已支付")
      case "expired": tr("已过期")
      case "cancelled", "canceled": tr("已取消")
      case "refunded": tr("已退款")
      default: tr("无")
      }
    }

    private func row(_ title: String, _ value: String) -> some View {
      HStack(alignment: .firstTextBaseline) {
        Text(title).foregroundStyle(.secondary)
        Spacer()
        Text(value).multilineTextAlignment(.trailing)
      }.accessibilityElement(children: .combine)
    }

    private func stamp(_ field: String) -> String {
      Date(timeIntervalSince1970: Double(report[field].int))
        .formatted(date: .abbreviated, time: .standard)
    }

    private var plan: some View {
      Section {
        row(tr("套餐"), report["issue"].string == "no_plan" ? tr("未开通") : report["plan"].string)
        if report["issue"].string != "no_plan" {
          row(tr("到期时间"), stamp("expires"))
          row(tr("可用流量"), report["remaining"].bytes + " / " + report["quota"].bytes)
          if report["reset_at"].int > 0 { row(tr("下次重置"), stamp("reset_at")) }
          let limit = report["limit"].int
          row(
            tr("设备"), String(report["devices"].int) + " / " + (limit > 0 ? String(limit) : tr("不限"))
          )
          row(
            tr("可用 / 启用 / 授权节点"),
            ["available", "enabled", "lines"].map { String(report[$0].int) }.joined(
              separator: " / "))
        }
        if orders && !report["last_order"].string.isEmpty {
          row(tr("最近订单"), orderStatus)
        }
      }
    }

    var body: some View {
      NavigationContainer {
        List {
          if valid {
            Section(tr("仅供坐席参考")) {
              Text(report["finding"].string).font(.headline)
              if !report["refresh_state"].string.isEmpty { Text(report["refresh_state"].string) }
              Text(report["advice"].string)
              row(tr("检查时间"), stamp("checked_at"))
              row(tr("授权至"), stamp("authorized_until"))
            }
            plan
            Section(tr("建议回复")) {
              Text(report["reply"].string)
              Button(tr("填入草稿")) {
                guard valid else {
                  dismiss()
                  return
                }
                if insert(report["reply"].string) { dismiss() } else { tooLong = true }
              }.disabled(report["reply"].string.isEmpty)
            }
          }
        }
        .navigationTitle(tr("VPN 排查")).navigationBarTitleDisplayMode(.inline)
        .toolbar {
          ToolbarItem(placement: .cancellationAction) {
            Button(tr("关闭")) { dismiss() }
          }
        }
      }
      .task(id: deadline) {
        let remaining = max(0, Double(deadline) - Date().timeIntervalSince1970)
        do {
          try await Task.sleep(nanoseconds: UInt64(min(remaining, 300) * 1_000_000_000))
          if !Task.isCancelled { dismiss() }
        } catch {}
      }
      .alert(tr("草稿过长，请先精简内容"), isPresented: $tooLong) { Button(tr("确定")) {} }
    }
  }
#endif
