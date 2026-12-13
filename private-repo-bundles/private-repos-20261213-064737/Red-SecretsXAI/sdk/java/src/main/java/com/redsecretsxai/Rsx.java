package com.redsecretsxai;

import java.lang.foreign.*;
import java.lang.invoke.MethodHandle;
import java.nio.file.*;
import java.util.function.BooleanSupplier;

/** Panama FFM binding to frozen librsx ABI v1 (JDK 21+). */
public final class Rsx implements AutoCloseable {
    private static final Linker LINKER = Linker.nativeLinker();
    private static final SymbolLookup LIB;
    static {
        String root = System.getenv().getOrDefault("RSX_ROOT",
                Path.of("").toAbsolutePath().resolve("../..").normalize().toString());
        String so = System.getenv().getOrDefault("RSX_LIB",
                Path.of(root, "core", "build", "librsx.so").toString());
        System.load(so);
        LIB = SymbolLookup.loaderLookup();
    }

    private static MethodHandle mh(String name, FunctionDescriptor fd) {
        return LINKER.downcallHandle(LIB.find(name).orElseThrow(() -> new UnsatisfiedLinkError(name)), fd);
    }

    private static final ValueLayout.OfLong SZ = ValueLayout.JAVA_LONG; // size_t on LP64

    private static final MethodHandle ABI = mh("rsx_abi_version", FunctionDescriptor.of(ValueLayout.JAVA_INT));
    private static final MethodHandle SHA = mh("rsx_sha256", FunctionDescriptor.ofVoid(ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS));
    private static final MethodHandle HMAC = mh("rsx_hmac_sha256", FunctionDescriptor.ofVoid(
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS));
    private static final MethodHandle HKDF = mh("rsx_hkdf_sha256", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ));
    private static final MethodHandle AEAD = mh("rsx_aead_encrypt", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
    private static final MethodHandle ARGON2EXT = mh("rsx_argon2id_ext", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ,
            ValueLayout.JAVA_INT, ValueLayout.JAVA_INT, ValueLayout.JAVA_INT, ValueLayout.ADDRESS, SZ));
    private static final MethodHandle ARGON2 = mh("rsx_argon2id", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ,
            ValueLayout.JAVA_INT, ValueLayout.JAVA_INT, ValueLayout.JAVA_INT, ValueLayout.ADDRESS, SZ));
    private static final MethodHandle SESS_OPEN = mh("rsx_session_open", FunctionDescriptor.of(ValueLayout.ADDRESS,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
    private static final MethodHandle SESS_CLOSE = mh("rsx_session_close", FunctionDescriptor.ofVoid(ValueLayout.ADDRESS));
    private static final MethodHandle SEAL3 = mh("rsx_seal3", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
    private static final MethodHandle OPEN3 = mh("rsx_open3", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
    private static final MethodHandle OPEN1 = mh("rsx_open1", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
    private static final MethodHandle OPEN2 = mh("rsx_open2", FunctionDescriptor.of(ValueLayout.JAVA_INT,
            ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
    private static final MethodHandle FREE = mh("rsx_free", FunctionDescriptor.ofVoid(ValueLayout.ADDRESS));

    public static final int OK = 0, E_RANGE = -6;

    private static MemorySegment copyBytes(Arena a, byte[] b) {
        if (b == null || b.length == 0) return MemorySegment.NULL;
        MemorySegment s = a.allocate(b.length);
        MemorySegment.copy(b, 0, s, ValueLayout.JAVA_BYTE, 0, b.length);
        return s;
    }
    private static MemorySegment cstr(Arena a, String s) {
        byte[] utf = (s + "\0").getBytes(java.nio.charset.StandardCharsets.UTF_8);
        MemorySegment m = a.allocate(utf.length);
        MemorySegment.copy(utf, 0, m, ValueLayout.JAVA_BYTE, 0, utf.length);
        return m;
    }
    private static byte[] toBytes(MemorySegment s, int n) {
        byte[] o = new byte[n];
        if (n > 0) MemorySegment.copy(s, ValueLayout.JAVA_BYTE, 0, o, 0, n);
        return o;
    }

    private MemorySegment session;
    private final Arena arena = Arena.ofConfined();

    public static int abiVersion() {
        try { return (int) ABI.invokeExact(); } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static byte[] sha256(byte[] msg) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment o = a.allocate(32);
            SHA.invokeExact(copyBytes(a, msg), (long) msg.length, o);
            return toBytes(o, 32);
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static byte[] hmac(byte[] k, byte[] m) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment o = a.allocate(32);
            HMAC.invokeExact(copyBytes(a, k), (long) k.length, copyBytes(a, m), (long) m.length, o);
            return toBytes(o, 32);
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static byte[] hkdf(byte[] ikm, byte[] salt, byte[] info, int L) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment o = a.allocate(L);
            int rc = (int) HKDF.invokeExact(copyBytes(a, ikm), (long) ikm.length,
                    copyBytes(a, salt), (long) salt.length, copyBytes(a, info), (long) info.length, o, (long) L);
            if (rc != 0) throw new RuntimeException("hkdf " + rc);
            return toBytes(o, L);
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public record Aead(byte[] ct, byte[] tag) {}
    public static Aead aeadEncrypt(byte[] key, byte[] nonce, byte[] aad, byte[] pt) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment ct = a.allocate(Math.max(pt.length, 1));
            MemorySegment tag = a.allocate(16);
            int rc = (int) AEAD.invokeExact(copyBytes(a, key), copyBytes(a, nonce),
                    copyBytes(a, aad), (long) aad.length, copyBytes(a, pt), (long) pt.length, ct, tag);
            if (rc != 0) throw new RuntimeException("aead " + rc);
            return new Aead(toBytes(ct, pt.length), toBytes(tag, 16));
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static byte[] argon2Ext(byte[] pw, byte[] salt, byte[] sec, byte[] ad,
                                   int tCost, int mKib, int p, int outLen) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment o = a.allocate(outLen);
            int rc = (int) ARGON2EXT.invokeExact(copyBytes(a, pw), (long) pw.length, copyBytes(a, salt), (long) salt.length,
                    copyBytes(a, sec), (long) sec.length, copyBytes(a, ad), (long) ad.length,
                    tCost, mKib, p, o, (long) outLen);
            if (rc != 0) throw new RuntimeException("argon2 " + rc);
            return toBytes(o, outLen);
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static int argon2Rc(byte[] pw, byte[] salt, int tCost, int mKib, int p) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment o = a.allocate(32);
            return (int) ARGON2.invokeExact(copyBytes(a, pw), (long) pw.length, copyBytes(a, salt), (long) salt.length,
                    tCost, mKib, p, o, 32L);
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static int open1Rc(byte[] pw, byte[] blob) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
            MemorySegment outLen = a.allocate(SZ);
            int rc = (int) OPEN1.invokeExact(copyBytes(a, pw), (long) pw.length, copyBytes(a, blob), (long) blob.length,
                    outPtr, outLen);
            if (rc == 0) FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
            return rc;
        } catch (Throwable e) { throw new RuntimeException(e); }
    }
    public static byte[] open1Ok(byte[] pw, byte[] blob) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
            MemorySegment outLen = a.allocate(SZ);
            int rc = (int) OPEN1.invokeExact(copyBytes(a, pw), (long) pw.length, copyBytes(a, blob), (long) blob.length, outPtr, outLen);
            if (rc != 0) throw new RuntimeException("open1 "+rc);
            long n = outLen.get(SZ, 0);
            MemorySegment p = outPtr.get(ValueLayout.ADDRESS, 0).reinterpret(n);
            byte[] out = toBytes(p, (int)n);
            FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
            return out;
        } catch (RuntimeException e) { throw e; } catch (Throwable e) { throw new RuntimeException(e); }
    }
    public static int open2Rc(byte[] pw, byte[] sk, byte[] blob) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
            MemorySegment outLen = a.allocate(SZ);
            int rc = (int) OPEN2.invokeExact(copyBytes(a, pw), (long) pw.length, copyBytes(a, sk),
                    copyBytes(a, blob), (long) blob.length, outPtr, outLen);
            if (rc == 0) FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
            return rc;
        } catch (Throwable e) { throw new RuntimeException(e); }
    }
    public static byte[] open2Ok(byte[] pw, byte[] sk, byte[] blob) {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
            MemorySegment outLen = a.allocate(SZ);
            int rc = (int) OPEN2.invokeExact(copyBytes(a, pw), (long) pw.length, copyBytes(a, sk),
                    copyBytes(a, blob), (long) blob.length, outPtr, outLen);
            if (rc != 0) throw new RuntimeException("open2 "+rc);
            long n = outLen.get(SZ, 0);
            MemorySegment p = outPtr.get(ValueLayout.ADDRESS, 0).reinterpret(n);
            byte[] out = toBytes(p, (int)n);
            FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
            return out;
        } catch (RuntimeException e) { throw e; } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public Rsx(byte[] password, String path) {
        try {
            MemorySegment err = arena.allocate(ValueLayout.JAVA_INT);
            session = (MemorySegment) SESS_OPEN.invokeExact(copyBytes(arena, password), (long) password.length,
                    cstr(arena, path), err);
            if (session.address() == 0)
                throw new RuntimeException("session_open " + err.get(ValueLayout.JAVA_INT, 0));
        } catch (RuntimeException e) { throw e;
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public static Rsx getMapSession(String path, byte[] password, BooleanSupplier onSetup) {
        if (!Files.exists(Path.of(path))) {
            if (onSetup == null || !onSetup.getAsBoolean()) return null;
        }
        return new Rsx(password, path);
    }

    private boolean closed;

    /** Same AUTH/FORMAT mapping as every other SDK. */
    public static class AuthException extends RuntimeException { public AuthException(String m) { super(m); } }
    public static class FormatException extends RuntimeException { public FormatException(String m) { super(m); } }
    private static RuntimeException rcError(String op, int rc) {
        if (rc == -1) return new AuthException(op + ": wrong password or the data was changed (-1)");
        if (rc == -2) return new FormatException(op + ": not a Red-SecretXAI blob (-2)");
        return new RuntimeException(op + " " + rc);
    }

    public byte[] seal3(byte[] aad, byte[] pt) {
        if (pt == null) throw new NullPointerException("plaintext must not be null");
        if (aad == null) aad = new byte[0];
        try (Arena a = Arena.ofConfined()) {
            MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
            MemorySegment outLen = a.allocate(SZ);
            int rc = (int) SEAL3.invokeExact(session, copyBytes(a, aad), (long) aad.length,
                    copyBytes(a, pt), (long) pt.length, outPtr, outLen);
            if (rc != 0) throw rcError("seal3", rc);
            long n = outLen.get(SZ, 0);
            MemorySegment p = outPtr.get(ValueLayout.ADDRESS, 0).reinterpret(n);
            byte[] out = toBytes(p, (int) n);
            FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
            return out;
        } catch (RuntimeException e) { throw e;
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    public byte[] open3(byte[] aad, byte[] blob) {
        if (blob == null) throw new NullPointerException("blob must not be null");
        if (aad == null) aad = new byte[0];
        try (Arena a = Arena.ofConfined()) {
            MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
            MemorySegment outLen = a.allocate(SZ);
            int rc = (int) OPEN3.invokeExact(session, copyBytes(a, aad), (long) aad.length,
                    copyBytes(a, blob), (long) blob.length, outPtr, outLen);
            if (rc != 0) throw rcError("open3", rc);
            long n = outLen.get(SZ, 0);
            MemorySegment p = outPtr.get(ValueLayout.ADDRESS, 0).reinterpret(n);
            byte[] out = toBytes(p, (int) n);
            FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
            return out;
        } catch (RuntimeException e) { throw e;
        } catch (Throwable e) { throw new RuntimeException(e); }
    }

    /** Idempotent: a second close() is a no-op. */
    @Override public synchronized void close() {
        if (closed) return;
        closed = true;
        try {
            if (session != null && session.address() != 0) {
                SESS_CLOSE.invokeExact(session);
                session = MemorySegment.NULL;
            }
            arena.close();
        } catch (Throwable e) { throw new RuntimeException(e); }
    }
}
