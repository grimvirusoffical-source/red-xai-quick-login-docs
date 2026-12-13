# Contributing to Red-SecretsXAI

Thanks for helping build Red-SecretsXAI! The project is **pre-audit**, which means careful testing, fuzzing, review and documentation from the community are some of the most valuable contributions you can make.

## Ground rules

- **Security issues go private.** Report them to **support@infected-nation.com**, never in public issues. See [SECURITY.md](SECURITY.md).
- Be respectful and constructive. Critique code and designs, not people.
- By contributing, you agree that your contribution is licensed under the [Apache License 2.0](LICENSE) (Section 5) and that you have the right to submit it.
- Sign off your commits (`git commit -s`) to certify the [Developer Certificate of Origin](https://developercertificate.org/).

## Ways to help

- **Break things.** Fuzz the parsers (`core/fuzz/`), extend the damage lab (`labs/damage/`) and the failure lab (`labs/failure/`), and add negative vectors.
- **Cross-check.** Add differential tests against reference implementations (test-only, never shipped).
- **SDKs.** Improve the ergonomics of the C#, Java and JS bindings, and help get the **WASM build** (`sdk/js/wasm/`) tested.
- **Roadmap.** Pick an item from [ROADMAP-v0.3.md](ROADMAP-v0.3.md) and open an issue to discuss it first.
- **Docs.** Fix anything unclear in `docs/`.

## Development setup

```bash
# librsx (shared, unsanitized, for bindings)
cmake -B core/build -G Ninja -DCMAKE_CXX_COMPILER=clang++ -DRSX_SANITIZE=OFF -DRSX_SHARED=ON
cmake --build core/build

# Fast Argon2 for tests ONLY
export RSX_ARGON2_M_KIB=32 RSX_ARGON2_T=1 RSX_ARGON2_P=1

# Python tests
python3 -m unittest discover -s tests -v

# Shared vectors in every SDK
python3 sdk/python/run_vectors.py
cmake -S sdk/cpp -B sdk/cpp/build -G Ninja && cmake --build sdk/cpp/build && sdk/cpp/build/run_vectors
dotnet run -c Release --project sdk/csharp
javac --enable-preview -source 21 -d sdk/java/out sdk/java/src/main/java/com/redsecretsxai/*.java
java --enable-preview --enable-native-access=ALL-UNNAMED -cp sdk/java/out com.redsecretsxai.RunVectors
(cd sdk/js && npm install && npx node-gyp rebuild && node run_vectors.js)
```

## Rules for crypto and format changes

1. **Formats and the ABI are frozen** (see `docs/spec/`). Any change to `core/include/rsx.h` or an on-disk layout requires bumping `RSX_ABI_VERSION` and providing a migration path.
2. **No new primitives without vectors.** Copy official test vectors programmatically from the source standard, and cross-check them against an independent implementation.
3. **Vectors in every SDK.** New format cases go into `vectors/*.json` and must pass in Python, C++, C#, Java and JS.
4. **Constant time.** No secret-dependent branches or table lookups. Use `rsx_ct_eq` for tag comparison.
5. **Memory hygiene.** Wipe secrets (`rsx_wipe`), use no exceptions across the C ABI, and pair every allocation with `rsx_free`.
6. **Fail closed.** On RNG failure, auth failure or a limit breach, return an error and never output partial plaintext as complete.
7. **The image layer only handles ciphertext.** Never pass keys or plaintext into image code.
8. **Sanitizers.** Run ASan/UBSan builds and the fuzz harnesses on parser changes.

## Pull requests

- Keep PRs focused, with a clear description and linked issue.
- Include tests, and update docs and `CHANGELOG.md` (under *Unreleased*).
- CI and all vectors must be green.
- Claims about performance or robustness must come with a reproducible measurement (e.g. `labs/perf/`).

## Trademarks

Forks are welcome under the License, but please don't publish them under the Red-SecretsXAI / Red-XAI names or the red-X logo. See [NOTICE](NOTICE).
