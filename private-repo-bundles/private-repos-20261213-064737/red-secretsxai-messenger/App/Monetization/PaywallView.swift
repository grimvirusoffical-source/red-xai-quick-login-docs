import StoreKit
import SwiftUI

/// Red Secrets Plus paywall and subscription status (guideline 3.1.2 disclosures included).
struct PaywallView: View {
    @ObservedObject private var store = PlusStore.shared
    @Environment(\.dismiss) private var dismiss
    @State private var manage = false
    @State private var icon: String? = nil

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    Image(systemName: store.isPlus ? "checkmark.seal.fill" : "crown.fill")
                        .font(.system(size: 44)).foregroundStyle(Brand.red)
                    Text("Red Secrets Plus").font(.title2.bold())
                    Text(store.isPlus ? "Thanks for supporting Red-SecretsXAI." : "Keep it clean and support independent development.")
                        .font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity).padding(.vertical, 8)
                .listRowBackground(Color.clear)
            }

            Section("What you get") {
                Label("No ad banners anywhere in the app", systemImage: "rectangle.slash")
                Label("Plus app icons: Stealth and Gold", systemImage: "app.badge")
                Label("Supports new features and upkeep", systemImage: "heart")
                Text("Encryption, pairing, Lite, Full QR, files and the timed viewer work the same for everyone, with or without Plus.")
                    .font(.footnote).foregroundStyle(.secondary)
            }

            if store.isPlus {
                Section("Your subscription") {
                    LabeledContent("Status", value: "Active")
                    if let e = store.expires {
                        LabeledContent(store.willRenew ? "Renews" : "Ends", value: e.formatted(date: .abbreviated, time: .omitted))
                    }
                    Button("Manage subscription") { manage = true }
                }
                Section("App icon") {
                    ForEach(AppIcons.options) { o in
                        Button { AppIcons.set(o.id); icon = o.id } label: {
                            HStack {
                                Image(o.preview).resizable().frame(width: 44, height: 44).clipShape(RoundedRectangle(cornerRadius: 10))
                                Text(o.name).foregroundStyle(.primary)
                                Spacer()
                                if icon == o.id { Image(systemName: "checkmark").foregroundStyle(Brand.red) }
                            }
                        }
                    }
                }
            } else {
                Section {
                    Button {
                        Task { await store.purchase() }
                    } label: {
                        VStack(spacing: 2) {
                            Text(store.busy ? "Working…" : "Subscribe for \(store.priceText)/month").font(.headline)
                            Text("Auto-renews monthly. Cancel anytime.").font(.caption)
                        }
                        .frame(maxWidth: .infinity).padding(.vertical, 6)
                    }
                    .buttonStyle(.borderedProminent).tint(Brand.red)
                    .disabled(store.busy)
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("plus.subscribe")
                }
            }

            Section {
                Button("Restore Purchases") { Task { await store.restore() } }.disabled(store.busy)
            }

            Section {
                Text(Self.terms(price: store.priceText))
                    .font(.caption2).foregroundStyle(.secondary)
                HStack {
                    Link("Terms of Use (EULA)", destination: PlusStore.termsURL)
                    Spacer()
                    Link("Privacy Policy", destination: PlusStore.privacyURL)
                }
                .font(.caption)
            }
        }
        .navigationTitle("Red Secrets Plus")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } } }
        .manageSubscriptionsSheet(isPresented: $manage)
        .alert("Red Secrets Plus", isPresented: Binding(get: { store.message != nil }, set: { if !$0 { store.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: { Text(store.message ?? "") }
        .task { icon = AppIcons.current; await store.start() }
    }

    /// Subscription terms shown next to the purchase button (App Store Review Guideline 3.1.2).
    static func terms(price: String) -> String {
        """
        Red Secrets Plus is an auto-renewable subscription. Length: 1 month. Price: \(price) per month (or the equivalent in your local currency). \
        Payment is charged to your Apple Account when you confirm the purchase. The subscription renews automatically each month at the same price \
        unless it is canceled at least 24 hours before the end of the current period, and your account is charged for the renewal within the 24 hours \
        before the current period ends. You can manage or cancel the subscription at any time in your Apple Account settings (Settings > your name > \
        Subscriptions). Canceling stops future renewals; the current period stays active until it ends. Restore Purchases re-checks an existing \
        subscription on this device.
        """
    }
}
