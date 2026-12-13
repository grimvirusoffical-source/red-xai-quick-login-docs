# red-xai-encrypt

Beginner-easy encryption from **Red-XAI LLC**. Contact: support@infected-nation.com

## Quickstart

```java
import com.redxai.encrypt.RedSecret;
// Default: uses .red-xai-port (first call prompts to create it)
String out = RedSecret.encryptFile("notes.txt", "password");
RedSecret.decryptFile(out, "password");
String blob = RedSecret.encryptText("hello", "password");
assert RedSecret.decryptText(blob, "password").equals("hello");

// Self-contained (no keymap port):
RedSecret.encryptFile("notes.txt", "password", "password", null, null, false);
```

Wrong password → `Wrong password or the file was changed`.

**Image form:** Python writes a red-X PNG `.Red_SecretXAI` by default. This Java package writes a binary container until v0.4. Opening a PNG raises a clear error asking for the Python package or v0.4.

Version 0.3.1 · Apache-2.0 · https://github.com/grimvirusoffical-source/Red-SecretsXAI

## Platform binaries

Bundled: Linux x86_64, Linux aarch64, Windows x86_64.
**Missing:** macOS (darwin-x86_64, darwin-arm64), Windows arm64.
