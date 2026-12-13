# Releasing Red-SecretsXAI / red-xai-encrypt

Version **0.3.1** packages: PyPI `red-xai-encrypt`, npm `red-xai-encrypt`, NuGet `RedXAI.Encrypt`, Maven `com.redxai:red-xai-encrypt`.

Do **not** publish from a laptop. Push a version tag `v*` (for example `v0.3.1`) and let `.github/workflows/release.yml` build, package, publish, and create the GitHub Release.

## Workflows

| Workflow | Trigger | Role |
|----------|---------|------|
| `build.yml` | push, pull_request, `workflow_call` | Matrix-build `librsx`, run C++/Python vectors, package all dists |
| `release.yml` | tags `v*` | Calls `build.yml`, then publishes + GitHub Release |

## Required GitHub secrets

Configure under **Settings → Secrets and variables → Actions** (repository or environment `pypi` where noted).

| Secret | Used by | Purpose |
|--------|---------|---------|
| `NPM_TOKEN` | release → npm | Automation token with publish rights on `red-xai-encrypt` |
| `NUGET_API_KEY` | release → NuGet | nuget.org API key for `RedXAI.Encrypt` |
| `MAVEN_USERNAME` | release → Maven Central | Sonatype Central **username** (or token username) |
| `MAVEN_PASSWORD` | release → Maven Central | Sonatype Central **password / token** |
| `GPG_PRIVATE_KEY` | release → Maven Central | ASCII-armored private key for signing (JReleaser / gpg-plugin) |
| `GPG_PASSPHRASE` | release → Maven Central | Passphrase for `GPG_PRIVATE_KEY` |

`GITHUB_TOKEN` is provided automatically (contents: write for the Release).

PyPI does **not** need a `PYPI_TOKEN` when trusted publishing is configured (OIDC).

## PyPI trusted publisher setup

1. Create / verify the project on [PyPI](https://pypi.org/) (or let the first trusted publish create it if enabled).
2. PyPI → project **red-xai-encrypt** → **Publishing** → **Add a new pending publisher** (Trusted publishers).
3. Fill in:
   - **Owner**: `grimvirusoffical-source` (or the org/user that owns the repo)
   - **Repository name**: `Red-SecretsXAI`
   - **Workflow name**: `release.yml`
   - **Environment name**: `pypi`
4. In GitHub: **Settings → Environments →** create environment **`pypi`** (matches `environment: pypi` in `release.yml`). Optionally add required reviewers.
5. The publish job uses `pypa/gh-action-pypi-publish` with `permissions: id-token: write` (OIDC). No long-lived PyPI API token is required.

## npm provenance

- Create a granular access token (Automation) on npmjs.com with read/write for the package.
- Store it as `NPM_TOKEN`.
- `release.yml` runs `npm publish --provenance --access public` (requires OIDC `id-token: write`, already granted on the publish job).

## NuGet

1. nuget.org → API Keys → create a key scoped to **Push** for `RedXAI.Encrypt`.
2. Store as `NUGET_API_KEY`.

## Maven Central (Sonatype)

1. Register at [central.sonatype.com](https://central.sonatype.com/) and claim `com.redxai` (or your groupId).
2. Create a user token; store username/token as `MAVEN_USERNAME` / `MAVEN_PASSWORD`.
3. Generate a GPG key, send the public key to a keyserver, store the private key + passphrase as `GPG_PRIVATE_KEY` / `GPG_PASSPHRASE`.
4. `packages/maven/pom.xml` includes `central-publishing-maven-plugin`, source/javadoc/gpg plugins. Release uses JReleaser deploy against the staged JAR/POM from `dist/java/`.

## Matrix platforms (`build.yml`)

| Runner | Artifact name | Binary |
|--------|---------------|--------|
| `ubuntu-latest` | `librsx-linux-x86_64` | `librsx.so` |
| `ubuntu-24.04-arm` | `librsx-linux-aarch64` | `librsx.so` |
| `macos-14` | `librsx-darwin-arm64` | `librsx.dylib` |
| `macos-15-intel` (x86_64; replaces retired macos-13) | `librsx-darwin-x86_64` | `librsx.dylib` |
| `windows-latest` | `librsx-win-x86_64` | `librsx.dll` (MinGW/MSYS2) |
| `windows-11-arm` | `librsx-win-arm64` | `librsx.dll` (experimental / `continue-on-error`) |

Package job lays binaries into:

- Python: `redxai/_native/` (+ per-platform wheels)
- npm: `packages/npm/prebuilds/`
- NuGet: `packages/nuget/RedXAI.Encrypt/runtimes/<rid>/native/`
- Maven: `packages/maven/src/main/resources/native/<os-arch>/`

## Local dry-run (no publish)

```bash
# build core + vectors
cmake -S core -B core/build -DCMAKE_BUILD_TYPE=Release -DRSX_IMAGE=OFF
cmake --build core/build --target rsx -j
RSX_LIB=$PWD/core/build/librsx.so RSX_ARGON2_M_KIB=32 RSX_ARGON2_T=1 RSX_ARGON2_P=1 \
  ./sdk/cpp/build/run_vectors   # after building sdk/cpp
RSX_LIB=$PWD/core/build/librsx.so RSX_ARGON2_M_KIB=32 RSX_ARGON2_T=1 RSX_ARGON2_P=1 \
  python3 sdk/python/run_vectors.py

# package from existing natives/
bash scripts/ci_package.sh
```

Never run `twine upload`, `npm publish`, `dotnet nuget push`, or `mvn deploy` against production from a workstation unless you intend a hot-fix; prefer the tag-driven workflow.
