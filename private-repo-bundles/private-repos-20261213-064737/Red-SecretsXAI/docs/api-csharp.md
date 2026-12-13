# C# (.NET) guide

`RedXAI.Encrypt` puts the Red-SecretsXAI core in any .NET 8 app: console tools, services, desktop apps and Unity-style hosts. Everything you seal here opens in Python, C++, Java and JavaScript too.

## Install

```bash
dotnet add package RedXAI.Encrypt
```

**Requirements:** .NET 8. The package ships `librsx` for `linux-x64`, `linux-arm64` and `win-x64` under `runtimes/`, and loads it automatically.

## Quickstart

```csharp
using RedXAI.Encrypt;
Directory.CreateDirectory("restored");
var outPath = RedSecret.EncryptFile("notes.txt", "correct horse battery staple", mode: "password");
Console.WriteLine("sealed: " + outPath);
Console.WriteLine("restored: " + RedSecret.DecryptFile(outPath, "correct horse battery staple", outDir: "restored"));
```

## Password mode and port mode

- `mode: "password"`: self-contained; the keymap travels inside the sealed file.
- `mode: "port"` (default): the key lives in a `.red-xai-port` folder. Pass `portPath:` to choose it and `onSetupPrompt: () => true` to create it on first use.

## Feature examples

### Text

```csharp
using RedXAI.Encrypt;
var token = RedSecret.EncryptText("launch code: 0000", "pw-2026", mode: "password");
Console.WriteLine(RedSecret.DecryptText(token, "pw-2026"));   // launch code: 0000
```

### Files

```csharp
using RedXAI.Encrypt;
var sealedPath = RedSecret.EncryptFile("notes.txt", "pw-2026", mode: "password", overwrite: true);
Directory.CreateDirectory("restored");
Console.WriteLine(RedSecret.DecryptFile(sealedPath, "pw-2026", outDir: "restored", overwrite: true));
```

### Folders

```csharp
using RedXAI.Encrypt;
RedSecret.EncryptFolder("photos", "pw-2026", "photos.Red_SecretXAI", onSetupPrompt: () => true);
Directory.CreateDirectory("photos-restored");
RedSecret.DecryptFolder("photos.Red_SecretXAI", "pw-2026", "photos-restored");
```

### Drives and disk images

```csharp
using RedXAI.Encrypt;
RedSecret.EncryptDrive("disk.img", "pw-2026", "disk.Red_SecretXAI");          // or "/dev/sdb"
RedSecret.DecryptDrive("disk.Red_SecretXAI", "pw-2026", "disk-restored.img");
// Onto a device: RedSecret.DecryptDrive(src, pw, "/dev/sdb", flags: 8, confirmDeviceName: "/dev/sdb");
```

### Apps, installers and zips

```csharp
using RedXAI.Encrypt;
RedSecret.EncryptFolder("MyApp.app", "pw-2026", "MyApp.Red_SecretXAI");             // app bundle = folder
RedSecret.EncryptFile("Setup.exe", "pw-2026", mode: "password");                    // exe/zip/msi = file
```

### Red-X image output
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```csharp
using RedXAI.Encrypt;
RedSecret.EncryptFile("notes.txt", "pw-2026", mode: "password", output: "image");
RedSecret.ToImage("photos.Red_SecretXAI", "photos.png");
RedSecret.ToBinary("photos.png", "photos-again.Red_SecretXAI");
```

### Decoy (duress) passwords

```csharp
using System.Text;
using RedXAI.Encrypt;
byte[] blob = RedSecret.DuressSeal(new[] { "real-pass", "decoy-pass" },
    new[] { Encoding.UTF8.GetBytes("the real plans"), Encoding.UTF8.GetBytes("grocery list") },
    slots: 8, band: 0);
Console.WriteLine(Encoding.UTF8.GetString(RedSecret.DuressOpen("decoy-pass", blob, slots: 8)));
```

### Shamir key cards
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```csharp
using RedXAI.Encrypt;
string[] cards = RedSecret.SplitPortKey("pw-2026", k: 3, n: 5, outDir: "cards");
RedSecret.RestoreFromCards(cards[..3], "new-password", portPath: "new-port");
```

### Recovery
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```csharp
using RedXAI.Encrypt;
RedSecret.CreatePort("vault-port", "pw-2026", onBackupPrompt: hex => File.WriteAllText("RECOVERY-KEY.txt", hex));
byte[] master = RedSecret.UnlockPort("vault-port", recoveryKey: File.ReadAllText("RECOVERY-KEY.txt").Trim());
```

### Forward-secure ratchet

```csharp
using System.Security.Cryptography;
using System.Text;
using RedXAI.Encrypt;
byte[] master = RandomNumberGenerator.GetBytes(32), salt = RandomNumberGenerator.GetBytes(16);
using var tx = new Ratchet(master, salt);
using var rx = new Ratchet(master, salt);
byte[] frame = tx.Seal(Encoding.UTF8.GetBytes("frame 0"));
Console.WriteLine(Encoding.UTF8.GetString(rx.Open(frame)));
```

### Re-render a red-X image
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```csharp
using RedXAI.Encrypt;
RedSecret.Rerender("secret.png", "secret-v2.png", module: 6, chromatic: true, pyramid: true);
```

### Split and join across images
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```csharp
using RedXAI.Encrypt;
RedSecret.SplitImages("photos.Red_SecretXAI", "package", k: 4, n: 6, scheme: "fountain");
RedSecret.JoinImages("photos-joined.Red_SecretXAI", "package");
```

### Progress and cancel

```csharp
using RedXAI.Encrypt;
using var cts = new CancellationTokenSource();
try
{
    RedSecret.EncryptFolder("big", "pw-2026", "big.Red_SecretXAI",
        progress: (done, total) => { if (done > 3_000_000) cts.Cancel(); },   // or a Cancel button
        cancel: cts.Token);
}
catch (RedXAIException e) { Console.WriteLine("cancelled: " + e.Message); }   // nothing left behind
```

### Error handling

```csharp
using RedXAI.Encrypt;
var token = RedSecret.EncryptText("hi", "right", mode: "password");
try { RedSecret.DecryptText(token, "wrong"); }
catch (WrongPasswordException) { Console.WriteLine("wrong password"); }
try { RedSecret.EncryptFile("notes.txt", "pw-2026", mode: "password"); }
catch (OutputExistsException) { Console.WriteLine("output exists; pass overwrite: true"); }
catch (RedXAIException e) { Console.WriteLine("other: " + e.Message); }
```

### Hardware token

```csharp
using RedXAI.Encrypt;
var hw = RedSecret.HwTokenEx();
Console.WriteLine(RedSecret.HwProviderName() + (hw.Weak ? " (machine-id fallback)" : " (sealed provider)"));
```

### Archive preview

```csharp
using RedXAI.Encrypt;
var (entries, summary) = RedSecret.ArchivePreview("photos.Red_SecretXAI", "pw-2026");
foreach (var e in entries) Console.WriteLine($"{e.Path} {e.Size}");
```

## API reference

| Member | Returns | Description |
|---|---|---|
| `EncryptText(text, password, mode = "port", portPath = null, onSetupPrompt = null)` | `string` | Seal text to an `RXAI2.` token |
| `DecryptText(blobOrStr, password, portPath = null, onSetupPrompt = null)` | `string` | Open a token |
| `EncryptFile(path, password, mode = "port", portPath = null, onSetupPrompt = null, overwrite = false)` | `string` | Seal a file to `path.Red_SecretXAI` |
| `DecryptFile(path, password, outDir = null, mode = null, portPath = null, onSetupPrompt = null, overwrite = false)` | `string` | Restore into `outDir` |
| `EncryptFolder(srcDir, password, outPath, mode = "port", portPath = null, onSetupPrompt = null, flags = ArchCompress, progress = null, cancel = default)` | `void` | Seal a folder tree |
| `DecryptFolder(archivePath, password, destDir, portPath = null, onSetupPrompt = null, flags = 0, progress = null, cancel = default)` | `void` | Safe extraction |
| `EncryptDrive(deviceOrImage, password, outPath, portPath = null, onSetupPrompt = null, flags = ArchCompress, progress = null, cancel = default)` | `void` | Seal an image or device |
| `DecryptDrive(archivePath, password, destPath, portPath = null, onSetupPrompt = null, flags = 0, confirmDeviceName = null, progress = null, cancel = default)` | `void` | Restore to an image or confirmed device |
| `HwTokenEx()` | `(byte[] Token, uint Flags, bool Weak)` | Hardware token |
| `HwProviderName()` | `string` | Active provider |
| `DefaultPortPath(basePath = null)` | `string` | Default `.red-xai-port` location |
| `ToImage` / `ToBinary` / `Rerender` | | Red-X carrier tools |
| `SplitImages` / `JoinImages` | | Multi-image packages |
| `DuressSeal` / `DuressOpen` | `byte[]` | Decoy containers |
| `SplitPortKey` / `RestoreFromCards` | | Shamir key cards |
| `CreatePort` / `UnlockPort` | | Recovery key |
| `Ratchet(master, salt)` → `Seal` / `Open` / `Dispose` | `byte[]` | Forward-secure ratchet |
| `ArchivePreview(archivePath, password)` | entries, summary | List without extracting |

`progress` is `Action<ulong, ulong>` (bytes done, total or 0). `cancel` is a `CancellationToken`.

**Exceptions** (all derive from `RedXAIException`): `WrongPasswordException`, `NotRedSecretException`, `OutputExistsException`, `UnsafeNameException`, `SetupDeclinedException`, `NativeLibraryException`.
