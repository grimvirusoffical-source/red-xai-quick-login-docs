import SwiftUI

struct KeysView: View {
    @Environment(AppState.self) private var app
    @State private var tab = 0
    @State private var dbKeys: [KeyView] = []
    @State private var hostKeys: [KeyView] = []
    @State private var error: String?
    @State private var showNew = false
    @State private var revealed: String?

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                HStack(alignment: .top) {
                    ScreenHeader(eyebrow: "Access", title: "API keys", subtitle: "Shown once when created. Stored hashed on the host.")
                    Button { showNew = true } label: { Label("Key", systemImage: "plus") }
                        .buttonStyle(PrimaryButtonStyle(compact: true)).padding(.top, 6)
                }
                Picker("Type", selection: $tab) { Text("Database keys").tag(0); Text("Hosting key").tag(1) }.pickerStyle(.segmented)
                if let error { ErrorBanner(message: error) }
                VStack(spacing: 0) {
                    let rows = tab == 0 ? dbKeys : hostKeys
                    ForEach(rows) { k in
                        HStack(spacing: 12) {
                            IconTile(system: "key", tone: k.scope == "admin" ? .warn : .bad)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(k.label ?? k.id).font(.system(size: 15, weight: .medium))
                                Text("\(k.db) · \(k.created ?? "")").font(.system(size: 12, design: .monospaced)).foregroundStyle(Theme.muted)
                            }
                            Spacer()
                            VStack(alignment: .trailing, spacing: 4) {
                                StatusPill(text: k.scope, tone: k.scope == "read" ? .ok : (k.scope == "admin" ? .warn : .info))
                                Text(k.revoked != nil ? "revoked" : (k.expires.map { "expires \($0)" } ?? k.status))
                                    .font(.caption2).foregroundStyle(Theme.muted)
                            }
                        }
                        .padding(.vertical, 8)
                        .contextMenu {
                            if k.revoked == nil {
                                Button("Rotate", systemImage: "arrow.triangle.2.circlepath") { Task { await rotate(k) } }
                                Button("Revoke", systemImage: "xmark.octagon", role: .destructive) { Task { await revoke(k) } }
                            }
                        }
                        if k.id != rows.last?.id { Divider().overlay(Theme.border) }
                    }
                    if rows.isEmpty { Text(tab == 1 ? "The account hosting key isn't available yet." : "No keys yet.").font(.footnote).foregroundStyle(Theme.muted).padding(.vertical, 12) }
                }.card()
                HStack(spacing: 12) {
                    Image(systemName: "lock").foregroundStyle(Theme.warn)
                    Text("Creating, rotating or revoking a key asks for Face ID. Keys stop working if your plan lapses past the 3-day grace.")
                        .font(.caption).foregroundStyle(Theme.muted)
                }.card()
            }
            .padding(.horizontal, 16)
        }
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .sheet(isPresented: $showNew) { NewKeySheet { secret in revealed = secret; await load() } }
        .sheet(item: Binding(get: { revealed.map(Reveal.init) }, set: { _ in revealed = nil })) { r in RevealKeySheet(secret: r.secret) }
    }

    private struct Reveal: Identifiable { let secret: String; var id: String { secret } }

    private func load() async {
        do { dbKeys = try await app.repo.keys(); error = nil } catch { self.error = message(for: error) }
        hostKeys = (try? await app.repo.hostingKeys()) ?? []
    }

    private func rotate(_ k: KeyView) async {
        guard await app.confirmRisky("Rotate key \(k.label ?? k.id)") else { return }
        do { revealed = try await app.repo.rotateKey(id: k.id); await load() } catch { self.error = message(for: error) }
    }

    private func revoke(_ k: KeyView) async {
        guard await app.confirmRisky("Revoke key \(k.label ?? k.id)") else { return }
        do { try await app.repo.revokeKey(id: k.id); await load() } catch { self.error = message(for: error) }
    }
}

struct NewKeySheet: View {
    @Environment(AppState.self) private var app
    @Environment(\.dismiss) private var dismiss
    var onCreated: (String) async -> Void
    @State private var dbs: [DatabaseItem] = []
    @State private var db = ""
    @State private var scope = "read"
    @State private var label = ""
    @State private var prefix = ""
    @State private var ttl = "30d"
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section("Database") {
                    Picker("Database", selection: $db) { ForEach(dbs) { Text($0.logical).tag($0.id) } }
                }
                Section("Access") {
                    Picker("Scope", selection: $scope) { Text("Read").tag("read"); Text("Write").tag("write"); Text("Admin").tag("admin") }
                        .pickerStyle(.segmented)
                    TextField("Label", text: $label)
                    TextField("Path prefix (optional)", text: $prefix).textInputAutocapitalization(.never).autocorrectionDisabled()
                    Picker("Expires", selection: $ttl) { Text("7 days").tag("7d"); Text("30 days").tag("30d"); Text("90 days").tag("90d"); Text("Never").tag("") }
                }
                if let error { Section { Text(error).foregroundStyle(Theme.warn) } }
            }
            .scrollContentBackground(.hidden).screenBackground()
            .navigationTitle("New key").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") { Task { await create() } }.disabled(db.isEmpty)
                }
            }
            .task {
                dbs = (try? await app.repo.databases()) ?? []
                if db.isEmpty { db = dbs.first?.id ?? "" }
            }
        }
    }

    private func create() async {
        guard await app.confirmRisky("Create a \(scope) key") else { return }
        do {
            let secret = try await app.repo.createKey(db: db, scope: scope, prefix: prefix.isEmpty ? nil : prefix,
                                                      label: label.isEmpty ? nil : label, ttl: ttl.isEmpty ? nil : ttl)
            dismiss()
            await onCreated(secret)
        } catch { self.error = message(for: error) }
    }
}

/// Shows a new key once. The secret is held in memory only for this sheet, never written to disk or logs.
struct RevealKeySheet: View {
    @Environment(\.dismiss) private var dismiss
    let secret: String
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            ScreenHeader(eyebrow: "Copy it now", title: "Your new key", subtitle: "This is the only time it's shown.")
            Text(secret).font(.system(size: 13, design: .monospaced)).textSelection(.enabled).card()
            Button {
                UIPasteboard.general.setItems([[ "public.utf8-plain-text": secret ]], options: [.expirationDate: Date().addingTimeInterval(60), .localOnly: true])
                copied = true
            } label: { Label(copied ? "Copied for 60 s" : "Copy", systemImage: "doc.on.doc") }.buttonStyle(PrimaryButtonStyle())
            Button("Done") { dismiss() }.buttonStyle(SecondaryButtonStyle())
            Spacer()
        }
        .padding(20).screenBackground().presentationDetents([.medium])
    }
}
