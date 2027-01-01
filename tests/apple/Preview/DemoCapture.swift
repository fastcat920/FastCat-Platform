import AVFoundation
import SwiftUI

/// Opt-in, window-only QA capture. Never samples other windows, the display,
/// the keyboard, audio or the notification shade. There is no production target membership.
struct PreviewWindow: UIViewRepresentable {
  let scenario: String
  let model: Member

  func makeUIView(context: Context) -> Surface {
    let view = Surface()
    view.isUserInteractionEnabled = false
    view.start = { [weak view] in
      guard ProcessInfo.processInfo.arguments.contains("-RecordPreview") else { return }
      Task { @MainActor [weak view] in
        try? await Task.sleep(nanoseconds: 1_400_000_000)
        guard let window = view?.window, window.isKeyWindow else { return }
        do {
          let capture = try DemoCapture(window: window, scenario: scenario, model: model)
          capture.begin()
        } catch { print("Cannot start preview capture", error) }
      }
    }
    return view
  }
  func updateUIView(_ uiView: Surface, context: Context) {}
  final class Surface: UIView {
    var start: (() -> Void)?
    override func didMoveToWindow() {
      super.didMoveToWindow()
      if window != nil { start?(); start = nil }
    }
  }
}

@MainActor
private final class DemoCapture {
  weak var window: UIWindow?
  private let scenario: String
  private let model: Member
  private let movie: AVAssetWriter
  private let input: AVAssetWriterInput
  private let buffer: AVAssetWriterInputPixelBufferAdaptor
  private let size: CGSize
  private var startTime: Double?
  private var frames = 0
  private var phase = 0
  private weak var scroll: UIScrollView?
  private var measuredScroll: CGFloat = 0
  private var maxBytes: UInt64 = 0
  private var previousFrame: Double?
  private var frameGaps: [Double] = []

  private func sample(_ t: Double) {
    if let previousFrame { frameGaps.append(t - previousFrame) }
    previousFrame = t
    guard frameGaps.count.isMultiple(of: 6) else { return }
    var info = mach_task_basic_info()
    var count = mach_msg_type_number_t(MemoryLayout.size(ofValue: info) / MemoryLayout<integer_t>.size)
    let result = withUnsafeMutablePointer(to: &info) { pointer in
      pointer.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
        task_info(mach_task_self_, task_flavor_t(MACH_TASK_BASIC_INFO), $0, &count)
      }
    }
    if result == KERN_SUCCESS { maxBytes = max(maxBytes, info.resident_size) }
  }

  private var extra: String {
    guard scenario == "history", !frameGaps.isEmpty else { return "" }
    let p95 = frameGaps.sorted()[Int(Double(frameGaps.count - 1) * 0.95)]
    return String(format: ", RSS peak %.1f MiB, callback p95 %.1f ms, >67ms %d",
      Double(maxBytes) / 1_048_576, p95 * 1000, frameGaps.filter { $0 > 0.067 }.count)
  }
  private var duration: Double { scenario == "navigation" ? 10 : 7 }

  init(window: UIWindow, scenario: String, model: Member) throws {
    self.window = window
    self.scenario = scenario
    self.model = model
    let width = 720
    let height = Int(window.bounds.height * CGFloat(width) / window.bounds.width / 2) * 2
    size = CGSize(width: width, height: height)
    let url = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("Preview.mp4")
    if FileManager.default.fileExists(atPath: url.path) { try FileManager.default.removeItem(at: url) }
    movie = try AVAssetWriter(outputURL: url, fileType: .mp4)
    input = AVAssetWriterInput(mediaType: .video, outputSettings: [
      AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: width, AVVideoHeightKey: height,
      AVVideoCompressionPropertiesKey: [AVVideoAverageBitRateKey: 4_000_000, AVVideoExpectedSourceFrameRateKey: 30],
    ])
    input.expectsMediaDataInRealTime = true
    buffer = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: [
      kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA,
      kCVPixelBufferWidthKey as String: width, kCVPixelBufferHeightKey as String: height,
      kCVPixelBufferIOSurfacePropertiesKey as String: [:] as [String: Any],
    ])
    movie.add(input)
  }

  func begin() {
    guard movie.startWriting() else { return }
    movie.startSession(atSourceTime: .zero)
    let link = CADisplayLink(target: self, selector: #selector(frame(_:)))
    link.preferredFrameRateRange = CAFrameRateRange(minimum: 24, maximum: 30, preferred: 30)
    link.add(to: .main, forMode: .common)
  }

  private func mainScroll(in root: UIView) -> UIScrollView? {
    guard !root.isHidden, root.alpha > 0.01, let window,
      root.convert(root.bounds, to: window).intersects(window.bounds) else { return nil }
    if let list = root as? UIScrollView, list.bounds.width > window.bounds.width * 0.7,
      list.bounds.height > window.bounds.height * 0.4,
      list.contentSize.height + list.adjustedContentInset.top + list.adjustedContentInset.bottom > list.bounds.height + 10 {
      return list
    }
    for subview in root.subviews {
      if let list = mainScroll(in: subview) { return list }
    }
    return nil
  }

  private func position(_ fraction: Double, in window: UIWindow) {
    if scroll == nil { scroll = mainScroll(in: window) }
    guard let scroll else { return }
    let top = -scroll.adjustedContentInset.top
    let end = scroll.contentSize.height - scroll.bounds.height + scroll.adjustedContentInset.bottom
    guard end > top else { return }
    let v = max(0, min(1, fraction))
    scroll.setContentOffset(CGPoint(x: 0, y: top + (end - top) * v), animated: false)
    measuredScroll = max(measuredScroll, scroll.contentOffset.y - top)
  }

  private func perform(_ t: Double, window: UIWindow) {
    if scenario == "navigation" {
      switch t {
      case 1.2..<2: if phase == 0 { model.tab = 1; phase = 1 }
      case 2..<3.8: position((t - 2) / 1.8 * 0.28, in: window)
      case 4.4..<5.15: position(0.28 + 0.72 * (t - 4.4) / 0.75, in: window)
      case 5.15..<5.7: position(1, in: window)
      case 5.7..<6.7: position(1 - (t - 5.7), in: window)
      case 6.7..<7: position(0, in: window)
      case 7..<7.7: if phase == 1 { model.tab = 0; phase = 2 }
      case 7.7..<9: if phase == 2 { model.sheet = .notices; phase = 3 }
      case 9...: if phase == 3 { model.sheet = nil; phase = 4 }
      default: break
      }
    } else if scenario == "history" {
      sample(t)
      switch t {
      case 0.8..<1.8: position((t - 0.8) * 0.035, in: window)
      case 1.8..<3.5: position(0.035 + 0.53 * (t - 1.8) / 1.7, in: window)
      case 4.1..<5.9: position(0.565 + 0.435 * (t - 4.1) / 1.8, in: window)
      case 5.9...: position(1, in: window)
      default: break
      }
    } else if scenario == "home" {
      if t >= 5.2 && phase == 0 { model.connected = true; phase = 1 }
      if t >= 6.25 && phase == 1 { model.headlines = []; model.connected = false; phase = 2 }
    } else if scenario == "checkout" {
      if t > 1, t < 3.5 { position((t - 1) / 2.5, in: window) }
      if t >= 3.5, t < 4.5 { position(1, in: window) }
      if t >= 4.5, t < 6.5 { position(1 - (t - 4.5) / 2, in: window) }
    }
  }

  @objc private func frame(_ link: CADisplayLink) {
    if startTime == nil { startTime = link.timestamp }
    let t = link.timestamp - (startTime ?? link.timestamp)
    guard t < duration, let window, window.isKeyWindow,
      window.windowScene?.activationState == .foregroundActive else {
      link.invalidate()
      let data = "frames \(frames), seconds \(t), scrolled \(measuredScroll)\(extra)"
      let url = movie.outputURL.deletingPathExtension().appendingPathExtension("txt")
      input.markAsFinished()
      movie.finishWriting { try? data.write(to: url, atomically: true, encoding: .utf8) }
      return
    }
    perform(t, window: window)
    guard input.isReadyForMoreMediaData, let pool = buffer.pixelBufferPool else { return }
    var next: CVPixelBuffer?
    guard CVPixelBufferPoolCreatePixelBuffer(nil, pool, &next) == kCVReturnSuccess, let pixels = next else { return }
    CVPixelBufferLockBaseAddress(pixels, [])
    let success = render(window, into: pixels)
    CVPixelBufferUnlockBaseAddress(pixels, [])
    if success && buffer.append(pixels, withPresentationTime: CMTime(seconds: t, preferredTimescale: 600)) {
      frames += 1
    }
  }

  private func render(_ window: UIWindow, into pixels: CVPixelBuffer) -> Bool {
    let format = CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue
    guard let ctx = CGContext(data: CVPixelBufferGetBaseAddress(pixels),
      width: Int(size.width), height: Int(size.height), bitsPerComponent: 8,
      bytesPerRow: CVPixelBufferGetBytesPerRow(pixels), space: CGColorSpaceCreateDeviceRGB(),
      bitmapInfo: format) else { return false }
    ctx.translateBy(x: 0, y: size.height)
    ctx.scaleBy(x: size.width / window.bounds.width, y: -size.height / window.bounds.height)
    UIGraphicsPushContext(ctx)
    defer { UIGraphicsPopContext() }
    return window.drawHierarchy(in: window.bounds, afterScreenUpdates: false)
  }
}
