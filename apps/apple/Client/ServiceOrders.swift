import SwiftUI

private struct OrderSummary {
  let order: Value
  var quote: Value { order["quote"] }
  var deposit: Bool { quote["action"].string == "deposit" }
  var plan: String {
    if deposit { return serviceText("余额充值") }
    let name = quote.localized("plan_name")
    return name.isEmpty ? tr("未知套餐") : name
  }
  var period: String {
    if deposit { return serviceText("充值") }
    switch quote["months"].int {
    case 6: return serviceText("半年付")
    case 24: return tr("两年付")
    case 36: return tr("三年付")
    default: return quote["months"].cycle
    }
  }
  var number: String { order["order_no"].string.isEmpty ? order.id : order["order_no"].string }
  var pending: Bool { order["state"].string == "pending" }
  var paid: Bool { order["state"].string == "paid" }
  var status: String {
    switch order["state"].string {
    case "pending": serviceText("待支付")
    case "paid": tr("已完成")
    case "expired": tr("已过期")
    default: order["state"].status
    }
  }
  var message: String {
    switch order["state"].string {
    case "paid": tr("支付完成！")
    case "expired": tr("订单已过期")
    case "cancelled": tr("支付已取消")
    case "pending": serviceText("选择支付方式")
    default: ""
    }
  }
  func color(_ scheme: ColorScheme) -> Color {
    paid
      ? ServiceStyle.success(scheme)
      : pending ? ServiceStyle.warning(scheme) : ServiceStyle.error(scheme)
  }
  var original: String {
    if quote["original"] == .none
      || (quote["original"].int == 0
        && ["final", "payable", "balance"].contains { quote[$0].int > 0 })
    {
      return tr("原价未记录")
    }
    return quote["original"].price
  }
}

struct ServiceOrders: View {
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var scheme
  @Environment(\.dynamicTypeSize) private var typeSize
  @State private var orders = [Value]()
  @State private var loading = false
  @State private var failed = false
  @State private var limit = 10
  @State private var more = false
  @State private var visiting: Value?

  var body: some View {
    ServicePage {
      if orders.isEmpty && !loading && !failed {
        ServiceEmpty(icon: "receipt_long_outlined", title: tr("暂无订单记录"))
      }
      LazyVStack(spacing: ServiceStyle.size(12)) {
        ForEach(orders.prefix(limit), id: \.id) { order in
          #if os(macOS)
            Button {
              model.visit(.order(order.id))
            } label: {
              row(OrderSummary(order: order))
            }.serviceLink()
          #else
            NavigationLink {
              ServiceReceipt(id: order.id)
                .onAppear { visiting = order }
                .navigationTitle(tr("订单详情"))
                #if os(iOS)
                  .navigationBarTitleDisplayMode(.inline)
                #endif
            } label: {
              row(OrderSummary(order: order))
            }.serviceLink()
          #endif
        }
        if loading {
          ProgressView().frame(maxWidth: .infinity)
        } else if failed {
          Button(tr("重试")) { Task { await load(append: !orders.isEmpty && more) } }.fcAction(
            .secondary)
        } else if limit < orders.count || more {
          Color.clear.frame(height: 1).id(limit).task {
            if limit < orders.count { limit += 10 } else { await load(append: true) }
          }
        }
      }
    }.task {
      if let previous = visiting {
        visiting = nil
        if previous["state"].string == "pending" { await refresh(previous.id) }
      } else if orders.isEmpty {
        await load()
      }
    }.serviceRefresh { await load() }
  }

  private func row(_ info: OrderSummary) -> some View {
    HStack(alignment: .top, spacing: ServiceStyle.size(12)) {
      VStack(alignment: .leading, spacing: ServiceStyle.size(6)) {
        Text(verbatim: info.plan).serviceFont(14, .medium).foregroundStyle(.primary)
        HStack(spacing: 4) {
          ServiceIcon("access_time_outlined", size: 14)
          Text(info.period)
        }
        Text(verbatim: info.order["created"].serviceDate)
        Text(verbatim: serviceText("订单号") + ": " + info.number).fixedSize(
          horizontal: false, vertical: true)
        if typeSize.isAccessibilitySize { amount(info) }
      }.serviceFont(12).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
      if !typeSize.isAccessibilitySize { amount(info) }
      ServiceIcon("chevron_right").foregroundStyle(.secondary)
    }.serviceCard(14)
  }

  private func amount(_ info: OrderSummary) -> some View {
    VStack(alignment: .trailing, spacing: ServiceStyle.size(5)) {
      ServicePill(text: info.status, color: info.color(scheme), order: true)
      Text(verbatim: info.quote["payable"].price).serviceFont(14, .medium).foregroundStyle(
        ServiceStyle.accent(scheme))
    }.fixedSize(horizontal: false, vertical: true).layoutPriority(1)
  }

  private func refresh(_ id: String) async {
    let session = model.sessionGeneration
    do {
      let value = try await model.api.call("order", ["id": .string(id)])
      guard !Task.isCancelled, session == model.sessionGeneration, value.id == id,
        let index = orders.firstIndex(where: { $0.id == id })
      else { return }
      orders[index] = value
    } catch { if !Task.isCancelled && session == model.sessionGeneration { model.handle(error) } }
  }

  private func load(append: Bool = false) async {
    guard !loading else { return }
    let session = model.sessionGeneration
    loading = true
    defer { loading = false }
    do {
      let batch: [Value]
      if append, let last = orders.last {
        batch = try await model.api.call("olderOrders", ["id": last["id"]]).items
      } else {
        batch = try await model.api.call("orders").items
      }
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      if append {
        orders += batch
        limit += 10
      } else {
        orders = batch
        limit = 10
      }
      more = batch.count == 100
      failed = false
    } catch {
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      failed = true
      if (error as? Failure)?.code == "unauthorized" { model.handle(error) }
    }
  }
}

struct ServiceReceipt: View {
  let id: String
  @EnvironmentObject private var model: Member
  @Environment(\.colorScheme) private var scheme
  @State private var order = Value.none
  @State private var methods = [Value]()
  @State private var method: Value?
  @State private var operation: String?
  @State private var cancel = false
  @State private var failed = false
  @State private var checkout: URL?
  private var busy: Bool { operation != nil }
  private var accent: Color { ServiceStyle.accent(scheme) }
  private var amountInk: Color { scheme == .dark ? .white : accent }
  private var needsMethod: Bool { !model.local && quote["payable"].int > 0 }
  private var info: OrderSummary { OrderSummary(order: order) }
  private var quote: Value { order["quote"] }

  var body: some View {
    ServicePage(spacing: 16) {
      if !order.id.isEmpty {
        ServiceGroup(title: tr("商品信息")) {
          VStack(spacing: ServiceStyle.size(12)) {
            line(tr("套餐名称"), info.plan)
            line(tr("周期"), info.period)
            if !info.deposit {
              line(tr("流量"), quote["plan_quota"].orderQuota)
            }
          }.serviceCard().serviceFocus()
        }
        bill
        ServiceGroup(title: tr("订单状态")) {
          HStack(spacing: ServiceStyle.size(18)) {
            Image(
              systemName: info.paid
                ? "checkmark.circle.fill" : info.pending ? "clock" : "xmark.circle"
            )
            .serviceFont(34).foregroundStyle(info.color(scheme)).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: ServiceStyle.size(6)) {
              Text(info.status).serviceFont(16, .bold).foregroundStyle(info.color(scheme))
              if !info.message.isEmpty {
                Text(info.message).serviceFont(14).foregroundStyle(.secondary)
              }
            }
          }.serviceCard().serviceFocus()
        }
        if info.pending { payment }
      }
      if operation == "order" { ProgressView().frame(maxWidth: .infinity) }
      if failed { Button(tr("重试")) { Task { await run() } }.fcAction(.secondary) }
    }.task(id: id) { await run() }.serviceRefresh { await run() }
  }

  private func line(
    _ name: String, _ value: String, highlight: Color? = nil, bold: Bool = false,
    total: Bool = false
  )
    -> some View
  {
    HStack(alignment: .firstTextBaseline, spacing: ServiceStyle.size(12)) {
      Text(name).serviceFont(total ? 14 : 12, .medium).fixedSize(horizontal: false, vertical: true)
      Spacer(minLength: 0)
      Text(verbatim: value).serviceFont(
        total ? 18 : bold ? 14 : 12, bold || total ? .bold : .semibold
      )
      .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
      .foregroundStyle(highlight ?? Color.primary.opacity(0.48))
    }
  }

  private var bill: some View {
    ServiceGroup(title: tr("订单信息")) {
      VStack(spacing: ServiceStyle.size(12)) {
        HStack(spacing: 6) {
          line(serviceText("订单号"), info.number)
          #if !os(tvOS)
            Button {
              model.feedback.copy(info.number, confirmation: FCInteraction.order)
            } label: {
              ServiceIcon("copy", size: 15).foregroundStyle(accent).frame(width: 44, height: 44)
                .contentShape(Rectangle())
            }.buttonStyle(.plain).padding(.vertical, -10).accessibilityLabel(tr("复制订单号"))
          #endif
        }
        line(tr("创建时间"), order["created"].serviceDate)
        line(
          info.deposit ? serviceText("充值金额") : serviceText("套餐原价"), info.original,
          highlight: amountInk, bold: true)
        if info.deposit {
          line(
            tr("到账金额"), quote["final"].price, highlight: ServiceStyle.success(scheme), bold: true)
        }
        adjustment("activity", tr("限时优惠"))
        adjustment("credit", tr("旧套餐抵扣"))
        adjustment("coupon", tr("优惠券优惠"))
        adjustment("member", tr("会员等级优惠"))
        if order["refunded"].int > 0 {
          line(tr("退款金额"), "+" + order["refunded"].price, highlight: ServiceStyle.refund(scheme))
        }
        if quote["returned"].int > 0 {
          line(tr("退回余额"), "+" + quote["returned"].price, highlight: ServiceStyle.refund(scheme))
        }
        adjustment("balance", serviceText("余额抵扣"))
        Divider()
        line(
          info.pending ? tr("还需支付") : info.paid ? tr("实际支付") : tr("应付金额"), quote["payable"].price,
          highlight: amountInk, total: true)
      }.serviceCard().serviceFocus()
    }
  }
  @ViewBuilder private func adjustment(_ key: String, _ name: String) -> some View {
    if quote[key].int > 0 {
      let balance = key == "balance"
      line(
        name, "−" + quote[key].price, highlight: balance ? amountInk : ServiceStyle.success(scheme),
        bold: balance)
    }
  }
  @ViewBuilder private var payment: some View {
    if needsMethod {
      ServiceGroup(title: tr("支付方式")) {
        VStack(spacing: ServiceStyle.size(12)) {
          if methods.isEmpty && !busy && !failed {
            Text(tr("暂无可用支付方式")).foregroundStyle(.secondary).serviceFont(14)
          }
          ForEach(methods.indices, id: \.self) { i in
            let entry = methods[i]
            let selected = entry == method
            let shape = RoundedRectangle(cornerRadius: ServiceStyle.size(12))
            Button {
              method = entry
            } label: {
              HStack(spacing: ServiceStyle.size(12)) {
                Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                  .foregroundStyle(selected ? accent : .secondary)
                Text(verbatim: entry["name"].string).serviceFont(16).foregroundStyle(.primary)
                  .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
              }.frame(minHeight: ServiceStyle.size(44))
                .padding(.horizontal, ServiceStyle.size(12)).padding(
                  .vertical, ServiceStyle.size(4)
                )
                .background(selected ? accent.opacity(0.08) : Color.clear, in: shape)
                .overlay {
                  shape.stroke(selected ? accent : ServiceStyle.outline(scheme), lineWidth: 1)
                }
                .contentShape(shape)
            }.serviceLink().accessibilityAddTraits(selected ? .isSelected : [])
              .disabled(busy || checkout != nil)
          }
        }.serviceCard()
      }
    }
    if let url = checkout {
      if let code = paymentImage(url) {
        Image(decorative: code, scale: 1).interpolation(.none).resizable().scaledToFit()
          .frame(maxWidth: panelWidth * 0.55, maxHeight: panelWidth * 0.55).padding(20)
          .background(.white, in: RoundedRectangle(cornerRadius: 18)).frame(maxWidth: .infinity)
          .serviceFocus()
      }
      #if !os(tvOS)
        SwiftUI.Link(tr("打开收银台"), destination: url).fcAction(.secondary)
      #endif
    } else {
      Button(model.local ? tr("模拟支付") : needsMethod ? tr("立即支付") : tr("余额支付")) {
        Task { await run("pay") }
      }
      .clientPrimaryAction(loading: operation == "pay").disabled(
        busy || failed || (needsMethod && method == nil))
    }
    Button(tr("我已支付，检查结果")) { Task { await run() } }.fcAction(.secondary).disabled(busy)
    Button(tr("取消订单"), role: .destructive) { cancel = true }.fcAction(
      .destructive, loading: operation == "cancel"
    )
    .disabled(busy).alert(tr("要取消订单吗？"), isPresented: $cancel) {
      Button(tr("保留订单"), role: .cancel) {}
      Button(tr("取消订单"), role: .destructive) { Task { await run("cancel") } }
    }
  }
  private func run(_ op: String = "order") async {
    guard !busy else { return }
    let session = model.sessionGeneration
    operation = op
    defer { operation = nil }
    do {
      var args: Fields = ["id": .string(id)]
      if op == "pay", let method {
        args["channel"] = method["channel"]
        args["revision"] = method["revision"]
      }
      let result = try await model.api.call(op, args)
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      if op == "pay", result.id == id, result["state"].string == "pending",
        let url = URL(string: result["checkout_url"].string), url.scheme == "https",
        url.host != nil, url.user == nil, url.password == nil
      {
        checkout = url
        return
      }
      let current: Value
      if op == "order" || (op == "pay" && result.id == id && result["state"].string == "paid") {
        current = result
      } else if op == "cancel" && result["ok"].flag {
        var fields = order.fields
        fields["state"] = "cancelled"
        current = .object(fields)
      } else {
        current = try await model.api.call("order", ["id": .string(id)])
      }
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      guard current.id == id else { throw Failure("not_found") }
      order = current
      checkout = nil
      if info.pending && needsMethod {
        let choices = try await model.api.call("paymentMethods", ["id": .string(id)]).items
        guard !Task.isCancelled, session == model.sessionGeneration else { return }
        methods = choices
        method = choices.first(where: { $0 == method }) ?? choices.first
      } else {
        method = nil
        methods.removeAll()
      }
      failed = false
      if op != "order" || info.paid { await model.reload() }
    } catch {
      guard !Task.isCancelled, session == model.sessionGeneration else { return }
      failed = true
      model.handle(error)
    }
  }
}
