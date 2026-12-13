#!/usr/bin/env python3
"""Red-SecretsXAI CLI: password + message/file <-> PNG or .Red_SecretXAI.

RSX3 file mode uses librsx sessions (.red-xai-port/session.kxai).
Image encode/decode still uses RSX1 seal via rsx_crypto (C open1 stub).
Requires rsx_crypto for legacy paths (fails hard if missing — no plaintext stub).
"""
from __future__ import annotations

import argparse
import getpass
import os
import sys

from redsecretsxai import rsx_crypto
from redsecretsxai import _image as rsx_image

FILE_ITERS = getattr(rsx_crypto, "FILE_ITERS", 1_000_000)
FILE_EXT = getattr(rsx_crypto, "FILE_EXT", ".Red_SecretXAI")


def _password_ba(args) -> bytearray:
    """Return password as bytearray (wiped by caller)."""
    if getattr(args, "password", None) is not None:
        return bytearray(args.password.encode("utf-8"))
    return bytearray(getpass.getpass("Password: ").encode("utf-8"))


def _wipe(ba: bytearray) -> None:
    try:
        from redsecretsxai._librsx import wipe_bytearray, available

        if available():
            wipe_bytearray(ba)
            return
    except Exception:
        pass
    for i in range(len(ba)):
        ba[i] = 0


def _try_native():
    try:
        from redsecretsxai import _librsx as n

        return n if n.available() else None
    except Exception:
        return None


def _port_path(args) -> str:
    p = getattr(args, "port", None) or os.environ.get("RSX_PORT_PATH")
    if p:
        return p
    return os.path.join(".", ".red-xai-port")


def _open_session(args, pw: bytearray):
    from redsecretsxai import rsx_keymap as km

    return km.open_session(_port_path(args), pw, use_cache=False)


def cmd_encode(args) -> int:
    pw = _password_ba(args)
    try:
        msg = args.message.encode("utf-8")
        # Image carrier still uses RSX1 whole-blob (librsx open1 stub)
        blob = rsx_crypto.seal(bytes(pw), msg)
        rsx_image.encode_image(blob, args.output, module=args.module, noise=args.noise)
        return 0
    finally:
        _wipe(pw)


def cmd_decode(args) -> int:
    pw = _password_ba(args)
    try:
        try:
            blob = rsx_image.decode_image(args.input)
            if blob[:4] == b"STUB":
                raise ValueError("rejected insecure STUB blob")
            if blob[:4] == b"RSX3":
                raise ValueError(
                    "PNG carries RSX3; use decrypt-file with --port (session), not decode"
                )
            plaintext = rsx_crypto.open_(bytes(pw), blob)
        except ValueError as e:
            print("error: %s" % e, file=sys.stderr)
            return 1
        try:
            sys.stdout.write(plaintext.decode("utf-8"))
        except UnicodeDecodeError:
            sys.stdout.buffer.write(plaintext)
        if not plaintext.endswith(b"\n"):
            sys.stdout.write("\n")
        return 0
    finally:
        _wipe(pw)


def cmd_encrypt_file(args) -> int:
    pw = _password_ba(args)
    native = _try_native()
    try:
        src = args.input
        if not os.path.isfile(src):
            print("error: not a file: %s" % src, file=sys.stderr)
            return 1
        out = args.output
        # Prefer RSX3 via librsx session unless --legacy-rsx1 or --iters (PBKDF2-only)
        if native and not getattr(args, "legacy_rsx1", False) and args.iters is None:
            try:
                from redsecretsxai import rsx_keymap as km

                km.ensure_session_keymap(_port_path(args), pw)
                sess = _open_session(args, pw)
            except Exception as e:
                print("error: session: %s" % e, file=sys.stderr)
                return 1
            try:
                path = native.encrypt_file(sess, src, out_path=out)
            except FileExistsError:
                print("error: output already exists (refusing to overwrite)", file=sys.stderr)
                return 1
            except native.LibrsxError as e:
                print("error: %s" % e, file=sys.stderr)
                return 1
            finally:
                sess.close()
            print("wrote %s (RSX3)" % path)
            return 0

        iters = args.iters if args.iters is not None else FILE_ITERS
        try:
            path = rsx_crypto.encrypt_file(bytes(pw), src, out, iters=iters)
        except FileExistsError:
            print("error: output already exists (refusing to overwrite)", file=sys.stderr)
            return 1
        except ValueError as e:
            print("error: %s" % e, file=sys.stderr)
            return 1
        print("wrote %s (RSX1)" % path)
        return 0
    finally:
        _wipe(pw)


def cmd_decrypt_file(args) -> int:
    pw = _password_ba(args)
    native = _try_native()
    try:
        src = args.input
        try:
            with open(src, "rb") as f:
                magic = f.read(4)
            if magic == b"STUB":
                raise ValueError("rejected insecure STUB blob")
            if magic == b"RSX3":
                if not native:
                    raise ValueError("RSX3 file needs librsx (build core/)")
                sess = _open_session(args, pw)
                try:
                    path = native.decrypt_file(sess, src, out_path=args.output)
                finally:
                    sess.close()
            else:
                path = rsx_crypto.decrypt_file(bytes(pw), src, out_path=args.output)
        except FileExistsError:
            print("error: output already exists (refusing to overwrite)", file=sys.stderr)
            return 1
        except Exception as e:
            # Map AuthError etc.
            print("error: %s" % e, file=sys.stderr)
            return 1
        print("wrote %s" % path)
        return 0
    finally:
        _wipe(pw)


def cmd_init_port(args) -> int:
    """First-time .red-xai-port setup (dialog / CLI prompt). See docs/spec/."""
    from redsecretsxai import rsx_keymap as km

    pw = _password_ba(args)
    port = args.path or None

    def backup(hx: str) -> None:
        print("Recovery key (hex) — back this up offline:", file=sys.stderr)
        print(hx, file=sys.stderr)

    prompt = (lambda: "accept") if args.yes else km.default_cli_setup_prompt
    try:
        kind, _key = km.get_map(
            port_path=port,
            password=bytes(pw),
            on_setup_prompt=prompt,
            on_backup_prompt=backup,
            mode="port",
            iters=args.iters,
            use_cache=False,
        )
        # Ensure librsx session.kxai exists for RSX3
        try:
            km.ensure_session_keymap(port or km.default_port_path(port), pw)
        except Exception as e:
            print("warning: session.kxai not created: %s" % e, file=sys.stderr)
    except km.SetupDeclined as e:
        print("cancelled: %s" % e, file=sys.stderr)
        return 1
    except (FileExistsError, ValueError, OSError) as e:
        print("error: %s" % e, file=sys.stderr)
        return 1
    finally:
        _wipe(pw)
    print("port ready: %s (%s)" % (km.default_port_path(port), kind))
    return 0


def cmd_session(args) -> int:
    """Open a session (smoke test / unlock keymap once)."""
    native = _try_native()
    if not native:
        print("error: librsx not available", file=sys.stderr)
        return 2
    pw = _password_ba(args)
    try:
        from redsecretsxai import rsx_keymap as km

        s = km.open_session(_port_path(args), pw, use_cache=False)
        print("session open: %s (abi %d)" % (s.path, native.abi_version()))
        s.close()
        return 0
    except Exception as e:
        print("error: %s" % e, file=sys.stderr)
        return 1
    finally:
        _wipe(pw)



def _progress_bar(done, total):
    import sys
    if total and total > 0:
        pct = min(100.0, 100.0 * done / total)
        width = 40
        n = int(width * pct / 100)
        bar = "#" * n + "-" * (width - n)
        sys.stderr.write(f"\r[{bar}] {pct:5.1f}%")
    else:
        sys.stderr.write(f"\r... {done} bytes")
    sys.stderr.flush()


def cmd_encrypt_folder(args) -> int:
    import threading, signal
    from redsecretsxai import _librsx as N
    cancel = threading.Event()
    def _sig(*_):
        cancel.set()
    old = signal.signal(signal.SIGINT, _sig)
    try:
        port = args.port or ".red-xai-port"
        km = os.path.join(port, "session.kxai")
        pw = getpass.getpass("Password: ").encode()
        sess = N.session_open(pw, km)
        try:
            out = args.output or (os.path.basename(os.path.abspath(args.src).rstrip("/")) + ".Red_SecretXAI")
            if args.image:
                # Python-only PNG path via easy API
                from redxai import encrypt_folder
                encrypt_folder(args.src, pw, out, port_path=port, on_setup_prompt=lambda: True,
                               progress=_progress_bar if not args.quiet else None, cancel=cancel,
                               output="image")
            else:
                N.encrypt_folder(sess, args.src, out, flags=N.RSX_ARCH_COMPRESS,
                                 progress=None if args.quiet else _progress_bar, cancel=cancel)
            if not args.quiet:
                import sys; sys.stderr.write("\n")
            print(out)
            return 0
        finally:
            sess.close()
    except N.CancelledError:
        print("Cancelled.", file=sys.stderr); return 130
    finally:
        signal.signal(signal.SIGINT, old)


def cmd_decrypt_folder(args) -> int:
    import threading, signal
    from redsecretsxai import _librsx as N
    cancel = threading.Event()
    def _sig(*_): cancel.set()
    old = signal.signal(signal.SIGINT, _sig)
    try:
        port = args.port or ".red-xai-port"
        km = os.path.join(port, "session.kxai")
        pw = getpass.getpass("Password: ").encode()
        sess = N.session_open(pw, km)
        try:
            dest = args.dest or "."
            os.makedirs(dest, exist_ok=True)
            N.decrypt_folder(sess, args.src, dest, flags=0,
                             progress=None if args.quiet else _progress_bar, cancel=cancel)
            if not args.quiet:
                import sys; sys.stderr.write("\n")
            print(dest)
            return 0
        finally:
            sess.close()
    except N.CancelledError:
        print("Cancelled.", file=sys.stderr); return 130
    finally:
        signal.signal(signal.SIGINT, old)


def cmd_encrypt_drive(args) -> int:
    import threading, signal
    from redsecretsxai import _librsx as N
    cancel = threading.Event()
    def _sig(*_): cancel.set()
    old = signal.signal(signal.SIGINT, _sig)
    try:
        port = args.port or ".red-xai-port"
        km = os.path.join(port, "session.kxai")
        pw = getpass.getpass("Password: ").encode()
        sess = N.session_open(pw, km)
        try:
            out = args.output or "drive.Red_SecretXAI"
            N.encrypt_drive(sess, args.src, out, flags=N.RSX_ARCH_COMPRESS,
                            progress=None if args.quiet else _progress_bar, cancel=cancel)
            if not args.quiet:
                import sys; sys.stderr.write("\n")
            print(out)
            return 0
        finally:
            sess.close()
    except N.CancelledError:
        print("Cancelled.", file=sys.stderr); return 130
    finally:
        signal.signal(signal.SIGINT, old)


def cmd_decrypt_drive(args) -> int:
    import threading, signal
    from redsecretsxai import _librsx as N
    cancel = threading.Event()
    def _sig(*_): cancel.set()
    old = signal.signal(signal.SIGINT, _sig)
    try:
        port = args.port or ".red-xai-port"
        km = os.path.join(port, "session.kxai")
        pw = getpass.getpass("Password: ").encode()
        flags = 0
        confirm = None
        if args.device:
            # Require typed confirmation matching the destination path
            typed = input("Type the device path to confirm overwrite of %s: " % args.dest).strip()
            if typed != args.dest:
                print("Confirmation did not match. Aborting.", file=sys.stderr)
                return 2
            flags = N.RSX_ARCH_WRITE_DEVICE
            confirm = args.dest
        sess = N.session_open(pw, km)
        try:
            N.decrypt_drive(sess, args.src, args.dest, flags=flags, confirm_device_name=confirm,
                            progress=None if args.quiet else _progress_bar, cancel=cancel)
            if not args.quiet:
                import sys; sys.stderr.write("\n")
            print(args.dest)
            return 0
        finally:
            sess.close()
    except N.CancelledError:
        print("Cancelled.", file=sys.stderr); return 130
    finally:
        signal.signal(signal.SIGINT, old)



def cmd_hw_token(args) -> int:
    from redsecretsxai import _librsx as N
    tok, fl = N.hw_token_ex()
    print(tok.hex())
    print("provider:", N.hw_provider_name() or "unknown", file=sys.stderr)
    print(N.hw_strength_note(), file=sys.stderr)
    return 0

def cmd_archive_preview(args) -> int:
    from redsecretsxai import _librsx as N
    import getpass
    port = args.port or ".red-xai-port"
    km = os.path.join(port, "session.kxai")
    pw = getpass.getpass("Password: ").encode()
    sess = N.session_open(pw, km)
    try:
        ents, diag = N.archive_preview(sess, args.src)
        for e in ents:
            if e.get("rejected"):
                print("REJECTED\t(unsafe path: extract would refuse it)")
                continue
            print("%s\t%s\t%d\t%d" % (e["path"], e["type"], e["size"], e["mode"]))
        print("# %s entries=%d files=%d bytes=%d" % (diag["message"], diag["entries"], diag["files"], diag["total_bytes"]))
        return 0
    finally:
        sess.close()

def cmd_convert(args) -> int:
    """PNG carrier <-> .Red_SecretXAI blob (opaque ciphertext only; never decrypts)."""
    from redsecretsxai import convert as cv
    out = cv.convert(args.src, args.dst, fmt="binary" if args.fmt == "bin" else args.fmt)
    print(out)
    return 0


def cmd_split(args) -> int:
    """Split a blob into n carrier PNGs, any k of which rebuild it (RXFC v1)."""
    from pathlib import Path
    from redsecretsxai import fountain_encode as fe
    if args.k < 1 or args.n < args.k:
        raise ValueError("need 1 <= k <= n")
    pngs = fe.encode_chunks(Path(args.blob).read_bytes(), args.k, args.n, args.scheme)
    for path in fe.write_package(Path(args.outdir), pngs):
        print(path)
    return 0


def cmd_join(args) -> int:
    """Reassemble a blob from carrier PNGs."""
    from pathlib import Path
    from redsecretsxai import fountain_encode as fe
    blob = fe.decode_and_reassemble([Path(x).read_bytes() for x in args.pngs])
    Path(args.out).write_bytes(blob)
    print(args.out)
    return 0


def _library_errors(fn):
    """Exit 1 on a library/IO error (usage errors exit 2 via argparse)."""
    def run(args):
        try:
            return fn(args)
        except (ValueError, OSError) as exc:
            print("error: %s" % exc, file=sys.stderr)
            return 1
    return run


def _friendly_error(e) -> str:
    from redsecretsxai import _librsx as N
    from redsecretsxai import rsx_keymap as km
    if isinstance(e, getattr(km, "RecoveryBackoff", ())):
        return "too many recovery attempts; " + str(e)
    if isinstance(e, getattr(N, "ExistsError", ())) or getattr(e, "code", None) == -12:
        return "output already exists and is never replaced; choose another path"
    if isinstance(e, getattr(N, "RangeError", ())) or getattr(e, "code", None) == -6:
        return "a size or parameter is out of the allowed range"
    if getattr(e, "code", None) == -2:
        return "not a Red-SecretXAI file (or it is damaged)"
    if getattr(e, "code", None) == -1:
        return "wrong password or the file was changed"
    return str(e)


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(prog="redsecrets", description="Red-SecretsXAI encode/decode")
    sub = ap.add_subparsers(dest="cmd", required=True)

    e = sub.add_parser("encode", help="seal message into a PNG of red X modules")
    e.add_argument("-p", "--password", default=None)
    e.add_argument("-m", "--message", required=True)
    e.add_argument("-o", "--output", required=True)
    e.add_argument("--noise", type=int, default=rsx_image.DEFAULT_NOISE)
    e.add_argument("--module", type=int, default=rsx_image.DEFAULT_MODULE)
    e.set_defaults(func=cmd_encode)

    d = sub.add_parser("decode", help="open a PNG back to the message")
    d.add_argument("-p", "--password", default=None)
    d.add_argument("-i", "--input", required=True)
    d.set_defaults(func=cmd_decode)

    ef = sub.add_parser("encrypt-file", help="seal any file to *.Red_SecretXAI (RSX3 default)")
    ef.add_argument("-i", "--input", required=True)
    ef.add_argument("-o", "--output", default=None, help="default: INPUT.Red_SecretXAI")
    ef.add_argument("-p", "--password", default=None)
    ef.add_argument("--port", default=None, help=".red-xai-port path for session.kxai")
    ef.add_argument("--legacy-rsx1", action="store_true", help="force RSX1 (no session)")
    ef.add_argument("--iters", type=int, default=None,
                    help="PBKDF2 iterations for --legacy-rsx1 (default %d)" % FILE_ITERS)
    ef.set_defaults(func=cmd_encrypt_file)

    df = sub.add_parser("decrypt-file", help="open a .Red_SecretXAI back to the original file")
    df.add_argument("-i", "--input", required=True)
    df.add_argument("-o", "--output", default=None)
    df.add_argument("-p", "--password", default=None)
    df.add_argument("--port", default=None, help=".red-xai-port path for RSX3 session")
    df.set_defaults(func=cmd_decrypt_file)

    ip = sub.add_parser("init-port", help="create or unlock .red-xai-port keymap folder")
    ip.add_argument("--path", default=None, help="port dir or parent (default: ./.red-xai-port)")
    ip.add_argument("-p", "--password", default=None)
    ip.add_argument("-y", "--yes", action="store_true", help="skip setup prompt (accept)")
    ip.add_argument("--iters", type=int, default=None)
    ip.set_defaults(func=cmd_init_port)



    hwt = sub.add_parser("hw-token", help="print this machine's 32-byte hardware token (hex)")
    hwt.set_defaults(func=cmd_hw_token)
    apv = sub.add_parser("archive-preview", help="list RSXA archive entries without extracting")
    apv.add_argument("src")
    apv.add_argument("--port")
    apv.set_defaults(func=cmd_archive_preview)

    efld = sub.add_parser("encrypt-folder", help="seal a directory tree to *.Red_SecretXAI (RSXA)")
    efld.add_argument("src", help="source directory")
    efld.add_argument("-o", "--output", help="output archive path")
    efld.add_argument("--port", help=".red-xai-port directory")
    efld.add_argument("--image", action="store_true", help="wrap as red-X PNG (Python only)")
    efld.add_argument("-q", "--quiet", action="store_true")
    efld.set_defaults(func=cmd_encrypt_folder)

    dfld = sub.add_parser("decrypt-folder", help="extract an RSXA archive")
    dfld.add_argument("src", help="archive path")
    dfld.add_argument("-d", "--dest", help="destination directory", default=".")
    dfld.add_argument("--port", help=".red-xai-port directory")
    dfld.add_argument("-q", "--quiet", action="store_true")
    dfld.set_defaults(func=cmd_decrypt_folder)

    edrv = sub.add_parser("encrypt-drive", help="seal a block device or image file (loop image)")
    edrv.add_argument("src", help="device or image file (opened read-only)")
    edrv.add_argument("-o", "--output", help="output archive path")
    edrv.add_argument("--port", help=".red-xai-port directory")
    edrv.add_argument("-q", "--quiet", action="store_true")
    edrv.set_defaults(func=cmd_encrypt_drive)

    ddrv = sub.add_parser("decrypt-drive", help="restore a drive archive to an image file (or device with --device)")
    ddrv.add_argument("src", help="archive path")
    ddrv.add_argument("-o", "--dest", required=True, help="destination image path (or device with --device)")
    ddrv.add_argument("--device", action="store_true", help="write to a block device (requires typing the path)")
    ddrv.add_argument("--port", help=".red-xai-port directory")
    ddrv.add_argument("-q", "--quiet", action="store_true")
    ddrv.set_defaults(func=cmd_decrypt_drive)

    ss = sub.add_parser("session", help="open/close a librsx session (smoke test)")
    ss.add_argument("-p", "--password", default=None)
    ss.add_argument("--port", default=None)
    ss.set_defaults(func=cmd_session)

    cv = sub.add_parser("convert", help="PNG carrier <-> .Red_SecretXAI blob")
    cv.add_argument("src")
    cv.add_argument("dst")
    cv.add_argument("--fmt", default="auto", choices=["auto", "png", "bin"])
    cv.set_defaults(func=_library_errors(cmd_convert))

    sp = sub.add_parser("split", help="split a blob into k-of-n carrier PNGs")
    sp.add_argument("blob")
    sp.add_argument("outdir")
    sp.add_argument("--k", type=int, required=True)
    sp.add_argument("--n", type=int, required=True)
    sp.add_argument("--scheme", type=int, default=1, choices=[0, 1])
    sp.set_defaults(func=_library_errors(cmd_split))

    jn = sub.add_parser("join", help="reassemble a blob from carrier PNGs")
    jn.add_argument("out")
    jn.add_argument("pngs", nargs="+")
    jn.set_defaults(func=_library_errors(cmd_join))

    args = ap.parse_args(argv)  # usage errors exit 2
    try:
        return args.func(args)
    except KeyboardInterrupt:
        print("cancelled", file=sys.stderr); return 130
    except Exception as e:  # map library signals to plain messages (exit 1)
        from redsecretsxai import _librsx as _N, rsx_keymap as _km
        if isinstance(e, (_N.LibrsxError, _km.RecoveryBackoff, FileExistsError)):
            print("error: " + _friendly_error(e), file=sys.stderr); return 1
        raise


if __name__ == "__main__":
    sys.exit(main())
