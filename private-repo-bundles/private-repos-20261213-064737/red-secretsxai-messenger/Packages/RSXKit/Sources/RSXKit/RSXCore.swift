// Thin Swift wrapper over JF's librsx C ABI (rsx.h). No cryptographic algorithm is implemented in
// Swift: every seal/open/derive/random call goes straight into librsx.
import CRsx

public enum RSXError: Error, Equatable, CustomStringConvertible {
    case wrongPasswordOrTampered   // RSX_E_AUTH
    case notRedSecret              // RSX_E_FORMAT (also: replayed / out-of-window ratchet blob)
    case badParameter              // RSX_E_PARAM
    case outOfMemory               // RSX_E_NOMEM
    case io                        // RSX_E_IO
    case outOfRange                // RSX_E_RANGE
    case randomFailed              // RSX_E_RNG
    case limit                     // RSX_E_LIMIT
    case exists                    // RSX_E_EXISTS
    case unsupported               // RSX_E_UNSUPPORTED
    case imageUnreadable           // RSX_E_ECC / RSXI_* decode failures
    case native(Int32)
    case cancelled                 // RSX_E_CANCELLED
    case invalid(String)

    public static func from(_ rc: Int32) -> RSXError {
        switch rc {
        case -1: return .wrongPasswordOrTampered
        case -2: return .notRedSecret
        case -3: return .badParameter
        case -4: return .outOfMemory
        case -5: return .io
        case -6: return .outOfRange
        case -7: return .randomFailed
        case -8: return .limit
        case -9: return .cancelled
        case -12: return .exists
        case -15: return .unsupported
        case -11, -101, -103, -104: return .imageUnreadable
        default: return .native(rc)
        }
    }

    public var description: String {
        switch self {
        case .wrongPasswordOrTampered: return "Wrong passphrase, or the message was changed."
        case .notRedSecret: return "This isn't a Red-SecretsXAI message for this chat."
        case .imageUnreadable: return "The QR image couldn't be read. Send it again as the original image."
        case .outOfMemory: return "Not enough memory on this device for that step."
        case .cancelled: return "Stopped."
        case .exists: return "That file already exists."
        case .invalid(let s): return s
        default: return "Encryption error (\(self))."
        }
    }
}

@inline(__always) func rsxCheck(_ rc: Int32) throws {
    if rc != 0 { throw RSXError.from(rc) }
}

/// Bytes handed back by librsx (allocated by the library, released with rsx_free).
@inline(__always) func takeRSXBuffer(_ ptr: UnsafeMutablePointer<UInt8>?, _ len: Int, wipe: Bool) -> [UInt8] {
    guard let ptr = ptr else { return [] }
    let out = Array(UnsafeBufferPointer(start: ptr, count: len))
    if wipe { rsx_wipe(ptr, len) }
    rsx_free(ptr)
    return out
}

public enum RSX {
    /// librsx ABI version (2 for the frozen v2 ABI).
    public static var abiVersion: UInt32 { rsx_abi_version() }

    /// OS-entropy random bytes, via rsx_random.
    public static func random(_ count: Int) throws -> [UInt8] {
        var out = [UInt8](repeating: 0, count: count)
        try rsxCheck(out.withUnsafeMutableBytes { rsx_random($0.baseAddress, count) })
        return out
    }

    /// Zero a buffer through rsx_wipe (best effort; Swift may hold other copies).
    public static func wipe(_ bytes: inout [UInt8]) {
        let n = bytes.count
        bytes.withUnsafeMutableBytes { rsx_wipe($0.baseAddress, n) }
        bytes.removeAll(keepingCapacity: false)
    }

    public static func sha256(_ msg: [UInt8]) -> [UInt8] {
        var out = [UInt8](repeating: 0, count: 32)
        msg.withUnsafeBufferPointer { m in rsx_sha256(m.baseAddress, m.count, &out) }
        return out
    }

    public static func hkdfSHA256(ikm: [UInt8], salt: [UInt8], info: [UInt8], length: Int) throws -> [UInt8] {
        var out = [UInt8](repeating: 0, count: length)
        let rc = ikm.withUnsafeBufferPointer { i in
            salt.withUnsafeBufferPointer { s in
                info.withUnsafeBufferPointer { f in
                    rsx_hkdf_sha256(i.baseAddress, i.count, s.baseAddress, s.count, f.baseAddress, f.count, &out, length)
                }
            }
        }
        try rsxCheck(rc)
        return out
    }
}
