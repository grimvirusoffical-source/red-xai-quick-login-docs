import Foundation

/// What two phones share after pairing. Secret fields must only live in the Keychain.
public struct PairSecrets: Codable, Equatable {
    public var v: Int = 1
    public var pairID: String          // 32 hex chars, random, not secret
    public var inviterName: String
    public var master: String          // base64, 32 bytes: ratchet master (Lite)
    public var saltInviterToJoiner: String  // base64, 16 bytes
    public var saltJoinerToInviter: String  // base64, 16 bytes
    public var created: Date

    public var masterBytes: [UInt8] { Array(Data(base64Encoded: master) ?? Data()) }
    public var saltIJ: [UInt8] { Array(Data(base64Encoded: saltInviterToJoiner) ?? Data()) }
    public var saltJI: [UInt8] { Array(Data(base64Encoded: saltJoinerToInviter) ?? Data()) }
    public var pairIDBytes: [UInt8] { Hex.decode(pairID) ?? [] }
}

extension PairSecrets: CustomStringConvertible, CustomDebugStringConvertible {
    /// Never print key material.
    public var description: String { "PairSecrets(pair \(pairID.prefix(6))…, inviter \(inviterName), secrets redacted)" }
    public var debugDescription: String { description }
}

public enum PairRole: String, Codable { case inviter, joiner }

/// Pairing bundle = an RXAI v2 *password-mode* container (keymap embedded, Argon2id-wrapped under the
/// pairing passphrase) whose RSX3 payload is the PairSecrets JSON. It is exactly the format JF's SDKs
/// write for a password-mode file, so it can also travel as a red-X QR image. The passphrase must go
/// by voice or another channel, never in the same message.
public enum PairingBundle {
    public static let fileName = "rsx-pair.json"

    /// Inviter: creates the shared keymap at `keymapPath` (Argon2id, heavy: run in the container app),
    /// generates the Lite secrets with rsx_random, returns (bundle bytes, secrets, open session).
    public static func create(passphrase: [UInt8], keymapPath: String, inviterName: String)
        throws -> (bundle: [UInt8], secrets: PairSecrets, session: RSXSession) {
        guard passphrase.count >= 12 else { throw RSXError.invalid("Use a pairing passphrase of at least 12 characters.") }
        if FileManager.default.fileExists(atPath: keymapPath) {
            throw RSXError.invalid("A key already exists for this chat. Remove it before pairing again.")
        }
        let session = try RSXSession(password: passphrase, keymapPath: keymapPath)
        let kxai = Array(try Data(contentsOf: URL(fileURLWithPath: keymapPath)))
        var master = try RSX.random(32)
        let secrets = PairSecrets(pairID: Hex.encode(try RSX.random(16)), inviterName: inviterName,
                                  master: Data(master).base64EncodedString(),
                                  saltInviterToJoiner: Data(try RSX.random(16)).base64EncodedString(),
                                  saltJoinerToInviter: Data(try RSX.random(16)).base64EncodedString(),
                                  created: Date(timeIntervalSince1970: Date().timeIntervalSince1970.rounded(.down)))
        RSX.wipe(&master)
        var json = Array(try JSONEncoder.rsx.encode(secrets))
        defer { RSX.wipe(&json) }
        let c = try RXAIContainer.seal(json, session: session, name: fileName, text: false, embedKeymap: kxai)
        return (c.bytes, secrets, session)
    }

    /// Joiner: writes the embedded keymap to `keymapPath`, unlocks it with the passphrase (Argon2id)
    /// and opens the secrets.
    public static func accept(bundle: [UInt8], passphrase: [UInt8], keymapPath: String)
        throws -> (secrets: PairSecrets, session: RSXSession) {
        let c = try RXAIContainer.parse(bundle)
        guard c.flags & RXAIContainer.flagPassword != 0, !c.kxai.isEmpty, c.name == fileName else {
            throw RSXError.invalid("That file isn't a Red-SecretsXAI pairing invite.")
        }
        if FileManager.default.fileExists(atPath: keymapPath) {
            throw RSXError.invalid("A key already exists for this chat. Remove it before pairing again.")
        }
        try Data(c.kxai).write(to: URL(fileURLWithPath: keymapPath), options: [.atomic])
        do {
            let session = try RSXSession(password: passphrase, keymapPath: keymapPath)
            var json = try c.open(session: session)
            defer { RSX.wipe(&json) }
            let secrets = try JSONDecoder.rsx.decode(PairSecrets.self, from: Data(json))
            return (secrets, session)
        } catch {
            try? FileManager.default.removeItem(atPath: keymapPath)
            throw error
        }
    }

    /// 8-digit safety code both people compare by voice (SHA-256 via librsx over the bundle).
    public static func safetyCode(bundle: [UInt8]) -> String {
        let h = RSX.sha256(Array("RSXM safety v1".utf8) + bundle)
        let n = (UInt32(h[0]) << 24 | UInt32(h[1]) << 16 | UInt32(h[2]) << 8 | UInt32(h[3])) % 100_000_000
        let s = String(format: "%08u", n)
        return String(s.prefix(4)) + " " + String(s.suffix(4))
    }
}

extension JSONEncoder {
    static var rsx: JSONEncoder { let e = JSONEncoder(); e.dateEncodingStrategy = .iso8601; e.outputFormatting = [.sortedKeys]; return e }
}
extension JSONDecoder {
    static var rsx: JSONDecoder { let d = JSONDecoder(); d.dateDecodingStrategy = .iso8601; return d }
}
