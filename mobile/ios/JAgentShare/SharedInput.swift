import UIKit
import UniformTypeIdentifiers
#if !JAGENT_SHARE
@testable import JAgent
#endif

enum SharedInput {
    @MainActor
    static func draft(from items: [NSExtensionItem]) async throws -> Draft {
        var draft = Draft()
        var text: [String] = []
        for item in items {
            let providers = item.attachments ?? []
            if providers.isEmpty, let content = item.attributedContentText?.string { text.append(content) }
            for provider in providers {
                try Task.checkCancellation()
                let types = provider.registeredContentTypes
                if let type = types.first(where: { $0.conforms(to: .url) }) {
                    let url = try await object(NSURL.self, from: provider, type: type) as URL
                    guard url.scheme != nil else { throw AttachmentError("Couldn’t read the shared link.") }
                    if url.isFileURL { try draft.attach(await file(url)) }
                    else { text.append(url.absoluteString) }
                } else if (provider.suggestedName ?? "").isEmpty,
                          let type = types.first(where: { $0.conforms(to: .plainText) || $0 == .text }) {
                    text.append(try await object(NSString.self, from: provider, type: type) as String)
                } else if types.first == .image {
                    let image = try await object(UIImage.self, from: provider, type: .image)
                    try draft.attach(await Attachment.prepare(image))
                } else if let type = types.first(where: { $0.conforms(to: .data) }) {
                    let (bytes, name) = try await read(provider, type)
                    try draft.attach(await attachment(bytes, name, type))
                } else {
                    throw AttachmentError("This item can’t be shared with JAgent.")
                }
            }
        }
        draft.text = text.joined(separator: "\n\n")
        guard !draft.empty else { throw AttachmentError("There’s nothing to share.") }
        return draft
    }

    // Share sheets can vend an object directly or a typed data representation.
    private static func object<T: NSItemProviderReading>(_ target: T.Type, from provider: NSItemProvider,
                                                          type: UTType) async throws -> T {
        if let value = try? await provider.loadItem(forTypeIdentifier: type.identifier, options: nil) as? T {
            return value
        }
        return try await withCheckedThrowingContinuation { continuation in
            provider.loadObject(ofClass: target) { object, error in
                if let value = object as? T { continuation.resume(returning: value) }
                else { continuation.resume(throwing: error ?? AttachmentError("Couldn’t read the shared item.")) }
            }
        }
    }

    private static func file(_ url: URL) async throws -> Attachment {
        let type = UTType(filenameExtension: url.pathExtension) ?? .data
        guard type == .heic || type == .heif else { return try await Attachment.read(url) }
        let access = url.startAccessingSecurityScopedResource()
        defer { if access { url.stopAccessingSecurityScopedResource() } }
        return try await attachment(Attachment.readData(url), url.lastPathComponent, type)
    }

    // iOS removes the temporary representation as soon as the callback returns.
    private static func read(_ provider: NSItemProvider, _ type: UTType) async throws -> (Data, String) {
        let name = provider.suggestedName ?? ""
        return try await withCheckedThrowingContinuation { continuation in
            provider.loadFileRepresentation(forTypeIdentifier: type.identifier) { url, error in
                continuation.resume(with: Result {
                    guard let url else { throw error ?? AttachmentError("Couldn’t open the shared item.") }
                    return (try Attachment.readData(url), name.isEmpty ? url.lastPathComponent : name)
                })
            }
        }
    }

    private static func attachment(_ data: Data, _ name: String, _ type: UTType) async throws -> Attachment {
        guard Attachment.validName(name) else { throw AttachmentError("Invalid shared filename.") }
        if type.conforms(to: .image) {
            let photo = try await Attachment.prepare(data)
            let filename = (name as NSString).deletingPathExtension + ".jpg"
            return Attachment(name: Attachment.validName(filename) ? filename : photo.name,
                              mediaType: photo.mediaType, url: photo.url)
        }
        let media = type.preferredMIMEType ?? "application/octet-stream"
        return Attachment(name: name, mediaType: media, url: "data:\(media);base64," + data.base64EncodedString())
    }
}
