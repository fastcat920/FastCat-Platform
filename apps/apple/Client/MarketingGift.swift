import SwiftUI

extension Value {
  var giftBenefits: String {
    let offer = self["offer"]
    if offer["kind"].string == "legacy_reset" { return tr("历史流量重置") }
    return offer["kind"].string == "balance" ? offer["amount"].price : offer["benefit"].benefitLabel
  }

  var giftAction: String {
    switch self["mode"].string {
    case "activate": tr("开通套餐")
    case "renew": tr("续期当前套餐")
    case "defer": tr("预约切换套餐")
    case "balance": tr("转入余额")
    case "duration": tr("延长有效期")
    case "traffic": tr("增加流量")
    default: ""
    }
  }
}

struct GiftRedemption: View {
  @EnvironmentObject private var model: Member
  @State private var code = ""
  @State private var preview: Value?
  @State private var busy = false
  private var clean: String { code.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    Block {
      if let value = preview {
        Text(value.name + " · ••••" + value["suffix"].string).font(.headline)
        DetailRow(value.giftAction, value: value.giftBenefits)
        if !value.localized("plan_name").isEmpty {
          Text(value.localized("plan_name")).font(.headline)
        }
        if value["mode"].string == "defer" {
          Text(tr("原套餐到期后切换，续费将顺延。当前到期日 ") + value["previous"].date)
            .foregroundStyle(.secondary)
        }
        if value["until"].int > 0 { DetailRow(tr("预计到期时间"), value: value["until"].date) }
        FCButtonGroup {
          Button(tr("确认兑换")) { Task { await submit(value) } }.clientRowAction(primary: true, loading: busy)
          Button(tr("取消")) { preview = nil }.fcAction(.neutral, size: .medium)
        }
      } else {
        SecureField(tr("礼品卡兑换码"), text: $code).autocorrectionDisabled()
        Button(tr("预览权益")) { Task { await submit(nil) } }
          .clientRowAction(loading: busy).disabled(clean.isEmpty)
      }
    }.disabled(busy)
    Action(title: tr("礼品卡记录"), icon: "list.bullet") { model.sheet = .giftHistory }.disabled(busy)
  }

  private func submit(_ value: Value?) async {
    guard !busy, !clean.isEmpty else { return }
    busy = true
    defer { busy = false }
    let generation = model.sessionGeneration
    do {
      if let value {
        _ = try await model.api.call("redeem", [
          "code": .string(clean), "expected": value["version"], "expires": value["expires"],
          "defer": .bool(value["mode"].string == "defer")
        ])
        guard generation == model.sessionGeneration else { return }
        code = ""
        preview = nil
        await model.reload()
        if model.sheet == .redeem { model.sheet = .giftHistory }
      } else {
        let next = try await model.api.call("giftPreview", ["code": .string(clean)])
        guard !next.giftAction.isEmpty, !next["version"].string.isEmpty else { throw Failure("reconfirm") }
        if generation == model.sessionGeneration { preview = next }
      }
    } catch {
      guard generation == model.sessionGeneration else { return }
      preview = nil
      if (error as? Failure)?.code == "reconfirm" { model.message = tr("权益已变化，请重新预览。") }
      else { model.handle(error) }
    }
  }
}

struct GiftHistory: View {
  var body: some View {
    OfferRecords(endpoint: "giftHistory") { row in
      Block {
        Text(row.name + " · ••••" + row["suffix"].string).font(.headline)
        DetailRow(row["redeemed"].date, value: row.giftBenefits)
        if row["state"].string == "waiting" {
          DetailRow(tr("待生效"), value: row["scheduled"].date)
          Text(tr("续费将顺延")).font(.footnote).foregroundStyle(.secondary)
        } else {
          Text(tr("已生效")).foregroundStyle(.secondary)
        }
      }
    }
  }
}

