import Foundation

struct Chat: Decodable, Identifiable {
    static let path = "personal/agents/agent_primary/conversations"
    let sessionId: String
    let title: String
    let internalKind: String?
    let running: Bool
    var id: String { sessionId }

    static func list(_ api: Harness) async throws -> [Chat] {
        let chats: [Chat] = try await api.get(path)
        return chats.reversed().filter { $0.internalKind?.isEmpty ?? true }
    }
}

struct Draft: Encodable {
    // Keep the same id when retrying a send whose receipt may have been lost.
    private(set) var messageId = UUID().uuidString
    var text = "" { didSet { if text != oldValue { messageId = UUID().uuidString } } }
    var images: [Attachment] = [] { didSet { if images != oldValue { messageId = UUID().uuidString } } }
    var files: [Attachment] = [] { didSet { if files != oldValue { messageId = UUID().uuidString } } }
    var remaining: Int { 4 - images.count - files.count }
    var empty: Bool { images.isEmpty && files.isEmpty && text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    var title: String {
        let line = text.trimmingCharacters(in: .whitespacesAndNewlines).split(whereSeparator: \.isNewline).first
        return String((line.map(String.init) ?? files.first?.name ?? "Photos").prefix(48))
    }

    func createChat(using api: Harness) async throws -> Chat {
        try await api.post(Chat.path, ["title": title])
    }

    func send(to chat: Chat, using api: Harness) async throws -> Exchange {
        try await api.post("\(Chat.path)/\(chat.id)", self)
    }

    mutating func attach(_ item: Attachment) throws {
        guard remaining > 0 else { throw AttachmentError("Attach up to four photos or files per message.") }
        guard (images + files).reduce(item.size, { $0 + $1.size }) <= 20 * 1024 * 1024 else {
            throw AttachmentError("Attachments can total up to 20 MiB per message.")
        }
        if item.isImage { images.append(item) }
        else { files.append(item) }
    }
}

struct Exchange: Decodable, Identifiable {
    let id, runId, source, status, text, answer, error: String
    let images, answerImages: [Attachment]?
    let files: [ChatFile]?
    var pending: Bool { ["PENDING", "RUNNING", "WAITING_REPAIR"].contains(status) }
    var userInput: Bool { source == "USER" || source == "FEISHU" }
}

struct ChatPage: Decodable {
    let messages: [Exchange]
    let nextBefore: String?
}
