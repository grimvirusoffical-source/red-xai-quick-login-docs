# Bridge production account authority backup — 2026-11-02

This record concerns `redx-host-01` (`103.54.56.220`), which serves the Bridge website/Quick Login integration. It is separate from the Rotten Apple host described in RUNBOOK.md. No identity realms or account databases were merged.

## Protected deployed-build snapshot

Verified at `2026-11-02T11:39:03Z`:

* Directory: `/srv/red-xai/backups/account-authority-20261102`, root-only `0700`.
* Archive: `deployed.tgz`, root-only `0600`, 44,525,314 bytes, 41 entries.
* Archive SHA-256: `ebfc0c1b2cd09a8094ef9630f7373d0d38f9539fced6559ecded3334c94d87fc`.
* Complete archive read/integrity check: `tar -tzf deployed.tgz > /dev/null` passed.
* Root-only `manifest.txt`, `sha256sums.txt` and `archive-files.txt` accompany the archive.

Contents: deployed `/opt/redx/bin/redxd` and `/opt/redx/bin/redx-panel`, `/opt/redx/lib/panel-dist`, `/opt/redx/lib/panel-drizzle`, `/opt/redx/libexec`, `/opt/redx/etc`, and actual units `/etc/systemd/system/redx-panel.service` and `/etc/systemd/system/redx-redxd.service`. The snapshot includes confidential configuration and remains protected on the server. Only this sanitized record is copied into this private repository. An encrypted off-server copy is still needed for disaster recovery.

No account database or live session data was extracted. This is a deployed-program/configuration snapshot, not a database backup. Services were not restarted; panel PID `306441` and backend PID `32275` were unchanged after verification.

## Artifact identity

| Artifact | SHA-256 |
| --- | --- |
| `/opt/redx/bin/redxd` | `5a87d86c52824a883dd20b10a49be5490a4db6bcea7094ed42d6cafd3b6014fb` |
| `/opt/redx/bin/redx-panel` | `e16250255844995fa9c5b374815abb4b128f1887c14cc603c89291edfb1a78e3` |

Backend build metadata identifies module `redx/cmd/redxd`, Go `go1.27.3`, version `v0.4.6-0.20261021224802-bcc6c62a2f11`, VCS revision `bcc6c62a2f119bd833ba083c12a3799ca622b980`, build time `2026-10-21T22:48:02Z`, and `vcs.modified=false`. The panel is a separate native Linux executable, not a Go binary. Both use working directory `/opt/redx/var`.

The newer on-server checkout `/root/gdg-signing-api-20261028/RedX` is at `b3cfa4ff2bac9789b1132d80cc07e34f26ccf9e3`. It does not contain the deployed revision, which also could not be resolved from GitHub. The archive preserves running artifacts; it does not recreate the missing source.

## Integration boundary

The existing website `/v1/accounts/*` session contract is not automatically interchangeable with this repository's OIDC contract. The source currently available for Host does not preserve sufficient authoritative MFA/authentication-time proof for Bridge owner privileges. Keep the new platform factory and stable release guard closed until the actual authority adapter, canonical owner binding, session revocation and central actions are verified.

The existing Quick Login rollback snapshot remains at `/srv/red-xai/backups/quick-login-before-20261102/production.tgz`; persistent grants also have the cutover backup recorded by that deployment. Do not overwrite account or session state during an artifact rollback. Restore planning must first confirm the target host, preserve current data, and validate the matching service configuration.
