import SwiftUI

struct Block<Content: View>: View {
  @ViewBuilder var content: () -> Content
  var body: some View {
    VStack(alignment: .leading, spacing: 14, content: content)
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(20)
      .background(.background, in: RoundedRectangle(cornerRadius: 22))
      .overlay { RoundedRectangle(cornerRadius: 22).stroke(.secondary.opacity(0.22)) }
  }
}

struct Action: View {
  var title: String
  var icon: String
  var value: String = ""
  var tap: () -> Void
  var body: some View {
    Button(action: tap) {
      HStack(spacing: 14) {
        Image(systemName: icon).frame(minWidth: 25)
        Text(title)
        Spacer()
        if !value.isEmpty { Text(value).foregroundStyle(.secondary) }
        Image(systemName: "chevron.right").font(.footnote).foregroundStyle(.secondary)
      }.contentShape(Rectangle())
    }
    #if !os(tvOS)
      .buttonStyle(.plain)
    #endif
  }
}
