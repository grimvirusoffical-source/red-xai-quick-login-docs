# RedXAI.Encrypt

Beginner-easy encryption from **Red-XAI LLC**. Contact: support@infected-nation.com

## Quickstart

```csharp
using RedXAI.Encrypt;
// Default: uses .red-xai-port (first call prompts to create it)
var outPath = RedSecret.EncryptFile("notes.txt", "password");
RedSecret.DecryptFile(outPath, "password");
var blob = RedSecret.EncryptText("hello", "password");
Debug.Assert(RedSecret.DecryptText(blob, "password") == "hello");

// Self-contained (no keymap port):
RedSecret.EncryptFile("notes.txt", "password", mode: "password");
```

Wrong password → `Wrong password or the file was changed`.

**Image form:** Python writes a red-X PNG `.Red_SecretXAI` by default. This C# package writes a binary container until v0.4. Opening a PNG raises a clear error asking for the Python package or v0.4.

Version 0.3.1 · Apache-2.0 · https://github.com/grimvirusoffical-source/Red-SecretsXAI

## Platform binaries

Bundled: Linux x86_64, Linux aarch64, Windows x86_64.
**Missing:** macOS (darwin-x86_64, darwin-arm64), Windows arm64.
