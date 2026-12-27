import Foundation
import Observation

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

struct Timeline {
    private(set) var messages: [Exchange] = []
    private(set) var before: String?

    // The newest page can overlap an older window. A disjoint page after
    // reconnection starts a new cursor chain so the gap is still reachable.
    mutating func update(_ page: ChatPage) {
        if let first = page.messages.first, let index = messages.firstIndex(where: { $0.id == first.id }) {
            messages.replaceSubrange(index..., with: page.messages)
        } else {
            messages = page.messages
            before = page.nextBefore
        }
    }

    mutating func append(_ receipt: Exchange) {
        if !messages.contains(where: { $0.id == receipt.id }) { messages.append(receipt) }
    }

    mutating func prepend(_ page: ChatPage) {
        messages.insert(contentsOf: page.messages, at: 0)
        before = page.nextBefore
    }
}

@MainActor @Observable
final class Conversation {
    let api: Harness
    var chat: Chat?
    var draft = Draft()
    var dictation: Dictation?
    var timeline = Timeline()
    var partial = ""
    private(set) var activeRun: String?
    var sending = false
    var importing = false
    var loadingEarlier = false
    var loaded: Bool
    var waitingForProject = false
    var reconnecting = false
    var error: String?

    private struct Activity: Decodable { let pendingProjectRuns: Int }
    private struct Event: Decodable {
        struct Payload: Decodable { let delta: String? }
        let type, runId: String
        let payload: Payload?
    }

    init(api: Harness, chat: Chat? = nil) {
        self.api = api
        self.chat = chat
        loaded = chat == nil
    }

    var working: Bool {
        waitingForProject || timeline.messages.contains(where: \.pending)
    }

    func stop(_ run: String) async {
        do {
            let _: Acknowledgement = try await api.post("runs/\(run)/stop", [String: String]())
        } catch { self.error = error.localizedDescription }
    }

    func send() async {
        guard !draft.empty, !sending, !importing else { return }
        sending = true
        error = nil
        defer { sending = false }
        do {
            if chat == nil {
                chat = try await api.post(Chat.path, ["title": draft.title])
            }
            guard let chat else { return }
            let receipt: Exchange = try await api.post("\(Chat.path)/\(chat.id)", draft)
            timeline.append(receipt)
            draft = Draft()
        } catch { self.error = error.localizedDescription }
    }

    func earlier() async {
        guard let chat, let cursor = timeline.before, !loadingEarlier else { return }
        loadingEarlier = true
        defer { loadingEarlier = false }
        do {
            let page: ChatPage = try await api.get("\(Chat.path)/\(chat.id)?view=chat&before=\(cursor)")
            if timeline.before == cursor { timeline.prepend(page) }
        } catch { self.error = error.localizedDescription }
    }

    private func refresh(_ path: String) async throws {
        let latest: ChatPage = try await api.get(path + "?view=chat")
        timeline.update(latest)
        activeRun = latest.messages.last { $0.status == "RUNNING" }?.runId
        loaded = true
        reconnecting = false
        let status: Activity = try await api.get(path + "/status")
        waitingForProject = status.pendingProjectRuns > 0
    }

    // The stream supplies transient text. Persisted replies are authoritative,
    // including follow-ups from delegated work that finish after the app closes.
    func observe(_ chat: Chat) async {
        let path = "\(Chat.path)/\(chat.id)"
        while !Task.isCancelled {
            do {
                try await api.stream("sessions/\(chat.id)/events?view=chat") { kind, data in
                    switch kind {
                    case "snapshot":
                        self.partial = ""
                        try await self.refresh(path)
                    case "event":
                        let event = try JSONDecoder().decode(Event.self, from: data)
                        switch event.type {
                        case "agent_start":
                            if let item = self.timeline.messages.last(where: { $0.runId == event.runId }) {
                                if item.pending { self.activeRun = event.runId }
                            } else {
                                try await self.refresh(path)
                            }
                        case "message_update":
                            if self.timeline.messages.contains(where: {
                                $0.runId == event.runId && $0.pending && $0.userInput
                            }) {
                                self.partial += event.payload?.delta ?? ""
                            }
                        case "model_retry", "message_start", "message_end":
                            self.partial = ""
                        case "agent_end", "agent_error", "agent_stopped":
                            self.activeRun = nil
                            self.partial = ""
                            try await self.refresh(path)
                        default: break
                        }
                    case "session_missing":
                        throw HarnessError(status: 404, code: "MISSING", message: "This chat no longer exists.")
                    default: break
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                if let issue = error as? HarnessError, [401, 403, 404].contains(issue.status) {
                    self.error = issue.message
                    return
                }
                reconnecting = true
            }
            try? await Task.sleep(for: .seconds(3))
        }
    }
}
