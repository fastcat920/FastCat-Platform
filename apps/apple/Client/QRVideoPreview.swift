#if os(iOS)
  import AVFoundation
  import SwiftUI

  /// For iOS 15 and hardware without VisionKit's live text scanner.
  struct QRVideoPreview: UIViewRepresentable {
    let found: (String) -> Void
    let unavailable: () -> Void

    final class Preview: UIView {
      override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }
      var video: AVCaptureVideoPreviewLayer? { layer as? AVCaptureVideoPreviewLayer }

      override func layoutSubviews() {
        super.layoutSubviews()
        guard let orientation = window?.windowScene?.interfaceOrientation,
          let direction = AVCaptureVideoOrientation(rawValue: orientation.rawValue),
          let connection = video?.connection, connection.isVideoOrientationSupported
        else { return }
        connection.videoOrientation = direction
      }
    }

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> Preview {
      let view = Preview()
      view.video?.videoGravity = .resizeAspectFill
      view.video?.session = context.coordinator.capture.session
      context.coordinator.start()
      return view
    }

    func updateUIView(_ view: Preview, context: Context) {}

    static func dismantleUIView(_ view: Preview, coordinator: Coordinator) {
      coordinator.stop()
      view.video?.session = nil
    }

    @MainActor
    final class Coordinator: NSObject, @preconcurrency AVCaptureMetadataOutputObjectsDelegate {
      fileprivate let capture = Capture()
      private var callbacks: QRVideoPreview?
      init(_ parent: QRVideoPreview) { callbacks = parent }

      func start() {
        capture.start(delegate: self)
      }

      func stop() {
        callbacks = nil
        capture.stop()
      }

      fileprivate func finish(_ value: String?) {
        guard let callbacks else { return }
        stop()
        if let value { callbacks.found(value) } else { callbacks.unavailable() }
      }

      func metadataOutput(
        _ output: AVCaptureMetadataOutput, didOutput metadata: [AVMetadataObject],
        from connection: AVCaptureConnection
      ) {
        for case let code as AVMetadataMachineReadableCodeObject in metadata {
          if code.type == .qr, let value = code.stringValue {
            finish(value)
            return
          }
        }
      }
    }

    // Session setup and blocking start/stop always run on this serial queue.
    fileprivate final class Capture: @unchecked Sendable {
      let session = AVCaptureSession()
      private let queue = DispatchQueue(label: "com.fastcat.platform.qr.capture")

      func start(delegate: Coordinator) {
        queue.async { [self, weak delegate] in
          guard let delegate else { return }
          let output = AVCaptureMetadataOutput()
          guard let camera = AVCaptureDevice.default(for: .video),
            let input = try? AVCaptureDeviceInput(device: camera),
            session.canAddInput(input), session.canAddOutput(output)
          else {
            DispatchQueue.main.async { delegate.finish(nil) }
            return
          }
          session.addInput(input)
          session.addOutput(output)
          guard output.availableMetadataObjectTypes.contains(.qr) else {
            DispatchQueue.main.async { delegate.finish(nil) }
            return
          }
          output.setMetadataObjectsDelegate(delegate, queue: .main)
          output.metadataObjectTypes = [.qr]
          session.startRunning()
          if !session.isRunning { DispatchQueue.main.async { delegate.finish(nil) } }
        }
      }

      func stop() {
        queue.async { [self] in
          if session.isRunning { session.stopRunning() }
        }
      }
    }
  }
#endif
