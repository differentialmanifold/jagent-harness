import XCTest
import UIKit
import SwiftUI
import WebKit
@testable import JAgent

final class ConversationTests: XCTestCase {
    @MainActor
    func testVisualizationFences() {
        let source = "<script>const text = '$x$'</script>"
        let chart = "```visualization\n\(source)\n```"
        let reply = "First\n\(chart)\nThen $$x^2$$."
        let blocks = ReplyText.blocks(reply, size: 17)
        XCTAssertEqual(blocks.compactMap(\.visualization), [source])
        XCTAssertEqual(blocks.map(\.display), [false, true, false, true, false])
        for example in ["```html\n\(source)\n```", "````markdown\n\(chart)\n````", "```visualization\n\(source)",
                        "```visualization\n\(String(repeating: "a", count: 131073))\n```"] {
            XCTAssertTrue(ReplyText.blocks(example, size: 17).compactMap(\.visualization).isEmpty)
        }
        let many = Array(repeating: chart, count: 5).joined(separator: "\n")
        XCTAssertEqual(ReplyText.blocks(many, size: 17).compactMap(\.visualization).count, 4)
    }

    @MainActor
    func testIsolatedVisualizationAndPNG() async throws {
        let session = VisualizationSession()
        let view = session.load("""
        <script>
          let isolated = false
          try { parent.document.body } catch { isolated = true }
          if (isolated && !window.webkit?.messageHandlers?.height) document.body.append(Plot.plot({
            width: 300, height: 180, marks: [Plot.lineY([3, 2, 6])]
          }))
        </script>
        """, dark: false)
        view.frame = CGRect(x: 0, y: 0, width: 340, height: 240)
        let window = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.keyWindow }.first)
        window.addSubview(view)
        defer { view.removeFromSuperview() }
        XCTAssertFalse(view.configuration.websiteDataStore.isPersistent)
        for _ in 0..<100 {
            if session.ready && session.height == 180 { break }
            try await Task.sleep(for: .milliseconds(50))
        }
        XCTAssertTrue(session.ready, session.error ?? "")
        XCTAssertEqual(session.height, 180)
        session.setDarkMode(true)
        let mode = try await view.evaluateJavaScript("document.documentElement.style.colorScheme")
        XCTAssertEqual(mode as? String, "dark")
        let file = try await session.export()
        let image = try XCTUnwrap(UIImage(contentsOfFile: file.url.path))
        XCTAssertEqual(file.url.pathExtension, "png")
        XCTAssertEqual(image.size, CGSize(width: 600, height: 360))
    }

    @MainActor
    func testReplyMath() {
        let reply = #"""
        The roots of $ax^2+bx+c=0$ are
        \[
        x=\frac{-b\pm\sqrt{b^2-4ac}}{2a}
        \]
        The reciprocal \(1/x\) is defined for $x\ne 0$.
        $$\sum_{k=0}^\infty \frac{x^k}{k!}=e^x$$
        """#
        XCTAssertEqual(ReplyText.blocks(reply, size: 17).map(\.display), [false, true, false, true])
        XCTAssertNotNil(ReplyText.formula(#"\frac{1}{2}"#, size: 17, display: false))
        XCTAssertNil(ReplyText.formula(#"\frac{"#, size: 17, display: true))
        XCTAssertNil(ReplyText.formula(#"\hspace{5000pt}x"#, size: 17, display: true))
        XCTAssertNotNil(ImageRenderer(content: ReplyText(source: reply).frame(width: 328)).uiImage)
    }

    @MainActor
    func testCodeAndPricesRemainLiteral() {
        let reply = #"""
        Costs $5 or $10. `$$x$$`
        ```swift
        \[x^2\]
        ```
        """#
        let blocks = ReplyText.blocks(reply, size: 17)
        XCTAssertEqual(blocks.map(\.display), [false])
        let original = try? AttributedString(markdown: reply, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))
        XCTAssertEqual(blocks.first?.text, Text(original ?? AttributedString(reply)))
    }

    private func message(_ id: String, answer: String = "") -> Exchange {
        Exchange(id: id, runId: "run-" + id, source: "USER", status: answer.isEmpty ? "RUNNING" : "DONE",
                 text: "Question", answer: answer, error: "", images: nil, answerImages: nil, files: nil)
    }

    func testRefreshPreservesEarlierPagesAndReplacesPendingReply() {
        var timeline = Timeline()
        timeline.update(ChatPage(messages: [message("b"), message("c")], nextBefore: "b"))
        timeline.prepend(ChatPage(messages: [message("a")], nextBefore: nil))
        timeline.update(ChatPage(messages: [message("c", answer: "Done"), message("d")], nextBefore: "c"))
        XCTAssertEqual(timeline.messages.map(\.id), ["a", "b", "c", "d"])
        XCTAssertNil(timeline.before)
        XCTAssertEqual(timeline.messages[2].answer, "Done")
        XCTAssertFalse(timeline.messages[2].pending)
    }

    func testReconnectingAfterManyMessagesKeepsGapReachable() {
        var timeline = Timeline()
        timeline.update(ChatPage(messages: [message("a")], nextBefore: nil))
        timeline.update(ChatPage(messages: [message("d")], nextBefore: "d"))
        XCTAssertEqual(timeline.messages.map(\.id), ["d"])
        XCTAssertEqual(timeline.before, "d")
    }

    func testRetryKeepsMessageIDUntilContentChanges() throws {
        var draft = Draft(text: "Check the logs")
        let retry = draft
        let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(retry)) as? [String: Any]
        XCTAssertEqual(payload?["messageId"] as? String, draft.messageId)
        draft.text += " again"
        XCTAssertNotEqual(draft.messageId, retry.messageId)
        let edited = draft.messageId
        draft.images.append(Attachment(name: "test.jpg", mediaType: "image/jpeg", url: "data:image/jpeg;base64,AA=="))
        XCTAssertNotEqual(draft.messageId, edited)
    }

    func testLateReceiptDoesNotOverwriteCompletedReply() {
        var timeline = Timeline()
        timeline.update(ChatPage(messages: [message("a", answer: "Done")], nextBefore: nil))
        timeline.append(message("a"))
        XCTAssertEqual(timeline.messages.map(\.answer), ["Done"])
    }

    func testPhotoOnlyMessage() async throws {
        let bytes = Data(base64Encoded: "R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==")!
        let image = try await Attachment.prepare(bytes)
        XCTAssertEqual(image.mediaType, "image/jpeg")
        XCTAssertNotNil(image.photo)
        let draft = Draft(images: [image])
        XCTAssertFalse(draft.empty)
        XCTAssertEqual(draft.title, "Photos")
        XCTAssertTrue(Draft(text: "  \n").empty)
    }

    func testFilesPickerKeepsBytesAndPreviewsSupportedImages() async throws {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let file = directory.appendingPathComponent("文件.customextension")
        let bytes = Data([0, 1, 255, 240])
        try bytes.write(to: file)
        var draft = Draft()
        let original = draft.messageId
        try draft.attach(await Attachment.read(file))
        XCTAssertNotEqual(draft.messageId, original)
        XCTAssertFalse(draft.empty)
        XCTAssertEqual(draft.title, file.lastPathComponent)
        XCTAssertEqual(draft.files.first?.size, bytes.count)
        XCTAssertEqual(draft.files.first?.url, "data:application/octet-stream;base64," + bytes.base64EncodedString())

        let gif = directory.appendingPathComponent("pixel.gif")
        let source = "R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="
        try Data(base64Encoded: source)!.write(to: gif)
        try draft.attach(await Attachment.read(gif))
        XCTAssertEqual(draft.remaining, 2)
        XCTAssertEqual(draft.images.first?.url, "data:image/gif;base64," + source)
        XCTAssertNotNil(draft.images.first?.photo)
        let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(draft)) as? [String: Any]
        let files = try XCTUnwrap(payload?["files"] as? [[String: String]])
        XCTAssertEqual(files.first?["name"], file.lastPathComponent)
        XCTAssertEqual(files.first?["url"], draft.files.first?.url)
        XCTAssertEqual((payload?["images"] as? [[String: String]])?.count, 1)
        let sent = draft.messageId
        draft.files.removeAll()
        XCTAssertNotEqual(draft.messageId, sent)
    }

    func testCombinedAttachmentLimits() async throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try Data().write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        let handle = try FileHandle(forWritingTo: file)
        defer { try? handle.close() }
        for size in [0, Attachment.maxBytes + 1] {
            try handle.truncate(atOffset: UInt64(size))
            do {
                _ = try await Attachment.read(file)
                XCTFail("Unexpected success for \(size) bytes")
            } catch is AttachmentError {}
        }
        try handle.truncate(atOffset: UInt64(Attachment.maxBytes))
        let full = try await Attachment.read(file)
        var draft = Draft()
        try draft.attach(full)
        try draft.attach(full)
        let image = Attachment(name: "a.jpg", mediaType: "image/jpeg", url: "data:image/jpeg;base64,AQ==")
        XCTAssertThrowsError(try draft.attach(image))
        draft.files.removeLast()
        for _ in 0..<3 { try draft.attach(image) }
        XCTAssertEqual(draft.remaining, 0)
        XCTAssertThrowsError(try draft.attach(image))
    }
}

@MainActor
final class DictationTests: XCTestCase {
    private let input = TestSpeechInput()

    private func start(text: String = "") async throws -> Conversation {
        let thread = Conversation(api: try Harness(origin: "https://dictation.example"))
        thread.draft.text = text
        thread.dictation = Dictation(thread, input: input)
        await thread.dictation?.start()
        return thread
    }

    func testDoneAppendsFinalWordsOnceAndKeepsPhotos() async throws {
        let thread = try await start(text: "Please")
        let photo = Attachment(name: "photo.jpg", mediaType: "image/jpeg", url: "data:image/jpeg;base64,AA==")
        thread.draft.images = [photo]
        let dictation = try XCTUnwrap(thread.dictation)
        let receive = try XCTUnwrap(input.receive)
        receive("check", false, nil)
        receive("check this", false, nil)
        XCTAssertEqual(dictation.preview, "Please check this")
        XCTAssertEqual(thread.draft.text, "Please")
        dictation.finish()
        XCTAssertTrue(input.finished)
        XCTAssertEqual(dictation.phase, .finishing)
        receive("check this photo.", true, nil)
        receive("late correction", true, nil)
        XCTAssertNil(thread.dictation)
        XCTAssertEqual(thread.draft.text, "Please check this photo.")
        XCTAssertEqual(thread.draft.images, [photo])
        XCTAssertNil(thread.chat)
        XCTAssertTrue(thread.timeline.messages.isEmpty)
    }

    func testCancelPreservesDraftAndIgnoresLateResults() async throws {
        let thread = try await start(text: "Existing text")
        let id = thread.draft.messageId
        let receive = try XCTUnwrap(input.receive)
        receive("not finished", false, nil)
        thread.dictation?.end(discard: true)
        receive("late result", true, nil)
        XCTAssertEqual(thread.draft.text, "Existing text")
        XCTAssertEqual(thread.draft.messageId, id)
        XCTAssertNil(input.receive)
        XCTAssertNil(thread.dictation)
    }

    func testAutomaticFinalOnlyFillsDraft() async throws {
        let thread = try await start()
        input.receive?("你好", true, nil)
        XCTAssertEqual(thread.draft.text, "你好")
        XCTAssertNil(input.receive)
        XCTAssertNil(thread.dictation)
        XCTAssertNil(thread.chat)
    }

    func testRecognitionErrorKeepsPartialWords() async throws {
        let thread = try await start(text: "First line\n")
        input.receive?("Second line", false, nil)
        input.receive?("", false, URLError(.notConnectedToInternet))
        XCTAssertEqual(thread.draft.text, "First line\nSecond line")
        XCTAssertNotNil(thread.error)
        XCTAssertNil(thread.dictation)
    }

    func testDeniedAccessLeavesTypingAvailable() async throws {
        input.allowed = false
        let thread = try await start(text: "Untouched")
        XCTAssertEqual(thread.draft.text, "Untouched")
        XCTAssertNil(thread.dictation)
        XCTAssertNotNil(thread.error)
        XCTAssertNil(input.receive)
    }
}

@MainActor
private final class TestSpeechInput: SpeechInput {
    var allowed = true
    var finished = false
    var receive: ((String, Bool, Error?) -> Void)?

    override func requestAccess() async -> Bool { allowed }
    override func listen(_ receive: @escaping (String, Bool, Error?) -> Void) { self.receive = receive }
    override func finishInput() { finished = true }
    override func stop() { receive = nil }
}
