import Foundation

/// Everything the UI needs from Red-XAI cloud. Two implementations: `MockCloudRepository` (design data, used by default)
/// and `LiveCloudRepository` (the real endpoints, see `RedXAPI` and docs/API-MAP.md).
protocol CloudRepository: AnyObject {
    // Account
    func signIn(login: String, password: String) async throws -> LoginResponse
    func placeCall(flow: String) async throws
    func verify(flow: String, method: String, code: String) async throws -> LoginResponse
    func signOut() async

    // Overview
    func dashboard() async throws -> DashboardSnapshot

    // Sites
    func apps() async throws -> AppsList
    func appDetail(_ id: String) async throws -> AppDetail
    func logs(appID: String, kind: String, search: String?) async throws -> [LogLine]
    func deploy(appID: String, strategy: String) async throws
    func setRunning(appID: String, running: Bool) async throws
    func rollback(appID: String) async throws
    func addDomain(appID: String, name: String, method: String) async throws -> HostedDomain
    func verifyDomain(appID: String, name: String) async throws -> HostedDomain
    func createApp(name: String, kind: String) async throws -> HostedApp

    // Data
    func databases() async throws -> [DatabaseItem]
    func runBoxQL(db: String, query: String) async throws -> BoxQLResult
    func createDatabase(name: String) async throws

    // Keys
    func keys() async throws -> [KeyView]
    func createKey(db: String, scope: String, prefix: String?, label: String?, ttl: String?) async throws -> String
    func rotateKey(id: String) async throws -> String
    func revokeKey(id: String) async throws
    func hostingKeys() async throws -> [KeyView]

    // Compute
    func nodes() async throws -> [ComputeNode]

    // Billing
    func billing() async throws -> BillingMe
    func plans() async throws -> [PlanTier]

    // Alerts
    func alerts() async throws -> [AlertItem]
    func registerForPush(apnsToken: String) async throws
}
