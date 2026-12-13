import Foundation

/// Lite = rsx ratchet (RSXR2) text messages, two chains per pair. "Per-message keys" (see RSXRatchet).
public struct LiteState: Codable, Equatable {
    public var txNext: UInt64 = 0
    public var rxNext: UInt64 = 0
    public init() {}
}

public struct LiteOpened: Equatable {
    public var text: String
    public var fromMe: Bool
    public var index: UInt64
}

public final class LiteChannel {
    public static let window: UInt64 = 256
    public static let maxPlaintextBytes = 3000   // fits the 5,000-char MSMessage URL limit after framing

    let master: [UInt8]
    let txSalt: [UInt8]
    let rxSalt: [UInt8]
    let aad: [UInt8]

    public init(secrets: PairSecrets, role: PairRole) {
        master = secrets.masterBytes
        txSalt = role == .inviter ? secrets.saltIJ : secrets.saltJI
        rxSalt = role == .inviter ? secrets.saltJI : secrets.saltIJ
        aad = Array("RSXM-LITE1".utf8) + secrets.pairIDBytes
    }

    public func seal(_ text: String, state: inout LiteState) throws -> [UInt8] {
        var pt = Array(text.utf8)
        defer { RSX.wipe(&pt) }
        guard pt.count <= LiteChannel.maxPlaintextBytes else {
            throw RSXError.invalid("Lite messages are limited to \(LiteChannel.maxPlaintextBytes) bytes. Use Full QR for longer text.")
        }
        let r = try RSXRatchet(master: master, salt: txSalt)
        try r.advance(to: state.txNext)
        let blob = try r.seal(pt, aad: aad)
        state.txNext += 1
        return blob
    }

    /// Tries the incoming chain around rxNext (late or out-of-order messages), then our own sent chain
    /// (so the sender can re-read what they sent). One fresh chain per range; a non-matching open leaves
    /// librsx state untouched, so the chain is stepped forward one index at a time.
    public func open(_ blob: [UInt8], state: inout LiteState) throws -> LiteOpened {
        let rxStart = state.rxNext > LiteChannel.window ? state.rxNext - LiteChannel.window : 0
        if let (pt, i) = try scan(salt: rxSalt, from: rxStart, to: state.rxNext + LiteChannel.window, blob: blob) {
            if i >= state.rxNext { state.rxNext = i + 1 }
            return LiteOpened(text: try utf8(pt), fromMe: false, index: i)
        }
        if state.txNext > 0 {
            let txStart = state.txNext > LiteChannel.window ? state.txNext - LiteChannel.window : 0
            if let (pt, i) = try scan(salt: txSalt, from: txStart, to: state.txNext, blob: blob) {
                return LiteOpened(text: try utf8(pt), fromMe: true, index: i)
            }
        }
        throw RSXError.notRedSecret
    }

    private func utf8(_ b: [UInt8]) throws -> String {
        var b = b
        defer { RSX.wipe(&b) }
        guard let s = String(bytes: b, encoding: .utf8) else { throw RSXError.notRedSecret }
        return s
    }

    private func scan(salt: [UInt8], from: UInt64, to: UInt64, blob: [UInt8]) throws -> ([UInt8], UInt64)? {
        let r = try RSXRatchet(master: master, salt: salt)
        try r.advance(to: from)
        var i = from
        while i < to {
            do {
                let pt = try r.open(blob, aad: aad)
                return (pt, i)
            } catch RSXError.notRedSecret {
                try r.skip(); i += 1
            } catch RSXError.wrongPasswordOrTampered {
                return nil   // right index, wrong key or edited blob
            }
        }
        return nil
    }
}

/// Text framing for Lite blobs (SMS and the MSMessage URL). Framing only; no crypto.
///   RXR1.<tag>.<base64url blob>   tag = first 4 bytes of SHA-256(pairID), hex (routes to the right chat)
public enum LiteToken {
    public static let prefix = "RXR1."

    public static func tag(for secrets: PairSecrets) -> String {
        Hex.encode(Array(RSX.sha256(Array("RSXM tag".utf8) + secrets.pairIDBytes).prefix(4)))
    }

    public static func encode(blob: [UInt8], tag: String) -> String { "\(prefix)\(tag).\(Base64URL.encode(blob))" }

    public static func decode(_ s: String) -> (tag: String, blob: [UInt8])? {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let r = t.range(of: prefix) else { return nil }
        let body = t[r.upperBound...].split(whereSeparator: { $0.isWhitespace }).first.map(String.init) ?? ""
        let parts = body.split(separator: ".", maxSplits: 1).map(String.init)
        guard parts.count == 2, parts[0].count == 8, let blob = Base64URL.decode(parts[1]) else { return nil }
        return (parts[0], blob)
    }
}
