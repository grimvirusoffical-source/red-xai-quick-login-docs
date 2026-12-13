import StoreKit
import SwiftUI
import UIKit

/// Red Secrets Plus: one auto-renewing monthly subscription (StoreKit 2).
/// Plus removes ad banners and unlocks the alternate app icons. Encryption is identical for everyone.
@MainActor
final class PlusStore: ObservableObject {
    static let shared = PlusStore()
    static let productID = "com.redxai.secretsxai.plus.monthly"
    static let fallbackPrice = "$4.99"
    static let termsURL = URL(string: "https://www.apple.com/legal/internet-services/itunes/dev/stdeula/")!
    static let privacyURL = URL(string: "https://rs.red-xai.com/privacy")!

    @Published private(set) var product: Product?
    @Published private(set) var isPlus = false
    @Published private(set) var expires: Date?
    @Published private(set) var willRenew = true
    @Published private(set) var loaded = false
    @Published var busy = false
    @Published var message: String?

    private var updates: Task<Void, Never>?

    private init() {
        updates = Task.detached(priority: .background) {
            for await result in Transaction.updates {
                if case .verified(let t) = result { await t.finish() }
                await PlusStore.shared.refresh()
            }
        }
    }

    var priceText: String { product?.displayPrice ?? Self.fallbackPrice }

    func start() async {
        await loadProduct()
        await refresh()
    }

    func loadProduct() async {
        if product == nil { product = try? await Product.products(for: [Self.productID]).first }
    }

    /// Status check: current verified, unrevoked, unexpired entitlement for the Plus product.
    func refresh() async {
        if ScreenshotMode.scene == "plus-active" { isPlus = true; loaded = true; return }
        var active = false
        var exp: Date?
        for await r in Transaction.currentEntitlements {
            guard case .verified(let t) = r, t.productID == Self.productID, t.revocationDate == nil else { continue }
            if let e = t.expirationDate, e < Date() { continue }
            active = true
            exp = t.expirationDate
        }
        if active, let statuses = try? await product?.subscription?.status {
            for s in statuses {
                if case .verified(let info) = s.renewalInfo, info.currentProductID == Self.productID { willRenew = info.willAutoRenew }
            }
        }
        isPlus = active
        expires = exp
        loaded = true
        if !active { AppIcons.resetIfNeeded() }
    }

    func purchase() async {
        await loadProduct()
        guard let product else { message = "The App Store isn't reachable right now. Please try again in a moment."; return }
        busy = true
        defer { busy = false }
        do {
            switch try await product.purchase() {
            case .success(let v):
                if case .verified(let t) = v { await t.finish(); await refresh() }
                else { message = "The App Store couldn't verify this purchase." }
            case .pending: message = "Your purchase is waiting for approval."
            case .userCancelled: break
            @unknown default: break
            }
        } catch {
            message = error.localizedDescription
        }
    }

    func restore() async {
        busy = true
        defer { busy = false }
        do { try await AppStore.sync() } catch {
            if case .userCancelled? = error as? StoreKitError { return }
            message = error.localizedDescription
            return
        }
        await refresh()
        message = isPlus ? "Red Secrets Plus is active on this device." : "No active Red Secrets Plus subscription was found for this Apple Account."
    }
}

/// Plus extra: alternate app icons (a discreet "Stealth" icon and a "Gold" icon).
enum AppIcons {
    struct Option: Identifiable { let id: String?; let name: String; let preview: String }
    static let options: [Option] = [
        .init(id: nil, name: "Classic", preview: "IconPreviewClassic"),
        .init(id: "AppIconStealth", name: "Stealth", preview: "IconPreviewStealth"),
        .init(id: "AppIconGold", name: "Gold", preview: "IconPreviewGold"),
    ]
    @MainActor static var current: String? { UIApplication.shared.alternateIconName }
    @MainActor static func set(_ id: String?) {
        guard UIApplication.shared.supportsAlternateIcons, UIApplication.shared.alternateIconName != id else { return }
        UIApplication.shared.setAlternateIconName(id) { _ in }
    }
    @MainActor static func resetIfNeeded() {
        if UIApplication.shared.alternateIconName != nil { set(nil) }
    }
}
