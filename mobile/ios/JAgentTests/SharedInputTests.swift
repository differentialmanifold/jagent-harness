import XCTest
import UniformTypeIdentifiers
import UIKit
@testable import JAgent

@MainActor
final class SharedInputTests: XCTestCase {
    private func item(_ providers: NSItemProvider...) -> NSExtensionItem {
        let item = NSExtensionItem()
        item.attachments = providers
        return item
    }

    private func provider(_ data: Data, _ type: UTType, name: String) -> NSItemProvider {
        let provider = NSItemProvider()
        provider.suggestedName = name
        provider.registerDataRepresentation(forTypeIdentifier: type.identifier, visibility: .all) { complete in
            complete(data, nil)
            return nil
        }
        return provider
    }

    func testTextAndURLFromMultipleItems() async throws {
        let text = NSItemProvider(object: "Read this 📄" as NSString)
        let url = try XCTUnwrap(URL(string: "https://example.com/guide?a=b#start"))
        let draft = try await SharedInput.draft(from: [item(text), item(NSItemProvider(object: url as NSURL))])
        XCTAssertEqual(draft.text, "Read this 📄\n\n" + url.absoluteString)
        XCTAssertEqual(draft.remaining, 4)
    }

    func testInMemoryTextAndPhotoFromShareSheet() async throws {
        let text = NSItemProvider(item: "Look at this" as NSString, typeIdentifier: UTType.text.identifier)
        let image = UIGraphicsImageRenderer(size: CGSize(width: 32, height: 20)).image { context in
            context.fill(CGRect(x: 0, y: 0, width: 32, height: 20))
        }
        let photo = NSItemProvider(item: image, typeIdentifier: UTType.image.identifier)
        let draft = try await SharedInput.draft(from: [item(text, photo)])
        XCTAssertEqual(draft.text, "Look at this")
        XCTAssertEqual(draft.images.first?.photo?.cgImage?.width, image.cgImage?.width)
    }

    func testFileURLIsAnAttachmentEvenForText() async throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".txt")
        try Data("content".utf8).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        let draft = try await SharedInput.draft(from: [item(NSItemProvider(object: file as NSURL))])
        XCTAssertEqual(draft.text, "")
        XCTAssertEqual(draft.files.first?.name, file.lastPathComponent)
        XCTAssertEqual(draft.files.first?.size, 7)
    }

    func testSelectionUsesOneTextRepresentation() async throws {
        let selection = provider(Data("<b>Hi</b>".utf8), .html, name: "")
        selection.registerObject("Hi" as NSString, visibility: .all)
        let caption = item()
        caption.attributedContentText = NSAttributedString(string: "Caption")
        let draft = try await SharedInput.draft(from: [item(selection), caption])
        XCTAssertEqual(draft.text, "Hi\n\nCaption")
        XCTAssertTrue(draft.files.isEmpty)
    }

    func testMixedShareKeepsNamedFilesAndPreparesPhotos() async throws {
        let gif = try XCTUnwrap(Data(base64Encoded: "R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="))
        let input = item(provider(gif, .gif, name: "Pixel.gif"),
                         provider(Data("Hello".utf8), .plainText, name: "Notes.txt"),
                         provider(Data([0, 255]), .pdf, name: "Report.pdf"))
        let draft = try await SharedInput.draft(from: [input])
        XCTAssertEqual(draft.text, "")
        XCTAssertEqual(draft.images.first?.mediaType, "image/jpeg")
        XCTAssertNotNil(draft.images.first?.photo)
        XCTAssertEqual(draft.files.map(\.name), ["Notes.txt", "Report.pdf"])
        XCTAssertEqual(draft.files.last?.url, "data:application/pdf;base64,AP8=")
    }

    func testOverLimitShareDoesNotSilentlyDropFiles() async throws {
        let items = (1...5).map { item(provider(Data([0]), .data, name: "\($0).bin")) }
        do {
            _ = try await SharedInput.draft(from: items)
            XCTFail("Expected a shared count limit")
        } catch is AttachmentError {}
    }
}
