import SwiftUI

struct DetailRow<Content: View>: View {
  let title: String
  let content: Content

  init(_ title: String, @ViewBuilder content: () -> Content) {
    self.title = title
    self.content = content()
  }

  init(_ title: String, value: String) where Content == Text {
    self.init(title) { Text(value) }
  }

  var body: some View {
    #if os(tvOS)
      LabeledContent(title) { content }
    #else
      if #available(iOS 16, macOS 13, *) {
        LabeledContent(title) { content }
      } else {
        HStack(alignment: .firstTextBaseline) {
          Text(title)
          Spacer(minLength: 12)
          content.multilineTextAlignment(.trailing)
        }.accessibilityElement(children: .combine)
      }
    #endif
  }
}
