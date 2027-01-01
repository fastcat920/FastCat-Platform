import Foundation

enum InterfaceLanguage {
  static let key = "FastCat.interfaceLanguage"
  static let english: [String: String] = {
    guard let file = Bundle.main.url(forResource: "client.en", withExtension: "json"),
          let data = try? Data(contentsOf: file),
          let values = try? JSONDecoder().decode([String: String].self, from: data)
    else { return [:] }
    return values
  }()
  static func usesEnglish(choice: String?, preferred: String?) -> Bool {
    switch choice {
    case "en": true
    case "zh": false
    default: preferred?.lowercased().prefix(while: { $0 != "-" && $0 != "_" }) != "zh"
    }
  }

  static var appLocale: Locale {
    usesEnglish ? Locale(identifier: "en") : Locale(identifier: "zh-Hans")
  }
  static var usesEnglish: Bool {
    usesEnglish(choice: UserDefaults.standard.string(forKey: key), preferred: Locale.preferredLanguages.first)
  }
}

// Only translate app-owned templates. Substitutions are opaque, even if a
// remote plan name or a support message contains another placeholder.
func tr(_ source: String, _ values: Any...) -> String {
  let format = InterfaceLanguage.usesEnglish ? (InterfaceLanguage.english[source] ?? source) : source
  if values.isEmpty { return format }
  var rest = format[...]
  var output = ""
  while let start = rest.firstIndex(of: "{"), let end = rest[start...].firstIndex(of: "}"),
    let index = Int(rest[rest.index(after: start)..<end]), values.indices.contains(index) {
    output += rest[..<start] + String(describing: values[index])
    rest = rest[rest.index(after: end)...]
  }
  return output + rest
}

extension Value {
  // Select each field independently. Older responses may have only the Chinese field.
  func localized(_ key: String, english: Bool = InterfaceLanguage.usesEnglish) -> String {
    if english {
      let text = self[key + "_en"].string
      if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return text }
    }
    return self[key].string
  }
}
