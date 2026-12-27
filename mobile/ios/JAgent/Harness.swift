import Foundation
import Security

struct Acknowledgement: Decodable {}

struct HarnessError: LocalizedError, Decodable {
    let status: Int
    let code: String
    let message: String
    var errorDescription: String? { message }
}

// Redirects must never forward the session cookie, password or a private pairing claim.
private final class DirectConnection: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest) async -> URLRequest? { nil }
}

@MainActor
final class Harness {
    let origin: String
    var onUnauthorized: (() -> Void)?
    private let connection: URLSession
    private let key: [String: Any]
    private var cookie: SessionCookie?
    private static let sessionKey: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: "JAgent.Harness.session"
    ]
    private static let sharedKey = sessionKey.merging([kSecAttrLabel as String: "JAgent Share"]) { _, new in new }

    private struct SessionCookie: Codable {
        let value: String
        let expires: Date
    }

    init(origin input: String, protocolClass: URLProtocol.Type? = nil) throws {
        origin = try Self.normalizedOrigin(input)
        let config = URLSessionConfiguration.ephemeral
        if let protocolClass { config.protocolClasses = [protocolClass] }
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        config.urlCache = nil
        connection = URLSession(configuration: config)

        // The system cookie store shares credentials across ports. Scope ours to one origin.
        var selector = Self.sessionKey
        selector[kSecAttrAccount as String] = origin
        key = selector
        var query = key
        query[kSecReturnData as String] = true
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        if status == errSecSuccess, let data = item as? Data {
            cookie = try JSONDecoder().decode(SessionCookie.self, from: data)
        } else if status != errSecItemNotFound {
            throw HarnessError(status: 0, code: "KEYCHAIN", message: "Couldn’t read the saved sign-in.")
        }
    }

    // Mark only the verified login. Sign-out deletes the original Keychain item.
    func shareSession(as name: String?) {
        SecItemUpdate(Self.sharedKey as CFDictionary, [kSecAttrLabel: ""] as CFDictionary)
        guard let name, cookie != nil else { return }
        SecItemUpdate(key as CFDictionary, [
            kSecAttrLabel: "JAgent Share", kSecAttrGeneric: Data(name.utf8)
        ] as CFDictionary)
    }

    static func sharedSession() throws -> (api: Harness, name: String) {
        var query = sharedKey
        query[kSecReturnAttributes as String] = true
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let attributes = item as? [String: Any],
              let origin = attributes[kSecAttrAccount as String] as? String,
              let data = attributes[kSecAttrGeneric as String] as? Data,
              let api = try? Harness(origin: origin), let cookie = api.cookie, cookie.expires > Date() else {
            throw AttachmentError("Open JAgent and sign in, then share again.")
        }
        return (api, String(decoding: data, as: UTF8.self))
    }

    nonisolated static func normalizedOrigin(_ input: String) throws -> String {
        let address = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard var parts = URLComponents(string: address, encodingInvalidCharacters: false),
              let scheme = parts.scheme?.lowercased(), let host = parts.host?.lowercased(),
              !host.isEmpty, !address.contains("%"), parts.user == nil, parts.password == nil,
              parts.path.isEmpty || parts.path == "/", parts.query == nil, parts.fragment == nil,
              parts.rangeOfPort == nil || (1...65535).contains(parts.port ?? 0),
              scheme == "https" || (scheme == "http" && ["localhost", "127.0.0.1", "[::1]"].contains(host)) else {
            throw HarnessError(status: 0, code: "INVALID_ORIGIN",
                               message: "Enter an HTTPS server address without a path, such as https://jagent.example.com. Localhost also supports HTTP.")
        }
        parts.scheme = scheme
        parts.host = host
        parts.path = ""
        if parts.port == (scheme == "https" ? 443 : 80) { parts.port = nil }
        guard let url = parts.url else { throw URLError(.badURL) }
        return url.absoluteString
    }

    func get<T: Decodable>(_ path: String) async throws -> T {
        try await request("GET", path)
    }

    func post<T: Decodable, Body: Encodable>(_ path: String, _ body: Body) async throws -> T {
        // Base64 can contain many slashes. Escaping them can double the request size.
        let encoder = JSONEncoder()
        encoder.outputFormatting = .withoutEscapingSlashes
        return try await request("POST", path, body: encoder.encode(body))
    }

    func download(_ file: ChatFile, session: String) async throws -> DownloadedFile {
        guard file.id.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil,
              (1...Attachment.maxBytes).contains(file.size) else {
            throw AttachmentError("Invalid attachment.")
        }
        let request = try makeRequest("GET", "sessions/\(session)/files/\(file.id)")
        let (temp, response) = try await connection.download(for: request, delegate: DirectConnection())
        defer { try? FileManager.default.removeItem(at: temp) }
        _ = try check(response)
        return try DownloadedFile(temp: temp, file: file)
    }

    func delete(_ path: String) async throws {
        let _: Acknowledgement = try await request("DELETE", path)
    }

    func stream(_ path: String, onFrame: @MainActor (String, Data) async throws -> Void) async throws {
        var request = try makeRequest("GET", path)
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        let (bytes, response) = try await connection.bytes(for: request, delegate: DirectConnection())
        defer { bytes.task.cancel() }
        let http = try check(response)
        guard http.mimeType == "text/event-stream" else {
            throw HarnessError(status: http.statusCode, code: "INVALID_STREAM",
                               message: "The server didn’t return a conversation stream.")
        }
        try await withTaskCancellationHandler {
            try await Self.readFrames(bytes, onFrame)
        } onCancel: {
            bytes.task.cancel()
        }
    }

    // The Harness sends one JSON line per named event, interleaved with keepalives.
    private nonisolated static func readFrames(_ bytes: URLSession.AsyncBytes,
        _ onFrame: @MainActor (String, Data) async throws -> Void) async throws {
        var name = ""
        for try await line in bytes.lines {
            try Task.checkCancellation()
            if line.hasPrefix("event: ") {
                name = String(line.dropFirst(7))
            } else if line.hasPrefix("data: "), !name.isEmpty {
                try await onFrame(name, Data(line.dropFirst(6).utf8))
                name = ""
            }
        }
    }

    func forgetSession() {
        cookie = nil
        SecItemDelete(key as CFDictionary)
    }

    private func makeRequest(_ method: String, _ path: String) throws -> URLRequest {
        guard let url = URL(string: origin + "/api/v1/" + path) else { throw URLError(.badURL) }
        var request = URLRequest(url: url)
        request.httpShouldHandleCookies = false
        request.httpMethod = method
        if method != "GET" { request.setValue(origin, forHTTPHeaderField: "Origin") }
        if path != "pairings/poll", let cookie, cookie.expires > Date() {
            request.setValue("jagent_session=" + cookie.value, forHTTPHeaderField: "Cookie")
        }
        return request
    }

    private func check(_ reply: URLResponse, data: Data? = nil) throws -> HTTPURLResponse {
        try Task.checkCancellation()
        guard let http = reply as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        guard (200...299).contains(http.statusCode) else {
            if http.statusCode == 401 { onUnauthorized?() }
            if let data, let problem = try? JSONDecoder().decode(HarnessError.self, from: data) { throw problem }
            let message = (300...399).contains(http.statusCode)
                ? "The server redirected the request. Enter the final Harness address."
                : "The server returned HTTP \(http.statusCode). Check the Harness address."
            throw HarnessError(status: http.statusCode, code: "HTTP_ERROR", message: message)
        }
        return http
    }

    private func request<T: Decodable>(_ method: String, _ path: String, body: Data? = nil) async throws -> T {
        var request = try makeRequest(method, path)
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if body != nil { request.setValue("application/json", forHTTPHeaderField: "Content-Type") }
        let (data, reply) = try await connection.data(for: request, delegate: DirectConnection())
        let http = try check(reply, data: data)
        // Scanning an unconfirmed QR code must never change a stored session.
        if path != "pairings/poll", let url = http.url, let header = http.value(forHTTPHeaderField: "Set-Cookie") {
            let cookies = HTTPCookie.cookies(withResponseHeaderFields: ["Set-Cookie": header], for: url)
            if let session = cookies.first(where: { $0.name == "jagent_session" && $0.isHTTPOnly }) {
                try save(session)
            }
        }
        do {
            return try JSONDecoder().decode(T.self, from: data)
        } catch {
            throw HarnessError(status: http.statusCode, code: "INVALID_RESPONSE",
                               message: "Unexpected server response. Check the Harness address and version.")
        }
    }

    private func save(_ session: HTTPCookie) throws {
        guard let expires = session.expiresDate, expires > Date(), !session.value.isEmpty else {
            return forgetSession()
        }
        let next = SessionCookie(value: session.value, expires: expires)
        var item = key
        item[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        item[kSecValueData as String] = try JSONEncoder().encode(next)
        forgetSession()
        guard SecItemAdd(item as CFDictionary, nil) == errSecSuccess else {
            throw HarnessError(status: 0, code: "KEYCHAIN", message: "Couldn’t save the sign-in in Keychain.")
        }
        cookie = next
    }
}
