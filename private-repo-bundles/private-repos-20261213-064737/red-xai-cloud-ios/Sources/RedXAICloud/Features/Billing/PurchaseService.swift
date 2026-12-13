import Foundation
import StoreKit

/// In-app purchase of hosting plans (StoreKit 2).
///
/// Apple's rules: a digital service sold inside the app must use In-App Purchase (guideline 3.1.1), so each plan tier has a
/// matching auto-renewable subscription product here. The product IDs below are ASSUMED and must be created in App Store Connect.
/// The signed transaction is handed to the host (`RedXAPI.attachStoreTransaction`, ASSUMED) which verifies it with the App Store
/// Server API and grants the plan on the RedX account. Existing Stripe subscribers keep working: the app only shows their status
/// (guideline 3.1.3(b) multiplatform services) and never links out to buy from inside the app unless the storefront rules allow it.
@MainActor
final class PurchaseService {
    static let productIDs: [String: String] = [
        "basic": "com.redxai.cloud.plan.basic.monthly",
        "bronze": "com.redxai.cloud.plan.bronze.monthly",
        "silver": "com.redxai.cloud.plan.silver.monthly",
        "gold": "com.redxai.cloud.plan.gold.monthly",
        "platinum": "com.redxai.cloud.plan.platinum.monthly",
        "emerald": "com.redxai.cloud.plan.emerald.monthly"
    ]

    /// `purchased` carries the open transaction: call `finish()` on it only after the host has granted the plan,
    /// so a failed hand-off is retried from `Transaction.updates` instead of being lost.
    enum Outcome { case purchased(signedTransaction: String, transaction: Transaction), pending, cancelled }

    func products() async -> [Product] {
        (try? await Product.products(for: Array(Self.productIDs.values))) ?? []
    }

    func purchase(_ product: Product) async throws -> Outcome {
        switch try await product.purchase() {
        case .success(let verification):
            switch verification {
            case .verified(let tx):
                return .purchased(signedTransaction: verification.jwsRepresentation, transaction: tx)
            case .unverified:
                throw APIError.server(status: 0, code: "unverified", message: "The App Store couldn't verify that purchase.")
            }
        case .pending: return .pending
        case .userCancelled: return .cancelled
        @unknown default: return .cancelled
        }
    }

    func restore() async {
        try? await AppStore.sync()
    }
}
