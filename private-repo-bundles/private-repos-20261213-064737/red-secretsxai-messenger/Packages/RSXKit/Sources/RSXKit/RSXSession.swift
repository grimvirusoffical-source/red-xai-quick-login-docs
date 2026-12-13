import CRsx

/// An unlocked rsx keymap (KXAI). Opening costs one Argon2id run (256 MiB, t=3, p=4 in shipping
/// librsx), so open once and keep it only as long as needed. If the keymap file does not exist yet,
/// librsx creates it (this is how the Python easy API makes password-mode keymaps).
public final class RSXSession {
    private var handle: OpaquePointer?

    public init(password: [UInt8], keymapPath: String) throws {
        var err: Int32 = 0
        let h = password.withUnsafeBufferPointer { pw in
            rsx_session_open(pw.baseAddress, pw.count, keymapPath, &err)
        }
        guard let h = h else { throw RSXError.from(err == 0 ? -99 : err) }
        handle = h
    }

    /// Opens with a host generation pin stored outside the keymap folder (rollback detection).
    public init(password: [UInt8], keymapPath: String, pinPath: String) throws {
        var err: Int32 = 0
        var warn: UInt32 = 0
        let h = password.withUnsafeBufferPointer { pw in
            rsx_session_open_pinned(pw.baseAddress, pw.count, keymapPath, pinPath, &warn, &err)
        }
        guard let h = h else { throw RSXError.from(err == 0 ? -99 : err) }
        handle = h
        self.warnings = warn
    }

    /// RSX_WARN_* bits from a pinned open (0 for a plain open).
    public private(set) var warnings: UInt32 = 0
    public var rollbackDetected: Bool { warnings & 0x1 != 0 }

    deinit { close() }

    public func close() {
        if let h = handle { rsx_session_close(h); handle = nil }
    }

    func require() throws -> OpaquePointer {
        guard let h = handle else { throw RSXError.invalid("The key is locked.") }
        return h
    }

    /// RSX3 seal in memory (rsx_seal3).
    public func seal3(_ plaintext: [UInt8], aad: [UInt8] = []) throws -> [UInt8] {
        let h = try require()
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        let rc = aad.withUnsafeBufferPointer { a in
            plaintext.withUnsafeBufferPointer { p in
                rsx_seal3(h, a.baseAddress, a.count, p.baseAddress, p.count, &out, &outLen)
            }
        }
        try rsxCheck(rc)
        return takeRSXBuffer(out, outLen, wipe: false)
    }

    /// RSX3 open in memory (rsx_open3). Plaintext buffer from librsx is wiped after copying.
    public func open3(_ blob: [UInt8], aad: [UInt8] = []) throws -> [UInt8] {
        let h = try require()
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        let rc = aad.withUnsafeBufferPointer { a in
            blob.withUnsafeBufferPointer { b in
                rsx_open3(h, a.baseAddress, a.count, b.baseAddress, b.count, &out, &outLen)
            }
        }
        try rsxCheck(rc)
        return takeRSXBuffer(out, outLen, wipe: true)
    }

    /// RSXC size-band seal (rsx_sealc); band -1 = smallest band that fits.
    public func sealBanded(_ data: [UInt8], aad: [UInt8] = [], band: Int32 = -1) throws -> [UInt8] {
        let h = try require()
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        let rc = aad.withUnsafeBufferPointer { a in
            data.withUnsafeBufferPointer { d in
                rsx_sealc(h, a.baseAddress, a.count, d.baseAddress, d.count, band, &out, &outLen)
            }
        }
        try rsxCheck(rc)
        return takeRSXBuffer(out, outLen, wipe: false)
    }

    public func openBanded(_ blob: [UInt8], aad: [UInt8] = [], requiredCaps: UInt32 = 0) throws -> [UInt8] {
        let h = try require()
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        var caps: UInt32 = 0
        let rc = aad.withUnsafeBufferPointer { a in
            blob.withUnsafeBufferPointer { b in
                rsx_openc(h, a.baseAddress, a.count, b.baseAddress, b.count, requiredCaps, &out, &outLen, &caps)
            }
        }
        try rsxCheck(rc)
        return takeRSXBuffer(out, outLen, wipe: true)
    }
}
