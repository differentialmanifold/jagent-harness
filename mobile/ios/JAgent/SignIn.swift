import SwiftUI

struct SignIn: View {
    @Environment(AccountSession.self) private var session
    @State private var server = UserDefaults.standard.string(forKey: "origin") ?? ""
    @State private var username = ""
    @State private var password = ""
    @State private var registering = false
    @State private var manual = false
    @State private var scanning = false
    @State private var pairing = false
    @State private var busy = false
    @FocusState private var editing: Bool

    private var welcome: Bool {
        session.api == nil && session.preset.isEmpty && !manual
    }

    private var canSubmit: Bool {
        if session.api == nil { return !session.preset.isEmpty || !server.isEmpty }
        return !username.isEmpty && !password.isEmpty
    }

    private var title: String {
        if session.api == nil { return session.preset.isEmpty ? "Continue" : "Try again" }
        return registering ? "Create account" : "Sign in"
    }

    var body: some View {
        GeometryReader { size in
            ScrollView {
                VStack(spacing: 20) {
                    Image("Mark").resizable().frame(width: 96, height: 96).accessibilityHidden(true)
                        .shadow(color: .blue.opacity(0.15), radius: 12, y: 8)
                    Text(registering ? "Create your account" : "JAgent").font(.largeTitle.bold())
                    if welcome {
                        Text("Sign in with the QR code from JAgent on your computer.")
                            .foregroundStyle(.secondary).multilineTextAlignment(.center)
                    } else if let api = session.api {
                        credentials
                        if session.preset.isEmpty {
                            Button {
                                session.changeServer()
                                registering = false
                                username = ""
                                password = ""
                            } label: {
                                Label(api.origin, systemImage: "globe")
                                    .font(.footnote).foregroundStyle(.secondary)
                            }.accessibilityLabel("Change server").accessibilityValue(api.origin)
                        }
                    } else if session.preset.isEmpty {
                        Text("Enter the address you use to open JAgent on the web.")
                            .foregroundStyle(.secondary).multilineTextAlignment(.center)
                        TextField("Server address", text: $server, prompt: Text(verbatim: "https://jagent.example.com"))
                            .keyboardType(.URL).entry("globe").accessibilityLabel("Server address")
                            .submitLabel(.continue).onSubmit(submit)
                    }
                    if let error = session.error {
                        Text(error).foregroundStyle(.red).font(.callout).multilineTextAlignment(.center)
                    }
                    if welcome {
                        Button { scanning = true } label: {
                            Label("Scan QR code", systemImage: "qrcode.viewfinder").bold()
                                .frame(maxWidth: .infinity, minHeight: 38)
                        }
                        .buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
                        Button("Enter server address") { manual = true }
                    } else {
                        actionButton
                        if !registering {
                            Button("Scan QR code", systemImage: "qrcode.viewfinder") {
                                password = ""
                                scanning = true
                            }
                        }
                    }
                    if session.api != nil {
                        if !registering {
                            Button("Sign in with pairing") { password = ""; session.error = nil; pairing = true }
                        }
                        if session.registrationEnabled {
                            Button(registering ? "Back to sign in" : "Create account") {
                                registering.toggle()
                                password = ""
                                session.error = nil
                            }.foregroundStyle(.secondary)
                        }
                    }
                }
                .disabled(busy)
                .frame(maxWidth: 388).padding(26)
                .frame(maxWidth: .infinity, minHeight: size.size.height)
            }.scrollDismissesKeyboard(.immediately)
        }
        .background(LinearGradient(colors: [.blue.opacity(0.095), .clear, .clear],
                                   startPoint: .top, endPoint: .bottom).ignoresSafeArea())
        .sheet(isPresented: $scanning) { PairingView(manual: nil) }
        .sheet(isPresented: $pairing) { PairingView(manual: session.api) }
    }

    private var actionButton: some View {
        Button(action: submit) {
            HStack {
                if busy { ProgressView().tint(.white) }
                Text(title).bold()
            }.frame(maxWidth: .infinity, minHeight: 38)
        }
        .buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
        .disabled(!canSubmit)
    }

    private var credentials: some View {
        VStack(alignment: .leading, spacing: 12) {
            TextField("Username", text: $username)
                .textContentType(.username).entry("person")
            if registering {
                Text("Use 3–48 letters, numbers, dots, hyphens or underscores.")
                    .font(.footnote).foregroundStyle(.secondary)
            }
            SecureField(registering ? "New password" : "Password", text: $password)
                .textContentType(.password).focused($editing).entry("lock")
                .submitLabel(.go).onSubmit(submit)
            if registering {
                Text("Use 15–256 characters for your password.")
                    .font(.footnote).foregroundStyle(.secondary)
            }
        }
    }

    private func submit() {
        guard canSubmit, !busy else { return }
        editing = false
        session.error = nil
        busy = true
        Task {
            defer { busy = false }
            do {
                if let api = session.api {
                    try await session.signIn(api, path: registering ? "access/register" : "access/login",
                                             fields: ["username": username.trimmingCharacters(in: .whitespaces),
                                                      "password": password])
                } else {
                    try await session.connect(to: session.preset.isEmpty ? server : session.preset)
                }
            } catch { session.error = error.localizedDescription }
        }
    }
}

private extension View {
    func entry(_ symbol: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: symbol).frame(width: 20).foregroundStyle(.secondary)
            self.textInputAutocapitalization(.never).autocorrectionDisabled()
        }
        .padding(16)
        .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 16))
    }
}

private struct PairingView: View {
    struct Challenge: Decodable { let code, claim: String }
    struct Approval: Decodable {
        let purpose, userId, name: String
        let approved: Bool
    }
    struct Login {
        let api: Harness
        let claim: String
        let account: Approval
    }

    let manual: Harness?
    @Environment(AccountSession.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var scan: String?
    @State private var code: String?
    @State private var login: Login?
    @State private var error: String?
    @State private var finishing = false

    var body: some View {
        NavigationStack {
            Group {
                if let error {
                    VStack(spacing: 20) {
                        Text(error).foregroundStyle(.red)
                        if manual == nil {
                            Button("Scan again") { self.error = nil; login = nil; scan = nil }
                        }
                    }.padding(24)
                } else if let login {
                    VStack(spacing: 18) {
                        Image(systemName: "person.crop.circle").font(.system(size: 52)).foregroundStyle(.blue)
                        Text("Continue as \(login.account.name)?").font(.title2.bold())
                        Text(verbatim: login.api.origin).font(.headline)
                        Text(verbatim: login.account.userId).font(.footnote).foregroundStyle(.secondary)
                        Button("Continue") {
                            finishing = true
                            Task {
                                defer { finishing = false }
                                do {
                                    try await session.signIn(login.api, path: "pairings/finish",
                                        fields: ["purpose": "LOGIN", "userId": login.account.userId, "claim": login.claim])
                                } catch { self.error = error.localizedDescription }
                            }
                        }.buttonStyle(.borderedProminent).disabled(finishing)
                    }.padding(24)
                } else if let code {
                    VStack(spacing: 20) {
                        Text(code).font(.largeTitle.monospaced().bold()).textSelection(.enabled)
                        Text("On a signed-in computer, open Settings → Login Sessions → Pair another client and enter this code within five minutes.")
                    }.padding(24)
                } else if manual == nil && scan == nil {
                    QRScanner { scan = $0 }
                } else { ProgressView() }
            }
            .multilineTextAlignment(.center)
            .navigationTitle(manual == nil ? "Scan QR code" : "Sign in with pairing")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(finishing) } }
        }
        .interactiveDismissDisabled(finishing)
        .task(id: scan) {
            do {
                if let manual {
                    let pair: Challenge = try await manual.post("pairings/start", ["purpose": "LOGIN", "name": "JAgent iOS"])
                    code = pair.code
                    while login == nil {
                        try await Task.sleep(for: .milliseconds(1500))
                        try await poll(manual, claim: pair.claim)
                    }
                } else if let scan {
                    let qr = try PhoneLogin.parse(scan, preset: session.preset)
                    try await poll(Harness(origin: qr.origin), claim: qr.claim)
                }
            } catch { if !Task.isCancelled { self.error = error.localizedDescription } }
        }
    }

    private func poll(_ api: Harness, claim: String) async throws {
        let result: Approval = try await api.post("pairings/poll", ["claim": claim])
        if !result.approved && manual != nil { return }
        guard result.approved, result.purpose == "LOGIN", !result.userId.isEmpty else {
            throw HarnessError(status: 0, code: "INVALID_PAIRING", message: "Use a current JAgent sign-in code.")
        }
        login = Login(api: api, claim: claim, account: result)
    }
}
