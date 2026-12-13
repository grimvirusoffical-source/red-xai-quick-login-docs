import SwiftUI

struct SitesView: View {
    @Environment(AppState.self) private var app
    @State private var list: AppsList?
    @State private var filter = 0
    @State private var error: String?
    @State private var showNew = false

    private var shown: [HostedApp] {
        guard let a = list?.apps else { return [] }
        switch filter {
        case 1: return a.filter { $0.running }
        case 2: return a.filter { !$0.running }
        default: return a
        }
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                HStack(alignment: .top) {
                    ScreenHeader(eyebrow: "Hosting", title: "Sites",
                                 subtitle: list.map { "\($0.apps.count) of \($0.limits?.apps ?? 0) apps on your plan" })
                    Button { showNew = true } label: { Label("New", systemImage: "plus") }
                        .buttonStyle(PrimaryButtonStyle(compact: true)).padding(.top, 6)
                }
                Picker("Filter", selection: $filter) {
                    Text("All").tag(0); Text("Running").tag(1); Text("Stopped").tag(2)
                }.pickerStyle(.segmented)
                if let error { ErrorBanner(message: error) }
                if list?.readonly == true { ErrorBanner(message: "Your plan has lapsed. Sites are read-only until you renew.") }
                ForEach(shown) { a in
                    NavigationLink(value: a) { SiteCard(app: a) }.buttonStyle(.plain)
                }
                if list != nil && shown.isEmpty {
                    ContentUnavailableView("No sites", systemImage: "globe", description: Text("Create a site to deploy it from your phone."))
                }
            }
            .padding(.horizontal, 16)
        }
        .navigationDestination(for: HostedApp.self) { SiteDetailView(summary: $0) }
        .toolbar(.hidden, for: .navigationBar)
        .refreshable { await load() }
        .task { await load() }
        .sheet(isPresented: $showNew) { NewSiteSheet { await load() } }
    }

    private func load() async {
        do { list = try await app.repo.apps(); error = nil } catch { self.error = message(for: error) }
    }
}

struct SiteCard: View {
    let app: HostedApp
    private var tone: StatusTone {
        if !app.running { return .neutral }
        return app.canaryPct != nil ? .warn : .ok
    }
    private var status: String {
        if !app.running { return "Stopped" }
        if let p = app.canaryPct { return "Canary \(p)%" }
        return "Running"
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                StatusDot(tone: tone)
                Text(app.name).font(.system(size: 16, weight: .semibold))
                Spacer()
                StatusPill(text: status, tone: tone)
            }
            Text(app.host ?? "").font(.system(size: 11.5, design: .monospaced)).foregroundStyle(Theme.muted).lineLimit(1)
            HStack(spacing: 8) {
                Chip(text: app.kind)
                if let c = app.current { Chip(text: c) }
                if let db = app.db { Chip(text: "db: \(db)") }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading).card()
    }
}

struct Chip: View {
    let text: String
    var body: some View {
        Text(text).font(.system(size: 11, design: .monospaced)).foregroundStyle(Theme.muted)
            .padding(.horizontal, 7).padding(.vertical, 3).background(Theme.raised)
            .clipShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 7, style: .continuous).stroke(Theme.border))
    }
}

struct NewSiteSheet: View {
    @Environment(AppState.self) private var app
    @Environment(\.dismiss) private var dismiss
    var onCreated: () async -> Void
    @State private var name = ""
    @State private var kind = "static"
    @State private var busy = false
    @State private var error: String?

    private var valid: Bool { name.range(of: "^[a-z0-9][a-z0-9-]{1,30}$", options: .regularExpression) != nil }

    var body: some View {
        NavigationStack {
            Form {
                Section("Name") {
                    TextField("my-site", text: $name).textInputAutocapitalization(.never).autocorrectionDisabled()
                }
                Section("Type") {
                    Picker("Type", selection: $kind) {
                        Text("Static site").tag("static")
                        Text("Container").tag("container")
                        Text("Process").tag("process")
                    }.pickerStyle(.segmented)
                    Text("Static serves uploaded files or a GitHub repo. Container and process run in a sandboxed runtime on port 8080.")
                        .font(.caption).foregroundStyle(Theme.muted)
                }
                if let error { Section { Text(error).foregroundStyle(Theme.warn) } }
            }
            .scrollContentBackground(.hidden).screenBackground()
            .navigationTitle("New site").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") {
                        Task {
                            busy = true; defer { busy = false }
                            do { _ = try await app.repo.createApp(name: name, kind: kind); await onCreated(); dismiss() }
                            catch { self.error = message(for: error) }
                        }
                    }.disabled(!valid || busy)
                }
            }
        }
    }
}
