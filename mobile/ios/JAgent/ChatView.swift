import AVFoundation
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

struct ChatHome: View {
    let api: Harness
    let account: Account
    @State private var thread: Conversation?
    @State private var drafts: [String: Draft] = [:]
    @State private var showHistory = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Group {
                if let thread {
                    ChatView(thread: thread).id(ObjectIdentifier(thread))
                } else if let error {
                    ContentUnavailableView {
                        Label("Can’t load chats", systemImage: "wifi.exclamationmark")
                    } description: { Text(error) } actions: {
                        Button("Try again") { Task { await openLastChat() } }
                    }
                } else { ProgressView() }
            }
            .navigationTitle("JAgent").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("Chats", systemImage: "line.3.horizontal") {
                        thread?.dictation?.end()
                        showHistory = true
                    }
                    .disabled(thread?.sending == true || thread?.importing == true)
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button("New chat", systemImage: "square.and.pencil") { open(nil) }
                        .disabled(thread?.sending == true || thread?.importing == true)
                }
            }
            .sheet(isPresented: $showHistory) {
                ChatHistory(api: api, account: account, selected: thread?.chat?.id, select: open)
            }
            .task { await openLastChat() }
            .onChange(of: thread?.chat?.id) { _, id in UserDefaults.standard.set(id, forKey: "lastChat") }
        }
    }

    private func openLastChat() async {
        error = nil
        do {
            let chats = try await Chat.list(api)
            guard thread == nil else { return }
            let last = UserDefaults.standard.string(forKey: "lastChat")
            open(chats.first { $0.id == last } ?? chats.first)
        } catch { self.error = error.localizedDescription }
    }

    private func open(_ chat: Chat?) {
        showHistory = false
        if let thread {
            thread.dictation?.end()
            if thread.chat?.id == chat?.id { return }
            drafts[thread.chat?.id ?? ""] = thread.draft
        }
        let next = Conversation(api: api, chat: chat)
        next.draft = drafts.removeValue(forKey: chat?.id ?? "") ?? Draft()
        thread = next
    }
}

private struct ChatHistory: View {
    let api: Harness
    let account: Account
    let selected: String?
    let select: (Chat?) -> Void
    @Environment(AccountSession.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var chats: [Chat] = []
    @State private var search = ""
    @State private var error: String?
    @State private var signingOut = false
    @AppStorage("appearance") private var appearance = Appearance.system

    var body: some View {
        NavigationStack {
            List {
                Button("New chat", systemImage: "square.and.pencil") { select(nil) }
                Section {
                    ForEach(chats.filter { search.isEmpty || $0.title.localizedCaseInsensitiveContains(search) }) { chat in
                        Button { select(chat) } label: {
                            HStack {
                                Text(chat.title).lineLimit(2).foregroundStyle(.primary)
                                Spacer()
                                if chat.running { ProgressView() }
                                if chat.id == selected { Image(systemName: "checkmark").foregroundStyle(.blue) }
                            }.contentShape(Rectangle())
                        }.buttonStyle(.plain)
                    }
                }
                if let error { Text(error).foregroundStyle(.red) }
                Section {
                    Picker("Appearance", selection: $appearance) {
                        ForEach(Appearance.allCases, id: \.self) { Text($0.rawValue) }
                    }
                    Label(account.label, systemImage: "person.crop.circle")
                    Button("Sign out", role: .destructive) { signingOut = true }
                }
            }
            .searchable(text: $search, prompt: "Search chats")
            .navigationTitle("Chats")
            .preferredColorScheme(appearance.scheme)
            .toolbar { Button("Done") { dismiss() } }
            .task { await refresh() }
            .refreshable { await refresh() }
            .confirmationDialog("Sign out of JAgent?", isPresented: $signingOut) {
                Button("Sign out", role: .destructive) {
                    Task {
                        do { try await session.signOut() }
                        catch { self.error = error.localizedDescription }
                    }
                }
            }
        }
    }

    private func refresh() async {
        do { chats = try await Chat.list(api); error = nil }
        catch { self.error = error.localizedDescription }
    }
}

private struct ChatView: View {
    @Bindable var thread: Conversation
    @Environment(\.scenePhase) private var phase
    @State private var following = true
    @State private var showPhotos = false
    @State private var showCamera = false
    @State private var showFiles = false
    @State private var photos: [PhotosPickerItem] = []

    var body: some View {
        VStack(spacing: 0) {
            if thread.reconnecting {
                Label("Reconnecting…", systemImage: "wifi.exclamationmark")
                    .font(.footnote).foregroundStyle(.secondary).padding(.top, 6)
            }
            if thread.timeline.messages.isEmpty && thread.loaded {
                VStack(spacing: 14) {
                    Image("Mark").resizable().frame(width: 82, height: 82).accessibilityHidden(true)
                    Text("How can I help?").font(.title.bold())
                }.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if !thread.loaded {
                ProgressView().frame(maxHeight: .infinity)
            } else {
                messages
            }
            if let error = thread.error {
                HStack {
                    Text(error).font(.callout)
                    Spacer()
                    Button("Dismiss", systemImage: "xmark") { thread.error = nil }.labelStyle(.iconOnly)
                }.foregroundStyle(.red).padding(.horizontal).padding(.bottom, 8)
            }
            composer
        }
        .frame(maxWidth: 740)
        .onDisappear { thread.dictation?.end() }
        .onChange(of: phase) { _, phase in
            if phase == .background { thread.dictation?.end() }
        }
        .task(id: phase == .active ? thread.chat?.id : nil) {
            if phase == .active, let chat = thread.chat { await thread.observe(chat) }
        }
    }

    private var messages: some View {
        ScrollViewReader { reader in
            ScrollView {
                LazyVStack(spacing: 20) {
                    if thread.timeline.before != nil {
                        Button("Earlier messages") {
                            following = false
                            Task { await thread.earlier() }
                        }
                        .disabled(thread.loadingEarlier).font(.footnote)
                    }
                    ForEach(thread.timeline.messages) { item in
                        ExchangeView(item: item, thread: thread)
                    }
                    if !thread.partial.isEmpty, !thread.partial.trimmingCharacters(in: .whitespaces).hasPrefix("{") {
                        Text(thread.partial).frame(maxWidth: .infinity, alignment: .leading)
                    } else if thread.working {
                        HStack {
                            ProgressView().controlSize(.small)
                            Text("Working…").foregroundStyle(.secondary)
                        }.font(.callout).frame(maxWidth: .infinity, alignment: .leading)
                    }
                    Color.clear.frame(height: 1).id("end")
                        .onAppear { following = true }.onDisappear { following = false }
                }.padding(.horizontal, 18).padding(.top, 12)
            }
            .scrollDismissesKeyboard(.interactively)
            .onAppear { reader.scrollTo("end", anchor: .bottom) }
            .onChange(of: thread.timeline.messages.last?.id) { _, _ in
                if following { reader.scrollTo("end", anchor: .bottom) }
            }
            .onChange(of: thread.partial) { _, _ in
                if following { reader.scrollTo("end", anchor: .bottom) }
            }
            .onChange(of: thread.working) { _, _ in
                if following { reader.scrollTo("end", anchor: .bottom) }
            }
            .overlay(alignment: .bottom) {
                if !following {
                    Button("Latest message", systemImage: "arrow.down") {
                        withAnimation { reader.scrollTo("end", anchor: .bottom) }
                    }.labelStyle(.iconOnly).buttonStyle(.bordered).buttonBorderShape(.circle).padding(.bottom, 6)
                }
            }
        }
    }

    private func dictationBar(_ dictation: Dictation) -> some View {
        VStack(spacing: 8) {
            if !dictation.preview.isEmpty {
                Text(dictation.preview)
                    .lineLimit(6).truncationMode(.head)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10).padding(.top, 6)
            }
            HStack {
                Button("Cancel") { dictation.end(discard: true) }
                Spacer()
                if dictation.phase == .listening {
                    Label("Listening…", systemImage: "waveform")
                        .foregroundStyle(.blue)
                } else {
                    ProgressView().controlSize(.small)
                    Text(dictation.phase == .starting ? "Starting…" : "Transcribing…")
                }
                Spacer()
                Button("Done") { dictation.finish() }
                    .buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
                    .disabled(dictation.phase != .listening)
            }
            .font(.callout).padding(.leading, 10).frame(minHeight: 38)
        }
        .task { await dictation.start() }
        .onReceive(NotificationCenter.default.publisher(for: AVAudioSession.interruptionNotification)) { _ in
            dictation.end()
        }
        .onReceive(NotificationCenter.default.publisher(for: AVAudioSession.routeChangeNotification)) { notification in
            let reason = notification.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt
            if reason == AVAudioSession.RouteChangeReason.oldDeviceUnavailable.rawValue { dictation.end() }
        }
    }

    private var messageInput: some View {
        HStack(alignment: .bottom, spacing: 8) {
            Menu {
                Button("Choose Files", systemImage: "folder") { showFiles = true }
                Button("Photo Library", systemImage: "photo.on.rectangle") { showPhotos = true }
                if UIImagePickerController.isSourceTypeAvailable(.camera) {
                    Button("Take Photo", systemImage: "camera") { showCamera = true }
                }
            } label: {
                if thread.importing { ProgressView().frame(width: 38, height: 38) }
                else { Image(systemName: "plus").font(.title3).frame(width: 38, height: 38) }
            }
            .foregroundStyle(.primary).accessibilityLabel("Attach photos or files")
            .disabled(thread.importing || thread.draft.remaining == 0)
            TextField("Ask JAgent", text: $thread.draft.text, axis: .vertical)
                .accessibilityIdentifier("composer")
                .lineLimit(1...6).padding(.vertical, 9)
            Button {
                thread.error = nil
                thread.dictation = Dictation(thread, input: SpeechInput())
            } label: {
                Image(systemName: "mic.fill").font(.title3)
                    .frame(width: 40, height: 40).contentShape(Circle())
            }
            .accessibilityLabel("Dictate message").accessibilityIdentifier("dictateMessage")
            .disabled(thread.importing || !thread.loaded)
            if let run = thread.activeRun, thread.draft.empty {
                Button {
                    Task { await thread.stop(run) }
                } label: {
                    Image(systemName: "stop.fill").foregroundStyle(.white)
                        .frame(width: 38, height: 38).background(.blue, in: Circle())
                }.accessibilityLabel("Stop reply")
            } else if !thread.draft.empty {
                Button {
                    following = true
                    Task { await thread.send() }
                } label: {
                    Image(systemName: "arrow.up").font(.body.bold()).foregroundStyle(.white)
                        .frame(width: 38, height: 38)
                        .background(.blue, in: Circle())
                }
                .accessibilityLabel("Send message").disabled(thread.importing || !thread.loaded)
            }
        }
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !thread.draft.images.isEmpty {
                PhotoStrip(images: thread.draft.images) { thread.draft.images.remove(at: $0) }.padding(.horizontal, 8)
            }
            if !thread.draft.files.isEmpty {
                ScrollView(.horizontal) {
                    HStack {
                        ForEach(Array(thread.draft.files.enumerated()), id: \.offset) { index, file in
                            HStack {
                                FileLabel(name: file.name, size: file.size).frame(maxWidth: 170)
                                Button { thread.draft.files.remove(at: index) } label: {
                                    Image(systemName: "xmark.circle.fill").padding(6)
                                }.accessibilityLabel("Remove \(file.name)")
                            }
                            .padding(8).background(.background, in: RoundedRectangle(cornerRadius: 14))
                        }
                    }
                }.scrollIndicators(.hidden)
            }
            if let dictation = thread.dictation {
                dictationBar(dictation)
            } else {
                messageInput
            }
        }
        .disabled(thread.sending)
        .padding(9)
        .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 28))
        .padding(.horizontal, 14).padding(.vertical, 8)
        .fileImporter(isPresented: $showFiles, allowedContentTypes: [.data], allowsMultipleSelection: true) { result in
            importAttachments {
                let files = try result.get()
                guard files.count <= thread.draft.remaining else {
                    throw AttachmentError("Attach up to four photos or files per message.")
                }
                for file in files { try thread.draft.attach(await Attachment.read(file)) }
            }
        }
        .photosPicker(isPresented: $showPhotos, selection: $photos, maxSelectionCount: max(1, thread.draft.remaining), matching: .images)
        .onChange(of: photos) { _, selection in
            guard !selection.isEmpty else { return }
            importAttachments {
                defer { photos = [] }
                for photo in selection {
                    guard let data = try await photo.loadTransferable(type: Data.self) else { throw URLError(.cannotDecodeContentData) }
                    try thread.draft.attach(await Attachment.prepare(data))
                }
            }
        }
        .fullScreenCover(isPresented: $showCamera) {
            Camera { data in
                importAttachments { try thread.draft.attach(await Attachment.prepare(data)) }
            }.ignoresSafeArea()
        }
    }

    private func importAttachments(_ read: @escaping @MainActor () async throws -> Void) {
        thread.importing = true
        thread.error = nil
        Task {
            defer { thread.importing = false }
            do { try await read() }
            catch { thread.error = error.localizedDescription }
        }
    }
}

private struct ExchangeView: View {
    let item: Exchange
    let thread: Conversation
    @State private var downloading: Int?
    @State private var sharedFile: DownloadedFile?

    var body: some View {
        if item.userInput {
            VStack(alignment: .trailing, spacing: 8) {
                if let images = item.images, !images.isEmpty { PhotoStrip(images: images) }
                ForEach(Array((item.files ?? []).enumerated()), id: \.offset) { index, file in
                    Button {
                        guard let session = thread.chat?.id else { return }
                        downloading = index
                        Task {
                            defer { downloading = nil }
                            do { sharedFile = try await thread.api.download(file, session: session) }
                            catch { thread.error = error.localizedDescription }
                        }
                    } label: {
                        HStack {
                            FileLabel(name: file.name, size: file.size)
                            if downloading == index { ProgressView().controlSize(.small) }
                            else { Image(systemName: "square.and.arrow.up") }
                        }
                        .padding(12).background(Color.blue.opacity(0.1), in: RoundedRectangle(cornerRadius: 16))
                    }
                    .disabled(downloading != nil)
                    .accessibilityLabel("Save or share \(file.name)")
                }
                if !item.text.isEmpty {
                    Text(item.text).textSelection(.enabled)
                        .padding(.horizontal, 16).padding(.vertical, 11)
                        .background(Color.blue.opacity(0.12), in: RoundedRectangle(cornerRadius: 20))
                }
            }.padding(.leading, 36).frame(maxWidth: .infinity, alignment: .trailing)
                .sheet(item: $sharedFile) { FileShareSheet(file: $0) }
        }
        if !item.answer.isEmpty || item.answerImages?.isEmpty == false {
            VStack(alignment: .leading, spacing: 10) {
                if !item.answer.isEmpty {
                    ReplyText(source: item.answer)
                }
                if let images = item.answerImages, !images.isEmpty { PhotoStrip(images: images) }
            }.frame(maxWidth: .infinity, alignment: .leading)
        }
        if !item.error.isEmpty || item.status == "FAILED" {
            Text(item.error.isEmpty ? "Reply ended without an answer." : item.error).font(.callout).foregroundStyle(.red).textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}
