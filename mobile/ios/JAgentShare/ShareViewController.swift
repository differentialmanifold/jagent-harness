import SwiftUI

final class ShareViewController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        guard let context = extensionContext else { return }
        let host = UIHostingController(rootView: ShareView(context: context))
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
    }
}

private struct ShareView: View {
    let context: NSExtensionContext
    @State private var session: (api: Harness, name: String)?
    @State private var chats: [Chat] = []
    @State private var selected: String?
    @State private var draft = Draft()
    @State private var sharedText = ""
    @State private var prompt = ""
    @State private var sending = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                if let session {
                    Section {
                        Picker("Chat", selection: $selected) {
                            Text("New chat").tag(String?.none)
                            ForEach(chats) { chat in
                                Text(verbatim: chat.title).tag(Optional(chat.id))
                            }
                        }
                        TextField("Ask JAgent…", text: $prompt, axis: .vertical)
                            .lineLimit(2...6)
                    } footer: {
                        Text(verbatim: "\(session.name) · \(session.api.origin)")
                    }
                    Section("Sharing") {
                        if !sharedText.isEmpty {
                            Text(verbatim: sharedText).textSelection(.enabled)
                        }
                        if !draft.images.isEmpty { PhotoStrip(images: draft.images) }
                        ForEach(Array(draft.files.enumerated()), id: \.offset) { _, file in
                            FileLabel(name: file.name, size: file.size)
                        }
                    }
                } else if error == nil {
                    ProgressView("Preparing…")
                }
                if let error { Text(error).foregroundStyle(.red) }
            }
            .disabled(sending)
            .navigationTitle("JAgent")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { context.cancelRequest(withError: CancellationError()) }
                        .disabled(sending)
                }
                ToolbarItem(placement: .confirmationAction) {
                    if sending { ProgressView() }
                    else { Button("Send") { Task { await send() } }.disabled(session == nil) }
                }
            }
            .task { await load() }
        }
    }

    private func load() async {
        do {
            let login = try Harness.sharedSession()
            draft = try await SharedInput.draft(from: context.inputItems.compactMap { $0 as? NSExtensionItem })
            sharedText = draft.text
            chats = try await Chat.list(login.api)
            session = login
        } catch { show(error) }
    }

    private func send() async {
        guard let session, !sending else { return }
        sending = true
        error = nil
        defer { sending = false }
        do {
            draft.text = [prompt.trimmingCharacters(in: .whitespacesAndNewlines), sharedText]
                .filter { !$0.isEmpty }.joined(separator: "\n\n")
            if selected == nil {
                let chat = try await draft.createChat(using: session.api)
                chats.insert(chat, at: 0)
                selected = chat.id
            }
            guard let chat = chats.first(where: { $0.id == selected }) else { return }
            _ = try await draft.send(to: chat, using: session.api)
            context.completeRequest(returningItems: nil)
        } catch { show(error) }
    }

    private func show(_ failure: Error) {
        if (failure as? HarnessError)?.status == 401 {
            session = nil
            error = "Open JAgent and sign in, then share again."
        } else {
            error = failure.localizedDescription
        }
    }
}
