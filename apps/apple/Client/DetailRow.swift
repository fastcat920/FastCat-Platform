import SwiftUI

#if !os(iOS)
  /// Don't truncate a long email, server address, currency amount or translation.
  struct AdaptiveValue<Trailing: View, Leading: View>: View {
    let value: Trailing
    let leading: Leading

    init(value: Trailing, @ViewBuilder label: () -> Leading) {
      self.value = value
      self.leading = label()
    }

    var body: some View {
      #if os(macOS)
        if #available(macOS 13, *) {
          fitted
        } else {
          HStack(spacing: FCLayout.gap) {
            leading.layoutPriority(1)
            Spacer(minLength: 0)
            value.multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
          }
        }
      #else
        fitted
      #endif
    }

    @available(macOS 13, *)
    private var fitted: some View {
      ViewThatFits(in: .horizontal) {
        inline
        stacked
      }
    }

    private var inline: some View {
      HStack(spacing: FCLayout.gap) {
        leading.fixedSize()
        Spacer(minLength: 0)
        value.fixedSize()
      }
    }

    private var stacked: some View {
      VStack(alignment: .leading, spacing: 4) {
        leading
        value.fixedSize(horizontal: false, vertical: true)
      }.frame(maxWidth: .infinity, alignment: .leading)
    }
  }
#endif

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

  private var columns: some View {
    HStack(alignment: .firstTextBaseline) {
      Text(title)
      Spacer(minLength: 12)
      content.multilineTextAlignment(.trailing)
    }.accessibilityElement(children: .combine)
  }

  var body: some View {
    #if !os(iOS)
      AdaptiveValue(value: content) { Text(title) }.accessibilityElement(children: .combine)
    #else
      if #available(iOS 16, *) {
        LabeledContent(title) { content }
      } else {
        columns
      }
    #endif
  }
}
