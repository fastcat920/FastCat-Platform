import SwiftUI

struct Block<Content: View>: View {
  var title = ""
  @ViewBuilder var content: () -> Content
  var body: some View {
    #if os(iOS) && !FCP_DESK
      ToolSection(title: title, content: content)
    #else
      VStack(alignment: .leading, spacing: 14) {
        if !title.isEmpty { Text(title).font(.headline) }
        content()
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(20)
      .background(.background, in: RoundedRectangle(cornerRadius: 22))
      .overlay { RoundedRectangle(cornerRadius: 22).stroke(.secondary.opacity(0.22)) }
    #endif
  }
}

struct Action: View {
  var title: String
  var icon: String
  var iconBackground: Color? = nil
  var value: String = ""
  var tap: () -> Void
  var body: some View {
    Button(action: tap) {
      #if os(iOS) && !FCP_DESK
        HStack {
          ToolValue(value: value) {
            if let iconBackground {
              SettingsLabel(title: title, symbol: icon, color: iconBackground)
                .foregroundStyle(Color.primary)
            } else {
              Label {
                Text(title).foregroundStyle(Color.primary)
              } icon: {
                Image(systemName: icon).foregroundStyle(Color.accentColor)
              }
            }
          }
          if value.isEmpty { Spacer(minLength: 0) }
          Image(systemName: "chevron.forward").font(.footnote.weight(.semibold))
            .foregroundStyle(.tertiary).accessibilityHidden(true)
        }.contentShape(Rectangle())
      #else
        HStack(spacing: 14) {
          Image(systemName: icon).frame(minWidth: 25)
          Text(title)
          Spacer()
          if !value.isEmpty { Text(value).foregroundStyle(.secondary) }
          Image(systemName: "chevron.right").font(.footnote).foregroundStyle(.secondary)
        }.contentShape(Rectangle())
      #endif
    }
    #if !os(tvOS)
      .buttonStyle(.plain)
    #endif
  }
}

/// The desk embeds inbox content in its existing scroll view. The consumer app
/// presents each inbox page in its own form so loading runs once per page.
struct InboxPage<Content: View>: View {
  @ViewBuilder let content: () -> Content
  var body: some View {
    #if FCP_DESK
      Group(content: content)
    #else
      ToolForm(content: content)
    #endif
  }
}
