import Foundation
import Security
import LocalAuthentication
import os
import RSXKit

/// A paired chat (no secrets here; secrets are in the Keychain).
struct Chat: Codable, Identifiable, Equatable {
    var id: String { pairID }
    var pairID: String
    var displayName: String
    var role: PairRole
    var tag: String
    var created: Date
}

/// Non-secret app data shared by the app and the Messages drawer (App Group container).
enum GroupStore {
    static var root: URL { AppConfig.groupURL.appendingPathComponent("RSXM", isDirectory: true) }

    static func ensure(_ url: URL) -> URL {
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true,
                                                 attributes: [.protectionKey: FileProtectionType.complete])
        var u = url
        var rv = URLResourceValues(); rv.isExcludedFromBackup = true
        try? u.setResourceValues(rv)
        return url
    }

    /// rsx port-mode layout: <chat>/.red-xai-port/session.kxai
    static func portDir(_ pairID: String) -> URL {
        ensure(root.appendingPathComponent("Chats/\(pairID)/.red-xai-port", isDirectory: true))
    }
    static func keymapPath(_ pairID: String) -> String { portDir(pairID).appendingPathComponent("session.kxai").path }
    /// Generation pin kept OUTSIDE the port folder (rsx rollback detection).
    static func pinPath(_ pairID: String) -> String {
        ensure(root.appendingPathComponent("Pins", isDirectory: true)).appendingPathComponent("\(pairID).pin").path
    }
    static var outbox: URL { ensure(root.appendingPathComponent("Outbox", isDirectory: true)) }
    static var inbox: URL { ensure(root.appendingPathComponent("Inbox", isDirectory: true)) }

    private static var chatsURL: URL { ensure(root).appendingPathComponent("chats.json") }
    private static func stateURL(_ id: String) -> URL { ensure(root.appendingPathComponent("State")).appendingPathComponent("\(id).json") }

    static func chats() -> [Chat] {
        guard let d = try? Data(contentsOf: chatsURL) else { return [] }
        return (try? JSONDecoder.iso.decode([Chat].self, from: d)) ?? []
    }
    static func save(_ chats: [Chat]) {
        if let d = try? JSONEncoder.iso.encode(chats) { try? d.write(to: chatsURL, options: [.atomic, .completeFileProtection]) }
    }
    static func upsert(_ chat: Chat) {
        var all = chats().filter { $0.pairID != chat.pairID }; all.append(chat); save(all)
    }
    static func liteState(_ id: String) -> LiteState {
        guard let d = try? Data(contentsOf: stateURL(id)) else { return LiteState() }
        return (try? JSONDecoder().decode(LiteState.self, from: d)) ?? LiteState()
    }
    static func saveLiteState(_ s: LiteState, _ id: String) {
        if let d = try? JSONEncoder().encode(s) { try? d.write(to: stateURL(id), options: [.atomic, .completeFileProtection]) }
    }

    /// Outbox holds ciphertext only (red-X QR PNGs and sealed .Red_SecretXAI files), handed from the
    /// app to the Messages drawer. One sub-folder per send so a multi-image set stays together.
    static func pendingQRs() -> [URL] { pendingBatches().flatMap { $0.items } }

    struct OutboxBatch: Identifiable { let id: String; let folder: URL; let items: [URL]; let title: String }

    static func newOutboxBatch(title: String) -> URL {
        let safe = title.replacingOccurrences(of: "/", with: "-").prefix(60)
        return ensure(outbox.appendingPathComponent("\(Int(Date().timeIntervalSince1970))-\(safe)", isDirectory: true))
    }

    static func pendingBatches() -> [OutboxBatch] {
        let fm = FileManager.default
        let dirs = ((try? fm.contentsOfDirectory(at: outbox, includingPropertiesForKeys: nil)) ?? [])
            .filter { (try? $0.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true }
            .sorted { $0.lastPathComponent < $1.lastPathComponent }
        return dirs.compactMap { d in
            let items = ((try? fm.contentsOfDirectory(at: d, includingPropertiesForKeys: nil)) ?? [])
                .filter { ["png", "red_secretxai"].contains($0.pathExtension.lowercased()) }
                .sorted { $0.lastPathComponent < $1.lastPathComponent }
            if items.isEmpty { try? fm.removeItem(at: d); return nil }
            let name = d.lastPathComponent.split(separator: "-", maxSplits: 1).last.map(String.init) ?? "Message"
            return OutboxBatch(id: d.lastPathComponent, folder: d, items: items, title: name)
        }
    }

    /// Inbox batch: ciphertext the drawer hands to the app (pasted QR images too big to open there).
    static func newInboxBatch() -> URL { ensure(inbox.appendingPathComponent(UUID().uuidString, isDirectory: true)) }

    /// Per-reader scratch space for decrypted files (complete file protection, excluded from backup).
    static func scratch() -> URL {
        ensure(FileManager.default.temporaryDirectory.appendingPathComponent("rsxm-\(UUID().uuidString)", isDirectory: true))
    }
}

extension JSONEncoder { static var iso: JSONEncoder { let e = JSONEncoder(); e.dateEncodingStrategy = .iso8601; return e } }
extension JSONDecoder { static var iso: JSONDecoder { let d = JSONDecoder(); d.dateDecodingStrategy = .iso8601; return d } }

/// Keychain vault: per-chat Lite secrets and the pairing passphrase. This-device-only, no iCloud sync,
/// Face ID / passcode required to read.
enum Vault {
    private static let secretsService = "com.redxai.secretsxai.pair"
    private static let passService = "com.redxai.secretsxai.passphrase"

    static func storeSecrets(_ s: PairSecrets) throws {
        var json = Array(try JSONEncoder.iso.encode(s))
        defer { RSX.wipe(&json) }
        try put(service: secretsService, account: s.pairID, data: Data(json))
    }
    static func storePassphrase(_ p: [UInt8], pairID: String) throws {
        try put(service: passService, account: pairID, data: Data(p))
    }
    static func secrets(_ pairID: String, reason: String) throws -> PairSecrets {
        var d = Array(try get(service: secretsService, account: pairID, reason: reason))
        defer { RSX.wipe(&d) }
        return try JSONDecoder.iso.decode(PairSecrets.self, from: Data(d))
    }
    static func passphrase(_ pairID: String, reason: String) throws -> [UInt8] {
        Array(try get(service: passService, account: pairID, reason: reason))
    }
    static func remove(_ pairID: String) {
        for s in [secretsService, passService] {
            SecItemDelete([kSecClass: kSecClassGenericPassword, kSecAttrService: s, kSecAttrAccount: pairID,
                           kSecAttrAccessGroup: AppConfig.keychainGroup] as CFDictionary)
        }
    }

    private static func put(service: String, account: String, data: Data) throws {
        var err: Unmanaged<CFError>?
        guard let ac = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly,
                                                       .userPresence, &err) else {
            throw RSXError.invalid("Set a device passcode to store keys securely.")
        }
        let base: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: service,
                                     kSecAttrAccount: account, kSecAttrAccessGroup: AppConfig.keychainGroup]
        SecItemDelete(base as CFDictionary)
        var add = base
        add[kSecValueData] = data
        add[kSecAttrAccessControl] = ac
        add[kSecAttrSynchronizable] = false
        let st = SecItemAdd(add as CFDictionary, nil)
        guard st == errSecSuccess else { throw RSXError.invalid("Couldn't save the key to the Keychain (\(st)).") }
    }

    private static func get(service: String, account: String, reason: String) throws -> Data {
        let ctx = LAContext()
        ctx.localizedReason = reason
        ctx.touchIDAuthenticationAllowableReuseDuration = 60
        let q: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: service,
                                  kSecAttrAccount: account, kSecAttrAccessGroup: AppConfig.keychainGroup,
                                  kSecReturnData: true, kSecMatchLimit: kSecMatchLimitOne,
                                  kSecUseAuthenticationContext: ctx]
        var out: CFTypeRef?
        let st = SecItemCopyMatching(q as CFDictionary, &out)
        guard st == errSecSuccess, let d = out as? Data else {
            throw st == errSecUserCanceled ? RSXError.invalid("Unlock was cancelled.")
                                           : RSXError.invalid("This chat's key isn't on this phone.")
        }
        return d
    }
}

/// Opens the pair's shared rsx keymap. Argon2id (256 MiB): do this in the app, or in the drawer only
/// when enough memory is free.
enum ChatKeys {
    static func openSession(_ chat: Chat) throws -> RSXSession {
        var pw = try Vault.passphrase(chat.pairID, reason: "Unlock your Red-SecretsXAI chat key")
        defer { RSX.wipe(&pw) }
        let s = try RSXSession(password: pw, keymapPath: GroupStore.keymapPath(chat.pairID),
                               pinPath: GroupStore.pinPath(chat.pairID))
        if s.rollbackDetected {
            s.close()
            throw RSXError.invalid("This chat key looks like an older copy. Re-pair to be safe.")
        }
        return s
    }

    static func lite(_ chat: Chat) throws -> LiteChannel {
        LiteChannel(secrets: try Vault.secrets(chat.pairID, reason: "Unlock your Red-SecretsXAI chat"), role: chat.role)
    }

    static var canRunFullHere: Bool {
        #if os(iOS)
        return UInt64(os_proc_available_memory()) >= AppConfig.fullInDrawerMinFreeBytes
        #else
        return true
        #endif
    }
}
