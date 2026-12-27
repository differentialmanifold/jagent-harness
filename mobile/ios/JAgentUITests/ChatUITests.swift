import XCTest

final class ChatUITests: XCTestCase {
    #if targetEnvironment(simulator)
    @MainActor
    func testScanFirstAndManualFallback() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-origin", ""]
        app.launch()
        let manual = app.buttons["Enter server address"]
        try XCTSkipUnless(manual.waitForExistence(timeout: 5), "Requires the self-hosted build")
        XCTAssertFalse(app.textFields["Server address"].exists)
        app.buttons["Scan QR code"].tap()
        XCTAssertTrue(app.buttons["Cancel"].waitForExistence(timeout: 4))
        app.buttons["Cancel"].tap()
        manual.tap()
        XCTAssertTrue(app.textFields["Server address"].waitForExistence(timeout: 4))
    }
    #endif

    @MainActor
    func testRegistrationChatAndRelaunch() throws {
        let server = try localServerOrigin()
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["-origin", server]
        app.launch()
        XCTAssertTrue(app.buttons["Change server"].waitForExistence(timeout: 8))
        XCTAssertEqual(app.buttons["Change server"].value as? String, server)
        let create = app.buttons["Create account"]
        XCTAssertTrue(create.waitForExistence(timeout: 8))
        create.tap()
        let name = "ios" + UUID().uuidString.prefix(10).lowercased()
        let password = String(UUID().uuidString.replacingOccurrences(of: "-", with: "").prefix(18)).lowercased()
        app.textFields["Username"].tap()
        app.textFields["Username"].typeText(name)
        app.secureTextFields["New password"].tap()
        _ = app.keyboards.firstMatch.waitForExistence(timeout: 2)
        app.secureTextFields["New password"].typeText(password)
        create.tap()
        XCTAssertTrue(app.staticTexts["How can I help?"].waitForExistence(timeout: 10))
        let input = app.textFields["composer"]
        tapAfterLogin(input, in: app)
        XCTAssertTrue(app.buttons["dictateMessage"].exists)
        let message = "Hello from iOS"
        input.typeText(message)
        XCTAssertTrue(app.buttons["dictateMessage"].exists)
        app.buttons["Send message"].tap()
        XCTAssertTrue(app.staticTexts[message].waitForExistence(timeout: 8))
        app.terminate()
        app.launch()
        XCTAssertTrue(app.staticTexts[message].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["answer"].waitForExistence(timeout: 30))
        app.buttons["New chat"].tap()
        XCTAssertTrue(app.staticTexts["How can I help?"].waitForExistence(timeout: 4))
        input.tap()
        input.typeText("Second question")
        app.buttons["Send message"].tap()
        XCTAssertTrue(app.staticTexts["Second question"].waitForExistence(timeout: 8))
        app.buttons["Chats"].tap()
        XCTAssertTrue(app.buttons["Second question"].waitForExistence(timeout: 8))
        signOut(app)
        app.textFields["Username"].tap()
        app.textFields["Username"].typeText(name)
        app.secureTextFields["Password"].tap()
        app.secureTextFields["Password"].typeText(password)
        app.buttons["Sign in"].tap()
        XCTAssertTrue(app.staticTexts["Second question"].waitForExistence(timeout: 8))
        tapAfterLogin(app.buttons["Chats"], in: app)
        XCTAssertTrue(app.buttons["Sign out"].waitForExistence(timeout: 8))
        signOut(app)
    }

    @MainActor
    private func tapAfterLogin(_ element: XCUIElement, in app: XCUIApplication) {
        // Never save the disposable test account in Passwords.
        if app.staticTexts["Save Password?"].waitForExistence(timeout: 2) {
            app.buttons["Not Now"].tap()
        }
        XCTAssertTrue(element.wait(for: \.isHittable, toEqual: true, timeout: 8))
        element.tap()
    }

    @MainActor
    private func signOut(_ app: XCUIApplication) {
        app.buttons["Sign out"].tap()
        app.buttons["Sign out"].firstMatch.tap()
        XCTAssertTrue(app.buttons["Sign in"].waitForExistence(timeout: 8))
    }

    private func localServerOrigin() throws -> String {
        guard let server = ProcessInfo.processInfo.environment["JAGENT_IOS_TEST_SERVER"],
              server.hasPrefix("http://127.0.0.1:") else {
            throw XCTSkip("Set TEST_RUNNER_JAGENT_IOS_TEST_SERVER to a disposable local Harness with a test model.")
        }
        return server
    }
}
