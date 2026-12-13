import RSXKit
import Foundation

enum AppConfig {
    static let teamID = "NZPU8H843J"
    static let appGroup = "group.com.redxai.secretsxai"
    static let keychainGroup = "NZPU8H843J.com.redxai.secretsxai.shared"
    static let portalHost = "rs.red-xai.com"
    static let urlScheme = "redsecrets"
    static let revealSeconds = 8
    /// Full (Argon2id 256 MiB) is only attempted inside the Messages drawer when this much is free.
    static let fullInDrawerMinFreeBytes: UInt64 = 420 * 1024 * 1024

    static var groupURL: URL {
        FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup)
            ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
    }
}

/// In-app routes (custom scheme). Universal links are parsed by RSXKit.PortalLink.
enum AppRoute: Equatable {
    case composeFull(chat: String)
    case composeFiles(chat: String)
    case readQRInbox(file: String)
    case pair
    case readQR
    case liteToken(String)
    case home

    var url: URL {
        var c = URLComponents()
        c.scheme = AppConfig.urlScheme
        switch self {
        case .composeFull(let chat): c.host = "compose-full"; c.queryItems = [.init(name: "chat", value: chat)]
        case .composeFiles(let chat): c.host = "compose-files"; c.queryItems = [.init(name: "chat", value: chat)]
        case .readQRInbox(let f): c.host = "read-qr"; c.queryItems = [.init(name: "inbox", value: f)]
        case .pair: c.host = "pair"
        case .readQR: c.host = "qr"
        case .liteToken(let t): c.host = "m"; c.fragment = t
        case .home: c.host = "home"
        }
        return c.url!
    }

    static func parse(_ url: URL) -> AppRoute? {
        if url.scheme == AppConfig.urlScheme {
            let q = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
            func v(_ n: String) -> String? { q.first { $0.name == n }?.value }
            switch url.host {
            case "compose-full": return v("chat").map { .composeFull(chat: $0) }
            case "compose-files": return v("chat").map { .composeFiles(chat: $0) }
            case "read-qr": return v("inbox").map { .readQRInbox(file: $0) }
            case "pair": return .pair
            case "qr": return .readQR
            case "m": return url.fragment.map { .liteToken($0) }
            default: return .home
            }
        }
        switch PortalLink.parse(url) {
        case .lite(let t)?: return .liteToken(t)
        case .pair?: return .pair
        case .readQR?: return .readQR
        case .install?: return .home
        case nil: return nil
        }
    }
}
