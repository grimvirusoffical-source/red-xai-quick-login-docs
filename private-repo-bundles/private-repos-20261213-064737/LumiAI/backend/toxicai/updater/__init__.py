"""Lumi's one-click updater.

This package is the local stand-in for the shared updater in
grimvirusoffical-source/gendragoon-apps (`packages/updater`, Avery's PR).
The Settings UI talks only to ``/api/updates``. A later swap should keep
this interface and the release manifest, and should not need UI changes.

Interface (``Updater``):

- ``check(token, current) -> CheckResult``
- ``download(manifest, dest, token, progress) -> Path``
- ``verify(path, sha256) -> None``
- ``apply(archive, root, backup_dir) -> None``
- ``relaunch(root, backup, port) -> None``
- ``health_check() -> bool``
- ``rollback(backup_dir, root) -> None``

Release manifest, published as the ``lumi-update.json`` asset:

    {"version": "0.4.0", "url": "https://github.com/.../LumiAI-0.4.0-resources.tar.gz",
     "sha256": "<64 hex chars>", "notes": "what changed"}
"""
from __future__ import annotations

from .engine import CheckResult, ReleaseManifest, Updater, version_gt

__all__ = ["CheckResult", "ReleaseManifest", "Updater", "version_gt"]
