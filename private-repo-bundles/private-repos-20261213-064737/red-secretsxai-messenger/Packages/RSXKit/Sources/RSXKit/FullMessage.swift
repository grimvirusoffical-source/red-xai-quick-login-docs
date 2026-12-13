import Foundation

/// Full = RXAI v2 port-mode text container sealed with rsx_seal3 under the pair's shared keymap,
/// delivered as a red-X QR PNG (JF's encoder). Byte-compatible with encrypt_text(mode="port").
public enum FullMessage {
    public static let name = "text"

    public static func seal(_ text: String, session: RSXSession) throws -> [UInt8] {
        var pt = Array(text.utf8)
        defer { RSX.wipe(&pt) }
        return try RXAIContainer.seal(pt, session: session, name: name, text: true).bytes
    }

    public static func open(_ containerBytes: [UInt8], session: RSXSession) throws -> String {
        let c = try RXAIContainer.parse(containerBytes)
        guard c.flags & RXAIContainer.flagPassword == 0 else {
            throw RSXError.invalid("That's a pairing invite, not a message. Open it from Pair.")
        }
        var pt = try c.open(session: session)
        defer { RSX.wipe(&pt) }
        guard let s = String(bytes: pt, encoding: .utf8) else { throw RSXError.notRedSecret }
        return s
    }

    /// Full path end to end: seal, then the QR carrier.
    public static func sealQR(_ text: String, session: RSXSession, encoder: RedXQREncoding) throws -> [UInt8] {
        try encoder.encodeQR(try seal(text, session: session))
    }

    public static func openQR(_ png: [UInt8], session: RSXSession) throws -> String {
        try open(try RedXQR.decode(png: png), session: session)
    }
}
