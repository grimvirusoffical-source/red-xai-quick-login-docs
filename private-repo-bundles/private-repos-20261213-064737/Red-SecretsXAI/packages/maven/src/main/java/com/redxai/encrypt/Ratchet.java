package com.redxai.encrypt;

import java.lang.foreign.*;

/** Forward-secure ratchet. Use try-with-resources; close() is idempotent. */
public final class Ratchet implements AutoCloseable {
    private MemorySegment r;
    public Ratchet(byte[] master32, byte[] salt16) {
        if (master32 == null || master32.length != 32) throw new IllegalArgumentException("master must be 32 bytes");
        if (salt16 != null && salt16.length != 16) throw new IllegalArgumentException("salt must be 16 bytes");
        try (Arena a = Arena.ofConfined()) {
            MemorySegment err = a.allocate(ValueLayout.JAVA_INT);
            r = (MemorySegment) NativeLib.RATCHET_CREATE.invokeExact(NativeLib.copyBytes(a, master32),
                    (MemorySegment) (salt16 == null ? MemorySegment.NULL : NativeLib.copyBytes(a, salt16)), err);
            if (r.address() == 0) throw new RedXAIException("ratchet_create failed (code " + err.get(ValueLayout.JAVA_INT, 0) + ")");
        } catch (RedXAIException e) { throw e; } catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
    private byte[] call(boolean seal, byte[] data, byte[] aad) {
        if (r == null) throw new IllegalStateException("ratchet is closed");
        java.util.Objects.requireNonNull(data, seal ? "plaintext" : "blob");
        try (Arena a = Arena.ofConfined()) {
            byte[] ad = aad == null ? new byte[0] : aad;
            MemorySegment op = a.allocate(ValueLayout.ADDRESS), ol = a.allocate(ValueLayout.JAVA_LONG);
            int rc = (int) (seal ? NativeLib.RATCHET_SEAL : NativeLib.RATCHET_OPEN).invokeExact(r,
                    NativeLib.copyBytes(a, ad), (long) ad.length, NativeLib.copyBytes(a, data), (long) data.length, op, ol);
            if (rc == -1) throw new WrongPasswordException();
            if (rc == -2) throw new NotRedSecretException();
            if (rc != 0) throw new RedXAIException((seal ? "ratchet_seal" : "ratchet_open") + " failed (code " + rc + ")");
            long n = ol.get(ValueLayout.JAVA_LONG, 0);
            MemorySegment p = op.get(ValueLayout.ADDRESS, 0);
            byte[] out = p.reinterpret(n).toArray(ValueLayout.JAVA_BYTE);
            NativeLib.FREE.invokeExact(p);
            return out;
        } catch (RedXAIException e) { throw e; } catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
    public byte[] seal(byte[] pt) { return call(true, pt, null); }
    public byte[] seal(byte[] pt, byte[] aad) { return call(true, pt, aad); }
    public byte[] open(byte[] blob) { return call(false, blob, null); }
    public byte[] open(byte[] blob, byte[] aad) { return call(false, blob, aad); }
    @Override public synchronized void close() {
        if (r == null) return;
        try { NativeLib.RATCHET_CLOSE.invokeExact(r); } catch (Throwable t) { throw new RedXAIException(t.toString()); }
        finally { r = null; }
    }
}
