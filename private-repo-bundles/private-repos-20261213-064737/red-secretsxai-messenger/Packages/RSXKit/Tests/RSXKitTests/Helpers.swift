import Foundation
@testable import RSXKit

enum TestEnv {
    static let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    static var python: String { ProcessInfo.processInfo.environment["RSXM_PYTHON"] ?? "/usr/bin/python3" }

    static func tempDir() -> URL {
        let d = FileManager.default.temporaryDirectory.appendingPathComponent("rsxm-\(UUID().uuidString)")
        try! FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        return d
    }

    /// Runs a Python script with JF's package on the path. Returns stdout.
    @discardableResult
    static func runPython(_ args: [String], stdin: Data = Data(), env extra: [String: String] = [:]) throws -> Data {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: python)
        p.arguments = args
        var env = ProcessInfo.processInfo.environment
        env["PYTHONPATH"] = root.appendingPathComponent("Python/app_packages").path + ":" +
            root.appendingPathComponent("Python/bridge").path + ":" + (env["RSXM_RSX_SRC"] ?? "")
        env["PYTHONDONTWRITEBYTECODE"] = "1"
        for (k, v) in extra { env[k] = v }
        p.environment = env
        let inP = Pipe(), outP = Pipe(), errP = Pipe()
        p.standardInput = inP; p.standardOutput = outP; p.standardError = errP
        try p.run()
        inP.fileHandleForWriting.write(stdin); try inP.fileHandleForWriting.close()
        let out = outP.fileHandleForReading.readDataToEndOfFile()
        let err = errP.fileHandleForReading.readDataToEndOfFile()
        p.waitUntilExit()
        if p.terminationStatus != 0 {
            throw RSXError.invalid("python failed: " + (String(data: err, encoding: .utf8) ?? ""))
        }
        return out
    }
}

/// Test encoder: same bridge module the app embeds, run by a host Python.
final class HostPythonQREncoder: RedXQREncoding {
    func encodeQR(_ sealed: [UInt8]) throws -> [UInt8] {
        let bridge = TestEnv.root.appendingPathComponent("Python/bridge/rsx_qr_bridge.py").path
        return Array(try TestEnv.runPython([bridge], stdin: Data(sealed)))
    }
}

final class FakeCapture: CaptureMonitoring {
    var isCaptured = false
    var started = 0, stopped = 0
    var change: ((Bool) -> Void)?
    var shot: (() -> Void)?
    func start(onChange: @escaping (Bool) -> Void, onScreenshot: @escaping () -> Void) {
        started += 1; change = onChange; shot = onScreenshot
    }
    func stop() { stopped += 1; change = nil; shot = nil }
    func flip(_ v: Bool) { isCaptured = v; change?(v) }
}

final class FakeTicker: RevealTicker {
    var tick: (() -> Void)?
    var started = 0, stopped = 0
    func start(every seconds: TimeInterval, _ tick: @escaping () -> Void) { started += 1; self.tick = tick }
    func stop() { stopped += 1; tick = nil }
    func fire(_ n: Int = 1) { for _ in 0..<n { tick?() } }
}

/// Test multi-image encoder: the same bridge calls the app makes, via a host Python.
final class HostPythonQRSet: RedXQRSetEncoding {
    private func call(_ name: String, _ req: [String: Any]) throws -> [String: Any] {
        let bridge = TestEnv.root.appendingPathComponent("Python/bridge/rsx_qr_bridge.py").path
        let out = try TestEnv.runPython([bridge, "call", name], stdin: try JSONSerialization.data(withJSONObject: req))
        return (try JSONSerialization.jsonObject(with: out) as? [String: Any]) ?? [:]
    }
    func encodeQRSet(sealedFile: URL, k: Int, n: Int, outDir: URL) throws -> [URL] {
        let r = try call("encode_qr_set", ["sealed": sealedFile.path, "k": k, "n": n, "out_dir": outDir.path])
        return ((r["pngs"] as? [String]) ?? []).map { URL(fileURLWithPath: $0) }
    }
    func unpackChunks(chunkFiles: [URL], outFile: URL) throws {
        _ = try call("unpack_chunks", ["chunks": chunkFiles.map(\.path), "out": outFile.path])
    }
}
