#!/usr/bin/env python3
"""Linux root-only, read-only source capture; tar -> age -> bounded ciphertext chunks."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import sys
import threading
import uuid

from recovery_common import age_version, digest_file, fsync_directory, require, split_ciphertext, write_json

PSEUDO = {"proc", "sysfs", "devtmpfs", "devpts", "cgroup", "cgroup2", "securityfs",
          "pstore", "debugfs", "tracefs", "configfs", "mqueue", "hugetlbfs", "fusectl",
          "binfmt_misc", "ramfs", "tmpfs", "autofs"}


def unescape_mount(value):
    return re.sub(r"\\([0-7]{3})", lambda match: chr(int(match[1], 8)), value)


def mount_inventory():
    result = []
    for line in Path("/proc/self/mountinfo").read_text().splitlines():
        left, right = line.split(" - ", 1)
        fields, details = left.split(), right.split()
        result.append({"id": fields[0], "parent": fields[1], "device": fields[2],
                       "root": unescape_mount(fields[3]), "target": unescape_mount(fields[4]),
                       "filesystem": details[0], "source": unescape_mount(details[1])})
    return result


def mount_fingerprint(mounts):
    return hashlib.sha256(json.dumps(mounts, sort_keys=True).encode()).hexdigest()


def output_exclusion_paths(mounts, destination):
    """Map the ciphertext output subtree through same-device bind-mount aliases."""
    output = PurePosixPath(destination.as_posix())
    owners = [mount for mount in mounts if PurePosixPath(mount["target"]) == output or
              PurePosixPath(mount["target"]) in output.parents]
    require(owners, "Output directory has no inventoried owning mount")
    owner = max(owners, key=lambda mount: len(PurePosixPath(mount["target"]).parts))
    underlying = PurePosixPath(owner["root"]) / output.relative_to(PurePosixPath(owner["target"]))
    exclusions = {output}
    for mount in mounts:
        if mount["device"] != owner["device"]:
            continue
        root, target = PurePosixPath(mount["root"]), PurePosixPath(mount["target"])
        if root == underlying or underlying in root.parents:
            # This entire mount aliases content inside the excluded output subtree.
            exclusions.add(target)
        elif root in underlying.parents:
            exclusions.add(target / underlying.relative_to(root))
    return sorted(str(path) for path in exclusions)


def linux_root():
    require(sys.platform.startswith("linux") and os.geteuid() == 0,
            "Run on the authorized Linux source host as root")


def inventory(args):
    linux_root()
    destination = Path(args.output_directory).resolve(strict=True)
    require(destination.is_dir(), "Output directory must already exist")
    mounts = mount_inventory()
    template = {"schemaVersion": 1, "reviewed": False, "outputDirectory": str(destination),
                "recipientFile": "/root/kamatera.pub", "recipientSha256": "REVIEW_AND_FILL",
                "minimumFreeReserveBytes": None, "maximumEncryptedBytes": None,
                "chunkBytes": 1024 ** 3, "mountFingerprint": mount_fingerprint(mounts),
                "mounts": mounts, "mountDecisions": [
                    {"id": m["id"], "action": "REVIEW", "reason": ""} for m in mounts],
                "outputExclusionPaths": output_exclusion_paths(mounts, destination),
                "requiredArtifacts": [], "nativeBackups": [],
                "consistency": "live-filesystem-not-application-consistent",
                "consistencyNotes": "REVIEW: describe native dumps/snapshots and their exact scope"}
    template["freeBytesAtInventory"] = shutil.disk_usage(destination).free
    os.umask(0o077)
    write_json(args.plan_output, template)
    print("Private preflight template written. Review every mount and fill all required inputs.")


def validate(plan):
    require(plan.get("schemaVersion") == 1 and plan.get("reviewed") is True,
            "A reviewed preflight is required")
    require(plan.get("consistency") == "live-filesystem-not-application-consistent",
            "This live tar capture cannot claim application consistency")
    require(len(plan.get("consistencyNotes", "")) >= 12 and "REVIEW" not in plan["consistencyNotes"],
            "Describe the actual consistency limitations")
    mounts = mount_inventory()
    require(plan["mounts"] == mounts and plan["mountFingerprint"] == mount_fingerprint(mounts),
            "Mount inventory changed; re-inventory and review before capture")
    decisions = plan["mountDecisions"]
    require(len(decisions) == len(mounts) and len({d["id"] for d in decisions}) == len(mounts),
            "Every mount requires exactly one explicit decision")
    by_id = {m["id"]: m for m in mounts}
    included = []
    for decision in decisions:
        require(decision["id"] in by_id and len(decision.get("reason", "")) >= 8,
                "Every mount needs a reviewed reason")
        mount = by_id[decision["id"]]
        action = decision["action"]
        require(action in {"include", "exclude-pseudo", "exclude-intentional"}, "Unreviewed mount")
        if action == "exclude-pseudo":
            require(mount["filesystem"] in PSEUDO, "Non-pseudo filesystem excluded as pseudo")
        if action == "include":
            require(mount["filesystem"] not in PSEUDO, "Pseudo filesystems cannot be tar captured")
            require(Path(mount["target"]).is_dir(), "Included mount is not a directory")
            included.append(mount)
    require(any(m["target"] == "/" for m in included), "Root filesystem must be included")
    require(len({m["target"] for m in mounts}) == len(mounts),
            "Overmounted duplicate targets need a separately reviewed capture method")
    for key in ("minimumFreeReserveBytes", "maximumEncryptedBytes", "chunkBytes"):
        require(type(plan[key]) is int and plan[key] > 0, "Positive reviewed byte budgets required")
    require(plan["chunkBytes"] <= 1024 ** 3, "Release chunks must be at most 1 GiB")
    destination = Path(plan["outputDirectory"]).resolve(strict=True)
    require(destination.is_dir() and str(destination) != "/", "Invalid output directory")
    exclusions = output_exclusion_paths(mounts, destination)
    require(plan.get("outputExclusionPaths") == exclusions, "Review the exact output and bind-alias exclusions")
    for mount in included:
        target = PurePosixPath(mount["target"])
        require(not any(target == PurePosixPath(path) or PurePosixPath(path) in target.parents
                        for path in exclusions),
                "Included mount is wholly inside the output subtree or a bind alias; relocate output or exclude it explicitly")
    require(shutil.disk_usage(destination).free >=
            plan["minimumFreeReserveBytes"] + plan["maximumEncryptedBytes"],
            "Insufficient free disk for maximum encrypted output plus reserved free disk")
    recipient = Path(plan["recipientFile"]).resolve(strict=True)
    recipient_bytes = recipient.read_bytes()
    require(hashlib.sha256(recipient_bytes).hexdigest() == plan["recipientSha256"],
            "Public recipient fingerprint changed")
    lines = [line.strip() for line in recipient_bytes.decode().splitlines()
             if line.strip() and not line.startswith("#")]
    require(len(lines) == 1 and re.fullmatch(
            r"age1[ac-hj-np-z02-9]{58}|age1pq1[ac-hj-np-z02-9]+", lines[0]) is not None,
            "Provide exactly one reviewed native age public recipient")
    artifacts = plan["requiredArtifacts"]
    require(artifacts and {a["role"] for a in artifacts} >= {"binary", "configuration"},
            "Explicit exact binary and configuration artifact paths are required")
    for artifact in artifacts:
        require(artifact["role"] in {"binary", "configuration", "native-data"}, "Invalid artifact role")
        path = Path(artifact["path"])
        require(path.is_absolute() and path.is_file() and not path.is_symlink(),
                "Required artifact must be an absolute regular file, not a symlink")
        require(path == path.resolve(strict=True),
                "Resolve symlink parent directories and normalize every required artifact path")
        owner = max((m for m in mounts if path == Path(m["target"]) or
                     Path(m["target"]) in path.parents), key=lambda m: len(m["target"]))
        require(owner in included and not any(PurePosixPath(item) == PurePosixPath(path.as_posix()) or
                PurePosixPath(item) in PurePosixPath(path.as_posix()).parents for item in exclusions),
                "Required artifact is excluded or inside capture output")
        artifact["sha256BeforeCapture"] = digest_file(path)
        artifact["bytesBeforeCapture"] = path.stat().st_size
    require(isinstance(plan["nativeBackups"], list) and plan["nativeBackups"],
            "Record native backup status for each discovered data service explicitly")
    for backup in plan["nativeBackups"]:
        require(backup.get("application") and backup.get("engine") and backup.get("scope") and
                backup.get("status") in {"captured", "not-captured"}, "Incomplete native backup inventory")
        if backup["status"] == "captured":
            require(backup.get("completedUtc") and any(a["role"] == "native-data" and
                    a["path"] == backup.get("path") for a in artifacts),
                    "Captured native backup needs a timestamp and a required native-data artifact")
        else:
            require(len(backup.get("reason", "")) >= 8, "Missing native backup needs an explicit reason")
    # Pin the public recipient in memory; do not reopen a mutable recipient file per archive.
    return mounts, included, destination, lines[0]


def tar_command(target, mounts, destination):
    command = ["tar", "--create", "--file=-", "--format=pax", "--numeric-owner", "--acls",
               "--xattrs", "--xattrs-include=*", "--selinux", "--sparse", "--one-file-system",
               "--atime-preserve=system", "--anchored", "--no-wildcards"]
    base = PurePosixPath(target)
    exclusions = [PurePosixPath(m["target"]) for m in mounts if m["target"] != target]
    exclusions.extend(PurePosixPath(path) for path in output_exclusion_paths(mounts, destination))
    for path in exclusions:
        if base in path.parents:
            command.append("--exclude=./" + str(path.relative_to(base)))
    return command + ["--directory", target, "--", "."]


def capture(args):
    linux_root()
    os.umask(0o077)
    age_version(args.age)
    require(b"GNU tar" in subprocess.check_output(["tar", "--version"]), "GNU tar is required")
    plan = json.loads(Path(args.plan).read_text())
    mounts, included, destination, recipient = validate(plan)
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ") + "-" + uuid.uuid4().hex[:8]
    partial = destination / (stamp + ".partial")
    partial.mkdir(mode=0o700)
    budget = {"written": 0, "maximum": plan["maximumEncryptedBytes"],
              "reserve": plan["minimumFreeReserveBytes"]}
    archives, diagnostics = [], []
    try:
        for index, mount in enumerate(included):
            require(mount_inventory() == mounts, "Mount inventory changed during capture")
            label = f"filesystem-{index:03d}"
            tar = subprocess.Popen(tar_command(mount["target"], mounts, destination),
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            # Consume diagnostics without exposing paths/secrets in console or plaintext files.
            warning_hash, warning_bytes = hashlib.sha256(), [0]
            def drain():
                for block in iter(lambda: tar.stderr.read(65536), b""):
                    warning_hash.update(block)
                    warning_bytes[0] += len(block)
            thread = threading.Thread(target=drain, daemon=True)
            thread.start()
            age = None
            try:
                age = subprocess.Popen([args.age, "--encrypt", "--recipient", recipient],
                                       stdin=tar.stdout, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                tar.stdout.close()
                record = split_ciphertext(age.stdout, partial, label, plan["chunkBytes"], budget)
                age_code, tar_code = age.wait(), tar.wait()
                thread.join()
                require(age_code == 0 and tar_code == 0, "tar or age failed; capture is incomplete")
            finally:
                for process in (age, tar):
                    if process is None:
                        continue
                    if process.poll() is None:
                        process.kill()
                    process.wait()
            archives.append(record)
            diagnostics.append({"archive": label, "mountId": mount["id"], "target": mount["target"],
                                "tarExitCode": tar_code, "diagnosticBytes": warning_bytes[0],
                                "diagnosticSha256": warning_hash.hexdigest()})
        require(mount_inventory() == mounts, "Mount inventory changed during capture")
        for artifact in plan["requiredArtifacts"]:
            artifact["sha256AfterCapture"] = digest_file(artifact["path"])
            require(artifact["sha256BeforeCapture"] == artifact["sha256AfterCapture"],
                    "Required artifact changed during capture; re-plan a consistent capture")
        metadata = {"schemaVersion": 1, "plan": plan, "diagnostics": diagnostics,
                    "captureStartedUtc": stamp, "captureFinishedUtc": datetime.now(timezone.utc).isoformat(),
                    "restoreVerification": "not-run", "bootableImage": False,
                    "filesystemCoverage": "reviewed-visible-mounted-trees-with-explicit-exclusions",
                    "nativeBackupRestoreVerification": "not-run",
                    "warning": "Live filesystem tar is not application consistent. No service was stopped."}
        age = subprocess.Popen([args.age, "-e", "--recipient", recipient], stdin=subprocess.PIPE,
                               stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        encoded = json.dumps(metadata, sort_keys=True).encode()
        writer = threading.Thread(target=lambda: (age.stdin.write(encoded), age.stdin.close()), daemon=True)
        writer.start()
        try:
            archives.append(split_ciphertext(age.stdout, partial, "metadata", plan["chunkBytes"], budget))
            writer.join()
            require(age.wait() == 0, "Metadata encryption failed")
        finally:
            if age.poll() is None:
                age.kill()
            age.wait()
        manifest = {"schemaVersion": 1, "captureComplete": True, "captureId": stamp,
                    "ageVersion": "v1.3.2", "consistency": plan["consistency"],
                    "applicationConsistencyVerified": False, "restoreVerification": "not-run",
                    "filesystemCoverage": "reviewed-visible-mounted-trees-with-explicit-exclusions",
                    "intentionalMountExclusionsPresent": any(d["action"] == "exclude-intentional"
                                                           for d in plan["mountDecisions"]),
                    "tarDiagnosticsPresent": any(d["diagnosticBytes"] for d in diagnostics),
                    "recipientFileSha256": plan["recipientSha256"], "archives": archives}
        write_json(partial / "transfer-manifest.json", manifest)
        with open(partial / "SHA256SUMS", "x", encoding="ascii") as checksum_file:
            for archive in archives:
                for part in archive["parts"]:
                    checksum_file.write(f"{part['sha256']}  {part['name']}\n")
            checksum_file.write(f"{digest_file(partial / 'transfer-manifest.json')}  transfer-manifest.json\n")
            checksum_file.flush()
            os.fsync(checksum_file.fileno())
        require(shutil.disk_usage(destination).free >= plan["minimumFreeReserveBytes"],
                "Free disk reserve was consumed before publication; capture remains incomplete")
        fsync_directory(partial)
        final = destination / stamp
        os.rename(partial, final)  # Same filesystem: completed set appears atomically.
        fsync_directory(destination)
        print("Encrypted capture set published locally. Restore verification has NOT been run.")
    except BaseException:
        # Retain ciphertext only for explicit operator review; never publish as a complete capture.
        print("Capture failed or publication durability was not confirmed. Review output before any transfer.", file=sys.stderr)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    preflight = sub.add_parser("inventory")
    preflight.add_argument("--output-directory", required=True)
    preflight.add_argument("--plan-output", required=True)
    preflight.set_defaults(function=inventory)
    run = sub.add_parser("capture")
    run.add_argument("--plan", required=True)
    run.add_argument("--age", default="age")
    run.set_defaults(function=capture)
    args = parser.parse_args()
    try:
        args.function(args)
    except (RuntimeError, OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        # Exception messages from subprocesses/path libraries can contain sensitive paths.
        if type(error) is RuntimeError:
            print(str(error), file=sys.stderr)
        else:
            print("Capture/preflight failed; review the private plan and local prerequisites.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
