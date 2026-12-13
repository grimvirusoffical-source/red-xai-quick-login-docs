# C# quickstart

```bash
dotnet add package RedXAI.Encrypt
```

```csharp
using RedXAI.Encrypt;
var outp = RedSecret.EncryptFile("notes.txt", "my password", onSetupPrompt: () => true);
RedSecret.DecryptFile(outp, "my password");

using var cts = new CancellationTokenSource();
RedSecret.EncryptFolder("photos", "my password", "photos.Red_SecretXAI", progress: (d, t) => Console.WriteLine(d), cancel: cts.Token);
RedSecret.DecryptFolder("photos.Red_SecretXAI", "my password", "restored");
RedSecret.EncryptDrive("disk.img", "my password", "disk.Red_SecretXAI");
RedSecret.DecryptDrive("disk.Red_SecretXAI", "my password", "disk-restored.img");
```

Red-X PNG output, archive preview, decoy passwords and every other feature: see the full [guide](../api-csharp.md).

## Hardware lock

**Tip:** for the strongest hardware binding, use a TPM or OS-sealed provider (Keychain, DPAPI). The protected-file and machine-id providers tie the keymap to this machine; `RSX_WARN_HW_WEAK` and the provider strength call tell you which one is active. Keep your recovery key or key cards either way.
