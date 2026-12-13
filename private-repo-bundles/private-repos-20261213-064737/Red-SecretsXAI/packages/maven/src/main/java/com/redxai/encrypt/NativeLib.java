package com.redxai.encrypt;

import java.io.*;
import java.lang.foreign.*;
import java.lang.invoke.MethodHandle;
import java.lang.invoke.MethodHandles;
import java.nio.file.*;

/** Loads bundled librsx and exposes FFM handles. */
final class NativeLib {
    private static final Linker LINKER = Linker.nativeLinker();
    private static final SymbolLookup LIB;
    private static final ValueLayout.OfLong SZ = ValueLayout.JAVA_LONG;

    static final MethodHandle SESS_OPEN, SESS_CLOSE, SEAL3, OPEN3, FREE,
            ENC_FOLDER, DEC_FOLDER, ENC_DRIVE, DEC_DRIVE, HW_TOKEN, HW_TOKEN_EX, HW_PROVIDER_NAME, HW_PROVIDER_STRENGTH, DURESS_SIZE, DURESS_OPEN,
            RATCHET_CREATE, RATCHET_CLOSE, RATCHET_SEAL, RATCHET_OPEN, DURESS_SEAL, ARCHIVE_PREVIEW;

    static {
        try {
            String path = extractNative();
            System.load(path);
            LIB = SymbolLookup.loaderLookup();
            SESS_OPEN = mh("rsx_session_open", FunctionDescriptor.of(ValueLayout.ADDRESS,
                    ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            SESS_CLOSE = mh("rsx_session_close", FunctionDescriptor.ofVoid(ValueLayout.ADDRESS));
            SEAL3 = mh("rsx_seal3", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            OPEN3 = mh("rsx_open3", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            FREE = mh("rsx_free", FunctionDescriptor.ofVoid(ValueLayout.ADDRESS));
            // progress + cancel: address, address, address (nullable progress/ud/cancel)
            FunctionDescriptor arch = FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS,
                    ValueLayout.ADDRESS, SZ, ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS);
            ENC_FOLDER = mh("rsx_encrypt_folder", arch);
            DEC_FOLDER = mh("rsx_decrypt_folder", arch);
            ENC_DRIVE = mh("rsx_encrypt_drive", arch);
            DEC_DRIVE = mh("rsx_decrypt_drive", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS,
                    ValueLayout.ADDRESS, SZ, ValueLayout.JAVA_INT, ValueLayout.ADDRESS,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            HW_TOKEN = mh("rsx_hw_token", FunctionDescriptor.of(ValueLayout.JAVA_INT, ValueLayout.ADDRESS));
            HW_TOKEN_EX = mh("rsx_hw_token_ex", FunctionDescriptor.of(ValueLayout.JAVA_INT, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            HW_PROVIDER_STRENGTH = mh("rsx_hw_provider_strength", FunctionDescriptor.of(ValueLayout.JAVA_INT));
            HW_PROVIDER_NAME = mh("rsx_hw_provider_name", FunctionDescriptor.of(ValueLayout.ADDRESS));
            DURESS_SIZE = mh("rsx_duress_size", FunctionDescriptor.of(ValueLayout.JAVA_LONG, ValueLayout.JAVA_INT, ValueLayout.JAVA_INT));
            DURESS_OPEN = mh("rsx_duress_open", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ, ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            DURESS_SEAL = mh("rsx_duress_seal", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS,
                    ValueLayout.JAVA_INT, ValueLayout.JAVA_INT, ValueLayout.JAVA_INT, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            ARCHIVE_PREVIEW = mh("rsx_archive_preview", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ,
                    ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            RATCHET_CREATE = mh("rsx_ratchet_create", FunctionDescriptor.of(ValueLayout.ADDRESS,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            RATCHET_CLOSE = mh("rsx_ratchet_close", FunctionDescriptor.ofVoid(ValueLayout.ADDRESS));
            RATCHET_SEAL = mh("rsx_ratchet_seal", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS));
            RATCHET_OPEN = mh("rsx_ratchet_open", FunctionDescriptor.of(ValueLayout.JAVA_INT,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS, SZ, ValueLayout.ADDRESS, SZ,
                    ValueLayout.ADDRESS, ValueLayout.ADDRESS));
        } catch (NativeLibraryException e) {
            throw e;
        } catch (Throwable t) {
            throw new NativeLibraryException(t.getMessage() != null ? t.getMessage()
                    : "Red-XAI native library (librsx) is missing or failed to load");
        }
    }

    private static MethodHandle mh(String name, FunctionDescriptor fd) {
        var sym = LIB.find(name);
        if (sym.isPresent()) return LINKER.downcallHandle(sym.get(), fd);
        // Symbol not exported by this build (e.g. drive mode on Windows): bind a handle of
        // the same type that throws on call, so class init still succeeds.
        var type = fd.toMethodType();
        MethodHandle thrower = MethodHandles.throwException(type.returnType(), UnsupportedOperationException.class)
                .bindTo(new UnsupportedOperationException(name + ": not supported on this platform"));
        return MethodHandles.dropArguments(thrower, 0, type.parameterList());
    }

    private static String extractNative() throws IOException {
        String env = System.getenv("RSX_LIB");
        if (env != null && Files.isRegularFile(Path.of(env))) return env;
        String os = System.getProperty("os.name", "").toLowerCase();
        String arch = System.getProperty("os.arch", "").toLowerCase();
        String plat, libName;
        if (os.contains("linux")) {
            plat = (arch.contains("aarch64") || arch.equals("arm64")) ? "linux-aarch64" : "linux-x86_64";
            libName = "librsx.so";
        } else if (os.contains("mac") || os.contains("darwin")) {
            plat = (arch.contains("aarch64") || arch.equals("arm64")) ? "darwin-arm64" : "darwin-x86_64";
            libName = "librsx.dylib";
        } else if (os.contains("win")) {
            plat = "win-x86_64";
            libName = "librsx.dll";
        } else {
            throw new NativeLibraryException();
        }
        String res = "/native/" + plat + "/" + libName;
        try (InputStream in = NativeLib.class.getResourceAsStream(res)) {
            if (in == null) throw new NativeLibraryException("Bundled native not found for " + plat);
            Path tmp = Files.createTempDirectory("redxai-native");
            tmp.toFile().deleteOnExit();
            Path out = tmp.resolve(libName);
            Files.copy(in, out, StandardCopyOption.REPLACE_EXISTING);
            out.toFile().deleteOnExit();
            out.toFile().setExecutable(true);
            return out.toAbsolutePath().toString();
        }
    }

    /** Progress upcall: forwards to the caller and also raises the cancel flag on the calling thread. */
    static MemorySegment progressStub(Arena a, RedSecret.ProgressFn progress,
                                      java.util.concurrent.atomic.AtomicBoolean cancel, MemorySegment cancelSeg) {
        if (progress == null && cancel == null) return MemorySegment.NULL;
        try {
            ProgressBridge br = new ProgressBridge(progress, cancel, cancelSeg);
            MethodHandle target = java.lang.invoke.MethodHandles.lookup().findVirtual(ProgressBridge.class, "call",
                    java.lang.invoke.MethodType.methodType(void.class, long.class, long.class, MemorySegment.class)).bindTo(br);
            return LINKER.upcallStub(target, FunctionDescriptor.ofVoid(ValueLayout.JAVA_LONG, ValueLayout.JAVA_LONG, ValueLayout.ADDRESS), a);
        } catch (ReflectiveOperationException e) { throw new RedXAIException("progress bridge: " + e); }
    }
    static final class ProgressBridge {
        final RedSecret.ProgressFn p; final java.util.concurrent.atomic.AtomicBoolean c; final MemorySegment flag;
        ProgressBridge(RedSecret.ProgressFn p, java.util.concurrent.atomic.AtomicBoolean c, MemorySegment flag) { this.p = p; this.c = c; this.flag = flag; }
        void call(long done, long total, MemorySegment ud) {
            if (c != null && c.get()) flag.set(ValueLayout.JAVA_INT, 0, 1);
            if (p != null) try { p.onProgress(done, total); } catch (Throwable ignored) { }
        }
    }

    static MemorySegment copyBytes(Arena a, byte[] b) {
        if (b == null || b.length == 0) return MemorySegment.NULL;
        MemorySegment s = a.allocate(b.length);
        MemorySegment.copy(b, 0, s, ValueLayout.JAVA_BYTE, 0, b.length);
        return s;
    }
    static MemorySegment cstr(Arena a, String s) {
        byte[] utf = (s + "\0").getBytes(java.nio.charset.StandardCharsets.UTF_8);
        MemorySegment m = a.allocate(utf.length);
        MemorySegment.copy(utf, 0, m, ValueLayout.JAVA_BYTE, 0, utf.length);
        return m;
    }
    static byte[] toBytes(MemorySegment s, int n) {
        byte[] o = new byte[n];
        if (n > 0) MemorySegment.copy(s, ValueLayout.JAVA_BYTE, 0, o, 0, n);
        return o;
    }
}
