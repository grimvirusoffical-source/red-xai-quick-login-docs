import SwiftUI

struct AlertsView: View {
    @Environment(AppState.self) private var app
    @State private var items: [AlertItem] = []
    @State private var error: String?
    @AppStorage("push.deploy") private var pushDeploy = true
    @AppStorage("push.down") private var pushDown = true
    @AppStorage("push.quota") private var pushQuota = true
    @AppStorage("push.billing") private var pushBilling = true

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                ScreenHeader(eyebrow: "Notifications", title: "Alerts")
                if let error { ErrorBanner(message: error) }
                VStack(spacing: 0) {
                    ForEach(items) { a in
                        AlertRow(alert: a)
                        if a.id != items.last?.id { Divider().overlay(Theme.border) }
                    }
                    if items.isEmpty { Text("Nothing yet.").font(.footnote).foregroundStyle(Theme.muted).padding(.vertical, 12) }
                }.card()
                SectionLabel("Push me when")
                VStack(spacing: 0) {
                    Toggle("Deploy finished or failed", isOn: $pushDeploy).padding(.vertical, 8)
                    Divider().overlay(Theme.border)
                    Toggle("Site or node goes down", isOn: $pushDown).padding(.vertical, 8)
                    Divider().overlay(Theme.border)
                    Toggle("Quota past 80%", isOn: $pushQuota).padding(.vertical, 8)
                    Divider().overlay(Theme.border)
                    Toggle("Renewal or payment problem", isOn: $pushBilling).padding(.vertical, 8)
                }.card()
                Text("Push alerts need a one-time permission and a server-side sender. Until that ships, alerts refresh when you open the app.")
                    .font(.caption2).foregroundStyle(Theme.muted)
            }
            .padding(.horizontal, 16)
        }
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        do { items = try await app.repo.alerts(); error = nil } catch { self.error = message(for: error) }
    }
}
