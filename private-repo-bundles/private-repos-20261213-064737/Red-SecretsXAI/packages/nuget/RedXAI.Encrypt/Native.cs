using System.Runtime.InteropServices;

namespace RedXAI.Encrypt;

internal static class Native
{
    public const int OK = 0, E_AUTH = -1, E_FORMAT = -2;

    static Native()
    {
        NativeLibrary.SetDllImportResolver(typeof(Native).Assembly, (name, ass, path) =>
        {
            if (name != "rsx") return IntPtr.Zero;
            var env = Environment.GetEnvironmentVariable("RSX_LIB");
            if (!string.IsNullOrEmpty(env) && File.Exists(env))
                return NativeLibrary.Load(env);
            var baseDir = AppContext.BaseDirectory;
            var rid = RuntimeInformation.RuntimeIdentifier;
            string libName = RuntimeInformation.IsOSPlatform(OSPlatform.Windows) ? "librsx.dll"
                : RuntimeInformation.IsOSPlatform(OSPlatform.OSX) ? "librsx.dylib" : "librsx.so";
            var candidates = new[]
            {
                Path.Combine(baseDir, "runtimes", rid, "native", libName),
                Path.Combine(baseDir, "runtimes", rid.Replace("ubuntu", "linux").Split('.')[0], "native", libName),
                Path.Combine(baseDir, libName),
            };
            // also map common RIDs
            if (RuntimeInformation.IsOSPlatform(OSPlatform.Linux))
            {
                var arch = RuntimeInformation.OSArchitecture == Architecture.Arm64 ? "linux-arm64" : "linux-x64";
                candidates = candidates.Concat(new[] {
                    Path.Combine(baseDir, "runtimes", arch, "native", libName),
                    Path.GetFullPath(Path.Combine(baseDir, "..", "..", "..", "..", "runtimes", arch, "native", libName)),
                }).ToArray();
            }
            else if (RuntimeInformation.IsOSPlatform(OSPlatform.Windows))
            {
                candidates = candidates.Concat(new[] {
                    Path.Combine(baseDir, "runtimes", "win-x64", "native", libName),
                }).ToArray();
            }
            foreach (var c in candidates)
            {
                if (File.Exists(c)) return NativeLibrary.Load(c);
            }
            throw new NativeLibraryException();
        });
    }

    [DllImport("rsx", EntryPoint = "rsx_session_open")]
    private static extern IntPtr SessionOpen_Raw(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, out int err);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static IntPtr SessionOpen(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, out int err)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        return SessionOpen_Raw(pw, pl, path, out err);
    }
    [DllImport("rsx", EntryPoint = "rsx_session_close")]
    public static extern void SessionClose(IntPtr s);
    [DllImport("rsx", EntryPoint = "rsx_seal3")]
    private static extern int Seal3_Raw(IntPtr s, byte[]? aad, nuint aadl, byte[]? pt, nuint ptl, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Seal3(IntPtr s, byte[]? aad, nuint aadl, byte[]? pt, nuint ptl, out IntPtr o, out nuint ol)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        if (ptl > (nuint)(pt?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ptl), "length is larger than the buffer");
        return Seal3_Raw(s, aad, aadl, pt, ptl, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_open3")]
    private static extern int Open3_Raw(IntPtr s, byte[]? aad, nuint aadl, byte[] blob, nuint bl, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Open3(IntPtr s, byte[]? aad, nuint aadl, byte[] blob, nuint bl, out IntPtr o, out nuint ol)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        if (bl > (nuint)(blob?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(bl), "length is larger than the buffer");
        return Open3_Raw(s, aad, aadl, blob, bl, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_free")]
    public static extern void Free(IntPtr p);

    public delegate void ProgressCb(ulong done, ulong total, IntPtr ud);

    [DllImport("rsx", EntryPoint = "rsx_encrypt_folder")]
    private static extern int EncryptFolder_Raw(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string src,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dst, byte[]? aad, nuint aadl, uint flags,
        ProgressCb? progress, IntPtr ud, ref int cancel);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int EncryptFolder(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string src,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dst, byte[]? aad, nuint aadl, uint flags,
        ProgressCb? progress, IntPtr ud, ref int cancel)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        return EncryptFolder_Raw(s, src, dst, aad, aadl, flags, progress, ud, ref cancel);
    }
    [DllImport("rsx", EntryPoint = "rsx_decrypt_folder")]
    private static extern int DecryptFolder_Raw(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string arch,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dest, byte[]? aad, nuint aadl, uint flags,
        ProgressCb? progress, IntPtr ud, ref int cancel);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int DecryptFolder(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string arch,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dest, byte[]? aad, nuint aadl, uint flags,
        ProgressCb? progress, IntPtr ud, ref int cancel)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        return DecryptFolder_Raw(s, arch, dest, aad, aadl, flags, progress, ud, ref cancel);
    }
    [DllImport("rsx", EntryPoint = "rsx_encrypt_drive")]
    private static extern int EncryptDrive_Raw(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string src,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dst, byte[]? aad, nuint aadl, uint flags,
        ProgressCb? progress, IntPtr ud, ref int cancel);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int EncryptDrive(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string src,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dst, byte[]? aad, nuint aadl, uint flags,
        ProgressCb? progress, IntPtr ud, ref int cancel)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        return EncryptDrive_Raw(s, src, dst, aad, aadl, flags, progress, ud, ref cancel);
    }
    [DllImport("rsx", EntryPoint = "rsx_decrypt_drive")]
    private static extern int DecryptDrive_Raw(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string arch,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dest, byte[]? aad, nuint aadl, uint flags,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string? confirm,
        ProgressCb? progress, IntPtr ud, ref int cancel);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int DecryptDrive(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string arch,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string dest, byte[]? aad, nuint aadl, uint flags,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string? confirm,
        ProgressCb? progress, IntPtr ud, ref int cancel)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        return DecryptDrive_Raw(s, arch, dest, aad, aadl, flags, confirm, progress, ud, ref cancel);
    }
    [DllImport("rsx", EntryPoint = "rsx_outer_wrap")]
    private static extern int OuterWrap_Raw(IntPtr s, byte[] inner, nuint n, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int OuterWrap(IntPtr s, byte[] inner, nuint n, out IntPtr o, out nuint ol)
    {
        if (n > (nuint)(inner?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(n), "length is larger than the buffer");
        return OuterWrap_Raw(s, inner, n, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_outer_unwrap")]
    private static extern int OuterUnwrap_Raw(IntPtr s, byte[] blob, nuint n, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int OuterUnwrap(IntPtr s, byte[] blob, nuint n, out IntPtr o, out nuint ol)
    {
        if (n > (nuint)(blob?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(n), "length is larger than the buffer");
        return OuterUnwrap_Raw(s, blob, n, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_session_open_readonly")]
    private static extern IntPtr SessionOpenReadonly_Raw(byte[] pw, nuint pl,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string path, out uint warn, out int err);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static IntPtr SessionOpenReadonly(byte[] pw, nuint pl,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string path, out uint warn, out int err)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        return SessionOpenReadonly_Raw(pw, pl, path, out warn, out err);
    }

    public const uint ArchCompress = 1, ArchAllowSymlinks = 2, ArchAllowSetuid = 4, ArchWriteDevice = 8;
    public const int E_CANCELLED = -9, E_EXISTS = -12, E_DOWNGRADE = -13, E_HW = -14, E_UNSUPPORTED = -15;
    public const uint WarnHwBound = 0x20;

    [DllImport("rsx", EntryPoint = "rsx_hw_token")]
    public static extern int HwToken(byte[] out32);
    [DllImport("rsx", EntryPoint = "rsx_hw_token_ex")]
    public static extern int HwTokenEx(byte[] out32, out uint flags);
    [DllImport("rsx", EntryPoint = "rsx_hw_provider_name")]
    public static extern IntPtr HwProviderName();
    public const uint WarnHwWeak = 0x40, HwFlagWeak = 0x1;
    [DllImport("rsx", EntryPoint = "rsx_hw_provider_strength")]
    public static extern int HwProviderStrength();
    [DllImport("rsx", EntryPoint = "rsx_session_create_hw")]
    private static extern IntPtr SessionCreateHw_Raw(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, byte[] tok, out uint warn, out int err);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static IntPtr SessionCreateHw(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, byte[] tok, out uint warn, out int err)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        return SessionCreateHw_Raw(pw, pl, path, tok, out warn, out err);
    }
    [DllImport("rsx", EntryPoint = "rsx_session_open_hw")]
    private static extern IntPtr SessionOpenHw_Raw(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, byte[] tok, ulong minGen, out uint warn, out int err);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static IntPtr SessionOpenHw(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, byte[] tok, ulong minGen, out uint warn, out int err)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        return SessionOpenHw_Raw(pw, pl, path, tok, minGen, out warn, out err);
    }
    [DllImport("rsx", EntryPoint = "rsx_duress_size")]
    public static extern ulong DuressSize(uint band, uint nSlots);
    [DllImport("rsx", EntryPoint = "rsx_duress_open")]
    private static extern int DuressOpen_Raw(byte[] pw, nuint pl, byte[] blob, nuint bl, uint nSlots, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int DuressOpen(byte[] pw, nuint pl, byte[] blob, nuint bl, uint nSlots, out IntPtr o, out nuint ol)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        if (bl > (nuint)(blob?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(bl), "length is larger than the buffer");
        return DuressOpen_Raw(pw, pl, blob, bl, nSlots, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_ratchet_create")]
    public static extern IntPtr RatchetCreate(byte[] master, byte[]? salt, out int err);
    [DllImport("rsx", EntryPoint = "rsx_ratchet_close")]
    public static extern void RatchetClose(IntPtr r);
    [DllImport("rsx", EntryPoint = "rsx_ratchet_seal")]
    private static extern int RatchetSeal_Raw(IntPtr r, byte[]? aad, nuint aadl, byte[] pt, nuint ptl, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int RatchetSeal(IntPtr r, byte[]? aad, nuint aadl, byte[] pt, nuint ptl, out IntPtr o, out nuint ol)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        if (ptl > (nuint)(pt?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ptl), "length is larger than the buffer");
        return RatchetSeal_Raw(r, aad, aadl, pt, ptl, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_ratchet_open")]
    private static extern int RatchetOpen_Raw(IntPtr r, byte[]? aad, nuint aadl, byte[] blob, nuint bl, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int RatchetOpen(IntPtr r, byte[]? aad, nuint aadl, byte[] blob, nuint bl, out IntPtr o, out nuint ol)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        if (bl > (nuint)(blob?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(bl), "length is larger than the buffer");
        return RatchetOpen_Raw(r, aad, aadl, blob, bl, out o, out ol);
    }


    [DllImport("rsx", EntryPoint = "rsx_duress_seal")]
    internal static extern int DuressSealRaw(IntPtr[] pws, nuint[] pwl, IntPtr[] pts, nuint[] ptl,
        uint nKeys, uint nSlots, uint band, out IntPtr o, out nuint ol);
    [StructLayout(LayoutKind.Sequential)]
    internal unsafe struct PreviewEntry
    {
        public fixed byte path[4096];
        public byte type; public uint mode; public ulong size; public ulong mtime;
    }
    [StructLayout(LayoutKind.Sequential)]
    internal unsafe struct DiagReport
    {
        public int code; public ulong entries, files, dirs, symlinks, total_bytes;
        public fixed byte message[128];
    }
    [DllImport("rsx", EntryPoint = "rsx_archive_preview")]
    internal static extern int ArchivePreviewRaw(IntPtr s, [MarshalAs(UnmanagedType.LPUTF8Str)] string path,
        byte[]? aad, nuint aadl, [Out] PreviewEntry[] entries, nuint cap, out nuint count, out DiagReport diag);
    public const byte PreviewRejected = 0xFF;
    public const uint PreviewMaxCap = 1u << 20;

    public static byte[] Steal(IntPtr p, nuint n)
    {
        var b = new byte[(int)n];
        Marshal.Copy(p, b, 0, b.Length);
        Free(p);
        return b;
    }
}
