import Foundation

/// Build-time configuration.
///
/// ASSUMED: `apiBase` is the public redxd host that serves `/v1/accounts`, `/v1/hosted`, `/v1/dbs`,
/// `/v1/keys` and `/v1/billing` (the web panel links to https://api.red-xai.com/v1/console/).
/// Confirm the production hostname before the first TestFlight build.
enum Config {
    static let apiBase = URL(string: "https://api.red-xai.com")!

    /// The scaffold runs on mock data until the mobile API contract is confirmed (see docs/OPEN-QUESTIONS.md).
    /// Set `REDX_LIVE_API=1` in the scheme environment to try the live repository.
    static var useLiveAPI: Bool {
        ProcessInfo.processInfo.environment["REDX_LIVE_API"] == "1"
    }

    static let keychainService = "com.redxai.cloud"
    static let appName = "Red-XAI Cloud"
}
