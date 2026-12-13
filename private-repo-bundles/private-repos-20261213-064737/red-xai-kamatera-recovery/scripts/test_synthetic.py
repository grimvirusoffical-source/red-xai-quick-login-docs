#!/usr/bin/env python3
"""Synthetic fixtures only. Generates disposable identities outside this repository."""
import argparse
from contextlib import redirect_stderr, redirect_stdout
import copy
import hashlib
import io
import json
from pathlib import Path, PurePosixPath
import subprocess
import sys
import tarfile
import tempfile
import threading
from types import SimpleNamespace
from unittest import mock

from recovery_common import age_version, digest_file, split_ciphertext, verify_chunks, write_json
from verify_capture import decrypt_archive, verify_set
import capture_linux
from capture_linux import output_exclusion_paths, tar_command


def expect_failure(function):
    try:
        function()
    except RuntimeError:
        return
    raise AssertionError("Expected a fail-closed rejection")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--age", required=True)
    parser.add_argument("--age-keygen", required=True)
    args = parser.parse_args()
    age_version(args.age)
    age_version(args.age_keygen)
    with tempfile.TemporaryDirectory(prefix="synthetic-recovery-") as scratch:
        base = Path(scratch)
        identity, wrong_identity, recipient = base / "test-identity.txt", base / "wrong-identity.txt", base / "test.pub"
        for key in (identity, wrong_identity):
            subprocess.run([args.age_keygen, "-o", str(key)], stdout=subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL, check=True)
        recipient.write_bytes(subprocess.check_output([args.age_keygen, "-y", str(identity)]))
        sentinel = b"SYNTHETIC-NOT-A-REAL-SECRET-591fea7d"
        payload = io.BytesIO()
        with tarfile.open(fileobj=payload, mode="w", format=tarfile.PAX_FORMAT) as archive:
            for name, data, mode in [("etc/fixture.env", sentinel, 0o600),
                                     ("opt/bin/fixture", b"#!/bin/sh\nexit 0\n", 0o755)]:
                item = tarfile.TarInfo(name)
                item.uid, item.gid, item.mode, item.size = 1234, 4321, mode, len(data)
                item.pax_headers = {"SCHILY.xattr.user.fixture": "synthetic"}
                archive.addfile(item, io.BytesIO(data))
            link = tarfile.TarInfo("opt/bin/fixture-link")
            link.type, link.linkname = tarfile.SYMTYPE, "fixture"
            archive.addfile(link)
        plaintext = payload.getvalue()
        process = subprocess.Popen([args.age, "-e", "-R", str(recipient)], stdin=subprocess.PIPE,
                                   stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        writer = threading.Thread(target=lambda: (process.stdin.write(plaintext), process.stdin.close()))
        writer.start()
        budget = {"written": 0, "maximum": 1024 ** 2, "reserve": 1}
        record = split_ciphertext(process.stdout, base, "filesystem-000", 1024, budget)
        writer.join()
        assert process.wait() == 0 and len(record["parts"]) > 1
        metadata_ciphertext = subprocess.run([args.age, "-e", "-R", str(recipient)],
                                            input=b'{"fixture":"synthetic-only"}', capture_output=True,
                                            check=True).stdout
        metadata = split_ciphertext(io.BytesIO(metadata_ciphertext), base, "metadata", 1024, budget)
        manifest = {"schemaVersion": 1, "captureComplete": True, "captureId": "synthetic-only",
                    "archives": [record, metadata]}
        write_json(base / "transfer-manifest.json", manifest)
        expected = digest_file(base / "transfer-manifest.json")
        verified = verify_set(base, expected, args.age, identity, True)
        assert verified["fullAgeAuthentication"] == "verified" and verified["restoreVerification"] == "not-run"
        joined = b"".join((base / p["name"]).read_bytes() for p in record["parts"])
        assert sentinel not in joined
        recovered = subprocess.run([args.age, "-d", "-i", str(identity)], input=joined,
                                   capture_output=True, check=True).stdout
        assert recovered == plaintext
        with tarfile.open(fileobj=io.BytesIO(recovered), mode="r:") as archive:
            item = archive.getmember("etc/fixture.env")
            assert (item.mode, item.uid, item.gid) == (0o600, 1234, 4321)
            assert item.pax_headers["SCHILY.xattr.user.fixture"] == "synthetic"
            assert archive.extractfile(item).read() == sentinel
            assert archive.getmember("opt/bin/fixture").mode == 0o755
            assert archive.getmember("opt/bin/fixture-link").issym()
        expect_failure(lambda: decrypt_archive(base, record, args.age, wrong_identity))
        expect_failure(lambda: verify_set(base, "0" * 64))
        reordered = copy.deepcopy(manifest)
        reordered["archives"][0]["parts"].reverse()
        expect_failure(lambda: verify_chunks(base, reordered))
        path = base / record["parts"][-1]["name"]
        original = path.read_bytes()
        path.write_bytes(original[:-1])
        expect_failure(lambda: verify_chunks(base, manifest))
        path.write_bytes(original)
        altered = bytearray(original)
        altered[-1] ^= 1
        path.write_bytes(altered)
        expect_failure(lambda: verify_chunks(base, manifest))
        # Bypass SHA checks deliberately: age must independently reject a corrupt final tag.
        corrupt_joined = b"".join((base / p["name"]).read_bytes() for p in record["parts"])
        age_corruption = subprocess.run([args.age, "-d", "-i", str(identity)], input=corrupt_joined,
                                        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        assert age_corruption.returncode != 0
        path.write_bytes(original)
        path.unlink()
        expect_failure(lambda: verify_chunks(base, manifest))
        path.write_bytes(original)
        expect_failure(lambda: split_ciphertext(io.BytesIO(b"fake-ciphertext"), base, "budget-fail", 10,
                                               {"written": 0, "maximum": 1, "reserve": 1}))
        with mock.patch("recovery_common.shutil.disk_usage", return_value=type("Disk", (), {"free": 1})()):
            expect_failure(lambda: split_ciphertext(io.BytesIO(b"fake-ciphertext"), base, "reserve-fail", 10,
                                                   {"written": 0, "maximum": 100, "reserve": 1}))
        mounts = [{"id": "1", "target": "/", "device": "8:1", "root": "/"},
                  {"id": "2", "target": "/data", "device": "8:2", "root": "/"},
                  {"id": "3", "target": "/proc", "device": "0:3", "root": "/"},
                  {"id": "4", "target": "/bind-root", "device": "8:1", "root": "/"},
                  {"id": "5", "target": "/bind-var", "device": "8:1", "root": "/var"}]
        command = tar_command("/", mounts,
                              PurePosixPath("/var/backups/encrypted"))
        assert "--exclude=./data" in command and "--exclude=./proc" in command
        assert "--exclude=./var/backups/encrypted" in command
        aliases = output_exclusion_paths(mounts, PurePosixPath("/var/backups/encrypted"))
        assert aliases == ["/bind-root/var/backups/encrypted", "/bind-var/backups/encrypted",
                           "/var/backups/encrypted"]
        bind_command = tar_command("/bind-var", mounts, PurePosixPath("/var/backups/encrypted"))
        assert "--exclude=./backups/encrypted" in bind_command
        for flag in ("--numeric-owner", "--acls", "--xattrs", "--selinux", "--one-file-system"):
            assert flag in command
        # Exercise capture publication gates with a synthetic tar producer. This is NOT Linux integration:
        # privilege/mount/plan checks and Linux directory fsync are mocked; age and ciphertext writes are real.
        actual_popen = subprocess.Popen
        for tar_exit in (1, 0):
            output = base / f"mock-capture-{tar_exit}"
            output.mkdir()
            plan = {"maximumEncryptedBytes": 1024 ** 2, "minimumFreeReserveBytes": 1,
                    "chunkBytes": 1024, "requiredArtifacts": [],
                    "mountDecisions": [{"id": mount["id"], "action": "include"} for mount in mounts],
                    "recipientSha256": digest_file(recipient),
                    "consistency": "live-filesystem-not-application-consistent"}
            plan_path = base / f"mock-plan-{tar_exit}.json"
            write_json(plan_path, plan)
            producers = []
            def fake_popen(command, **kwargs):
                if command[0] != "tar":
                    return actual_popen(command, **kwargs)
                producer = actual_popen([sys.executable, "-c",
                    "import sys; sys.stdout.buffer.write(sys.stdin.buffer.read()); sys.exit(" + str(tar_exit) + ")"],
                    stdin=subprocess.PIPE, **kwargs)
                def send_fixture():
                    producer.stdin.write(plaintext)
                    producer.stdin.close()
                feeder = threading.Thread(target=send_fixture, daemon=True)
                feeder.start()
                producers.append(feeder)
                return producer
            with mock.patch("capture_linux.linux_root"), \
                 mock.patch("capture_linux.validate", return_value=(mounts, [mounts[0]], output,
                                                                   recipient.read_text().strip())), \
                 mock.patch("capture_linux.mount_inventory", return_value=mounts), \
                 mock.patch("capture_linux.tar_command", return_value=["tar", "synthetic-producer"]), \
                 mock.patch("capture_linux.subprocess.check_output", return_value=b"GNU tar synthetic mock"), \
                 mock.patch("capture_linux.subprocess.Popen", side_effect=fake_popen), \
                 mock.patch("capture_linux.fsync_directory"), \
                 redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                invocation = lambda: capture_linux.capture(SimpleNamespace(plan=str(plan_path), age=args.age))
                if tar_exit:
                    expect_failure(invocation)
                else:
                    invocation()
            for producer in producers:
                producer.join()
            directories = list(output.iterdir())
            assert len(directories) == 1
            if tar_exit:
                assert directories[0].name.endswith(".partial")
                assert not (directories[0] / "transfer-manifest.json").exists()
            else:
                assert not directories[0].name.endswith(".partial")
                result = verify_set(directories[0], digest_file(directories[0] / "transfer-manifest.json"),
                                    args.age, identity, True)
                assert result["tarStructure"] == "verified" and result["restoreVerification"] == "not-run"
        print("PASS: synthetic encrypt/decrypt; tar content/mode/uid/gid/xattr metadata/symlink; ciphertext-only")
        print("PASS: hash mismatch, wrong key, reordered/missing/truncated/corrupt chunks, age final-tag rejection")
        print("PASS: byte budget/reserve rejection and nested-mount/output/bind-alias exclusions")
        print("PASS: mocked capture rejects tar failure without publishing; successful synthetic stream publishes and verifies")
        print("NOT TESTED: Linux root capture, real xattr restoration, mounted data, live databases, application restore")


if __name__ == "__main__":
    main()
