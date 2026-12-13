import Foundation

/// Errors the redxd API produces, normalised.
/// Three body shapes exist on the host: flat `{"error":"text"}`, `{"error":"code","message":"text"}` (accounts),
/// and `{"error":{"code","message"}}` (updates/hosted). `ErrorBody` reads all three.
enum APIError: Error, LocalizedError, Equatable {
    case signedOut                        // 401
    case forbidden                        // 403
    case notFound                         // 404
    case planRequired                     // 402 plan_required
    case planReadonly                     // 402 plan_readonly
    case quota(limit: String)             // 402 / 429 quota_exceeded
    case confirmRequired(operation: String) // 428
    case rateLimited(retryAfter: Int?)    // 429
    case server(status: Int, code: String?, message: String?)
    case transport(String)
    case decoding(String)
    case notImplemented(String)           // endpoint is ASSUMED and not live yet

    var errorDescription: String? {
        switch self {
        case .signedOut: return "Your session ended. Sign in again."
        case .forbidden: return "This account can't do that."
        case .notFound: return "Not found."
        case .planRequired: return "A Red-XAI Cloud plan is required for this."
        case .planReadonly: return "Your plan has lapsed: your data is read-only until you renew."
        case .quota(let limit): return "Plan limit reached (\(limit.replacingOccurrences(of: "_", with: " ")))."
        case .confirmRequired: return "This action needs confirmation."
        case .rateLimited(let s): return s.map { "Too many attempts. Try again in \($0)s." } ?? "Too many attempts. Try again shortly."
        case .server(_, _, let m): return m ?? "The server couldn't complete that."
        case .transport(let m): return "Can't reach Red-XAI Cloud. \(m)"
        case .decoding: return "The server sent something unexpected."
        case .notImplemented(let what): return "\(what) isn't available yet."
        }
    }
}

struct ErrorBody: Decodable {
    var code: String?
    var message: String?
    var limit: String?

    private struct Nested: Decodable { var code: String?; var message: String? }
    private enum Keys: String, CodingKey { case error, message, code, limit }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: Keys.self)
        message = try? c.decode(String.self, forKey: .message)
        limit = try? c.decode(String.self, forKey: .limit)
        code = try? c.decode(String.self, forKey: .code)
        if let flat = try? c.decode(String.self, forKey: .error) {
            if code == nil { code = flat }
            if message == nil { message = flat }
        } else if let nested = try? c.decode(Nested.self, forKey: .error) {
            code = nested.code ?? code
            message = nested.message ?? message
        }
    }

    static func parse(_ data: Data) -> ErrorBody? { try? JSONDecoder().decode(ErrorBody.self, from: data) }
}

enum APIErrorMapper {
    static func map(status: Int, data: Data, headers: [AnyHashable: Any]) -> APIError {
        let body = ErrorBody.parse(data)
        let code = body?.code
        switch status {
        case 401: return .signedOut
        case 403: return .forbidden
        case 404: return .notFound
        case 402:
            if code == "quota_exceeded" { return .quota(limit: body?.limit ?? body?.message ?? "quota") }
            if code == "plan_readonly" { return .planReadonly }
            return .planRequired
        case 428: return .confirmRequired(operation: body?.code ?? "")
        case 429:
            if code == "quota_exceeded" { return .quota(limit: body?.limit ?? "traffic_quota") }
            let retry = (headers["Retry-After"] as? String).flatMap(Int.init)
            return .rateLimited(retryAfter: retry)
        default: return .server(status: status, code: code, message: body?.message)
        }
    }
}
