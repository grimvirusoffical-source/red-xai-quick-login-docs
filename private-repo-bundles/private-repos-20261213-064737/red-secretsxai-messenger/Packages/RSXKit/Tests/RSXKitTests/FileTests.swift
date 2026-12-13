import XCTest
@testable import RSXKit

final class FileTests: XCTestCase {
    func makeTree(_ root: URL) throws -> [String: Data] {
        let fm = FileManager.default
        var files: [String: Data] = [:]
        let album = root.appendingPathComponent("Trip", isDirectory: true)
        try fm.createDirectory(at: album.appendingPathComponent("clips"), withIntermediateDirectories: true)
        let video = Data(try RSX.random(3 * 1024 * 1024 + 17))          // incompressible "video"
        let notes = Data(String(repeating: "meet at 9. ", count: 5000).utf8)
        let empty = Data()
        try video.write(to: album.appendingPathComponent("clips/IMG_0001.MOV"))
        try notes.write(to: album.appendingPathComponent("notes.txt"))
        try empty.write(to: album.appendingPathComponent("empty.bin"))
        files["Trip/clips/IMG_0001.MOV"] = video; files["Trip/notes.txt"] = notes; files["Trip/empty.bin"] = empty
        return files
    }

    func check(_ files: [String: Data], under base: URL, file: StaticString = #filePath, line: UInt = #line) {
        for (rel, data) in files {
            XCTAssertEqual(try? Data(contentsOf: base.appendingPathComponent(rel)), data, rel, file: file, line: line)
        }
    }

    func testFolderAndFileRoundTripWithPreview() throws {
        let p = try makePair()
        let work = TestEnv.tempDir(), src = TestEnv.tempDir()
        let files = try makeTree(src)
        let single = src.appendingPathComponent("song.m4a")
        let audio = Data(try RSX.random(200_000)); try audio.write(to: single)

        let sealed = try FilePackage.seal([src.appendingPathComponent("Trip"), single], session: p.si, workDir: work, name: "stuff")
        XCTAssertEqual(sealed.pathExtension, FilePackage.fileExtension)
        let head = try FileHandle(forReadingFrom: sealed).read(upToCount: 4)
        XCTAssertEqual(head.map { Array($0) }, Array("RSX3".utf8))

        let list = try p.sj.previewArchive(sealed)
        XCTAssertTrue(list.contains { $0.path.hasSuffix("Trip/clips/IMG_0001.MOV") && $0.size == UInt64(files["Trip/clips/IMG_0001.MOV"]!.count) })

        let top = try FilePackage.open(sealed, session: p.sj, workDir: work)
        XCTAssertEqual(top.map(\.lastPathComponent), ["Trip", "song.m4a"])
        check(files, under: top[0].deletingLastPathComponent())
        XCTAssertEqual(try Data(contentsOf: top[1]), audio)
    }

    func testWrongChatAndTamperFail() throws {
        let p = try makePair(), other = try makePair()
        let work = TestEnv.tempDir(), f = TestEnv.tempDir().appendingPathComponent("a.pdf")
        try Data(try RSX.random(50_000)).write(to: f)
        let sealed = try FilePackage.seal([f], session: p.si, workDir: work)
        XCTAssertThrowsError(try FilePackage.open(sealed, session: other.sj, workDir: work))
        var bytes = try Data(contentsOf: sealed); bytes[bytes.count / 2] ^= 0x40
        let bad = work.appendingPathComponent("bad.Red_SecretXAI"); try bytes.write(to: bad)
        XCTAssertThrowsError(try FilePackage.open(bad, session: p.sj, workDir: work))
        let leftovers = try FileManager.default.contentsOfDirectory(atPath: work.path).filter { $0.hasPrefix("open-") }
        XCTAssertEqual(leftovers, [])
    }

    func testCancelStopsAndRemovesPartial() throws {
        let p = try makePair()
        let work = TestEnv.tempDir(), f = TestEnv.tempDir().appendingPathComponent("big.mov")
        try Data(try RSX.random(8 * 1024 * 1024)).write(to: f)
        let c = RSXCancel(); c.cancel()
        XCTAssertThrowsError(try FilePackage.seal([f], session: p.si, workDir: work, cancel: c)) { e in
            XCTAssertEqual(e as? RSXError, .cancelled)
        }
        let outs = try FileManager.default.contentsOfDirectory(atPath: work.path).filter { $0.contains("Red_SecretXAI") }
        XCTAssertEqual(outs, [])
    }

    /// Swift-sealed folder opens with JF's Python SDK decrypt_folder, and the reverse.
    func testFolderInteropWithPythonSDK() throws {
        let port = TestEnv.tempDir().appendingPathComponent(".red-xai-port")
        try FileManager.default.createDirectory(at: port, withIntermediateDirectories: true)
        let pass = "dummy-pass-123456"
        let s = try RSXSession(password: Array(pass.utf8), keymapPath: port.appendingPathComponent("session.kxai").path)
        let work = TestEnv.tempDir(), src = TestEnv.tempDir()
        let files = try makeTree(src)
        let script = TestEnv.root.appendingPathComponent("Tests/interop/py_port_folder.py").path

        let sealed = try FilePackage.seal([src.appendingPathComponent("Trip")], session: s, workDir: work)
        let pyOut = TestEnv.tempDir().appendingPathComponent("out")
        try TestEnv.runPython([script, "decrypt", port.path, pass, sealed.path, pyOut.path])
        check(files, under: pyOut)   // rsx archives the folder's contents

        let pySealed = TestEnv.tempDir().appendingPathComponent("py.Red_SecretXAI")
        try TestEnv.runPython([script, "encrypt", port.path, pass, src.appendingPathComponent("Trip").path, pySealed.path])
        let base = TestEnv.tempDir()
        try s.decryptFolder(pySealed, into: base)
        let found = FileManager.default.enumerator(atPath: base.path)?.allObjects as? [String] ?? []
        let notes = found.first { $0.hasSuffix("notes.txt") }
        XCTAssertNotNil(notes)
        if let notes { XCTAssertEqual(try Data(contentsOf: base.appendingPathComponent(notes)), files["Trip/notes.txt"]) }
    }

    func testPlanPicksCarrierAndCountsImages() {
        XCTAssertEqual(FilePackage.plan(sealedBytes: 9_000).carrier, .qr)
        XCTAssertEqual(FilePackage.plan(sealedBytes: 9_000).totalImages, 1)
        let mid = FilePackage.plan(sealedBytes: 40_000)            // k=3 -> n=4
        XCTAssertEqual(mid.sourceImages, 3); XCTAssertEqual(mid.totalImages, 4); XCTAssertEqual(mid.carrier, .qr)
        let big = FilePackage.plan(sealedBytes: 300_000)
        XCTAssertEqual(big.carrier, .file); XCTAssertTrue(big.qrAllowed)
        XCTAssertEqual(FilePackage.plan(sealedBytes: 300_000, override: .qr).carrier, .qr)
        let huge = FilePackage.plan(sealedBytes: 50_000_000, override: .qr)
        XCTAssertEqual(huge.carrier, .file); XCTAssertFalse(huge.qrAllowed)
        XCTAssertEqual(FilePackage.plan(sealedBytes: 9_000, override: .file).carrier, .file)
    }

    /// Multi-image red-X QR set (JF's fountain code): seal, split into PNGs, lose one, rebuild, open.
    func testMultiImageQRSetSurvivesALostImage() throws {
        let p = try makePair()
        let work = TestEnv.tempDir(), f = TestEnv.tempDir().appendingPathComponent("photo.heic")
        let photo = Data(try RSX.random(38_000)); try photo.write(to: f)
        let sealed = try FilePackage.seal([f], session: p.si, workDir: work)
        let pngs = try FilePackage.makeQRs(sealedFile: sealed, encoder: HostPythonQRSet(), outDir: work.appendingPathComponent("qr"))
        let plan = FilePackage.plan(sealedBytes: try Data(contentsOf: sealed).count)
        XCTAssertEqual(pngs.count, plan.totalImages); XCTAssertGreaterThan(pngs.count, 2)
        var some = pngs; some.remove(at: 1)                           // one image never arrived
        let rebuilt = try FilePackage.archiveFromQRs(Array(some.reversed()), decoder: HostPythonQRSet(), workDir: work)
        let top = try FilePackage.open(rebuilt, session: p.sj, workDir: work)
        XCTAssertEqual(try Data(contentsOf: top[0]), photo)
        XCTAssertThrowsError(try FilePackage.archiveFromQRs([pngs[0]], decoder: HostPythonQRSet(), workDir: work))
    }

    func testSingleImageQRForSmallFile() throws {
        let p = try makePair()
        let work = TestEnv.tempDir(), f = TestEnv.tempDir().appendingPathComponent("memo.txt")
        try Data("short secret file".utf8).write(to: f)
        let sealed = try FilePackage.seal([f], session: p.si, workDir: work)
        let pngs = try FilePackage.makeQRs(sealedFile: sealed, encoder: HostPythonQRSet(), outDir: work.appendingPathComponent("qr"))
        XCTAssertEqual(pngs.count, 1)
        let rebuilt = try FilePackage.archiveFromQRs(pngs, decoder: nil, workDir: work)   // no Python needed (drawer case)
        XCTAssertEqual(try Data(contentsOf: try FilePackage.open(rebuilt, session: p.sj, workDir: work)[0]), Data("short secret file".utf8))
    }
}
