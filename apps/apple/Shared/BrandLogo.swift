import SwiftUI

struct BrandLogo: View {
  private static let image: Image = {
    guard let path = Bundle.main.path(forResource: "fastcat_logo", ofType: "png") else {
      return Image(systemName: "cat.fill")
    }
    #if os(macOS)
      if let bitmap = NSImage(contentsOfFile: path) { return Image(nsImage: bitmap) }
    #else
      if let bitmap = UIImage(contentsOfFile: path) { return Image(uiImage: bitmap) }
    #endif
    return Image(systemName: "cat.fill")
  }()

  var body: some View {
    Self.image.renderingMode(.original).resizable().scaledToFit()
  }
}
