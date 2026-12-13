import Foundation

/// Holds the account session. Both tokens live only in the Keychain; the access token is also cached in memory.
/// Nothing here is ever logged, printed or put in UserDefaults.
final class SessionTokens: TokenProvider {
    private enum Account { static let session = "session"; static let refresh = "refresh"; static let device = "trusted-device" }

    private(set) var sessionToken: String?
    private var refreshing = false

    init() {
        sessionToken = KeychainStore.get(Account.session)
    }

    var hasRefresh: Bool { KeychainStore.get(Account.refresh) != nil }

    /// Trusted-device token returned by the server when the user ticks "Trust this iPhone" (skips repeated 2FA budgets).
    var deviceToken: String? { KeychainStore.get(Account.device) }

    func store(_ r: LoginResponse) {
        if let t = r.token { sessionToken = t; try? KeychainStore.set(t, for: Account.session) }
        if let t = r.refresh { try? KeychainStore.set(t, for: Account.refresh) }
        if let d = r.device { try? KeychainStore.set(d, for: Account.device) }
    }

    func clear() {
        sessionToken = nil
        KeychainStore.remove(Account.session)
        KeychainStore.remove(Account.refresh)
    }

    func refreshSession(using client: APIClient) async -> Bool {
        guard !refreshing, let refresh = KeychainStore.get(Account.refresh) else { return false }
        refreshing = true
        defer { refreshing = false }
        do {
            let r: LoginResponse = try await client.send(RedXAPI.refresh(refreshToken: refresh))
            store(r)
            return r.token != nil
        } catch {
            clear()
            return false
        }
    }
}
