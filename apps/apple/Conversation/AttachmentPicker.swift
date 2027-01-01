#if os(iOS)
  import PhotosUI
  import SwiftUI
  import UniformTypeIdentifiers

  /// Both pickers grant access to the selected photo only.
  struct AttachmentPicker: View {
    var title: String?
    let accepted: (Data) -> Void
    let failed: (Error) -> Void
    @State private var presented = false
    @State private var provider: NSItemProvider?

    var body: some View {
      Group {
        if #available(iOS 16, *) {
          PhotoButton(title: title) { data in await prepare(data) }
        } else {
          Button {
            presented = true
          } label: {
            PhotoLabel(title: title)
          }
          .sheet(isPresented: $presented) {
            ImagePicker { selection in
              presented = false
              provider = selection
            }
          }
          .task(id: provider) {
            guard let provider else { return }
            let data: Data? = await withCheckedContinuation { continuation in
              provider.loadDataRepresentation(forTypeIdentifier: UTType.image.identifier) {
                data, _ in
                continuation.resume(returning: data)
              }
            }
            await prepare(data)
            if !Task.isCancelled { self.provider = nil }
          }
        }
      }.frame(minWidth: 36)
    }

    private func prepare(_ data: Data?) async {
      guard !Task.isCancelled else { return }
      let preview = await data.flatMap { UIImage(data: $0) }?.byPreparingThumbnail(
        ofSize: CGSize(width: 1080, height: 1080))
      guard !Task.isCancelled else { return }
      guard let jpeg = preview?.jpegData(compressionQuality: 0.65), jpeg.count <= 524_288 else {
        failed(Failure("image_size"))
        return
      }
      accepted(jpeg)
    }
  }

  private struct PhotoLabel: View {
    let title: String?
    var body: some View {
      if let title {
        Label(title, systemImage: "photo")
      } else {
        Label(tr("添加图片"), systemImage: "photo").labelStyle(.iconOnly).frame(width: 44, height: 44).contentShape(Rectangle())
      }
    }
  }

  @available(iOS 16, *)
  private struct PhotoButton: View {
    let title: String?
    let selected: (Data?) async -> Void
    @State private var selection: PhotosPickerItem?

    var body: some View {
      PhotosPicker(selection: $selection, matching: .images) {
        PhotoLabel(title: title)
      }.task(id: selection) {
        guard let selection else { return }
        await selected(try? await selection.loadTransferable(type: Data.self))
        if !Task.isCancelled { self.selection = nil }
      }
    }
  }

  private struct ImagePicker: UIViewControllerRepresentable {
    let selected: (NSItemProvider?) -> Void

    func makeCoordinator() -> Coordinator { Coordinator(selected) }

    func makeUIViewController(context: Context) -> PHPickerViewController {
      var options = PHPickerConfiguration()
      options.filter = .images
      options.selectionLimit = 1
      let picker = PHPickerViewController(configuration: options)
      picker.delegate = context.coordinator
      return picker
    }

    func updateUIViewController(_ picker: PHPickerViewController, context: Context) {}

    final class Coordinator: NSObject, PHPickerViewControllerDelegate {
      let selected: (NSItemProvider?) -> Void
      init(_ selected: @escaping (NSItemProvider?) -> Void) { self.selected = selected }

      func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        selected(results.first?.itemProvider)
      }
    }
  }
#endif
