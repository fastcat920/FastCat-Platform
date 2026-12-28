import SwiftUI

#if os(macOS)
  import AppKit
#elseif os(iOS)
  import UIKit
#endif

struct Checkout: View {
  @EnvironmentObject private var model: Member
  @State private var quotes = [Int: Value]()
  @State private var selected = 0
  @State private var key = UUID().uuidString
  @State private var busy = false
  @State private var pending: Value?
  @State private var rendering = false
  private var quote: Value? { quotes[selected] }
  private var applicableCoupons: [Value] {
    let period =
      selected == 0
      ? (model.checkoutMonths > 0 ? model.checkoutMonths : periods.first ?? 0) : selected
    return model.snapshot["coupons"].items.filter {
      $0.fits(plan: model.product.planID, months: period) || $0.id == model.coupon
    }
  }
  private var periods: [Int] {
    if model.deposit > 0 { return [0] }
    let offered = model.product["offer"]["periods"].items
    let terms = offered.isEmpty ? model.product["prices"].items : offered
    return terms.map { $0["months"].int }.filter { $0 > 0 }.sorted()
  }
  func cart(_ n: Int) -> Fields {
    if model.deposit > 0 { return ["action": "deposit", "amount": .number(model.deposit)] }
    return [
      "action": "purchase", "plan": model.product["plan"],
      "months": .number(n), "coupon": .string(model.coupon),
    ]
  }
  func reload() async {
    rendering = true
    defer { if !Task.isCancelled { rendering = false } }
    quotes = [:]
    var next = [Int: Value]()
    do {
      for n in periods {
        try Task.checkCancellation()
        do { next[n] = try await model.api.call("quote", cart(n)) } catch let e as Failure
          where e.code == "coupon_ineligible"
        { continue }
      }
      try Task.checkCancellation()
      quotes = next
      if next[selected] == nil {
        selected =
          next[model.checkoutMonths] == nil ? (next.keys.sorted().first ?? 0) : model.checkoutMonths
      }
      if next.isEmpty && !model.coupon.isEmpty && model.coupon != "-" {
        model.coupon = ""
        model.message = tr("此优惠券不适用于当前订单")
      }
      key = UUID().uuidString
    } catch { if !Task.isCancelled { model.handle(error) } }
  }
  func submit() async {
    guard let q = quote, !busy else { return }
    busy = true
    defer { busy = false }
    do {
      let order = try await model.api.call(
        "checkout",
        [
          "cart": .object(cart(selected)), "expected": q["version"], "expires": q["valid_until"],
          "key": .string(key),
        ])
      if order["state"].string == "paid" {
        model.sheet = nil
        await model.reload()
      } else {
        pending = order
      }
    } catch {
      if let failure = error as? Failure,
        ["reconfirm", "coupon_ineligible", "quote_expired"].contains(failure.code)
      {
        model.message = tr("价格或优惠已变化，请核对后重新提交。")
        await model.reload()
        if let current = model.catalog.first(where: { $0.planID == model.product.planID }) {
          model.product = current
        }
        if !model.coupon.isEmpty && model.coupon != "-" && failure.code == "coupon_ineligible" {
          model.coupon = ""
        } else {
          await reload()
        }
      } else {
        model.handle(error)
      }
    }
  }
  var body: some View {
    ToolForm {
      if let order = pending {
        OrderView(order: order) {
          model.sheet = nil
          await model.reload()
        }
      } else {
        if model.deposit == 0 {
          Block {
            DetailRow(model.product.name, value: tr("{0} / 月", model.product["quota"].bytes))
              .font(.headline)
          }
          #if os(iOS)
            Section {
              priceRows
            } header: {
              Text(tr("选择周期")).textCase(nil)
            }
          #else
            Text(tr("选择周期")).foregroundStyle(.secondary)
            LazyVGrid(
              columns: [GridItem(.adaptive(minimum: periodWidth), spacing: 10)], spacing: 10
            ) { priceRows }
          #endif
          if !applicableCoupons.isEmpty {
            Picker(tr("优惠券"), selection: $model.coupon) {
              Text(tr("自动选择最优优惠")).tag("")
              Text(tr("不使用优惠券")).tag("-")
              ForEach(
                applicableCoupons,
                id: \.id
              ) { v in Text(v["title"].string).tag(v.id) }
            }.disabled(busy)
          }
        }
        if rendering {
          ProgressView().frame(maxWidth: .infinity)
        } else if let q = quote {
          Block {
            DetailRow(tr("订单类型"), value: q.orderType)
            CampaignInfo(offer: q)
            if q["previous_until"].int > 0 {
              DetailRow(tr("原到期时间"), value: q["previous_until"].date)
            }
            if q["estimated_until"].int > 0 {
              DetailRow(tr("预计到期时间"), value: q["estimated_until"].date)
            }
            PlanChangeSummary(quote: q, state: "pending")
            DetailRow(
              model.deposit > 0 ? tr("充值金额") : tr("套餐原价"),
              value: q["original"].price)
            ForEach(["activity", "member", "coupon", "credit", "balance"], id: \.self) { field in
              if q[field].int > 0 {
                DetailRow(
                  [
                    "activity": tr("活动优惠"), "coupon": tr("优惠券"), "member": tr("会员折扣"),
                    "credit": tr("旧套餐折抵"), "balance": tr("余额抵扣"),
                  ][field]
                    ?? ""
                ) {
                  Text("−\(q[field].price)").foregroundStyle(.green)
                }
              }
            }
            #if !os(iOS)
              Divider()
            #endif
            DetailRow(tr("还需支付"), value: q["payable"].price).font(.headline)
            Button {
              Task { await submit() }
            } label: {
              Text(busy ? tr("正在提交…") : tr("提交订单")).frame(maxWidth: .infinity)
            }
            .clientPrimaryAction().disabled(
              busy || q["change"]["method"].string == "unverified")
          }
        } else {
          Text(tr("没有可用报价，请更换优惠券或刷新。"))
          Button(tr("刷新报价")) { Task { await reload() } }
        }
      }
    }.task(id: model.coupon) { await reload() }
  }
  private var priceRows: some View {
    ForEach(periods, id: \.self) { n in
      if let q = quotes[n] {
        PriceButton(months: n, quote: q, selected: selected == n) {
          selected = n
          key = UUID().uuidString
        }
      }
    }
  }

  private var periodWidth: CGFloat {
    #if os(tvOS)
      350
    #else
      126
    #endif
  }
}

struct PriceButton: View {
  let months: Int
  let quote: Value
  let selected: Bool
  let choose: () -> Void
  var body: some View {
    Button(action: choose) {
      #if os(iOS)
        HStack(spacing: 10) {
          VStack(alignment: .leading, spacing: 4) {
            Text(Value.number(months).cycle)
            if months == 1 && quote["discount_bp"].int > 0 {
              Text(quote["original"].price).strikethrough().font(.footnote).foregroundStyle(
                .secondary)
            } else {
              Text(tr("{0} / 月", quote["monthly"].price)).font(.footnote).foregroundStyle(
                .secondary)
            }
          }
          Spacer(minLength: 4)
          VStack(alignment: .trailing, spacing: 4) {
            Text(Value.number(quote["final"].int + quote["credit"].int).price).font(.headline)
            if quote["discount_bp"].int > 0 {
              Text(String(format: "−%g%%", Double(quote["discount_bp"].int) / 100))
                .foregroundStyle(.green).font(.footnote)
            }
          }
          Image(systemName: "checkmark").foregroundStyle(.tint)
            .opacity(selected ? 1 : 0).accessibilityHidden(true)
        }.contentShape(Rectangle())
      #else
        VStack(alignment: .leading, spacing: 5) {
          HStack {
            Text(Value.number(months).cycle)
            Spacer()
            if quote["discount_bp"].int > 0 {
              Text(String(format: "−%g%%", Double(quote["discount_bp"].int) / 100)).foregroundStyle(
                .green
              ).font(.footnote)
            }
          }
          Text(Value.number(quote["final"].int + quote["credit"].int).price).font(.headline)
          if months == 1 && quote["discount_bp"].int > 0 {
            Text(quote["original"].price).strikethrough().font(.footnote).foregroundStyle(
              .secondary)
          } else {
            Text(tr("{0} / 月", quote["monthly"].price)).font(.footnote).foregroundStyle(.secondary)
          }
        }
        .padding(12)
        .background(
          selected ? Color.fast.opacity(0.10) : Color.clear, in: RoundedRectangle(cornerRadius: 16)
        )
        .overlay {
          RoundedRectangle(cornerRadius: 16).stroke(
            selected ? Color.fast : .secondary.opacity(0.25), lineWidth: selected ? 2 : 1)
        }
      #endif
    }
    #if os(iOS)
      .buttonStyle(.plain).accessibilityAddTraits(selected ? .isSelected : [])
    #endif
  }
}
struct OrderView: View {
  @EnvironmentObject private var model: Member
  var order: Value
  var reload: () async -> Void
  @State private var busy = false
  @State private var cancel = false
  @State private var checkoutURL: URL?
  func handle(_ op: String) async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    do {
      let response = try await model.api.call(op, ["id": order["id"]])
      if op == "pay", response["state"].string == "pending",
        let url = URL(string: response["checkout_url"].string),
        url.scheme == "https", url.host != nil, url.user == nil
      {
        checkoutURL = url
        return
      }
      checkoutURL = nil
      await reload()
      await model.reload()
    } catch { model.handle(error) }
  }
  var body: some View {
    let q = order["quote"]
    Block {
      DetailRow(
        [
          q.orderType, q["plan_name"].string,
          q["action"].string == "purchase" ? q["months"].cycle : "",
        ].filter { !$0.isEmpty }.joined(separator: " · "), value: q["final"].price
      ).font(.headline)
      Text("\(order["created"].date) · \(order["state"].status)").foregroundStyle(.secondary)
      ReceiptNumber(number: order["order_no"].string.isEmpty ? order.id : order["order_no"].string)
      if order["service_until"].int > 0 {
        DetailRow(tr("完成后到期时间"), value: order["service_until"].date)
      }
      if !q["change"].fields.isEmpty {
        PlanChangeSummary(quote: q, state: order["state"].string)
        DetailRow(tr("旧套餐折抵"), value: q["credit"].price)
      }
      if q["balance"].int > 0 {
        DetailRow(tr("余额抵扣"), value: q["balance"].price)
      }
      if order["state"].string == "paid" {
        DetailRow(tr("在线支付"), value: q["payable"].price)
      }
      if order["refunded"].int > 0 {
        DetailRow(tr("已退款"), value: order["refunded"].price)
      }
      if order["state"].string == "pending" {
        Text(tr("还需支付 {0}", q["payable"].price))
        if let url = checkoutURL {
          if let code = paymentImage(url) {
            Image(decorative: code, scale: 1)
              .interpolation(.none).resizable().scaledToFit()
              .frame(maxWidth: panelWidth * 0.55, maxHeight: panelWidth * 0.55)
              .padding(20).background(.white, in: RoundedRectangle(cornerRadius: 18))
          }
          Text(tr("扫码付款后，请在订单记录中核对结果。")).foregroundStyle(.secondary)
          #if !os(tvOS)
            SwiftUI.Link(tr("打开收银台"), destination: url)
          #endif
          Button(tr("刷新订单")) {
            checkoutURL = nil
            Task { await reload() }
          }
        }
        Button(model.local ? tr("模拟支付") : tr("继续支付")) { Task { await handle("pay") } }.clientPrimaryAction().disabled(busy)
        Button(tr("取消订单"), role: .destructive) { cancel = true }.disabled(busy)
          .alert(tr("要取消订单吗？"), isPresented: $cancel) {
            Button(tr("保留订单"), role: .cancel) {}
            Button(tr("取消订单"), role: .destructive) { Task { await handle("cancel") } }
          }
      }
    }
  }
}

extension Value {
  var orderType: String {
    let kind = self["kind"].string
    switch kind.isEmpty ? self["action"].string : kind {
    case "first": return tr("首购")
    case "new": return tr("新购")
    case "renew": return tr("续费")
    case "change": return tr("变更")
    case "reset": return tr("流量重置")
    case "deposit": return tr("钱包充值")
    case "free": return tr("免费开通")
    default: return tr("历史购买")
    }
  }
}

private struct ReceiptNumber: View {
  let number: String
  @State private var copied = false

  var body: some View {
    HStack {
      Text(number).font(.footnote.monospacedDigit())
        #if !os(tvOS)
          .textSelection(.enabled)
        #endif
      #if !os(tvOS)
        Spacer()
        Button {
          #if os(macOS)
            NSPasteboard.general.clearContents()
            copied = NSPasteboard.general.setString(number, forType: .string)
          #elseif os(iOS)
            UIPasteboard.general.string = number
            copied = true
          #endif
        } label: {
          Label(copied ? tr("已复制") : tr("复制订单号"), systemImage: copied ? "checkmark" : "doc.on.doc")
        }.labelStyle(.iconOnly)
          #if os(iOS)
            .buttonStyle(.borderless)
          #endif
      #endif
    }
  }
}

private struct PlanChangeSummary: View {
  let quote: Value
  let state: String

  var body: some View {
    let d = quote["change"]
    if quote["kind"].string == "renew" && state == "pending" {
      Text(
        quote["reset_on_renew"].flag
          ? tr("续费后，有效期从原到期日顺延，本期流量立即恢复满额。之后每月仍按原重置日恢复满额。")
          : tr("续费后，有效期从原到期日顺延，每月仍享有全额套餐流量。本期剩余流量不变，到下个重置日自动恢复满额。")
      )
      .foregroundStyle(.secondary)
    }
    if !d.fields.isEmpty {
      DetailRow(tr("原套餐"), value: d.name + " · " + d["expires"].date)
      if state == "pending" {
        Text(tr("完成后立即切换套餐，重新计算有效期和流量。")).foregroundStyle(.secondary)
      }
      switch d["method"].string {
      case "none": Text(tr("本次变更不参与折抵。")).foregroundStyle(.secondary)
      case "unverified": Text(tr("原套餐记录不完整，请先联系客服核对折抵。")).foregroundStyle(.secondary)
      default:
        if d["method"].string == "combined" && d["period_end"].int > 0 {
          DetailRow(tr("折抵可用流量"), value: d["remaining"].bytes + " / " + d["quota"].bytes)
        }
        DetailRow(tr("本期剩余价值"), value: d["current"].price)
        if d["future_months"].int > 0 {
          DetailRow(tr("后续周期价值"), value: d["future"].price)
        }
      }
      if quote["returned"].int > 0 && (state == "pending" || state == "paid") {
        DetailRow(state == "paid" ? tr("已退回钱包") : tr("完成后退回钱包"), value: quote["returned"].price)
      }
      if d["forfeited"].int > 0 {
        DetailRow(tr("超出部分不退还"), value: d["forfeited"].price).foregroundStyle(.orange)
      }
    }
  }
}
