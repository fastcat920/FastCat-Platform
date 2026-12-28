import SwiftUI

/// Keep the native label layout for pickers, switches, buttons and navigation links.
struct SettingsLabel: View {
  let title: String
  let symbol: String
  let color: Color
  #if os(iOS)
    @ScaledMetric(relativeTo: .body) private var side: CGFloat = 29
  #endif

  var body: some View {
    #if os(iOS)
      let size = min(side, 40)
      Label {
        Text(title)
      } icon: {
        Image(systemName: symbol)
          .resizable()
          .scaledToFit()
          .symbolVariant(.fill)
          .symbolRenderingMode(.monochrome)
          .font(.body.weight(.medium))
          .frame(width: size * 0.66, height: size * 0.66)
          .foregroundStyle(.white)
          .frame(width: size, height: size)
          .background {
            let tile = RoundedRectangle(cornerRadius: size * 0.24, style: .continuous)
            if #available(iOS 16, *) {
              tile.fill(color.gradient)
            } else {
              tile.fill(color)
            }
          }
          .accessibilityHidden(true)
      }
    #else
      Label(title, systemImage: symbol)
    #endif
  }
}
