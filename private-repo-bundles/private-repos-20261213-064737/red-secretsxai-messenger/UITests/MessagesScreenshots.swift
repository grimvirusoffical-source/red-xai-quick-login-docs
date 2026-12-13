import XCTest

/// Captures App Store iMessage screenshots: opens Messages in the Simulator, opens the Red-SecretsXAI
/// drawer and saves full-resolution PNGs. Run via .github/workflows/imessage-screenshots.yml.
final class MessagesScreenshots: XCTestCase {
    let env = ProcessInfo.processInfo.environment
    var dir: String { env["SHOT_DIR"] ?? NSTemporaryDirectory() }
    var prefix: String { env["SHOT_PREFIX"] ?? "imsg" }
    var step = 0

    func save(_ name: String, _ app: XCUIApplication? = nil) {
        step += 1
        let png = XCUIScreen.main.screenshot().pngRepresentation
        try? png.write(to: URL(fileURLWithPath: "\(dir)/\(prefix)-\(name).png"))
        if let app { try? app.debugDescription.write(toFile: "\(dir)/debug/\(prefix)-\(step)-\(name).txt", atomically: true, encoding: .utf8) }
    }

    func first(_ q: XCUIElementQuery, _ pattern: String) -> XCUIElement? {
        let p = NSPredicate(format: "label MATCHES[c] %@ OR identifier MATCHES[c] %@", pattern, pattern)
        let m = q.matching(p)
        return m.count > 0 ? m.element(boundBy: 0) : nil
    }

    func testDrawer() throws {
        continueAfterFailure = true
        try? FileManager.default.createDirectory(atPath: "\(dir)/debug", withIntermediateDirectories: true)
        // Seed the demo chats (names only, no keys) into the shared App Group.
        let host = XCUIApplication()
        host.launchArguments = ["-RSXScreenshotScene", "home"]
        host.launch(); sleep(6)
        host.terminate()

        let msgs = XCUIApplication(bundleIdentifier: "com.apple.MobileSMS")
        msgs.launch(); sleep(4)
        save("debug-0-launch", msgs)
        // Dismiss any welcome/what's-new sheet.
        for l in ["Continue", "Not Now", "OK", "Done", "Close"] where msgs.buttons[l].exists { msgs.buttons[l].tap(); sleep(1) }

        // Open an existing simulator conversation, else compose a new one.
        if msgs.cells.count > 0 { msgs.cells.element(boundBy: 0).tap() }
        else if let c = first(msgs.buttons, ".*(compose|new message).*") {
            c.tap(); sleep(2)
            let to = msgs.textFields.firstMatch
            if to.exists { to.tap(); to.typeText("Alex\n") }
        }
        sleep(3)
        save("debug-1-convo", msgs)

        // App drawer: the + button, then our app (directly or under More).
        guard let plus = first(msgs.buttons, ".*(apps|add|plus|attach).*") else { save("debug-2-noplus", msgs); XCTFail("no + button"); return }
        plus.tap(); sleep(2)
        save("debug-2-plus", msgs)
        func findOurs() -> XCUIElement? {
            let p = NSPredicate(format: "identifier CONTAINS[c] 'com.redxai.secretsxai' OR label CONTAINS[c] 'Red-Secrets'")
            let m = msgs.descendants(matching: .any).matching(p)
            return m.count > 0 ? m.element(boundBy: 0) : nil
        }
        var ours = findOurs()
        var tries = 0
        while ours == nil && tries < 6 {
            tries += 1
            if let more = first(msgs.cells, "^More$") ?? first(msgs.buttons, "^More$") { more.tap(); sleep(2); save("debug-3-more", msgs); ours = findOurs(); if ours == nil { msgs.swipeUp(); sleep(1); ours = findOurs() }; continue }
            let plug = msgs.cells.matching(NSPredicate(format: "identifier CONTAINS 'MSMessageExtensionBalloonPlugin'"))
            if plug.count > 2 {
                let mid = plug.element(boundBy: min(2, plug.count - 1))
                let c0 = mid.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                let c1 = mid.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).withOffset(CGVector(dx: 0, dy: -190))
                c0.press(forDuration: 0.05, thenDragTo: c1, withVelocity: .slow, thenHoldForDuration: 0.3)
            }
            sleep(1)
            ours = findOurs()
        }
        save("debug-3b-search", msgs)
        guard let o = ours else { XCTFail("Red-SecretsXAI not in the drawer"); return }
        o.tap(); sleep(6)
        save("debug-4-drawer", msgs)

        // Pick the demo chat, then type a Lite message (typing expands the drawer).
        if let pick = first(msgs.buttons, ".*Choose.*") {
            pick.tap(); sleep(2); save("debug-5-picker", msgs)
            if let a = first(msgs.buttons, "^Alex$") ?? first(msgs.descendants(matching: .any), "^Alex$") { a.tap(); sleep(2) }
        }
        save("0-compact", msgs)
        let field = msgs.textFields.matching(NSPredicate(format: "placeholderValue == 'Message'")).firstMatch
        if field.waitForExistence(timeout: 3) {
            field.tap(); sleep(3)
            msgs.typeText("Running 10 min late. Same table as last time."); sleep(2)
        }
        save("1-lite", msgs)

        // Full QR tab and Read RedXAI QR tab.
        if let t = first(msgs.buttons, "^Full QR$") { t.tap(); sleep(2); save("2-full", msgs) }
        if let t = first(msgs.buttons, "^Read RedXAI QR$") { t.tap(); sleep(2); save("3-read", msgs) }
    }
}
