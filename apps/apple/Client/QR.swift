import CoreImage.CIFilterBuiltins
import SwiftUI

func paymentImage(_ url: URL) -> CGImage? {
  let generator = CIFilter.qrCodeGenerator()
  generator.message = Data(url.absoluteString.utf8)
  generator.correctionLevel = "M"
  guard let output = generator.outputImage else { return nil }
  return CIContext().createCGImage(output, from: output.extent)
}

struct LoginCode: View {
  @EnvironmentObject private var model: Member
  @State private var challenge = Value.none
  @State private var image: CGImage?
  @State private var retry = 0
  @State private var expired = false
  func begin() async {
    image = nil
    expired = false
    do {
      let qr = try await model.api.call("qr")
      try Task.checkCancellation()
      let generator = CIFilter.qrCodeGenerator()
      generator.message = Data("fastcat://login/\(qr.id)".utf8)
      generator.correctionLevel = "M"
      guard let out = generator.outputImage,
        let picture = CIContext().createCGImage(out, from: out.extent)
      else { throw Failure("unavailable") }
      challenge = qr
      image = picture
      while qr["expires"].int > Int(Date().timeIntervalSince1970) {
        try await Task.sleep(nanoseconds: 2_000_000_000)
        do {
          let state = try await model.api.call("claim", ["id": qr["id"]])
          model.restoreUnread(state)
          model.restoreChoice(state)
          model.signedIn = true
          model.sheet = nil
          await model.reload()
          return
        } catch let e as Failure where e.code == "pending" { continue }
      }
      expired = true
    } catch {
      if !Task.isCancelled {
        expired = true
        model.handle(error)
      }
    }
  }
  var body: some View {
    VStack(spacing: 24) {
      if expired {
        Button(tr("刷新二维码")) { retry += 1 }
          .fcAction(.secondary, size: .medium)
      } else if let image {
        Image(decorative: image, scale: 1)
          .interpolation(.none).resizable().scaledToFit()
          .frame(maxWidth: panelWidth * 0.54, maxHeight: panelWidth * 0.54)
          .padding(28).background(.white, in: RoundedRectangle(cornerRadius: 20))
        Text(tr("核对码  {0}", challenge["check"].string)).font(.title.bold())
        Text(tr("在已登录的手机上打开「我的」→「设备管理」→「扫码登录」，核对码一致后确认。"))
          .foregroundStyle(.secondary)
      } else {
        ProgressView()
      }
    }.frame(maxWidth: panelWidth).padding(28).task(id: retry) { await begin() }
  }
}

#if os(iOS)
  import VisionKit
  import AVFoundation
  struct Scanner: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var model: Member
    @State private var qr = Value.none
    @State private var error: String?
    @State private var busy = false
    @State private var allowed = false
    func read(_ value: String) {
      guard !busy, qr.id.isEmpty else { return }
      guard value.range(of: "^fastcat://login/[a-f0-9]{48}$", options: .regularExpression) != nil
      else {
        error = tr("请扫描快猫登录二维码")
        return
      }
      busy = true
      Task {
        defer { busy = false }
        do {
          qr = try await model.api.call("inspect", ["id": .string(String(value.suffix(48)))])
        } catch { self.error = tr("二维码无效或已过期") }
      }
    }
    func approve() async {
      guard !busy else { return }
      busy = true
      defer { busy = false }
      do {
        _ = try await model.api.call("approve", ["id": qr["id"], "check": qr["check"]])
        model.sheet = nil
        model.feedback.show(tr("已确认登录"))
      } catch { model.handle(error) }
    }
    var body: some View {
      VStack(spacing: 24) {
        if !qr.id.isEmpty {
          Form {
            Section {
              Text(tr("允许 {0} 登录？", qr.name)).font(.headline)
              Text(tr("核对码  {0}", qr["check"].string)).font(.title.bold())
              Text(tr("仅当你在目标设备上发起登录，且两端核对码一致时才确认。"))
            }
            Section {
              FCButtonGroup {
                Button(tr("确认登录")) { Task { await approve() } }.clientPrimaryAction(loading: busy)
                Button(tr("取消")) { dismiss() }.fcAction(.neutral)
              }.disabled(busy).fcStandalone()
            }
          }
        } else if let error {
          Label(error, systemImage: "camera").foregroundStyle(.secondary).padding()
        } else if allowed {
          if #available(iOS 16, *), DataScannerViewController.isSupported,
            DataScannerViewController.isAvailable
          {
            Camera(found: read, unavailable: cameraFailed)
          } else {
            QRVideoPreview(found: read, unavailable: cameraFailed)
          }
        } else {
          ProgressView()
        }
      }.task {
        guard await AVCaptureDevice.requestAccess(for: .video) else {
          error = tr("无法使用相机，请检查权限或使用密码登录。")
          return
        }
        if !Task.isCancelled { allowed = true }
      }
    }

    private func cameraFailed() {
      error = tr("无法启动相机，请检查权限或使用密码登录。")
    }
  }

  @available(iOS 16, *)
  private struct Camera: UIViewControllerRepresentable {
    let found: (String) -> Void
    let unavailable: () -> Void
    class Coordinator: NSObject, DataScannerViewControllerDelegate {
      let parent: Camera
      init(_ parent: Camera) { self.parent = parent }
      func dataScanner(
        _ scanner: DataScannerViewController, didAdd addedItems: [RecognizedItem],
        allItems: [RecognizedItem]
      ) {
        for item in addedItems {
          if case .barcode(let code) = item, let value = code.payloadStringValue {
            scanner.stopScanning()
            parent.found(value)
            return
          }
        }
      }
    }
    func makeCoordinator() -> Coordinator { Coordinator(self) }
    func makeUIViewController(context: Context) -> DataScannerViewController {
      let scanner = DataScannerViewController(
        recognizedDataTypes: [.barcode(symbologies: [.qr])], recognizesMultipleItems: false)
      scanner.delegate = context.coordinator
      Task { @MainActor in do { try scanner.startScanning() } catch { unavailable() } }
      return scanner
    }
    func updateUIViewController(_ uiViewController: DataScannerViewController, context: Context) {}
    static func dismantleUIViewController(
      _ uiViewController: DataScannerViewController, coordinator: Coordinator
    ) { uiViewController.stopScanning() }
  }
#endif
