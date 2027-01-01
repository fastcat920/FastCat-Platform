// Run from the repository root with: bash tools/app-icons.sh
// Package the original transparent mark at platform-specific sizes. Do not
// recolor it or bake a phone's system mask into a home screen icon.
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

let root = URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
let source = root.appendingPathComponent("design/brand/drawable-nodpi/fastcat_logo.png")
let mark = CGImageSourceCreateImageAtIndex(CGImageSourceCreateWithURL(source as CFURL, nil)!, 0, nil)!
let apple = "apps/apple/Icons"
let shell = "design/icons"
let web = "apps/web/public/assets"
typealias Fields = [String: Any]

func write(_ name: String, _ bytes: Data) throws {
  let file = root.appendingPathComponent(name)
  if (try? Data(contentsOf: file)) == bytes { return }
  try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
  try bytes.write(to: file, options: .atomic)
}

func catalog(_ directory: String, _ fields: Fields = [:]) throws {
  var json = fields
  json["info"] = ["version": 1, "author": "xcode"] as Fields
  var bytes = try JSONSerialization.data(withJSONObject: json, options: [.prettyPrinted, .sortedKeys])
  bytes.append(10)
  try write(directory + "/Contents.json", bytes)
}

enum Plate { case opaque, desktop, mac, foreground, background }

func png(_ width: Int, _ height: Int, _ plate: Plate, _ coverage: CGFloat) -> Data {
  let opaque = plate == .opaque || plate == .background
  let alpha: CGImageAlphaInfo = opaque ? .noneSkipLast : .premultipliedLast
  let g = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8,
                    bytesPerRow: width * 4, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                    bitmapInfo: alpha.rawValue)!
  let canvas = CGRect(x: 0, y: 0, width: width, height: height)
  let side = min(canvas.width, canvas.height)
  g.interpolationQuality = .high
  g.clear(canvas)
  g.setFillColor(CGColor(gray: 1, alpha: 1))
  if opaque {
    g.fill(canvas)
  } else if plate != .foreground {
    let inset = side * (plate == .mac ? 0.096 : 0.025)
    let radius = (side - 2 * inset) * 0.22
    g.addPath(CGPath(roundedRect: canvas.insetBy(dx: inset, dy: inset),
                     cornerWidth: radius, cornerHeight: radius, transform: nil))
    g.fillPath()
  }
  if plate != .background {
    // The source includes asymmetrical whitespace. Center its visible bounds,
    // preserving aspect ratio even on the television's landscape tile.
    let scale = side * coverage / 742
    g.draw(mark, in: CGRect(x: canvas.midX - 533 * scale,
                            y: canvas.midY - 549 * scale,
                            width: CGFloat(mark.width) * scale, height: CGFloat(mark.height) * scale))
  }
  let bytes = NSMutableData()
  let dest = CGImageDestinationCreateWithData(bytes, UTType.png.identifier as CFString, 1, nil)!
  CGImageDestinationAddImage(dest, g.makeImage()!, nil)
  precondition(CGImageDestinationFinalize(dest))
  return bytes as Data
}

func appIcons() throws {
  let mobile = "\(apple)/Mobile.xcassets"
  try catalog(mobile)
  try catalog(mobile + "/AppIcon.appiconset", ["images": [
    ["idiom": "universal", "platform": "ios", "size": "1024x1024", "filename": "FastCat.png"]
  ]])
  try write(mobile + "/AppIcon.appiconset/FastCat.png", png(1024, 1024, .opaque, 0.69))
  let desktop = "\(apple)/Mac.xcassets"
  try catalog(desktop)
  var mac: [Fields] = []
  for pt in [16, 32, 128, 256, 512] {
    for scale in 1...2 {
      let pixels = pt * scale
      let file = "icon-\(pt)@\(scale)x.png"
      mac.append(["idiom": "mac", "scale": "\(scale)x", "size": "\(pt)x\(pt)", "filename": file])
      try write(desktop + "/AppIcon.appiconset/" + file, png(pixels, pixels, .mac, pixels <= 32 ? 0.63 : 0.57))
    }
  }
  try catalog(desktop + "/AppIcon.appiconset", ["images": mac])
}

func television() throws {
  let catalogRoot = apple + "/TV.xcassets"
  try catalog(catalogRoot)
  let folder = catalogRoot + "/AppIcon.brandassets"
  var items: [Fields] = []
  for (name, w, h, scales, role) in [
    ("Small", 400, 240, 2, "primary-app-icon"), ("Large", 1280, 768, 1, "primary-app-icon"),
    ("Shelf", 1920, 720, 2, "top-shelf-image"), ("Wide", 2320, 720, 2, "top-shelf-image-wide")
  ] {
    let icon = role == "primary-app-icon"
    let filename = name + (icon ? ".imagestack" : ".imageset")
    let base = folder + "/" + filename
    items.append(["idiom": "tv", "filename": filename, "size": "\(w)x\(h)", "role": role])
    let layers = ["Foreground.imagestacklayer", "Background.imagestacklayer"]
    if icon { try catalog(base, ["layers": layers.map { ["filename": $0] }]) }
    for part in 0..<(icon ? 2 : 1) {
      let layer = base + "/" + layers[part]
      if icon { try catalog(layer) }
      let set = icon ? layer + "/Content.imageset" : base
      let plate: Plate = icon ? (part == 0 ? .foreground : .background) : .opaque
      var images: [Fields] = []
      for scale in 1...scales {
        let file = "\(name)-\(part)@\(scale)x.png"
        try write(set + "/" + file, png(w * scale, h * scale, plate, icon ? 0.68 : 0.53))
        images.append(["filename": file, "idiom": "tv", "scale": "\(scale)x"])
      }
      try catalog(set, ["images": images])
    }
  }
  try catalog(folder, ["assets": items])
}

try appIcons()
try television()
// SystemUI takes only the alpha mask. Use the 24dp status glyph at xxxhdpi
// instead of decoding the 1024px launcher artwork for every notification.
try write("apps/android/src/main/res/drawable-xxxhdpi/fastcat_status.png", png(96, 96, .foreground, 0.86))
try write("\(shell)/fastcat-512.png", png(512, 512, .desktop, 0.68))
// A size-specific ICO preserves the extra ink at small taskbar resolutions.
let windows = [16, 20, 24, 32, 40, 48, 64, 128, 256]
var ico = Data()
func appendLE<T: FixedWidthInteger>(_ value: T) {
  var n = value.littleEndian
  withUnsafeBytes(of: &n) { ico.append(contentsOf: $0) }
}
appendLE(UInt16(0))
appendLE(UInt16(1))
appendLE(UInt16(windows.count))
var frames = Data()
for pixels in windows {
  let frame = png(pixels, pixels, .desktop, pixels <= 32 ? 0.75 : 0.68)
  let size = UInt8(truncatingIfNeeded: pixels)
  ico.append(contentsOf: [size, size, 0, 0])
  appendLE(UInt16(1))
  appendLE(UInt16(32))
  appendLE(UInt32(frame.count))
  appendLE(UInt32(6 + windows.count * 16 + frames.count))
  frames.append(frame)
}
ico.append(frames)
try write("build/icons/FastCat.ico", ico)
for pixels in [180, 192, 512] {
  try write("\(web)/fastcat-\(pixels).png", png(pixels, pixels, .opaque, 0.69))
}
try write("\(web)/fastcat-maskable.png", png(512, 512, .opaque, 0.55))
try write("\(web)/fastcat-favicon.png", png(48, 48, .desktop, 0.74))
