import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

struct ChatFile: Decodable, Identifiable {
    let id, name, mediaType: String
    let size: Int
}

struct Attachment: Codable, Equatable {
    let name, mediaType, url: String
    static let maxBytes = 10 * 1024 * 1024

    var isImage: Bool { ["image/png", "image/jpeg", "image/gif", "image/webp"].contains(mediaType) }

    // The draft stores base64. Count bytes without decoding every attachment again.
    var size: Int {
        guard let comma = url.firstIndex(of: ",") else { return 0 }
        let padding = url.hasSuffix("==") ? 2 : url.hasSuffix("=") ? 1 : 0
        return url[url.index(after: comma)...].utf8.count / 4 * 3 - padding
    }

    static func validName(_ name: String) -> Bool {
        !name.isEmpty && name != "." && name != ".." && name.utf8.count <= 255 &&
        !name.contains("/") && !name.contains("\\") && name.rangeOfCharacter(from: .controlCharacters) == nil
    }

    static func read(_ file: URL) async throws -> Self {
        let access = file.startAccessingSecurityScopedResource()
        defer { if access { file.stopAccessingSecurityScopedResource() } }
        let data = try readData(file)
        let type = try file.resourceValues(forKeys: [.contentTypeKey]).contentType?.preferredMIMEType ?? "application/octet-stream"
        return Attachment(name: file.lastPathComponent, mediaType: type, url: "data:\(type);base64," + data.base64EncodedString())
    }

    static func readData(_ file: URL) throws -> Data {
        let info = try file.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey])
        guard validName(file.lastPathComponent), info.isRegularFile == true, info.isSymbolicLink != true else {
            throw AttachmentError("Choose a regular file with a valid filename.")
        }
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }
        guard let data = try handle.read(upToCount: maxBytes + 1), (1...maxBytes).contains(data.count) else {
            throw AttachmentError("Choose a nonempty file up to 10 MiB.")
        }
        return data
    }

    var photo: UIImage? {
        guard url.hasPrefix("data:image/"), let comma = url.firstIndex(of: ","),
              let bytes = Data(base64Encoded: String(url[url.index(after: comma)...])) else { return nil }
        return UIImage(data: bytes)
    }

    // Downsample before decoding camera originals and drop EXIF metadata.
    static func prepare(_ data: Data) async throws -> Self {
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: 2048
        ]
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let thumbnail = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else {
            throw AttachmentError("Couldn’t prepare that photo. Try another one.")
        }
        return try jpeg(UIImage(cgImage: thumbnail))
    }

    static func prepare(_ image: UIImage) async throws -> Self {
        let side = 2048 / image.scale
        if max(image.size.width, image.size.height) <= side { return try jpeg(image) }
        guard let thumbnail = await image.byPreparingThumbnail(ofSize: CGSize(width: side, height: side)) else {
            throw AttachmentError("Couldn’t prepare that photo. Try another one.")
        }
        return try jpeg(thumbnail)
    }

    private static func jpeg(_ image: UIImage) throws -> Self {
        guard let jpeg = image.jpegData(compressionQuality: 0.85), jpeg.count <= maxBytes else {
            throw AttachmentError("Couldn’t prepare that photo. Try another one.")
        }
        return Attachment(name: "Photo.jpg", mediaType: "image/jpeg", url: "data:image/jpeg;base64," + jpeg.base64EncodedString())
    }
}

struct AttachmentError: LocalizedError {
    let errorDescription: String?
    init(_ message: String) { errorDescription = message }
}

struct FileLabel: View {
    let name: String
    let size: Int

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "doc").font(.title3).foregroundStyle(.tint)
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(.callout.weight(.medium)).lineLimit(1).truncationMode(.middle)
                Text(ByteCountFormatter.string(fromByteCount: Int64(size), countStyle: .file))
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}

// Keep each download private to its share sheet, including duplicate filenames.
final class DownloadedFile: Identifiable {
    let url: URL

    private init(name: String) throws {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        url = directory.appendingPathComponent(name)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
    }

    convenience init(temp: URL, file: ChatFile) throws {
        guard Attachment.validName(file.name),
              try temp.resourceValues(forKeys: [.fileSizeKey]).fileSize == file.size else {
            throw AttachmentError("The downloaded file does not match the attachment.")
        }
        try self.init(name: file.name)
        try FileManager.default.moveItem(at: temp, to: url)
    }

    convenience init(chartPNG: Data) throws {
        try self.init(name: "visualization.png")
        try chartPNG.write(to: url)
    }

    deinit { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
}

struct FileShareSheet: UIViewControllerRepresentable {
    let file: DownloadedFile

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: [file.url], applicationActivities: nil)
    }

    func updateUIViewController(_ controller: UIActivityViewController, context: Context) {}
}

struct PhotoStrip: View {
    let images: [Attachment]
    var remove: ((Int) -> Void)?
    @State private var expanded: UIImage?

    var body: some View {
        HStack(spacing: 6) {
            ForEach(images.indices, id: \.self) { index in
                PhotoThumbnail(attachment: images[index]) { expanded = $0 }
                    .overlay(alignment: .topTrailing) {
                        if let remove {
                            Button { remove(index) } label: {
                                Image(systemName: "xmark.circle.fill")
                                    .symbolRenderingMode(.palette).foregroundStyle(.white, .black.opacity(0.65))
                                    .padding(4)
                            }.accessibilityLabel("Remove photo")
                        }
                    }
            }
        }
        .fullScreenCover(isPresented: Binding(get: { expanded != nil }, set: { if !$0 { expanded = nil } })) {
            ZStack(alignment: .topTrailing) {
                Color.black.ignoresSafeArea()
                if let expanded { Image(uiImage: expanded).resizable().scaledToFit().frame(maxHeight: .infinity) }
                Button("Done") { expanded = nil }.foregroundStyle(.white).padding()
            }
        }
    }
}

private struct PhotoThumbnail: View {
    let attachment: Attachment
    let show: (UIImage) -> Void
    @State private var preview: UIImage?

    var body: some View {
        Button { if let image = attachment.photo { show(image) } } label: {
            Group {
                if let preview { Image(uiImage: preview).resizable().scaledToFill() }
                else { Color.gray.opacity(0.1) }
            }
            .frame(width: 62, height: 62)
            .clipShape(RoundedRectangle(cornerRadius: 10))
        }
        .accessibilityLabel("View photo")
        .task(id: attachment.url) { preview = await attachment.photo?.byPreparingThumbnail(ofSize: CGSize(width: 160, height: 160)) }
    }
}

#if !JAGENT_SHARE
struct Camera: UIViewControllerRepresentable {
    let onCapture: (Data) -> Void

    func makeCoordinator() -> Coordinator { Coordinator(onCapture) }

    func makeUIViewController(context: Context) -> UIImagePickerController {
        let picker = UIImagePickerController()
        picker.sourceType = .camera
        picker.delegate = context.coordinator
        return picker
    }

    func updateUIViewController(_ controller: UIImagePickerController, context: Context) {}

    final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        let onCapture: (Data) -> Void
        init(_ capture: @escaping (Data) -> Void) { onCapture = capture }

        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) { picker.dismiss(animated: true) }
        func imagePickerController(_ picker: UIImagePickerController,
                                   didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
            if let image = info[.originalImage] as? UIImage, let data = image.jpegData(compressionQuality: 0.95) {
                onCapture(data)
            }
            picker.dismiss(animated: true)
        }
    }
}
#endif
