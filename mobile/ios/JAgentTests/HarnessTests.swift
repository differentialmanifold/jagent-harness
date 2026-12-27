import XCTest
@testable import JAgent

final class HarnessTests: XCTestCase {
    func testPhoneLoginRequiresAValidClaimAndMatchingHTTPSOrigin() throws {
        let claim = "jdp_" + String(repeating: "a", count: 43)
        let qr = #"{"type":"jagent-login","origin":"https://jagent.example","claim":"\#(claim)"}"#
        XCTAssertEqual(try PhoneLogin.parse(qr, preset: "").origin, "https://jagent.example")
        XCTAssertEqual(try PhoneLogin.parse(qr, preset: "https://jagent.example/").claim, claim)
        XCTAssertThrowsError(try PhoneLogin.parse(qr, preset: "https://another.example"))
        for bad in ["http://jagent.example", "https://jagent.example/api", "https://user@host.example",
                    "https://jagent.example?x=1", "https://127.0.0.1", "https://localhost"] {
            let data = qr.replacingOccurrences(of: "https://jagent.example", with: bad)
            XCTAssertThrowsError(try PhoneLogin.parse(data, preset: ""))
        }
        for invalid in ["not a QR payload", qr.replacingOccurrences(of: claim, with: "ABCD-2345"),
                        qr.replacingOccurrences(of: "jagent-login", with: "DEVICE")] {
            XCTAssertThrowsError(try PhoneLogin.parse(invalid, preset: ""))
        }
    }

    func testServerOrigins() throws {
        XCTAssertEqual(try Harness.normalizedOrigin(" HTTPS://Example.COM:443/ "), "https://example.com")
        XCTAssertEqual(try Harness.normalizedOrigin("http://localhost:8080"), "http://localhost:8080")
        XCTAssertEqual(try Harness.normalizedOrigin("http://[::1]/"), "http://[::1]")
        for address in ["http://example.com", "https://user:password@example.com",
                        "https://example.com/api", "https://example.com?key=secret", "https://example.com#fragment",
                        "file:///etc", "http://127.0.0.1.example.com", "https://example.com:65536"] {
            XCTAssertThrowsError(try Harness.normalizedOrigin(address), address)
        }
    }

    @MainActor
    func testSessionSurvivesRelaunchAndStaysOnOneOrigin() async throws {
        let origin = "https://\(UUID().uuidString.lowercased()).example"
        let first = try Harness(origin: origin, protocolClass: Reply.self)
        defer { first.forgetSession() }
        let _: [String: Bool] = try await first.post("access/login", ["username": "alice"])
        let _: Acknowledgement = try await first.post("pairings/poll", ["claim": "test"])
        let next = try Harness(origin: origin, protocolClass: Reply.self)
        let other = try Harness(origin: origin + ":8443", protocolClass: Reply.self)
        let restored: Bool = try await next.get("access/status")
        let isolated: Bool = try await other.get("access/status")
        XCTAssertTrue(restored)
        XCTAssertFalse(isolated)
        try await next.delete("access/sessions/current")
        let signedOut = try Harness(origin: origin, protocolClass: Reply.self)
        let authenticated: Bool = try await signedOut.get("access/status")
        XCTAssertFalse(authenticated)
    }

    @MainActor
    func testShareExtensionUsesOnlyTheVerifiedLogin() async throws {
        let first = try Harness(origin: "https://\(UUID().uuidString).example", protocolClass: Reply.self)
        let second = try Harness(origin: "https://\(UUID().uuidString).example", protocolClass: Reply.self)
        defer { first.forgetSession(); second.forgetSession() }
        let _: Acknowledgement = try await first.post("access/login", ["username": "alice"])
        first.shareSession(as: "Alice")
        let _: Acknowledgement = try await second.post("access/login", ["username": "bob"])
        let active = try Harness.sharedSession()
        XCTAssertEqual(active.api.origin, first.origin)
        XCTAssertEqual(active.name, "Alice")
        second.shareSession(as: "Bob")
        XCTAssertEqual(try Harness.sharedSession().api.origin, second.origin)
        second.forgetSession()
        XCTAssertThrowsError(try Harness.sharedSession())
    }

    @MainActor
    func testStreamIgnoresKeepalivesAndDecodesUTF8AcrossChunks() async throws {
        let server = try Harness(origin: "https://stream.example", protocolClass: Reply.self)
        var frames: [String] = []
        try await server.stream("sessions/test/events?recent=true") { name, data in
            frames.append(name + String(decoding: data, as: UTF8.self))
        }
        XCTAssertEqual(frames, ["snapshot{}", "event\"你好\"", "session_missing{}"])
    }

    @MainActor
    func testServerProblem() async throws {
        let server = try Harness(origin: "https://errors.example", protocolClass: Reply.self)
        var unauthorized = false
        server.onUnauthorized = { unauthorized = true }
        do {
            let _: Bool = try await server.get("denied")
            XCTFail("Expected a Harness error")
        } catch let error as HarnessError {
            XCTAssertEqual(error.status, 401)
            XCTAssertEqual(error.code, "UNAUTHORIZED")
            XCTAssertEqual(error.localizedDescription, "Sign in again.")
            XCTAssertTrue(unauthorized)
        }
    }

    @MainActor
    func testHistoryFileDownloadUsesSessionAndPreservesFilename() async throws {
        let api = try Harness(origin: "https://\(UUID().uuidString.lowercased()).example", protocolClass: Reply.self)
        defer { api.forgetSession() }
        let _: Acknowledgement = try await api.post("access/login", ["username": "alice"])
        let page: ChatPage = try await api.get(Chat.path + "/test?view=chat")
        let file = try XCTUnwrap(page.messages.first?.files?.first)
        var download: DownloadedFile? = try await api.download(file, session: "test")
        let url = try XCTUnwrap(download?.url)
        XCTAssertEqual(url.lastPathComponent, "notes.txt")
        XCTAssertEqual(try Data(contentsOf: url), Data("Hello!".utf8))
        download = nil
        XCTAssertFalse(FileManager.default.fileExists(atPath: url.path))
        for unsafe in ["../notes", "..", ".", "", "a/b", "a\\b", "a\nb", String(repeating: "x", count: 256)] {
            XCTAssertFalse(Attachment.validName(unsafe))
        }
    }
}

private final class Reply: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        let url = request.url!
        var headers = ["Content-Type": "application/json"]
        var status = 200
        var body = "{}"
        switch url.path {
        case "/api/v1/access/login":
            XCTAssertEqual(request.httpMethod, "POST")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Origin"), "https://" + url.host!)
            headers["Set-Cookie"] = "jagent_session=example; Path=/; Max-Age=300; Secure; HttpOnly; SameSite=Strict"
        case "/api/v1/pairings/poll":
            XCTAssertNil(request.value(forHTTPHeaderField: "Cookie"))
            headers["Set-Cookie"] = "jagent_session=other; Path=/; Max-Age=300; Secure; HttpOnly; SameSite=Strict"
        case "/api/v1/access/status":
            body = String(request.value(forHTTPHeaderField: "Cookie") == "jagent_session=example")
        case "/api/v1/" + Chat.path + "/test":
            let id = String(repeating: "a", count: 64)
            body = #"{"messages":[{"id":"m","runId":"r","source":"USER","status":"DONE","text":"","answer":"Read","error":"","files":[{"id":"\#(id)","name":"notes.txt","mediaType":"text/plain","size":6}]}]}"#
        case "/api/v1/sessions/test/files/" + String(repeating: "a", count: 64):
            XCTAssertEqual(request.httpMethod, "GET")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Cookie"), "jagent_session=example")
            headers["Content-Type"] = "application/octet-stream"
            headers["Content-Disposition"] = "attachment; filename=notes.txt"
            body = "Hello!"
        case "/api/v1/access/sessions/current":
            XCTAssertEqual(request.httpMethod, "DELETE")
            headers["Set-Cookie"] = "jagent_session=; Path=/; Max-Age=0; Secure; HttpOnly; SameSite=Strict"
        case "/api/v1/sessions/test/events":
            XCTAssertEqual(url.query, "recent=true")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "text/event-stream")
            headers["Content-Type"] = "text/event-stream"
            body = "event: snapshot\ndata: {}\n\n: keepalive\n\nevent: event\ndata: \"你好\"\n\nevent: session_missing\ndata: {}\n\n"
        default:
            status = 401
            body = #"{"status":401,"code":"UNAUTHORIZED","message":"Sign in again."}"#
        }
        let reply = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: headers)!
        client?.urlProtocol(self, didReceive: reply, cacheStoragePolicy: .notAllowed)
        for byte in body.utf8 { client?.urlProtocol(self, didLoad: Data([byte])) }
        client?.urlProtocolDidFinishLoading(self)
    }
}
