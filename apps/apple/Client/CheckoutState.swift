import Foundation

/// All editable inputs belong to a particular account and pricing attempt.
/// A stale request cannot supply either a price or the cart of a newer request.
struct CheckoutRequest: Equatable {
  let session: Int
  let plan: String
  let coupon: String
  let deposit: Int
  let periods: [Int]
  let revision: Int

  func cart(_ months: Int) -> Fields {
    if deposit > 0 { return ["action": "deposit", "amount": .number(deposit)] }
    return [
      "action": "purchase", "plan": .string(plan),
      "months": .number(months), "coupon": .string(coupon),
    ]
  }

  func matches(_ quote: Value, months: Int) -> Bool {
    guard !quote["version"].string.isEmpty, quote["valid_until"].int > 0,
      case let .number(payable) = quote["payable"], payable >= 0 else { return false }
    if deposit > 0 {
      return months == 0 && quote["action"].string == "deposit" && quote["original"].int == deposit
    }
    return quote["plan"].string == plan && quote["action"].string == "purchase"
      && months > 0 && quote["months"].int == months && periods.contains(months)
  }
}

struct CheckoutPrices {
  let request: CheckoutRequest
  let offers: [Int: Value]

  func selection(_ current: Int, preferred: Int) -> Int {
    if offers[current] != nil { return current }
    return offers[preferred] != nil ? preferred : (offers.keys.min() ?? 0)
  }
}
