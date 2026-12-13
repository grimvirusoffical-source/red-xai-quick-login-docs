import SwiftUI
import PhotosUI
import UIKit
import RSXKit

/// Full QR composer (runs in the app: Argon2id + the Python QR engine need more memory than the
/// Messages drawer gets). The finished QR PNG (ciphertext only) goes to the shared Outbox; the drawer
/// then offers "Send QR".
struct ComposeFullView: View {
    let chatID: String
    @EnvironmentObject var router: Router
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var busy = false
    @State private var error: String?
    @State private var made: URL?

    var chat: Chat? { router.chats.first { $0.pairID == chatID } }

    var body: some View {
        Form {
            if let chat {
                Section("Full QR to \(chat.displayName)") {
                    TextEditor(text: $text).frame(minHeight: 140)
                        .autocorrectionDisabled().textInputAutocapitalization(.sentences)
                    Text("\(text.utf8.count) bytes").font(.caption).foregroundStyle(.secondary)
                }
                if let e = error { Text(e).foregroundStyle(.red) }
                if let u = made {
                    Section("Ready") {
                        Label("Your red-X QR is ready.", systemImage: "checkmark.seal")
                        Text("Go back to Messages, open the Red-SecretsXAI button and tap Send QR. Or share it here as the original image.")
                            .font(.footnote).foregroundStyle(.secondary)
                        ShareLink(item: u) { Label("Share QR image", systemImage: "square.and.arrow.up") }
                    }
                } else {
                    Button(busy ? "Sealing and drawing QR…" : "Make QR") { make(chat) }.disabled(busy || text.isEmpty)
                }
            } else {
                Text("That chat isn't on this phone.")
            }
        }
        .navigationTitle("Full QR")
        .onAppear { if text.isEmpty, let t = ScreenshotMode.demoText { text = t } }
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } } }
    }

    private func make(_ chat: Chat) {
        busy = true; error = nil
        let msg = text
        DispatchQueue.global(qos: .userInitiated).async {
            do {
                let s = try ChatKeys.openSession(chat)
                defer { s.close() }
                let png = try FullMessage.sealQR(msg, session: s, encoder: EmbeddedPythonQREncoder.shared)
                let url = GroupStore.newOutboxBatch(title: "Message").appendingPathComponent("Red-SecretsXAI.png")
                try Data(png).write(to: url, options: [.atomic, .completeFileProtection])
                Task { @MainActor in made = url; busy = false; text = "" }
            } catch {
                Task { @MainActor in self.error = (error as? RSXError)?.description ?? error.localizedDescription; busy = false }
            }
        }
    }
}

/// Lite token opened from a portal link or an SMS (outside the Messages drawer).
struct LiteReadView: View {
    let token: String
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        Form {
            Section("Lite message") {
                RevealView(title: "Read message") { try LiteReader.open(token) }
            }
        }
        .navigationTitle("Red-SecretsXAI")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } } }
    }
}

/// A .Red_SecretXAI file or QR PNG opened from Files / the Share sheet / Messages Quick Look.
struct ImportFileView: View {
    let url: URL
    @State private var invite: [UInt8]?
    @State private var checked = false
    var body: some View {
        Group {
            if let b = invite { JoinView(prefilled: b) }
            else if checked { OpenView(initialFiles: [url]) }
            else { ProgressView() }
        }
        .navigationTitle("Red-SecretsXAI")
        .task {
            if Opener.firstBytes(url).starts(with: RXAIContainer.magic) || RedXQR.isPNG(Opener.firstBytes(url)),
               let raw = try? IncomingBytes.fromFile(url), raw.count < 64 * 1024 * 1024,
               let bytes = try? IncomingBytes.container(from: raw),
               let c = try? RXAIContainer.parse(bytes),
               c.flags & RXAIContainer.flagPassword != 0, c.name == PairingBundle.fileName {
                invite = c.bytes
            }
            checked = true
        }
    }
}

enum LiteReader {
    static func open(_ token: String) throws -> RevealContent {
        guard let t = LiteToken.decode(token) else { throw RSXError.notRedSecret }
        guard let chat = GroupStore.chats().first(where: { $0.tag == t.tag }) else {
            throw RSXError.invalid("This message is for a chat that isn't paired on this phone.")
        }
        var st = GroupStore.liteState(chat.pairID)
        let o = try ChatKeys.lite(chat).open(t.blob, state: &st)
        GroupStore.saveLiteState(st, chat.pairID)
        return .text((o.fromMe ? "You" : chat.displayName) + ": " + o.text)
    }

    static func openText(_ c: RXAIContainer) throws -> RevealContent {
        for chat in GroupStore.chats() {
            guard let s = try? ChatKeys.openSession(chat) else { continue }
            defer { s.close() }
            if let t = try? FullMessage.open(c.bytes, session: s) { return .text("\(chat.displayName): \(t)") }
        }
        throw RSXError.notRedSecret
    }

    static func openFull(_ bytes: [UInt8]) throws -> RevealContent {
        let container = try IncomingBytes.container(from: bytes)
        for chat in GroupStore.chats() {
            guard let s = try? ChatKeys.openSession(chat) else { continue }
            defer { s.close() }
            if let t = try? FullMessage.open(container, session: s) { return .text("\(chat.displayName): \(t)") }
        }
        throw RSXError.notRedSecret
    }
}
