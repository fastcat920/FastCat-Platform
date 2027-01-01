import SwiftUI

/// Use the shipping styles without the VPN, credentials, store or order services.
@main struct ButtonChecks: App {
  var body: some Scene {
    WindowGroup {
      if CommandLine.arguments.contains("--form") {
        OrderRow().dynamicTypeSize(.large)
      } else if CommandLine.arguments.contains("--compact") {
        VStack(spacing: 20) {
          FCButtonGroup {
            Button("Renew plan") {}.fcAction(.primary)
            Button("Start next cycle") {}.fcAction(.secondary)
          }.frame(width: 192).dynamicTypeSize(.large)
          FCButtonGroup {
            Button("Pay") {}.fcAction(.primary)
            Button("Cancel", role: .destructive) {}.fcAction(.destructive)
          }.dynamicTypeSize(.accessibility2)
        }.padding()
      } else {
        Actions().dynamicTypeSize(.large)
      }
    }
  }
}

private struct Actions: View {
  @State private var value = 0
  @State private var selected = 0

  var body: some View {
    VStack(spacing: 10) {
      Text("value=\(value) mode=\(selected)").accessibilityIdentifier("status")
      Button("Buy") { value += 1 }.fcAction(.primary)
      FCButtonGroup {
        Button("Renew") { value += 2 }.fcAction(.primary)
        Button("Next") { value += 4 }.fcAction(.secondary)
      }
      Button("Redeem") { value += 8 }.fcAction(.secondary, size: .medium)
      Button("Copy") { value += 16 }.fcAction(.neutral, size: .small)
      HStack(spacing: 12) {
        Button { value += 32 } label: {
          Label("Refresh", systemImage: "arrow.clockwise")
        }.buttonStyle(FCIconButton())
        Button { value += 512 } label: {
          Label("Messages", systemImage: "bell")
        }.buttonStyle(FCIconButton(badge: "3")).accessibilityValue("3 unread")
        Button { value += 1024 } label: {
          Label("Send", systemImage: "arrow.up")
        }.buttonStyle(FCIconButton(prominent: true)).disabled(true)
      }
      Button("Blocked") { value += 64 }.fcAction(.primary).disabled(true)
      Button("Loading") { value += 128 }.fcAction(.primary, loading: true).accessibilityIdentifier("loading")
      FCSegmentedPicker(label: "Routing", options: [(0, "Smart"), (1, "Global")], selection: $selected)
      Menu {
        Button("Coupon") { value += 256 }
      } label: { FCMenuLabel(title: "Choose") }.buttonStyle(.plain)
    }.padding()
  }
}

private struct OrderRow: View {
  @State private var submitting = false
  @State private var confirm = false

  var body: some View {
    Form {
      FCButtonGroup {
        Button("Submit") { submitting = true }
          .fcAction(.primary, loading: submitting, loadingTitle: "Submitting…")
          .accessibilityIdentifier("submit")
        Button("Cancel order", role: .destructive) { confirm = true }
          .fcAction(.destructive).disabled(submitting)
          .alert("Cancel this order?", isPresented: $confirm) {
            Button("Keep order", role: .cancel) {}
          }
      }
    }
  }
}
