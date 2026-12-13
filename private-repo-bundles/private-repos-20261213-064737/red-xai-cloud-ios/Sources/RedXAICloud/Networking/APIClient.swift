import Foundation

protocol HTTPTransport {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse)
}

struct URLSessionTransport: HTTPTransport {
    var session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 20
        c.waitsForConnectivity = false
        return URLSession(configuration: c)
    }()

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        do {
            let (data, resp) = try await session.data(for: request)
            guard let http = resp as? HTTPURLResponse else { throw APIError.transport("Bad response") }
            return (data, http)
        } catch let e as APIError {
            throw e
        } catch {
            throw APIError.transport(error.localizedDescription)
        }
    }
}

/// Where the session token comes from. The Keychain-backed implementation is `SessionTokens`.
protocol TokenProvider: AnyObject {
    var sessionToken: String? { get }
    /// Trusted-device token (`X-RedX-Device`), sent on sign-in calls so the server's 2FA budgets treat this iPhone as known.
    var deviceToken: String? { get }
    /// Swap the refresh token for a new session. Returns false when the user must sign in again.
    func refreshSession(using client: APIClient) async -> Bool
}

final class APIClient {
    let base: URL
    let transport: HTTPTransport
    weak var tokens: TokenProvider?
    private let decoder: JSONDecoder = JSONDecoder()

    init(base: URL = Config.apiBase, transport: HTTPTransport = URLSessionTransport(), tokens: TokenProvider? = nil) {
        self.base = base
        self.transport = transport
        self.tokens = tokens
    }

    func build(_ e: Endpoint) throws -> URLRequest {
        var comps = URLComponents(url: base, resolvingAgainstBaseURL: false)!
        comps.path = e.path
        if !e.query.isEmpty { comps.queryItems = e.query }
        guard let url = comps.url else { throw APIError.transport("Bad URL") }
        var req = URLRequest(url: url)
        req.httpMethod = e.method
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if let body = e.body {
            req.httpBody = body
            req.setValue(e.contentType ?? "application/json", forHTTPHeaderField: "Content-Type")
        }
        switch e.auth {
        case .none: break
        case .flow(let t): req.setValue(t, forHTTPHeaderField: "X-RedX-Flow")
        case .session:
            if let t = tokens?.sessionToken { req.setValue("Bearer \(t)", forHTTPHeaderField: "Authorization") }
        }
        if e.path.hasPrefix("/v1/accounts/login"), let d = tokens?.deviceToken { req.setValue(d, forHTTPHeaderField: "X-RedX-Device") }
        if let c = e.confirm { req.setValue(c, forHTTPHeaderField: "X-RedX-Confirm") }
        return req
    }

    @discardableResult
    func raw(_ e: Endpoint, retryOnExpiry: Bool = true) async throws -> Data {
        if e.provenance == .assumed && !Config.useLiveAPI {
            throw APIError.notImplemented("This feature")
        }
        let (data, http) = try await transport.send(try build(e))
        if (200..<300).contains(http.statusCode) { return data }
        if http.statusCode == 401, e.auth == .session, retryOnExpiry, let tokens, await tokens.refreshSession(using: self) {
            return try await raw(e, retryOnExpiry: false)
        }
        throw APIErrorMapper.map(status: http.statusCode, data: data, headers: http.allHeaderFields)
    }

    func send<T: Decodable>(_ e: Endpoint, as type: T.Type = T.self) async throws -> T {
        let data = try await raw(e)
        do { return try decoder.decode(T.self, from: data) }
        catch { throw APIError.decoding(String(describing: error)) }
    }
}
