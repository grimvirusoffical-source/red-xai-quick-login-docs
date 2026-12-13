using System.Threading;
using System.Text;
using System.Text.Json;
using System.Runtime.InteropServices;
using Rsx;

Environment.SetEnvironmentVariable("RSX_ARGON2_M_KIB", "32");
Environment.SetEnvironmentVariable("RSX_ARGON2_T", "1");
Environment.SetEnvironmentVariable("RSX_ARGON2_P", "1");

var root = Environment.GetEnvironmentVariable("RSX_ROOT")
           ?? Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "..", "..", ".."));
var vec = Path.Combine(root, "vectors");
int fails = 0;
void Pass(string n) => Console.WriteLine("PASS " + n);
void Fail(string n, string d = "") { Console.WriteLine("FAIL " + n + " " + d); fails++; }
static byte[] H(string s) {
    if (string.IsNullOrEmpty(s)) return Array.Empty<byte>();
    var o = new byte[s.Length / 2];
    for (int i = 0; i < o.Length; i++) o[i] = Convert.ToByte(s.Substring(i * 2, 2), 16);
    return o;
}
static byte[] PtRule(int n) {
    var o = new byte[n];
    for (int i = 0; i < n; i++) o[i] = (byte)((i * 31 + 7) & 0xff);
    return o;
}
JsonDocument Load(string name) => JsonDocument.Parse(File.ReadAllText(Path.Combine(vec, name)));

uint abi = Native.AbiVersion();
Console.WriteLine("abi " + abi);
if (abi != 2) { Fail("abi", "want 2"); Environment.Exit(1); }

foreach (var v in Load("sha256.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    byte[] msg = v.TryGetProperty("msg_hex", out var mh) ? H(mh.GetString()!)
        : (v.GetProperty("msg").GetString() == "" ? Array.Empty<byte>() : Encoding.UTF8.GetBytes(v.GetProperty("msg").GetString()!));
    var o = new byte[32]; Native.Sha256(msg, (nuint)msg.Length, o);
    if (o.SequenceEqual(H(v.GetProperty("hash").GetString()!))) Pass("sha256/" + name); else Fail("sha256/" + name);
}
foreach (var v in Load("hmac_sha256.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var o = new byte[32]; var k = H(v.GetProperty("key_hex").GetString()!); var m = H(v.GetProperty("msg_hex").GetString()!);
    Native.Hmac(k, (nuint)k.Length, m, (nuint)m.Length, o);
    if (o.SequenceEqual(H(v.GetProperty("mac").GetString()!))) Pass("hmac/" + name); else Fail("hmac/" + name);
}
foreach (var v in Load("hkdf_sha256.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var ikm = H(v.GetProperty("ikm").GetString()!);
    var salt = H(v.GetProperty("salt").GetString()!); var info = H(v.GetProperty("info").GetString()!);
    int L = v.GetProperty("L").GetInt32(); var o = new byte[L];
    Native.Hkdf(ikm, (nuint)ikm.Length, salt.Length==0?null:salt, (nuint)salt.Length, info.Length==0?null:info, (nuint)info.Length, o, (nuint)L);
    if (o.SequenceEqual(H(v.GetProperty("okm").GetString()!))) Pass("hkdf/" + name); else Fail("hkdf/" + name);
}
foreach (var v in Load("chacha20_poly1305.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var key = H(v.GetProperty("key").GetString()!); var nonce = H(v.GetProperty("nonce").GetString()!);
    var aad0 = H(v.GetProperty("aad").GetString()!);
    var pt = v.TryGetProperty("plaintext_ascii", out var pa) ? Encoding.ASCII.GetBytes(pa.GetString()!) : H(v.GetProperty("plaintext").GetString()!);
    var ct = new byte[pt.Length]; var tag = new byte[16];
    Native.AeadEnc(key, nonce, aad0, (nuint)aad0.Length, pt, (nuint)pt.Length, ct, tag);
    if (ct.SequenceEqual(H(v.GetProperty("ciphertext").GetString()!)) && tag.SequenceEqual(H(v.GetProperty("tag").GetString()!)))
        Pass("aead/" + name); else Fail("aead/" + name);
}
foreach (var v in Load("argon2id.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var pw = H(v.GetProperty("password_hex").GetString()!); var salt = H(v.GetProperty("salt_hex").GetString()!);
    var sec = H(v.GetProperty("secret_hex").GetString()!); var ad = H(v.GetProperty("ad_hex").GetString()!);
    var exp = H(v.GetProperty("tag").GetString()!); var o = new byte[exp.Length];
    Native.Argon2Ext(pw, (nuint)pw.Length, salt, (nuint)salt.Length, sec, (nuint)sec.Length, ad, (nuint)ad.Length,
        (uint)v.GetProperty("t").GetInt32(), (uint)v.GetProperty("m_kib").GetInt32(), (uint)v.GetProperty("p").GetInt32(), o, (nuint)o.Length);
    if (o.SequenceEqual(exp)) Pass("argon2/" + name); else Fail("argon2/" + name);
}

foreach (var v in Load("rsx1.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var pw = Encoding.UTF8.GetBytes(v.TryGetProperty("password", out var p) ? p.GetString()! : "vector-password");
    var blob = H(v.GetProperty("blob_hex").GetString()!);
    var expect = v.GetProperty("expect").GetString()!;
    int rc = Native.Open1(pw, (nuint)pw.Length, blob, (nuint)blob.Length, out var o, out var ol);
    if (expect == "OK") {
        var got = rc == 0 ? Native.Steal(o, ol) : Array.Empty<byte>();
        if (rc == 0 && got.SequenceEqual(H(v.GetProperty("plaintext_hex").GetString()!))) Pass("rsx1/" + name); else Fail("rsx1/" + name, rc.ToString());
    } else {
        if (rc == Native.RSX_OK && o != IntPtr.Zero) Native.Free(o);
        if (rc != Native.RSX_OK) Pass("rsx1/" + name); else Fail("rsx1/" + name, "accepted");
    }
}

foreach (var v in Load("rsx2.json").RootElement.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var pw = Encoding.UTF8.GetBytes(v.TryGetProperty("password", out var p) ? p.GetString()! : "vector-password");
    var sk = H(v.TryGetProperty("server_key_hex", out var skp) ? skp.GetString()! : new string('2', 64));
    var blob = H(v.GetProperty("blob_hex").GetString()!);
    var expect = v.GetProperty("expect").GetString()!;
    int rc = Native.Open2(pw, (nuint)pw.Length, sk, blob, (nuint)blob.Length, out var o, out var ol);
    if (expect == "OK") {
        var got = rc == 0 ? Native.Steal(o, ol) : Array.Empty<byte>();
        if (rc == 0 && got.SequenceEqual(H(v.GetProperty("plaintext_hex").GetString()!))) Pass("rsx2/" + name); else Fail("rsx2/" + name, rc.ToString());
    } else {
        if (rc == Native.RSX_OK && o != IntPtr.Zero) Native.Free(o);
        if (rc != Native.RSX_OK) Pass("rsx2/" + name); else Fail("rsx2/" + name, "accepted");
    }
}

var r3 = Load("rsx3.json").RootElement;
var kxai = H(r3.GetProperty("session").GetProperty("kxai_hex").GetString()!);
if (kxai.Length != 87 || kxai[4] != 2) Fail("rsx3/kxai_v2"); else Pass("rsx3/kxai_v2");
var km = Path.Combine(Path.GetTempPath(), "rsx_cs_v2.kxai");
File.WriteAllBytes(km, kxai);
var spw = Encoding.UTF8.GetBytes(r3.GetProperty("session").GetProperty("password").GetString()!);
var aad = Encoding.UTF8.GetBytes(r3.GetProperty("user_aad").GetString()!);
var sess = Native.SessionOpen(spw, (nuint)spw.Length, km, out var serr);
if (sess == IntPtr.Zero) { Fail("session", serr.ToString()); Environment.Exit(1); }

foreach (var v in r3.GetProperty("vectors").EnumerateArray()) {
    var name = v.GetProperty("name").GetString()!;
    var blob = H(v.GetProperty("blob_hex").GetString()!);
    var expect = v.GetProperty("expect").GetString()!;
    int rc = Native.Open3(sess, aad, (nuint)aad.Length, blob, (nuint)blob.Length, out var pout, out var pol);
    if (expect == "OK") {
        var got = rc == 0 ? Native.Steal(pout, pol) : Array.Empty<byte>();
        int n = v.GetProperty("plaintext_len").GetInt32();
        if (rc == 0 && got.SequenceEqual(PtRule(n))) Pass("rsx3/" + name); else Fail("rsx3/" + name, rc.ToString());
    } else {
        if (rc == Native.RSX_OK && pout != IntPtr.Zero) Native.Free(pout);
        if (rc != Native.RSX_OK) Pass("rsx3/" + name); else Fail("rsx3/" + name, "accepted");
    }
}
// binding regressions (real lib): length lie refused, concurrent use on one session
try { Native.Seal3(sess, null, 0, new byte[] { 1, 2, 3 }, 1000, out _, out _); Fail("regress/len_lie", "accepted"); }
catch (ArgumentOutOfRangeException) { Pass("regress/len_lie"); }
{
    int cf = 0;
    var ts = Enumerable.Range(0, 6).Select(n => new Thread(() => {
        for (int i = 0; i < 30; i++) {
            var m = Encoding.UTF8.GetBytes($"t{n}-{i}");
            if (Native.Seal3(sess, null, 0, m, (nuint)m.Length, out var o1, out var l1) != 0) { Interlocked.Increment(ref cf); continue; }
            var b1 = Native.Steal(o1, l1);
            if (Native.Open3(sess, null, 0, b1, (nuint)b1.Length, out var o2, out var l2) != 0) { Interlocked.Increment(ref cf); continue; }
            if (!Native.Steal(o2, l2).SequenceEqual(m)) Interlocked.Increment(ref cf);
        }
    })).ToArray();
    foreach (var t in ts) t.Start(); foreach (var t in ts) t.Join();
    if (cf == 0) Pass("regress/concurrent_180"); else Fail("regress/concurrent_180", cf + " failed");
}
Native.SessionClose(sess);

var decl = Path.Combine(Path.GetTempPath(), "rsx_cs_declined.kxai");
if (File.Exists(decl)) File.Delete(decl);
var g = Native.GetMapSession(decl, Encoding.UTF8.GetBytes("pw"), () => false);
if (g == IntPtr.Zero && !File.Exists(decl)) Pass("getmap/setup_decline"); else Fail("getmap/setup_decline");

Console.WriteLine(fails + " failures");
Environment.Exit(fails == 0 ? 0 : 1);
