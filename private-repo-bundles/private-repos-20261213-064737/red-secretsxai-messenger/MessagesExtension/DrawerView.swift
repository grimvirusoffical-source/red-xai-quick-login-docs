import SwiftUI
import RSXKit

struct DrawerView: View {
    @EnvironmentObject var m: DrawerModel
    @State private var tab = 0
    @State private var text = ""
    @State private var qr: [UInt8]?

    var body: some View {
        NavigationStack {
            Form {
                if m.chats.isEmpty {
                    Section {
                        Text("Pair first in the Red-SecretsXAI app.")
                        Button("Open Red-SecretsXAI") { m.controller?.openApp(.pair) }
                    }
                } else {
                    Section {
                        Picker("Chat", selection: Binding(get: { m.chatID ?? "" }, set: { m.choose($0) })) {
                            if m.chatID == nil { Text("Choose…").tag("") }
                            ForEach(m.chats) { Text($0.displayName).tag($0.pairID) }
                        }
                        Picker("", selection: $tab) {
                            Text("Lite").tag(0); Text("Full QR").tag(1); Text("Read RedXAI QR").tag(2)
                        }.pickerStyle(.segmented)
                    }
                    switch tab {
                    case 0: lite
                    case 1: full
                    default: read
                    }
                }
                if let s = m.status { Text(s).font(.footnote).foregroundStyle(.secondary) }
            }
            .navigationTitle("Red-SecretsXAI").navigationBarTitleDisplayMode(.inline)
            .onAppear { m.refresh() }
            .sheet(item: $m.incoming) { inc in
                if case .lite(let t) = inc {
                    Form { RevealView(title: "Read message") { try m.openLite(t) } }
                }
            }
        }
    }

    private var lite: some View {
        Section("Lite: per-message keys") {
            TextField("Message", text: $text, axis: .vertical).lineLimit(2...6)
                .onTapGesture { m.controller?.expand() }
            Text("\(text.utf8.count)/\(LiteChannel.maxPlaintextBytes) bytes").font(.caption).foregroundStyle(.secondary)
            HStack {
                Button("Add to iMessage") { m.sendLite(text, asSMS: false); text = "" }
                Spacer()
                Button("Add as SMS text") { m.sendLite(text, asSMS: true); text = "" }
            }
            .disabled(text.isEmpty || text.utf8.count > LiteChannel.maxPlaintextBytes || m.chat == nil)
        }
    }

    private var full: some View {
        Section("Full QR: pair key + red-X QR image") {
            Button("Write a Full QR message") { m.composeFullInApp() }.disabled(m.chat == nil)
            Button("Send files or folders") { m.composeFilesInApp() }.disabled(m.chat == nil)
            Text("Opens Red-SecretsXAI to seal it (photos, videos, audio, documents, folders), then come back here to send.")
                .font(.caption).foregroundStyle(.secondary)
            ForEach(m.pending) { b in
                Button("Send \(b.title) (\(b.items.count == 1 ? (b.items[0].pathExtension.lowercased() == "png" ? "QR" : "file") : "\(b.items.count) QR images"))") {
                    m.sendBatch(b)
                }
            }
            Text("Send over iMessage. SMS/MMS shrinks images and drops files, and then they can't be read.")
                .font(.caption).foregroundStyle(.secondary)
        }
    }

    private var read: some View {
        Section("Read RedXAI QR") {
            if let qr {
                RevealView(title: "Read RedXAI QR") { try m.openFull(qr) }
                Button("Clear") { self.qr = nil }
            } else {
                Button("Paste copied QR image") { qr = m.readPastedQR(); m.controller?.expand() }
                Text("Tap and hold the QR image(s) in the chat, choose Copy, then paste here. Files and multi-image sets open in the app. A sealed file: tap it, then Share > Red-SecretsXAI.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}
