#!/usr/bin/env python3
"""Verify downloaded ciphertext and optionally authenticate/decode it without extraction."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import threading

from recovery_common import age_version, require, verify_chunks, write_json


def decrypt_archive(directory, archive, age, identity, check_tar=False):
    """Stream ordered ciphertext to age; release no plaintext files or console output."""
    process = subprocess.Popen([age, "--decrypt", "--identity", str(identity)],
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE if check_tar else subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL)
    errors = []
    def feed():
        try:
            total_hash, total = hashlib.sha256(), 0
            for part in archive["parts"]:
                part_hash, part_bytes = hashlib.sha256(), 0
                with open(Path(directory) / part["name"], "rb") as stream:
                    for block in iter(lambda: stream.read(1024 * 1024), b""):
                        part_hash.update(block)
                        total_hash.update(block)
                        part_bytes += len(block)
                        total += len(block)
                        process.stdin.write(block)
                if part_bytes != part["bytes"] or part_hash.hexdigest() != part["sha256"]:
                    errors.append(True)
            if total != archive["bytes"] or total_hash.hexdigest() != archive["sha256"]:
                errors.append(True)
            process.stdin.close()
        except (BrokenPipeError, OSError):
            errors.append(True)
            try:
                process.stdin.close()
            except (BrokenPipeError, OSError):
                pass
    writer = threading.Thread(target=feed, daemon=True)
    writer.start()
    tar = None
    try:
        if check_tar:
            tar = subprocess.Popen(["tar", "--list", "--file=-"], stdin=process.stdout,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            process.stdout.close()
            require(tar.wait() == 0, "Decrypted tar structure check failed")
        code = process.wait()
        writer.join()
        require(code == 0 and not errors, "Full age authentication/decryption failed")
    finally:
        for child in (tar, process):
            if child is not None:
                if child.poll() is None:
                    child.kill()
                child.wait()
        writer.join(timeout=5)


def verify_set(directory, expected_hash, age=None, identity=None, check_tar=False):
    directory = Path(directory)
    manifest_path = directory / "transfer-manifest.json"
    require(re.fullmatch(r"[0-9a-f]{64}", expected_hash) is not None, "A trusted manifest SHA-256 is required")
    require(manifest_path.is_file() and not manifest_path.is_symlink(), "Missing manifest or symlink")
    encoded = manifest_path.read_bytes()
    require(hashlib.sha256(encoded).hexdigest() == expected_hash, "Transfer manifest does not match trusted SHA-256")
    manifest = json.loads(encoded)
    verify_chunks(directory, manifest)
    require(not check_tar or identity is not None, "Tar verification requires an owner-controlled identity")
    if identity is not None:
        age_version(age)
        for archive in manifest["archives"]:
            decrypt_archive(directory, archive, age, identity,
                            check_tar and archive["label"].startswith("filesystem-"))
    return {"schemaVersion": 1, "captureId": manifest["captureId"],
            "verifiedUtc": datetime.now(timezone.utc).isoformat(), "ciphertextHashes": "verified",
            "fullAgeAuthentication": "verified" if identity else "not-run",
            "tarStructure": "verified" if check_tar else "not-run",
            "restoreVerification": "not-run", "applicationConsistencyVerified": False,
            "trustedManifestSha256": expected_hash}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory", required=True)
    parser.add_argument("--expected-manifest-sha256", required=True,
                        help="Hash recorded independently at capture, not copied from an untrusted download")
    parser.add_argument("--identity", help="Only on an owner-controlled recovery machine; never on Kamatera")
    parser.add_argument("--age", default="age")
    parser.add_argument("--check-tar", action="store_true", help="Stream decrypted filesystems through tar -t")
    parser.add_argument("--report", required=True, help="New non-secret JSON verification report")
    args = parser.parse_args()
    try:
        report = verify_set(args.directory, args.expected_manifest_sha256, args.age, args.identity, args.check_tar)
        write_json(args.report, report)
        print("Requested integrity checks passed. Application restore verification has NOT been run.")
    except (RuntimeError, OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        print(str(error) if type(error) is RuntimeError else "Verification failed; no successful report written.",
              file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
