import Foundation

/// How the request is authenticated.
enum AuthMode: Equatable {
    case none
    /// Mid sign-in: the short-lived flow token from `login` goes in `X-RedX-Flow`.
    case flow(String)
    /// Signed-in account session (`rxs1.` token) as `Authorization: Bearer`.
    case session
}

/// Whether the route was read from the redxd/Host source (`verified`) or is a proposal that needs a server change (`assumed`).
/// Every endpoint in `RedXAPI` carries one so the spec, the code and the open questions agree.
enum Provenance { case verified, assumed }

struct Endpoint {
    var method: String
    var path: String
    var query: [URLQueryItem] = []
    var body: Data? = nil
    var contentType: String? = "application/json"
    var auth: AuthMode = .session
    /// Dangerous operations need `X-RedX-Confirm: <operation-id>` (see host/danger.go).
    var confirm: String? = nil
    var provenance: Provenance = .verified
}

/// Every route the app uses, one place, mapped 1:1 in docs/API-MAP.md.
/// Source for "verified": RedX `host/acct`, `host/apps_api.go`, `host/tenant.go`, `host/billing_api.go`, `host/danger.go`.
enum RedXAPI {
    private static func json<T: Encodable>(_ v: T) -> Data? { try? JSONEncoder().encode(v) }
    private static func enc(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? s }

    // MARK: Accounts (host/acct/service.go, mounted at /v1/accounts)

    static func rules() -> Endpoint { Endpoint(method: "GET", path: "/v1/accounts/rules", auth: .none) }

    static func login(login: String, password: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/accounts/login", body: json(["login": login, "password": password]), auth: .none)
    }

    /// method = "totp" with a code, or place a phone call first with `loginCall` and then submit the spoken code with method "call".
    static func login2FA(flow: String, method: String, code: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/accounts/login/2fa", body: json(["method": method, "code": code]), auth: .flow(flow))
    }

    static func loginCall(flow: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/accounts/login/call", body: Data("{}".utf8), auth: .flow(flow))
    }

    static func refresh(refreshToken: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/accounts/token",
                 body: json(["grant_type": "refresh_token", "refresh_token": refreshToken]), auth: .none)
    }

    static func me() -> Endpoint { Endpoint(method: "GET", path: "/v1/accounts/me") }
    static func logout() -> Endpoint { Endpoint(method: "POST", path: "/v1/accounts/logout", body: Data("{}".utf8)) }

    // MARK: Hosted apps (host/apps_api.go, /v1/hosted)

    static func apps() -> Endpoint { Endpoint(method: "GET", path: "/v1/hosted/apps") }
    static func app(_ id: String) -> Endpoint { Endpoint(method: "GET", path: "/v1/hosted/apps/\(enc(id))") }

    struct CreateApp: Encodable { var name: String; var kind: String; var db: String? }
    static func createApp(_ b: CreateApp) -> Endpoint { Endpoint(method: "POST", path: "/v1/hosted/apps", body: json(b)) }

    static func deleteApp(_ id: String) -> Endpoint {
        Endpoint(method: "DELETE", path: "/v1/hosted/apps/\(enc(id))", confirm: "deleteHostedApp")
    }

    struct DeployBody: Encodable {
        var source: String        // "github" | "image" (archive upload uses deployArchive)
        var repo: String? = nil
        var ref: String? = nil
        var image: String? = nil
        var dockerfile: String? = nil
        var strategy: String = "direct"   // direct | canary | blue_green
        var canaryPct: Int? = nil
    }
    static func deploy(_ id: String, _ b: DeployBody) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/deploy", body: json(b))
    }
    static func deployArchive(_ id: String, zip: Data, strategy: String = "direct") -> Endpoint {
        Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/archive",
                 query: [URLQueryItem(name: "strategy", value: strategy)], body: zip, contentType: "application/zip")
    }
    static func deploys(_ id: String) -> Endpoint { Endpoint(method: "GET", path: "/v1/hosted/apps/\(enc(id))/deploys") }
    static func rollback(_ id: String) -> Endpoint { Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/rollback", body: Data("{}".utf8)) }
    static func promote(_ id: String) -> Endpoint { Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/promote", body: Data("{}".utf8)) }
    static func start(_ id: String) -> Endpoint { Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/start", body: Data("{}".utf8)) }
    static func stop(_ id: String) -> Endpoint { Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/stop", body: Data("{}".utf8)) }
    static func health(_ id: String) -> Endpoint { Endpoint(method: "GET", path: "/v1/hosted/apps/\(enc(id))/health") }
    static func usage(_ id: String) -> Endpoint { Endpoint(method: "GET", path: "/v1/hosted/apps/\(enc(id))/usage") }

    static func logs(_ id: String, kind: String, search: String?) -> Endpoint {
        var q = [URLQueryItem(name: "kind", value: kind)]
        if let search, !search.isEmpty { q.append(URLQueryItem(name: "q", value: search)) }
        return Endpoint(method: "GET", path: "/v1/hosted/apps/\(enc(id))/logs", query: q)
    }

    static func domains(_ id: String) -> Endpoint { Endpoint(method: "GET", path: "/v1/hosted/apps/\(enc(id))/domains") }
    static func addDomain(_ id: String, name: String, method: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/domains", body: json(["name": name, "method": method]))
    }
    static func verifyDomain(_ id: String, name: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/hosted/apps/\(enc(id))/domains/\(enc(name))/verify", body: Data("{}".utf8))
    }
    static func removeDomain(_ id: String, name: String) -> Endpoint {
        Endpoint(method: "DELETE", path: "/v1/hosted/apps/\(enc(id))/domains/\(enc(name))")
    }

    static func putEnv(_ id: String, vars: [String: String]) -> Endpoint {
        Endpoint(method: "PUT", path: "/v1/hosted/apps/\(enc(id))/env", body: json(["vars": vars]))
    }
    static func putSecret(_ id: String, name: String, value: String) -> Endpoint {
        Endpoint(method: "PUT", path: "/v1/hosted/apps/\(enc(id))/secrets/\(enc(name))", body: json(["value": value]))
    }

    // MARK: Databases and keys (host/tenant.go, host/server.go)

    static func databases() -> Endpoint { Endpoint(method: "GET", path: "/v1/dbs") }
    static func createDatabase(name: String) -> Endpoint { Endpoint(method: "POST", path: "/v1/dbs", body: json(["name": name])) }
    static func dropDatabase(_ physical: String) -> Endpoint {
        Endpoint(method: "DELETE", path: "/v1/db/\(enc(physical))", query: [URLQueryItem(name: "confirm", value: physical)], confirm: "deleteDatabase")
    }
    static func boxql(db: String, query: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/db/\(enc(db))/bx", body: json(["q": query]))
    }
    static func hostingActivity() -> Endpoint { Endpoint(method: "GET", path: "/v1/hosting/activity") }

    static func keys() -> Endpoint { Endpoint(method: "GET", path: "/v1/keys") }
    struct CreateKey: Encodable { var db: String; var scope: String; var prefix: String?; var label: String?; var ttl: String? }
    static func createKey(_ b: CreateKey) -> Endpoint { Endpoint(method: "POST", path: "/v1/keys", body: json(b), confirm: "createKey") }
    static func rotateKey(_ id: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/keys/\(enc(id))/rotate", body: Data("{}".utf8), confirm: "rotateKey")
    }
    static func revokeKey(_ id: String) -> Endpoint { Endpoint(method: "DELETE", path: "/v1/keys/\(enc(id))", confirm: "revokeKey") }

    // MARK: Billing (host/billing_api.go; Stripe on the web, see docs/APP-STORE.md for in-app rules)

    static func plans() -> Endpoint { Endpoint(method: "GET", path: "/v1/billing/plans", auth: .none) }
    static func billingMe() -> Endpoint { Endpoint(method: "GET", path: "/v1/billing/me") }
    static func billingPortal() -> Endpoint { Endpoint(method: "POST", path: "/v1/billing/portal", body: Data("{}".utf8)) }
    static func hostingSwitch(on: Bool) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/billing/hosting", body: json(["action": on ? "on" : "off"]))
    }

    // MARK: ASSUMED: needs server work before the app can use it

    /// Register an APNs token for push alerts. No device-registration route exists in redxd today.
    static func registerDevice(apnsToken: String, environment: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/devices", body: json(["apns_token": apnsToken, "env": environment, "platform": "ios"]), provenance: .assumed)
    }
    static func unregisterDevice(id: String) -> Endpoint {
        Endpoint(method: "DELETE", path: "/v1/devices/\(enc(id))", provenance: .assumed)
    }

    /// Account alert feed. Today a tenant has `GET /v1/hosting/activity` (per-database request/error/denied counts) only.
    static func alerts(since: String?) -> Endpoint {
        Endpoint(method: "GET", path: "/v1/alerts", query: since.map { [URLQueryItem(name: "since", value: $0)] } ?? [], provenance: .assumed)
    }

    /// Compute pool for a customer account. The node fleet exists in the Host panel (oRPC `/api/rpc`, cookie session);
    /// there is no token-authenticated REST surface for it yet.
    static func nodes() -> Endpoint { Endpoint(method: "GET", path: "/v1/compute/nodes", provenance: .assumed) }
    static func nodeCreate(name: String, kind: String, labels: String?) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/compute/nodes", body: json(["name": name, "kind": kind, "labels": labels ?? ""]), provenance: .assumed)
    }

    /// Account-level hosting key (separate from per-database file keys).
    static func hostingKeys() -> Endpoint { Endpoint(method: "GET", path: "/v1/keys/hosting", provenance: .assumed) }
    static func createHostingKey(label: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/keys/hosting", body: json(["label": label]), confirm: "createKey", provenance: .assumed)
    }

    /// App Store Server API receipt hand-off, so the host can grant the matching plan after an in-app purchase.
    static func attachStoreTransaction(signedTransaction: String) -> Endpoint {
        Endpoint(method: "POST", path: "/v1/billing/apple/transaction", body: json(["signed_transaction": signedTransaction]), provenance: .assumed)
    }
}
