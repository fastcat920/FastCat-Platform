import Foundation

/// The two inbox pages can retain their own rows and filters. A receipt is
/// monotone for a message ID, even when a page response predates the receipt.
struct InboxReadState {
  private(set) var confirmed: Set<Int> = []
  private(set) var revision = 0
  private(set) var remoteRevision = 0

  mutating func merge(_ ids: [Int]) {
    confirmed.formUnion(ids.filter { $0 > 0 })
  }

  mutating func acknowledge(_ ids: [Int]) {
    let count = confirmed.count
    merge(ids)
    if confirmed.count != count { revision += 1 }
  }

  mutating func remoteChange() {
    revision += 1
    remoteRevision += 1
  }
}
