import Foundation

/// The RXAI v2 "easy API" container, byte-compatible with JF's SDKs (redxai/_easy.py, encrypt.hpp):
///   "RXAI" | ver=2 | flags(1) | kxai_len(u16 BE) | name_len(u16 BE) | kxai | name | RSX3
///   flags bit0 = password mode (keymap embedded), bit1 = text payload.
///   The RSX3 AAD is every byte before the RSX3 blob.
/// This is framing only; sealing/opening is rsx_seal3/rsx_open3 through RSXSession.
public struct RXAIContainer: Equatable {
    public static let magic: [UInt8] = Array("RXAI".utf8)
    public static let version: UInt8 = 2
    public static let flagPassword: UInt8 = 1
    public static let flagText: UInt8 = 2
    public static let textPrefix = "RXAI2."
    static let pngSignature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]

    public var flags: UInt8
    public var kxai: [UInt8]
    public var name: String
    public var rsx3: [UInt8]

    public static func header(flags: UInt8, kxai: [UInt8], name: String) throws -> [UInt8] {
        let nb = Array(name.utf8)
        guard nb.count <= 255 else { throw RSXError.invalid("Name is too long (max 255 bytes).") }
        guard kxai.count <= 0xFFFF else { throw RSXError.invalid("Keymap is too large.") }
        var h = magic
        h.append(version)
        h.append(flags)
        h.append(UInt8(kxai.count >> 8)); h.append(UInt8(kxai.count & 0xFF))
        h.append(UInt8(nb.count >> 8)); h.append(UInt8(nb.count & 0xFF))
        h += kxai
        h += nb
        return h
    }

    /// AAD = header + kxai + name.
    public var aad: [UInt8] { (try? RXAIContainer.header(flags: flags, kxai: kxai, name: name)) ?? [] }
    public var bytes: [UInt8] { aad + rsx3 }

    public static func parse(_ data: [UInt8]) throws -> RXAIContainer {
        if data.count >= 8 && Array(data[0..<8]) == pngSignature {
            throw RSXError.invalid("This is a QR image; read it with Read RedXAI QR.")
        }
        guard data.count >= 10, Array(data[0..<4]) == magic else { throw RSXError.notRedSecret }
        guard data[4] == version else { throw RSXError.invalid("Unsupported Red-SecretsXAI container version \(data[4]).") }
        let flags = data[5]
        let klen = Int(data[6]) << 8 | Int(data[7])
        let nlen = Int(data[8]) << 8 | Int(data[9])
        var off = 10
        guard data.count >= off + klen + nlen + 4 else { throw RSXError.notRedSecret }
        let kxai = Array(data[off..<(off + klen)]); off += klen
        guard let name = String(bytes: data[off..<(off + nlen)], encoding: .utf8) else { throw RSXError.notRedSecret }
        off += nlen
        let rsx3 = Array(data[off...])
        guard rsx3.count >= 4, Array(rsx3[0..<4]) == Array("RSX3".utf8) else { throw RSXError.notRedSecret }
        return RXAIContainer(flags: flags, kxai: kxai, name: name, rsx3: rsx3)
    }

    /// Seal `payload` under an open session (port mode unless `embedKeymap` is given).
    public static func seal(_ payload: [UInt8], session: RSXSession, name: String, text: Bool,
                            embedKeymap: [UInt8]? = nil) throws -> RXAIContainer {
        var flags: UInt8 = text ? flagText : 0
        if embedKeymap != nil { flags |= flagPassword }
        let kx = embedKeymap ?? []
        let hdr = try header(flags: flags, kxai: kx, name: name)
        let blob = try session.seal3(payload, aad: hdr)
        return RXAIContainer(flags: flags, kxai: kx, name: name, rsx3: blob)
    }

    public func open(session: RSXSession) throws -> [UInt8] {
        try session.open3(rsx3, aad: aad)
    }

    /// `RXAI2.` + base64, as produced by encrypt_text in the SDKs.
    public var textToken: String { RXAIContainer.textPrefix + Data(bytes).base64EncodedString() }

    public static func parseToken(_ token: String) throws -> RXAIContainer {
        let s = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard s.hasPrefix(textPrefix), let d = Data(base64Encoded: String(s.dropFirst(textPrefix.count))) else {
            throw RSXError.notRedSecret
        }
        return try parse(Array(d))
    }
}
