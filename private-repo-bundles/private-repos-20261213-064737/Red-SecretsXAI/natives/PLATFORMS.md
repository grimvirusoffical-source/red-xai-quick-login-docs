# Bundled librsx platform binaries (v0.3.1)

| Platform | Path | Status |
|----------|------|--------|
| Linux x86_64 | `natives/linux-x86_64/librsx.so` | **present** |
| Linux aarch64 | `natives/linux-aarch64/librsx.so` | **present** |
| Windows x86_64 | `natives/win-x86_64/librsx.dll` | **present** (mingw-w64 cross) |
| macOS x86_64 | `natives/darwin-x86_64/librsx.dylib` | **MISSING** (no osxcross SDK; zig lacked memset_s/arc4random) |
| macOS arm64 | `natives/darwin-arm64/librsx.dylib` | **MISSING** (same) |
| Windows arm64 | `natives/win-arm64/` | **MISSING** (no aarch64-mingw toolchain) |

Package layouts:
- Python wheel: `redxai/_native/librsx.so` (+ `linux-aarch64/`, `win-x86_64/` subdirs)
- npm: `prebuilds/<platform>/`
- NuGet: `runtimes/<rid>/native/`
- Maven: `native/<os-arch>/` inside the JAR
- C++: CMake install tree builds from source; vcpkg port `ports/red-xai-encrypt`
