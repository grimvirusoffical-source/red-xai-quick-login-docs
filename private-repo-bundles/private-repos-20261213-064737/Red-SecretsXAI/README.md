<p align="center"><img src="assets/red_x_128.png" alt="Red-SecretsXAI red-X logo" width="120"></p>

<h1 align="center">Red-SecretsXAI</h1>

<p align="center"><b>Encrypt anything. Ship it as art.</b><br>
Text, files, folders, apps, zips and whole drives, sealed by a from-scratch C++ crypto core and delivered as a self-healing red-X image.</p>

<p align="center">
Python · C++ · C# · Java · JavaScript &nbsp;|&nbsp; Core ABI 2.11 &nbsp;|&nbsp; Apache-2.0 &nbsp;|&nbsp; by Red-XAI LLC
</p>

---

## Why Red-SecretsXAI

- **Modern crypto, end to end.** Argon2id turns your password into a key. ChaCha20-Poly1305 seals every byte. HKDF-SHA256 gives every chunk, slot and layer its own key.
- **One core, five languages.** `librsx` is a from-scratch C++ engine behind a stable C ABI. Python, C++, C#, Java and JavaScript all call the same code, so a file sealed in one language opens in any other.
- **Seal everything.** Text, single files, folders, macOS `.app` bundles, installers, zips, disk images and whole drives, all streamed in 64 KiB authenticated chunks with live progress and instant cancel.
- **Red-X images.** Ciphertext becomes a PNG of red-X micro-digit art, protected by Reed–Solomon error correction that heals scratches and missing patches by itself.
- **Decoy passwords.** One container, several passwords, each opening its own payload. Unused slots look like random data.
- **Shamir key cards.** Split your master key into printable red-X cards. Any *k* of *n* rebuild it.
- **Forward-secure ratchet.** Every message in a series gets a fresh key, and old keys are wiped as you go.
- **Hardware binding.** Lock a keymap to one machine through TPM 2.0, macOS Keychain, Windows DPAPI or a protected token file.
- **Size bands.** Payloads are padded into fixed bands, so a file's size reveals only its band.
- **Recovery built in.** A 256-bit recovery key, a read-only recovery decoder, keymap generations with rollback detection, and an optional tripwire.
- **Fast.** On an 8 vCPU box the AVX2 ChaCha20 path runs at **1,705 MB/s** and the full AEAD at **901 MB/s**. Default Argon2id (t=3, 256 MiB, 4 lanes) unlocks in **0.46 s**.

## Install

```bash
pip install red-xai-encrypt            # Python 3.10+   (import redxai, redsecretsxai)
npm install red-xai-encrypt            # Node 18+
dotnet add package RedXAI.Encrypt      # .NET 8
```

```xml
<!-- Java 21 (Maven) -->
<dependency>
  <groupId>com.redxai</groupId>
  <artifactId>red-xai-encrypt</artifactId>
  <version>0.3.1</version>
</dependency>
```

```cmake
# C++17 (CMake package red-xai-encrypt; vcpkg port in ports/red-xai-encrypt)
find_package(red-xai-encrypt REQUIRED)
target_link_libraries(app PRIVATE RedXAI::red-xai-encrypt)
```

Prebuilt native libraries ship for Linux x86_64, Linux aarch64 and Windows x86_64. On other platforms, build `librsx` in one step:

```bash
cmake -B core/build -G Ninja -DCMAKE_CXX_COMPILER=clang++ -DRSX_SANITIZE=OFF -DRSX_SHARED=ON
cmake --build core/build
```

**Requirements and tips**

- **Java:** JDK 21 with `--enable-preview` (the binding uses the Foreign Function & Memory API).
- **npm:** if your npm blocks install scripts, run `npm install-scripts approve koffi` once.
- **Recovery key:** when a port is created you get a 256-bit recovery key exactly once. Print it or store it offline.

## Quickstart (five lines each)

**Python**
```python
from redxai import encrypt_file, decrypt_file
import os; os.makedirs("restored", exist_ok=True)
out = encrypt_file("notes.txt", "correct horse battery staple", mode="password")
print("sealed:", out)                                     # notes.txt.Red_SecretXAI (a red-X PNG)
print("restored:", decrypt_file(out, "correct horse battery staple", out_dir="restored"))
```

**JavaScript**
```js
const R = require('red-xai-encrypt');
const fs = require('fs'); fs.mkdirSync('restored', { recursive: true });
const out = R.encryptFile('notes.txt', 'correct horse battery staple', { mode: 'password' });
console.log('sealed:', out);
console.log('restored:', R.decryptFile(out, 'correct horse battery staple', { outDir: 'restored' }));
```

**C#**
```csharp
using RedXAI.Encrypt;
Directory.CreateDirectory("restored");
var outPath = RedSecret.EncryptFile("notes.txt", "correct horse battery staple", mode: "password");
Console.WriteLine("sealed: " + outPath);
Console.WriteLine("restored: " + RedSecret.DecryptFile(outPath, "correct horse battery staple", outDir: "restored"));
```

**Java**
```java
import com.redxai.encrypt.RedSecret;
java.nio.file.Files.createDirectories(java.nio.file.Path.of("restored"));
String out = RedSecret.encryptFile("notes.txt", "correct horse battery staple", "password", null, null, false);
System.out.println("sealed: " + out);
System.out.println("restored: " + RedSecret.decryptFile(out, "correct horse battery staple", "restored", null, null, null, false));
```

**C++**
```cpp
#include <redxai/encrypt.hpp>
#include <filesystem>
#include <iostream>
int main() { std::filesystem::create_directories("restored");
  auto out = redxai::encrypt_file("notes.txt", "correct horse battery staple", redxai::Mode::Password);
  std::cout << redxai::decrypt_file(out, "correct horse battery staple", "restored") << "\n"; }
```

## Seal more than files

```python
from redxai import encrypt_text, decrypt_text, encrypt_folder, decrypt_folder, encrypt_drive, decrypt_drive

token = encrypt_text("launch code: 0000", "pw", mode="password")       # one-line RXAI2.… token
encrypt_folder("my-repo", "pw", "my-repo.Red_SecretXAI", on_setup_prompt=lambda: True)
encrypt_folder("MyApp.app", "pw", "MyApp.Red_SecretXAI")                 # apps are folders
encrypt_drive("disk.img", "pw", "disk.Red_SecretXAI")                    # images or block devices
```

Every language guide has a copy-paste example for every feature:
[Python](docs/api-python.md) · [C++](docs/api-cpp.md) · [C#](docs/api-csharp.md) · [Java](docs/api-java.md) · [JavaScript](docs/api-js.md)

## Two ways to hold your key

| | **Password mode** | **Port mode** |
|---|---|---|
| What you keep | Just the password | A `.red-xai-port` folder (keymap) plus the password |
| Where the key lives | Inside the sealed file, wrapped by Argon2id | In the keymap on your offline port drive |
| Best for | Sharing a file or a message | Daily use, folders, drives, decoys, key cards, hardware binding |
| Extras | Self-contained, nothing to set up | Shamir key cards, keymap backups, generations, tripwire, hardware binding |

## How it works

```mermaid
flowchart LR
  A[Your data<br/>text · file · folder · app · drive] --> B[Archive<br/>RSXA: entries, metadata, compression]
  B --> C[Size band padding<br/>RSXC capability header]
  P[Password] --> K[Argon2id] --> M[Keymap KEK<br/>KXAI · optional hardware binding]
  M --> D[RSX3 stream<br/>ChaCha20-Poly1305 · 64 KiB chunks]
  C --> D
  D --> E[Optional outer layer<br/>RSXO ARX-Feistel]
  E --> F[.Red_SecretXAI]
  F --> G[Reed–Solomon ECC<br/>interleaving · fountain split]
  G --> H[Red-X carrier<br/>micro-digits · chaff · pyramid · chromatic parity]
  H --> I[PNG]
```

Decryption runs the same pipeline in reverse. Every chunk is authenticated before a single byte is released, output lands in a temporary file that is renamed into place only after the last chunk verifies, and nothing is ever overwritten by surprise.

Read the full tour in [docs/how-it-works.md](docs/how-it-works.md) and the format concepts in [docs/spec/](docs/spec/index.md).

## The red-X carrier

The image layer turns opaque ciphertext into a PNG of keyed red-X art. Data rides in micro-digit glyphs, guarded by Reed–Solomon error correction with interleaving, so a scratched or partly erased image still decodes. Optional extras:

- **Chaff and zero-mean ghost digits** fill every cell with keyed decoy texture that the decoder cancels out.
- **Multi-scale pyramid** and **operator glyphs** add texture at several zoom levels.
- **Chromatic parity** check cells raise decode confidence.
- **Confidence map** steers error correction to the weakest modules first.
- **Re-render** gives a carrier a fresh look without the password and without decrypting.
- **Split and join** spread one payload across several images with fountain coding.
- **Capacity calculator** picks the smallest image for any payload. Verified sizes run from 383 B to 67,128,447 B.

The cryptography protects your data; the red-X image is how it travels.

## Security model

- Keys come from Argon2id, data is sealed with ChaCha20-Poly1305, and every chunk carries its own tag, counter and final-chunk flag, so tampering, truncation and reordering are all caught.
- Readers authenticate the format version and capabilities, so a file can never be silently downgraded.
- Keymaps carry an authenticated generation counter that detects rollback to an old copy.
- Buffers holding plaintext or keys are wiped on every error path.
- Open test vectors in `vectors/` let anyone check the primitives and formats byte for byte.

Community review is welcome. Report findings privately to **support@infected-nation.com**; see [SECURITY.md](SECURITY.md).

## FAQ (short version)

**I forgot my password.** Rebuild your keymap from any *k* red-X key cards and set a new password, or unlock a classic port with its 256-bit recovery key.
**Can a JPEG or a screenshot carry a red-X?** Use PNG files end to end; the carrier is designed for lossless PNG.
**Can I mix languages?** Yes. All five SDKs share one core and one file format.

More in [docs/faq.md](docs/faq.md).

## Documentation

| Guide | What's inside |
|---|---|
| [Getting started](docs/getting-started.md) | Install, first seal, password vs port mode |
| [Feature tour](docs/features.md) | Every capability, with highlights |
| [Python](docs/api-python.md) · [C++](docs/api-cpp.md) · [C#](docs/api-csharp.md) · [Java](docs/api-java.md) · [JavaScript](docs/api-js.md) | Full language guides and API reference |
| [CLI](docs/cli.md) | The `redsecrets` command line |
| [How it works](docs/how-it-works.md) | Crypto and image pipelines in depth |
| [Specification](docs/spec/index.md) | The Red-SecretsXAI encoding language, concept by concept |
| [Cookbook](docs/cookbook.md) | Protect a repo, back up a drive, share secrets as images |
| [FAQ](docs/faq.md) | Answers to common questions |
| [Security](docs/security.md) | Security model and responsible disclosure |

## Links

- **Red-XAI LLC**, owner of Red-SecretsXAI. Contact: support@infected-nation.com
- **GitHub**: [grimvirusoffical-source](https://github.com/grimvirusoffical-source) (other projects)
- **YouTube: GRIM-VIRUS** (music): [youtube.com/@GRIM-VIRUS](https://www.youtube.com/@GRIM-VIRUS)
- **YouTube: MainDirectory** (dev projects): [youtube.com/@MainDirectory](https://www.youtube.com/@MainDirectory)
- **YouTube: LumiAIInfected**: [youtube.com/@LumiAIInfected](https://www.youtube.com/@LumiAIInfected)

## License and legal

Apache-2.0, copyright 2026 Red-XAI LLC. See [LICENSE](LICENSE), [NOTICE](NOTICE), [TERMS-OF-SERVICE.md](TERMS-OF-SERVICE.md) and [USER-AGREEMENT.md](USER-AGREEMENT.md). Red-SecretsXAI, Red-XAI and the red-X logo are trademarks of Red-XAI LLC. Encryption software may be subject to export controls; you are responsible for complying with the laws that apply to you.
