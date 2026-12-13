import SwiftUI

struct SiteDetailView: View {
    @Environment(AppState.self) private var app
    let summary: HostedApp
    @State private var detail: AppDetail?
    @State private var tab = 1
    @State private var busy = false
    @State private var error: String?
    @State private var running: Bool

    init(summary: HostedApp) {
        self.summary = summary
        _running = State(initialValue: summary.running)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .top) {
                    ScreenHeader(eyebrow: summary.kind == "static" ? "Static site" : "Container", title: summary.name)
                    StatusPill(text: running ? "Running" : "Stopped", tone: running ? .ok : .neutral).padding(.top, 8)
                }
                VStack(alignment: .leading, spacing: 12) {
                    if let host = summary.host {
                        Text("https://\(host)").font(.system(size: 12, design: .monospaced)).foregroundStyle(Theme.info)
                    }
                    HStack(spacing: 10) {
                        Button { Task { await deploy() } } label: { Label("Deploy", systemImage: "paperplane") }
                            .buttonStyle(PrimaryButtonStyle(compact: true))
                        Button { Task { await power(!running) } } label: {
                            Label(running ? "Stop" : "Start", systemImage: running ? "stop.fill" : "play.fill")
                        }.buttonStyle(SecondaryButtonStyle(compact: true))
                        Button { Task { await rollback() } } label: { Label("Rollback", systemImage: "arrow.uturn.backward") }
                            .buttonStyle(SecondaryButtonStyle(compact: true))
                    }.disabled(busy)
                }
                .frame(maxWidth: .infinity, alignment: .leading).card()

                if let error { ErrorBanner(message: error) }

                Picker("Section", selection: $tab) {
                    Text("Deploys").tag(0); Text("Logs").tag(1); Text("Domains").tag(2); Text("Env").tag(3)
                }.pickerStyle(.segmented)

                switch tab {
                case 0: DeploysList(deploys: detail?.deploys ?? [], current: detail?.current)
                case 1: LogsPanel(appID: summary.id)
                case 2: DomainsPanel(appID: summary.id, domains: detail?.domains ?? [], onChange: { await load() })
                default: EnvPanel()
                }
            }
            .padding(.horizontal, 16)
        }
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        do { detail = try await app.repo.appDetail(summary.id); running = detail?.running ?? running; error = nil }
        catch { self.error = message(for: error) }
    }

    private func deploy() async {
        busy = true; defer { busy = false }
        do { try await app.repo.deploy(appID: summary.id, strategy: "direct"); await load() }
        catch { self.error = message(for: error) }
    }

    private func power(_ on: Bool) async {
        busy = true; defer { busy = false }
        do { try await app.repo.setRunning(appID: summary.id, running: on); running = on }
        catch { self.error = message(for: error) }
    }

    private func rollback() async {
        guard await app.confirmRisky("Roll back \(summary.name) to its previous deploy") else { return }
        busy = true; defer { busy = false }
        do { try await app.repo.rollback(appID: summary.id); await load() }
        catch { self.error = message(for: error) }
    }
}

struct DeploysList: View {
    let deploys: [Deploy]
    let current: String?
    var body: some View {
        VStack(spacing: 0) {
            ForEach(deploys) { d in
                HStack(spacing: 12) {
                    IconTile(system: "shippingbox", tone: d.id == current ? .ok : .neutral)
                    VStack(alignment: .leading, spacing: 2) {
                        Text("v\(d.version ?? 0) · \(d.strategy ?? "direct")").font(.system(size: 15, weight: .medium))
                        Text("\(d.source ?? "archive")\(d.ref.map { " · \($0)" } ?? "")").font(.caption).foregroundStyle(Theme.muted)
                    }
                    Spacer()
                    StatusPill(text: d.id == current ? "Live" : (d.status ?? ""), tone: d.id == current ? .ok : .neutral)
                }.padding(.vertical, 8)
                if d.id != deploys.last?.id { Divider().overlay(Theme.border) }
            }
        }.card()
    }
}

struct LogsPanel: View {
    @Environment(AppState.self) private var app
    let appID: String
    @State private var kind = "all"
    @State private var search = ""
    @State private var lines: [LogLine] = []
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Picker("Kind", selection: $kind) { Text("All").tag("all"); Text("Runtime").tag("runtime"); Text("Access").tag("access") }
                    .pickerStyle(.segmented)
            }
            TextField("Search logs", text: $search).textInputAutocapitalization(.never).autocorrectionDisabled()
                .fieldStyle(focused: false).onSubmit { Task { await load() } }
            ScrollView(.horizontal, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 3) {
                    ForEach(lines) { l in
                        HStack(alignment: .top, spacing: 8) {
                            Text(l.time).foregroundStyle(Theme.muted)
                            Text(l.message).foregroundStyle(color(l.message))
                        }
                        .font(.system(size: 10.5, design: .monospaced))
                    }
                    if lines.isEmpty { Text("No log lines.").font(.caption).foregroundStyle(Theme.muted) }
                }
                .padding(12).frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(Color(hex: 0x0D0F12))
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(Theme.border))
            if let error { ErrorBanner(message: error) }
        }
        .task(id: kind) { await load() }
    }

    private func color(_ m: String) -> Color {
        if m.contains(" 5") && m.range(of: " 5\\d\\d ", options: .regularExpression) != nil { return Theme.danger }
        if m.range(of: " 4\\d\\d ", options: .regularExpression) != nil { return Theme.warn }
        return Color(hex: 0xC9CED6)
    }

    private func load() async {
        do { lines = try await app.repo.logs(appID: appID, kind: kind, search: search); error = nil }
        catch { self.error = message(for: error) }
    }
}

struct DomainsPanel: View {
    @Environment(AppState.self) private var app
    let appID: String
    let domains: [HostedDomain]
    var onChange: () async -> Void
    @State private var newName = ""
    @State private var error: String?

    var body: some View {
        VStack(spacing: 10) {
            ForEach(domains) { d in
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text(d.name).font(.system(size: 13, design: .monospaced)).lineLimit(1)
                        Spacer()
                        StatusPill(text: d.verified ? "Verified" : "Pending", tone: d.verified ? .ok : .warn)
                    }
                    if !d.verified, let recs = d.records {
                        ForEach(recs, id: \.name) { r in
                            Text("\(r.type)  \(r.name) → \(r.value)").font(.system(size: 10.5, design: .monospaced)).foregroundStyle(Theme.muted)
                        }
                        Button("Check now") { Task { await verify(d.name) } }.buttonStyle(SecondaryButtonStyle(compact: true))
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading).card()
            }
            HStack {
                TextField("shop.example.com", text: $newName).textInputAutocapitalization(.never).autocorrectionDisabled().fieldStyle(focused: false)
                Button("Add") { Task { await add() } }.buttonStyle(PrimaryButtonStyle(compact: true)).disabled(newName.isEmpty)
            }
            if let error { ErrorBanner(message: error) }
        }
    }

    private func add() async {
        do { _ = try await app.repo.addDomain(appID: appID, name: newName, method: "cname"); newName = ""; await onChange() }
        catch { self.error = message(for: error) }
    }

    private func verify(_ name: String) async {
        do { _ = try await app.repo.verifyDomain(appID: appID, name: name); await onChange() }
        catch { self.error = message(for: error) }
    }
}

/// Environment variables and secrets. Secret values are write-only on the server (shown masked), so the app can set but never read them.
struct EnvPanel: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label("Secrets are write-only", systemImage: "lock").font(.system(size: 14, weight: .medium))
            Text("Variables and secrets are managed from the full Env editor. Changing them marks the site for a restart.")
                .font(.caption).foregroundStyle(Theme.muted)
        }
        .frame(maxWidth: .infinity, alignment: .leading).card()
    }
}
