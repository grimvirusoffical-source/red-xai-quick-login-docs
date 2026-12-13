import Foundation
import RSXKit

/// Runs JF's unmodified Python red-X QR encoder (redsecretsxai._image.encode_image) in the embedded
/// interpreter. It only receives sealed bytes. All calls are serialised on one queue.
final class EmbeddedPythonQREncoder: RedXQREncoding, RedXQRSetEncoding {
    static let shared = EmbeddedPythonQREncoder()
    private let queue = DispatchQueue(label: "com.redxai.secretsxai.python", qos: .userInitiated)
    private var started = false
    private(set) var versions = ""

    private func startIfNeeded() throws {
        if started { return }
        guard let res = Bundle.main.resourcePath else { throw RSXError.invalid("App bundle is incomplete.") }
        let home = res + "/python"
        let lib = home + "/lib"
        let ver = (try? FileManager.default.contentsOfDirectory(atPath: lib))?.first { $0.hasPrefix("python3.") } ?? "python3.14"
        let paths = [res + "/app", "\(lib)/\(ver)", "\(lib)/\(ver)/lib-dynload", "\(lib)/\(ver)/site-packages"]
        var err = [CChar](repeating: 0, count: 1024)
        let cPaths = paths.map { strdup($0) }
        defer { cPaths.forEach { free($0) } }
        let cConst: [UnsafePointer<CChar>?] = cPaths.map { UnsafePointer($0) }
        let rc = cConst.withUnsafeBufferPointer { buf in
            rsxm_py_init(home, buf.baseAddress, Int32(paths.count), &err, err.count)
        }
        guard rc == 0 else { throw RSXError.invalid("QR engine failed to start: " + String(cString: err)) }
        var v = [CChar](repeating: 0, count: 256)
        _ = rsxm_py_warm_up(&v, v.count)
        versions = String(cString: v)
        started = true
    }

    /// Optional: start Python early (first start takes about a second).
    func prepare() { queue.async { try? self.startIfNeeded() } }

    func encodeQR(_ sealed: [UInt8]) throws -> [UInt8] {
        try queue.sync {
            try startIfNeeded()
            var out: UnsafeMutablePointer<UInt8>? = nil
            var len = 0
            var err = [CChar](repeating: 0, count: 1024)
            let rc = sealed.withUnsafeBufferPointer { rsxm_py_encode_qr($0.baseAddress, $0.count, &out, &len, &err, err.count) }
            guard rc == 0, let p = out else { throw RSXError.invalid("Couldn't make the QR: " + String(cString: err)) }
            defer { rsxm_py_free(p) }
            return Array(UnsafeBufferPointer(start: p, count: len))
        }
    }

    private func call(_ name: String, _ req: [String: Any]) throws -> [String: Any] {
        let json = String(decoding: try JSONSerialization.data(withJSONObject: req), as: UTF8.self)
        return try queue.sync {
            try startIfNeeded()
            var out: UnsafeMutablePointer<CChar>? = nil
            var err = [CChar](repeating: 0, count: 1024)
            let rc = rsxm_py_call_json(name, json, &out, &err, err.count)
            guard rc == 0, let p = out else { throw RSXError.invalid("QR engine: " + String(cString: err)) }
            defer { rsxm_py_free(p) }
            let d = Data(String(cString: p).utf8)
            return (try JSONSerialization.jsonObject(with: d) as? [String: Any]) ?? [:]
        }
    }

    /// JF's fountain_encode.pack + encode_image, one PNG file at a time.
    func encodeQRSet(sealedFile: URL, k: Int, n: Int, outDir: URL) throws -> [URL] {
        let r = try call("encode_qr_set", ["sealed": sealedFile.path, "k": k, "n": n, "out_dir": outDir.path])
        return ((r["pngs"] as? [String]) ?? []).map { URL(fileURLWithPath: $0) }
    }

    /// JF's fountain_encode.unpack over chunk files already decoded by librsx.
    func unpackChunks(chunkFiles: [URL], outFile: URL) throws {
        _ = try call("unpack_chunks", ["chunks": chunkFiles.map(\.path), "out": outFile.path])
    }
}
