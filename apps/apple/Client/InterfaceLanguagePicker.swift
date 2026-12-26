import SwiftUI

struct InterfaceLanguagePicker: View {
  @AppStorage(InterfaceLanguage.key) private var language = "system"

  var body: some View {
    Picker(tr("语言"), selection: $language) {
      Text(tr("跟随系统")).tag("system")
      Text("简体中文").tag("zh")
      Text("English").tag("en")
    }
    #if !os(tvOS)
      .pickerStyle(.menu)
    #endif
  }
}
