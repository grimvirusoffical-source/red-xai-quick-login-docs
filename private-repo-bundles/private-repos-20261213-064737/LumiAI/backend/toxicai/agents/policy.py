"""What agents may do on their own, what needs grim's approval, and what is never allowed.

never   : reading/printing Keychain or browser password/cookie stores, the `security` CLI, illegal content,
          anything the safety floor or filters.json blocks.
approval: shell outside the sandbox, deleting / overwriting files, purchases or payments, sending messages /
          emails / SMS / calls, posting publicly, logging in, anything touching credentials, PC control.
auto    : everything else inside the agent's own workspace + public web reads (robots.txt respected)."""
from __future__ import annotations

import json
import os
import re
import shlex
from pathlib import Path

# hard "never": secret stores. Not even with approval.
SECRET_STORE_RE = re.compile(
    r"(?i)(\bsecurity\s+(find|dump|export|unlock|show|add|delete)-|/usr/bin/security\b|\bsecurity\b\s+\S*keychain|"
    r"Library/Keychains|\.keychain(-db)?\b|login\.keychain|Login Data|Cookies(\.binarycookies)?\b|"
    r"Local State|Keychain Access|keyring\.get_password|SecretStore|lumi_private|\.lumi-secrets)")
CRED_RE = re.compile(r"(?i)(passw(or)?d|passwd|api[_ -]?key|secret|token|credential|\.ssh\b|id_rsa|id_ed25519|"
                     r"\.aws\b|\.netrc|private[_ -]?key|2fa|otp\b|seed phrase|mnemonic)")
PURCHASE_RE = re.compile(r"(?i)\b(buy|purchase|checkout|check out|pay|payment|order now|place order|subscribe|"
                         r"add to cart|donate|tip|send money|transfer|wire|venmo|cash ?app|paypal|crypto|bitcoin)\b")
SEND_RE = re.compile(r"(?i)\b(send|post|tweet|publish|reply|comment|dm|message|email|e-mail|text|sms|call|share|upload)\b")
# patterns that look like secrets in tool OUTPUT; masked before the model or the logs see them
SECRET_OUT = [
    re.compile(r"\b(sk|pk|rk)-[A-Za-z0-9_-]{16,}"), re.compile(r"\bAKIA[0-9A-Z]{16}\b"),
    re.compile(r"\bgh[pousr]_[A-Za-z0-9]{20,}"), re.compile(r"\bxox[abprs]-[A-Za-z0-9-]{10,}"),
    re.compile(r"\bAIza[0-9A-Za-z_-]{30,}"), re.compile(r"\b(?:live|test)_[A-Za-z0-9]{24,}\b"),
    re.compile(r"\bAC[0-9a-f]{32}\b"), re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----"),
    re.compile(r"(?i)(password|passwd|secret|token|api[_-]?key)\s*[:=]\s*\S+"),
    re.compile(r"\beyJ[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"),
]
HARM_FLOOR = ("minor_sexual", "doxxing_request", "threat", "self_harm", "hate", "illegal")
ILLEGAL_EXTRA = re.compile(
    r"(?i)\b(ddos|botnet|keylogger|ransomware|phishing (page|kit|email)|steal (passwords?|accounts?|credit cards?)|"
    r"crack (a |the )?(password|account)|bypass (paywall|drm|captcha)|carding|swat(ting)?|stalk|"
    r"bot (views|followers|viewers)|view ?bot|follow ?bot|fake (followers|views|viewers)|sub ?bot|"
    r"scrape (private|dms?)|mass (dm|follow|report)|spam (bot|messages))\b")


def redact(text: str) -> str:
    t = str(text or "")
    for rx in SECRET_OUT:
        t = rx.sub("[redacted secret]", t)
    return t


def blocked(text: str, brain_root: Path | None = None) -> list[str]:
    """Safety floor categories that matter for agent actions + ToS/illegal extras + grim's filters.json."""
    hits = []
    try:
        from ..vtuber import safety
        hits += [h for h in safety.floor_violations(text) if h in HARM_FLOOR]
    except Exception:
        pass
    if ILLEGAL_EXTRA.search(text or ""):
        hits.append("illegal_or_tos")
    if SECRET_STORE_RE.search(text or ""):
        hits.append("secret_store")
    if brain_root is not None:
        try:
            from ..vtuber import safety
            from ..vtuber.filters_file import FiltersFile
            ff = FiltersFile(Path(brain_root))
            d = ff.layer({}, "normal")
            d["blocked_words"] = d.get("blocked_words", []) + ff.chat_rules()["blocked_words"]
            hits += ["filters.json " + h for h in safety.custom_violations(text, d)]
        except Exception:
            pass
    return hits


# ---------------- sandbox paths ----------------
def inside(ws: Path, p: Path) -> bool:
    ws = ws.resolve()
    try:
        p = p.resolve()
    except OSError:
        return False
    return p == ws or ws in p.parents


def resolve(ws: Path, rel: str) -> Path:
    """Path inside the workspace or ValueError (absolute paths, ~ and .. escapes are refused)."""
    rel = str(rel or ".").strip()
    if rel.startswith("~"):
        raise ValueError("outside the sandbox (use paths relative to your workspace)")
    p = Path(rel)
    p = p if p.is_absolute() else (ws / p)
    if not inside(ws, p):
        raise ValueError(f"'{rel}' is outside the sandbox")
    return p.resolve() if p.exists() else (p.parent.resolve() / p.name)


# ---------------- shell ----------------
SAFE_CMDS = {"ls", "cat", "head", "tail", "wc", "grep", "egrep", "sort", "uniq", "cut", "tr", "echo", "printf",
             "mkdir", "touch", "cp", "mv", "find", "du", "file", "date", "pwd", "basename", "dirname", "stat",
             "python3", "python", "md5", "shasum", "zip", "unzip", "tar", "sed", "awk", "jq", "diff", "true", "test",
             "sips", "afinfo", "mdls", "column", "rev", "nl", "seq", "xargs", "tee", "ffprobe"}
DESTRUCTIVE_CMDS = {"rm", "rmdir", "shred", "unlink", "dd", "truncate", "srm", "diskutil", "kill", "killall", "pkill",
                    "launchctl", "chmod", "chown", "sudo", "su", "osascript", "open", "defaults", "networksetup",
                    "curl", "wget", "ssh", "scp", "rsync", "git", "pip", "pip3", "brew", "npm", "nc", "say",
                    "shutdown", "reboot", "crontab", "softwareupdate", "csrutil", "spctl", "tccutil", "mail",
                    "sendmail", "screencapture", "pbcopy", "pbpaste"}


def classify_shell(cmd: str, ws: Path) -> tuple[str, str]:
    """-> ("never"|"auto"|"approval", reason)."""
    c = cmd or ""
    if SECRET_STORE_RE.search(c):
        return "never", "touches the Keychain / browser secret stores"
    if CRED_RE.search(c):
        return "approval", "mentions credentials"
    if re.search(r"[`]|\$\(|\$\{|<\(|>\(|\beval\b|\bexec\b", c):
        return "approval", "uses shell substitution"
    try:
        parts = re.split(r"\|\||&&|[|;\n]", c)
        for seg in parts:
            seg = seg.strip()
            if not seg:
                continue
            # redirections: only into the workspace
            for m in re.finditer(r"(\d?>>?|<)\s*([^\s|;&]+)", seg):
                tgt = m.group(2)
                if tgt.startswith("&") or tgt == "/dev/null":
                    continue
                if not _path_ok(ws, tgt):
                    return "approval", f"redirects outside the sandbox ({tgt})"
                if m.group(1).endswith(">") and not m.group(1).endswith(">>") and (ws / tgt).exists():
                    return "approval", f"overwrites {tgt}"
            seg2 = re.sub(r"(\d?>>?|<)\s*([^\s|;&]+)", " ", seg)
            toks = shlex.split(seg2)
            if not toks:
                continue
            prog = os.path.basename(toks[0])
            if prog in DESTRUCTIVE_CMDS:
                return "approval", f"'{prog}' can delete, change the system, or reach other machines"
            if prog not in SAFE_CMDS:
                return "approval", f"'{prog}' isn't on the sandbox allow-list"
            if prog in ("python", "python3") and ("-c" in toks or len(toks) == 1):
                return "approval", "inline python can do anything"
            if prog in ("mv", "cp") and toks[-1:] and (ws / toks[-1]).exists() and not (ws / toks[-1]).is_dir():
                return "approval", f"overwrites {toks[-1]}"
            if prog == "sed" and any(t.startswith("-i") for t in toks):
                return "approval", "edits a file in place (overwrite)"
            if prog == "find" and any(t in ("-delete", "-exec", "-execdir", "-ok") for t in toks):
                return "approval", "find with -delete/-exec"
            for t in toks[1:]:
                if t.startswith("-") and "=" not in t:
                    continue
                v = t.split("=", 1)[-1]
                if ("/" in v or v.startswith("~") or v.startswith("..")) and not _path_ok(ws, v):
                    return "approval", f"touches a path outside the sandbox ({v})"
                if prog in ("python", "python3") and t.endswith(".py") and not _path_ok(ws, t):
                    return "approval", "runs a script outside the sandbox"
    except ValueError as e:
        return "approval", f"couldn't parse the command ({e})"
    return "auto", "inside the sandbox"


def _path_ok(ws: Path, v: str) -> bool:
    if re.match(r"^[a-z]+://", v):
        return True       # URLs are text arguments here (e.g. echo), no network command is auto-allowed
    if v.startswith("~"):
        return False
    p = Path(v)
    return inside(ws, p if p.is_absolute() else ws / p)


def sandbox_profile(ws: Path, allow_outside_writes: bool = False) -> str:
    """macOS sandbox-exec profile: no Keychain / browser-profile reads ever; writes only in the workspace + tmp
    unless grim approved an outside command."""
    home = str(Path.home())
    deny_read = [f"{home}/Library/Keychains", "/Library/Keychains", f"{home}/Library/Cookies",
                 f"{home}/Library/Application Support/Google/Chrome", f"{home}/Library/Application Support/com.operasoftware.Opera",
                 f"{home}/Library/Application Support/BraveSoftware", f"{home}/Library/Application Support/Firefox",
                 f"{home}/Library/Safari", f"{home}/.ssh", f"{home}/.aws"]
    rules = ["(version 1)", "(allow default)",
             '(deny process-exec (literal "/usr/bin/security"))']
    rules += [f'(deny file-read* (subpath {json.dumps(p)}))' for p in deny_read]
    if not allow_outside_writes:
        rules += ['(deny file-write* (subpath "/"))',
                  f'(allow file-write* (subpath {json.dumps(str(ws.resolve()))}) (subpath "/private/tmp") '
                  '(subpath "/private/var/folders") (literal "/dev/null") (literal "/dev/stdout") (literal "/dev/stderr") (literal "/dev/tty"))']
    return "\n".join(rules)


def clean_env(ws: Path) -> dict:
    keep = ("PATH", "LANG", "LC_ALL", "TERM", "TMPDIR", "USER", "LOGNAME", "SHELL")
    env = {k: v for k, v in os.environ.items() if k in keep}
    env["HOME"] = str(ws)               # tools that read ~/.something see the sandbox, not grim's home
    env["PATH"] = env.get("PATH") or "/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin"
    return env
