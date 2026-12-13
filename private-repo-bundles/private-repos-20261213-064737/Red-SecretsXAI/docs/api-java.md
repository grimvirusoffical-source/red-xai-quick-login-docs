# Java guide

`com.redxai:red-xai-encrypt` binds the Red-SecretsXAI core through the Java Foreign Function & Memory API: no JNI glue, no extra build step. Everything you seal here opens in Python, C++, C# and JavaScript too.

## Install

```xml
<dependency>
  <groupId>com.redxai</groupId>
  <artifactId>red-xai-encrypt</artifactId>
  <version>0.3.1</version>
</dependency>
```

```kotlin
implementation("com.redxai:red-xai-encrypt:0.3.1")   // Gradle
```

**Requirements:** JDK 21 with preview features enabled. Compile with `javac --release 21 --enable-preview` and run with `java --enable-preview --enable-native-access=ALL-UNNAMED`. The jar bundles `librsx` for Linux x86_64, Linux aarch64 and Windows x86_64.
**Tip:** set `RSX_LIB=/path/to/librsx.so` to use a library you built yourself.

## Quickstart

```java
import com.redxai.encrypt.RedSecret;
java.nio.file.Files.createDirectories(java.nio.file.Path.of("restored"));
String out = RedSecret.encryptFile("notes.txt", "correct horse battery staple", "password", null, null, false);
System.out.println("sealed: " + out);
System.out.println("restored: " + RedSecret.decryptFile(out, "correct horse battery staple", "restored", null, null, null, false));
```

The two-argument overloads `encryptFile(path, password)` and `decryptFile(path, password)` use port mode with an interactive setup prompt.

## Password mode and port mode

- `"password"`: self-contained; the keymap travels inside the sealed file.
- `"port"` (default): the key lives in a `.red-xai-port` folder. Pass a `portPath` (or `null` for the default) and a `BooleanSupplier` such as `() -> true` to create it on first use.

## Feature examples

All snippets assume `import com.redxai.encrypt.*;` and `import java.nio.file.*;` inside a method that `throws Exception`.

### Text

```java
String token = RedSecret.encryptText("launch code: 0000", "pw-2026", "password", null, null);
System.out.println(RedSecret.decryptText(token, "pw-2026"));     // launch code: 0000
```

### Files

```java
String sealed = RedSecret.encryptFile("notes.txt", "pw-2026", "password", null, null, true);
Files.createDirectories(Path.of("restored"));
System.out.println(RedSecret.decryptFile(sealed, "pw-2026", "restored", null, null, null, true));
```

### Folders

```java
RedSecret.encryptFolder("photos", "pw-2026", "photos.Red_SecretXAI", "port", null, () -> true,
        RedSecret.ARCH_COMPRESS, null, null);
Files.createDirectories(Path.of("photos-restored"));
RedSecret.decryptFolder("photos.Red_SecretXAI", "pw-2026", "photos-restored", null, null, 0, null, null);
```

### Drives and disk images

```java
RedSecret.encryptDrive("disk.img", "pw-2026", "disk.Red_SecretXAI", null, null, RedSecret.ARCH_COMPRESS, null, null);
RedSecret.decryptDrive("disk.Red_SecretXAI", "pw-2026", "disk-restored.img", null, null, 0, null, null, null);
// Onto a device: flags = RedSecret.ARCH_WRITE_DEVICE, confirmDeviceName = "/dev/sdb"
```

### Apps, installers and zips

```java
RedSecret.encryptFolder("MyApp.app", "pw-2026", "MyApp.Red_SecretXAI", "port", null, () -> true,
        RedSecret.ARCH_COMPRESS, null, null);                                   // app bundle = folder
RedSecret.encryptFile("release.zip", "pw-2026", "password", null, null, false); // jar/zip/exe = file
```

### Red-X image output
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```java
RedSecret.encryptFile("notes.txt", "pw-2026", "password", null, null, false, "image");
RedSecret.toImage("photos.Red_SecretXAI", "photos.png");
RedSecret.toBinary("photos.png", "photos-again.Red_SecretXAI");
```

### Decoy (duress) passwords

```java
byte[] blob = RedSecret.duressSeal(new String[] {"real-pass", "decoy-pass"},
        new byte[][] {"the real plans".getBytes(), "grocery list".getBytes()}, 8, 0);
System.out.println(new String(RedSecret.duressOpen("decoy-pass", blob, 8)));   // grocery list
```

### Shamir key cards
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```java
java.util.List<String> cards = RedSecret.splitPortKey("pw-2026", null, 3, 5, "cards");
RedSecret.restoreFromCards(cards.subList(0, 3), "new-password", "new-port");
```

### Recovery
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```java
RedSecret.createPort("vault-port", "pw-2026", hex -> System.out.println("RECOVERY KEY: " + hex));
byte[] master = RedSecret.unlockPortWithRecoveryKey("vault-port", System.getenv("RECOVERY_KEY"));
```

### Forward-secure ratchet

```java
byte[] master = new byte[32], salt = new byte[16];
new java.security.SecureRandom().nextBytes(master);
new java.security.SecureRandom().nextBytes(salt);
try (Ratchet tx = new Ratchet(master, salt); Ratchet rx = new Ratchet(master, salt)) {
    byte[] frame = tx.seal("frame 0".getBytes());
    System.out.println(new String(rx.open(frame)));
}
```

### Re-render a red-X image
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```java
RedSecret.rerender("secret.png", "secret-v2.png", java.util.Map.of("module", 6, "chromatic", true));
```

### Split and join across images
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```java
RedSecret.splitImages("photos.Red_SecretXAI", "package", 4, 6, "fountain");
RedSecret.joinImages("photos-joined.Red_SecretXAI", "package");
```

### Progress and cancel

```java
java.util.concurrent.atomic.AtomicBoolean stop = new java.util.concurrent.atomic.AtomicBoolean();
try {
    RedSecret.encryptFolder("big", "pw-2026", "big.Red_SecretXAI", "port", null, () -> true,
            RedSecret.ARCH_COMPRESS,
            (done, total) -> { if (done > 3_000_000) stop.set(true); },   // or a Cancel button
            stop);
} catch (RedXAIException e) {
    System.out.println("cancelled: " + e.getMessage());               // nothing left behind
}
```

### Error handling

```java
String token = RedSecret.encryptText("hi", "right", "password", null, null);
try { RedSecret.decryptText(token, "wrong"); }
catch (WrongPasswordException e) { System.out.println("wrong password"); }
try { RedSecret.encryptFile("notes.txt", "pw-2026", "password", null, null, false); }
catch (FileExistsRedXAIException e) { System.out.println("output exists; pass overwrite=true"); }
catch (RedXAIException e) { System.out.println("other: " + e.getMessage()); }
```

### Hardware token

```java
RedSecret.HwToken hw = RedSecret.hwTokenEx();
System.out.println(RedSecret.hwProviderName() + (hw.weak() ? " (machine-id fallback)" : " (sealed provider)"));
```

### Archive preview

```java
var preview = RedSecret.archivePreview("photos.Red_SecretXAI", "pw-2026", null);
preview.entries().forEach(e -> System.out.println(e.path() + " " + e.size()));
```

## API reference

| Method | Returns | Description |
|---|---|---|
| `encryptText(text, password[, mode, portPath, onSetupPrompt])` | `String` | Seal text to an `RXAI2.` token |
| `decryptText(blobOrStr, password[, portPath, onSetupPrompt])` | `String` | Open a token |
| `encryptFile(path, password[, mode, portPath, onSetupPrompt, overwrite])` | `String` | Seal a file to `path.Red_SecretXAI` |
| `decryptFile(path, password[, outDir, mode, portPath, onSetupPrompt, overwrite])` | `String` | Restore into `outDir` |
| `encryptFolder(srcDir, password, outPath, mode, portPath, onSetup, flags, progress, cancel)` | `void` | Seal a folder tree |
| `decryptFolder(archivePath, password, destDir, portPath, onSetup, flags, progress, cancel)` | `void` | Safe extraction |
| `encryptDrive(deviceOrImage, password, outPath, portPath, onSetup, flags, progress, cancel)` | `void` | Seal an image or device |
| `decryptDrive(archivePath, password, destPath, portPath, onSetup, flags, confirmDeviceName, progress, cancel)` | `void` | Restore to an image or confirmed device |
| `hwTokenEx()` / `hwProviderName()` / `hwProviderStrength()` | `HwToken` / `String` / `int` | Hardware token |
| `defaultPortPath(base)` | `Path` | Default `.red-xai-port` location |
| `toImage` / `toBinary` / `rerender` | | Red-X carrier tools |
| `splitImages` / `joinImages` | | Multi-image packages |
| `duressSeal` / `duressOpen` | `byte[]` | Decoy containers |
| `splitPortKey` / `restoreFromCards` | | Shamir key cards |
| `createPort` / `unlockPortWithRecoveryKey` | | Recovery key |
| `new Ratchet(master, salt)` → `seal` / `open` / `close` | `byte[]` | Forward-secure ratchet |
| `archivePreview(archivePath, password, portPath)` | preview | List without extracting |

`progress` is `RedSecret.ProgressFn (long done, long total)`; `cancel` is an `AtomicBoolean`.
Flags: `ARCH_COMPRESS = 1`, `ARCH_ALLOW_SYMLINKS = 2`, `ARCH_ALLOW_SETUID = 4`, `ARCH_WRITE_DEVICE = 8`.

**Exceptions** (all extend `RedXAIException`): `WrongPasswordException`, `NotRedSecretException`, `FileExistsRedXAIException`, `UnsafeFilenameException`, `SetupDeclinedException`, `NativeLibraryException`.
