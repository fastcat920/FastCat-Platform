import SwiftUI

/// Client pages own one scrolling container. On iOS, Form provides native
/// navigation rows, separators, grouped backgrounds and accessible controls.
struct ToolForm<Content: View>: View {
  @ViewBuilder let content: () -> Content

  var body: some View {
    #if os(iOS)
      Form(content: content).environment(\.defaultMinListRowHeight, FCLayout.menu).fcCardSpacing()
    #else
      ScrollView {
        VStack(alignment: .leading, spacing: FCLayout.gap, content: content)
          .frame(maxWidth: panelWidth).padding(FCLayout.gap * 2).frame(maxWidth: .infinity)
      }
      #if os(tvOS)
        // Keep scrolled cards out of the native navigation title area.
        .clipped()
      #endif
    #endif
  }
}

#if os(tvOS)
  // Read-only rows need their own focus target, otherwise the remote skips
  // them and jumps directly to the next action in a long page.
  private struct TVReadingFocus: ViewModifier {
    @FocusState private var focused: Bool
    @Environment(\.colorScheme) private var scheme

    func body(content: Content) -> some View {
      content.focusable().focused($focused)
        .focusEffectDisabled()
        .overlay {
          if focused {
            RoundedRectangle(cornerRadius: 18, style: .continuous)
              .stroke(Color.fastInk(in: scheme), lineWidth: 4)
              .padding(-8).allowsHitTesting(false)
          }
        }
    }
  }

  extension View {
    @ViewBuilder func tvReadingFocus(_ enabled: Bool = true) -> some View {
      if enabled {
        modifier(TVReadingFocus())
      } else {
        self
      }
    }
  }
#endif

struct ToolSection<Content: View>: View {
  var title: String = ""
  var note: String = ""
  var menu = false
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
      VStack(alignment: .leading, spacing: FCLayout.gap * 0.65) {
        Block(title: title, menu: menu, content: content)
        if !note.isEmpty {
          Text(note).font(.footnote).foregroundStyle(.secondary)
            .fixedSize(horizontal: false, vertical: true).padding(.horizontal, FCLayout.gap)
        }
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
        AdaptiveValue(value: Text(value).foregroundStyle(.secondary), label: label)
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

/// Keep the summary and its actions in one list row, with one set of card insets.
struct ClientActionCard<Content: View>: View {
  @ViewBuilder var content: () -> Content

  var body: some View {
    Block {
      #if os(iOS)
        VStack(alignment: .leading, spacing: FCDesignTokens.actionGap, content: content)
          .frame(maxWidth: .infinity, alignment: .leading)
          .listRowInsets(EdgeInsets(top: FCDesignTokens.inset, leading: FCDesignTokens.inset,
                                  bottom: FCDesignTokens.inset, trailing: FCDesignTokens.inset))
      #else
        content()
      #endif
    }
  }
}

extension View {
  func clientPrimaryAction(loading: Bool = false, loadingTitle: String? = nil, sweep: Bool = false) -> some View {
    fcAction(.primary, loading: loading, loadingTitle: loadingTitle, sweep: sweep)
  }

  /// Inline operations such as applying a coupon or previewing a gift card.
  func clientRowAction(primary: Bool = false, loading: Bool = false) -> some View {
    fcAction(primary ? .primary : .secondary, size: .medium, loading: loading)
  }
}

/// Shared leading tile and two-line label for service pages.
struct ServiceLabel: View {
  var symbol: String
  var title: String
  var subtitle: String = ""
  var tint: Color? = nil
  @Environment(\.colorScheme) private var scheme

  var body: some View {
    let color = tint ?? Color.fastInk(in: scheme)
    HStack(spacing: FCLayout.gap) {
      Image(systemName: symbol)
        .font(.body.weight(.medium)).foregroundStyle(color)
        .frame(width: FCLayout.medium, height: FCLayout.medium)
        .background(color.opacity(0.12), in: RoundedRectangle(cornerRadius: FCLayout.medium * 0.28))
        .accessibilityHidden(true)
      VStack(alignment: .leading, spacing: 4) {
        Text(title).font(.body.weight(.semibold))
        if !subtitle.isEmpty {
          Text(subtitle).font(.footnote).foregroundStyle(.secondary)
        }
      }.fixedSize(horizontal: false, vertical: true)
    }
    .multilineTextAlignment(.leading)
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.vertical, 5)
  }
}

extension Value {
  var serviceTimestamp: String {
    guard int > 0 else { return "—" }
    let locale = Locale(identifier: InterfaceLanguage.usesEnglish ? "en_GB" : "zh_CN")
    return Date(timeIntervalSince1970: TimeInterval(int))
      .formatted(.dateTime.year().month(.twoDigits).day(.twoDigits).hour().minute().locale(locale))
  }
}

struct ServiceBadge: View {
  enum Tone {
    case success, warning, failure, neutral
  }

  var text: String
  var tone: Tone
  @Environment(\.colorScheme) private var scheme

  private var color: Color {
    switch tone {
    case .success: return scheme == .dark ? .green : Color(red: 0.03, green: 0.40, blue: 0.21)
    case .warning: return scheme == .dark ? .orange : Color(red: 0.56, green: 0.30, blue: 0.05)
    case .failure: return scheme == .dark ? Color(red: 1, green: 0.49, blue: 0.46) : Color(red: 0.70, green: 0.14, blue: 0.13)
    case .neutral: return .secondary
    }
  }

  var body: some View {
    Text(text).font(.caption.weight(.semibold))
      .foregroundStyle(color)
      .padding(.horizontal, 9).padding(.vertical, 5)
      .background(color.opacity(0.12), in: Capsule())
      .fixedSize(horizontal: true, vertical: false)
  }
}

/// Never abbreviate the unit or lose a digit to fit one more column.
struct ServiceStats: View {
  struct Item {
    let title: String
    let value: String
    let symbol: String
    let color: Color
    init(_ title: String, _ value: String, _ symbol: String, _ color: Color) {
      self.title = title
      self.value = value
      self.symbol = symbol
      self.color = color
    }
  }
  let items: [Item]
  @Environment(\.sizeCategory) private var size

  var body: some View {
    Group {
      if size.isAccessibilityCategory {
        rows
      } else if #available(iOS 16, macOS 13, *) {
        ViewThatFits(in: .horizontal) {
          columns
          rows
        }
      } else {
        rows
      }
    }.monospacedDigit().padding(.vertical, 6)
  }

  private func label(_ item: Item) -> some View {
    HStack(spacing: 4) {
      Image(systemName: item.symbol).foregroundStyle(item.color).accessibilityHidden(true)
      Text(item.title).foregroundStyle(.secondary)
    }.font(.footnote)
  }

  private var columns: some View {
    HStack(spacing: FCLayout.gap) {
      ForEach(items.indices, id: \.self) { index in
        let item = items[index]
        VStack(spacing: 6) {
          label(item)
          Text(item.value).font(.body.weight(.semibold))
        }
        .fixedSize()
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .combine)
      }
    }
  }

  private var rows: some View {
    VStack(alignment: .leading, spacing: 8) {
      ForEach(items.indices, id: \.self) { index in
        let item = items[index]
        ToolValue(value: item.value) { label(item) }.accessibilityElement(children: .combine)
      }
    }
  }
}
