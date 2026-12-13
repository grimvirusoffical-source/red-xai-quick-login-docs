# red-xai-encrypt

Beginner-easy encryption from **Red-XAI LLC**. Contact: support@infected-nation.com

## Quickstart

```js
const { encryptFile, decryptFile, encryptText, decryptText } = require('red-xai-encrypt');
// Default: uses .red-xai-port (first call prompts to create it)
const out = encryptFile('notes.txt', 'password'); // → notes.txt.Red_SecretXAI
decryptFile(out, 'password');
const blob = encryptText('hello', 'password');
console.assert(decryptText(blob, 'password') === 'hello');

// Self-contained (no keymap port):
encryptFile('notes.txt', 'password', { mode: 'password' });
```

Wrong password → `Wrong password or the file was changed`.

**Image form:** Python writes a red-X PNG `.Red_SecretXAI` by default. This JS package writes a binary container until v0.4 (C++ image layer). Opening a PNG `.Red_SecretXAI` here raises a clear error asking for the Python package or v0.4.

If npm blocks install scripts, run `npm install-scripts approve koffi` once.

Version 0.3.1 · Apache-2.0 · https://github.com/grimvirusoffical-source/Red-SecretsXAI

## Platform binaries

Bundled: Linux x86_64, Linux aarch64, Windows x86_64.
**Missing:** macOS (darwin-x86_64, darwin-arm64), Windows arm64.
