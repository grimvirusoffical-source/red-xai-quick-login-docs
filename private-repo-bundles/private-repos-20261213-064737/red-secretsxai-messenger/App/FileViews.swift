import SwiftUI
import PhotosUI
import UniformTypeIdentifiers
import RSXKit

/// A picked Photos item copied to our scratch folder as the original file (video, photo, Live Photo
/// still), so it can be sealed with rsx without loading it into memory.
struct PickedFile: Transferable {
    let url: URL
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .item) { received in
            let dir = GroupStore.scratch()
            let dest = dir.appendingPathComponent(received.file.lastPathComponent)
            try FileManager.default.copyItem(at: received.file, to: dest)
            return PickedFile(url: dest)
        }
    }
}

enum CarrierChoice: String, CaseIterable, Identifiable {
    case auto = "Auto", qr = "QR images", file = "File"
    var id: String { rawValue }
    var override: FileCarrier? { self == .auto ? nil : (self == .qr ? .qr : .file) }
}

func byteText(_ n: Int) -> String { ByteCountFormatter.string(fromByteCount: Int64(n), countStyle: .file) }

/// Send any files or folders: sealed only with rsx (rsx_encrypt_folder), then carried as red-X QR
/// image(s) or as one .Red_SecretXAI file. Runs in the app (Argon2id needs the memory).
struct SendFilesView: View {
    let chatID: String
    @EnvironmentObject var router: Router
    @Environment(\.dismiss) private var dismiss
    @State private var items: [URL] = []
    @State private var scratch = GroupStore.scratch()
    @State private var showImporter = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var choice: CarrierChoice = .auto
    @State private var busy = false
    @State private var progress: Double = 0
    @State private var status: String?
    @State private var error: String?
    @State private var done: [URL] = []
    @State private var cancel: RSXCancel?

    var chat: Chat? { router.chats.first { $0.pairID == chatID } }
    var estimate: Int { FilePackage.estimateSealedBytes(of: items) }
    var plan: CarrierPlan { FilePackage.plan(sealedBytes: estimate, override: choice.override) }

    var body: some View {
        Form {
            if let chat {
                Section("Files to \(chat.displayName)") {
                    ForEach(items, id: \.self) { u in
                        HStack {
                            Image(systemName: u.hasDirectoryPath ? "folder" : "doc")
                            Text(u.lastPathComponent).lineLimit(1)
                        }
                    }
                    .onDelete { items.remove(atOffsets: $0) }
                    Button("Add files or folders") { showImporter = true }
                    PhotosPicker("Add photos or videos", selection: $photos, matching: .any(of: [.images, .videos]))
                }
                if !items.isEmpty {
                    Section("How to send") {
                        Picker("Send as", selection: $choice) { ForEach(CarrierChoice.allCases) { Text($0.rawValue).tag($0) } }
                            .pickerStyle(.segmented)
                        if plan.carrier == .qr {
                            Text("About \(plan.totalImages) red-X QR image\(plan.totalImages == 1 ? "" : "s") (~\(byteText(plan.approxPNGBytes)))" +
                                 (plan.totalImages > 1 ? ". Any \(plan.sourceImages) of them rebuild it." : "."))
                        } else {
                            Text("One sealed file, about \(byteText(estimate)).")
                            if choice == .qr && !plan.qrAllowed {
                                Text("Too big for QR images (\(plan.totalImages) needed, limit \(FilePackage.manualQRMaxImages)). Sending as a file.")
                                    .foregroundStyle(.orange)
                            }
                        }
                        Text("QR images and files go over iMessage. SMS/MMS shrinks images and drops files.")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                }
                if busy {
                    Section {
                        ProgressView(value: progress) { Text(status ?? "Sealing…") }
                        Button("Stop", role: .destructive) { cancel?.cancel() }
                    }
                }
                if let e = error { Text(e).foregroundStyle(.red) }
                if !done.isEmpty {
                    Section("Ready") {
                        Label("Sealed. Go back to Messages, open the Red-SecretsXAI button and tap Send.", systemImage: "checkmark.seal")
                        ShareLink(items: done) { Label("Or share now", systemImage: "square.and.arrow.up") }
                    }
                } else if !busy {
                    Button("Seal and prepare") { seal(chat) }.disabled(items.isEmpty)
                }
            } else {
                Text("That chat isn't on this phone.")
            }
        }
        .navigationTitle("Send files")
        .onAppear { if items.isEmpty { items = ScreenshotMode.demoFiles(in: scratch) } }
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } } }
        .fileImporter(isPresented: $showImporter, allowedContentTypes: [.item, .folder], allowsMultipleSelection: true) { r in
            guard case .success(let urls) = r else { return }
            for u in urls { if let c = copyIn(u) { items.append(c) } }
        }
        .onChange(of: photos) { _, picked in
            guard !picked.isEmpty else { return }
            Task {
                for p in picked {
                    if let f = try? await p.loadTransferable(type: PickedFile.self) { items.append(f.url) }
                }
                photos = []
            }
        }
        .onDisappear { try? FileManager.default.removeItem(at: scratch) }
    }

    private func copyIn(_ u: URL) -> URL? {
        let scoped = u.startAccessingSecurityScopedResource()
        defer { if scoped { u.stopAccessingSecurityScopedResource() } }
        let d = scratch.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try? FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        let dest = d.appendingPathComponent(u.lastPathComponent)
        do { try FileManager.default.copyItem(at: u, to: dest); return dest }
        catch { self.error = "Couldn't read \(u.lastPathComponent)."; return nil }
    }

    private func seal(_ chat: Chat) {
        busy = true; error = nil; progress = 0; status = "Unlocking key…"
        let picked = items, choice = self.choice, work = scratch
        let c = RSXCancel(); cancel = c
        DispatchQueue.global(qos: .userInitiated).async {
            do {
                let s = try ChatKeys.openSession(chat)
                defer { s.close() }
                Task { @MainActor in status = "Sealing…" }
                let sealed = try FilePackage.seal(picked, session: s, workDir: work, cancel: c) { doneB, total in
                    let f = total > 0 ? Double(doneB) / Double(total) : 0
                    Task { @MainActor in progress = f * 0.5 }
                }
                let size = (try? sealed.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
                let plan = FilePackage.plan(sealedBytes: size, override: choice.override)
                let batch = GroupStore.newOutboxBatch(title: sealed.deletingPathExtension().lastPathComponent)
                var out: [URL]
                if plan.carrier == .qr {
                    Task { @MainActor in status = "Drawing \(plan.totalImages) QR image\(plan.totalImages == 1 ? "" : "s")…"; progress = 0.6 }
                    out = try FilePackage.makeQRs(sealedFile: sealed, encoder: EmbeddedPythonQREncoder.shared, outDir: batch)
                    try? FileManager.default.removeItem(at: sealed)
                } else {
                    let dest = batch.appendingPathComponent(sealed.lastPathComponent)
                    try FileManager.default.moveItem(at: sealed, to: dest)
                    out = [dest]
                }
                Task { @MainActor in done = out; busy = false; progress = 1 }
            } catch {
                let msg = (error as? RSXError)?.description ?? error.localizedDescription
                Task { @MainActor in self.error = msg; busy = false }
            }
        }
    }
}

/// Open anything: red-X QR image(s) (single or multi-image set), .Red_SecretXAI files, from Photos,
/// Files, paste, Share sheet or the Messages drawer. Decrypts to a temp folder; preview goes through
/// the timed reveal; Save/Share is a separate, explicit step. Temp files are removed on close.
struct OpenView: View {
    var inboxBatch: String? = nil
    var initialFiles: [URL] = []
    @Environment(\.dismiss) private var dismiss
    @State private var scratch = GroupStore.scratch()
    @State private var inputs: [URL] = []
    @State private var photos: [PhotosPickerItem] = []
    @State private var showImporter = false
    @State private var busy = false
    @State private var error: String?
    @State private var texts: [RXAIContainer] = []
    @State private var opened: [URL] = []
    @State private var preview: URL?

    var body: some View {
        Form {
            Section("What to open") {
                if !inputs.isEmpty { Label("\(inputs.count) item\(inputs.count == 1 ? "" : "s") loaded", systemImage: "tray.full") }
                PhotosPicker("Choose QR images from Photos", selection: $photos, matching: .images)
                Button("Paste copied QR images") { paste() }
                Button("Choose files") { showImporter = true }
                Text("Use the original images from Messages (tap and hold, then Copy or Save). Screenshots of a QR can't be read. For a multi-image set, add all of them (one missing is usually fine).")
                    .font(.caption).foregroundStyle(.secondary)
                if !inputs.isEmpty && opened.isEmpty {
                    Button(busy ? "Opening…" : "Open") { open() }.disabled(busy)
                }
            }
            if let e = error { Text(e).foregroundStyle(.red) }
            ForEach(Array(texts.enumerated()), id: \.offset) { _, c in
                Section("Message") { RevealView(title: "Read RedXAI QR") { try LiteReader.openText(c) } }
            }
            if !opened.isEmpty {
                Section("Files") {
                    ForEach(flatten(opened), id: \.self) { f in
                        HStack {
                            VStack(alignment: .leading) {
                                Text(f.lastPathComponent).lineLimit(1)
                                Text(byteText((try? f.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0))
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button { preview = f } label: { Image(systemName: "eye") }.buttonStyle(.borderless)
                            ShareLink(item: f) { Image(systemName: "square.and.arrow.down") }.buttonStyle(.borderless)
                        }
                    }
                    ShareLink(items: opened) { Label("Save or share everything", systemImage: "square.and.arrow.up") }
                    Text("Saved copies are no longer protected. Files here are deleted when you close this screen.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .navigationTitle("Read RedXAI QR")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } } }
        .sheet(item: Binding(get: { preview.map { PreviewItem(url: $0) } }, set: { preview = $0?.url })) { p in
            NavigationStack {
                Form { RevealView(title: "Read RedXAI QR") { .media(p.url, MediaKind.of(p.url)) } }
                    .navigationTitle(p.url.lastPathComponent).navigationBarTitleDisplayMode(.inline)
                    .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { preview = nil } } }
            }
        }
        .fileImporter(isPresented: $showImporter, allowedContentTypes: [.png, .redSecret, .data], allowsMultipleSelection: true) { r in
            guard case .success(let urls) = r else { return }
            for u in urls { add(u) }
        }
        .onChange(of: photos) { _, picked in
            guard !picked.isEmpty else { return }
            Task {
                for p in picked {
                    do {
                        let b = try await IncomingBytes.fromPicker(p)
                        let u = scratch.appendingPathComponent("in-\(UUID().uuidString).png")
                        try Data(b).write(to: u); inputs.append(u)
                    } catch { self.error = (error as? RSXError)?.description ?? error.localizedDescription }
                }
                photos = []
            }
        }
        .onAppear {
            initialFiles.forEach(add)
            if let b = inboxBatch, !b.contains("/"), !b.contains("..") {
                let d = GroupStore.inbox.appendingPathComponent(b, isDirectory: true)
                for f in (try? FileManager.default.contentsOfDirectory(at: d, includingPropertiesForKeys: nil)) ?? [] { add(f) }
                try? FileManager.default.removeItem(at: d)
                if !inputs.isEmpty { open() }
            }
        }
        .onDisappear { try? FileManager.default.removeItem(at: scratch) }
    }

    struct PreviewItem: Identifiable { let url: URL; var id: String { url.path } }

    private func add(_ u: URL) {
        let scoped = u.startAccessingSecurityScopedResource()
        defer { if scoped { u.stopAccessingSecurityScopedResource() } }
        let dest = scratch.appendingPathComponent("in-\(UUID().uuidString)-\(u.lastPathComponent)")
        do { try FileManager.default.copyItem(at: u, to: dest); inputs.append(dest); error = nil }
        catch { self.error = "Couldn't read \(u.lastPathComponent)." }
    }

    private func paste() {
        let pngs = UIPasteboard.general.data(forPasteboardType: "public.png", inItemSet: nil) ?? []
        if pngs.isEmpty { error = "No original PNGs on the clipboard. In Messages, tap and hold the QR image and choose Copy."; return }
        for d in pngs {
            let u = scratch.appendingPathComponent("in-\(UUID().uuidString).png")
            if (try? d.write(to: u)) != nil { inputs.append(u) }
        }
        error = nil
    }

    private func flatten(_ urls: [URL]) -> [URL] {
        var out: [URL] = []
        for u in urls {
            if u.hasDirectoryPath || (try? u.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true {
                let en = FileManager.default.enumerator(at: u, includingPropertiesForKeys: [.isRegularFileKey])
                while let f = en?.nextObject() as? URL, out.count < 1000 {
                    if (try? f.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true { out.append(f) }
                }
            } else { out.append(u) }
        }
        return out
    }

    private func open() {
        busy = true; error = nil
        let files = inputs, work = scratch
        DispatchQueue.global(qos: .userInitiated).async {
            do {
                let r = try Opener.open(files, workDir: work)
                Task { @MainActor in texts = r.texts; opened = r.files; busy = false; inputs = [] }
            } catch {
                let msg = (error as? RSXError)?.description ?? error.localizedDescription
                Task { @MainActor in self.error = msg; busy = false }
            }
        }
    }
}

/// Sorts incoming ciphertext and opens it with the right chat key (the carrier has no chat label,
/// so each paired chat is tried; wrong keys fail authentication).
enum Opener {
    struct Result { var texts: [RXAIContainer] = []; var files: [URL] = [] }

    static func open(_ inputs: [URL], workDir: URL) throws -> Result {
        var res = Result()
        var archives: [URL] = []
        var qrPNGs: [URL] = []
        for u in inputs {
            let head = firstBytes(u)
            if RedXQR.isPNG(head) { qrPNGs.append(u); continue }
            if head.starts(with: Array("RSX3".utf8)) { archives.append(u); continue }
            if head.starts(with: RXAIContainer.magic) {
                let c = try RXAIContainer.parse(Array(try Data(contentsOf: u)))
                if c.flags & RXAIContainer.flagPassword != 0 { throw RSXError.invalid("That's a pairing invite. Open it from Pair, then Join.") }
                res.texts.append(c); continue
            }
            throw RSXError.notRedSecret
        }
        // QR images: text messages stand alone; archive images / chunk sets become one archive.
        var setPNGs: [URL] = []
        for u in qrPNGs {
            let blob = try RedXQR.decode(png: Array(try Data(contentsOf: u)))
            if case .text(let c)? = FilePackage.classify(blob) { res.texts.append(c) } else { setPNGs.append(u) }
        }
        if !setPNGs.isEmpty {
            archives.append(try FilePackage.archiveFromQRs(setPNGs, decoder: EmbeddedPythonQREncoder.shared, workDir: workDir))
        }
        for a in archives { res.files += try openArchive(a, workDir: workDir) }
        return res
    }

    static func firstBytes(_ u: URL) -> [UInt8] {
        guard let h = try? FileHandle(forReadingFrom: u) else { return [] }
        defer { try? h.close() }
        let d: Data? = (try? h.read(upToCount: 8)) ?? nil
        return d.map { Array($0) } ?? []
    }

    static func openArchive(_ a: URL, workDir: URL) throws -> [URL] {
        for chat in GroupStore.chats() {
            guard let s = try? ChatKeys.openSession(chat) else { continue }
            defer { s.close() }
            if let files = try? FilePackage.open(a, session: s, workDir: workDir) { return files }
        }
        throw RSXError.notRedSecret
    }
}
