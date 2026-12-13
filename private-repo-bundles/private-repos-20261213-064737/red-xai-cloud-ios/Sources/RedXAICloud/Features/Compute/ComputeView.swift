import SwiftUI

struct ComputeView: View {
    @Environment(AppState.self) private var app
    @State private var nodes: [ComputeNode] = []
    @State private var error: String?
    @State private var loaded = false

    private var online: [ComputeNode] { nodes.filter { $0.online } }

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                ScreenHeader(eyebrow: "Compute pool", title: "Nodes",
                             subtitle: loaded ? "\(online.count) online · \(online.map { $0.cores }.reduce(0, +)) cores · \(online.filter { $0.kind == "GPU" }.count) GPUs" : nil)
                if let error { ErrorBanner(message: error) }
                HStack(spacing: 0) {
                    total("Cores", "\(online.map { $0.cores }.reduce(0, +))")
                    Divider().overlay(Theme.border)
                    total("Memory", "\(online.map { $0.memoryGB }.reduce(0, +)) GB")
                    Divider().overlay(Theme.border)
                    total("GPUs", "\(online.filter { $0.kind == "GPU" }.count)")
                }.frame(height: 56).card()
                ForEach(nodes) { n in NodeCard(node: n) }
            }
            .padding(.horizontal, 16)
        }
        .toolbar(.hidden, for: .navigationBar)
        .refreshable { await load() }
        .task { await load() }
    }

    private func total(_ l: String, _ v: String) -> some View {
        VStack(spacing: 2) {
            Label10(l)
            Text(v).font(.system(size: 22, weight: .semibold, design: .monospaced))
        }.frame(maxWidth: .infinity)
    }

    private func load() async {
        do { nodes = try await app.repo.nodes(); loaded = true; error = nil } catch { self.error = message(for: error) }
    }
}

struct NodeCard: View {
    let node: ComputeNode
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                StatusDot(tone: node.online ? .ok : .bad)
                Text(node.name).font(.system(size: 16, weight: .semibold))
                Spacer()
                Chip(text: node.kind)
                StatusPill(text: node.online ? "Online" : "Offline", tone: node.online ? .ok : .bad)
            }
            HStack(spacing: 14) {
                gauge("CPU", node.cpuPct, tone: .bad)
                gauge("Memory", node.memPct, tone: .ok)
            }
            HStack(spacing: 8) {
                ForEach(node.detail, id: \.self) { Chip(text: $0) }
                if let s = node.lastSeen { Chip(text: "last seen \(s)") }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading).card()
    }

    private func gauge(_ l: String, _ pct: Int, tone: StatusTone) -> some View {
        VStack(spacing: 6) {
            HStack { Label10(l); Spacer(); Text("\(pct)%").font(.system(size: 11, design: .monospaced)) }
            UsageBar(fraction: Double(pct) / 100, tone: tone)
        }
    }
}
