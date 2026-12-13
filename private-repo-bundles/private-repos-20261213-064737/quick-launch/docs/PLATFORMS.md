# Platforms

`quicklaunch pack PATH` packs for **this computer's OS** by default (a Windows build of QuickLaunch
makes Windows packages, the Mac build makes Mac packages). `--target` packs for another OS
explicitly. Mobile targets are chosen from the input (an Android project / `.apk` / `.aab`, or an
Xcode project / `.ipa`).

| Target | Input | Built and signed by | `.rarxai` today |
|---|---|---|---|
| `macos-arm64`, `macos-x64` | `.app` | the developer (and `scripts/mac-sign-notarize.sh`) | yes |
| `windows-x64`, `windows-arm64` | `.exe` or an app folder | the developer (Authenticode optional) | yes (verified and installed by Rotten Apple's launcher on a Windows host) |
| `android`, `android-arm64`, `android-x64`, `android-armv7` | Android project, `.apk`, `.aab` | QuickLaunch (SDK tools + your vaulted key) | **store gap**: rarxai refuses `platform os "android"`; the signed APK/AAB is kept in `<home>/builds/` |
| `ios-arm64` | `.xcodeproj`, `.xcworkspace`, `.ipa` | Xcode on a Mac | **store gap** (rarxai has no `ios`), and Mac only |

## macOS

A `.app` bundle (Mach-O, Info.plist, code signature). `scripts/mac-sign-notarize.sh` does the Developer
ID signing and notarisation on a Mac (docs/MAC_SIGNING.md).

**Framework symlinks.** Every macOS framework is laid out with chained links
(`Foo.framework/Foo -> Versions/Current/Foo`, `Versions/Current -> A`), and Rotten Apple's package
format refuses a link that passes through another link. QuickLaunch packs a staged copy in which
those links point straight at `Versions/A/…` and prints a warning; your bundle and its signature are
not changed. See [Store gaps](#store-gaps).

## Windows

A single `.exe` (portable) or a folder with one main `.exe` (plus DLLs/resources). QuickLaunch reads
the PE headers (x64 / arm64, GUI or console), refuses Mac bundles or Mach-O files inside, symlinks
that leave the folder, and more than one candidate main program. Windows programs carry no bundle
id: give `--app-id`. Packing a Windows app on a Mac or Linux needs `--target windows-x64` (or
`-arm64`).

## Android

```
quicklaunch android doctor                       # what is installed
quicklaunch android setup --accept-licenses      # installs cmdline-tools, platform-tools, platforms;android-35, build-tools;35.0.0
quicklaunch android key create --dname "CN=Josh Franklinn, O=GrimVirus, C=US"
quicklaunch android key import my.jks --alias upload      # existing key; password on stdin/prompt
quicklaunch pack ./MyAndroidApp --target android-arm64 [--android-format aab]
quicklaunch android verify ~/.quicklaunch/builds/com.example.app-1.0-1.apk
```

- **Signing key**: RSA 4096, ~27 years, PKCS12. Keystore (base64) and a random password are in the
  encrypted secret store (`android.keystore`, `android.keystore_password`); only the alias, subject
  and certificate SHA-256 are in `config.json`. During signing the keystore is written to a 0600
  temp file that is overwritten and deleted afterwards; the password reaches `apksigner`/`jarsigner`
  through an environment variable, never the command line. **Back up the key**: an app can only be
  updated with the key it was first signed with.
- **Engines**: Gradle (`./gradlew assembleRelease|bundleRelease`), Flutter (`flutter build apk|appbundle`),
  Godot (`godot --headless --export-release`), Unity (batch mode with a build method) are run when
  the project uses them and the tool is installed; their output is then re-signed with your key. A
  plain project (AndroidManifest.xml + `res/` + `src/` Java) is built directly with aapt2, javac and
  d8 — no Gradle needed. `internal/engine/testdata/android-hello` is such a sample.
- **Verification**: `apksigner verify` (v2/v3 schemes) and a check that the signer certificate is the
  vaulted key.
- **Store gap**: Rotten Apple's `rarxai` accepts only `macos`/`windows` platforms and `app-bundle`
  entries. QuickLaunch builds and signs the APK/AAB, prepares the manifest (`platform android`,
  arch from `lib/<abi>/`, minOS from minSdk), and reports the refusal as a store gap. Needed in
  rotten-apple: `android` (and `ios`) platforms, an `apk`/`aab`/`ipa` entry type, and a launcher
  that hands the file to the OS installer.

## iOS (Mac only)

On a Mac with Xcode, `quicklaunch pack MyApp.xcodeproj --app-id com.example.app` runs
`xcodebuild archive` and `-exportArchive` (signing with the identity and provisioning profile in the
Mac's keychain; `QUICKLAUNCH_IOS_EXPORT_OPTIONS=/path/ExportOptions.plist` to choose the method and
team) and stages the `.ipa`. An existing `.ipa` can be packed as is. This path is **untested** (no
Mac here).

**Distribution limits**: outside the App Store and TestFlight, iOS apps install only through
Apple-approved **alternative app marketplaces in the EU** (Digital Markets Act; needs Apple's
marketplace approval, notarisation of each app, and the alternative terms), or on registered devices
with development / ad-hoc / enterprise signing. A Rotten Apple iOS channel would have to become an
approved EU marketplace. QuickLaunch shows this notice wherever iOS is offered.

**Windows / Linux**: Xcode runs only on macOS. Design for a remote Mac worker (not built):
`quicklaunch worker serve` on a Mac the developer owns; QuickLaunch pairs with it (one-time code,
then mutual TLS with pinned keys), uploads the project, the worker builds and signs with its own
keychain, and returns the `.ipa` and `.rarxai`. Signing identities never leave the Mac.
`quicklaunch ios remote` prints this.

## Store gaps

What QuickLaunch can build but Rotten Apple's package format (`rarxai`, pinned at rotten-apple
0f5b6e4) cannot carry yet. QuickLaunch reports each as a *store gap* and keeps what it built.

| Gap | What QuickLaunch does | Needed in rotten-apple |
|---|---|---|
| framework link chains (macOS) | packs a staged copy with direct links, warns | resolve in-bundle chains during validation |
| `android` platform, `apk`/`aab` entries | builds and signs the APK/AAB, keeps it in `<home>/builds/` | the platform, the entry types, a launcher that hands the file to the OS installer |
| `ios` platform, `ipa` entry | builds the `.ipa` on a Mac, keeps it | the same for iOS (and an approved EU marketplace) |

