import CryptoKit
import Foundation
import SwiftUI

/// Banner ads from a signed first-party feed (https://rs.red-xai.com/ads/feed.json).
/// No SDKs, no identifiers, no tracking, no impression or click reporting: the app only downloads the feed
/// and ad images from rs.red-xai.com, picks an ad on the device, and opens its link in Safari on tap.
struct AdItem: Codable, Identifiable, Hashable {
    let id: String
    let title: String
    var subtitle: String?
    let image: String          // https://rs.red-xai.com/ads/... (other hosts are ignored)
    let link: String           // https only, opened in Safari
    var monthly: Double = 0    // USD per month the advertiser pays; the weight
    var start: String = ""     // YYYY-MM-DD (inclusive, UTC)
    var end: String = ""       // YYYY-MM-DD (inclusive, UTC)
    var house: Bool? = nil

    var isHouse: Bool { house ?? false }
    var linkURL: URL? { URL(string: link).flatMap { $0.scheme == "https" ? $0 : nil } }
    var imageURL: URL? {
        guard let u = URL(string: image), u.scheme == "https", u.host == AdConfig.host, u.path.hasPrefix("/ads/") else { return nil }
        return u
    }

    func isActive(on now: Date) -> Bool {
        guard let s = AdConfig.day(start), let e = AdConfig.day(end) else { return false }
        return now >= s && now < e.addingTimeInterval(86_400)
    }
}

struct AdFeedPayload: Codable {
    var v: Int
    var issued: String
    var ads: [AdItem]
    var house: [AdItem]?
}

private struct SignedFeed: Codable {
    let payload: String   // base64 of the UTF-8 JSON AdFeedPayload
    let sig: String       // base64 Ed25519 signature over the payload bytes
    let kid: String?
}

@MainActor
final class AdFeed: ObservableObject {
    static let shared = AdFeed()
    @Published private(set) var payload: AdFeedPayload?
    private var lastFetch: Date?
    private let cacheURL = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("adfeed.json")

    private init() {
        if let d = try? Data(contentsOf: cacheURL), let p = AdConfig.verify(d) { payload = p }
    }

    func refresh() async {
        if let l = lastFetch, Date().timeIntervalSince(l) < 1800 { return }
        lastFetch = Date()
        let cfg = URLSessionConfiguration.ephemeral          // no cookies, no shared cache
        cfg.httpCookieAcceptPolicy = .never
        cfg.httpShouldSetCookies = false
        cfg.timeoutIntervalForRequest = 15
        var req = URLRequest(url: AdConfig.feedURL, cachePolicy: .reloadIgnoringLocalCacheData)
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        guard let result = try? await URLSession(configuration: cfg).data(for: req) else { return }
        let (data, resp) = result
        guard (resp as? HTTPURLResponse)?.statusCode == 200, data.count < 512 * 1024,
              let p = AdConfig.verify(data) else { return }
        payload = p
        try? data.write(to: cacheURL, options: .atomic)
    }

    /// Active paid ads, or house ads when nobody is currently paying.
    func candidates(now: Date = Date()) -> [AdItem] {
        let paid = (payload?.ads ?? []).filter { !$0.isHouse && $0.monthly > 0 && $0.isActive(on: now) && $0.linkURL != nil && $0.imageURL != nil }
        if !paid.isEmpty { return paid }
        let house = (payload?.house ?? []).filter { $0.linkURL != nil }
        return house.isEmpty ? AdConfig.bundledHouse : house
    }

    /// Weighted random by monthly amount (pay more, shown more). Paid picks are independent draws, so impressions
    /// track spend; house ads just avoid showing the same one twice in a row.
    func pick(avoiding last: AdItem? = nil) -> AdItem? {
        var c = candidates()
        if c.count > 1, let last, last.isHouse { c.removeAll { $0.id == last.id } }
        return AdConfig.weightedPick(c)
    }
}

enum AdConfig {
    static let host = "rs.red-xai.com"
    static let feedURL = URL(string: "https://rs.red-xai.com/ads/feed.json")!
    static let advertiseURL = URL(string: "https://rs.red-xai.com/advertise")!
    /// Ed25519 public key for feed signatures (the private key stays with JF, never in the app or repo).
    private static let publicKey = "2agLEhB/sEneYKdHusECac+0OGvgYjvkMuODX9HOyhM="

    /// Bundled house ads, used until a feed is loaded or when the feed has no active paid ads and no house list.
    static let bundledHouse: [AdItem] = [
        .init(id: "house-vortex", title: "Red-XAI Vortex", subtitle: "Native desktop app for Windows, macOS and Linux",
              image: "https://rs.red-xai.com/ads/img/house-vortex.png", link: "https://github.com/grimvirusoffical-source/red-xai-vortex/releases/latest", house: true),
        .init(id: "house-portal", title: "Red Secrets Portal", subtitle: "Seal and open messages from any browser",
              image: "https://rs.red-xai.com/ads/img/house-portal.png", link: "https://rs.red-xai.com/", house: true),
        .init(id: "house-infectednation", title: "InfectedNation", subtitle: "Where independent artists get heard",
              image: "https://rs.red-xai.com/ads/img/house-infectednation.png", link: "https://infected-nation.com/", house: true),
        .init(id: "house-frequency", title: "Infected Frequency", subtitle: "GRIM-VIRUS 24/7 radio and community",
              image: "https://rs.red-xai.com/ads/img/house-frequency.png", link: "https://infectedfrequency.red-xai.com/", house: true),
    ]


    static func weightedPick(_ items: [AdItem]) -> AdItem? {
        guard !items.isEmpty else { return nil }
        let weights = items.map { $0.isHouse ? 1.0 : max($0.monthly, 0) }
        let total = weights.reduce(0, +)
        guard total > 0 else { return items.randomElement() }
        var r = Double.random(in: 0..<total)
        for (i, w) in weights.enumerated() {
            if r < w { return items[i] }
            r -= w
        }
        return items.last
    }

    static func verify(_ data: Data) -> AdFeedPayload? {
        guard let f = try? JSONDecoder().decode(SignedFeed.self, from: data),
              let body = Data(base64Encoded: f.payload), let sig = Data(base64Encoded: f.sig),
              let keyData = Data(base64Encoded: publicKey),
              let key = try? Curve25519.Signing.PublicKey(rawRepresentation: keyData),
              key.isValidSignature(sig, for: body) else { return nil }
        return try? JSONDecoder().decode(AdFeedPayload.self, from: body)
    }

    static func day(_ s: String) -> Date? {
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "UTC")
        f.dateFormat = "yyyy-MM-dd"
        return f.date(from: s)
    }
}

extension AdItem {
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        subtitle = try c.decodeIfPresent(String.self, forKey: .subtitle)
        image = try c.decode(String.self, forKey: .image)
        link = try c.decode(String.self, forKey: .link)
        monthly = try c.decodeIfPresent(Double.self, forKey: .monthly) ?? 0
        start = try c.decodeIfPresent(String.self, forKey: .start) ?? ""
        end = try c.decodeIfPresent(String.self, forKey: .end) ?? ""
        house = try c.decodeIfPresent(Bool.self, forKey: .house)
    }
}
