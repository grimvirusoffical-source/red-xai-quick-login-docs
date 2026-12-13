// Rotten Apple in-app SDK for Swift (macOS 12+; also builds on Linux). Tested on Linux with Swift 6.0.3
// against the launcher Host (launcher/swift_sdk_test.go); not yet run on a Mac.
// Newline-delimited JSON-RPC 2.0 over the Unix socket in RA_LAUNCHER_SOCK; ra.hello with
// RA_LAUNCH_TOKEN first.
import Foundation
#if canImport(Darwin)
import Darwin
#else
import Glibc
#endif

public enum LauncherErrorCode: Int {
    case notDeclared = -32001, badToken = -32002, forbidden = -32003, notImplemented = -32004
    case rate = -32005, notAvailable = -32006, refused = -32007
}

public struct LauncherError: Error, CustomStringConvertible {
    public let code: Int
    public let message: String
    public var description: String { "launcher error \(code): \(message)" }
}

public enum RASDKError: Error { case notLaunched, socket(Int32), closed, badReply }

public final class Launcher {
    private let fd: Int32
    private let queue = DispatchQueue(label: "rottenapple.sdk.reader")
    private let lock = NSLock()
    private var next = 0
    private var pending: [String: (Result<Any, Error>) -> Void] = [:]
    public private(set) var hello: [String: Any] = [:]
    /// Pushed events (method, params). Called on the reader queue.
    public var onEvent: ((String, Any?) -> Void)?

    public static func connect() async throws -> Launcher {
        let env = ProcessInfo.processInfo.environment
        guard let sock = env["RA_LAUNCHER_SOCK"], let tok = env["RA_LAUNCH_TOKEN"], !sock.isEmpty, !tok.isEmpty else {
            throw RASDKError.notLaunched
        }
        return try await dial(path: sock, token: tok)
    }

    public static func dial(path: String, token: String) async throws -> Launcher {
        let l = try Launcher(path: path)
        do {
            l.hello = (try await l.call("ra.hello", ["token": token]) as? [String: Any]) ?? [:]
        } catch {
            l.close()
            throw error
        }
        return l
    }

    private init(path: String) throws {
        #if canImport(Darwin)
        fd = socket(AF_UNIX, SOCK_STREAM, 0)
        #else
        fd = socket(AF_UNIX, Int32(SOCK_STREAM.rawValue), 0)
        #endif
        if fd < 0 { throw RASDKError.socket(errno) }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        let cap = MemoryLayout.size(ofValue: addr.sun_path)
        guard bytes.count < cap else { Darwin_close(fd); throw RASDKError.socket(ENAMETOOLONG) }
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in bytes.enumerated() { buf[i] = b }
            buf[bytes.count] = 0
        }
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Foundation.connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        if rc != 0 { let e = errno; Darwin_close(fd); throw RASDKError.socket(e) }
        queue.async { [weak self] in self?.readLoop() }
    }

    private func readLoop() {
        var buf = Data()
        var chunk = [UInt8](repeating: 0, count: 8192)
        while true {
            let n = read(fd, &chunk, chunk.count)
            if n <= 0 { break }
            buf.append(contentsOf: chunk[0..<n])
            if buf.count > 4 << 20 { break }
            while let nl = buf.firstIndex(of: 0x0A) {
                let line = buf[buf.startIndex..<nl]
                buf.removeSubrange(buf.startIndex...nl)
                guard !line.isEmpty, let m = try? JSONSerialization.jsonObject(with: line) as? [String: Any] else { continue }
                guard let idAny = m["id"], !(idAny is NSNull) else {
                    onEvent?(m["method"] as? String ?? "", m["params"])
                    continue
                }
                let id = "\(idAny)"
                lock.lock()
                let cb = pending.removeValue(forKey: id)
                lock.unlock()
                if let err = m["error"] as? [String: Any] {
                    cb?(.failure(LauncherError(code: err["code"] as? Int ?? 0, message: err["message"] as? String ?? "")))
                } else {
                    cb?(.success(m["result"] ?? NSNull()))
                }
            }
        }
        lock.lock()
        let all = pending
        pending.removeAll()
        lock.unlock()
        for (_, cb) in all { cb(.failure(RASDKError.closed)) }
    }

    @discardableResult
    public func call(_ method: String, _ params: Any? = nil) async throws -> Any {
        let id = nextID()
        var msg: [String: Any] = ["jsonrpc": "2.0", "id": id, "method": method]
        if let p = params { msg["params"] = p }
        var data = try JSONSerialization.data(withJSONObject: msg)
        data.append(0x0A)
        return try await withCheckedThrowingContinuation { cont in
            lock.lock()
            pending[id] = { cont.resume(with: $0) }
            lock.unlock()
            let ok = data.withUnsafeBytes { raw -> Bool in
                var off = 0
                while off < raw.count {
                    let w = write(fd, raw.baseAddress! + off, raw.count - off)
                    if w <= 0 { return false }
                    off += w
                }
                return true
            }
            if !ok {
                lock.lock()
                let cb = pending.removeValue(forKey: id)
                lock.unlock()
                cb?(.failure(RASDKError.closed))
            }
        }
    }

    private func nextID() -> String {
        lock.lock()
        defer { lock.unlock() }
        next += 1
        return String(next)
    }

    public func close() { shutdown(fd, Int32(SHUT_RDWR)); Darwin_close(fd) }

    // settings / listing / license / updates
    public func setting(_ id: String) async throws -> String? { (try await call("settings.get", ["id": id]) as? [String: Any])?["value"] as? String }
    public func setSetting(_ id: String, _ value: String) async throws { try await call("settings.set", ["id": id, "value": value]) }
    public func listing() async throws -> [String: Any] { (try await call("store.listing") as? [String: Any]) ?? [:] }
    public func licensed() async throws -> Bool { ((try await call("license.check") as? [String: Any])?["licensed"] as? Bool) ?? false }
    // crash / analytics (off until the person allows them)
    public func crash(_ exception: String, _ message: String, stack: [String] = []) async throws {
        try await call("crash.report", ["exception": exception, "message": message, "stack": stack])
    }
    public func event(_ name: String, _ props: [String: Any] = [:]) async throws { try await call("analytics.event", ["name": name, "props": props]) }
    // notifications (off by default)
    public func requestNotifications() async throws -> Bool { ((try await call("notifications.request") as? [String: Any])?["granted"] as? Bool) ?? false }
    public func notify(id: String, title: String, body: String, atMs: Int64 = 0) async throws {
        try await call("notifications.schedule", ["id": id, "title": title, "body": body, "atMs": atMs])
    }
    // data link / Core Pay / Core Players
    public func dataGet(_ key: String) async throws -> Any { try await call("data.get", ["key": key]) }
    public func dataPut(_ key: String, _ value: String) async throws { try await call("data.put", ["key": key, "value": value]) }
    public func purchase(_ product: String) async throws -> Any { try await call("pay.purchase", ["product": product]) }
    public func player() async throws -> Any { try await call("coreplayers.profile") }
}

@inline(__always) private func Darwin_close(_ fd: Int32) {
    #if canImport(Darwin)
    _ = Darwin.close(fd)
    #else
    _ = Glibc.close(fd)
    #endif
}
