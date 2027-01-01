import SwiftUI

enum FCDesignTokens {
  enum Size { case regular, medium, small }
  enum Tone { case primary, secondary, neutral, destructive }
}

extension View {
  /// Conversation and inbox views are also shared with the staff, TV and desktop clients.
  @ViewBuilder func fcAction(
    _ tone: FCDesignTokens.Tone, size: FCDesignTokens.Size = .regular, fullWidth: Bool? = nil,
    loading: Bool = false, loadingTitle: String? = nil, sweep: Bool = false
  ) -> some View {
    #if os(iOS) && !FCP_DESK
      let progress = loading ? (loadingTitle ?? tr("正在处理…")) : nil
      let button = buttonStyle(FCButton(
        tone: tone, size: size, fullWidth: fullWidth ?? (size != .small), progress: progress, sweep: sweep))
      if let progress {
        button.disabled(true).accessibilityLabel(progress)
      } else {
        button
      }
    #elseif os(iOS)
      if tone == .primary {
        self.buttonStyle(FCGlassPress(prominent: true, staffAction: true)).foregroundStyle(.white).tint(.white)
      } else {
        self.buttonStyle(FCGlassPress(staffAction: true)).foregroundStyle(tone == .destructive ? Color.red : Color.primary)
      }
    #else
      #if os(macOS)
        let button = buttonStyle(FCDesktopButton(tone: tone, size: size, fullWidth: fullWidth ?? (size == .regular), loading: loading))
      #else
        let button = buttonStyle(FCTelevisionButton(tone: tone, size: size, fullWidth: fullWidth ?? (size == .regular), loading: loading))
      #endif
      if loading {
        button.disabled(true).accessibilityLabel(loadingTitle ?? tr("正在处理…"))
      } else {
        button
      }
    #endif
  }
}
