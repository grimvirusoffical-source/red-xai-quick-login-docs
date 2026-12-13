using System.Runtime.InteropServices;
using System.Text;

namespace Rsx;

public static class Native
{
    public const int RSX_OK = 0, RSX_E_AUTH = -1, RSX_E_FORMAT = -2, RSX_E_PARAM = -3,
        RSX_E_NOMEM = -4, RSX_E_IO = -5, RSX_E_RANGE = -6, RSX_E_RNG = -7, RSX_E_INTERNAL = -99;

    static Native()
    {
        var root = Environment.GetEnvironmentVariable("RSX_ROOT")
                   ?? Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "..", "..", ".."));
        var so = Environment.GetEnvironmentVariable("RSX_LIB")
                 ?? Path.Combine(root, "core", "build", "librsx.so");
        NativeLibrary.SetDllImportResolver(typeof(Native).Assembly, (name, ass, path) =>
        {
            if (name == "rsx") return NativeLibrary.Load(so);
            return IntPtr.Zero;
        });
    }

    [DllImport("rsx", EntryPoint = "rsx_abi_version")] public static extern uint AbiVersion();
    [DllImport("rsx", EntryPoint = "rsx_sha256")] private static extern void Sha256_Raw(byte[] msg, nuint len, byte[] o);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static void Sha256(byte[] msg, nuint len, byte[] o)
    {
        if (len > (nuint)(msg?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(len), "length is larger than the buffer");
        Sha256_Raw(msg, len, o);
    }
    [DllImport("rsx", EntryPoint = "rsx_hmac_sha256")]
    private static extern void Hmac_Raw(byte[] k, nuint kl, byte[] m, nuint ml, byte[] o);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static void Hmac(byte[] k, nuint kl, byte[] m, nuint ml, byte[] o)
    {
        if (kl > (nuint)(k?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(kl), "length is larger than the buffer");
        if (ml > (nuint)(m?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ml), "length is larger than the buffer");
        Hmac_Raw(k, kl, m, ml, o);
    }
    [DllImport("rsx", EntryPoint = "rsx_hkdf_sha256")]
    private static extern int Hkdf_Raw(byte[] ikm, nuint il, byte[]? salt, nuint sl, byte[]? info, nuint infol, byte[] o, nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Hkdf(byte[] ikm, nuint il, byte[]? salt, nuint sl, byte[]? info, nuint infol, byte[] o, nuint ol)
    {
        if (il > (nuint)(ikm?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(il), "length is larger than the buffer");
        if (sl > (nuint)(salt?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(sl), "length is larger than the buffer");
        if (infol > (nuint)(info?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(infol), "length is larger than the buffer");
        if (ol > (nuint)(o?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ol), "length is larger than the buffer");
        return Hkdf_Raw(ikm, il, salt, sl, info, infol, o, ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_argon2id_ext")]
    private static extern int Argon2Ext_Raw(byte[] pw, nuint pl, byte[] salt, nuint sl, byte[]? sec, nuint secl,
        byte[]? ad, nuint adl, uint t, uint m, uint p, byte[] o, nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Argon2Ext(byte[] pw, nuint pl, byte[] salt, nuint sl, byte[]? sec, nuint secl,
        byte[]? ad, nuint adl, uint t, uint m, uint p, byte[] o, nuint ol)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        if (sl > (nuint)(salt?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(sl), "length is larger than the buffer");
        if (secl > (nuint)(sec?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(secl), "length is larger than the buffer");
        if (adl > (nuint)(ad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(adl), "length is larger than the buffer");
        if (ol > (nuint)(o?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ol), "length is larger than the buffer");
        return Argon2Ext_Raw(pw, pl, salt, sl, sec, secl, ad, adl, t, m, p, o, ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_aead_encrypt")]
    private static extern int AeadEnc_Raw(byte[] key, byte[] nonce, byte[]? aad, nuint aadl, byte[] pt, nuint ptl, byte[] ct, byte[] tag);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int AeadEnc(byte[] key, byte[] nonce, byte[]? aad, nuint aadl, byte[] pt, nuint ptl, byte[] ct, byte[] tag)
    {
        if (aadl > (nuint)(aad?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(aadl), "length is larger than the buffer");
        if (ptl > (nuint)(pt?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ptl), "length is larger than the buffer");
        return AeadEnc_Raw(key, nonce, aad, aadl, pt, ptl, ct, tag);
    }
    [DllImport("rsx", EntryPoint = "rsx_session_open")]
    private static extern IntPtr SessionOpen_Raw(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, out int err);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static IntPtr SessionOpen(byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, out int err)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        return SessionOpen_Raw(pw, pl, path, out err);
    }
    [DllImport("rsx", EntryPoint = "rsx_session_close")] public static extern void SessionClose(IntPtr s);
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
    [DllImport("rsx", EntryPoint = "rsx_open1")]
    private static extern int Open1_Raw(byte[] pw, nuint pl, byte[] blob, nuint bl, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Open1(byte[] pw, nuint pl, byte[] blob, nuint bl, out IntPtr o, out nuint ol)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        if (bl > (nuint)(blob?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(bl), "length is larger than the buffer");
        return Open1_Raw(pw, pl, blob, bl, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_open2")]
    private static extern int Open2_Raw(byte[] pw, nuint pl, byte[] sk, byte[] blob, nuint bl, out IntPtr o, out nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Open2(byte[] pw, nuint pl, byte[] sk, byte[] blob, nuint bl, out IntPtr o, out nuint ol)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        if (bl > (nuint)(blob?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(bl), "length is larger than the buffer");
        return Open2_Raw(pw, pl, sk, blob, bl, out o, out ol);
    }
    [DllImport("rsx", EntryPoint = "rsx_session_change_password")]
    private static extern int ChangePassword_Raw(IntPtr s, byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int ChangePassword(IntPtr s, byte[] pw, nuint pl, [MarshalAs(UnmanagedType.LPUTF8Str)] string path)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        return ChangePassword_Raw(s, pw, pl, path);
    }
    [DllImport("rsx", EntryPoint = "rsx_free")] public static extern void Free(IntPtr p);
    [DllImport("rsx", EntryPoint = "rsx_argon2id")]
    private static extern int Argon2_Raw(byte[] pw, nuint pl, byte[] salt, nuint sl, uint t, uint m, uint p, byte[] o, nuint ol);
    /// <summary>Checked wrapper: a declared length can never exceed its managed buffer.</summary>
    public static int Argon2(byte[] pw, nuint pl, byte[] salt, nuint sl, uint t, uint m, uint p, byte[] o, nuint ol)
    {
        if (pl > (nuint)(pw?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(pl), "length is larger than the buffer");
        if (sl > (nuint)(salt?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(sl), "length is larger than the buffer");
        if (ol > (nuint)(o?.Length ?? 0)) throw new ArgumentOutOfRangeException(nameof(ol), "length is larger than the buffer");
        return Argon2_Raw(pw, pl, salt, sl, t, m, p, o, ol);
    }

    /** GetMap setup: return true=accept. Decline must not delete user files. */
    public delegate bool SetupPrompt();

    public static IntPtr GetMapSession(string path, byte[] password, SetupPrompt? onSetup)
    {
        if (!File.Exists(path) && !Directory.Exists(path))
        {
            if (onSetup == null || !onSetup()) return IntPtr.Zero;
        }
        var s = SessionOpen(password, (nuint)password.Length, path, out var err);
        if (s == IntPtr.Zero && err != 0) throw new Exception($"session_open {err}");
        return s;
    }

    public static byte[] Steal(IntPtr p, nuint n)
    {
        var b = new byte[(int)n];
        Marshal.Copy(p, b, 0, b.Length);
        Free(p);
        return b;
    }
}
