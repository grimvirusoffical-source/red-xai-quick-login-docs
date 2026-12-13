#!/usr/bin/env python3
"""Owner-local encrypted committed Git history snapshots, never a server backup."""
import argparse
import base64
from datetime import datetime, timezone
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import threading
import uuid

from recovery_common import age_version, digest_file, require

ROOT = Path(__file__).resolve().parents[1]
PUBLIC_RECIPIENT = ROOT / "recipients" / "kamatera.pub"
LABEL = re.compile(r"[a-z0-9][a-z0-9-]{0,62}\Z")
OID = re.compile(r"(?:[0-9a-f]{40}|[0-9a-f]{64})\Z")
SHA256 = re.compile(r"[0-9a-f]{64}\Z")
SCHEMA = "redx-git-source-snapshot/v1"
MAX_METADATA = 4 * 1024 * 1024
BLOCK = 1024 * 1024
RESERVED_NAMES = {"CON", "PRN", "AUX", "NUL", *["COM" + str(i) for i in range(1, 10)], *["LPT" + str(i) for i in range(1, 10)]}


def safe_label(value):
    return isinstance(value, str) and LABEL.fullmatch(value) is not None and value.upper() not in RESERVED_NAMES


def encoded_json(value):
    return (json.dumps(value, sort_keys=True, indent=2) + "\n").encode()


def strict_json(value):
    def object_pairs(pairs):
        out = {}
        for key, item in pairs:
            require(key not in out, "Duplicate JSON field")
            out[key] = item
        return out
    return json.loads(value, object_pairs_hook=object_pairs)


def canonical_path(value, directory=False):
    path = Path(value).absolute()
    resolved = path.resolve(strict=True)
    require(os.path.normcase(str(path)) == os.path.normcase(str(resolved)),
            "Use an explicit canonical path without symlink parents")
    for item in (resolved, *resolved.parents):
        info = item.lstat()
        require(not stat.S_ISLNK(info.st_mode) and not (
            getattr(info, "st_file_attributes", 0) & 0x400), "Reparse/symlink paths are not allowed")
    require(resolved.is_dir() if directory else resolved.is_file(), "Expected an existing regular path")
    return resolved


def outside_git(path):
    for parent in (path if path.is_dir() else path.parent, *path.parents):
        require(not (parent / ".git").exists() and not ((parent / "HEAD").is_file() and
                (parent / "objects").is_dir() and (parent / "refs").is_dir()),
                "Recovery scratch, output and identities must stay outside Git")


def private_directory(value):
    path = canonical_path(value, directory=True)
    outside_git(path)
    if os.name == "nt":
        # Static code only. The path is data in a private subprocess environment,
        # never concatenated into PowerShell or another shell command.
        code = r"""
$ErrorActionPreference='Stop'
$a=Get-Acl -LiteralPath $env:REDX_SOURCE_PRIVATE_PATH
$me=[System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$allowed=@($me,'S-1-5-18','S-1-5-32-544')
$owner=$a.GetOwner([System.Security.Principal.SecurityIdentifier]).Value
if($allowed -notcontains $owner){exit 3}
foreach($r in $a.GetAccessRules($true,$true,[System.Security.Principal.SecurityIdentifier])){
  if($r.AccessControlType -eq 'Allow' -and $allowed -notcontains $r.IdentityReference.Value){exit 3}
}
[Console]::Write('private')
"""
        command = [os.path.join(os.environ.get("SystemRoot", r"C:\Windows"),
                                "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
                   "-NoProfile", "-NonInteractive", "-EncodedCommand",
                   base64.b64encode(code.encode("utf-16le")).decode()]
        # A PowerShell 7 parent can export only its Core module paths. The
        # system Windows PowerShell 5 reader must load its own OS ACL module,
        # rather than trying to load an incompatible inherited Core module.
        env = {key: value for key, value in os.environ.items()
               if key.upper() != "PSMODULEPATH"}
        env["REDX_SOURCE_PRIVATE_PATH"] = str(path)
        result = subprocess.run(command, env=env, stdout=subprocess.PIPE,
                                stderr=subprocess.DEVNULL, timeout=30)
        require(result.returncode == 0 and result.stdout == b"private",
                "Directory ACL must grant access only to the current owner, SYSTEM and Administrators")
    else:
        info = path.stat()
        require(info.st_uid == os.geteuid() and not info.st_mode & 0o077,
                "Directory must be owned by the current user with mode 0700")
    return path


def fresh_private(root, prefix):
    directory = root / (prefix + uuid.uuid4().hex)
    # Windows inherits the already checked private parent DACL. A Python
    # mode-0700 mkdir may install a different explicit ACL instead.
    directory.mkdir(mode=0o777 if os.name == "nt" else 0o700)
    private_directory(directory)
    return directory


def remove_scratch(directory, root):
    require(directory != root and directory.parent == root and
            directory.name.startswith(("source-capture-", "source-verify-")), "Unsafe scratch cleanup target")
    require(directory.resolve(strict=True).parent == root and not directory.is_symlink(),
            "Scratch cleanup escaped the explicit root")
    def remove_readonly_git_file(function, filename, error_info):
        # Windows Git marks immutable pack/object files read-only. Only clear
        # that file attribute inside this checked generated scratch directory;
        # never alter ACLs or retry arbitrary permission failures.
        error = error_info[1]
        file = Path(filename)
        if os.name != "nt" or not isinstance(error, PermissionError) or function not in (os.unlink, os.remove):
            raise error
        info = file.lstat()
        require(file.resolve(strict=True).is_relative_to(directory) and
                file != directory and stat.S_ISREG(info.st_mode) and
                not stat.S_ISLNK(info.st_mode) and
                not getattr(info, "st_file_attributes", 0) & 0x400 and
                getattr(info, "st_file_attributes", 0) & 0x1,
                "Refusing unexpected scratch permission change")
        os.chmod(file, stat.S_IREAD | stat.S_IWRITE)
        function(file)
    # No user-supplied extraction paths or arbitrary deletion targets are used.
    shutil.rmtree(directory, onerror=remove_readonly_git_file)


def sync_directory(path):
    if os.name != "nt":
        descriptor = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(descriptor)
        finally:
            os.close(descriptor)


def atomic_file(path, value):
    require(not path.exists() and not path.is_symlink(), "Refusing to overwrite an output file")
    temporary = path.with_name(path.name + ".partial")
    with open(temporary, "xb") as output:
        os.chmod(temporary, 0o600)
        output.write(value)
        output.flush()
        os.fsync(output.fileno())
    require(not path.exists(), "Output appeared during publication")
    os.rename(temporary, path)
    sync_directory(path.parent)


def tool_path(value):
    return canonical_path(value if Path(value).is_absolute() else shutil.which(value) or value)


def reviewed_age(executable, expected_hash):
    path = tool_path(executable)
    require(SHA256.fullmatch(expected_hash or "") is not None and digest_file(path) == expected_hash,
            "age binary does not match the independently reviewed SHA-256")
    age_version(str(path))
    return path


def recipient_value(path, expected_hash, fixture=False):
    path = canonical_path(path)
    require(fixture or path == PUBLIC_RECIPIENT.resolve(strict=True), "Use recipients/kamatera.pub")
    require(path.stat().st_size <= 4096, "Invalid public recipient file")
    value = path.read_bytes()  # Public recipients only; identities are never opened here.
    require(SHA256.fullmatch(expected_hash or "") is not None and
            hashlib.sha256(value).hexdigest() == expected_hash, "Public recipient fingerprint changed")
    lines = [line.strip() for line in value.decode("ascii").splitlines()
             if line.strip() and not line.startswith("#")]
    require(len(lines) == 1 and re.fullmatch(r"age1[ac-hj-np-z02-9]{58}|age1pq1[ac-hj-np-z02-9]+", lines[0]),
            "One reviewed native public age recipient is required")
    return lines[0]


def git_environment():
    keep = {key: value for key, value in os.environ.items()
            if key.upper() in {"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "LANG", "LC_ALL"}}
    keep.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                GIT_CONFIG_SYSTEM=os.devnull, GIT_TERMINAL_PROMPT="0", GIT_OPTIONAL_LOCKS="0",
                GIT_NO_REPLACE_OBJECTS="1", GIT_NO_LAZY_FETCH="1")
    return keep


def git_command(git, repository, arguments, local_fetch=False):
    return [str(git), "--no-pager", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.devnull,
            "-c", "credential.helper=", "-c", "gc.auto=0", "-c", "maintenance.auto=false",
            "-c", "fetch.unpackLimit=0", "-c", "protocol.allow=never", "-c",
            "protocol.file.allow=" + ("always" if local_fetch else "never"),
            "-C", str(repository), *arguments]


def start_child(command, **options):
    if os.name == "nt":
        options["creationflags"] = subprocess.CREATE_NEW_PROCESS_GROUP | subprocess.CREATE_NO_WINDOW
    else:
        options["start_new_session"] = True
    return subprocess.Popen(command, **options)


def stop_child(child):
    if child.poll() is not None:
        return
    if os.name == "nt":
        taskkill = os.path.join(os.environ.get("SystemRoot", r"C:\Windows"), "System32", "taskkill.exe")
        try:
            subprocess.run([taskkill, "/PID", str(child.pid), "/T", "/F"],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15,
                           creationflags=subprocess.CREATE_NO_WINDOW)
        except (OSError, subprocess.SubprocessError):
            pass
    else:
        try:
            os.killpg(child.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    if child.poll() is None:
        child.kill()


def bounded_process(command, *, env=None, limit=16 * 1024 * 1024, timeout=120, accepted=(0,), disk_guard=None):
    child = start_child(command, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=env)
    timer = threading.Timer(timeout, stop_child, args=(child,))
    monitor_stop, monitor_errors = threading.Event(), []
    def guard():
        while not monitor_stop.wait(0.2):
            try:
                disk_guard()
            except Exception:
                monitor_errors.append(True)
                stop_child(child)
                return
    monitor = threading.Thread(target=guard, daemon=True) if disk_guard else None
    timer.start()
    if monitor:
        monitor.start()
    try:
        blocks, count = [], 0
        for block in iter(lambda: child.stdout.read(65536), b""):
            count += len(block)
            require(count <= limit, "Bounded command metadata limit exceeded")
            blocks.append(block)
        code = child.wait()
        if disk_guard:
            disk_guard()
        require(code in accepted and not monitor_errors, "Local tool operation failed or crossed a disk bound")
        return code, b"".join(blocks)
    finally:
        timer.cancel()
        monitor_stop.set()
        if child.poll() is None:
            stop_child(child)
        child.wait()
        child.stdout.close()
        if monitor:
            monitor.join(timeout=5)


def git_output(git, repository, arguments, **options):
    return bounded_process(git_command(git, repository, arguments,
                                      local_fetch=options.pop("local_fetch", False)),
                           env=git_environment(), **options)[1]


def references(git, repository):
    head = git_output(git, repository, ["rev-parse", "--verify", "HEAD"]).decode("ascii").strip()
    require(OID.fullmatch(head), "An existing committed HEAD is required")
    code, symbolic = bounded_process(git_command(git, repository, ["symbolic-ref", "-q", "HEAD"]),
                                     env=git_environment(), accepted=(0, 1))
    symbolic = symbolic.decode("utf-8").strip() if code == 0 else None
    refs = {}
    for line in git_output(git, repository, ["for-each-ref", "--format=%(objectname) %(refname)"]).decode("utf-8").splitlines():
        oid, name = line.split(" ", 1)
        require(OID.fullmatch(oid) and name.startswith("refs/") and
                len(name) <= 1024 and not re.search(r"[\x00-\x20\x7f]", name) and name not in refs,
                "Invalid Git reference metadata")
        refs[name] = oid
    require(symbolic is None or symbolic in refs and refs[symbolic] == head,
            "HEAD reference changed or is incomplete")
    return {"head": head, "symbolicHead": symbolic, "refs": refs}


def repository_metadata(git, repository, maximum_entries):
    bare = git_output(git, repository, ["rev-parse", "--is-bare-repository"]).strip() == b"true"
    top = git_output(git, repository, ["rev-parse", "--absolute-git-dir"] if bare else
                     ["rev-parse", "--show-toplevel"]).decode().strip()
    require(Path(top).resolve(strict=True) == repository, "Specify the repository root, not a nested path")
    require(git_output(git, repository, ["rev-parse", "--is-shallow-repository"]).strip() == b"false",
            "Shallow repositories require a separately reviewed complete source checkout")
    if bare:
        return {"bare": True, "dirtyCount": None, "dirtyCountStatus": "not-applicable-bare",
                "stagedPathCount": None, "unstagedDirtyCount": None,
                "untrackedIncludingIgnoredCount": None, "worktreeInventoryComplete": True,
                "submodulePathCount": 0}
    tracked, submodules = set(), set()
    for entry in git_output(git, repository, ["ls-files", "--stage", "-z"]).split(b"\0"):
        if not entry:
            continue
        metadata, filename = entry.split(b"\t", 1)
        name = os.fsdecode(filename)
        parts = PurePosixPath(name).parts
        require(not PurePosixPath(name).is_absolute() and parts and
                all(part.casefold() not in {".", "..", ".git"} for part in parts) and
                not (os.name == "nt" and "\\" in name), "Invalid tracked Git pathname")
        tracked.add(name)
        if metadata.startswith(b"160000 "):
            submodules.add(name)
    staged = git_output(git, repository, ["diff", "--cached", "--name-only", "-z", "--no-ext-diff",
                        "--no-textconv", "--ignore-submodules=all", "HEAD", "--"])
    count, scanned, complete = 0, 0, True
    walk_errors = []
    for current, directories, files in os.walk(repository, followlinks=False,
                                              onerror=lambda error: walk_errors.append(True)):
        relative = Path(current).relative_to(repository)
        for name in list(directories):
            item = Path(current) / name
            rel = (relative / name).as_posix()
            if name.casefold() == ".git" or rel in submodules:
                directories.remove(name)
                continue
            try:
                info = item.lstat()
            except OSError:
                # Working metadata is ancillary to committed Git history. A
                # disappearing/inaccessible directory cannot be traversed and
                # must make its count unknown, not invalidate verified refs.
                directories.remove(name)
                complete = False
                continue
            if item.is_symlink() or getattr(info, "st_file_attributes", 0) & 0x400:
                directories.remove(name)
                files.append(name)
        for name in files:
            if name.casefold() == ".git":
                continue
            scanned += 1
            if scanned > maximum_entries:
                complete = False
                break
            if (relative / name).as_posix() not in tracked:
                count += 1
        if not complete:
            break
    complete = complete and not walk_errors
    return {"bare": False, "dirtyCount": None,
            "dirtyCountStatus": "unknown-no-working-content-read", "stagedPathCount": staged.count(b"\0"),
            "unstagedDirtyCount": None, "untrackedIncludingIgnoredCount": count if complete else None,
            "worktreeEntriesInspected": min(scanned, maximum_entries),
            "worktreeInventoryComplete": complete, "submodulePathCount": len(submodules)}


class Budget:
    def __init__(self, directory, maximum, reserve):
        require(type(maximum) is int and maximum > 0 and type(reserve) is int and reserve > 0,
                "Positive explicit byte budget and free-space reserve are required")
        self.directory, self.maximum, self.reserve, self.written = directory, maximum, reserve, 0

    def take(self, size):
        require(self.written + size <= self.maximum, "Snapshot byte budget exceeded")
        require(shutil.disk_usage(self.directory).free - size >= self.reserve,
                "Free-space reserve reached")
        self.written += size


def stream_file(stream, output_path, budget):
    digest, length = hashlib.sha256(), 0
    with open(output_path, "xb") as output:
        os.chmod(output_path, 0o600)
        for block in iter(lambda: stream.read(BLOCK), b""):
            budget.take(len(block))
            output.write(block)
            digest.update(block)
            length += len(block)
        output.flush()
        os.fsync(output.fileno())
    require(length > 0, "Empty source snapshot artifact")
    return {"bytes": length, "sha256": digest.hexdigest()}


def make_bundle(git, repository, output, budget, timeout):
    before = references(git, repository)
    # --all also advertises pseudo-HEADs from other linked worktrees, which
    # are not part of this selected repository's declared ref inventory.
    revisions = [*sorted(before["refs"]), "HEAD"]
    child = start_child(git_command(git, repository, ["bundle", "create", "-", *revisions]),
                             env=git_environment(), stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    timer = threading.Timer(timeout, stop_child, args=(child,))
    timer.start()
    try:
        record = stream_file(child.stdout, output, budget)
        require(child.wait() == 0, "Git bundle creation failed")
    finally:
        timer.cancel()
        if child.poll() is None:
            stop_child(child)
        child.wait()
        child.stdout.close()
    require(references(git, repository) == before, "HEAD or refs changed during source snapshot")
    advertised = {}
    for line in git_output(git, repository, ["bundle", "list-heads", str(output)]).decode().splitlines():
        oid, name = line.split(" ", 1)
        require(name not in advertised, "Duplicate bundle reference")
        advertised[name] = oid
    require(advertised == {**before["refs"], "HEAD": before["head"]},
            "Bundle references do not match the stable source inventory")
    git_output(git, repository, ["bundle", "verify", str(output)])
    return {**before, **record}


def source_manifest(records):
    return {"schema": SCHEMA, "scope": "committed-git-history-only", "repositories": records,
            "workingTreeContentCaptured": False, "untrackedFilesCaptured": False,
            "localGitConfigurationCaptured": False, "serverCaptureComplete": False,
            "applicationDataCaptured": False, "submodulesAndLfsObjectsCaptured": False,
            "dirtyCountPolicy": "staged paths from index/HEAD; unstaged unknown; filename-only untracked inventory includes ignored files"}


def write_tar(stream, manifest, bundles):
    with tarfile.open(fileobj=stream, mode="w|", format=tarfile.USTAR_FORMAT) as archive:
        data = encoded_json(manifest)
        require(len(data) <= MAX_METADATA, "Source manifest is too large")
        item = tarfile.TarInfo("source-manifest.json")
        item.size, item.mode, item.mtime = len(data), 0o600, 0
        archive.addfile(item, io.BytesIO(data))
        for name, bundle in bundles:
            require(safe_label(name), "Unsafe repository label")
            item = tarfile.TarInfo("bundles/" + name + ".bundle")
            item.size, item.mode, item.mtime = bundle.stat().st_size, 0o600, 0
            with open(bundle, "rb") as source:
                archive.addfile(item, source)


def encrypt_tar(age, recipient, manifest, bundles, output, budget, timeout):
    child = start_child([str(age), "--encrypt", "--recipient", recipient],
                             stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    errors = []
    def feed():
        try:
            write_tar(child.stdin, manifest, bundles)
        except Exception:
            errors.append(True)
        finally:
            try:
                child.stdin.close()
            except OSError:
                errors.append(True)
    writer = threading.Thread(target=feed, daemon=True)
    timer = threading.Timer(timeout, stop_child, args=(child,))
    writer.start()
    timer.start()
    try:
        record = stream_file(child.stdout, output, budget)
        require(child.wait() == 0, "age encryption failed")
        writer.join(timeout=5)
        require(not writer.is_alive() and not errors, "Incomplete source tar stream")
        with open(output, "rb") as source:
            require(source.read(22) == b"age-encryption.org/v1\n", "Unexpected age ciphertext format")
        return record
    finally:
        timer.cancel()
        if child.poll() is None:
            stop_child(child)
        child.wait()
        child.stdout.close()
        writer.join(timeout=5)


def capture(args):
    scratch_root = private_directory(args.scratch_root)
    destination = private_directory(args.output_directory)
    age = reviewed_age(args.age, args.age_sha256)
    git = tool_path(args.git)
    recipient = recipient_value(PUBLIC_RECIPIENT, args.recipient_sha256)
    require(0 < len(args.repo) <= 1000, "Provide explicit repository names and directories")
    require(type(args.maximum_worktree_entries) is int and args.maximum_worktree_entries > 0,
            "Positive metadata inventory bound required")
    labels, paths, repositories = set(), set(), []
    for name, raw_path in args.repo:
        require(safe_label(name) and name not in labels, "Repository labels must be unique lowercase safe names")
        repository = canonical_path(raw_path, directory=True)
        require(repository not in paths, "Duplicate source repository")
        require(repository not in git.parents and repository not in age.parents,
                "Tools must not execute from a selected source repository")
        for other in (scratch_root, destination):
            require(other != repository and other not in repository.parents and repository not in other.parents,
                    "Recovery output/scratch must not overlap a source repository")
        labels.add(name)
        paths.add(repository)
        repositories.append((name, repository))
    repositories.sort()
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ") + "-" + uuid.uuid4().hex[:12]
    partial, final = destination / ("source-" + stamp + ".partial"), destination / ("source-" + stamp)
    require(not partial.exists() and not final.exists(), "Refusing to overwrite a snapshot")
    partial.mkdir(mode=0o777 if os.name == "nt" else 0o700)
    private_directory(partial)
    scratch = fresh_private(scratch_root, "source-capture-")
    try:
        bundle_budget = Budget(scratch, args.maximum_bytes, args.reserve_bytes)
        records, bundles = [], []
        for name, repository in repositories:
            metadata = repository_metadata(git, repository, args.maximum_worktree_entries)
            bundle = scratch / (name + ".bundle")
            records.append({"name": name, **metadata,
                            **make_bundle(git, repository, bundle, bundle_budget, args.timeout_seconds)})
            bundles.append((name, bundle))
        manifest = source_manifest(records)
        archive = encrypt_tar(age, recipient, manifest, bundles, partial / "sources.age",
                              Budget(partial, args.maximum_bytes, args.reserve_bytes), args.timeout_seconds)
        for (_, repository), record in zip(repositories, records):
            require(references(git, repository) == {key: record[key] for key in ("head", "symbolicHead", "refs")},
                    "Source refs changed before final publication")
        remove_scratch(scratch, scratch_root)
        scratch = None
        transfer = {"schema": SCHEMA, "snapshotId": "source-" + stamp,
                    "createdUtc": datetime.now(timezone.utc).isoformat(), "sourceCaptureComplete": True,
                    "scope": "committed-git-history-only", "workingTreeContentCaptured": False,
                    "serverCaptureComplete": False, "applicationDataCaptured": False,
                    "repositoryCount": len(records), "archive": {"name": "sources.age", **archive},
                    "sourceManifestSha256": hashlib.sha256(encoded_json(manifest)).hexdigest(),
                    "recipientSha256": args.recipient_sha256, "ageBinarySha256": args.age_sha256}
        data = encoded_json(transfer)
        atomic_file(partial / "source-transfer.json", data)
        trusted_hash = hashlib.sha256(data).hexdigest()
        atomic_file(partial / "SHA256SUMS", (archive["sha256"] + "  sources.age\n" +
                    trusted_hash + "  source-transfer.json\n").encode("ascii"))
        sync_directory(partial)
        require(not final.exists(), "Snapshot appeared during publication")
        os.rename(partial, final)
        sync_directory(destination)
        return {"snapshotId": final.name, "trustedTransferSha256": trusted_hash,
                "scope": "committed-git-history-only", "serverCaptureComplete": False}
    finally:
        if scratch is not None and scratch.exists():
            remove_scratch(scratch, scratch_root)
        # Failed ciphertext remains explicitly .partial, never a completed snapshot.


def validate_source_manifest(value, maximum_bytes):
    require(isinstance(value, dict) and value.get("schema") == SCHEMA and
            value.get("scope") == "committed-git-history-only" and
            all(value.get(key) is False for key in ("workingTreeContentCaptured", "untrackedFilesCaptured",
                "localGitConfigurationCaptured", "serverCaptureComplete", "applicationDataCaptured",
                "submodulesAndLfsObjectsCaptured")), "Invalid source snapshot scope")
    records = value.get("repositories")
    require(isinstance(records, list) and 0 < len(records) <= 1000, "Invalid repository inventory")
    names, total = [], 0
    for record in records:
        require(isinstance(record, dict) and safe_label(record.get("name", "")) and
                OID.fullmatch(record.get("head", "")) and SHA256.fullmatch(record.get("sha256", "")) and
                type(record.get("bytes")) is int and record["bytes"] > 0 and isinstance(record.get("refs"), dict),
                "Invalid repository artifact metadata")
        names.append(record["name"])
        total += record["bytes"]
        require(total <= maximum_bytes and len(record["refs"]) <= 100000, "Source archive exceeds reviewed bounds")
        for name, oid in record["refs"].items():
            require(isinstance(name, str) and name.startswith("refs/") and len(name) <= 1024 and
                    not re.search(r"[\x00-\x20\x7f]", name) and isinstance(oid, str) and OID.fullmatch(oid),
                    "Invalid source reference")
        symbolic = record.get("symbolicHead")
        require(symbolic is None or isinstance(symbolic, str) and record["refs"].get(symbolic) == record["head"],
                "Invalid source HEAD metadata")
    require(names == sorted(set(names)), "Duplicate or unordered source repository labels")
    return records


def exact_read(stream, size):
    blocks, remaining = [], size
    while remaining:
        block = stream.read(min(BLOCK, remaining))
        require(block, "Truncated source tar stream")
        blocks.append(block)
        remaining -= len(block)
    return b"".join(blocks)


def read_source_tar(stream, directory, expected_manifest_hash, maximum_bytes, reserve_bytes):
    """Parse fixed USTAR records; never extract paths, links, config files or identities."""
    require(SHA256.fullmatch(expected_manifest_hash), "Trusted inner manifest digest required")
    bundle_budget = Budget(directory, maximum_bytes, reserve_bytes)
    records, expected_names, seen, raw_size = None, [], [], 0
    while True:
        header = exact_read(stream, 512)
        raw_size += 512
        if header == b"\0" * 512:
            require(exact_read(stream, 512) == b"\0" * 512, "Incomplete tar end markers")
            raw_size += 512
            for block in iter(lambda: stream.read(BLOCK), b""):
                raw_size += len(block)
                require(not block.strip(b"\0") and raw_size <= maximum_bytes + MAX_METADATA + 4 * 1024 * 1024,
                        "Unexpected trailing tar content or excessive padding")
            require(raw_size % tarfile.RECORDSIZE == 0 and seen == expected_names and records is not None,
                    "Incomplete or non-canonical source archive")
            return records
        require(header[257:263] == b"ustar\0" and header[263:265] == b"00", "Only fixed USTAR members are allowed")
        try:
            item = tarfile.TarInfo.frombuf(header, "utf-8", "strict")
        except (tarfile.TarError, ValueError):
            raise RuntimeError("Invalid source tar header") from None
        require(item.isreg() and not item.linkname and not item.pax_headers and not item.uname and not item.gname and item.name not in seen and
                item.mode == 0o600 and item.uid == 0 and item.gid == 0 and item.mtime == 0,
                "Only unique regular source artifacts are allowed")
        require(type(item.size) is int and 0 < item.size <= maximum_bytes, "Invalid tar member length")
        if records is None:
            require(item.name == "source-manifest.json" and item.size <= MAX_METADATA, "Source manifest must be first")
            data = exact_read(stream, item.size)
            require(hashlib.sha256(data).hexdigest() == expected_manifest_hash, "Inner manifest SHA-256 mismatch")
            records = validate_source_manifest(strict_json(data), maximum_bytes)
            expected_names = ["source-manifest.json"] + ["bundles/" + record["name"] + ".bundle" for record in records]
        else:
            require(len(seen) < len(expected_names) and item.name == expected_names[len(seen)],
                    "Unexpected or reordered source archive member")
            record = records[len(seen) - 1]
            require(item.size == record["bytes"], "Bundle byte count differs from authenticated manifest")
            target = directory / (record["name"] + ".bundle")
            digest, remaining = hashlib.sha256(), item.size
            with open(target, "xb") as output:
                os.chmod(target, 0o600)
                while remaining:
                    block = exact_read(stream, min(BLOCK, remaining))
                    bundle_budget.take(len(block))
                    output.write(block)
                    digest.update(block)
                    remaining -= len(block)
                output.flush()
                os.fsync(output.fileno())
            require(digest.hexdigest() == record["sha256"], "Source bundle SHA-256 mismatch")
        seen.append(item.name)
        raw_size += item.size
        padding = (-item.size) % 512
        if padding:
            require(exact_read(stream, padding) == b"\0" * padding, "Invalid source tar padding")
            raw_size += padding


def decrypt_source(age, identity, ciphertext, transfer, scratch, maximum_bytes, reserve_bytes, timeout):
    # The identity's contents are handled only by official age. Never open/hash/log it.
    child = start_child([str(age), "--decrypt", "--identity", str(identity)],
                             stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    errors = []
    def feed():
        digest, count = hashlib.sha256(), 0
        try:
            with open(ciphertext, "rb") as source:
                for block in iter(lambda: source.read(BLOCK), b""):
                    count += len(block)
                    require(count <= transfer["archive"]["bytes"], "Ciphertext grew during verification")
                    digest.update(block)
                    child.stdin.write(block)
            require(count == transfer["archive"]["bytes"] and digest.hexdigest() == transfer["archive"]["sha256"],
                    "Ciphertext changed during verification")
        except Exception:
            errors.append(True)
        finally:
            try:
                child.stdin.close()
            except OSError:
                errors.append(True)
    writer = threading.Thread(target=feed, daemon=True)
    timer = threading.Timer(timeout, stop_child, args=(child,))
    timer.start()
    writer.start()
    try:
        records = read_source_tar(child.stdout, scratch, transfer["sourceManifestSha256"], maximum_bytes, reserve_bytes)
        code = child.wait()
        writer.join(timeout=5)
        require(code == 0 and not errors and not writer.is_alive(), "Full age authentication failed")
        # No Git parsing/fetching occurs before EOF, matching hashes and age exit 0.
        return records
    finally:
        timer.cancel()
        if child.poll() is None:
            stop_child(child)
        child.wait()
        child.stdout.close()
        writer.join(timeout=5)


def restore_bundles(git, scratch, records, timeout, maximum_bytes, reserve_bytes):
    empty_templates = scratch / "empty-templates"
    empty_templates.mkdir(mode=0o777 if os.name == "nt" else 0o700)
    reports = []
    def disk_guard():
        size = 0
        for current, directories, files in os.walk(scratch, followlinks=False):
            for name in directories + files:
                file = Path(current) / name
                try:
                    info = file.lstat()
                except FileNotFoundError:
                    continue  # Git may atomically rename its own lock/pack files.
                require(not stat.S_ISLNK(info.st_mode) and not getattr(info, "st_file_attributes", 0) & 0x400,
                        "Unexpected link in fresh bare restore")
                if stat.S_ISREG(info.st_mode):
                    size += info.st_size
                    require(size <= maximum_bytes * 3 + 16 * 1024 * 1024, "Bare restore byte budget exceeded")
        require(shutil.disk_usage(scratch).free >= reserve_bytes, "Bare restore free-space reserve reached")
    for record in records:
        bundle, bare = scratch / (record["name"] + ".bundle"), scratch / (record["name"] + ".git")
        require(not bare.exists() and bundle.is_file() and not bundle.is_symlink(), "Expected a fresh private restore target")
        bare.mkdir(mode=0o777 if os.name == "nt" else 0o700)
        git_output(git, bare, ["init", "--bare", "--template=" + str(empty_templates)])
        git_output(git, bare, ["bundle", "verify", str(bundle)])
        git_output(git, bare, ["fetch", "--no-tags", "--no-write-fetch-head", "--keep", str(bundle),
                             "+refs/*:refs/*", "HEAD"], local_fetch=True, timeout=timeout, disk_guard=disk_guard)
        if record["symbolicHead"] is not None:
            git_output(git, bare, ["symbolic-ref", "HEAD", record["symbolicHead"]])
        else:
            git_output(git, bare, ["update-ref", "--no-deref", "HEAD", record["head"]])
        expected = {key: record[key] for key in ("head", "symbolicHead", "refs")}
        require(references(git, bare) == expected, "Restored HEAD or refs do not match the authenticated source inventory")
        git_output(git, bare, ["fsck", "--full", "--strict"], timeout=timeout, disk_guard=disk_guard)
        reports.append({"name": record["name"], "head": record["head"], "refCount": len(record["refs"]),
                        "bundleRestore": "verified-fresh-bare", "gitFsck": "verified",
                        "dirtyCount": record.get("dirtyCount"), "dirtyCountStatus": record.get("dirtyCountStatus")})
    return reports


def verify(args):
    directory = private_directory(args.directory)
    scratch_root = private_directory(args.scratch_root)
    identity = canonical_path(args.identity)
    outside_git(identity)
    require(identity.parent != directory and directory not in identity.parents and
            identity.parent != scratch_root and scratch_root not in identity.parents,
            "Identity must stay outside ciphertext and scratch directories")
    age, git = reviewed_age(args.age, args.age_sha256), tool_path(args.git)
    require(directory not in git.parents and scratch_root not in git.parents and
            directory not in age.parents and scratch_root not in age.parents,
            "Reviewed tools must stay outside archive and restore scratch directories")
    transfer_path = canonical_path(directory / "source-transfer.json")
    require(transfer_path.stat().st_size <= MAX_METADATA and SHA256.fullmatch(args.expected_transfer_sha256),
            "Bounded manifest and independent trusted SHA-256 required")
    data = transfer_path.read_bytes()
    require(hashlib.sha256(data).hexdigest() == args.expected_transfer_sha256, "Transfer manifest SHA-256 mismatch")
    transfer = strict_json(data)
    require(transfer.get("schema") == SCHEMA and transfer.get("sourceCaptureComplete") is True and
            transfer.get("scope") == "committed-git-history-only" and
            all(transfer.get(key) is False for key in ("workingTreeContentCaptured", "serverCaptureComplete", "applicationDataCaptured")),
            "This is not a completed committed-source snapshot")
    archive = transfer.get("archive", {})
    require(archive.get("name") == "sources.age" and type(archive.get("bytes")) is int and
            0 < archive["bytes"] <= args.maximum_bytes and SHA256.fullmatch(archive.get("sha256", "")),
            "Invalid ciphertext artifact metadata")
    ciphertext = canonical_path(directory / "sources.age")
    require(ciphertext.stat().st_size == archive["bytes"] and digest_file(ciphertext) == archive["sha256"],
            "Ciphertext size or SHA-256 mismatch")
    report = Path(args.report).absolute()
    require(re.fullmatch(r"[a-zA-Z0-9._-]+\.json", report.name) and not report.exists() and not report.is_symlink(),
            "Choose a new JSON verification report")
    require(report.name.split('.', 1)[0].upper() not in RESERVED_NAMES, "Unsafe report filename")
    private_directory(report.parent)
    require(shutil.disk_usage(scratch_root).free >= args.maximum_bytes * 3 + args.reserve_bytes + 16 * 1024 * 1024,
            "Scratch must hold the reviewed maximum plus fresh bare restores and free reserve")
    scratch = fresh_private(scratch_root, "source-verify-")
    try:
        records = decrypt_source(age, identity, ciphertext, transfer, scratch,
                                 args.maximum_bytes, args.reserve_bytes, args.timeout_seconds)
        require(len(records) == transfer.get("repositoryCount"), "Repository count mismatch")
        results = restore_bundles(git, scratch, records, args.timeout_seconds,
                                 args.maximum_bytes, args.reserve_bytes)
        result = {"schema": SCHEMA, "snapshotId": transfer["snapshotId"],
                  "verifiedUtc": datetime.now(timezone.utc).isoformat(), "ciphertextHashes": "verified",
                  "fullAgeAuthentication": "verified", "strictSourceTar": "verified", "repositories": results,
                  "trustedTransferSha256": args.expected_transfer_sha256, "workingTreeContentCaptured": False,
                  "serverCaptureComplete": False, "applicationDataCaptured": False,
                  "applicationRestoreVerification": "not-run"}
    finally:
        remove_scratch(scratch, scratch_root)
    atomic_file(report, encoded_json(result))
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="operation", required=True)
    capture_parser = commands.add_parser("capture", help="Encrypt explicitly named local committed Git histories")
    capture_parser.add_argument("--repo", nargs=2, action="append", required=True, metavar=("NAME", "DIRECTORY"))
    capture_parser.add_argument("--output-directory", required=True)
    capture_parser.add_argument("--recipient-sha256", required=True)
    verify_parser = commands.add_parser("verify", help="Owner-only full authentication and fresh bare restore/fsck")
    verify_parser.add_argument("--directory", required=True)
    verify_parser.add_argument("--expected-transfer-sha256", required=True)
    verify_parser.add_argument("--identity", required=True, help="Only the private path is passed to official age")
    verify_parser.add_argument("--report", required=True)
    for subparser in (capture_parser, verify_parser):
        subparser.add_argument("--scratch-root", required=True)
        subparser.add_argument("--age", required=True, help="Reviewed official age v1.3.2 executable")
        subparser.add_argument("--age-sha256", required=True, help="Independently reviewed executable digest")
        subparser.add_argument("--git", required=True, help="Explicit reviewed local Git executable")
        subparser.add_argument("--maximum-bytes", type=int, required=True)
        subparser.add_argument("--reserve-bytes", type=int, required=True)
        subparser.add_argument("--timeout-seconds", type=int, default=3600)
    capture_parser.add_argument("--maximum-worktree-entries", type=int, default=1000000)
    args = parser.parse_args()
    try:
        require(args.maximum_bytes > 0 and args.reserve_bytes > 0 and 0 < args.timeout_seconds <= 86400,
                "Invalid explicit resource bounds")
        require(Path(args.git).is_absolute() and Path(args.age).is_absolute(),
                "Use explicit absolute reviewed tool paths")
        result = capture(args) if args.operation == "capture" else verify(args)
        if args.operation == "capture":
            print("Committed-source snapshot published: " + result["snapshotId"])
            print("Record independently, trusted transfer SHA-256: " + result["trustedTransferSha256"])
        else:
            print("Committed-source bundles authenticated, restored into fresh bare repositories and fsck verified.")
        print("Working changes, full server/application capture and application restore remain uncompleted.")
        return 0
    except (RuntimeError, OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError, tarfile.TarError):
        print("Source snapshot operation failed; no successful verification is reported. Check private inputs and bounds.", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
