import SwiftUI

struct DashboardView: View {
    @Environment(AppState.self) private var app
    @State private var snap: DashboardSnapshot?
    @State private var error: String?

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                HStack(alignment: .top) {
                    ScreenHeader(eyebrow: "Red-XAI Cloud", title: "Overview",
                                 subtitle: snap.map { "\($0.username) · \($0.planName) plan" })
                    NavigationLink { AlertsView() } label: {
                        Image(systemName: "bell").foregroundStyle(Theme.foreground)
                            .frame(width: 36, height: 36).background(Theme.raised)
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(Theme.border))
                    }
                }
                if let error { ErrorBanner(message: error) }
                if let s = snap { content(s) } else if error == nil { ProgressView().padding(.top, 60) }
            }
            .padding(.horizontal, 16)
        }
        .refreshable { await load() }
        .task { await load() }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.hidden, for: .navigationBar)
    }

    @ViewBuilder private func content(_ s: DashboardSnapshot) -> some View {
        let healthy = s.access == "full"
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                StatusDot(tone: healthy ? .ok : .warn)
                Text(healthy ? "All systems running" : "Plan needs attention").font(.system(size: 15, weight: .medium))
                Spacer()
                StatusPill(text: healthy ? "Plan active" : s.access, tone: healthy ? .ok : .warn)
            }
            HStack {
                stat("Sites live", "\(s.sitesLive)", of: s.sitesMax)
                stat("Databases", "\(s.databases)", of: nil)
                stat("Nodes online", "\(s.nodesOnline)", of: s.nodesTotal)
            }
        }
        .card(tint: healthy ? Theme.ok.opacity(0.3) : Theme.warn.opacity(0.4))

        VStack(spacing: 14) {
            meter("Traffic this cycle", used: s.trafficUsed, cap: s.trafficCap)
            meter("Storage", used: s.storageUsed, cap: s.storageCap)
            switchMeter(s)
        }
        .card()

        if !s.requests7d.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Label10("Requests · 7 days")
                Text("1.82M").font(.system(size: 26, weight: .semibold, design: .monospaced))
                Sparkline(values: s.requests7d).frame(height: 64)
            }
            .frame(maxWidth: .infinity, alignment: .leading).card()
        }

        VStack(spacing: 0) {
            ForEach(s.recent) { a in
                AlertRow(alert: a)
                if a != s.recent.last { Divider().overlay(Theme.border) }
            }
        }
        .card()
    }

    private func stat(_ label: String, _ value: String, of cap: Int?) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Label10(label)
            HStack(alignment: .firstTextBaseline, spacing: 2) {
                Text(value).font(.system(size: 26, weight: .semibold, design: .monospaced))
                if let cap { Text("/\(cap)").font(.footnote).foregroundStyle(Theme.muted) }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func meter(_ title: String, used: Int64, cap: Int64) -> some View {
        let f = cap > 0 ? Double(used) / Double(cap) : 0
        return VStack(spacing: 6) {
            HStack {
                Label10(title); Spacer()
                Text("\(Format.gb(used)) / \(Format.gb(cap)) GB").font(.system(size: 12, design: .monospaced)).foregroundStyle(Theme.muted)
            }
            UsageBar(fraction: f, tone: f > 0.85 ? .bad : (f > 0.6 ? .warn : .bad))
        }
    }

    private func switchMeter(_ s: DashboardSnapshot) -> some View {
        let f = s.switchesCap > 0 ? Double(s.switchesUsed) / Double(s.switchesCap) : 0
        return VStack(spacing: 6) {
            HStack {
                Label10("Host on/off switches"); Spacer()
                Text(s.switchesCap < 0 ? "\(s.switchesUsed) / unlimited" : "\(s.switchesUsed) / \(s.switchesCap)")
                    .font(.system(size: 12, design: .monospaced)).foregroundStyle(Theme.muted)
            }
            UsageBar(fraction: f, tone: .ok)
        }
    }

    private func load() async {
        do { snap = try await app.repo.dashboard(); error = nil }
        catch { self.error = message(for: error) }
    }
}

struct AlertRow: View {
    let alert: AlertItem
    var symbol: String {
        switch alert.kind {
        case .deploy: return "paperplane"
        case .quota: return "exclamationmark.triangle"
        case .node: return "cpu"
        case .domain: return "globe"
        case .security: return "lock"
        case .billing: return "creditcard"
        }
    }
    var tone: StatusTone {
        switch alert.kind {
        case .deploy: return .ok
        case .quota, .billing: return .warn
        case .domain: return .info
        case .node, .security: return .bad
        }
    }
    var body: some View {
        HStack(spacing: 12) {
            IconTile(system: symbol, tone: tone)
            VStack(alignment: .leading, spacing: 2) {
                Text(alert.title).font(.system(size: 15, weight: .medium))
                Text(alert.detail).font(.caption).foregroundStyle(Theme.muted)
            }
            Spacer()
            Text(Format.relative(alert.when)).font(.caption2).foregroundStyle(Theme.muted)
        }
        .padding(.vertical, 8)
    }
}
