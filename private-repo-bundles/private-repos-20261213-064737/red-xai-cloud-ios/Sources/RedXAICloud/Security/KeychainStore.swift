import Foundation
import Security

/// Minimal Keychain wrapper (generic passwords). Items are `WhenUnlockedThisDeviceOnly`: they never sync or restore to another device.
enum KeychainStore {
    enum KeychainError: Error { case status(OSStatus) }

    private static func baseQuery(_ account: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: Config.keychainService,
         kSecAttrAccount as String: account]
    }

    static func set(_ value: String, for account: String) throws {
        let data = Data(value.utf8)
        var q = baseQuery(account)
        let update: [String: Any] = [kSecValueData as String: data]
        let status = SecItemUpdate(q as CFDictionary, update as CFDictionary)
        if status == errSecItemNotFound {
            q[kSecValueData as String] = data
            q[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
            let add = SecItemAdd(q as CFDictionary, nil)
            if add != errSecSuccess { throw KeychainError.status(add) }
        } else if status != errSecSuccess {
            throw KeychainError.status(status)
        }
    }

    static func get(_ account: String) -> String? {
        var q = baseQuery(account)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: AnyObject?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return String(data: d, encoding: .utf8)
    }

    static func remove(_ account: String) {
        SecItemDelete(baseQuery(account) as CFDictionary)
    }

    static func removeAll() {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: Config.keychainService]
        SecItemDelete(q as CFDictionary)
    }
}
