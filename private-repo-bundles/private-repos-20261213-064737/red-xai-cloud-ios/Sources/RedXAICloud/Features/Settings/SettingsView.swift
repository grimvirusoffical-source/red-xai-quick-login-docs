import SwiftUI

struct MoreView: View {
    var body: some View {
        List {
            Section {
                NavigationLink { KeysView() } label: { Label("API keys", systemImage: "key") }
                NavigationLink { BillingView() } label: { Label("Plan & billing", systemImage: "creditcard") }
                NavigationLink { AlertsView() } label: { Label("Alerts", systemImage: "bell") }
                NavigationLink { SettingsView() } label: { Label("Settings", systemImage: "gearshape") }
            }
            .listRowBackground(Theme.card)
        }
        .scrollContentBackground(.hidden).screenBackground()
        .navigationTitle("More")
    }
}

struct SettingsView: View {
    @Environment(AppState.self) private var app
    @AppStorage("lockEnabled") private var lockOn = true
    @State private var confirmSignOut = false

    var body: some View {
        List {
            Section {
                HStack(spacing: 12) {
                    Text(String((app.account?.username ?? "?").prefix(2)).uppercased())
                        .font(.system(size: 18, weight: .bold)).frame(width: 48, height: 48)
                        .background(Theme.raised).clipShape(Circle()).overlay(Circle().stroke(Theme.border))
                    VStack(alignment: .leading, spacing: 2) {
                        Text(app.account?.username ?? "Signed in").font(.system(size: 16, weight: .semibold))
                        Text("\(app.account?.email ?? "") · 2FA on").font(.caption).foregroundStyle(Theme.muted)
                    }
                }
            }.listRowBackground(Theme.card)

            Section("Security") {
                Toggle(isOn: $lockOn) { Label("\(BiometricGate.biometryName) lock", systemImage: "faceid") }
                Label("Risky actions ask \(BiometricGate.biometryName)", systemImage: "key.viewfinder")
                Link(destination: URL(string: "https://red-xai.com")!) { Label("Two-step verification", systemImage: "checkmark.shield") }
            }.listRowBackground(Theme.card)

            Section("App") {
                LabeledContent("Server", value: Config.apiBase.host ?? "")
                LabeledContent("Mode", value: Config.useLiveAPI ? "Live" : "Demo data")
                LabeledContent("Version", value: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "1.0")
            }.listRowBackground(Theme.card)

            Section {
                Button("Sign out of this iPhone", role: .destructive) { confirmSignOut = true }
            }.listRowBackground(Theme.card)
        }
        .scrollContentBackground(.hidden).screenBackground()
        .navigationTitle("Settings")
        .confirmationDialog("Sign out of Red-XAI Cloud on this iPhone?", isPresented: $confirmSignOut, titleVisibility: .visible) {
            Button("Sign out", role: .destructive) { Task { await app.signOut() } }
        }
    }
}
