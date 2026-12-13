# Java quickstart (JDK 21+, `--enable-preview`)

```java
import com.redxai.encrypt.*;
import java.util.concurrent.atomic.AtomicBoolean;
String out = RedSecret.encryptFile("notes.txt", "my password", "port", null, () -> true, false);
RedSecret.decryptFile(out, "my password");
AtomicBoolean stop = new AtomicBoolean();
RedSecret.encryptFolder("photos", "my password", "photos.Red_SecretXAI", "port", null, () -> true, RedSecret.ARCH_COMPRESS, null, stop);
RedSecret.decryptFolder("photos.Red_SecretXAI", "my password", "restored", null, null, 0, null, null);
RedSecret.encryptDrive("disk.img", "my password", "disk.Red_SecretXAI", null, () -> true, RedSecret.ARCH_COMPRESS, null, null);
RedSecret.decryptDrive("disk.Red_SecretXAI", "my password", "disk-restored.img", null, null, 0, null, null, null);
```

Red-X PNG output, archive preview, decoy passwords and every other feature: see the full [guide](../api-java.md).

## Hardware lock

**Tip:** for the strongest hardware binding, use a TPM or OS-sealed provider (Keychain, DPAPI). The protected-file and machine-id providers tie the keymap to this machine; `RSX_WARN_HW_WEAK` and the provider strength call tell you which one is active. Keep your recovery key or key cards either way.
