using System.Runtime.InteropServices;
using System.Linq;
using System.Collections.Generic;
using System.Threading;
using System.Text;

namespace RedXAI.Encrypt;

public class RedXAIException : Exception { public RedXAIException(string msg) : base(msg) { } }
public class WrongPasswordException : RedXAIException
{ public WrongPasswordException(string msg = "Wrong password or the file was changed") : base(msg) { } }
public class NotRedSecretException : RedXAIException
{ public NotRedSecretException(string msg = "Not a Red-SecretXAI file") : base(msg) { } }
public class NativeLibraryException : RedXAIException
{ public NativeLibraryException(string msg = "Red-XAI native library (librsx) is missing or failed to load") : base(msg) { } }
public class SetupDeclinedException : RedXAIException
{ public SetupDeclinedException(string msg = "Keymap setup was declined, so nothing was encrypted. Run again and accept, or use mode: \"password\".") : base(msg) { } }

public static class RedSecret
{
    public const string FileExt = ".Red_SecretXAI";
    public const string TextPrefix = "RXAI2.";
    public const string ImageErr =
        "This .Red_SecretXAI is a red-X image (PNG). Image encrypt/decrypt needs the Python package red-xai-encrypt, or wait for v0.4 when the C++ image layer lands.";
    static readonly byte[] Magic = Encoding.ASCII.GetBytes("RXAI");
    static readonly byte[] PngSig = { 0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A };
    const byte Ver = 2, FPassword = 1, FText = 2;
    const string PortDir = ".red-xai-port", PortKxai = "session.kxai";

    public delegate bool SetupPrompt();

    static void MapRc(int rc)
    {
        if (rc == Native.E_CANCELLED) throw new RedXAIException("Cancelled");
        if (rc == Native.E_EXISTS) throw new OutputExistsException("(exists)");
        if (rc == Native.E_AUTH) throw new WrongPasswordException();
        if (rc == Native.E_FORMAT) throw new NotRedSecretException();
        if (rc == Native.E_UNSUPPORTED) throw new PlatformNotSupportedException("This operation is not supported on this platform (code -15)");
        if (rc == -6) throw new RedXAIException("A size or parameter is out of the allowed range (code -6)");
        if (rc != Native.OK) throw new RedXAIException($"Encryption error (code {rc})");
    }

    static byte[] Pw(string password) => Encoding.UTF8.GetBytes(password);

    static byte[] Pack(byte flags, byte[] kxai, string name)
    {
        var nb = Encoding.UTF8.GetBytes(name);
        if (nb.Length > 255) throw new RedXAIException("Filename is too long");
        var hdr = new byte[10];
        Buffer.BlockCopy(Magic, 0, hdr, 0, 4);
        hdr[4] = Ver; hdr[5] = flags;
        hdr[6] = (byte)(kxai.Length >> 8); hdr[7] = (byte)kxai.Length;
        hdr[8] = (byte)(nb.Length >> 8); hdr[9] = (byte)nb.Length;
        var o = new byte[10 + kxai.Length + nb.Length];
        Buffer.BlockCopy(hdr, 0, o, 0, 10);
        Buffer.BlockCopy(kxai, 0, o, 10, kxai.Length);
        Buffer.BlockCopy(nb, 0, o, 10 + kxai.Length, nb.Length);
        return o;
    }

    static (byte flags, byte[] kxai, string name, byte[] aad, byte[] rsx3) Unpack(byte[] data)
    {
        if (data.Length >= 8 && data.AsSpan(0, 8).SequenceEqual(PngSig))
            throw new NotRedSecretException(ImageErr);
        if (data.Length < 10 || data[0] != (byte)'R' || data[1] != (byte)'X' || data[2] != (byte)'A' || data[3] != (byte)'I')
            throw new NotRedSecretException();
        if (data[4] != Ver) throw new NotRedSecretException($"Unsupported Red-SecretXAI container version {data[4]}");
        byte flags = data[5];
        int klen = (data[6] << 8) | data[7];
        int nlen = (data[8] << 8) | data[9];
        int off = 10;
        if (data.Length < off + klen + nlen + 4) throw new NotRedSecretException();
        var kxai = data[off..(off + klen)]; off += klen;
        var name = Encoding.UTF8.GetString(data, off, nlen); off += nlen;
        var aad = data[..off];
        var rsx3 = data[off..];
        if (rsx3.Length < 4 || rsx3[0] != (byte)'R' || rsx3[1] != (byte)'S' || rsx3[2] != (byte)'X' || rsx3[3] != (byte)'3')
            throw new NotRedSecretException();
        return (flags, kxai, name, aad, rsx3);
    }

    public static string DefaultPortPath(string? basePath = null)
    {
        var env = Environment.GetEnvironmentVariable("RSX_PORT_PATH");
        var b = basePath ?? env;
        if (b == null) return Path.GetFullPath(Path.Combine(Directory.GetCurrentDirectory(), PortDir));
        b = Path.GetFullPath(b);
        if (Path.GetFileName(b) == PortDir) return b;
        return Path.Combine(b, PortDir);
    }

    static bool DefaultSetupPrompt()
    {
        Console.Error.WriteLine();
        Console.Error.WriteLine("Red-SecretsXAI — first-time keymap setup");
        Console.Error.Write("Create .red-xai-port? [yes/no]: ");
        var line = Console.ReadLine()?.Trim().ToLowerInvariant();
        return line is "yes" or "y";
    }

    static (IntPtr sess, string? td, byte[] kxai) OpenPort(string password, string? portPath, SetupPrompt? onSetup, bool create)
    {
        var port = DefaultPortPath(portPath);
        var km = Path.Combine(port, PortKxai);
        var pw = Pw(password);
        if (File.Exists(km))
        {
            var s = Native.SessionOpen(pw, (nuint)pw.Length, km, out var err);
            if (s == IntPtr.Zero) MapRc(err != 0 ? err : -1);
            return (s, null, Array.Empty<byte>());
        }
        if (!create) throw new RedXAIException("No .red-xai-port keymap here yet. Encrypt once to create it, or use mode: \"password\".");
        var prompt = onSetup ?? DefaultSetupPrompt;
        if (!prompt()) throw new SetupDeclinedException();
        Directory.CreateDirectory(port);
        var sess = Native.SessionOpen(pw, (nuint)pw.Length, km, out var err2);
        if (sess == IntPtr.Zero) MapRc(err2 != 0 ? err2 : -99);
        return (sess, null, Array.Empty<byte>());
    }

    static (IntPtr sess, string td, byte[] kxai) OpenPassword(string password)
    {
        var td = Directory.CreateTempSubdirectory("redxai-").FullName;
        var km = Path.Combine(td, "session.kxai");
        var pw = Pw(password);
        var sess = Native.SessionOpen(pw, (nuint)pw.Length, km, out var err);
        if (sess == IntPtr.Zero) { try { Directory.Delete(td, true); } catch { } MapRc(err != 0 ? err : -99); }
        return (sess, td, File.ReadAllBytes(km));
    }

    static void Close(IntPtr sess, string? td)
    {
        if (sess != IntPtr.Zero) Native.SessionClose(sess);
        if (td != null) try { Directory.Delete(td, true); } catch { }
    }

    public static string EncryptFile(string path, string password, string mode = "port",
        string? portPath = null, SetupPrompt? onSetupPrompt = null, bool overwrite = false)
    {
        if (!File.Exists(path)) throw new RedXAIException("File not found: " + path);
        var outPath = path + FileExt;
        if (File.Exists(outPath) && !overwrite) throw new OutputExistsException(outPath);
        var name = Path.GetFileName(path);
        var data = File.ReadAllBytes(path);
        IntPtr sess = IntPtr.Zero; string? td = null; byte[] kxai; byte flags;
        try
        {
            if (mode == "password") { (sess, td, kxai) = OpenPassword(password); flags = FPassword; }
            else if (mode == "port") { (sess, td, kxai) = OpenPort(password, portPath, onSetupPrompt, true); flags = 0; }
            else throw new RedXAIException("mode must be \"port\" or \"password\"");
            var hdr = Pack(flags, kxai, name);
            var rc = Native.Seal3(sess, hdr, (nuint)hdr.Length, data, (nuint)data.Length, out var o, out var ol);
            MapRc(rc);
            var blob = Native.Steal(o, ol);
            var container = new byte[hdr.Length + blob.Length];
            Buffer.BlockCopy(hdr, 0, container, 0, hdr.Length);
            Buffer.BlockCopy(blob, 0, container, hdr.Length, blob.Length);
            File.WriteAllBytes(outPath, container);
            return outPath;
        }
        catch (DllNotFoundException) { throw new NativeLibraryException(); }
        catch (RedXAIException) { throw; }
        catch (Exception ex) { throw new RedXAIException(ex.Message); }
        finally { Close(sess, td); }
    }

    public static string DecryptFile(string path, string password, string? outDir = null,
        string? mode = null, string? portPath = null, SetupPrompt? onSetupPrompt = null, bool overwrite = false)
    {
        if (!File.Exists(path)) throw new RedXAIException("File not found: " + path);
        var packed = File.ReadAllBytes(path);
        var (flags, kxai, name, aad, rsx3) = Unpack(packed);
        var dest = outDir ?? Path.GetDirectoryName(Path.GetFullPath(path)) ?? ".";
        var outPath = SafeNames.ResolveOutput(dest, name, overwrite);
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            if ((flags & FPassword) != 0)
            {
                td = Directory.CreateTempSubdirectory("redxai-").FullName;
                var km = Path.Combine(td, "session.kxai");
                File.WriteAllBytes(km, kxai);
                var pw = Pw(password);
                sess = Native.SessionOpen(pw, (nuint)pw.Length, km, out var err);
                if (sess == IntPtr.Zero) MapRc(err != 0 ? err : -1);
            }
            else (sess, td, _) = OpenPort(password, portPath, onSetupPrompt, false);
            var rc = Native.Open3(sess, aad, (nuint)aad.Length, rsx3, (nuint)rsx3.Length, out var o, out var ol);
            MapRc(rc);
            File.WriteAllBytes(outPath, Native.Steal(o, ol));
            return outPath;
        }
        catch (DllNotFoundException) { throw new NativeLibraryException(); }
        catch (RedXAIException) { throw; }
        catch (Exception ex) { throw new RedXAIException(ex.Message); }
        finally { Close(sess, td); }
    }

    public static string EncryptText(string text, string password, string mode = "port",
        string? portPath = null, SetupPrompt? onSetupPrompt = null)
    {
        IntPtr sess = IntPtr.Zero; string? td = null; byte[] kxai; byte flags;
        try
        {
            if (mode == "password") { (sess, td, kxai) = OpenPassword(password); flags = (byte)(FPassword | FText); }
            else { (sess, td, kxai) = OpenPort(password, portPath, onSetupPrompt, true); flags = FText; }
            var hdr = Pack(flags, kxai, "text");
            var pt = Encoding.UTF8.GetBytes(text);
            var rc = Native.Seal3(sess, hdr, (nuint)hdr.Length, pt, (nuint)pt.Length, out var o, out var ol);
            MapRc(rc);
            var blob = Native.Steal(o, ol);
            var container = new byte[hdr.Length + blob.Length];
            Buffer.BlockCopy(hdr, 0, container, 0, hdr.Length);
            Buffer.BlockCopy(blob, 0, container, hdr.Length, blob.Length);
            return TextPrefix + Convert.ToBase64String(container);
        }
        catch (DllNotFoundException) { throw new NativeLibraryException(); }
        catch (RedXAIException) { throw; }
        catch (Exception ex) { throw new RedXAIException(ex.Message); }
        finally { Close(sess, td); }
    }

    public static string DecryptText(string blobOrStr, string password,
        string? portPath = null, SetupPrompt? onSetupPrompt = null)
    {
        var s = blobOrStr.Trim();
        byte[] raw;
        try
        {
            raw = s.StartsWith(TextPrefix)
                ? Convert.FromBase64String(s[TextPrefix.Length..])
                : Convert.FromBase64String(s);
        }
        catch (FormatException) { throw new NotRedSecretException("Not Red-SecretXAI text"); }
        var (flags, kxai, _, aad, rsx3) = Unpack(raw);
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            if ((flags & FPassword) != 0)
            {
                td = Directory.CreateTempSubdirectory("redxai-").FullName;
                var km = Path.Combine(td, "session.kxai");
                File.WriteAllBytes(km, kxai);
                var pw = Pw(password);
                sess = Native.SessionOpen(pw, (nuint)pw.Length, km, out var err);
                if (sess == IntPtr.Zero) MapRc(err != 0 ? err : -1);
            }
            else (sess, td, _) = OpenPort(password, portPath, onSetupPrompt, false);
            var rc = Native.Open3(sess, aad, (nuint)aad.Length, rsx3, (nuint)rsx3.Length, out var o, out var ol);
            MapRc(rc);
            return Encoding.UTF8.GetString(Native.Steal(o, ol));
        }
        catch (DllNotFoundException) { throw new NativeLibraryException(); }
        catch (RedXAIException) { throw; }
        catch (Exception ex) { throw new RedXAIException(ex.Message); }
        finally { Close(sess, td); }
    }

    public const uint ArchCompress = Native.ArchCompress;
    public const uint ArchAllowSymlinks = Native.ArchAllowSymlinks;
    public const uint ArchAllowSetuid = Native.ArchAllowSetuid;
    public const uint ArchWriteDevice = Native.ArchWriteDevice;

    public static void EncryptFolder(string srcDir, string password, string outPath,
        string mode = "port", string? portPath = null, SetupPrompt? onSetupPrompt = null,
        uint flags = Native.ArchCompress, Action<ulong, ulong>? progress = null,
        CancellationToken cancel = default)
    {
        if (mode != "port") throw new RedXAIException("folder archives require mode=port");
        if (outPath.EndsWith(".png", StringComparison.OrdinalIgnoreCase))
            throw new RedXAIException("PNG archive output is available in the Python SDK only (v0.4 for other languages)");
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            (sess, td, _) = OpenPort(password, portPath, onSetupPrompt, true);
            int flag = 0;
            Native.ProgressCb? cb = null;
            if (progress != null || cancel.CanBeCanceled)
            {
                cb = (d, t, _) =>
                {
                    if (cancel.IsCancellationRequested) flag = 1;
                    progress?.Invoke(d, t);
                };
            }
            // pin delegate
            var keep = cb;
            GC.KeepAlive(keep);
            var rc = Native.EncryptFolder(sess, srcDir, outPath, null, 0, flags, cb, IntPtr.Zero, ref flag);
            MapRc(rc);
            GC.KeepAlive(keep);
        }
        finally { Close(sess, td); }
    }

    public static void DecryptFolder(string archivePath, string password, string destDir,
        string? portPath = null, SetupPrompt? onSetupPrompt = null, uint flags = 0,
        Action<ulong, ulong>? progress = null, CancellationToken cancel = default)
    {
        Directory.CreateDirectory(destDir);   // the core extracts into an existing directory
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            (sess, td, _) = OpenPort(password, portPath, onSetupPrompt, false);
            int flag = 0;
            Native.ProgressCb? cb = null;
            if (progress != null || cancel.CanBeCanceled)
                cb = (d, t, _) => { if (cancel.IsCancellationRequested) flag = 1; progress?.Invoke(d, t); };
            GC.KeepAlive(cb);
            MapRc(Native.DecryptFolder(sess, archivePath, destDir, null, 0, flags, cb, IntPtr.Zero, ref flag));
            GC.KeepAlive(cb);
        }
        finally { Close(sess, td); }
    }

    public static void EncryptDrive(string deviceOrImage, string password, string outPath,
        string? portPath = null, SetupPrompt? onSetupPrompt = null, uint flags = Native.ArchCompress,
        Action<ulong, ulong>? progress = null, CancellationToken cancel = default)
    {
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            (sess, td, _) = OpenPort(password, portPath, onSetupPrompt, true);
            int flag = 0;
            Native.ProgressCb? cb = null;
            if (progress != null || cancel.CanBeCanceled)
                cb = (d, t, _) => { if (cancel.IsCancellationRequested) flag = 1; progress?.Invoke(d, t); };
            GC.KeepAlive(cb);
            try { MapRc(Native.EncryptDrive(sess, deviceOrImage, outPath, null, 0, flags, cb, IntPtr.Zero, ref flag)); }
            catch (EntryPointNotFoundException) { throw new PlatformNotSupportedException("Drive mode is not supported on this platform"); }
            GC.KeepAlive(cb);
        }
        finally { Close(sess, td); }
    }

    public static void DecryptDrive(string archivePath, string password, string destPath,
        string? portPath = null, SetupPrompt? onSetupPrompt = null, uint flags = 0,
        string? confirmDeviceName = null,
        Action<ulong, ulong>? progress = null, CancellationToken cancel = default)
    {
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            (sess, td, _) = OpenPort(password, portPath, onSetupPrompt, false);
            int flag = 0;
            Native.ProgressCb? cb = null;
            if (progress != null || cancel.CanBeCanceled)
                cb = (d, t, _) => { if (cancel.IsCancellationRequested) flag = 1; progress?.Invoke(d, t); };
            GC.KeepAlive(cb);
            try { MapRc(Native.DecryptDrive(sess, archivePath, destPath, null, 0, flags, confirmDeviceName, cb, IntPtr.Zero, ref flag)); }
            catch (EntryPointNotFoundException) { throw new PlatformNotSupportedException("Drive mode is not supported on this platform"); }
            GC.KeepAlive(cb);
        }
        finally { Close(sess, td); }
    }

    /// <summary>Hardware token plus flags; Weak means the machine-id fallback was used.</summary>
    public static (byte[] Token, uint Flags, bool Weak) HwTokenEx()
    {
        var o = new byte[32];
        int rc = Native.HwTokenEx(o, out uint fl);
        if (rc != 0) throw new RedXAIException($"hw_token_ex failed ({rc})");
        return (o, fl, (fl & Native.HwFlagWeak) != 0);
    }
    public const uint WarnHwBindingOnly = 0x80, WarnNoDumpGuard = 0x100, DuressSlots = 8;
    public const string DumpGuardNote = "Memory dump protection could not be enabled on this system; secrets may appear in a crash dump.";
    public static List<string> WarningMessages(uint warn)
    {
        var v = new List<string>();
        if ((warn & (0x40u | WarnHwBindingOnly)) != 0) v.Add(HwWeakNote);
        if ((warn & WarnNoDumpGuard) != 0) v.Add(DumpGuardNote);
        return v;
    }
    public const string HwWeakNote = "This hardware lock binds the file to this machine but adds no secrecy or copy protection.";
    public static int HwProviderStrength() => Native.HwProviderStrength();
    public static string HwProviderName() =>
        System.Runtime.InteropServices.Marshal.PtrToStringUTF8(Native.HwProviderName()) ?? "";
    // ---- parity with docs/api-csharp.md ---------------------------------------
    static Exception PyOnly(string what) =>
        new RedXAIException(what + " is available in the Python SDK only (red-xai-encrypt on PyPI) until v0.4");
    public static void ToImage(string src, string png) => throw PyOnly("ToImage (red-X image output)");
    public static void ToBinary(string png, string dst) => throw PyOnly("ToBinary (red-X image input)");
    public static void Rerender(string pngIn, string pngOut, int module = 0, bool chromatic = false, bool pyramid = false) => throw PyOnly("Rerender (red-X image re-render)");
    public static void SplitImages(string blobPath, string outDir, int k = 0, int n = 0, string scheme = "") => throw PyOnly("SplitImages (multi-image packages)");
    public static void JoinImages(string outPath, string dir) => throw PyOnly("JoinImages (multi-image packages)");
    public static string[] SplitPortKey(string password, int k = 3, int n = 5, string? outDir = null, string? portPath = null) => throw PyOnly("SplitPortKey (red-X key cards)");
    public static void RestoreFromCards(string[] cards, string newPassword, string? portPath = null) => throw PyOnly("RestoreFromCards (red-X key cards)");
    public static void CreatePort(string path, string password, Action<string>? onBackupPrompt = null) => throw PyOnly("CreatePort (recovery-key port setup)");
    public static byte[] UnlockPort(string path, string? password = null, string? recoveryKey = null) => throw PyOnly("UnlockPort (recovery-key unlock)");

    /// <summary>Decoy container: each password opens its own payload.</summary>
    public static byte[] DuressSeal(string[] passwords, byte[][] payloads, uint slots = DuressSlots, uint band = 0)
    {
        if (passwords == null || payloads == null || passwords.Length == 0 || passwords.Length != payloads.Length)
            throw new ArgumentException("passwords and payloads must be non-empty and the same length");
        var pw = passwords.Select(p => System.Text.Encoding.UTF8.GetBytes(p ?? throw new ArgumentNullException(nameof(passwords)))).ToArray();
        var hs = new List<GCHandle>();
        try
        {
            IntPtr Pin(byte[] b) { var h = GCHandle.Alloc(b.Length == 0 ? new byte[1] : b, GCHandleType.Pinned); hs.Add(h); return h.AddrOfPinnedObject(); }
            var pwp = pw.Select(Pin).ToArray();
            var ptp = payloads.Select(b => Pin(b ?? throw new ArgumentNullException(nameof(payloads)))).ToArray();
            int rc = Native.DuressSealRaw(pwp, pw.Select(b => (nuint)b.Length).ToArray(), ptp,
                payloads.Select(b => (nuint)b.Length).ToArray(), (uint)pw.Length, slots, band, out var o, out var ol);
            MapRc(rc);
            return Native.Steal(o, ol);
        }
        finally { foreach (var h in hs) h.Free(); }
    }
    public static byte[] DuressOpen(string password, byte[] blob, uint slots = DuressSlots)
    {
        ArgumentNullException.ThrowIfNull(blob);
        var pw = System.Text.Encoding.UTF8.GetBytes(password);
        MapRc(Native.DuressOpen(pw, (nuint)pw.Length, blob, (nuint)blob.Length, slots, out var o, out var ol));
        return Native.Steal(o, ol);
    }

    public record PreviewItem(string Path, byte Type, uint Mode, ulong Size, ulong Mtime) { public bool Rejected => Type == Native.PreviewRejected; }
    public record PreviewSummary(int Code, ulong Entries, ulong Files, ulong Dirs, ulong Symlinks, ulong TotalBytes, string Message);
    public static unsafe (List<PreviewItem> Entries, PreviewSummary Summary) ArchivePreview(string archivePath, string password,
        string? portPath = null, int cap = 4096)
    {
        if (cap <= 0 || cap > Native.PreviewMaxCap) throw new ArgumentOutOfRangeException(nameof(cap));
        IntPtr sess = IntPtr.Zero; string? td = null;
        try
        {
            (sess, td, _) = OpenPort(password, portPath, null, false);
            var arr = new Native.PreviewEntry[cap];
            MapRc(Native.ArchivePreviewRaw(sess, archivePath, null, 0, arr, (nuint)cap, out var count, out var dg));
            static string Z(byte* p, int max) { int n = 0; while (n < max && p[n] != 0) n++; return System.Text.Encoding.UTF8.GetString(p, n); }
            var list = new List<PreviewItem>();
            for (int i = 0; i < (int)count; i++)
                fixed (byte* pp = arr[i].path) list.Add(new PreviewItem(Z(pp, 4096), arr[i].type, arr[i].mode, arr[i].size, arr[i].mtime));
            var sum = new PreviewSummary(dg.code, dg.entries, dg.files, dg.dirs, dg.symlinks, dg.total_bytes, Z(dg.message, 128));
            return (list, sum);
        }
        finally { Close(sess, td); }
    }
}

/// <summary>Forward-secure ratchet. Dispose (or using) closes it; Dispose is idempotent.</summary>
public sealed class Ratchet : IDisposable
{
    IntPtr _r;
    public Ratchet(byte[] master32, byte[]? salt16 = null)
    {
        if (master32 == null || master32.Length != 32) throw new ArgumentException("master must be 32 bytes");
        if (salt16 != null && salt16.Length != 16) throw new ArgumentException("salt must be 16 bytes");
        _r = Native.RatchetCreate(master32, salt16, out int err);
        if (_r == IntPtr.Zero) throw new RedXAIException($"ratchet_create failed ({err})");
    }
    IntPtr H => _r != IntPtr.Zero ? _r : throw new ObjectDisposedException(nameof(Ratchet));
    public byte[] Seal(byte[] pt, byte[]? aad = null)
    {
        ArgumentNullException.ThrowIfNull(pt);
        int rc = Native.RatchetSeal(H, aad, (nuint)(aad?.Length ?? 0), pt, (nuint)pt.Length, out var o, out var ol);
        if (rc != 0) throw new RedXAIException($"ratchet_seal failed ({rc})");
        return Native.Steal(o, ol);
    }
    public byte[] Open(byte[] blob, byte[]? aad = null)
    {
        ArgumentNullException.ThrowIfNull(blob);
        int rc = Native.RatchetOpen(H, aad, (nuint)(aad?.Length ?? 0), blob, (nuint)blob.Length, out var o, out var ol);
        if (rc == -1) throw new WrongPasswordException();
        if (rc == -2) throw new NotRedSecretException();
        if (rc != 0) throw new RedXAIException($"ratchet_open failed ({rc})");
        return Native.Steal(o, ol);
    }
    public void Dispose() { if (_r != IntPtr.Zero) { Native.RatchetClose(_r); _r = IntPtr.Zero; } }
}
