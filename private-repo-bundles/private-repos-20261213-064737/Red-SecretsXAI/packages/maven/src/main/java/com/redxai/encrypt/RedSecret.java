package com.redxai.encrypt;

import java.io.*;
import java.lang.foreign.*;
import java.lang.invoke.MethodHandle;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.util.Base64;
import java.util.function.BooleanSupplier;

/** Beginner-easy encrypt/decrypt API. Default mode is the .red-xai-port keymap. */
public final class RedSecret {
    public static final String FILE_EXT = ".Red_SecretXAI";
    public static final String TEXT_PREFIX = "RXAI2.";
    public static final String IMAGE_ERR =
        "This .Red_SecretXAI is a red-X image (PNG). Image encrypt/decrypt needs the Python package red-xai-encrypt, or wait for v0.4 when the C++ image layer lands.";
    private static final byte[] MAGIC = {'R','X','A','I'};
    private static final byte[] PNG = {(byte)0x89,'P','N','G',0x0D,0x0A,0x1A,0x0A};
    private static final byte VER = 2, F_PASSWORD = 1, F_TEXT = 2;
    private static final String PORT_DIR = ".red-xai-port", PORT_KXAI = "session.kxai";

    private RedSecret() {}

    private static void mapRc(int rc) {
        if (rc == -1) throw new WrongPasswordException();
        if (rc == -2) throw new NotRedSecretException();
        if (rc == -15) throw new UnsupportedOperationException("Not supported on this platform (code -15)");
        if (rc != 0) throw new RedXAIException("Encryption error (code " + rc + ")");
    }

    private static byte[] pack(byte flags, byte[] kxai, String name) {
        byte[] nb = name.getBytes(StandardCharsets.UTF_8);
        if (nb.length > 255) throw new RedXAIException("Filename is too long");
        byte[] hdr = new byte[10];
        System.arraycopy(MAGIC, 0, hdr, 0, 4);
        hdr[4] = VER; hdr[5] = flags;
        hdr[6] = (byte)(kxai.length >> 8); hdr[7] = (byte)kxai.length;
        hdr[8] = (byte)(nb.length >> 8); hdr[9] = (byte)nb.length;
        byte[] o = new byte[10 + kxai.length + nb.length];
        System.arraycopy(hdr, 0, o, 0, 10);
        System.arraycopy(kxai, 0, o, 10, kxai.length);
        System.arraycopy(nb, 0, o, 10 + kxai.length, nb.length);
        return o;
    }

    private static record Unpacked(byte flags, byte[] kxai, String name, byte[] aad, byte[] rsx3) {}

    private static Unpacked unpack(byte[] data) {
        if (data.length >= 8) {
            boolean png = true;
            for (int i = 0; i < 8; i++) if (data[i] != PNG[i]) { png = false; break; }
            if (png) throw new NotRedSecretException(IMAGE_ERR);
        }
        if (data.length < 10 || data[0] != 'R' || data[1] != 'X' || data[2] != 'A' || data[3] != 'I')
            throw new NotRedSecretException();
        if (data[4] != VER) throw new NotRedSecretException("Unsupported Red-SecretXAI container version " + data[4]);
        byte flags = data[5];
        int klen = ((data[6] & 0xff) << 8) | (data[7] & 0xff);
        int nlen = ((data[8] & 0xff) << 8) | (data[9] & 0xff);
        int off = 10;
        if (data.length < off + klen + nlen + 4) throw new NotRedSecretException();
        byte[] kxai = new byte[klen];
        System.arraycopy(data, off, kxai, 0, klen); off += klen;
        String name = new String(data, off, nlen, StandardCharsets.UTF_8); off += nlen;
        byte[] aad = new byte[off];
        System.arraycopy(data, 0, aad, 0, off);
        byte[] rsx3 = new byte[data.length - off];
        System.arraycopy(data, off, rsx3, 0, rsx3.length);
        if (rsx3.length < 4 || rsx3[0] != 'R' || rsx3[1] != 'S' || rsx3[2] != 'X' || rsx3[3] != '3')
            throw new NotRedSecretException();
        return new Unpacked(flags, kxai, name, aad, rsx3);
    }

    public static Path defaultPortPath(String base) {
        String env = System.getenv("RSX_PORT_PATH");
        String b = base != null ? base : env;
        if (b == null) return Path.of("").toAbsolutePath().resolve(PORT_DIR);
        Path p = Path.of(b).toAbsolutePath();
        if (p.getFileName() != null && PORT_DIR.equals(p.getFileName().toString())) return p;
        return p.resolve(PORT_DIR);
    }

    private static boolean defaultSetupPrompt() {
        System.err.println();
        System.err.println("Red-SecretsXAI — first-time keymap setup");
        System.err.print("Create .red-xai-port? [yes/no]: ");
        try {
            BufferedReader br = new BufferedReader(new InputStreamReader(System.in));
            String line = br.readLine();
            if (line == null) return false;
            line = line.trim().toLowerCase();
            return line.equals("yes") || line.equals("y");
        } catch (IOException e) { return false; }
    }

    public static final int WARN_HW_BOUND = 0x20, WARN_HW_WEAK = 0x40;
    public static final int WARN_HW_BINDING_ONLY = 0x80, WARN_NO_DUMP_GUARD = 0x100, DURESS_SLOTS = 8;
    public static final String DUMP_GUARD_NOTE = "Memory dump protection could not be enabled on this system; secrets may appear in a crash dump.";
    public static java.util.List<String> warningMessages(int warn) {
        java.util.List<String> v = new java.util.ArrayList<>();
        if ((warn & (WARN_HW_WEAK | WARN_HW_BINDING_ONLY)) != 0) v.add(HW_WEAK_NOTE);
        if ((warn & WARN_NO_DUMP_GUARD) != 0) v.add(DUMP_GUARD_NOTE);
        return v;
    }
    public static byte[] duressSeal(String[] passwords, byte[][] payloads) { return duressSeal(passwords, payloads, DURESS_SLOTS, 0); }
    public static byte[] duressOpen(String password, byte[] blob) { return duressOpen(password, blob, DURESS_SLOTS); }
    public static final String HW_WEAK_NOTE = "This hardware lock binds the file to this machine but adds no secrecy or copy protection.";
    /** Hardware token result; {@code weak()} means the machine-id fallback was used. */
    public record HwToken(byte[] token, int flags) { public boolean weak() { return (flags & 0x1) != 0; } }
    public static HwToken hwTokenEx() {
        try (Arena a = Arena.ofConfined()) {
            MemorySegment out = a.allocate(32), fl = a.allocate(ValueLayout.JAVA_INT);
            int rc = (int) NativeLib.HW_TOKEN_EX.invokeExact(out, fl);
            if (rc != 0) throw new RedXAIException("hw_token_ex failed (" + rc + ")");
            return new HwToken(out.toArray(ValueLayout.JAVA_BYTE), fl.get(ValueLayout.JAVA_INT, 0));
        } catch (RedXAIException e) { throw e; } catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
    public static int hwProviderStrength() {
        try { return (int) NativeLib.HW_PROVIDER_STRENGTH.invokeExact(); } catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
    public static String hwProviderName() {
        try {
            MemorySegment p = (MemorySegment) NativeLib.HW_PROVIDER_NAME.invokeExact();
            return p.equals(MemorySegment.NULL) ? "" : p.reinterpret(256).getUtf8String(0);
        } catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
    private static MemorySegment openSession(Arena a, byte[] pw, String km) throws Throwable {
        MemorySegment err = a.allocate(ValueLayout.JAVA_INT);
        MemorySegment s = (MemorySegment) NativeLib.SESS_OPEN.invokeExact(
                NativeLib.copyBytes(a, pw), (long) pw.length, NativeLib.cstr(a, km), err);
        int e = err.get(ValueLayout.JAVA_INT, 0);
        if (s.equals(MemorySegment.NULL) || e != 0) mapRc(e != 0 ? e : -99);
        return s;
    }

    private static byte[] seal(MemorySegment sess, Arena a, byte[] pt, byte[] aad) throws Throwable {
        MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
        MemorySegment outLen = a.allocate(ValueLayout.JAVA_LONG);
        int rc = (int) NativeLib.SEAL3.invokeExact(sess,
                NativeLib.copyBytes(a, aad), (long) aad.length,
                NativeLib.copyBytes(a, pt), (long) pt.length, outPtr, outLen);
        mapRc(rc);
        MemorySegment o = outPtr.get(ValueLayout.ADDRESS, 0);
        int n = (int) outLen.get(ValueLayout.JAVA_LONG, 0);
        byte[] blob = NativeLib.toBytes(o.reinterpret(n), n);
        NativeLib.FREE.invokeExact(o);
        return blob;
    }

    private static byte[] open3(MemorySegment sess, Arena a, byte[] blob, byte[] aad) throws Throwable {
        MemorySegment outPtr = a.allocate(ValueLayout.ADDRESS);
        MemorySegment outLen = a.allocate(ValueLayout.JAVA_LONG);
        int rc = (int) NativeLib.OPEN3.invokeExact(sess,
                NativeLib.copyBytes(a, aad), (long) aad.length,
                NativeLib.copyBytes(a, blob), (long) blob.length, outPtr, outLen);
        mapRc(rc);
        MemorySegment o = outPtr.get(ValueLayout.ADDRESS, 0);
        int n = (int) outLen.get(ValueLayout.JAVA_LONG, 0);
        byte[] plain = NativeLib.toBytes(o.reinterpret(n), n);
        NativeLib.FREE.invokeExact(o);
        return plain;
    }

    public static String encryptFile(String path, String password) {
        return encryptFile(path, password, "port", null, null, false);
    }

    public static String encryptFile(String path, String password, String mode,
                                     String portPath, BooleanSupplier onSetupPrompt, boolean overwrite) {
        Path p = Path.of(path);
        if (!Files.isRegularFile(p)) throw new RedXAIException("File not found: " + path);
        Path out = Path.of(path + FILE_EXT);
        if (Files.exists(out) && !overwrite) throw new FileExistsRedXAIException(out.toString());
        String name = p.getFileName().toString();
        try {
            byte[] data = Files.readAllBytes(p);
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            byte flags; byte[] kxai; Path td = null; Path km;
            if ("password".equals(mode)) {
                flags = F_PASSWORD;
                td = Files.createTempDirectory("redxai-");
                km = td.resolve("session.kxai");
            } else if ("port".equals(mode)) {
                flags = 0;
                Path port = defaultPortPath(portPath);
                km = port.resolve(PORT_KXAI);
                if (!Files.isRegularFile(km)) {
                    BooleanSupplier prompt = onSetupPrompt != null ? onSetupPrompt : RedSecret::defaultSetupPrompt;
                    if (!prompt.getAsBoolean()) throw new SetupDeclinedException();
                    Files.createDirectories(port);
                }
                kxai = new byte[0];
            } else throw new RedXAIException("mode must be \"port\" or \"password\"");
            if ("password".equals(mode)) kxai = null; // set below
            try (Arena a = Arena.ofConfined()) {
                MemorySegment sess = openSession(a, pw, km.toString());
                try {
                    if ("password".equals(mode)) kxai = Files.readAllBytes(km);
                    else kxai = new byte[0];
                    byte[] hdr = pack(flags, kxai, name);
                    byte[] blob = seal(sess, a, data, hdr);
                    byte[] container = new byte[hdr.length + blob.length];
                    System.arraycopy(hdr, 0, container, 0, hdr.length);
                    System.arraycopy(blob, 0, container, hdr.length, blob.length);
                    if (overwrite) Files.write(out, container);
                    else Files.write(out, container, StandardOpenOption.CREATE_NEW);
                    return out.toString();
                } finally {
                    NativeLib.SESS_CLOSE.invokeExact(sess);
                }
            } finally {
                if (td != null) try { Files.walk(td).sorted((x,y)->y.compareTo(x)).forEach(f -> { try { Files.deleteIfExists(f); } catch (IOException ignored) {} }); } catch (IOException ignored) {}
            }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) {
            if (t instanceof RedXAIException r) throw r;
            throw new RedXAIException(t.getMessage() != null ? t.getMessage() : "Encryption error");
        }
    }

    public static String decryptFile(String path, String password) {
        return decryptFile(path, password, null, null, null, null, false);
    }

    public static String decryptFile(String path, String password, String outDir,
                                     String mode, String portPath, BooleanSupplier onSetupPrompt, boolean overwrite) {
        Path p = Path.of(path);
        if (!Files.isRegularFile(p)) throw new RedXAIException("File not found: " + path);
        try {
            Unpacked u = unpack(Files.readAllBytes(p));
            Path destDir = outDir != null ? Path.of(outDir) : p.toAbsolutePath().getParent();
            if (destDir == null) destDir = Path.of(".");
            Path outPath = SafeNames.resolveOutput(destDir.toAbsolutePath(), u.name(), overwrite);
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            Path td = null; Path km;
            if ((u.flags() & F_PASSWORD) != 0) {
                td = Files.createTempDirectory("redxai-");
                km = td.resolve("session.kxai");
                Files.write(km, u.kxai());
            } else {
                Path port = defaultPortPath(portPath);
                km = port.resolve(PORT_KXAI);
                if (!Files.isRegularFile(km))
                    throw new RedXAIException("No .red-xai-port keymap here yet.");
            }
            try (Arena a = Arena.ofConfined()) {
                MemorySegment sess = openSession(a, pw, km.toString());
                try {
                    byte[] plain = open3(sess, a, u.rsx3(), u.aad());
                    if (overwrite) Files.write(outPath, plain);
                    else Files.write(outPath, plain, StandardOpenOption.CREATE_NEW);
                    return outPath.toString();
                } finally {
                    NativeLib.SESS_CLOSE.invokeExact(sess);
                }
            } finally {
                if (td != null) try { Files.walk(td).sorted((x,y)->y.compareTo(x)).forEach(f -> { try { Files.deleteIfExists(f); } catch (IOException ignored) {} }); } catch (IOException ignored) {}
            }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) {
            if (t instanceof RedXAIException r) throw r;
            throw new RedXAIException(t.getMessage() != null ? t.getMessage() : "Encryption error");
        }
    }

    public static String encryptText(String text, String password) {
        return encryptText(text, password, "port", null, null);
    }

    public static String encryptText(String text, String password, String mode,
                                     String portPath, BooleanSupplier onSetupPrompt) {
        try {
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            byte flags; byte[] kxai; Path td = null; Path km;
            if ("password".equals(mode)) {
                flags = (byte)(F_PASSWORD | F_TEXT);
                td = Files.createTempDirectory("redxai-");
                km = td.resolve("session.kxai");
            } else {
                flags = F_TEXT;
                Path port = defaultPortPath(portPath);
                km = port.resolve(PORT_KXAI);
                if (!Files.isRegularFile(km)) {
                    BooleanSupplier prompt = onSetupPrompt != null ? onSetupPrompt : RedSecret::defaultSetupPrompt;
                    if (!prompt.getAsBoolean()) throw new SetupDeclinedException();
                    Files.createDirectories(port);
                }
            }
            try (Arena a = Arena.ofConfined()) {
                MemorySegment sess = openSession(a, pw, km.toString());
                try {
                    kxai = "password".equals(mode) ? Files.readAllBytes(km) : new byte[0];
                    byte[] hdr = pack(flags, kxai, "text");
                    byte[] blob = seal(sess, a, text.getBytes(StandardCharsets.UTF_8), hdr);
                    byte[] container = new byte[hdr.length + blob.length];
                    System.arraycopy(hdr, 0, container, 0, hdr.length);
                    System.arraycopy(blob, 0, container, hdr.length, blob.length);
                    return TEXT_PREFIX + Base64.getEncoder().encodeToString(container);
                } finally {
                    NativeLib.SESS_CLOSE.invokeExact(sess);
                }
            } finally {
                if (td != null) try { Files.walk(td).sorted((x,y)->y.compareTo(x)).forEach(f -> { try { Files.deleteIfExists(f); } catch (IOException ignored) {} }); } catch (IOException ignored) {}
            }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) {
            if (t instanceof RedXAIException r) throw r;
            throw new RedXAIException(t.getMessage() != null ? t.getMessage() : "Encryption error");
        }
    }

    public static String decryptText(String blobOrStr, String password) {
        return decryptText(blobOrStr, password, null, null);
    }

    public static String decryptText(String blobOrStr, String password, String portPath, BooleanSupplier onSetupPrompt) {
        try {
            String s = blobOrStr.trim();
            byte[] raw = s.startsWith(TEXT_PREFIX)
                    ? Base64.getDecoder().decode(s.substring(TEXT_PREFIX.length()))
                    : Base64.getDecoder().decode(s);
            Unpacked u = unpack(raw);
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            Path td = null; Path km;
            if ((u.flags() & F_PASSWORD) != 0) {
                td = Files.createTempDirectory("redxai-");
                km = td.resolve("session.kxai");
                Files.write(km, u.kxai());
            } else {
                km = defaultPortPath(portPath).resolve(PORT_KXAI);
            }
            try (Arena a = Arena.ofConfined()) {
                MemorySegment sess = openSession(a, pw, km.toString());
                try {
                    return new String(open3(sess, a, u.rsx3(), u.aad()), StandardCharsets.UTF_8);
                } finally {
                    NativeLib.SESS_CLOSE.invokeExact(sess);
                }
            } finally {
                if (td != null) try { Files.walk(td).sorted((x,y)->y.compareTo(x)).forEach(f -> { try { Files.deleteIfExists(f); } catch (IOException ignored) {} }); } catch (IOException ignored) {}
            }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) {
            if (t instanceof RedXAIException r) throw r;
            throw new RedXAIException(t.getMessage() != null ? t.getMessage() : "Encryption error");
        }
    }
    public static final int ARCH_COMPRESS = 1, ARCH_ALLOW_SYMLINKS = 2, ARCH_ALLOW_SETUID = 4, ARCH_WRITE_DEVICE = 8;

    @FunctionalInterface public interface ProgressFn { void onProgress(long done, long total); }

    public static void encryptFolder(String srcDir, String password, String outPath,
                                     String mode, String portPath, BooleanSupplier onSetup,
                                     int flags, ProgressFn progress, java.util.concurrent.atomic.AtomicBoolean cancel) {
        if (!"port".equals(mode == null ? "port" : mode))
            throw new RedXAIException("folder archives require mode=port");
        if (outPath != null && outPath.endsWith(".png"))
            throw new RedXAIException("PNG archive output is available in the Python SDK only (v0.4 for other languages)");
        runArch(true, srcDir, outPath, password, portPath, onSetup, flags, progress, cancel, true);
    }

    public static void decryptFolder(String archivePath, String password, String destDir,
                                     String portPath, BooleanSupplier onSetup,
                                     int flags, ProgressFn progress, java.util.concurrent.atomic.AtomicBoolean cancel) {
        try { java.nio.file.Files.createDirectories(java.nio.file.Path.of(destDir)); }
        catch (java.io.IOException e) { throw new RedXAIException("cannot create " + destDir + ": " + e.getMessage()); }
        runArch(false, archivePath, destDir, password, portPath, onSetup, flags, progress, cancel, true);
    }

    public static void encryptDrive(String deviceOrImage, String password, String outPath,
                                    String portPath, BooleanSupplier onSetup,
                                    int flags, ProgressFn progress, java.util.concurrent.atomic.AtomicBoolean cancel) {
        runArch(true, deviceOrImage, outPath, password, portPath, onSetup, flags, progress, cancel, false);
    }

    public static void decryptDrive(String archivePath, String password, String destPath,
                                    String portPath, BooleanSupplier onSetup,
                                    int flags, String confirmDeviceName,
                                    ProgressFn progress, java.util.concurrent.atomic.AtomicBoolean cancel) {
        try {
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            Path km = defaultPortPath(portPath).resolve(PORT_KXAI);
            // Shared arena: the cancel flag is written from the watcher thread and read by native code.
            try (Arena a = Arena.ofShared()) {
                MemorySegment sess = openSession(a, pw, km.toString());
                try {
                    MemorySegment cancelSeg = a.allocate(ValueLayout.JAVA_INT);
                    cancelSeg.set(ValueLayout.JAVA_INT, 0, cancel != null && cancel.get() ? 1 : 0);
                    // Keep a watcher thread for the cancel flag
                    Thread watcher = null;
                    if (cancel != null) {
                        watcher = new Thread(() -> {
                            while (!Thread.currentThread().isInterrupted()) {
                                if (cancel.get()) { cancelSeg.set(ValueLayout.JAVA_INT, 0, 1); break; }
                                try { Thread.sleep(20); } catch (InterruptedException e) { break; }
                            }
                        }, "redxai-cancel");
                        watcher.setDaemon(true); watcher.start();
                    }
                    int rc = (int) NativeLib.DEC_DRIVE.invokeExact(
                            sess, NativeLib.cstr(a, archivePath), NativeLib.cstr(a, destPath),
                            MemorySegment.NULL, 0L, flags,
                            (MemorySegment) (confirmDeviceName == null ? MemorySegment.NULL : NativeLib.cstr(a, confirmDeviceName)),
                            NativeLib.progressStub(a, progress, cancel, cancelSeg), MemorySegment.NULL, cancelSeg);
                    if (watcher != null) watcher.interrupt();
                    mapArchRc(rc);
                } finally { NativeLib.SESS_CLOSE.invokeExact(sess); }
            }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) { throw new RedXAIException(t.getMessage() != null ? t.getMessage() : "archive error"); }
    }

    private static void runArch(boolean encrypt, String a, String b, String password,
                                String portPath, BooleanSupplier onSetup, int flags,
                                ProgressFn progress, java.util.concurrent.atomic.AtomicBoolean cancel,
                                boolean folder) {
        try {
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            Path port = defaultPortPath(portPath);
            Path km = port.resolve(PORT_KXAI);
            if (encrypt && !Files.isRegularFile(km)) {
                BooleanSupplier prompt = onSetup != null ? onSetup : RedSecret::defaultSetupPrompt;
                if (!prompt.getAsBoolean()) throw new SetupDeclinedException();
                Files.createDirectories(port);
            }
            // Shared arena: the cancel flag is written from the watcher thread and read by native code.
            try (Arena aArena = Arena.ofShared()) {
                MemorySegment sess = openSession(aArena, pw, km.toString());
                try {
                    MemorySegment cancelSeg = aArena.allocate(ValueLayout.JAVA_INT);
                    cancelSeg.set(ValueLayout.JAVA_INT, 0, cancel != null && cancel.get() ? 1 : 0);
                    Thread watcher = null;
                    if (cancel != null) {
                        watcher = new Thread(() -> {
                            while (!Thread.currentThread().isInterrupted()) {
                                if (cancel.get()) { cancelSeg.set(ValueLayout.JAVA_INT, 0, 1); break; }
                                try { Thread.sleep(20); } catch (InterruptedException e) { break; }
                            }
                        }, "redxai-cancel");
                        watcher.setDaemon(true); watcher.start();
                    }
                    MethodHandle mh = folder ? (encrypt ? NativeLib.ENC_FOLDER : NativeLib.DEC_FOLDER)
                                             : NativeLib.ENC_DRIVE;
                    int rc = (int) mh.invokeExact(
                            sess, NativeLib.cstr(aArena, a), NativeLib.cstr(aArena, b),
                            MemorySegment.NULL, 0L, flags,
                            NativeLib.progressStub(aArena, progress, cancel, cancelSeg), MemorySegment.NULL, cancelSeg);
                    if (watcher != null) watcher.interrupt();
                    mapArchRc(rc);
                } finally { NativeLib.SESS_CLOSE.invokeExact(sess); }
            }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) { throw new RedXAIException(t.getMessage() != null ? t.getMessage() : "archive error"); }
    }

    private static void mapArchRc(int rc) {
        if (rc == 0) return;
        if (rc == -1) throw new WrongPasswordException();
        if (rc == -9) throw new RedXAIException("Cancelled");
        if (rc == -12) throw new FileExistsRedXAIException("Output already exists and is never replaced");
        if (rc == -2) throw new NotRedSecretException();
        if (rc == -6) throw new RedXAIException("A size or parameter is out of the allowed range (code -6)");
        throw new RedXAIException("archive error (code " + rc + ")");
    }

    // ---- parity with docs/api-java.md ------------------------------------------
    private static RedXAIException pyOnly(String what) {
        return new RedXAIException(what + " is available in the Python SDK only (red-xai-encrypt on PyPI) until v0.4");
    }
    /** output = "binary" or "image"; "image" is Python-only for now and throws a clear error. */
    public static String encryptFile(String path, String password, String mode, String portPath,
                                     BooleanSupplier onSetupPrompt, boolean overwrite, String output) {
        if ("image".equals(output)) throw pyOnly("encryptFile(output=\"image\") (red-X image output)");
        if (output != null && !"binary".equals(output)) throw new RedXAIException("output must be \"binary\" or \"image\"");
        return encryptFile(path, password, mode, portPath, onSetupPrompt, overwrite);
    }
    public static void toImage(String src, String png) { throw pyOnly("toImage (red-X image output)"); }
    public static void toBinary(String png, String dst) { throw pyOnly("toBinary (red-X image input)"); }
    public static void rerender(String pngIn, String pngOut, java.util.Map<String, Object> opts) { throw pyOnly("rerender (red-X image re-render)"); }
    public static void splitImages(String blobPath, String outDir, int k, int n, String scheme) { throw pyOnly("splitImages (multi-image packages)"); }
    public static void joinImages(String outPath, String dir) { throw pyOnly("joinImages (multi-image packages)"); }
    public static java.util.List<String> splitPortKey(String password, String portPath, int k, int n, String outDir) { throw pyOnly("splitPortKey (red-X key cards)"); }
    public static void restoreFromCards(java.util.List<String> cards, String newPassword, String portPath) { throw pyOnly("restoreFromCards (red-X key cards)"); }
    public static void createPort(String path, String password, java.util.function.Consumer<String> onBackupPrompt) { throw pyOnly("createPort (recovery-key port setup)"); }
    public static byte[] unlockPortWithRecoveryKey(String path, String recoveryKey) { throw pyOnly("unlockPortWithRecoveryKey (recovery-key unlock)"); }

    private static byte[] stealOut(MemorySegment outPtr, MemorySegment outLen) throws Throwable {
        long n = outLen.get(ValueLayout.JAVA_LONG, 0);
        MemorySegment p = outPtr.get(ValueLayout.ADDRESS, 0).reinterpret(n);
        byte[] out = p.toArray(ValueLayout.JAVA_BYTE);
        NativeLib.FREE.invokeExact(outPtr.get(ValueLayout.ADDRESS, 0));
        return out;
    }
    /** Decoy container: each password opens its own payload. */
    public static byte[] duressSeal(String[] passwords, byte[][] payloads, int slots, int band) {
        if (passwords == null || payloads == null || passwords.length == 0 || passwords.length != payloads.length)
            throw new IllegalArgumentException("passwords and payloads must be non-empty and the same length");
        try (Arena a = Arena.ofConfined()) {
            int n = passwords.length;
            MemorySegment pws = a.allocateArray(ValueLayout.ADDRESS, n), pwl = a.allocateArray(ValueLayout.JAVA_LONG, n);
            MemorySegment pts = a.allocateArray(ValueLayout.ADDRESS, n), ptl = a.allocateArray(ValueLayout.JAVA_LONG, n);
            for (int i = 0; i < n; i++) {
                byte[] pw = java.util.Objects.requireNonNull(passwords[i], "password").getBytes(StandardCharsets.UTF_8);
                byte[] pt = java.util.Objects.requireNonNull(payloads[i], "payload");
                MemorySegment s1 = a.allocate(Math.max(1, pw.length)); MemorySegment.copy(pw, 0, s1, ValueLayout.JAVA_BYTE, 0, pw.length);
                MemorySegment s2 = a.allocate(Math.max(1, pt.length)); MemorySegment.copy(pt, 0, s2, ValueLayout.JAVA_BYTE, 0, pt.length);
                pws.setAtIndex(ValueLayout.ADDRESS, i, s1); pwl.setAtIndex(ValueLayout.JAVA_LONG, i, pw.length);
                pts.setAtIndex(ValueLayout.ADDRESS, i, s2); ptl.setAtIndex(ValueLayout.JAVA_LONG, i, pt.length);
            }
            MemorySegment op = a.allocate(ValueLayout.ADDRESS), ol = a.allocate(ValueLayout.JAVA_LONG);
            int rc = (int) NativeLib.DURESS_SEAL.invokeExact(pws, pwl, pts, ptl, n, slots, band, op, ol);
            if (rc != 0) throw new RedXAIException("duress_seal failed (code " + rc + ")");
            return stealOut(op, ol);
        } catch (RedXAIException | IllegalArgumentException | NullPointerException e) { throw e; }
        catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
    public static byte[] duressOpen(String password, byte[] blob, int slots) {
        java.util.Objects.requireNonNull(blob, "blob");
        try (Arena a = Arena.ofConfined()) {
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            MemorySegment op = a.allocate(ValueLayout.ADDRESS), ol = a.allocate(ValueLayout.JAVA_LONG);
            int rc = (int) NativeLib.DURESS_OPEN.invokeExact(NativeLib.copyBytes(a, pw), (long) pw.length,
                    NativeLib.copyBytes(a, blob), (long) blob.length, slots, op, ol);
            if (rc == -1) throw new WrongPasswordException();
            if (rc != 0) throw new RedXAIException("duress_open failed (code " + rc + ")");
            return stealOut(op, ol);
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }

    public record PreviewEntry(String path, int type, int mode, long size, long mtime) { public boolean rejected() { return type == 0xFF; } }
    public record PreviewSummary(int code, long entries, long files, long dirs, long symlinks, long totalBytes, String message) { }
    public record Preview(java.util.List<PreviewEntry> entries, PreviewSummary summary) { }
    private static final long PE_SIZE = 4096 + 4 + 4 + 8 + 8;   // path[4096], u8 type (+3 pad), u32 mode, u64 size, u64 mtime
    public static Preview archivePreview(String archivePath, String password, String portPath) {
        final int cap = 4096;
        try (Arena a = Arena.ofConfined()) {
            byte[] pw = password.getBytes(StandardCharsets.UTF_8);
            MemorySegment sess = openSession(a, pw, defaultPortPath(portPath).resolve(PORT_KXAI).toString());
            try {
                MemorySegment ents = a.allocate(PE_SIZE * cap, 8), cnt = a.allocate(ValueLayout.JAVA_LONG);
                MemorySegment diag = a.allocate(8 + 8 * 5 + 128, 8);
                int rc = (int) NativeLib.ARCHIVE_PREVIEW.invokeExact(sess, NativeLib.cstr(a, archivePath),
                        MemorySegment.NULL, 0L, ents, (long) cap, cnt, diag);
                mapArchRc(rc);
                java.util.List<PreviewEntry> list = new java.util.ArrayList<>();
                long c = cnt.get(ValueLayout.JAVA_LONG, 0);
                for (long i = 0; i < c; i++) {
                    MemorySegment e = ents.asSlice(i * PE_SIZE, PE_SIZE);
                    list.add(new PreviewEntry(e.getUtf8String(0), Byte.toUnsignedInt(e.get(ValueLayout.JAVA_BYTE, 4096)),
                            e.get(ValueLayout.JAVA_INT, 4100), e.get(ValueLayout.JAVA_LONG, 4104), e.get(ValueLayout.JAVA_LONG, 4112)));
                }
                PreviewSummary sum = new PreviewSummary(diag.get(ValueLayout.JAVA_INT, 0), diag.get(ValueLayout.JAVA_LONG, 8),
                        diag.get(ValueLayout.JAVA_LONG, 16), diag.get(ValueLayout.JAVA_LONG, 24), diag.get(ValueLayout.JAVA_LONG, 32),
                        diag.get(ValueLayout.JAVA_LONG, 40), diag.asSlice(48, 128).getUtf8String(0));
                return new Preview(list, sum);
            } finally { NativeLib.SESS_CLOSE.invokeExact(sess); }
        } catch (RedXAIException e) { throw e; }
        catch (Throwable t) { throw new RedXAIException(t.toString()); }
    }
}
