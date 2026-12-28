import SwiftUI

/// Client pages own one scrolling container. On iOS, Form provides native
/// navigation rows, separators, grouped backgrounds and accessible controls.
struct ToolForm<Content: View>: View {
  @ViewBuilder let content: () -> Content

  var body: some View {
    #if os(iOS)
      Form(content: content)
    #else
      ScrollView {
        VStack(alignment: .leading, spacing: 18, content: content)
          .frame(maxWidth: panelWidth).padding(20).frame(maxWidth: .infinity)
      }
    #endif
  }
}

struct ToolSection<Content: View>: View {
  var title: String = ""
  var note: String = ""
  @ViewBuilder let content: () -> Content

  var body: some View {
    #if os(iOS)
      Section {
        content()
      } header: {
        if !title.isEmpty { Text(title).textCase(nil) }
      } footer: {
        if !note.isEmpty { Text(note) }
      }
    #else
      if !title.isEmpty { Text(title).font(.headline) }
      Block {
        content()
        if !note.isEmpty { Text(note).font(.footnote).foregroundStyle(.secondary) }
      }
    #endif
  }
}

struct ToolValue<LabelContent: View>: View {
  let value: String
  @ViewBuilder let label: () -> LabelContent
  @Environment(\.sizeCategory) private var size

  var body: some View {
    if value.isEmpty {
      label()
    } else if size.isAccessibilityCategory {
      VStack(alignment: .leading, spacing: 4) {
        label()
        Text(value).foregroundStyle(.secondary)
      }
    } else {
      #if os(iOS)
        if #available(iOS 16, *) {
          LabeledContent {
            Text(value).multilineTextAlignment(.trailing)
          } label: {
            label()
          }
        } else {
          inline
        }
      #else
        inline
      #endif
    }
  }

  private var inline: some View {
    HStack {
      label()
      Spacer()
      Text(value).foregroundStyle(.secondary).multilineTextAlignment(.trailing)
    }
  }
}

extension View {
  /// Filled buttons need a dark background even when the navigation tint is pale.
  @ViewBuilder func clientPrimaryAction() -> some View {
    #if os(iOS)
      buttonStyle(.borderedProminent).tint(Color.fast)
    #else
      buttonStyle(.borderedProminent)
    #endif
  }

  /// A single action occupies its own Form row on iOS.
  @ViewBuilder func clientRowAction() -> some View {
    #if os(iOS)
      buttonStyle(.automatic)
    #else
      buttonStyle(.borderedProminent)
    #endif
  }
}
