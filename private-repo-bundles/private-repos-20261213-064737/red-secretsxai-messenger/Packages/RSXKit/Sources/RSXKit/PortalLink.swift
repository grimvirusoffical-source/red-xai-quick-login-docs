import Foundation

/// "Red Secrets Portal" links on https://rs.red-xai.com. Nothing secret is ever in the path or query;
/// message data rides in the #fragment, which browsers and link previews do not send to the server.
public enum PortalLink: Equatable {
    case install                 // https://rs.red-xai.com/            -> TestFlight page if not installed
    case lite(String)            // https://rs.red-xai.com/m#RXR1....  (opens the app's reader)
    case pair                    // https://rs.red-xai.com/pair        (opens the pairing screen)
    case readQR                  // https://rs.red-xai.com/qr          (opens Read RedXAI QR)

    public static let host = "rs.red-xai.com"
    public static let maxMessageURLLength = 5000   // MSMessage.url limit

    public var url: URL {
        switch self {
        case .install: return URL(string: "https://\(PortalLink.host)/")!
        case .lite(let token): return URL(string: "https://\(PortalLink.host)/m#\(token)")!
        case .pair: return URL(string: "https://\(PortalLink.host)/pair")!
        case .readQR: return URL(string: "https://\(PortalLink.host)/qr")!
        }
    }

    public static func parse(_ url: URL) -> PortalLink? {
        if url.scheme == "redsecrets" {   // in-app fallback scheme
            switch url.host {
            case "pair": return .pair
            case "qr": return .readQR
            case "m": return url.fragment.map { .lite($0) }
            default: return .install
            }
        }
        guard url.scheme == "https", url.host == host else { return nil }
        switch url.path {
        case "/m": return url.fragment.flatMap { LiteToken.decode($0) != nil ? .lite($0) : nil }
        case "/pair": return .pair
        case "/qr": return .readQR
        default: return .install
        }
    }
}
