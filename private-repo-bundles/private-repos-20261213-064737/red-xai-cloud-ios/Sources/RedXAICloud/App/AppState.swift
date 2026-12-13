import SwiftUI
import Observation

@MainActor
@Observable
final class AppState {
    enum Phase: Equatable {
        case signedOut
        case twoFactor(flow: String, totp: Bool, call: Bool)
        case main
    }

    var phase: Phase = .signedOut
    var account: AccountView?
    var isLocked = false
    /// True whenever the app is not active, so the app-switcher snapshot shows the cover instead of data.
    var covered = false
    var banner: String?

    /// Face ID lock is on by default. A plain preference (not a secret); the Settings toggle writes the same key via @AppStorage.
    var lockEnabled: Bool { UserDefaults.standard.object(forKey: "lockEnabled") as? Bool ?? true }

    let repo: CloudRepository
    let tokens: SessionTokens

    init() {
        let t = SessionTokens()
        tokens = t
        if Config.useLiveAPI {
            repo = LiveCloudRepository(client: APIClient(tokens: t), tokens: t)
        } else {
            repo = MockCloudRepository()
        }
        if Config.useLiveAPI, t.sessionToken != nil {
            phase = .main
            isLocked = lockEnabled
        }
    }

    // MARK: Sign-in flow

    func signIn(login: String, password: String) async throws {
        let r = try await repo.signIn(login: login, password: password)
        switch r.next {
        case "2fa":
            phase = .twoFactor(flow: r.token ?? "", totp: r.methods?.totp ?? true, call: r.methods?.call ?? false)
        case "2fa_setup_email":
            throw APIError.server(status: 200, code: "2fa_setup_email",
                                  message: "Finish two-step setup from the link we emailed you, then sign in again.")
        default:
            finish(r)
        }
    }

    func verify(method: String, code: String) async throws {
        guard case .twoFactor(let flow, _, _) = phase else { return }
        let r = try await repo.verify(flow: flow, method: method, code: code)
        finish(r)
    }

    func placeCall() async throws {
        guard case .twoFactor(let flow, _, _) = phase else { return }
        try await repo.placeCall(flow: flow)
    }

    private func finish(_ r: LoginResponse) {
        tokens.store(r)
        account = r.account
        phase = .main
        isLocked = false
    }

    func signOut() async {
        await repo.signOut()
        tokens.clear()
        account = nil
        phase = .signedOut
        isLocked = false
    }

    // MARK: App lock

    func scenePhaseChanged(_ p: ScenePhase) {
        covered = (p != .active)
        guard phase == .main, lockEnabled else { return }
        switch p {
        case .background: isLocked = true
        case .active: if isLocked { Task { await unlock() } }
        default: break
        }
    }

    func unlock() async {
        let ok = await BiometricGate.authenticate(reason: "Unlock Red-XAI Cloud")
        if ok { isLocked = false }
    }

    /// Ask for Face ID before a risky action. Returns false when the user cancels.
    func confirmRisky(_ reason: String) async -> Bool {
        await BiometricGate.authenticate(reason: reason)
    }
}
