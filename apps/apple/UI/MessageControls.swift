import SwiftUI

#if os(macOS) || os(tvOS)
  /// Share the home surface across forms, menu groups and plan cards. tvOS
  /// supplies its own focus ring, so keep it outside the card's drawing layer.
  struct FCPanelSurface: View {
    var radius: CGFloat = 22
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
      let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
      #if os(tvOS)
        let fill = Color.white.opacity(scheme == .dark ? 0.10 : 0.72)
      #else
        let fill = Color.white.opacity(scheme == .dark ? 0.075 : 0.96)
      #endif
      shape.fill(fill)
        .shadow(color: .black.opacity(0.045), radius: 7, y: 3)
        .overlay {
          if contrast == .increased { shape.strokeBorder(Color.primary.opacity(0.45), lineWidth: 1) }
        }
        .allowsHitTesting(false)
    }
  }
#endif

struct Block<Content: View>: View {
  var title = ""
  var menu = false
  @ViewBuilder var content: () -> Content
  var body: some View {
    #if os(iOS) && !FCP_DESK
      ToolSection(title: title, content: content)
    #elseif os(iOS)
      VStack(alignment: .leading, spacing: 14) {
        if !title.isEmpty { Text(title).font(.headline) }
        content()
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(20)
      .background(.background, in: RoundedRectangle(cornerRadius: 22))
      .overlay { RoundedRectangle(cornerRadius: 22).stroke(.secondary.opacity(0.22)) }
    #else
      #if os(macOS)
        let gap: CGFloat = menu ? 0 : FCLayout.gap
        let inset: CGFloat = 18
      #else
        let gap: CGFloat = FCLayout.gap
        let inset: CGFloat = 32
      #endif
      VStack(alignment: .leading, spacing: FCLayout.gap * 0.65) {
        if !title.isEmpty {
          Text(title).font(.subheadline.weight(.semibold)).foregroundStyle(.secondary)
            .padding(.horizontal, inset).accessibilityAddTraits(.isHeader)
        }
        VStack(alignment: .leading, spacing: gap, content: content)
          .frame(maxWidth: .infinity, alignment: .leading)
          .padding(.horizontal, inset)
          .padding(.vertical, menu && gap == 0 ? 4 : inset)
          .background { FCPanelSurface() }
      }
    #endif
  }
}

struct Action: View {
  var title: String
  var icon: String
  var iconBackground: Color? = nil
  var value: String = ""
  var rowHeight: CGFloat? = nil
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
          #if FCP_DESK
            Image(systemName: icon).frame(minWidth: 25)
            Text(title)
          #else
            ToolValue(value: value) {
              SettingsLabel(title: title, symbol: icon, color: iconBackground ?? .fast)
            }
          #endif
          #if FCP_DESK
            Spacer()
            if !value.isEmpty { Text(value).foregroundStyle(.secondary) }
          #else
            if value.isEmpty { Spacer(minLength: 0) }
          #endif
          Image(systemName: "chevron.forward").font(.footnote.weight(.semibold))
            .foregroundStyle(.secondary).accessibilityHidden(true)
        }
        #if os(macOS)
          .frame(minHeight: rowHeight ?? FCLayout.menu)
        #elseif os(tvOS)
          .frame(minHeight: (rowHeight ?? FCLayout.menu) - 32)
        #endif
        .contentShape(Rectangle())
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
