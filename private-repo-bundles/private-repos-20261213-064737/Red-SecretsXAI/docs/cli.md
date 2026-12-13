# Command line: `redsecrets`

The `redsecrets` command line puts every everyday Red-SecretsXAI job in your terminal: seal files, folders and drives, preview archives, convert between `.Red_SecretXAI` and red-X PNGs, and split a payload across several images.

```bash
python -m redsecretsxai --help        # from an install or a source checkout
python redsecrets.py --help           # same tool, straight from the repository root
```

**Tips**

- Commands that need a password prompt for it without echo. In scripts, pipe it on stdin: `echo "$PW" | python -m redsecretsxai decrypt-folder ...`.
- Port-mode commands use `./.red-xai-port` unless you pass `--port PATH`. Create a port with `init-port`, or let `encrypt-folder` create it on first use.
- Press **Ctrl-C** during a folder or drive job to cancel cleanly; temporary output is removed.

## Commands at a glance

| Command | What it does |
|---|---|
| `encrypt-file` | Seal any file to `*.Red_SecretXAI` (RSX3) |
| `decrypt-file` | Open a `.Red_SecretXAI` back to the original file |
| `encrypt-folder` | Seal a folder tree, app bundle or project (RSXA archive) |
| `decrypt-folder` | Safely extract an archive |
| `encrypt-drive` | Seal a block device or disk image |
| `decrypt-drive` | Restore a drive archive to an image file, or to a device with `--device` |
| `archive-preview` | List archive entries without extracting |
| `convert` | Switch between a `.Red_SecretXAI` blob and a red-X PNG |
| `split` | Split a blob into *k*-of-*n* red-X PNGs |
| `join` | Rebuild a blob from red-X PNGs |
| `encode` / `decode` | Seal a short message straight into a red-X PNG, and read it back |
| `init-port` | Create or unlock a `.red-xai-port` keymap folder |
| `hw-token` | Print this machine's 32-byte hardware token (hex) |
| `session` | Open and close a session (smoke test) |

## Files

```bash
python -m redsecretsxai encrypt-file -i report.pdf                  # -> report.pdf.Red_SecretXAI
python -m redsecretsxai decrypt-file -i report.pdf.Red_SecretXAI -o report.pdf
```

| Option | Meaning |
|---|---|
| `-i, --input` | File to seal or open |
| `-o, --output` | Output path (default `INPUT.Red_SecretXAI`) |
| `-p, --password` | Password (prompted when omitted) |
| `--port PORT` | `.red-xai-port` location |
| `--legacy-rsx1`, `--iters N` | Write the classic RSX1 format with N PBKDF2 iterations (default 1,000,000) |

## Folders, apps and projects

```bash
python -m redsecretsxai encrypt-folder my-repo -o my-repo.Red_SecretXAI
python -m redsecretsxai archive-preview my-repo.Red_SecretXAI
python -m redsecretsxai decrypt-folder my-repo.Red_SecretXAI -d restored/
python -m redsecretsxai convert my-repo.Red_SecretXAI my-repo.png         # turn the archive into a red-X PNG
```

`archive-preview` prints one line per entry (`path`, type, size, mode) and a summary:

```
src	1	0	493
src/main.py	0	12	420
# ok entries=2 files=1 bytes=12
```

| Option | Meaning |
|---|---|
| `-o, --output` | Archive path (default `<folder>.Red_SecretXAI`) |
| `-d, --dest` | Destination folder for `decrypt-folder` |
| `--port PORT` | `.red-xai-port` location |
| `-q, --quiet` | No progress bar |

## Drives and disk images

```bash
python -m redsecretsxai encrypt-drive /dev/sdb -o usb-backup.Red_SecretXAI
python -m redsecretsxai decrypt-drive usb-backup.Red_SecretXAI -o usb-backup.img
python -m redsecretsxai decrypt-drive usb-backup.Red_SecretXAI -o /dev/sdb --device   # asks you to type the device path
```

**Tip:** reading a raw device usually needs administrator rights (`sudo`). Restoring onto a device asks you to type its path as a confirmation.

## Red-X images

```bash
python -m redsecretsxai convert my-repo.Red_SecretXAI my-repo.png          # blob -> red-X PNG
python -m redsecretsxai convert my-repo.png my-repo-again.Red_SecretXAI    # PNG -> blob
python -m redsecretsxai split --k 4 --n 6 --scheme 1 my-repo.Red_SecretXAI parts/
python -m redsecretsxai join my-repo-joined.Red_SecretXAI parts/*.png
```

| Option | Meaning |
|---|---|
| `convert --fmt auto\|png\|bin` | Force the output type (default: detect) |
| `split --k K --n N` | Need *K* images to rebuild, write *N* |
| `split --scheme 0\|1` | `0` plain split (*n* = *k*), `1` fountain coding with spare images |

## Messages as images

```bash
python -m redsecretsxai encode -m "meet at 9" -o note.png      # prompts for the password
python -m redsecretsxai decode -i note.png
```

`encode` also takes `--module` (glyph size in px) and `--noise`.

## Ports and hardware

```bash
python -m redsecretsxai init-port --path /media/usb/.red-xai-port
python -m redsecretsxai hw-token
```

`init-port` options: `--path`, `-p/--password`, `-y/--yes` (accept the setup prompt), `--iters`.

## Exit codes

`0` success, non-zero on any failure with a one-line message on stderr. The bundled `rsx-recover` decoder uses: `0` ok, `1` usage, `2` wrong password or tampered data, `3` format, downgrade or limits, `4` I/O or target exists, `5` other.
