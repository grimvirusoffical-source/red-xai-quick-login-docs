import Foundation

/// Multi-image red-X QR support, provided by JF's Python package (redsecretsxai.fountain_encode +
/// _image.encode_image). Implemented by the embedded interpreter in the app and by the host
/// Python in tests. Works with files on disk so big sets never sit in memory at once.
public protocol RedXQRSetEncoding {
    /// Encodes the sealed file as `n` PNGs (k source + n-k repair, fountain scheme 1) into outDir.
    /// k == 1 means one plain red-X PNG of the whole blob (no RXFC framing).
    func encodeQRSet(sealedFile: URL, k: Int, n: Int, outDir: URL) throws -> [URL]
    /// Reassembles RXFC chunk files (already decoded from PNG by librsx) into outFile.
    func unpackChunks(chunkFiles: [URL], outFile: URL) throws
}

public enum FileCarrier: String, Codable, CaseIterable { case qr, file }

public struct CarrierPlan: Equatable {
    public var carrier: FileCarrier
    public var sourceImages: Int      // k
    public var totalImages: Int       // n (includes repair images)
    public var approxPNGBytes: Int
    public var qrAllowed: Bool
}

/// Files and folders for the messenger, sealed only with rsx:
/// - packaging + encryption: rsx_encrypt_folder (RSXA v1 streaming archive inside RSX3 v2). A single
///   file is staged as a one-item folder so its name survives. No other archive or crypto code.
/// - carriers: the sealed archive as a `.Red_SecretXAI` attachment, or red-X QR image(s).
public enum FilePackage {
    public static let fileExtension = "Red_SecretXAI"
    /// Sealed bytes per red-X image. ~16 KB gives ~6 MB PNGs (the encoder stores pixels uncompressed).
    public static let perImagePayload = 16_000
    public static let autoQRMaxImages = 4
    public static let manualQRMaxImages = 64
    static let approxPNGBytesPerPayloadByte = 370

    public static func fountainParams(sealedBytes: Int) -> (k: Int, n: Int) {
        let k = max(1, Int((Double(sealedBytes) / Double(perImagePayload)).rounded(.up)))
        if k == 1 { return (1, 1) }
        return (k, k + max(1, Int((Double(k) / 4).rounded(.up))))   // ~25% repair: survives a lost image
    }

    public static func plan(sealedBytes: Int, override: FileCarrier? = nil) -> CarrierPlan {
        let (k, n) = fountainParams(sealedBytes: sealedBytes)
        let allowed = n <= manualQRMaxImages
        let auto: FileCarrier = n <= autoQRMaxImages ? .qr : .file
        let want = override ?? auto
        let chosen: FileCarrier = (want == .qr && allowed) ? .qr : .file
        let per = min(sealedBytes, perImagePayload) + 60
        return CarrierPlan(carrier: chosen, sourceImages: k, totalImages: n,
                           approxPNGBytes: n * per * approxPNGBytesPerPayloadByte, qrAllowed: allowed)
    }

    /// Rough sealed size before sealing (archive framing + RSX3 chunk tags), for the UI estimate.
    public static func estimateSealedBytes(of items: [URL]) -> Int {
        var total = 256
        let fm = FileManager.default
        for u in items {
            var isDir: ObjCBool = false
            guard fm.fileExists(atPath: u.path, isDirectory: &isDir) else { continue }
            if isDir.boolValue, let en = fm.enumerator(at: u, includingPropertiesForKeys: [.fileSizeKey]) {
                for case let f as URL in en {
                    total += ((try? f.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0) + 64 + f.lastPathComponent.utf8.count
                }
            } else {
                total += ((try? u.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0) + 64 + u.lastPathComponent.utf8.count
            }
        }
        return total + total / 1024 * 20
    }

    /// Stages items (copy-on-write clones on APFS) and seals them with rsx_encrypt_folder.
    /// One folder picked = that folder's name is kept as the top level; files are kept by name.
    public static func seal(_ items: [URL], session: RSXSession, workDir: URL, name: String? = nil,
                            cancel: RSXCancel? = nil, progress: ((UInt64, UInt64) -> Void)? = nil) throws -> URL {
        guard !items.isEmpty else { throw RSXError.invalid("Choose a file or folder first.") }
        let fm = FileManager.default
        let stage = workDir.appendingPathComponent("stage-\(UUID().uuidString)", isDirectory: true)
        let root = stage.appendingPathComponent("Red-SecretsXAI", isDirectory: true)
        try fm.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: stage) }
        var used = Set<String>()
        for u in items {
            var base = u.lastPathComponent.isEmpty ? "item" : u.lastPathComponent
            if used.contains(base) { base = "\(used.count + 1)-\(base)" }
            used.insert(base)
            try fm.copyItem(at: u, to: root.appendingPathComponent(base))
        }
        let label = (name ?? (items.count == 1 ? items[0].lastPathComponent : "\(items.count) items"))
            .replacingOccurrences(of: "/", with: "-")
        let out = workDir.appendingPathComponent("\(label).\(fileExtension)")
        try? fm.removeItem(at: out)
        try session.encryptFolder(root, to: out, cancel: cancel, progress: progress)
        return out
    }

    /// Decrypts into a fresh folder under workDir and returns the extracted top-level items.
    public static func open(_ archive: URL, session: RSXSession, workDir: URL,
                            cancel: RSXCancel? = nil, progress: ((UInt64, UInt64) -> Void)? = nil) throws -> [URL] {
        let dest = workDir.appendingPathComponent("open-\(UUID().uuidString)", isDirectory: true)
        do {
            try session.decryptFolder(archive, into: dest, cancel: cancel, progress: progress)
        } catch {
            try? FileManager.default.removeItem(at: dest)
            throw error
        }
        let fm = FileManager.default
        var top = (try? fm.contentsOfDirectory(at: dest, includingPropertiesForKeys: nil)) ?? []
        // Unwrap our staging folder so the user sees their own files/folders.
        if top.count == 1, top[0].lastPathComponent == "Red-SecretsXAI" {
            top = (try? fm.contentsOfDirectory(at: top[0], includingPropertiesForKeys: nil)) ?? []
        }
        return top.sorted { $0.lastPathComponent < $1.lastPathComponent }
    }

    // MARK: QR carrier

    /// Sealed archive -> red-X PNG(s) in outDir.
    public static func makeQRs(sealedFile: URL, encoder: RedXQRSetEncoding, outDir: URL) throws -> [URL] {
        let size = (try? sealedFile.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
        let p = fountainParams(sealedBytes: size)
        guard p.n <= manualQRMaxImages else {
            throw RSXError.invalid("That's too big for QR images (\(p.n) images). Send it as a file instead.")
        }
        try FileManager.default.createDirectory(at: outDir, withIntermediateDirectories: true)
        return try encoder.encodeQRSet(sealedFile: sealedFile, k: p.k, n: p.n, outDir: outDir)
    }

    public enum Decoded: Equatable { case text(RXAIContainer), archive([UInt8]), chunk([UInt8]) }

    /// Classifies what a red-X PNG or attachment carries.
    public static func classify(_ bytes: [UInt8]) -> Decoded? {
        if bytes.starts(with: RXAIContainer.magic), let c = try? RXAIContainer.parse(bytes) { return .text(c) }
        if bytes.starts(with: Array("RXFC".utf8)) { return .chunk(bytes) }
        if bytes.starts(with: Array("RSX3".utf8)) { return .archive(bytes) }
        return nil
    }

    /// Red-X PNG set -> sealed archive file. Single image: decoded blob directly. Several images:
    /// librsx decodes each PNG, JF's fountain code reassembles (any k of n images are enough).
    public static func archiveFromQRs(_ pngs: [URL], decoder: RedXQRSetEncoding?, workDir: URL) throws -> URL {
        let fm = FileManager.default
        let dir = workDir.appendingPathComponent("qrset-\(UUID().uuidString)", isDirectory: true)
        try fm.createDirectory(at: dir, withIntermediateDirectories: true)
        var chunks: [URL] = []
        for (i, u) in pngs.enumerated() {
            let blob = try RedXQR.decode(png: Array(try Data(contentsOf: u)))
            switch classify(blob) {
            case .archive(let b)?:
                let out = workDir.appendingPathComponent("received-\(UUID().uuidString).\(fileExtension)")
                try Data(b).write(to: out)
                try? fm.removeItem(at: dir)
                return out
            case .chunk(let b)?:
                let c = dir.appendingPathComponent(String(format: "chunk_%04d.rxfc", i))
                try Data(b).write(to: c); chunks.append(c)
            default:
                throw RSXError.notRedSecret
            }
        }
        guard let decoder else { throw RSXError.invalid("Open Red-SecretsXAI to join a multi-image QR set.") }
        let out = workDir.appendingPathComponent("received-\(UUID().uuidString).\(fileExtension)")
        defer { try? fm.removeItem(at: dir) }
        do { try decoder.unpackChunks(chunkFiles: chunks, outFile: out) }
        catch { throw RSXError.invalid("Not enough QR images yet (\(chunks.count) read). Add the rest of the set.") }
        return out
    }
}
