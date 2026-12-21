import XCTest

/// Runs on made-up songs from a fake S3 (`Sample`, `FakeS3`), so no network and no keys.
/// Needs Resources/test.m4a.
@MainActor
final class PlaylistUITests: XCTestCase {
    private let app = XCUIApplication()

    override func setUp() async throws {
        continueAfterFailure = false
    }

    /// Starts from an empty phone and waits for the nine sample songs to download.
    private func launchSynced() {
        app.launchArguments = ["-sample", "-reset"]
        app.launch()
        waitForSync()
    }

    private func waitForSync() {
        let synced = NSPredicate(format: "label BEGINSWITH 'Synced'")
        wait(for: [expectation(for: synced, evaluatedWith: app.staticTexts["sync-status"])], timeout: 30)
    }

    func testConnectingInSettingsFillsTheList() {
        app.launchArguments = ["-sample", "-reset", "-disconnected"]
        app.launch()
        XCTAssertTrue(app.buttons["Connect"].waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Play from the top"].isEnabled)
        attachScreenshot("not connected")
        app.buttons["Connect"].tap()

        // A bad bucket name is caught before anything is sent.
        type("evil.com/", into: app.textFields["Bucket"])
        type("AKIASAMPLESAMPLE", into: app.textFields["Access key ID"])
        type("samplesamplesample", into: app.secureTextFields["Secret access key"])
        app.buttons["save-connection"].tap()
        XCTAssertTrue(app.staticTexts["The bucket name can only have lowercase letters, digits and dashes."]
            .waitForExistence(timeout: 5))
        attachScreenshot("settings")

        let bucket = app.textFields["Bucket"]
        bucket.tap()
        bucket.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 12))
        bucket.typeText("sample")
        app.buttons["save-connection"].tap()
        waitForSync()
        XCTAssertTrue(app.buttons["Play from the top"].isEnabled)

        // The key ID comes back in settings; the secret doesn't.
        app.buttons["Settings"].tap()
        XCTAssertTrue(app.buttons["save-connection"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.textFields["Bucket"].value as? String, "sample")
        XCTAssertEqual(app.secureTextFields["Secret access key"].value as? String, "Secret access key (saved)")
        attachScreenshot("settings connected")
    }

    private func type(_ text: String, into field: XCUIElement) {
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText(text)
    }

    private func rowLabels() -> [String] {
        app.cells.allElementsBoundByIndex.prefix(5).map { $0.buttons.firstMatch.label }
    }

    /// A row's label without its number, which changes when it moves.
    private func names() -> [String] {
        rowLabels().map { $0.drop { $0 != "," }.description }
    }

    private func attachScreenshot(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    func testDragToReorderSurvivesARestart() {
        launchSynced()
        XCTAssertTrue(app.cells.firstMatch.waitForExistence(timeout: 10))
        let before = names()
        let first = app.cells.element(boundBy: 0)
        let third = app.cells.element(boundBy: 2)
        first.press(forDuration: 1, thenDragTo: third, withVelocity: .slow, thenHoldForDuration: 0.5)

        let expected = [before[1], before[2], before[0]] + before[3...]
        let moved = expectation(for: NSPredicate { _, _ in
            MainActor.assumeIsolated { self.names() == expected }
        }, evaluatedWith: nil)
        _ = XCTWaiter.wait(for: [moved], timeout: 5)
        attachScreenshot("reordered")
        XCTAssertEqual(names(), expected, "dragging row 1 below row 3")

        app.terminate()
        app.launchArguments = ["-sample"]
        app.launch()
        XCTAssertTrue(app.cells.firstMatch.waitForExistence(timeout: 10))
        XCTAssertEqual(names(), expected)
        waitForSync()
        XCTAssertEqual(names(), expected)
    }

    func testPlayPickNextAndSkip() {
        launchSynced()
        let nowPlaying = app.descendants(matching: .any)["now-playing"].firstMatch
        XCTAssertTrue(nowPlaying.waitForExistence(timeout: 10))
        attachScreenshot("launch")

        app.buttons["Play from the top"].tap()
        XCTAssertTrue(app.buttons["Pause"].waitForExistence(timeout: 5))
        let firstSong = nowPlaying.label

        app.buttons["Next track"].tap()
        XCTAssertNotEqual(nowPlaying.label, firstSong)
        XCTAssertTrue(app.buttons["Pause"].exists, "next should keep playing")
        app.buttons["Previous track"].tap()
        XCTAssertEqual(nowPlaying.label, firstSong)

        for _ in 0..<3 {
            app.buttons["Forward 5 seconds"].tap()
        }
        attachScreenshot("playing")

        app.cells.element(boundBy: 2).tap()
        XCTAssertNotEqual(nowPlaying.label, firstSong)
        app.buttons["Pause"].tap()
        XCTAssertTrue(app.buttons["Play"].waitForExistence(timeout: 5))
    }

    func testScrubbingThenTheNextSongStartsByItself() {
        launchSynced()
        let scrubber = app.sliders["scrubber"]
        XCTAssertTrue(scrubber.waitForExistence(timeout: 10))
        let nowPlaying = app.descendants(matching: .any)["now-playing"].firstMatch
        let firstSong = nowPlaying.label

        // Paused: the position stays where the finger left it.
        drag(scrubber, from: 0.05, to: 0.5)
        XCTAssertEqual(seconds(scrubber), 0.5 * songLength(scrubber), accuracy: 4)
        XCTAssertTrue(app.buttons["Play"].exists, "scrubbing shouldn't start playback")

        // About 8 s before the end: the touch area is 14 pt wider than the bar on each side.
        drag(scrubber, from: 0.5, to: 0.9)
        app.buttons["Play"].tap()
        let movedOn = expectation(for: NSPredicate { _, _ in
            MainActor.assumeIsolated { nowPlaying.label != firstSong }
        }, evaluatedWith: nil)
        wait(for: [movedOn], timeout: 20)
        XCTAssertTrue(app.buttons["Pause"].waitForExistence(timeout: 5), "the next song should be playing")
    }

    /// What a tap on the Mac's notification does, from the home screen and with the app already open.
    func testTheNotificationLinkOpensTheApp() {
        launchSynced()
        XCUIDevice.shared.press(.home)
        let away = expectation(for: NSPredicate { _, _ in
            MainActor.assumeIsolated { self.app.state != .runningForeground }
        }, evaluatedWith: nil)
        wait(for: [away], timeout: 10)
        XCTAssertNotEqual(app.state, .notRunning)
        for _ in 0..<2 {
            XCUIDevice.shared.system.open(URL(string: "bouncebox://sync")!)
            // iOS may ask first.
            let open = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Open"]
            if open.waitForExistence(timeout: 2) { open.tap() }
            XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
            waitForSync()
        }
    }

    private func drag(_ slider: XCUIElement, from: Double, to: Double) {
        slider.coordinate(withNormalizedOffset: CGVector(dx: from, dy: 0.5)).press(
            forDuration: 0.1,
            thenDragTo: slider.coordinate(withNormalizedOffset: CGVector(dx: to, dy: 0.5)),
            withVelocity: .slow,
            thenHoldForDuration: 0.2
        )
    }

    /// "1:19" → 79
    private func seconds(_ slider: XCUIElement) -> Double {
        let parts = (slider.value as? String ?? "").split(separator: ":").compactMap { Double($0) }
        return parts.count == 2 ? parts[0] * 60 + parts[1] : -1
    }

    /// Dragged to the very end, the scrubber reads the song's length.
    private func songLength(_ slider: XCUIElement) -> Double {
        let position = seconds(slider)
        drag(slider, from: 0.5, to: 1)
        let length = seconds(slider)
        drag(slider, from: 0.95, to: 0.5)
        XCTAssertEqual(seconds(slider), position, accuracy: 4)
        return length
    }
}
