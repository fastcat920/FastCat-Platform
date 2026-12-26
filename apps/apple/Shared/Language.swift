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
  static var usesEnglish: Bool {
    switch UserDefaults.standard.string(forKey: key) {
    case "en": true
    case "zh": false
    default: Locale.preferredLanguages.first?.hasPrefix("en") == true
    }
  }
}

// Only translate app-owned templates. Substitutions are opaque, even if a
// remote plan name or a support message contains another placeholder.
func tr(_ source: String, _ values: Any...) -> String {
  let format = InterfaceLanguage.usesEnglish ? InterfaceLanguage.english[source] ?? source : source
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
