import Foundation

// Retry the exact payload with its original key. Any edit is a new message.
struct ChatDraft {
  var text = ""
  var sentAt = 0
  var textFile = false
  var image: Data?
  var serial = UUID().uuidString
  var reply = Value.none
  private(set) var quote = Value.none
  mutating func reference(_ message: Value) {
    guard message["seq"].int != quote["seq"].int else { return }
    quote = message["seq"].int == 0 ? .none : .object([
      "seq": message["seq"], "round": message["round"], "name": message["name"],
      "source": message["source"], "text": .string(String(message["text"].string.prefix(160)))
    ])
    changed()
  }
  var failed = false
  var empty: Bool { text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && image == nil }

  mutating func edit(_ value: String) {
    guard value != text else { return }
    text = value
    reply = .none
    changed()
  }
  mutating func attach(_ data: Data?) {
    textFile = false
    image = data
    changed()
  }
  private mutating func changed() {
    serial = UUID().uuidString
    failed = false
  }
  func payload(for chat: Value, desk: Bool) -> Fields {
    var post: Fields = ["thread": chat["id"], "text": .string(text), "key": .string(serial)]
    if quote["seq"].int > 0 {
      post["reply_to"] = quote["seq"]
      post["round"] = quote["round"]
    }
    if textFile { post["text_file"] = true }
    if let image { post["image"] = .string(image.base64EncodedString()) }
    if desk {
      post["round"] = chat["round"]
      if !reply.id.isEmpty && reply["body"].string == text {
        post["reply"] = reply["id"]
        post["reply_revision"] = reply["revision"]
      }
    }
    return post
  }
}

#if FCP_DESK
  // In-memory only, owned by the signed-in DeskModel. Keep no transcript,
  // account profile, diagnostic report, summary or model responses here.
  @MainActor final class DeskDrafts {
    private struct Entry {
      let id: String
      let owner: String
      let round: Int
      let draft: ChatDraft
      func matches(_ chat: Value) -> Bool {
        chat.id == id && chat["owner_id"].string == owner && chat["round"].int == round
      }
    }
    private var entries = [Entry]()

    func clear() { entries.removeAll() }
    func forget(thread: String) { entries.removeAll { $0.id == thread } }
    func remove(_ chat: Value) { entries.removeAll { $0.matches(chat) } }
    func save(_ draft: ChatDraft, for chat: Value) {
      guard chat["mine"].flag, !chat["closed"].flag else { return }
      entries.removeAll { $0.id == chat.id }
      if draft.empty && draft.quote["seq"].int == 0 { return }
      if entries.count >= 50 { entries.removeFirst() }
      entries.append(
        Entry(id: chat.id, owner: chat["owner_id"].string, round: chat["round"].int, draft: draft))
    }
    func restore(_ chat: Value) -> ChatDraft {
      entries.removeAll { $0.id == chat.id && !$0.matches(chat) }
      return entries.first { $0.matches(chat) }?.draft ?? ChatDraft()
    }

    func sent(_ serial: String, in chat: Value, failed: Bool) {
      guard let i = entries.firstIndex(where: { $0.matches(chat) && $0.draft.serial == serial })
      else { return }
      var draft = entries.remove(at: i).draft
      if failed {
        draft.failed = true
        save(draft, for: chat)
      }
    }
  }
#endif

#if !FCP_DESK
  // A handoff is a distinct message. Keep the key on transport failures,
  // but never reuse it in another conversation or consultation round.
  struct CustomerHandoff {
    enum Phase { case idle, submitting, refreshing, failed }
    private(set) var phase = Phase.idle
    private var thread = ""
    private var round = 0
    private var key = ""
    private var receipt = 0

    static func available(in chat: Value) -> Bool {
      !chat.id.isEmpty && chat["round"].int > 0 && !chat["assigned"].flag && !chat["closed"].flag
        && (chat["state"].string == "new" || chat["state"].string == "ai")
    }

    mutating func begin(in chat: Value) -> Fields? {
      guard Self.available(in: chat), phase == .idle || phase == .failed else { return nil }
      if key.isEmpty || chat.id != thread || chat["round"].int != round {
        thread = chat.id
        round = chat["round"].int
        key = UUID().uuidString
      }
      phase = .submitting
      return [
        "thread": .string(thread), "round": .number(round), "text": "转人工", "key": .string(key),
      ]
    }
    mutating func fail() {
      if phase == .submitting { phase = .failed }
    }
    mutating func refresh(after seq: Int) {
      guard phase == .submitting else { return }
      receipt = seq
      phase = .refreshing
    }
    mutating func sync(_ chat: Value, through last: Int) {
      guard phase != .idle else { return }
      if thread != chat.id || round != chat["round"].int || !Self.available(in: chat)
        || (phase == .refreshing && last >= receipt)
      {
        self = CustomerHandoff()
      }
    }
  }
#endif
