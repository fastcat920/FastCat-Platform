import SwiftUI

#if os(macOS)
  import AppKit
#elseif os(iOS)
  import UIKit
#endif

#if os(iOS)
  private struct CheckoutEdge: View {
    let amount: CGFloat
    @Environment(\.accessibilityReduceTransparency) private var opaque
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
      ZStack {
        if !opaque && contrast != .increased { Rectangle().fill(.ultraThinMaterial) }
        Color(uiColor: .systemGroupedBackground).opacity(opaque || contrast == .increased ? 1 : 0.78)
      }
      .mask(LinearGradient(stops: [
        .init(color: .clear, location: 0), .init(color: .black.opacity(0.84), location: 0.34),
        .init(color: .black, location: 0.76)
      ], startPoint: .top, endPoint: .bottom))
      // The button already has ten points of vertical padding.
      .padding(.top, -3).ignoresSafeArea(.container, edges: .bottom)
      .opacity(amount).allowsHitTesting(false).accessibilityHidden(true)
    }
  }
#endif

struct Checkout: View {
  @EnvironmentObject private var model: Member
  @State private var prices: CheckoutPrices?
  @State private var revision = 0
  @State private var selected = 0
  @State private var key = UUID().uuidString
  @State private var busy = false
  @State private var pending: Value?
  #if os(iOS)
    @State private var edgeAmount: CGFloat = 1
  #endif
  private var request: CheckoutRequest {
    CheckoutRequest(session: model.sessionGeneration, plan: model.product.planID,
      coupon: model.coupon, deposit: model.deposit, periods: periods, revision: revision)
  }
  private var rendering: Bool { prices?.request != request }
  private var quote: Value? { rendering ? nil : prices?.offers[selected] }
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
  private func reload(_ scope: CheckoutRequest) async {
    guard pending == nil, scope == request, !Task.isCancelled else { return }
    var next = [Int: Value]()
    do {
      for n in scope.periods {
        try Task.checkCancellation()
        guard request == scope else { return }
        do {
          let result = try await model.api.call("quote", scope.cart(n))
          guard scope.matches(result, months: n) else { throw Failure("invalid_quote") }
          next[n] = result
        } catch let e as Failure where e.code == "coupon_ineligible" { continue }
      }
      guard !Task.isCancelled, scope == request, model.sheet == .checkout else { return }
      if next.isEmpty && !scope.coupon.isEmpty && scope.coupon != "-" {
        model.coupon = ""
        model.message = tr("此优惠券不适用于当前订单")
        return
      }
      let result = CheckoutPrices(request: scope, offers: next)
      selected = result.selection(selected, preferred: model.checkoutMonths)
      prices = result
      key = UUID().uuidString
    } catch {
      guard !Task.isCancelled, scope == request, model.sheet == .checkout else { return }
      prices = CheckoutPrices(request: scope, offers: [:])
      model.handle(error)
    }
  }

  private func reconfirm(_ scope: CheckoutRequest, dropCoupon: Bool = false) async {
    prices = nil
    model.message = tr("价格或优惠已变化，请核对后重新提交。")
    await model.reload()
    guard scope == request, model.sheet == .checkout else { return }
    if scope.deposit == 0, let current = model.catalog.first(where: { $0.planID == scope.plan }) {
      model.product = current
    }
    if dropCoupon && !scope.coupon.isEmpty && scope.coupon != "-" { model.coupon = "" }
    revision += 1
  }

  @State private var waiverVersion: String?
  private func submit(confirmedVersion: String? = nil) {
    let scope = request
    guard !busy, pending == nil, model.sheet == .checkout, let q = quote,
      scope.matches(q, months: selected)
    else { return }
    let waive = q["change"]["method"].string == "unverified"
    if let confirmedVersion {
      guard waive, confirmedVersion == q["version"].string else { return }
    } else if waive {
      waiverVersion = q["version"].string
      return
    }
    // Freeze before the first suspension. An ambiguous failure reuses this exact key.
    busy = true
    var fields: Fields = [
      "cart": .object(scope.cart(selected)), "expected": q["version"],
      "expires": q["valid_until"], "key": .string(key),
    ]
    if waive { fields["accept_no_credit"] = .bool(true) }
    let payload = fields
    Task {
      defer { busy = false }
      guard model.sheet == .checkout, scope == request else { return }
      if q["valid_until"].int <= Int(Date.now.timeIntervalSince1970) {
        await reconfirm(scope)
        return
      }
      do {
        let order = try await model.api.call("checkout", payload)
        guard scope.session == model.sessionGeneration else { return }
        if order["state"].string == "paid" {
          if model.sheet == .checkout && scope == request { model.sheet = nil }
          await model.reload()
        } else if model.sheet == .checkout && scope == request {
          pending = order
        }
      } catch {
        guard model.sheet == .checkout, scope == request else { return }
        if let failure = error as? Failure,
          ["reconfirm", "coupon_ineligible", "quote_expired"].contains(failure.code) {
          await reconfirm(scope, dropCoupon: failure.code == "coupon_ineligible")
        } else { model.handle(error) }
      }
    }
  }
  var body: some View {
    #if os(iOS)
      if #available(iOS 18, *) {
        orderContent.onScrollGeometryChange(for: CGFloat.self) { geometry in
          let below = geometry.contentSize.height + geometry.contentInsets.bottom
            - geometry.containerSize.height - geometry.contentOffset.y
          return min(1, max(0, below / 24))
        } action: { _, amount in
          edgeAmount = amount
        }
      } else {
        orderContent
      }
    #else
      orderContent
    #endif
  }

  private var orderContent: some View {
    ToolForm {
      if let order = pending {
        OrderView(order: order) {
          model.sheet = nil
          await model.reload()
        }
      } else {
        if model.deposit == 0 {
          Block {
            Text(model.product.planBandwidth).font(.subheadline).foregroundStyle(.secondary)
            DetailRow(model.product.localized("name"), value: tr("{0} / 月", model.product["quota"].bytes))
              .font(.headline)
          }
          #if os(iOS)
            Section {
              priceRows
            } header: {
              Text(tr("选择周期")).textCase(nil)
            }
          #else
            Block(title: tr("选择周期"), menu: true) { priceRows }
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
            PlanChangeSummary(quote: q, state: "pending", showCreditDetails: false)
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
              .accessibilityIdentifier("checkout.due")
              .accessibilityValue(q["payable"].price)
          }
          #if os(tvOS)
            .tvReadingFocus()
          #endif
        } else {
          Text(tr("没有可用报价，请更换优惠券或刷新。"))
          Button(tr("刷新报价")) { revision += 1 }.disabled(busy)
            .fcAction(.secondary, size: .medium)
        }
      }
    }
      .safeAreaInset(edge: .bottom, spacing: 0) {
        if pending == nil {
          submitButton
            #if !os(iOS)
              .frame(maxWidth: panelWidth)
              .frame(maxWidth: .infinity)
            #endif
            .padding(.horizontal, 20).padding(.vertical, 10)
            #if os(iOS)
              .background { CheckoutEdge(amount: edgeAmount) }
            #else
              .background(.ultraThinMaterial)
            #endif
        }
      }
    .task(id: request) { [request] in await reload(request) }
  }

  private var submitButton: some View {
    Button(action: { submit() }) {
      if let q = quote {
        let expiry = Date(timeIntervalSince1970: TimeInterval(q["valid_until"].int))
        TimelineView(.explicit([Date.distantPast, expiry])) { _ in
          if Date.now >= expiry {
            Text(tr("刷新报价"))
          } else {
            let due = tr("还需支付 {0}", q["payable"].price)
            Text(verbatim: tr("提交订单") + " · " + due)
          }
        }
      } else {
        Text(tr("提交订单"))
      }
    }
    .clientPrimaryAction(loading: busy || rendering,
      loadingTitle: busy ? tr("正在提交…") : tr("正在加载…"), sweep: true)
    .disabled(busy || quote == nil)
    .accessibilityIdentifier("checkout.submit")
    .alert(tr("确认无折抵更换套餐？"), isPresented: Binding(
      get: { waiverVersion != nil }, set: { if !$0 { waiverVersion = nil } }
    ), presenting: waiverVersion) { version in
      Button(tr("取消"), role: .cancel) {}
      Button(tr("确认更换"), role: .destructive) { submit(confirmedVersion: version) }
    } message: { _ in
      Text(tr("当前套餐无法计算折抵金额，更换后原套餐剩余权益将失效，是否继续购买？"))
    }
  }

  private var priceRows: some View {
    ForEach(periods, id: \.self) { n in
      if rendering {
        PriceButton(months: n, quote: .none, selected: n == selected) {}
          .redacted(reason: .placeholder).disabled(true).accessibilityHidden(true)
      } else if let q = prices?.offers[n] {
        PriceButton(months: n, quote: q, selected: selected == n) {
          guard !busy, !rendering, selected != n else { return }
          selected = n
          key = UUID().uuidString
        }
        .disabled(busy)
        .accessibilityIdentifier("checkout.period.\(n)")
      }
    }
  }
}

struct PriceButton: View {
  let months: Int
  let quote: Value
  let selected: Bool
  let choose: () -> Void
  private var rowHeight: CGFloat {
    #if os(iOS)
      FCLayout.detail - 18 // Native list insets
    #elseif os(tvOS)
      FCLayout.detail - 32
    #else
      FCLayout.detail
    #endif
  }
  var body: some View {
    Button(action: choose) {
        HStack(spacing: 14) {
          FCChoiceMark(selected: selected)
          VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
              Text(Value.number(months).cycle)
              if quote["discount_bp"].int > 0 {
                Text(verbatim: String(format: "−%g%%", Double(quote["discount_bp"].int) / 100))
                  .font(.caption.bold()).monospacedDigit().foregroundStyle(.white)
                  .padding(.horizontal, 6).padding(.vertical, 2)
                  .background(Color.fast, in: Capsule())
              }
            }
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
          }
        }
        .frame(maxWidth: .infinity, minHeight: rowHeight).contentShape(Rectangle())
    }
    .accessibilityAddTraits(selected ? .isSelected : [])
    #if !os(tvOS)
      .buttonStyle(.plain)
    #endif
  }
}
struct OrderView: View {
  @EnvironmentObject private var model: Member
  var order: Value
  var reload: () async -> Void
  @State private var operation: String?
  private var busy: Bool { operation != nil }
  @State private var cancel = false
  @State private var checkoutURL: URL?
  @State private var methods: [Value] = []
  @State private var choosingPayment = false
  func handle(_ op: String, method: Value? = nil) async {
    guard !busy else { return }
    operation = op
    defer { operation = nil }
    do {
      var args = ["id": order["id"]]
      if op == "pay" && !model.local {
        var choice = method
        if choice == nil {
          let available = try await model.api.call("paymentMethods", args).items
          if available.count > 1 {
            methods = available
            choosingPayment = true
            return
          }
          choice = available.first
        }
        if let choice {
          args["channel"] = choice["channel"]
          args["revision"] = choice["revision"]
        }
      }
      let response = try await model.api.call(op, args)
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
            q.orderType, q.localized("plan_name"),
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
              .fcAction(.secondary)
          #endif
          Button(tr("刷新订单")) {
            checkoutURL = nil
            Task { await reload() }
          }
          .fcAction(.neutral, size: .medium)
        }
        FCButtonGroup { paymentActions }
      }
    }
  }

  @ViewBuilder private var paymentActions: some View {
    Button(model.local ? tr("模拟支付") : tr("继续支付")) { Task { await handle("pay") } }
      .clientPrimaryAction(loading: operation == "pay", sweep: true).disabled(busy)
      .confirmationDialog(tr("选择支付方式"), isPresented: $choosingPayment, titleVisibility: .visible) {
        ForEach(methods.indices, id: \.self) { i in
          let choice = methods[i]
          Button(choice["name"].string) { Task { await handle("pay", method: choice) } }
        }
        Button(tr("取消"), role: .cancel) {}
      }
    Button(tr("取消订单"), role: .destructive) { cancel = true }
      .fcAction(.destructive, loading: operation == "cancel")
      .disabled(busy)
      .alert(tr("要取消订单吗？"), isPresented: $cancel) {
        Button(tr("保留订单"), role: .cancel) {}
        Button(tr("取消订单"), role: .destructive) { Task { await handle("cancel") } }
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
  @EnvironmentObject private var model: Member

  var body: some View {
    HStack {
      Text(number).font(.footnote.monospacedDigit())
        #if !os(tvOS)
          .textSelection(.enabled)
        #endif
      #if !os(tvOS)
        Spacer()
        Button {
          model.feedback.copy(number, confirmation: FCInteraction.order)
        } label: {
          Label(tr("复制订单号"), systemImage: "doc.on.doc")
        }.labelStyle(.iconOnly)
          #if os(iOS)
            .buttonStyle(FCIconButton())
          #endif
      #endif
    }
  }
}

private struct PlanChangeSummary: View {
  let quote: Value
  let state: String
  var showCreditDetails = true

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
      DetailRow(tr("原套餐"), value: d.localized("name") + " · " + d["expires"].date)
      if state == "pending" {
        Text(tr("完成后立即切换套餐，重新计算有效期和流量。")).foregroundStyle(.secondary)
      }
      switch d["method"].string {
      case "none": Text(tr("本次变更不参与折抵。")).foregroundStyle(.secondary)
      case "unverified": EmptyView()
      default:
        if showCreditDetails {
          if d["method"].string == "combined" && d["period_end"].int > 0 {
            DetailRow(tr("折抵可用流量"), value: d["remaining"].bytes + " / " + d["quota"].bytes)
          }
          DetailRow(tr("本期剩余价值"), value: d["current"].price)
        }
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
