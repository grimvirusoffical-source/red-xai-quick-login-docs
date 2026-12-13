import Foundation

/// A JSON scalar that may arrive as a string, number or bool (some redxd fields are loosely typed).
struct Loose: Codable, Equatable, Hashable {
    var text: String
    init(_ text: String) { self.text = text }
    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let s = try? c.decode(String.self) { text = s }
        else if let i = try? c.decode(Int64.self) { text = String(i) }
        else if let d = try? c.decode(Double.self) { text = String(d) }
        else if let b = try? c.decode(Bool.self) { text = b ? "true" : "false" }
        else { text = "" }
    }
    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(text)
    }
}

// MARK: Accounts

struct TwoFactorFlags: Codable, Equatable { var totp: Bool; var call: Bool }

struct AccountView: Codable, Equatable, Identifiable {
    var id: String
    var username: String
    var email: String?
    var firstName: String?
    var lastName: String?
    var roles: [String]?
    var twoFactor: TwoFactorFlags?
    var phone: String?          // already masked by the server: ••••4417
}

struct MethodFlags: Codable, Equatable { var totp: Bool?; var call: Bool?; var sms: Bool? }

/// Response of `login`, `login/2fa`, `login/call` and `token`.
/// `next` is `2fa` (flow token + methods), `2fa_setup_email` (finish enrolment from the emailed link), or `done` (session).
struct LoginResponse: Codable, Equatable {
    var next: String?
    var token: String?
    var kind: String?
    var methods: MethodFlags?
    var refresh: String?
    var refreshExpiresMs: Int64?
    var expiresMs: Int64?
    var account: AccountView?
    var device: String?
    var email: String?
    var message: String?
    var calling: Bool?
    var phone: String?
}

// MARK: Hosted apps

struct HostedApp: Codable, Equatable, Identifiable, Hashable {
    var id: String
    var name: String
    var kind: String                // static | container | process
    var running: Bool
    var host: String?               // default hostname
    var db: String?                 // bound database (logical name)
    var current: String?            // current deploy id
    var health: Loose?
    var canaryPct: Int?
    var needsRedeploy: Bool?
}

struct AppLimits: Codable, Equatable {
    var apps: Int?
    var cpu: Double?
    var memoryMB: Int?
    var diskMB: Int?
    var logDays: Int?
    var domains: Int?
}

struct AppsUsage: Codable, Equatable { var apps: Int; var diskBytes: Int64; var running: Int }

struct AppsList: Codable, Equatable {
    var apps: [HostedApp]
    var limits: AppLimits?
    var usage: AppsUsage?
    var access: String?             // full | readonly | none | operator
    var suspended: Bool?
    var readonly: Bool?
}

struct Deploy: Codable, Equatable, Identifiable, Hashable {
    var id: String
    var version: Int?
    var created: Loose?
    var source: String?
    var strategy: String?
    var status: String?
    var ref: String?
    var error: String?
    var canaryPct: Int?
}

struct DomainRecord: Codable, Equatable, Hashable { var type: String; var name: String; var value: String }

struct HostedDomain: Codable, Equatable, Identifiable, Hashable {
    var name: String
    var kind: String                // default | custom
    var verified: Bool
    var method: String?             // cname | txt | http
    var records: [DomainRecord]?
    var id: String { name }
}

struct AppDetail: Codable, Equatable {
    var id: String
    var name: String
    var kind: String
    var running: Bool
    var host: String?
    var db: String?
    var current: String?
    var canary: String?
    var standby: String?
    var needsRedeploy: Bool?
    var deploys: [Deploy]?
    var domains: [HostedDomain]?
    var diskBytes: Int64?
}

struct LogLine: Equatable, Identifiable, Hashable {
    var id = UUID()
    var time: String
    var kind: String                // runtime | access
    var message: String

    /// Server format: `time \t kind \t message` per line.
    static func parse(_ text: String) -> [LogLine] {
        text.split(separator: "\n", omittingEmptySubsequences: true).map { line in
            let p = line.split(separator: "\t", maxSplits: 2, omittingEmptySubsequences: false).map(String.init)
            if p.count == 3 { return LogLine(time: p[0], kind: p[1], message: p[2]) }
            return LogLine(time: "", kind: "runtime", message: String(line))
        }
    }
}

// MARK: Databases and keys

struct DatabaseList: Codable, Equatable {
    var dbs: [String]               // physical names
    var logical: [String: String]?  // physical -> logical
    var readonly: Bool?
    var suspended: Bool?
}

struct DatabaseItem: Equatable, Identifiable, Hashable {
    var id: String                  // physical name
    var logical: String
    var sizeBytes: Int64?
    var boxCount: Int?
    var keyCount: Int?
}

struct BoxQLResult: Codable, Equatable {
    var kind: String?
    var columns: [String]?
    var rows: [[Loose]]?
    var count: Int?
    var access: String?
}

struct KeyView: Codable, Equatable, Identifiable, Hashable {
    var id: String
    var scope: String               // read | write | admin
    var db: String
    var prefix: String?
    var label: String?
    var created: String?
    var expires: String?
    var revoked: String?
    var status: String              // active | expired | revoked ...
}

struct KeyList: Codable, Equatable { var keys: [KeyView] }

/// Returned once on create/rotate; the secret is never stored on the host in the clear and must not be logged.
struct NewKey: Codable, Equatable { var id: String?; var key: String?; var token: String? }

// MARK: Billing

struct PlanQuota: Codable, Equatable {
    var trafficBytes: Int64?
    var storageBytes: Int64?
    var hostSwitches: Int?          // -1 = unlimited
}

struct BillingUsage: Codable, Equatable {
    var tier: String?
    var interval: String?
    var quota: PlanQuota?
    var trafficBytes: Int64?
    var storageBytes: Int64?
    var hostSwitches: Int?
    var hostedOn: Bool?
}

struct BillingMe: Codable, Equatable {
    var enabled: Bool?
    var active: Bool?
    var plan: String?
    var status: String?
    var access: String?             // full | readonly | suspended | none
    var interval: String?
    var periodEnd: Loose?
    var portal: Bool?
    var usage: BillingUsage?
}

// MARK: Presentation models used by the mock repository and by views

struct PlanTier: Equatable, Identifiable, Hashable {
    var id: String                  // basic | bronze | silver | gold | platinum | emerald
    var name: String
    var monthlyCents: Int
    var trafficGB: Int
    var storageGB: Int
    var apps: Int
    var switches: String
}

struct ComputeNode: Equatable, Identifiable, Hashable {
    var id: String
    var name: String
    var kind: String                // CPU | GPU | PC | VPS
    var online: Bool
    var cpuPct: Int
    var memPct: Int
    var cores: Int
    var memoryGB: Int
    var detail: [String]
    var lastSeen: String?
}

struct AlertItem: Equatable, Identifiable, Hashable {
    enum Kind: String { case deploy, quota, node, domain, security, billing }
    var id: String
    var kind: Kind
    var title: String
    var detail: String
    var when: Date
}

struct DashboardSnapshot: Equatable {
    var username: String
    var planName: String
    var access: String
    var sitesLive: Int
    var sitesMax: Int
    var databases: Int
    var nodesOnline: Int
    var nodesTotal: Int
    var trafficUsed: Int64
    var trafficCap: Int64
    var storageUsed: Int64
    var storageCap: Int64
    var switchesUsed: Int
    var switchesCap: Int
    var requests7d: [Double]
    var recent: [AlertItem]
}
