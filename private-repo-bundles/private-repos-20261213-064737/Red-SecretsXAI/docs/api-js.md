# JavaScript (Node.js) guide

`red-xai-encrypt` brings the full Red-SecretsXAI core to Node.js through a prebuilt native library. Files you seal here open in Python, C++, C# and Java, and the other way round.

## Install

```bash
npm install red-xai-encrypt
```

**Requirements:** Node.js 18 or newer. Prebuilt `librsx` binaries ship for Linux x86_64, Linux aarch64 and Windows x86_64.
**Tip:** if your npm blocks install scripts, run `npm install-scripts approve koffi` once.

## Quickstart

```js
const R = require('red-xai-encrypt');
const fs = require('fs'); fs.mkdirSync('restored', { recursive: true });
const out = R.encryptFile('notes.txt', 'correct horse battery staple', { mode: 'password' });
console.log('sealed:', out);
console.log('restored:', R.decryptFile(out, 'correct horse battery staple', { outDir: 'restored' }));
```

## Password mode and port mode

- `mode: 'password'`: self-contained; the keymap travels inside the sealed file, wrapped by Argon2id.
- `mode: 'port'` (default): the key lives in a `.red-xai-port` folder. Use `portPath` to pick the location and `onSetupPrompt: () => true` to create it on first use. Folders, drives and the advanced features build on the port.

## Feature examples

### Text

```js
const R = require('red-xai-encrypt');
const token = R.encryptText('launch code: 0000', 'pw-2026', { mode: 'password' });
console.log(token.slice(0, 6));                 // RXAI2.
console.log(R.decryptText(token, 'pw-2026'));   // launch code: 0000
```

### Files

```js
const R = require('red-xai-encrypt');
const fs = require('fs');
const sealed = R.encryptFile('notes.txt', 'pw-2026', { mode: 'password', overwrite: true });
fs.mkdirSync('restored', { recursive: true });
console.log(R.decryptFile(sealed, 'pw-2026', { outDir: 'restored', overwrite: true }));
```

### Folders

```js
const R = require('red-xai-encrypt');
const fs = require('fs');
R.encryptFolder('photos', 'pw-2026', 'photos.Red_SecretXAI', { onSetupPrompt: () => true });
fs.mkdirSync('photos-restored', { recursive: true });
R.decryptFolder('photos.Red_SecretXAI', 'pw-2026', 'photos-restored');
```

### Drives and disk images

```js
const R = require('red-xai-encrypt');
R.encryptDrive('disk.img', 'pw-2026', 'disk.Red_SecretXAI');            // or '/dev/sdb'
R.decryptDrive('disk.Red_SecretXAI', 'pw-2026', 'disk-restored.img');
// Straight onto a device: confirm the exact path and set the write-device flag.
// R.decryptDrive('disk.Red_SecretXAI', 'pw-2026', '/dev/sdb', { flags: 8, confirmDeviceName: '/dev/sdb' });
```

### Apps, installers and zips

```js
const R = require('red-xai-encrypt');
R.encryptFolder('MyApp.app', 'pw-2026', 'MyApp.Red_SecretXAI');               // app bundle = folder
R.encryptFile('release.zip', 'pw-2026', { mode: 'password', output: 'binary' }); // zip/exe/apk = file
```

### Red-X image output
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```js
const R = require('red-xai-encrypt');
R.encryptFile('notes.txt', 'pw-2026', { mode: 'password', output: 'image' });   // red-X PNG
R.encryptFolder('photos', 'pw-2026', 'photos.png', { output: 'image' });
R.toImage('photos.Red_SecretXAI', 'photos-art.png');        // any sealed file -> PNG
R.toBinary('photos-art.png', 'photos-again.Red_SecretXAI');
```

### Decoy (duress) passwords

```js
const R = require('red-xai-encrypt');
const blob = R.duressSeal(['real-pass', 'decoy-pass'],
                          [Buffer.from('the real plans'), Buffer.from('grocery list')],
                          { slots: 8, band: 0 });
console.log(R.duressOpen('decoy-pass', blob, { slots: 8 }).toString());   // grocery list
console.log(R.duressOpen('real-pass', blob, { slots: 8 }).toString());    // the real plans
```

### Shamir key cards
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```js
const R = require('red-xai-encrypt');
const cards = R.splitPortKey('pw-2026', { k: 3, n: 5, outDir: 'cards' });   // 5 red-X cards
R.restoreFromCards(cards.slice(0, 3), 'new-password', { portPath: 'new-port' });
```

### Recovery
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```js
const R = require('red-xai-encrypt');
R.createPort('vault-port', 'pw-2026', { onBackupPrompt: (hex) => console.log('RECOVERY KEY:', hex) });
const master = R.unlockPort('vault-port', { recoveryKey: process.env.RECOVERY_KEY });
```

### Forward-secure ratchet

```js
const R = require('red-xai-encrypt');
const crypto = require('crypto');
const master = crypto.randomBytes(32), salt = crypto.randomBytes(16);
const tx = new R.Ratchet(master, salt), rx = new R.Ratchet(master, salt);
const frames = [0, 1, 2].map((i) => tx.seal(Buffer.from(`frame ${i}`)));
console.log(frames.map((f) => rx.open(f).toString()));
tx.close(); rx.close();
```

### Re-render a red-X image
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```js
const R = require('red-xai-encrypt');
R.rerender('secret.png', 'secret-v2.png', { module: 6, chromatic: true, pyramid: true });
```

### Split and join across images
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```js
const R = require('red-xai-encrypt');
R.splitImages('photos.Red_SecretXAI', 'package', { k: 4, n: 6, scheme: 'fountain' });
R.joinImages('photos-joined.Red_SecretXAI', 'package');   // any 5 of the 6 images
```

### Progress and cancel

```js
const R = require('red-xai-encrypt');
const ac = new AbortController();
try {
  R.encryptFolder('big', 'pw-2026', 'big.Red_SecretXAI', {
    progress: (done, total) => {
      process.stdout.write(`\r${done} bytes`);
      if (done > 5_000_000) ac.abort();          // or abort from a Cancel button
    },
    signal: ac.signal,
  });
} catch (e) {
  console.log('\ncancelled cleanly:', e.message);  // no partial output is left behind
}
```

### Error handling

```js
const R = require('red-xai-encrypt');
const token = R.encryptText('hi', 'right', { mode: 'password' });
try { R.decryptText(token, 'wrong'); }
catch (e) { if (e instanceof R.WrongPasswordError) console.log('wrong password'); }
try { R.decryptText('hello world', 'right'); }
catch (e) { if (e instanceof R.NotRedSecretError) console.log('not a Red-SecretsXAI payload'); }
try { R.encryptFile('notes.txt', 'right', { mode: 'password' }); R.encryptFile('notes.txt', 'right', { mode: 'password' }); }
catch (e) { if (e instanceof R.FileExistsRedXAIError) console.log('pass overwrite: true'); }
```

### Hardware-bound keymap

```js
const R = require('red-xai-encrypt');
const { token, flags, weak } = R.hwTokenEx();
console.log(R.hwProviderName(), weak ? '(machine-id fallback)' : '(sealed provider)');
```

### Archive preview

```js
const R = require('red-xai-encrypt');
const { entries, summary } = R.archivePreview('photos.Red_SecretXAI', 'pw-2026');
for (const e of entries) console.log(e.path, e.size);
console.log(summary.files, 'files');
```

## API reference

| Function | Returns | Description |
|---|---|---|
| `encryptText(text, password, opts?)` | `string` | Seal text into a one-line `RXAI2.` token |
| `decryptText(blobOrStr, password, opts?)` | `string` | Open a token |
| `encryptFile(path, password, opts?)` | `string` path | Seal a file to `path.Red_SecretXAI` |
| `decryptFile(path, password, opts?)` | `string` path | Restore into `opts.outDir` |
| `encryptFolder(srcDir, password, outPath, opts?)` | | Seal a folder tree (RSXA) |
| `decryptFolder(archivePath, password, destDir, opts?)` | | Safe extraction into an existing folder |
| `encryptDrive(deviceOrImage, password, outPath, opts?)` | | Seal a disk image or block device |
| `decryptDrive(archivePath, password, destPath, opts?)` | | Restore to an image or a confirmed device |
| `toImage(src, png)` / `toBinary(png, dst)` / `rerender(pngIn, pngOut, opts?)` | | Red-X carrier tools |
| `splitImages(blobPath, outDir, { k, n, scheme })` / `joinImages(outPath, dirOrFiles)` | | Multi-image packages |
| `duressSeal(passwords, payloads, { slots, band })` / `duressOpen(password, blob, { slots })` | `Buffer` | Decoy containers |
| `splitPortKey(password, { k, n, outDir, portPath })` / `restoreFromCards(cards, newPassword, { portPath })` | | Shamir key cards |
| `createPort(path, password, { onBackupPrompt })` / `unlockPort(path, { password, recoveryKey })` | | Recovery key |
| `new Ratchet(master32, salt16)` → `.seal(buf)` `.open(buf)` `.close()` | | Forward-secure ratchet |
| `archivePreview(archivePath, password, opts?)` | `{ entries, summary }` | List without extracting |
| `hwTokenEx()` / `hwProviderName()` | | Hardware token |
| `safeOutputName(name)` / `defaultPortPath(base?)` | `string` | Helpers |

**Options (`opts`)**: `mode` (`'port'` or `'password'`), `portPath`, `onSetupPrompt`, `overwrite`, `outDir`, `output` (`'image'` or `'binary'`), `flags` (`1` compress, `2` allow symlinks, `4` allow setuid, `8` write device), `progress(done, total)`, `signal` (an `AbortSignal`), `confirmDeviceName`.

**Errors** (all extend `RedXAIError`): `WrongPasswordError`, `NotRedSecretError`, `FileExistsRedXAIError`, `UnsafeFilenameError`, `SetupDeclinedError`, `NativeLibraryError`.

**Constants:** `FILE_EXT` (`.Red_SecretXAI`), `TEXT_PREFIX` (`RXAI2.`).
