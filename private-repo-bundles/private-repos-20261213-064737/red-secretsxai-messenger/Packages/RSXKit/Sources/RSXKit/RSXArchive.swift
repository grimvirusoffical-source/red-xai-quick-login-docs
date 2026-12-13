import Foundation
import CRsx

/// Cancellation flag shared with librsx (`const volatile int *cancel`). Set from any thread.
public final class RSXCancel {
    let flag: UnsafeMutablePointer<Int32>
    public init() { flag = .allocate(capacity: 1); flag.initialize(to: 0) }
    deinit { flag.deallocate() }
    public func cancel() { flag.pointee = 1 }
    public var isCancelled: Bool { flag.pointee != 0 }
}

private final class ProgressBox { let fn: (UInt64, UInt64) -> Void; init(_ f: @escaping (UInt64, UInt64) -> Void) { fn = f } }
private let progressThunk: rsx_progress_cb = { done, total, ud in
    guard let ud else { return }
    Unmanaged<ProgressBox>.fromOpaque(ud).takeUnretainedValue().fn(done, total)
}

public struct RSXArchiveEntry: Equatable {
    public enum Kind: Equatable { case file, folder, symlink, raw, rejected }
    public var path: String
    public var kind: Kind
    public var size: UInt64
}

/// rsx's own streaming folder archive (RSXA v1 inside RSX3 v2): rsx_encrypt_folder /
/// rsx_decrypt_folder / rsx_archive_preview. Streams file to file in blocks, so large videos never
/// sit in memory. Extraction refuses absolute paths, `..` escapes and unsafe links (rsx rules).
/// The messenger seals single files the same way (a folder holding one file) so names survive.
public extension RSXSession {
    static let archiveCompress: UInt32 = 0x01   // RSX_ARCH_COMPRESS (skipped by rsx for already-compressed types)

    func encryptFolder(_ src: URL, to out: URL, aad: [UInt8] = [], flags: UInt32 = RSXSession.archiveCompress,
                       cancel: RSXCancel? = nil, progress: ((UInt64, UInt64) -> Void)? = nil) throws {
        let h = try require()
        let box = progress.map { Unmanaged.passRetained(ProgressBox($0)) }
        defer { box?.release() }
        let rc = aad.withUnsafeBufferPointer { a in
            rsx_encrypt_folder(h, src.path, out.path, a.baseAddress, a.count, flags,
                               box == nil ? nil : progressThunk, box?.toOpaque(), cancel.map { UnsafePointer($0.flag) })
        }
        try rsxCheck(rc)
    }

    func decryptFolder(_ archive: URL, into dest: URL, aad: [UInt8] = [], flags: UInt32 = 0,
                       cancel: RSXCancel? = nil, progress: ((UInt64, UInt64) -> Void)? = nil) throws {
        let h = try require()
        try FileManager.default.createDirectory(at: dest, withIntermediateDirectories: true)
        let box = progress.map { Unmanaged.passRetained(ProgressBox($0)) }
        defer { box?.release() }
        let rc = aad.withUnsafeBufferPointer { a in
            rsx_decrypt_folder(h, archive.path, dest.path, a.baseAddress, a.count, flags,
                               box == nil ? nil : progressThunk, box?.toOpaque(), cancel.map { UnsafePointer($0.flag) })
        }
        try rsxCheck(rc)
    }

    /// Lists an archive without extracting (authenticates the whole stream).
    func previewArchive(_ archive: URL, aad: [UInt8] = [], cap: Int = 512) throws -> [RSXArchiveEntry] {
        let h = try require()
        var entries = [rsx_preview_entry](repeating: rsx_preview_entry(), count: cap)
        var count = 0
        var diag = rsx_diag_report()
        let rc = aad.withUnsafeBufferPointer { a in
            entries.withUnsafeMutableBufferPointer { e in
                rsx_archive_preview(h, archive.path, a.baseAddress, a.count, e.baseAddress, e.count, &count, &diag)
            }
        }
        try rsxCheck(rc)
        return entries.prefix(min(count, cap)).map { e in
            var pe = e
            let path = withUnsafeBytes(of: &pe.path) { raw in
                String(decoding: raw.prefix(while: { $0 != 0 }), as: UTF8.self)
            }
            let kind: RSXArchiveEntry.Kind
            switch e.type { case 0: kind = .file; case 1: kind = .folder; case 2: kind = .symlink; case 3: kind = .raw; default: kind = .rejected }
            return RSXArchiveEntry(path: path, kind: kind, size: e.size)
        }
    }
}
