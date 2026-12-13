using RedXAI.Encrypt;
static void Need(bool c, string m) { if (!c) throw new Exception("FAIL " + m); }
Environment.SetEnvironmentVariable("RSX_PORT_PATH", Path.GetFullPath(".red-xai-port"));
File.WriteAllText("notes.txt", "secret notes");
var outPath = RedSecret.EncryptFile("notes.txt", "password", "port", null, () => true, false);
File.Delete("notes.txt");
bool wrong = false; try { RedSecret.DecryptFile(outPath, "wrong"); } catch (WrongPasswordException) { wrong = true; }
Need(wrong, "wrong password accepted");
Need(File.ReadAllText(RedSecret.DecryptFile(outPath, "password")) == "secret notes", "file round-trip");
Need(RedSecret.DecryptText(RedSecret.EncryptText("hello", "password", "password"), "password") == "hello", "text");
bool bad = false; try { SafeNames.SafeOutputName("../x"); } catch (UnsafeNameException) { bad = true; }
Need(bad, "unsafe name accepted");
Directory.CreateDirectory("dir/sub"); File.WriteAllText("dir/sub/a.txt", "A"); File.WriteAllText("dir/b.txt", "B");
RedSecret.EncryptFolder("dir", "password", "dir.Red_SecretXAI");
RedSecret.DecryptFolder("dir.Red_SecretXAI", "password", "restored");
Need(File.ReadAllText("restored/sub/a.txt") == "A" && File.ReadAllText("restored/b.txt") == "B", "folder round-trip");
var h = RedSecret.HwTokenEx(); Need(h.Token.Length == 32 && RedSecret.HwProviderName().Length > 0, "hw token");
// release regressions
bool nrs = false; try { RedSecret.DecryptText("hello", "password"); } catch (NotRedSecretException) { nrs = true; }
Need(nrs, "DecryptText('hello') must throw NotRedSecretException");
var dz = RedSecret.DuressSeal(new[] { "real", "decoy" }, new[] { "R"u8.ToArray(), "D"u8.ToArray() }, slots: 8);
Need(System.Text.Encoding.UTF8.GetString(RedSecret.DuressOpen("decoy", dz, slots: 8)) == "D", "duress decoy");
using (var tx = new Ratchet(new byte[32], new byte[16])) using (var rx = new Ratchet(new byte[32], new byte[16]))
    Need(System.Text.Encoding.UTF8.GetString(rx.Open(tx.Seal("m1"u8.ToArray()))) == "m1", "ratchet");
var (ents, sum) = RedSecret.ArchivePreview("dir.Red_SecretXAI", "password");
Need(ents.Any(e => e.Path.EndsWith("a.txt")) && sum.Files >= 2, "preview");
bool po = false; try { RedSecret.ToImage("a", "b"); } catch (RedXAIException e) { po = e.Message.Contains("Python SDK only"); }
Need(po, "python-only error");
Console.WriteLine("CSHARP_SMOKE_OK");
