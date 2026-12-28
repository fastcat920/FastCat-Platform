import SwiftUI

struct ReferralTerms: View {
  let wallet: Value
  private var rule: Value { wallet["invitation"] }
  private var scope: String {
    let orders = rule["kinds"].items.map { Value.object(["kind": $0]).orderType }
    if !orders.isEmpty { return orders.joined(separator: " / ") }
    return wallet["all_orders"].flag ? tr("每次付费购买") : tr("首次付费")
  }

  var body: some View {
    if wallet["pending_commission"].int > 0 {
      DetailRow(tr("待结算"), value: wallet["pending_commission"].price)
    }
    if wallet["commission_debt"].int > 0 {
      DetailRow(tr("退款待抵扣"), value: wallet["commission_debt"].price)
    }
    if !rule["no_withdrawal"].flag && rule["min_withdrawal"].int > 0 {
      DetailRow(tr("最低提现"), value: rule["min_withdrawal"].price)
    }
    if !wallet["invite_disabled"].flag && !rule.fields.isEmpty {
      let delay = rule["delay_days"].int
      Text(scope + " · " + (delay > 0 ? String(delay) + tr(" 天后结算") : tr("即时结算")))
        .font(.subheadline).foregroundStyle(.secondary)
      if rule["minimum"].int > 0 { DetailRow(tr("最低计佣金额"), value: rule["minimum"].price) }
      if rule["monthly_cap"].int > 0 { DetailRow(tr("月度返佣上限"), value: rule["monthly_cap"].price) }
      if rule["months"].int > 0 { DetailRow(tr("计佣期限"), value: tr("{0} 个月", rule["months"].int)) }
      if rule["max_orders"].int > 0 { DetailRow(tr("每位好友计佣上限"), value: String(rule["max_orders"].int)) }
      if !rule["inviter"].benefitLabel.isEmpty {
        DetailRow(tr("好友首次付费，你获得"), value: rule["inviter"].benefitLabel)
      }
      if !rule["invitee"].benefitLabel.isEmpty {
        DetailRow(tr("好友首次付费，好友获得"), value: rule["invitee"].benefitLabel)
      }
    }
  }
}

struct RewardHistory: View {
  var body: some View {
    OfferRecords(endpoint: "rewards") { row in
      Block {
        let state = row["state"].string
        let status = [
          "pending": tr("待结算"), "settled": tr("已结算"), "adjusted": tr("已调整"),
          "cancelled": tr("已撤销")
        ][state] ?? row["state"].status
        DetailRow(row["invited"].string, value: row["net"].price).font(.headline)
        DetailRow(row["created"].date, value: status)
        if state == "pending" { DetailRow(tr("预计结算"), value: row["due"].date) }
        if state != "cancelled" && !row["bonus"].benefitLabel.isEmpty {
          DetailRow(tr("加赠"), value: row["bonus"].benefitLabel)
        }
        let diff = row["original"].int - row["net"].int
        if diff > 0 { DetailRow(tr("退款扣减"), value: Value.number(diff).price) }
      }
    }
  }
}

