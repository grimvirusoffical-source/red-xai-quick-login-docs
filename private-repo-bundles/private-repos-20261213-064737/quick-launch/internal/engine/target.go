package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"quicklaunch/internal/winpack"
)

// Target is what a pack produces: an OS and (optionally) one architecture, in rarxai's names
// (macos | windows | android | ios; x86_64 | arm64 | …).
type Target struct {
	OS   string `json:"os"`
	Arch string `json:"arch,omitempty"`
}

func (t Target) String() string {
	if t.Arch == "" {
		return t.OS
	}
	a := t.Arch
	if a == "x86_64" {
		a = "x64"
	}
	return t.OS + "-" + a
}

var archAlias = map[string]string{"x64": "x86_64", "amd64": "x86_64", "x86_64": "x86_64", "arm64": "arm64", "aarch64": "arm64",
	"armv7": "armeabi-v7a", "armeabi-v7a": "armeabi-v7a", "x86": "x86", "universal": ""}

// ParseTarget reads --target: macos, macos-arm64, macos-x64, windows-x64, windows-arm64, android,
// android-arm64, android-x64, android-armv7, ios-arm64 ("" or "auto" = from the input and this computer).
func ParseTarget(s string) (Target, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "auto" {
		return Target{}, nil
	}
	osName, arch, _ := strings.Cut(s, "-")
	if osName == "mac" || osName == "darwin" {
		osName = "macos"
	}
	if osName == "win" {
		osName = "windows"
	}
	switch osName {
	case "macos", "windows", "android", "ios":
	default:
		return Target{}, fmt.Errorf("unknown target %q (macos[-arm64|-x64], windows-x64, windows-arm64, android[-arm64|-x64|-armv7], ios-arm64)", s)
	}
	if arch != "" {
		a, ok := archAlias[arch]
		if !ok {
			return Target{}, fmt.Errorf("unknown architecture %q in target %q", arch, s)
		}
		arch = a
	}
	if osName == "windows" && arch != "" && arch != "x86_64" && arch != "arm64" {
		return Target{}, fmt.Errorf("Windows targets are windows-x64 and windows-arm64")
	}
	return Target{OS: osName, Arch: arch}, nil
}

// HostOS is the OS this QuickLaunch packs for by default ("" on Linux: no native app kind, so the
// input decides).
func HostOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "windows":
		return "windows"
	}
	return ""
}

// hostOverride lets tests act as the macOS or Windows build of QuickLaunch.
var hostOverride string

func hostOS() string {
	if hostOverride != "" {
		return hostOverride
	}
	return HostOS()
}

// DetectKind says what kind of app a path is: macos (.app), windows (.exe or folder with one),
// android (.apk/.aab or an Android/Gradle project), ios (.xcodeproj/.xcworkspace/.ipa), or "".
func DetectKind(p string) string {
	st, err := os.Stat(p)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimRight(p, "/\\")))
	switch ext {
	case ".app":
		if st.IsDir() {
			return "macos"
		}
	case ".apk", ".aab":
		return "android"
	case ".ipa", ".xcodeproj", ".xcworkspace":
		return "ios"
	}
	if st.IsDir() {
		if isAndroidProject(p) {
			return "android"
		}
		if isIOSProject(p) {
			return "ios"
		}
	}
	if winpack.Looks(p) {
		return "windows"
	}
	return ""
}

// ResolveTarget picks the target for a pack. Each QuickLaunch build packs apps for its own OS by
// default (the macOS build packs .app bundles, the Windows build packs Windows programs); packing
// another desktop OS's app needs an explicit --target. Android packs from any OS; iOS only on a Mac.
func ResolveTarget(path string, want Target) (Target, error) {
	kind := DetectKind(path)
	if kind == "" {
		return Target{}, fmt.Errorf("%s is not an app QuickLaunch can pack (a macOS .app, a Windows .exe or app folder, an Android project/.apk/.aab, or an iOS project)", path)
	}
	host := hostOS()
	if want.OS == "" {
		if host != "" && (kind == "macos" || kind == "windows") && kind != host {
			return Target{}, fmt.Errorf("this is a %s app and this QuickLaunch is the %s version, which packs %s apps; to pack it anyway, say so: --target %s", label(kind), label(host), label(host), suggest(kind))
		}
		want.OS = kind
	}
	if want.OS != kind {
		return Target{}, fmt.Errorf("--target %s does not match the input: %s is a %s app", want, path, label(kind))
	}
	if want.OS == "ios" && host != "macos" {
		return Target{}, fmt.Errorf("iOS apps are built with Xcode, which runs only on a Mac; use the macOS version of QuickLaunch, or a remote Mac worker (`quicklaunch ios remote`, see docs/PLATFORMS.md#ios-mac-only; not available yet)")
	}
	return want, nil
}

func label(os string) string {
	switch os {
	case "macos":
		return "macOS"
	case "windows":
		return "Windows"
	case "android":
		return "Android"
	case "ios":
		return "iOS"
	}
	return os
}

func suggest(kind string) string {
	if kind == "windows" {
		return "windows-x64 (or windows-arm64)"
	}
	return kind
}
