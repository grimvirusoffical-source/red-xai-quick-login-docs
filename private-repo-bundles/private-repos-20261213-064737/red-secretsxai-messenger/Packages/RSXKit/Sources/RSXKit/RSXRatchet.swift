import CRsx

/// rsx forward-secure ratchet (B10, RSXR2 blobs). One chain = one direction of a chat.
///
/// Honest limit: librsx cannot export/import the chain tip, so the app keeps the 32-byte master and
/// rebuilds the chain by stepping forward. Anyone holding the stored master can re-derive old message
/// keys, so the UI calls this "per-message keys", not forward secrecy.
public final class RSXRatchet {
    private var handle: OpaquePointer?

    public init(master: [UInt8], salt: [UInt8]) throws {
        guard master.count == 32, salt.count == 16 else { throw RSXError.badParameter }
        var err: Int32 = 0
        let h = master.withUnsafeBufferPointer { m in
            salt.withUnsafeBufferPointer { s in rsx_ratchet_create(m.baseAddress, s.baseAddress, &err) }
        }
        guard let h = h else { throw RSXError.from(err == 0 ? -99 : err) }
        handle = h
    }

    deinit { if let h = handle { rsx_ratchet_close(h) } }

    private func require() throws -> OpaquePointer {
        guard let h = handle else { throw RSXError.badParameter }
        return h
    }

    /// Next step index this chain will use.
    public func index() throws -> UInt64 {
        var i: UInt64 = 0
        try rsxCheck(rsx_ratchet_index(try require(), &i))
        return i
    }

    /// Advance one step without sealing (the emitted key is wiped immediately).
    public func skip() throws {
        var mk = [UInt8](repeating: 0, count: 32)
        let rc = rsx_ratchet_next(try require(), &mk)
        RSX.wipe(&mk)
        try rsxCheck(rc)
    }

    public func advance(to target: UInt64) throws {
        while try index() < target { try skip() }
    }

    public func seal(_ plaintext: [UInt8], aad: [UInt8] = []) throws -> [UInt8] {
        let h = try require()
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        let rc = aad.withUnsafeBufferPointer { a in
            plaintext.withUnsafeBufferPointer { p in
                rsx_ratchet_seal(h, a.baseAddress, a.count, p.baseAddress, p.count, &out, &outLen)
            }
        }
        try rsxCheck(rc)
        return takeRSXBuffer(out, outLen, wipe: false)
    }

    /// Opens only the blob for the chain's current index (librsx rejects others with RSX_E_FORMAT and
    /// leaves the state untouched).
    public func open(_ blob: [UInt8], aad: [UInt8] = []) throws -> [UInt8] {
        let h = try require()
        var out: UnsafeMutablePointer<UInt8>? = nil
        var outLen = 0
        let rc = aad.withUnsafeBufferPointer { a in
            blob.withUnsafeBufferPointer { b in
                rsx_ratchet_open(h, a.baseAddress, a.count, b.baseAddress, b.count, &out, &outLen)
            }
        }
        try rsxCheck(rc)
        return takeRSXBuffer(out, outLen, wipe: true)
    }
}
