import SwiftUI
import PhotosUI
import UniformTypeIdentifiers
import RSXKit

extension UTType {
    static let redSecret = UTType(exportedAs: "com.redxai.secretxai")
}

/// Loads the original bytes of a picked/imported item. Rejects anything that is not the original
/// image or container (a converted JPEG/HEIC would not decode).
enum IncomingBytes {
    static func fromPicker(_ item: PhotosPickerItem) async throws -> [UInt8] {
        guard let d = try await item.loadTransferable(type: Data.self) else { throw RSXError.imageUnreadable }
        let b = Array(d)
        guard RedXQR.isPNG(b) else {
            throw RSXError.invalid("That photo isn't the original PNG (it was converted). Save the original image from Messages, or use Copy then Paste.")
        }
        return b
    }

    static func fromFile(_ url: URL) throws -> [UInt8] {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let d = try Data(contentsOf: url)
        guard d.count < 64 * 1024 * 1024 else { throw RSXError.limit }
        return Array(d)
    }

    /// PNG -> sealed container bytes (C++ decoder); a container is returned unchanged.
    static func container(from bytes: [UInt8]) throws -> [UInt8] {
        RedXQR.isPNG(bytes) ? try RedXQR.decode(png: bytes) : bytes
    }
}

struct PairView: View {
    @EnvironmentObject var router: Router
    @Environment(\.dismiss) private var dismiss
    @State private var mode = 0
    var body: some View {
        VStack {
            Picker("", selection: $mode) { Text("Invite").tag(0); Text("Join").tag(1) }.pickerStyle(.segmented).padding()
            if mode == 0 { InviteView() } else { JoinView(prefilled: nil) }
        }
        .navigationTitle("Pair")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } } }
    }
}

struct PassphraseFields: View {
    @Binding var pass: String
    @Binding var confirm: String
    var needsConfirm = true
    var body: some View {
        SecureField("Pairing passphrase (12+ characters)", text: $pass).textContentType(.newPassword)
        if needsConfirm { SecureField("Type it again", text: $confirm).textContentType(.newPassword) }
        Text("Tell the other person this passphrase out loud or in person. Never send it in the same chat.")
            .font(.caption).foregroundStyle(.secondary)
    }
}

struct InviteView: View {
    @EnvironmentObject var router: Router
    @State private var name = ""
    @State private var myName = ""
    @State private var pass = ""
    @State private var confirm = ""
    @State private var busy = false
    @State private var error: String?
    @State private var result: (file: URL, qr: URL?, code: String)?

    var body: some View {
        Form {
            if let r = result {
                Section("Safety code") {
                    Text(r.code).font(.system(.largeTitle, design: .monospaced))
                    Text("They should see the same code after joining. If it's different, don't use this pair.")
                        .font(.caption).foregroundStyle(.secondary)
                }
                Section("Send the invite") {
                    ShareLink(item: r.file) { Label("Share invite file (AirDrop is best)", systemImage: "square.and.arrow.up") }
                    if let q = r.qr { ShareLink(item: q) { Label("Share invite as red-X QR", systemImage: "qrcode") } }
                    Text("The invite is locked with your passphrase. It's useless without it.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            } else {
                Section("Who are you pairing with?") {
                    TextField("Their name (only on this phone)", text: $name)
                    TextField("Your name (shown to them)", text: $myName)
                }
                Section("Passphrase") { PassphraseFields(pass: $pass, confirm: $confirm) }
                if let e = error { Text(e).foregroundStyle(.red) }
                Button(busy ? "Creating key…" : "Create invite") { create() }
                    .disabled(busy || name.isEmpty || pass.count < 12 || pass != confirm)
            }
        }
    }

    private func create() {
        busy = true; error = nil
        let theirName = name, me = myName.isEmpty ? "Red-SecretsXAI" : myName
        var pw = Array(pass.utf8)
        pass = ""; confirm = ""
        DispatchQueue.global(qos: .userInitiated).async {
            defer { RSX.wipe(&pw) }
            do {
                let tmpID = UUID().uuidString
                let tmpPort = GroupStore.portDir("pending-\(tmpID)")
                let made = try PairingBundle.create(passphrase: pw, keymapPath: tmpPort.appendingPathComponent("session.kxai").path, inviterName: me)
                made.session.close()
                let id = made.secrets.pairID
                let finalDir = GroupStore.root.appendingPathComponent("Chats/\(id)", isDirectory: true)
                try? FileManager.default.removeItem(at: finalDir)
                try FileManager.default.moveItem(at: tmpPort.deletingLastPathComponent(), to: finalDir)
                try Vault.storeSecrets(made.secrets)
                try Vault.storePassphrase(pw, pairID: id)
                GroupStore.upsert(Chat(pairID: id, displayName: theirName, role: .inviter,
                                       tag: LiteToken.tag(for: made.secrets), created: Date()))
                let dir = FileManager.default.temporaryDirectory.appendingPathComponent(id, isDirectory: true)
                try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                let file = dir.appendingPathComponent("Red-SecretsXAI invite.Red_SecretXAI")
                try Data(made.bundle).write(to: file, options: .completeFileProtection)
                var qr: URL? = nil
                if let png = try? EmbeddedPythonQREncoder.shared.encodeQR(made.bundle) {
                    let q = dir.appendingPathComponent("Red-SecretsXAI invite.png")
                    try Data(png).write(to: q, options: .completeFileProtection)
                    qr = q
                }
                let code = PairingBundle.safetyCode(bundle: made.bundle)
                Task { @MainActor in result = (file, qr, code); busy = false; router.reload() }
            } catch {
                Task { @MainActor in self.error = (error as? RSXError)?.description ?? error.localizedDescription; busy = false }
            }
        }
    }
}

struct JoinView: View {
    @EnvironmentObject var router: Router
    @State var prefilled: [UInt8]?
    @State private var bundle: [UInt8]?
    @State private var showImporter = false
    @State private var photo: PhotosPickerItem?
    @State private var name = ""
    @State private var pass = ""
    @State private var busy = false
    @State private var error: String?
    @State private var code: String?

    var body: some View {
        Form {
            if let c = code {
                Section("Safety code") {
                    Text(c).font(.system(.largeTitle, design: .monospaced))
                    Text("Check it matches the code on their phone. You're paired; open Messages and tap the Red-SecretsXAI button.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            } else {
                Section("Invite") {
                    if bundle != nil { Label("Invite loaded", systemImage: "checkmark.seal") }
                    Button("Choose invite file") { showImporter = true }
                    PhotosPicker("Choose invite QR from Photos", selection: $photo, matching: .images)
                }
                Section("Details") {
                    TextField("Their name (only on this phone)", text: $name)
                    PassphraseFields(pass: $pass, confirm: .constant(""), needsConfirm: false)
                }
                if let e = error { Text(e).foregroundStyle(.red) }
                Button(busy ? "Unlocking…" : "Join") { join() }.disabled(busy || bundle == nil || pass.count < 12 || name.isEmpty)
            }
        }
        .onAppear { if bundle == nil { bundle = prefilled } }
        .fileImporter(isPresented: $showImporter, allowedContentTypes: [.redSecret, .png, .data]) { r in
            do { bundle = try IncomingBytes.container(from: try IncomingBytes.fromFile(try r.get())) }
            catch { self.error = (error as? RSXError)?.description ?? error.localizedDescription }
        }
        .onChange(of: photo) { _, item in
            guard let item else { return }
            Task {
                do { bundle = try IncomingBytes.container(from: try await IncomingBytes.fromPicker(item)) }
                catch { self.error = (error as? RSXError)?.description ?? error.localizedDescription }
            }
        }
    }

    private func join() {
        guard let b = bundle else { return }
        busy = true; error = nil
        var pw = Array(pass.utf8); pass = ""
        let theirName = name
        DispatchQueue.global(qos: .userInitiated).async {
            defer { RSX.wipe(&pw) }
            do {
                let tmp = GroupStore.portDir("pending-\(UUID().uuidString)")
                let got = try PairingBundle.accept(bundle: b, passphrase: pw, keymapPath: tmp.appendingPathComponent("session.kxai").path)
                got.session.close()
                let id = got.secrets.pairID
                let finalDir = GroupStore.root.appendingPathComponent("Chats/\(id)", isDirectory: true)
                if FileManager.default.fileExists(atPath: finalDir.path) {
                    try? FileManager.default.removeItem(at: tmp.deletingLastPathComponent())
                    throw RSXError.invalid("You're already paired with this invite.")
                }
                try FileManager.default.moveItem(at: tmp.deletingLastPathComponent(), to: finalDir)
                try Vault.storeSecrets(got.secrets)
                try Vault.storePassphrase(pw, pairID: id)
                GroupStore.upsert(Chat(pairID: id, displayName: theirName, role: .joiner,
                                       tag: LiteToken.tag(for: got.secrets), created: Date()))
                let c = PairingBundle.safetyCode(bundle: b)
                Task { @MainActor in code = c; busy = false; router.reload() }
            } catch {
                Task { @MainActor in self.error = (error as? RSXError)?.description ?? error.localizedDescription; busy = false }
            }
        }
    }
}
