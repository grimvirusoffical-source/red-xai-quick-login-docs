# JavaScript quickstart

```bash
npm install red-xai-encrypt
```

```js
const R = require('red-xai-encrypt');
const out = R.encryptFile('notes.txt', 'my password', { onSetupPrompt: () => true });
R.decryptFile(out, 'my password');

const ac = new AbortController();
R.encryptFolder('photos', 'my password', 'photos.Red_SecretXAI', { progress: (d, t) => console.log(d, t), signal: ac.signal });
R.decryptFolder('photos.Red_SecretXAI', 'my password', 'restored');
R.encryptDrive('disk.img', 'my password', 'disk.Red_SecretXAI');
R.decryptDrive('disk.Red_SecretXAI', 'my password', 'disk-restored.img');
```

Red-X PNG output, archive preview, decoy passwords and every other feature: see the full [guide](../api-js.md).

## Hardware lock

**Tip:** for the strongest hardware binding, use a TPM or OS-sealed provider (Keychain, DPAPI). The protected-file and machine-id providers tie the keymap to this machine; `RSX_WARN_HW_WEAK` and the provider strength call tell you which one is active. Keep your recovery key or key cards either way.
