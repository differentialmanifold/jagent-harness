import SwiftUI

enum Appearance: String, CaseIterable {
    case system = "System", light = "Light", dark = "Dark"

    var scheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

@main
struct JAgentApp: App {
    @State private var session = AccountSession()
    @AppStorage("appearance") private var appearance = Appearance.system

    var body: some Scene {
        WindowGroup {
            Group {
                if let api = session.api, let account = session.account {
                    ChatHome(api: api, account: account)
                        .id(ObjectIdentifier(api))
                } else if session.restoring {
                    ProgressView("Connecting…")
                } else {
                    SignIn()
                }
            }
            .environment(session)
            .preferredColorScheme(appearance.scheme)
            .tint(.accentColor)
            .task { await session.restore() }
        }
    }
}

struct Account: Decodable {
    let userId: String
    let name: String
    let username: String?

    var label: String { username ?? name }
}

@MainActor @Observable
final class AccountSession {
    private struct Status: Decodable {
        let user: Account?
        let registrationEnabled: Bool
    }
    private struct Login: Decodable {
        let id: String
        let current: Bool
    }

    let preset = (Bundle.main.object(forInfoDictionaryKey: "JAgentServerURL") as? String ?? "")
        .trimmingCharacters(in: .whitespacesAndNewlines)
    var api: Harness?
    var account: Account?
    var registrationEnabled = false
    var restoring = true
    var error: String?

    func restore() async {
        guard restoring else { return }
        defer { restoring = false }
        let origin = preset.isEmpty ? UserDefaults.standard.string(forKey: "origin") : preset
        if let origin, !origin.isEmpty {
            do { try await connect(to: origin) }
            catch { self.error = error.localizedDescription }
        }
    }

    func connect(to origin: String) async throws {
        let client = try Harness(origin: origin)
        let status: Status = try await client.get("access/status")
        use(client, status: status)
    }

    private func use(_ client: Harness, status: Status) {
        client.onUnauthorized = { [weak self, weak client] in
            guard let self, self.api === client, self.account != nil else { return }
            self.forget()
            self.error = "Your session expired. Sign in again."
        }
        if status.user == nil { client.forgetSession() }
        client.shareSession(as: status.user?.label)
        UserDefaults.standard.set(client.origin, forKey: "origin")
        error = nil
        registrationEnabled = status.registrationEnabled
        api = client
        account = status.user
    }

    func signIn(_ api: Harness, path: String, fields: [String: String]) async throws {
        let _: Acknowledgement = try await api.post(path, fields)
        let status: Status = try await api.get("access/status")
        guard let user = status.user, fields["userId"] == nil || user.userId == fields["userId"] else {
            api.forgetSession()
            throw URLError(.userAuthenticationRequired)
        }
        use(api, status: status)
    }

    func signOut() async throws {
        guard let api else { return }
        let logins: [Login] = try await api.get("access/sessions")
        if let current = logins.first(where: \.current) {
            try await api.delete("access/sessions/" + current.id)
        }
        forget()
    }

    private func forget() {
        api?.forgetSession()
        UserDefaults.standard.removeObject(forKey: "lastChat")
        account = nil
        error = nil
    }

    func changeServer() {
        api = nil
        error = nil
        UserDefaults.standard.removeObject(forKey: "origin")
    }
}
