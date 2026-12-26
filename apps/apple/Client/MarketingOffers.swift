import SwiftUI

extension Value {
  var benefitLabel: String {
    var parts = [String]()
    if self["months"].int > 0 { parts.append(tr("{0} 个月", self["months"].int)) }
    if self["days"].int > 0 { parts.append(String(self["days"].int) + tr(" 天")) }
    if self["bytes"].int > 0 { parts.append(self["bytes"].bytes) }
    return parts.joined(separator: " · ")
  }

  func fits(plan: String, months: Int) -> Bool {
    guard self["state"].string == "available", self["blocked"].string.isEmpty else { return false }
    if fields["options"] == nil { return planID.isEmpty || planID == plan }
    return self["options"].items.contains {
      $0.planID == plan && $0["months"].int == months
    }
  }
}

struct CampaignInfo: View {
  let offer: Value

  var body: some View {
    if !offer["campaign"].string.isEmpty {
      Text(offer["campaign"].string).font(.headline).foregroundStyle(Color.fast)
      if !offer["banner"].string.isEmpty {
        Text(offer["banner"].string).font(.subheadline)
      }
      if offer["until"].int > 0 {
        Text(tr("有效期至 {0}", offer["until"].date)).font(.footnote).foregroundStyle(.secondary)
      }
    }
    if !offer["bonus"].benefitLabel.isEmpty {
      DetailRow(tr("加赠"), value: offer["bonus"].benefitLabel)
    }
  }
}

struct FeaturedOffer: View {
  @EnvironmentObject private var model: Member
  private var featured: (Value, Value)? {
    for p in model.catalog {
      if let offer = p["offer"]["periods"].items.first(where: {
        $0["show_home"].flag && !$0["campaign"].string.isEmpty &&
          $0["until"].int > Int(Date().timeIntervalSince1970)
      }) {
        return (p, offer)
      }
    }
    return nil
  }

  var body: some View {
    if let (p, term) = featured {
      Block {
        CampaignInfo(offer: term)
        Action(title: p.name + " · " + term["months"].cycle, icon: "tag", value: term["total"].price) {
          model.shop(p, months: term["months"].int)
        }
      }
    }
  }
}

struct CouponClaim: View {
  @EnvironmentObject private var model: Member
  @State private var code = ""
  @State private var key = UUID().uuidString
  @State private var busy = false
  private var cleanCode: String { code.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    Block {
      TextField(tr("优惠码"), text: $code)
        .autocorrectionDisabled()
        .onValueChange(code) { _, _ in key = UUID().uuidString }
        .disabled(busy)
      Button(tr("领取优惠券")) { Task { await claim() } }
        .buttonStyle(.borderedProminent).disabled(cleanCode.isEmpty || busy)
    }
  }

  private func claim() async {
    guard !busy, !cleanCode.isEmpty else { return }
    let generation = model.sessionGeneration
    busy = true
    defer { busy = false }
    do {
      _ = try await model.api.call("claimCoupon", ["code": .string(cleanCode), "key": .string(key)])
      guard generation == model.sessionGeneration else { return }
      code = ""
      try await model.refresh()
      if generation == model.sessionGeneration { model.message = tr("已领取优惠券") }
    } catch { if generation == model.sessionGeneration { model.handle(error) } }
  }
}

struct CouponDestinations: View {
  let item: Value
  @EnvironmentObject private var model: Member

  private struct Choice: Identifiable {
    let plan: Value
    let months: Int
    var id: String { plan.planID + ":" + String(months) }
    var title: String { months < 0 ? plan.name : plan.name + " · " + Value.number(months).cycle }
  }

  private var choices: [Choice] {
    if !item["blocked"].string.isEmpty { return [] }
    if item.fields["options"] == nil {
      return model.catalog.compactMap { p in
        guard p["visible"].flag || (p["renewable"].flag && p.planID == model.profile.planID),
          item.planID.isEmpty || item.planID == p.planID else { return nil }
        return Choice(plan: p, months: item["periods"].items.first?.int ?? -1)
      }
    }
    return item["options"].items.compactMap { option in
      guard let p = model.catalog.first(where: { $0.planID == option.planID }) else { return nil }
      return Choice(plan: p, months: option["months"].int)
    }
  }

  private func use(_ choice: Choice) {
    model.shop(choice.plan, reset: choice.months == 0, coupon: item.id, months: choice.months)
  }

  var body: some View {
    let list = choices
    if list.isEmpty {
      Text(tr("当前没有适用套餐或周期")).foregroundStyle(.secondary)
    } else if list.count == 1, let choice = list.first {
      Button(tr("去使用") + " · " + choice.title) { use(choice) }.buttonStyle(.borderedProminent)
    } else {
      Menu(tr("去使用")) {
        ForEach(list) { option in Button(option.title) { use(option) } }
      }.buttonStyle(.borderedProminent)
    }
  }
}
