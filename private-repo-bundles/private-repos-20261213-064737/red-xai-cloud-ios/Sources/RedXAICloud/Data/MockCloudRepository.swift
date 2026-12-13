import Foundation

/// Design data that matches Design/mockups. No network, no accounts, no keys.
final class MockCloudRepository: CloudRepository {
    private var appsState: [HostedApp] = [
        HostedApp(id: "app_blog", name: "blog", kind: "static", running: true, host: "blog-3f9a1c2b7d.host.rottenapplestore.org", db: nil, current: "d14", health: Loose("ok"), canaryPct: nil, needsRedeploy: false),
        HostedApp(id: "app_store", name: "storefront-api", kind: "container", running: true, host: "storefront-api-3f9a1c2b7d.host.rottenapplestore.org", db: "orders", current: "d31", health: Loose("ok"), canaryPct: nil, needsRedeploy: false),
        HostedApp(id: "app_lobby", name: "game-lobby", kind: "container", running: true, host: "game-lobby-3f9a1c2b7d.host.rottenapplestore.org", db: "players", current: "d8", health: Loose("ok"), canaryPct: 10, needsRedeploy: false),
        HostedApp(id: "app_docs", name: "docs-site", kind: "static", running: false, host: "docs-site-3f9a1c2b7d.host.rottenapplestore.org", db: nil, current: "d3", health: Loose("stopped"), canaryPct: nil, needsRedeploy: false)
    ]

    private func sleep() async { try? await Task.sleep(nanoseconds: 250_000_000) }

    func signIn(login: String, password: String) async throws -> LoginResponse {
        await sleep()
        if password.count < 12 { throw APIError.server(status: 401, code: "credentials", message: "Wrong username, email or password.") }
        return LoginResponse(next: "2fa", token: "mock-flow", kind: "flow", methods: MethodFlags(totp: true, call: true, sms: false))
    }

    func placeCall(flow: String) async throws { await sleep() }

    func verify(flow: String, method: String, code: String) async throws -> LoginResponse {
        await sleep()
        guard code.count == 6 else { throw APIError.server(status: 401, code: "code", message: "That code didn't work.") }
        let me = AccountView(id: "1", username: "studio_nova7", email: "s•••@example.com", firstName: nil, lastName: nil,
                             roles: [], twoFactor: TwoFactorFlags(totp: true, call: true), phone: "••••4417")
        return LoginResponse(next: "done", token: "mock-session", kind: "session", refresh: "mock-refresh", account: me)
    }

    func signOut() async {}

    func dashboard() async throws -> DashboardSnapshot {
        await sleep()
        let gib: Int64 = 1_073_741_824
        let recent = try await alerts()
        return DashboardSnapshot(
            username: "studio_nova7", planName: "Silver", access: "full",
            sitesLive: appsState.filter { $0.running }.count, sitesMax: 4, databases: 6, nodesOnline: 2, nodesTotal: 3,
            trafficUsed: Int64(61.4 * Double(gib)), trafficCap: 150 * gib,
            storageUsed: Int64(13.2 * Double(gib)), storageCap: 20 * gib,
            switchesUsed: 3, switchesCap: 10,
            requests7d: [3, 4, 3.6, 5, 4.6, 6.2, 5.8, 7.4, 6.6, 8, 7.2, 9.1, 8.4, 9.8],
            recent: Array(recent.prefix(2)))
    }

    func apps() async throws -> AppsList {
        await sleep()
        return AppsList(apps: appsState, limits: AppLimits(apps: 4, cpu: 1, memoryMB: 1024, diskMB: 8192, logDays: 7, domains: 4),
                        usage: AppsUsage(apps: appsState.count, diskBytes: 3_221_225_472, running: appsState.filter { $0.running }.count),
                        access: "full", suspended: nil, readonly: nil)
    }

    func appDetail(_ id: String) async throws -> AppDetail {
        await sleep()
        guard let a = appsState.first(where: { $0.id == id }) else { throw APIError.notFound }
        let deploys = (0..<5).map { i in
            Deploy(id: "d\(14 - i)", version: 14 - i, created: Loose("2026-12-10T09:\(30 - i * 4)"), source: i == 1 ? "github" : "archive",
                   strategy: "direct", status: i == 0 ? "active" : "superseded", ref: i == 1 ? "main" : nil, error: nil, canaryPct: nil)
        }
        let domains = [
            HostedDomain(name: a.host ?? "", kind: "default", verified: true, method: nil, records: nil),
            HostedDomain(name: "shop.example.com", kind: "custom", verified: false, method: "cname",
                         records: [DomainRecord(type: "CNAME", name: "shop.example.com", value: a.host ?? "")])
        ]
        return AppDetail(id: a.id, name: a.name, kind: a.kind, running: a.running, host: a.host, db: a.db, current: a.current,
                         canary: nil, standby: nil, needsRedeploy: false, deploys: deploys, domains: domains, diskBytes: 412_000_000)
    }

    func logs(appID: String, kind: String, search: String?) async throws -> [LogLine] {
        await sleep()
        let sample = """
        09:38:02\taccess\tGET / 200 12ms
        09:38:02\taccess\tGET /assets/app.css 200 4ms
        09:38:44\taccess\tGET /old-page 404 3ms
        09:39:01\truntime\tdeploy v14 activated (direct)
        09:39:01\truntime\tsnapshot rs_0013 kept for rollback
        09:39:30\taccess\tPOST /contact 502 31ms
        09:39:31\truntime\thealth: ok
        09:40:05\taccess\tGET /pricing 200 11ms
        """
        return LogLine.parse(sample).filter { l in
            (kind == "all" || l.kind == kind) && (search?.isEmpty ?? true || l.message.localizedCaseInsensitiveContains(search ?? ""))
        }
    }

    func deploy(appID: String, strategy: String) async throws { await sleep() }

    func setRunning(appID: String, running: Bool) async throws {
        await sleep()
        if let i = appsState.firstIndex(where: { $0.id == appID }) { appsState[i].running = running }
    }

    func rollback(appID: String) async throws { await sleep() }

    func addDomain(appID: String, name: String, method: String) async throws -> HostedDomain {
        await sleep()
        return HostedDomain(name: name, kind: "custom", verified: false, method: method,
                            records: [DomainRecord(type: "CNAME", name: name, value: "blog-3f9a1c2b7d.host.rottenapplestore.org"),
                                      DomainRecord(type: "TXT", name: "_redx-challenge.\(name)", value: "rxc_demo_token")])
    }

    func verifyDomain(appID: String, name: String) async throws -> HostedDomain {
        await sleep()
        return HostedDomain(name: name, kind: "custom", verified: true, method: "cname", records: nil)
    }

    func createApp(name: String, kind: String) async throws -> HostedApp {
        await sleep()
        let a = HostedApp(id: "app_\(name)", name: name, kind: kind, running: false, host: "\(name)-3f9a1c2b7d.host.rottenapplestore.org",
                          db: nil, current: nil, health: nil, canaryPct: nil, needsRedeploy: nil)
        appsState.append(a)
        return a
    }

    func databases() async throws -> [DatabaseItem] {
        await sleep()
        return [
            DatabaseItem(id: "t3f9a1c2b7d_players", logical: "players", sizeBytes: 4_400_000_000, boxCount: 3, keyCount: 2),
            DatabaseItem(id: "t3f9a1c2b7d_orders", logical: "orders", sizeBytes: 3_970_000_000, boxCount: 5, keyCount: 1),
            DatabaseItem(id: "t3f9a1c2b7d_sessions", logical: "sessions", sizeBytes: 210_000_000, boxCount: 1, keyCount: 0)
        ]
    }

    func runBoxQL(db: String, query: String) async throws -> BoxQLResult {
        await sleep()
        return BoxQLResult(kind: "get", columns: ["Username", "WalletBalance"],
                           rows: [[Loose("ann_k"), Loose("12480")], [Loose("dray"), Loose("9215")], [Loose("mira_v"), Loose("7090")]],
                           count: 3, access: "index:Level")
    }

    func createDatabase(name: String) async throws { await sleep() }

    func keys() async throws -> [KeyView] {
        await sleep()
        return [
            KeyView(id: "k1", scope: "write", db: "players", prefix: nil, label: "game-server", created: "12 Nov", expires: nil, revoked: nil, status: "active"),
            KeyView(id: "k2", scope: "read", db: "players", prefix: "players:Player", label: "analytics-reader", created: "3 Nov", expires: nil, revoked: nil, status: "active"),
            KeyView(id: "k3", scope: "write", db: "orders", prefix: nil, label: "orders-worker", created: "28 Oct", expires: "in 5 d", revoked: nil, status: "active"),
            KeyView(id: "k4", scope: "read", db: "sessions", prefix: nil, label: "old-ci", created: "2 Sep", expires: nil, revoked: "revoked", status: "revoked")
        ]
    }

    func createKey(db: String, scope: String, prefix: String?, label: String?, ttl: String?) async throws -> String {
        await sleep(); return "rx_demo_not_a_real_key"
    }
    func rotateKey(id: String) async throws -> String { await sleep(); return "rx_demo_not_a_real_key" }
    func revokeKey(id: String) async throws { await sleep() }
    func hostingKeys() async throws -> [KeyView] { await sleep(); return [] }

    func nodes() async throws -> [ComputeNode] {
        await sleep()
        return [
            ComputeNode(id: "n1", name: "vps-fra-01", kind: "CPU", online: true, cpuPct: 38, memPct: 52, cores: 8, memoryGB: 32, detail: ["8 cores", "32 GB", "podman ✓", "tunnel ✓"], lastSeen: nil),
            ComputeNode(id: "n2", name: "gpu-rig-a", kind: "GPU", online: true, cpuPct: 71, memPct: 64, cores: 16, memoryGB: 64, detail: ["24 GB VRAM", "16 cores", "labels: gpu"], lastSeen: nil),
            ComputeNode(id: "n3", name: "home-pc", kind: "PC", online: false, cpuPct: 0, memPct: 0, cores: 8, memoryGB: 32, detail: ["8 cores"], lastSeen: "2 h ago")
        ]
    }

    func billing() async throws -> BillingMe {
        await sleep()
        return BillingMe(enabled: true, active: true, plan: "silver", status: "active", access: "full", interval: "month",
                         periodEnd: Loose("2027-01-12"), portal: true, usage: nil)
    }

    func plans() async throws -> [PlanTier] {
        [PlanTier(id: "basic", name: "Basic", monthlyCents: 2000, trafficGB: 10, storageGB: 1, apps: 1, switches: "2"),
         PlanTier(id: "bronze", name: "Bronze", monthlyCents: 4500, trafficGB: 50, storageGB: 5, apps: 2, switches: "5"),
         PlanTier(id: "silver", name: "Silver", monthlyCents: 6000, trafficGB: 150, storageGB: 20, apps: 4, switches: "10"),
         PlanTier(id: "gold", name: "Gold", monthlyCents: 8000, trafficGB: 500, storageGB: 50, apps: 8, switches: "20"),
         PlanTier(id: "platinum", name: "Platinum", monthlyCents: 9000, trafficGB: 1024, storageGB: 100, apps: 16, switches: "40"),
         PlanTier(id: "emerald", name: "Emerald", monthlyCents: 10000, trafficGB: 5120, storageGB: 500, apps: 32, switches: "∞")]
    }

    func alerts() async throws -> [AlertItem] {
        let now = Date()
        return [
            AlertItem(id: "a1", kind: .deploy, title: "blog deployed", detail: "v14 is live · direct", when: now.addingTimeInterval(-360)),
            AlertItem(id: "a2", kind: .quota, title: "Storage at 66%", detail: "13.2 of 20 GB · Silver", when: now.addingTimeInterval(-3600)),
            AlertItem(id: "a3", kind: .node, title: "home-pc went offline", detail: "No heartbeat for 10 minutes", when: now.addingTimeInterval(-7200)),
            AlertItem(id: "a4", kind: .domain, title: "Domain verified", detail: "shop.example.com → storefront-api", when: now.addingTimeInterval(-18000)),
            AlertItem(id: "a5", kind: .security, title: "New sign-in", detail: "iPhone · trusted device", when: now.addingTimeInterval(-86400)),
            AlertItem(id: "a6", kind: .billing, title: "Renewal in 3 days", detail: "Silver · $60 via App Store", when: now.addingTimeInterval(-172800))
        ]
    }

    func registerForPush(apnsToken: String) async throws {}
}
