import SwiftUI

struct BillingView: View {
    @Environment(AppState.self) private var app
    @State private var me: BillingMe?
    @State private var plans: [PlanTier] = []
    @State private var error: String?
    private let purchases = PurchaseService()

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                ScreenHeader(eyebrow: "Account", title: "Plan & billing")
                if let error { ErrorBanner(message: error) }
                if let me { current(me) }
                SectionLabel("Plans")
                ForEach(plans) { p in planRow(p, current: me?.plan == p.id) }
                HStack {
                    Button("Restore purchases") { Task { await purchases.restore() } }
                    Spacer()
                    Button("Manage subscription") {
                        if let url = URL(string: "https://apps.apple.com/account/subscriptions") { UIApplication.shared.open(url) }
                    }
                }
                .font(.footnote).foregroundStyle(Theme.red).padding(.top, 4)
                Text("Plans renew monthly through your Apple ID. Cancel any time in Settings → Apple ID → Subscriptions.")
                    .font(.caption2).foregroundStyle(Theme.muted)
            }
            .padding(.horizontal, 16)
        }
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func current(_ me: BillingMe) -> some View {
        let ok = me.access == "full"
        return VStack(alignment: .leading, spacing: 12) {
            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    Label10("Current plan")
                    Text((me.plan ?? "None").capitalized).font(.system(size: 24, weight: .bold))
                }
                Spacer()
                StatusPill(text: ok ? "Active" : (me.status ?? "none"), tone: ok ? .ok : .warn)
            }
            row("Renews", me.periodEnd?.text ?? "n/a")
            row("Interval", me.interval ?? "n/a")
            if me.access == "readonly" {
                Text("Your plan has lapsed. Data is read-only for 3 days, then sites and databases are suspended. Nothing is deleted.")
                    .font(.caption).foregroundStyle(Theme.warn)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading).card(tint: ok ? Theme.ok.opacity(0.3) : Theme.warn.opacity(0.4))
    }

    private func row(_ l: String, _ v: String) -> some View {
        HStack { Text(l).foregroundStyle(Theme.muted); Spacer(); Text(v).font(.system(size: 13, design: .monospaced)) }.font(.footnote)
    }

    private func planRow(_ p: PlanTier, current: Bool) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 8) { Text(p.name).font(.system(size: 15, weight: .semibold)); if current { StatusPill(text: "Current", tone: .bad) } }
                Text("\(p.trafficGB) GB traffic · \(p.storageGB) GB · \(p.apps) apps").font(.system(size: 11.5, design: .monospaced)).foregroundStyle(Theme.muted)
            }
            Spacer()
            VStack(alignment: .trailing) {
                Text(Format.price(p.monthlyCents)).font(.system(size: 17, weight: .semibold, design: .monospaced))
                Text("/ month").font(.caption2).foregroundStyle(Theme.muted)
            }
        }
        .card(tint: current ? Theme.red : Theme.border)
    }

    private func load() async {
        do {
            me = try await app.repo.billing()
            plans = (try? await app.repo.plans()) ?? []
            error = nil
        } catch { self.error = message(for: error) }
    }
}
