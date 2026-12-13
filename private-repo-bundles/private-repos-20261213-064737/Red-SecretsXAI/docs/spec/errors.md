# Error codes

Every core call returns `RSX_OK` (0) or a negative code. The SDKs map these codes to typed errors in each language.

| Code | Value | Meaning | Typical cause |
|---|---:|---|---|
| `RSX_OK` | 0 | Success | |
| `RSX_E_AUTH` | -1 | Authentication failed | Wrong password, wrong key cards, or data that was changed |
| `RSX_E_FORMAT` | -2 | Malformed or unsupported data | Not a Red-SecretsXAI container, unknown version, band label that does not match the size, replayed or skipped ratchet message |
| `RSX_E_PARAM` | -3 | Bad argument | Null pointer with a length, oversized associated data, two decoy passwords on one slot |
| `RSX_E_NOMEM` | -4 | Out of memory | |
| `RSX_E_IO` | -5 | I/O error | Missing file or folder, unwritable destination, stale temporary file |
| `RSX_E_RANGE` | -6 | Out of range | Argon2 cost above the accepted limit, fewer than *k* key cards |
| `RSX_E_RNG` | -7 | Random number generator failure | |
| `RSX_E_LIMIT` | -8 | Resource limit | Blob or chunk count above the format maximum |
| `RSX_E_CANCELLED` | -9 | Cancelled by the caller | Cancel flag, event, signal or token set during a job |
| `RSX_E_MISMATCH` | -10 | Backup holds a different key | Verifying a backup that belongs to another keymap |
| `RSX_E_ECC` | -11 | Uncorrectable carrier damage | Reserved for the image layer |
| `RSX_E_EXISTS` | -12 | Output already exists | The target is never replaced; choose another path or opt in to overwrite |
| `RSX_E_DOWNGRADE` | -13 | Required capability missing | A caller required padding (or another capability) the container lacks |
| `RSX_E_HW` | -14 | Hardware token needed | Opening a hardware-bound keymap without this machine's token |
| `RSX_E_INTERNAL` | -99 | Internal error | |

## Warnings

Session calls also report warning bits alongside success:

| Warning | Meaning |
|---|---|
| `RSX_WARN_ROLLBACK` | The keymap's generation is older than the recorded one |
| `RSX_WARN_NO_GEN_RECORD` | No generation record yet (first open) |
| `RSX_WARN_GEN_RECORD_BAD` | The generation record failed its check |
| `RSX_WARN_LEGACY_KEYMAP` | An older keymap version; it is upgraded on the next write |
| `RSX_WARN_NO_PIN` | No host pin file yet (first pinned open) |
| `RSX_WARN_HW_BOUND` | The keymap is hardware-bound |
| `RSX_WARN_HW_WEAK` | The hardware token came from the machine-id fallback |
| `RSX_WARN_HW_BINDING_ONLY` | The hardware token came from a protected user file |
| `RSX_WARN_NO_DUMP_GUARD` | Core-dump protection could not be enabled |

## Typed errors by language

| Situation | Python (`redxai`) | JavaScript | C# | Java | C++ |
|---|---|---|---|---|---|
| Wrong password or tampered data | `WrongPasswordError` | `WrongPasswordError` | `WrongPasswordException` | `WrongPasswordException` | `WrongPasswordError` |
| Not a Red-SecretsXAI payload | `NotRedSecretError` | `NotRedSecretError` | `NotRedSecretException` | `NotRedSecretException` | `NotRedSecretError` |
| Output exists | `FileExistsRedXAIError` | `FileExistsRedXAIError` | `OutputExistsException` | `FileExistsRedXAIException` | `FileExistsError` |
| Unsafe stored file name | `UnsafeFilenameError` | `UnsafeFilenameError` | `UnsafeNameException` | `UnsafeFilenameException` | `UnsafeFilenameError` |
| Port setup declined | `SetupDeclinedError` | `SetupDeclinedError` | `SetupDeclinedException` | `SetupDeclinedException` | `SetupDeclinedError` |
| Native library missing | `NativeLibraryError` | `NativeLibraryError` | `NativeLibraryException` | `NativeLibraryException` | `NativeLibraryError` |
| Anything else | `RedXAIError` | `RedXAIError` | `RedXAIException` | `RedXAIException` | `redxai::Error` |

The low-level Python binding raises one class per code: `AuthError`, `FormatError`, `ParamError`, `NomemError`, `IoError`, `RangeError`, `RngError`, `LimitError`, `CancelledError`, `MismatchError`, `ExistsError`, `DowngradeError`, `HwError` and `InternalError`, each with a `.code`.

## `rsx-recover` exit codes

| Exit | Meaning |
|---:|---|
| 0 | Success |
| 1 | Usage error |
| 2 | Wrong password or tampered data |
| 3 | Format, downgrade or limit error |
| 4 | I/O error or target exists |
| 5 | Other error |
