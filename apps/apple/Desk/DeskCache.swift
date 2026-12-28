import CryptoKit
import Foundation
import UIKit

// The cache is disposable. Authentication and seat permissions must be
// established independently before a namespace is opened.
@MainActor final class DeskCache {
  private let io = DispatchQueue(label: "FastCat.DeskCache", qos: .utility)
  private let root = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
    .appendingPathComponent("desk-v1", isDirectory: true)
  private var directory: URL?
  private let photos = NSCache<NSString, UIImage>()
  private var memory = [String: History]()
  struct History: Codable, Sendable {
    let round: Int
    let rows: [Value]
    let more: Bool
  }

  private func digest(_ key: String) -> String {
    SHA256.hash(data: Data(key.utf8)).map { String(format: "%02x", $0) }.joined()
  }
  func open(_ scope: String) {
    let folder = root.appendingPathComponent(digest(scope), isDirectory: true)
    directory = folder
    io.async { [root] in
      let fm = FileManager.default
      for child in (try? fm.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)) ?? []
        where child.lastPathComponent != folder.lastPathComponent {
        try? fm.removeItem(at: child)
      }
      try? fm.createDirectory(at: folder, withIntermediateDirectories: true,
        attributes: [.protectionKey: FileProtectionType.complete])
    }
  }
  func clear() {
    directory = nil
    photos.removeAllObjects()
    memory.removeAll()
    io.async { [root] in try? FileManager.default.removeItem(at: root) }
  }
  func save<T: Encodable & Sendable>(_ data: T, key: String) {
    guard let file = directory?.appendingPathComponent(digest(key)) else { return }
    io.async {
      guard let bytes = try? JSONEncoder().encode(data), bytes.count < 12_000_000 else { return }
      try? bytes.write(to: file, options: [.atomic, .completeFileProtection])
      let keys: Set<URLResourceKey> = [.contentModificationDateKey, .fileSizeKey]
      let fm = FileManager.default
      let files = (try? fm.contentsOfDirectory(at: file.deletingLastPathComponent(),
        includingPropertiesForKeys: Array(keys))) ?? []
      var size = 0
      let entries = files.compactMap { url -> (URL, Date, Int)? in
        guard let meta = try? url.resourceValues(forKeys: keys) else { return nil }
        return (url, meta.contentModificationDate ?? .distantPast, meta.fileSize ?? 0)
      }.sorted { $0.1 > $1.1 }
      for (url, date, count) in entries {
        size += count
        if size > 48_000_000 || date.timeIntervalSinceNow < -604800 { try? fm.removeItem(at: url) }
      }
    }
  }
  func read<T: Decodable & Sendable>(_ type: T.Type, key: String) async -> T? {
    guard let folder = directory else { return nil }
    let file = folder.appendingPathComponent(digest(key))
    let value: T? = await withCheckedContinuation { continuation in
      io.async {
        guard let meta = try? file.resourceValues(forKeys: [.contentModificationDateKey]),
          let date = meta.contentModificationDate, date.timeIntervalSinceNow > -604800,
          let bytes = try? Data(contentsOf: file) else { continuation.resume(returning: nil); return }
        continuation.resume(returning: try? JSONDecoder().decode(T.self, from: bytes))
      }
    }
    return directory == folder && !Task.isCancelled ? value : nil
  }
  func forget(_ id: String) {
    memory[id] = nil
    guard let file = directory?.appendingPathComponent(digest("messages-" + id)) else { return }
    io.async { try? FileManager.default.removeItem(at: file) }
  }
  func store(_ thread: Value, rows: [Value], more: Bool) {
    guard directory != nil, thread["mine"].flag, !thread["closed"].flag, !rows.isEmpty else { return }
    let history = History(round: thread["round"].int, rows: Array(rows.suffix(200)), more: more || rows.count > 200)
    if memory.count >= 10, let oldest = memory.keys.first { memory[oldest] = nil }
    memory[thread.id] = history
    save(history, key: "messages-" + thread.id)
  }
  func history(_ id: String, round: Int) async -> History? {
    var result = memory[id]
    if result == nil { result = await read(History.self, key: "messages-" + id) }
    return result?.round == round ? result : nil
  }
  func avatar(_ base64: String) -> UIImage? {
    guard !base64.isEmpty else { return nil }
    if let photo = image(base64) { return photo }
    return image(base64, data: Data(base64Encoded: base64))
  }
  func image(_ key: String, data: Data? = nil) -> UIImage? {
    photos.totalCostLimit = 16_000_000
    if let cached = photos.object(forKey: key as NSString) { return cached }
    guard let data, let image = UIImage(data: data) else { return nil }
    photos.setObject(image, forKey: key as NSString, cost: Int(image.size.width * image.size.height) * 4)
    return image
  }
}

