import Foundation

/// Talks to redxd. Routes marked `.verified` in `RedXAPI` exist in the RedX source today. Routes marked `.assumed`
/// throw `APIError.notImplemented` until the server grows them (see docs/OPEN-QUESTIONS.md).
final class LiveCloudRepository: CloudRepository {
    let client: APIClient
    let tokens: SessionTokens

    init(client: APIClient, tokens: SessionTokens) {
        self.client = client
        self.tokens = tokens
    }

    // MARK: Account

    func signIn(login: String, password: String) async throws -> LoginResponse {
        try await client.send(RedXAPI.login(login: login, password: password))
    }

    func placeCall(flow: String) async throws {
        try await client.raw(RedXAPI.loginCall(flow: flow))
    }

    func verify(flow: String, method: String, code: String) async throws -> LoginResponse {
        try await client.send(RedXAPI.login2FA(flow: flow, method: method, code: code))
    }

    func signOut() async {
        _ = try? await client.raw(RedXAPI.logout(), retryOnExpiry: false)
        tokens.clear()
    }

    // MARK: Overview

    func dashboard() async throws -> DashboardSnapshot {
        async let appsList = apps()
        async let dbs = databases()
        async let bill = billing()
        let (a, d, b) = try await (appsList, dbs, bill)
        let nodeList = (try? await nodes()) ?? []
        let alertList = (try? await alerts()) ?? []
        let me: LoginResponseMe? = try? await client.send(RedXAPI.me())
        let u = b.usage
        return DashboardSnapshot(
            username: me?.account.username ?? "",
            planName: (b.plan ?? "").capitalized,
            access: b.access ?? "none",
            sitesLive: a.usage?.running ?? a.apps.filter { $0.running }.count,
            sitesMax: a.limits?.apps ?? 0,
            databases: d.count,
            nodesOnline: nodeList.filter { $0.online }.count,
            nodesTotal: nodeList.count,
            trafficUsed: u?.trafficBytes ?? 0, trafficCap: u?.quota?.trafficBytes ?? 0,
            storageUsed: u?.storageBytes ?? 0, storageCap: u?.quota?.storageBytes ?? 0,
            switchesUsed: u?.hostSwitches ?? 0, switchesCap: u?.quota?.hostSwitches ?? 0,
            requests7d: [],
            recent: Array(alertList.prefix(2)))
    }

    // MARK: Sites

    func apps() async throws -> AppsList { try await client.send(RedXAPI.apps()) }
    func appDetail(_ id: String) async throws -> AppDetail { try await client.send(RedXAPI.app(id)) }

    func logs(appID: String, kind: String, search: String?) async throws -> [LogLine] {
        let data = try await client.raw(RedXAPI.logs(appID, kind: kind == "all" ? "runtime" : kind, search: search))
        return LogLine.parse(String(decoding: data, as: UTF8.self))
    }

    func deploy(appID: String, strategy: String) async throws {
        // Re-deploy the current source. Picking a repo/ref/image or uploading an archive is a separate sheet.
        try await client.raw(RedXAPI.deploy(appID, RedXAPI.DeployBody(source: "github", strategy: strategy)))
    }

    func setRunning(appID: String, running: Bool) async throws {
        try await client.raw(running ? RedXAPI.start(appID) : RedXAPI.stop(appID))
    }

    func rollback(appID: String) async throws { try await client.raw(RedXAPI.rollback(appID)) }

    func addDomain(appID: String, name: String, method: String) async throws -> HostedDomain {
        try await client.send(RedXAPI.addDomain(appID, name: name, method: method))
    }

    func verifyDomain(appID: String, name: String) async throws -> HostedDomain {
        try await client.send(RedXAPI.verifyDomain(appID, name: name))
    }

    func createApp(name: String, kind: String) async throws -> HostedApp {
        try await client.send(RedXAPI.createApp(RedXAPI.CreateApp(name: name, kind: kind, db: nil)))
    }

    // MARK: Data

    func databases() async throws -> [DatabaseItem] {
        let list: DatabaseList = try await client.send(RedXAPI.databases())
        return list.dbs.map { DatabaseItem(id: $0, logical: list.logical?[$0] ?? $0, sizeBytes: nil, boxCount: nil, keyCount: nil) }
    }

    func runBoxQL(db: String, query: String) async throws -> BoxQLResult {
        try await client.send(RedXAPI.boxql(db: db, query: query))
    }

    func createDatabase(name: String) async throws { try await client.raw(RedXAPI.createDatabase(name: name)) }

    // MARK: Keys

    func keys() async throws -> [KeyView] {
        let list: KeyList = try await client.send(RedXAPI.keys())
        return list.keys
    }

    func createKey(db: String, scope: String, prefix: String?, label: String?, ttl: String?) async throws -> String {
        let k: NewKey = try await client.send(RedXAPI.createKey(.init(db: db, scope: scope, prefix: prefix, label: label, ttl: ttl)))
        return k.key ?? k.token ?? ""
    }

    func rotateKey(id: String) async throws -> String {
        let k: NewKey = try await client.send(RedXAPI.rotateKey(id))
        return k.key ?? k.token ?? ""
    }

    func revokeKey(id: String) async throws { try await client.raw(RedXAPI.revokeKey(id)) }

    func hostingKeys() async throws -> [KeyView] {
        let list: KeyList = try await client.send(RedXAPI.hostingKeys())
        return list.keys
    }

    // MARK: Compute (ASSUMED route)

    func nodes() async throws -> [ComputeNode] {
        struct Row: Decodable { var id: String; var name: String; var kind: String?; var status: String?; var cpuCores: Int?; var memoryMb: Int?; var labels: String? }
        let rows: [Row] = try await client.send(RedXAPI.nodes())
        return rows.map {
            ComputeNode(id: $0.id, name: $0.name, kind: ($0.labels ?? "").contains("gpu") ? "GPU" : ($0.kind ?? "vps").uppercased(),
                        online: $0.status == "online", cpuPct: 0, memPct: 0, cores: $0.cpuCores ?? 0,
                        memoryGB: ($0.memoryMb ?? 0) / 1024, detail: [], lastSeen: nil)
        }
    }

    // MARK: Billing

    func billing() async throws -> BillingMe { try await client.send(RedXAPI.billingMe()) }

    func plans() async throws -> [PlanTier] {
        // `GET /v1/billing/plans` is the source of truth for tiers; in-app prices come from StoreKit (see docs/APP-STORE.md).
        throw APIError.notImplemented("Plans")
    }

    // MARK: Alerts

    func alerts() async throws -> [AlertItem] {
        struct Row: Decodable { var id: String; var kind: String; var title: String; var detail: String?; var at: Double }
        let rows: [Row] = try await client.send(RedXAPI.alerts(since: nil))
        return rows.map {
            AlertItem(id: $0.id, kind: AlertItem.Kind(rawValue: $0.kind) ?? .deploy, title: $0.title,
                      detail: $0.detail ?? "", when: Date(timeIntervalSince1970: $0.at / 1000))
        }
    }

    func registerForPush(apnsToken: String) async throws {
        try await client.raw(RedXAPI.registerDevice(apnsToken: apnsToken, environment: "production"))
    }
}

/// `GET /v1/accounts/me` returns `{account, amr, expiresMs}`.
struct LoginResponseMe: Decodable { var account: AccountView; var expiresMs: Int64? }
