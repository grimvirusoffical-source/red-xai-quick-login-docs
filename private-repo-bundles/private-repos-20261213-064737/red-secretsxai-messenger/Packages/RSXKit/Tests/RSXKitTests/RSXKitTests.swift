import XCTest
import Foundation
@testable import RSXKit

func makePair() throws -> (inviter: PairSecrets, joiner: PairSecrets, si: RSXSession, sj: RSXSession, bundle: [UInt8]) {
    let pass = Array("correct horse battery".utf8)
    let a = TestEnv.tempDir().appendingPathComponent("session.kxai").path
    let b = TestEnv.tempDir().appendingPathComponent("session.kxai").path
    let created = try PairingBundle.create(passphrase: pass, keymapPath: a, inviterName: "JF")
    let joined = try PairingBundle.accept(bundle: created.bundle, passphrase: pass, keymapPath: b)
    return (created.secrets, joined.secrets, created.session, joined.session, created.bundle)
}

final class CoreWrapperTests: XCTestCase {
    func testABIAndRandom() throws {
        XCTAssertEqual(RSX.abiVersion, 2)
        let a = try RSX.random(32), b = try RSX.random(32)
        XCTAssertEqual(a.count, 32); XCTAssertNotEqual(a, b)
    }

    func testSHA256Vector() {
        XCTAssertEqual(Hex.encode(RSX.sha256(Array("abc".utf8))),
                       "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
    }

    func testSessionSeal3RoundTripAndTamper() throws {
        let dir = TestEnv.tempDir()
        let km = dir.appendingPathComponent("session.kxai").path
        let s = try RSXSession(password: Array("dummy-pass-123456".utf8), keymapPath: km)
        let blob = try s.seal3(Array("hello rsx".utf8), aad: Array("ctx".utf8))
        XCTAssertEqual(Array(blob.prefix(4)), Array("RSX3".utf8))
        XCTAssertEqual(try s.open3(blob, aad: Array("ctx".utf8)), Array("hello rsx".utf8))
        XCTAssertThrowsError(try s.open3(blob, aad: Array("other".utf8)))
        var bad = blob; bad[bad.count - 1] ^= 1
        XCTAssertThrowsError(try s.open3(bad, aad: Array("ctx".utf8)))
        s.close()
        XCTAssertThrowsError(try RSXSession(password: Array("wrong-pass-000000".utf8), keymapPath: km)) { e in
            XCTAssertEqual(e as? RSXError, .wrongPasswordOrTampered)
        }
    }

    func testBandedRoundTrip() throws {
        let km = TestEnv.tempDir().appendingPathComponent("session.kxai").path
        let s = try RSXSession(password: Array("dummy-pass-123456".utf8), keymapPath: km)
        let blob = try s.sealBanded(Array("banded".utf8))
        XCTAssertEqual(try s.openBanded(blob), Array("banded".utf8))
    }

    func testRatchetInOrderAndRejectsSkip() throws {
        let m = try RSX.random(32), salt = try RSX.random(16)
        let tx = try RSXRatchet(master: m, salt: salt), rx = try RSXRatchet(master: m, salt: salt)
        let f0 = try tx.seal(Array("zero".utf8)), f1 = try tx.seal(Array("one".utf8))
        XCTAssertEqual(f0.count, 37 + 4)
        XCTAssertThrowsError(try rx.open(f1)) { XCTAssertEqual($0 as? RSXError, .notRedSecret) }
        XCTAssertEqual(try rx.index(), 0)   // failed open does not advance
        XCTAssertEqual(try rx.open(f0), Array("zero".utf8))
        XCTAssertEqual(try rx.open(f1), Array("one".utf8))
    }
}

final class MessengerTests: XCTestCase {
    func testPairingSharesSecretsAndKeymap() throws {
        let p = try makePair()
        XCTAssertTrue(p.inviter == p.joiner, "pair secrets differ")
        XCTAssertEqual(p.inviter.masterBytes.count, 32)
        let c = try FullMessage.seal("from inviter", session: p.si)
        XCTAssertEqual(try FullMessage.open(c, session: p.sj), "from inviter")
        XCTAssertEqual(PairingBundle.safetyCode(bundle: p.bundle).count, 9)
    }

    func testPairingWrongPassphraseFailsAndCleansUp() throws {
        let a = TestEnv.tempDir().appendingPathComponent("session.kxai").path
        let b = TestEnv.tempDir().appendingPathComponent("session.kxai").path
        let created = try PairingBundle.create(passphrase: Array("correct horse battery".utf8), keymapPath: a, inviterName: "JF")
        XCTAssertThrowsError(try PairingBundle.accept(bundle: created.bundle, passphrase: Array("wrong horse battery".utf8), keymapPath: b))
        XCTAssertFalse(FileManager.default.fileExists(atPath: b))
    }

    func testLiteBothDirectionsOutOfOrderAndSelfRead() throws {
        let p = try makePair()
        let ia = LiteChannel(secrets: p.inviter, role: .inviter)
        let jb = LiteChannel(secrets: p.joiner, role: .joiner)
        var sa = LiteState(), sb = LiteState()
        let m0 = try ia.seal("hi 0", state: &sa)
        let m1 = try ia.seal("hi 1", state: &sa)
        let m2 = try ia.seal("hi 2", state: &sa)
        XCTAssertEqual(try jb.open(m2, state: &sb).text, "hi 2")    // skipped ahead
        XCTAssertEqual(try jb.open(m0, state: &sb).text, "hi 0")    // late arrival
        XCTAssertEqual(try jb.open(m1, state: &sb).text, "hi 1")
        XCTAssertEqual(sb.rxNext, 3)
        let r = try jb.seal("back", state: &sb)
        let opened = try ia.open(r, state: &sa)
        XCTAssertEqual(opened.text, "back"); XCTAssertFalse(opened.fromMe)
        let mine = try ia.open(m1, state: &sa)
        XCTAssertTrue(mine.fromMe); XCTAssertEqual(mine.text, "hi 1")
        var bad = m0; bad[bad.count - 2] ^= 0x40
        XCTAssertThrowsError(try jb.open(bad, state: &sb))
    }

    func testLiteTokenAndPortalLink() throws {
        let p = try makePair()
        var st = LiteState()
        let blob = try LiteChannel(secrets: p.inviter, role: .inviter).seal("portal", state: &st)
        let tag = LiteToken.tag(for: p.inviter)
        let tok = LiteToken.encode(blob: blob, tag: tag)
        XCTAssertTrue(tok.hasPrefix("RXR1."))
        let dec = LiteToken.decode("Red-SecretsXAI message:\n\(tok)\n")
        XCTAssertEqual(dec?.tag, tag); XCTAssertEqual(dec?.blob, blob)
        let link = PortalLink.lite(tok)
        XCTAssertLessThan(link.url.absoluteString.count, PortalLink.maxMessageURLLength)
        XCTAssertNil(link.url.query)   // nothing in the query; data only in the fragment
        XCTAssertEqual(PortalLink.parse(link.url), link)
        XCTAssertEqual(PortalLink.parse(URL(string: "https://rs.red-xai.com/pair")!), .pair)
        XCTAssertNil(PortalLink.parse(URL(string: "https://example.com/m#x")!))
        let big = String(repeating: "x", count: LiteChannel.maxPlaintextBytes)
        let bigBlob = try LiteChannel(secrets: p.inviter, role: .inviter).seal(big, state: &st)
        XCTAssertLessThan(PortalLink.lite(LiteToken.encode(blob: bigBlob, tag: tag)).url.absoluteString.count,
                          PortalLink.maxMessageURLLength)
        XCTAssertThrowsError(try LiteChannel(secrets: p.inviter, role: .inviter).seal(big + "x", state: &st))
    }

    func testRXAIContainerTokenRoundTrip() throws {
        let p = try makePair()
        let c = try RXAIContainer.parse(try FullMessage.seal("token", session: p.si))
        let again = try RXAIContainer.parseToken(c.textToken)
        XCTAssertEqual(again, c)
        XCTAssertEqual(c.flags, RXAIContainer.flagText)
    }
}

/// Uses JF's Python encoder (same bridge file the app embeds) and the C++ decoder in librsx.
final class QRInteropTests: XCTestCase {
    func testFullQRRoundTripPythonEncodeNativeDecode() throws {
        let p = try makePair()
        let png = try FullMessage.sealQR("meet at 9", session: p.si, encoder: HostPythonQREncoder())
        XCTAssertTrue(RedXQR.isPNG(png))
        XCTAssertEqual(try FullMessage.openQR(png, session: p.sj), "meet at 9")
        var damaged = png; damaged.removeLast(5000)
        XCTAssertThrowsError(try FullMessage.openQR(damaged, session: p.sj))
    }

    /// Swift-sealed Full message opens with JF's Python SDK (port mode), and the reverse.
    func testFullContainerInteropWithPythonSDK() throws {
        let port = TestEnv.tempDir().appendingPathComponent(".red-xai-port")
        try FileManager.default.createDirectory(at: port, withIntermediateDirectories: true)
        let km = port.appendingPathComponent("session.kxai").path
        let pass = "dummy-pass-123456"
        let s = try RSXSession(password: Array(pass.utf8), keymapPath: km)
        let token = try RXAIContainer.parse(try FullMessage.seal("swift to python", session: s)).textToken
        let script = TestEnv.root.appendingPathComponent("Tests/interop/py_port_text.py").path
        let out = try TestEnv.runPython([script, "decrypt", port.path, pass], stdin: Data(token.utf8))
        XCTAssertEqual(String(data: out, encoding: .utf8), "swift to python")
        let pyTok = try TestEnv.runPython([script, "encrypt", port.path, pass], stdin: Data("python to swift".utf8))
        let c = try RXAIContainer.parseToken(String(data: pyTok, encoding: .utf8)!)
        XCTAssertEqual(try FullMessage.open(c.bytes, session: s), "python to swift")
        // PNG made by Python's own encrypt path opens natively too
        let png = try HostPythonQREncoder().encodeQR(c.bytes)
        XCTAssertEqual(try FullMessage.openQR(png, session: s), "python to swift")
    }
}

final class RevealSessionTests: XCTestCase {
    func make() -> (RevealSession, FakeCapture, FakeTicker) {
        let c = FakeCapture(), t = FakeTicker()
        return (RevealSession(capture: c, ticker: t, seconds: 8), c, t)
    }

    func assertIdleAndQuiet(_ r: RevealSession, _ c: FakeCapture, _ t: FakeTicker, file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertEqual(r.phase, .idle, file: file, line: line)
        XCTAssertNil(r.content, file: file, line: line)
        XCTAssertEqual(r.activeObservers, 0, file: file, line: line)
        XCTAssertEqual(r.activeTimers, 0, file: file, line: line)
        XCTAssertEqual(c.started, c.stopped, file: file, line: line)
        XCTAssertNil(c.change, file: file, line: line); XCTAssertNil(t.tick, file: file, line: line)
    }

    func testRefusesWhileCapturedWithoutDecrypting() {
        let (r, c, t) = make()
        c.isCaptured = true
        var decrypted = false
        r.begin { decrypted = true; return .text("secret") }
        XCTAssertFalse(decrypted)
        XCTAssertEqual(r.lastEnd, .captureActive)
        assertIdleAndQuiet(r, c, t)
    }

    func testTimerRevealThenIdle() {
        let (r, c, t) = make()
        r.begin { .text("secret") }
        XCTAssertEqual(r.phase, .revealing(secondsLeft: 8))
        XCTAssertEqual(r.content, .text("secret"))
        t.fire(7); XCTAssertEqual(r.phase, .revealing(secondsLeft: 1))
        t.fire(); XCTAssertEqual(r.lastEnd, .timerFinished)
        assertIdleAndQuiet(r, c, t)
        t.fire(5); c.flip(true)   // late callbacks after teardown do nothing
        XCTAssertEqual(r.phase, .idle)
    }

    func testCaptureStartsMidReveal() {
        let (r, c, t) = make()
        r.begin { .text("secret") }
        c.flip(true)
        XCTAssertEqual(r.lastEnd, .captureActive)
        assertIdleAndQuiet(r, c, t)
    }

    func testCaptureStartsDuringDecryptIsCaughtBeforeShowing() {
        let (r, c, t) = make()
        r.begin { c.isCaptured = true; return .text("secret") }   // flips without notification
        XCTAssertEqual(r.lastEnd, .captureActive)
        XCTAssertEqual(t.started, 0)
        assertIdleAndQuiet(r, c, t)
    }

    func testScreenshotBackgroundAndLeaveScreen() {
        for trigger in 0..<3 {
            let (r, c, t) = make()
            r.begin { .image([1, 2, 3]) }
            switch trigger {
            case 0: c.shot?(); XCTAssertEqual(r.lastEnd, .screenshotTaken)
            case 1: r.appWillResignActive(); XCTAssertEqual(r.lastEnd, .backgrounded)
            default: r.viewLeftScreen(); XCTAssertEqual(r.lastEnd, .leftScreen)
            }
            assertIdleAndQuiet(r, c, t)
        }
    }

    func testNeedsNewTapAndDecryptErrorsEndCleanly() {
        let (r, c, t) = make()
        r.begin { throw RSXError.wrongPasswordOrTampered }
        if case .failed? = r.lastEnd {} else { XCTFail("expected failure") }
        assertIdleAndQuiet(r, c, t)
        var calls = 0
        r.begin { calls += 1; return .text("a") }
        r.begin { calls += 1; return .text("b") }   // ignored while revealing
        XCTAssertEqual(calls, 1)
        r.close()
        assertIdleAndQuiet(r, c, t)
    }
}
