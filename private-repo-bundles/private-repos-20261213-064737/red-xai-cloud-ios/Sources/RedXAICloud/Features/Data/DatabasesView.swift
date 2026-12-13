import SwiftUI

struct DatabasesView: View {
    @Environment(AppState.self) private var app
    @State private var items: [DatabaseItem] = []
    @State private var loaded = false
    @State private var error: String?
    @State private var showNew = false

    var body: some View {
        ScrollView {
            VStack(spacing: 10) {
                HStack(alignment: .top) {
                    ScreenHeader(eyebrow: "Data", title: "Databases",
                                 subtitle: loaded ? "\(items.count) BoxQL databases" : nil)
                    Button { showNew = true } label: { Label("New", systemImage: "plus") }
                        .buttonStyle(PrimaryButtonStyle(compact: true)).padding(.top, 6)
                }
                if let error { ErrorBanner(message: error) }
                VStack(spacing: 0) {
                    ForEach(items) { d in
                        NavigationLink(value: d) {
                            HStack(spacing: 12) {
                                IconTile(system: "cylinder.split.1x2")
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(d.logical).font(.system(size: 15, weight: .medium))
                                    Text(detail(d)).font(.system(size: 12, design: .monospaced)).foregroundStyle(Theme.muted)
                                }
                                Spacer()
                                StatusPill(text: "Live", tone: .ok)
                                Image(systemName: "chevron.right").font(.caption).foregroundStyle(Theme.muted)
                            }.padding(.vertical, 8)
                        }.buttonStyle(.plain)
                        if d.id != items.last?.id { Divider().overlay(Theme.border) }
                    }
                }.card()
            }
            .padding(.horizontal, 16)
        }
        .navigationDestination(for: DatabaseItem.self) { DatabaseDetailView(item: $0) }
        .toolbar(.hidden, for: .navigationBar)
        .refreshable { await load() }
        .task { await load() }
        .sheet(isPresented: $showNew) { NewDatabaseSheet { await load() } }
    }

    private func detail(_ d: DatabaseItem) -> String {
        var parts: [String] = []
        if let n = d.boxCount { parts.append("\(n) boxes") }
        if let s = d.sizeBytes { parts.append(Format.bytes(s)) }
        if let k = d.keyCount { parts.append("\(k) keys") }
        return parts.isEmpty ? d.id : parts.joined(separator: " · ")
    }

    private func load() async {
        do { items = try await app.repo.databases(); loaded = true; error = nil } catch { self.error = message(for: error) }
    }
}

struct DatabaseDetailView: View {
    @Environment(AppState.self) private var app
    let item: DatabaseItem
    @State private var query = "{Get[]} = players:Player[Level > 10] -> [Username, WalletBalance], Sort = -WalletBalance, Limit = 3"
    @State private var result: BoxQLResult?
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                ScreenHeader(eyebrow: "BoxQL console", title: item.logical, subtitle: item.id)
                TextEditor(text: $query)
                    .font(.system(size: 12, design: .monospaced)).scrollContentBackground(.hidden)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .frame(height: 110).padding(8).background(Color(hex: 0x0D0F12))
                    .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(Theme.border))
                Button { Task { await run() } } label: {
                    if busy { ProgressView().tint(.white) } else { Label("Run", systemImage: "play.fill") }
                }.buttonStyle(PrimaryButtonStyle(compact: true)).disabled(busy)

                if let error { ErrorBanner(message: error) }
                if let r = result { ResultTable(result: r) }
                Text("Queries that change data (Add, Set, Delete, Tx) ask for Face ID first.")
                    .font(.caption).foregroundStyle(Theme.muted)
            }
            .padding(.horizontal, 16)
        }
        .navigationBarTitleDisplayMode(.inline)
    }

    private func isWrite(_ q: String) -> Bool {
        let l = q.lowercased()
        return ["{add[", "{set[", "{delete[", "{tx["].contains { l.contains($0) }
    }

    private func run() async {
        if isWrite(query), !(await app.confirmRisky("Run a query that changes \(item.logical)")) { return }
        busy = true; defer { busy = false }
        do { result = try await app.repo.runBoxQL(db: item.id, query: query); error = nil }
        catch { self.error = message(for: error) }
    }
}

struct ResultTable: View {
    let result: BoxQLResult
    var body: some View {
        VStack(spacing: 0) {
            HStack {
                ForEach(result.columns ?? [], id: \.self) { c in
                    Text(c.uppercased()).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(Theme.muted)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }.padding(10).background(Theme.raised)
            ForEach(Array((result.rows ?? []).enumerated()), id: \.offset) { _, row in
                Divider().overlay(Theme.border)
                HStack {
                    ForEach(Array(row.enumerated()), id: \.offset) { _, cell in
                        Text(cell.text).font(.system(size: 13, design: .monospaced)).lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }.padding(10)
            }
            HStack {
                Text("\(result.count ?? 0) rows · \(result.access ?? "scan")").font(.system(size: 11, design: .monospaced)).foregroundStyle(Theme.muted)
                Spacer()
            }.padding(10)
        }
        .background(Theme.card)
        .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(Theme.border))
    }
}

struct NewDatabaseSheet: View {
    @Environment(AppState.self) private var app
    @Environment(\.dismiss) private var dismiss
    var onCreated: () async -> Void
    @State private var name = ""
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section("Name") { TextField("game", text: $name).textInputAutocapitalization(.never).autocorrectionDisabled() }
                if let error { Section { Text(error).foregroundStyle(Theme.warn) } }
            }
            .scrollContentBackground(.hidden).screenBackground()
            .navigationTitle("New database").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") {
                        Task {
                            do { try await app.repo.createDatabase(name: name); await onCreated(); dismiss() }
                            catch { self.error = message(for: error) }
                        }
                    }.disabled(name.count < 2)
                }
            }
        }
    }
}
