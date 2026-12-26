import SwiftUI

/// Keep a single navigation column on iOS 15, including iPad and sheets.
struct NavigationContainer<Content: View>: View {
  @ViewBuilder var content: () -> Content

  var body: some View {
    if #available(iOS 16, macOS 13, *) {
      NavigationStack { content() }
    } else {
      #if os(iOS)
        NavigationView { content() }.navigationViewStyle(.stack)
      #else
        content()
      #endif
    }
  }
}

extension View {
  @ViewBuilder
  func onValueChange<T: Equatable>(_ value: T, action: @escaping (T, T) -> Void) -> some View {
    if #available(iOS 17, macOS 14, tvOS 17, *) {
      onChange(of: value) { old, new in action(old, new) }
    } else {
      onChange(of: value) { [value] new in action(value, new) }
    }
  }
}
