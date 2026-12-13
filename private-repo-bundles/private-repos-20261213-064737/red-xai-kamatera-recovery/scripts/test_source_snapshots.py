"""Disposable Git/tar fixtures only; never uses a production identity or repository."""
import copy
import hashlib
import io
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock
from types import SimpleNamespace

import source_snapshots as source


class SourceSnapshots(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="redx-source-test-")
        self.root = Path(self.temporary.name).resolve()
        os.chmod(self.root, 0o700)
        self.addCleanup(self.temporary.cleanup)
        self.git = source.tool_path("git")
        self.repository = self.root / "fixture-repo"
        self.repository.mkdir()
        source.git_output(self.git, self.repository, ["init"])
        (self.repository / "source.txt").write_text("fixture committed source\n")
        (self.repository / ".gitignore").write_text(".env\n")
        source.git_output(self.git, self.repository, ["add", "--", "source.txt", ".gitignore"])
        source.git_output(self.git, self.repository,
                          ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                           "-c", "commit.gpgsign=false", "commit", "-m", "Synthetic fixture only"])
        self.scratch = self.root / "scratch"
        self.scratch.mkdir(mode=0o700)
        self.bundle = self.scratch / "fixture.bundle"

    def bundle_manifest(self):
        metadata = source.repository_metadata(self.git, self.repository, 100)
        record = source.make_bundle(self.git, self.repository, self.bundle,
                                    source.Budget(self.scratch, 1024 ** 2, 1), 30)
        manifest = source.source_manifest([{"name": "fixture", **metadata, **record}])
        tar = io.BytesIO()
        source.write_tar(tar, manifest, [("fixture", self.bundle)])
        return manifest, tar.getvalue()

    def unpack(self, data, manifest, name="quarantine"):
        directory = self.root / name
        directory.mkdir(mode=0o700)
        records = source.read_source_tar(io.BytesIO(data), directory,
            hashlib.sha256(source.encoded_json(manifest)).hexdigest(), 1024 ** 2, 1)
        return directory, records

    def test_committed_bundle_restores_all_refs_and_fsck_without_working_tree(self):
        source.git_output(self.git, self.repository, ["branch", "fixture-second"])
        source.git_output(self.git, self.repository, ["tag", "fixture-tag"])
        manifest, data = self.bundle_manifest()
        directory, records = self.unpack(data, manifest)
        report = source.restore_bundles(self.git, directory, records, 30, 1024 ** 2, 1)
        self.assertEqual(report[0]["head"], manifest["repositories"][0]["head"])
        self.assertEqual(report[0]["gitFsck"], "verified")
        self.assertFalse((directory / "fixture.git" / "source.txt").exists())
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:") as archive:
            self.assertEqual(archive.getnames(), ["source-manifest.json", "bundles/fixture.bundle"])
            self.assertTrue(all(item.isreg() for item in archive))
        self.assertFalse(manifest["serverCaptureComplete"])
        self.assertFalse(manifest["workingTreeContentCaptured"])
        self.assertNotIn(str(self.repository), source.encoded_json(manifest).decode())

    def test_linked_worktree_bundle_has_only_its_declared_head_and_refs(self):
        linked = self.root / "linked-worktree"
        source.git_output(self.git, self.repository,
                          ["worktree", "add", "-b", "linked-fixture", str(linked)])
        record = source.make_bundle(self.git, linked, self.bundle,
                                    source.Budget(self.scratch, 1024 ** 2, 1), 30)
        self.assertTrue(record["symbolicHead"].endswith("/linked-fixture"))

    def test_unavailable_working_metadata_is_unknown_without_traversal(self):
        unavailable = self.repository / "unavailable"
        unavailable.mkdir()
        original = Path.lstat
        def disappearing(path, *args, **kwargs):
            if path == unavailable:
                raise FileNotFoundError("Synthetic metadata race")
            return original(path, *args, **kwargs)
        with mock.patch.object(Path, "lstat", disappearing):
            metadata = source.repository_metadata(self.git, self.repository, 100)
        self.assertFalse(metadata["worktreeInventoryComplete"])
        self.assertIsNone(metadata["untrackedIncludingIgnoredCount"])

    def test_cleanup_handles_owned_readonly_git_objects_inside_checked_scratch(self):
        directory = self.root / "source-verify-readonly-fixture"
        directory.mkdir()
        file = directory / "fixture.pack"
        file.write_bytes(b"SYNTHETIC object fixture")
        os.chmod(file, 0o400)
        source.remove_scratch(directory, self.root)
        self.assertFalse(directory.exists())

    def test_metadata_counts_never_open_tracked_or_untracked_working_contents(self):
        tracked, ignored = self.repository / "source.txt", self.repository / ".env"
        tracked.write_text("fixture staged source\n")
        source.git_output(self.git, self.repository, ["add", "--", "source.txt"])
        tracked.write_text("fixture unstaged source\n")
        ignored.write_text("SYNTHETIC-NOT-A-REAL-SECRET\n")
        original = open
        def guard(value, *args, **kwargs):
            if not isinstance(value, int):
                self.assertNotIn(Path(value).resolve(), {tracked.resolve(), ignored.resolve(),
                                                        (self.repository / ".gitignore").resolve()})
            return original(value, *args, **kwargs)
        with mock.patch("builtins.open", side_effect=guard):
            metadata = source.repository_metadata(self.git, self.repository, 100)
        self.assertEqual(metadata["stagedPathCount"], 1)
        self.assertEqual(metadata["untrackedIncludingIgnoredCount"], 1)
        self.assertIsNone(metadata["dirtyCount"])
        self.assertIsNone(metadata["unstagedDirtyCount"])
        self.assertEqual(metadata["dirtyCountStatus"], "unknown-no-working-content-read")
        self.assertFalse(source.repository_metadata(self.git, self.repository, 1)["worktreeInventoryComplete"])

    def test_detached_head_and_ref_changes_are_handled_explicitly(self):
        source.git_output(self.git, self.repository, ["checkout", "--detach"])
        manifest, data = self.bundle_manifest()
        directory, records = self.unpack(data, manifest)
        source.restore_bundles(self.git, directory, records, 30, 1024 ** 2, 1)
        self.assertIsNone(source.references(self.git, directory / "fixture.git")["symbolicHead"])
        changed = copy.deepcopy(source.references(self.git, self.repository))
        changed["head"] = "0" * 40
        with mock.patch("source_snapshots.references", side_effect=[source.references(self.git, self.repository), changed]):
            with self.assertRaisesRegex(RuntimeError, "changed"):
                source.make_bundle(self.git, self.repository, self.scratch / "unstable.bundle",
                                   source.Budget(self.scratch, 1024 ** 2, 1), 30)

    def test_rejects_path_links_extra_files_duplicates_and_trailing_content(self):
        manifest, data = self.bundle_manifest()
        manifest_bytes = source.encoded_json(manifest)
        for index, evil in enumerate(["../escape", "/absolute", ".git/config", "identity.key", "source-manifest.json"]):
            archive = io.BytesIO()
            with tarfile.open(fileobj=archive, mode="w", format=tarfile.USTAR_FORMAT) as tar:
                for name, value in [("source-manifest.json", manifest_bytes), (evil, b"fixture")]:
                    item = tarfile.TarInfo(name)
                    item.mode, item.size = 0o600, len(value)
                    tar.addfile(item, io.BytesIO(value))
            with self.assertRaises(RuntimeError):
                self.unpack(archive.getvalue(), manifest, "invalid-" + str(index))
        for index, kind in enumerate([tarfile.SYMTYPE, tarfile.LNKTYPE, tarfile.DIRTYPE]):
            archive = io.BytesIO()
            with tarfile.open(fileobj=archive, mode="w", format=tarfile.USTAR_FORMAT) as tar:
                item = tarfile.TarInfo("source-manifest.json")
                item.mode, item.size = 0o600, len(manifest_bytes)
                tar.addfile(item, io.BytesIO(manifest_bytes))
                item = tarfile.TarInfo("bundles/fixture.bundle")
                item.type, item.mode, item.linkname = kind, 0o600, "../outside"
                tar.addfile(item)
            with self.assertRaises(RuntimeError):
                self.unpack(archive.getvalue(), manifest, "link-" + str(index))
        for index, altered in enumerate([data[:-1], data + b"hidden-content", data[:1024]]):
            with self.assertRaises(RuntimeError):
                self.unpack(altered, manifest, "truncated-" + str(index))
        self.assertFalse((self.root / "escape").exists())

    def test_hash_and_byte_budgets_fail_closed(self):
        manifest, data = self.bundle_manifest()
        bad = copy.deepcopy(manifest)
        bad["repositories"][0]["sha256"] = "0" * 64
        archive = io.BytesIO()
        source.write_tar(archive, bad, [("fixture", self.bundle)])
        with self.assertRaisesRegex(RuntimeError, "SHA-256"):
            self.unpack(archive.getvalue(), bad)
        with self.assertRaisesRegex(RuntimeError, "budget"):
            source.stream_file(io.BytesIO(b"fixture"), self.root / "budget.partial",
                               source.Budget(self.root, 1, 1))
        with mock.patch("source_snapshots.shutil.disk_usage", return_value=type("Disk", (), {"free": 1})()):
            with self.assertRaisesRegex(RuntimeError, "reserve"):
                source.Budget(self.root, 100, 1).take(1)
        with self.assertRaises(RuntimeError):
            source.strict_json(b'{"name":1,"name":2}')
        with self.assertRaises(RuntimeError):
            source.remove_scratch(self.root, self.root)
        with self.assertRaises(RuntimeError):
            source.outside_git(self.repository)

    def test_shell_hooks_credentials_global_config_and_network_are_disabled(self):
        command = source.git_command(self.git, self.repository, ["bundle", "list-heads", "fixture.bundle"])
        self.assertIn("core.fsmonitor=false", command)
        self.assertIn("credential.helper=", command)
        self.assertIn("protocol.allow=never", command)
        self.assertIn("protocol.file.allow=never", command)
        self.assertNotIn("status", command)
        env = source.git_environment()
        self.assertEqual(env["GIT_CONFIG_GLOBAL"], os.devnull)
        self.assertEqual(env["GIT_NO_LAZY_FETCH"], "1")
        self.assertFalse(any(key.upper() in {"GH_TOKEN", "GITHUB_TOKEN", "GIT_SSH_COMMAND", "GIT_DIR"} for key in env))

    def test_private_scratch_checks_and_cleanup_are_confined_to_the_explicit_root(self):
        if os.name == "nt":
            # Tighten only this newly created disposable fixture directory.
            # Production helpers never change an existing user's ACLs.
            code = r"""
$ErrorActionPreference='Stop'
$fixtureSid=[System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$fixtureIcacls=Join-Path $env:SystemRoot 'System32\icacls.exe'
& $fixtureIcacls $env:REDX_SOURCE_FIXTURE_ACL /reset | Out-Null
if($LASTEXITCODE -ne 0){exit $LASTEXITCODE}
& $fixtureIcacls $env:REDX_SOURCE_FIXTURE_ACL /inheritance:r /grant:r ('*'+$fixtureSid+':(OI)(CI)F') '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
exit $LASTEXITCODE
"""
            powershell = Path(os.environ.get("SystemRoot", r"C:\Windows")) / "System32/WindowsPowerShell/v1.0/powershell.exe"
            result = source.subprocess.run([str(powershell), "-NoProfile", "-NonInteractive", "-EncodedCommand",
                source.base64.b64encode(code.encode("utf-16le")).decode()],
                env=dict(os.environ, REDX_SOURCE_FIXTURE_ACL=str(self.root)), capture_output=True, timeout=30)
            self.assertEqual(result.returncode, 0, result.stderr.decode(errors="replace"))
        original_run = source.subprocess.run
        def check_fixture_acl(*args, **kwargs):
            if "REDX_SOURCE_PRIVATE_PATH" in kwargs.get("env", {}):
                kwargs["stderr"] = source.subprocess.PIPE
                result = original_run(*args, **kwargs)
                self.assertEqual((result.returncode, result.stdout), (0, b"private"), result.stderr.decode(errors="replace"))
                return result
            return original_run(*args, **kwargs)
        with mock.patch("source_snapshots.subprocess.run", side_effect=check_fixture_acl):
            self.assertEqual(source.private_directory(self.root), self.root)
        fresh = source.fresh_private(self.root, "source-verify-")
        source.remove_scratch(fresh, self.root)
        self.assertFalse(fresh.exists())
        for name in ["../outside", "CON", "con", "nul", "two/parts", "--option"]:
            self.assertFalse(source.safe_label(name))

    def test_full_age_exit_is_required_even_after_a_valid_tar_was_read(self):
        manifest, data = self.bundle_manifest()
        ciphertext = self.root / "synthetic-ciphertext"
        ciphertext.write_bytes(b"synthetic-only-not-encrypted")
        transfer = {"sourceManifestSha256": hashlib.sha256(source.encoded_json(manifest)).hexdigest(),
                    "archive": {"bytes": ciphertext.stat().st_size, "sha256": source.digest_file(ciphertext)}}
        identity = self.root / "unused-fixture-identity-path"
        class FailedAge:
            stdin = io.BytesIO()
            stdout = io.BytesIO(data)
            def wait(self):
                return 1
            def poll(self):
                return 1
        directory = self.root / "failed-authentication"
        directory.mkdir()
        with mock.patch("source_snapshots.start_child", return_value=FailedAge()) as started:
            with self.assertRaisesRegex(RuntimeError, "authentication"):
                source.decrypt_source(Path("not-executed-age"), identity, ciphertext, transfer,
                                      directory, 1024 ** 2, 1, 30)
        self.assertEqual(started.call_args.args[0][-1], str(identity))
        self.assertFalse(identity.exists())

    def test_publication_gate_and_plaintext_cleanup_with_mocked_encryption_only(self):
        scratch, output = self.root / "publication-scratch", self.root / "publication-output"
        scratch.mkdir()
        output.mkdir()
        args = SimpleNamespace(scratch_root=str(scratch), output_directory=str(output),
            age=str(self.git), git=str(self.git), age_sha256="0" * 64, recipient_sha256="0" * 64,
            repo=[("fixture", str(self.repository))], maximum_worktree_entries=100,
            maximum_bytes=1024 ** 2, reserve_bytes=1, timeout_seconds=30)
        def mock_encrypt(_age, _recipient, manifest, bundles, target, budget, _timeout):
            archive = io.BytesIO()
            source.write_tar(archive, manifest, bundles)
            self.assertNotIn(str(self.repository), source.encoded_json(manifest).decode())
            return source.stream_file(io.BytesIO(b"MOCK-CIPHERTEXT-NOT-AN-AGE-ARCHIVE"), target, budget)
        with mock.patch("source_snapshots.private_directory", side_effect=lambda p: Path(p).resolve(strict=True)), \
             mock.patch("source_snapshots.reviewed_age", return_value=self.git), \
             mock.patch("source_snapshots.recipient_value", return_value="not-a-real-recipient"), \
             mock.patch("source_snapshots.encrypt_tar", side_effect=mock_encrypt):
            published = source.capture(args)
            folder = output / published["snapshotId"]
            self.assertTrue((folder / "sources.age").is_file())
            self.assertEqual(source.digest_file(folder / "source-transfer.json"), published["trustedTransferSha256"])
            self.assertFalse(source.strict_json((folder / "source-transfer.json").read_bytes())["serverCaptureComplete"])
            self.assertEqual(list(scratch.iterdir()), [])
            with mock.patch("source_snapshots.encrypt_tar", side_effect=RuntimeError("synthetic age failure")):
                with self.assertRaises(RuntimeError):
                    source.capture(args)
            partial = [p for p in output.iterdir() if p.name.endswith(".partial")]
            self.assertEqual(len(partial), 1)
            self.assertFalse((partial[0] / "source-transfer.json").exists())
            self.assertEqual(list(scratch.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
