package engine

// iOS: on a Mac, build with xcodebuild (archive + exportArchive) into a signed .ipa and wrap it as a
// .rarxai (platform ios). Signing uses the Apple identity and provisioning profile in the Mac's
// keychain (Xcode's "automatic signing", or an ExportOptions.plist). Off a Mac, ResolveTarget refuses
// and points to the remote Mac worker design (docs/PLATFORMS.md#ios-mac-only).
//
// Distribution reality: outside the App Store and TestFlight, iOS apps can be installed only through
// Apple-approved alternative marketplaces in the EU (Digital Markets Act), which need Apple
// notarisation and a marketplace developer agreement; plus ad-hoc/development/enterprise installs on
// registered devices. A Rotten Apple iOS channel would have to be such an EU marketplace.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"rottenapple"
	rq "rottenapple/quicklaunch"
	"rottenapple/rarxai"
)

// IOSReport is what InspectIOS found.
type IOSReport struct {
	Path       string       `json:"path"`
	Kind       string       `json:"kind"` // xcodeproj | xcworkspace | ipa
	Project    string       `json:"project"`
	Scheme     string       `json:"scheme"`
	BundleID   string       `json:"bundleId"`
	Xcodebuild string       `json:"xcodebuild"`
	Findings   []rq.Finding `json:"findings"`
}

func (r *IOSReport) add(sev rq.Severity, code, f string, a ...interface{}) {
	r.Findings = append(r.Findings, rq.Finding{Severity: sev, Code: code, Message: fmt.Sprintf(f, a...)})
}
func (r *IOSReport) OK() bool { return len(r.Errors()) == 0 }
func (r *IOSReport) Errors() []rq.Finding {
	out := []rq.Finding{}
	for _, f := range r.Findings {
		if f.Severity == rq.SevError {
			out = append(out, f)
		}
	}
	return out
}

// IOSNotice is shown wherever iOS packing is offered.
const IOSNotice = "iOS apps install outside the App Store and TestFlight only through Apple-approved alternative app marketplaces in the EU (or on registered devices with development/ad-hoc/enterprise signing). A Rotten Apple iOS channel needs Apple's marketplace approval first."

// InspectIOS finds the Xcode project and its scheme (it never builds).
func InspectIOS(p string) (*IOSReport, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	r := &IOSReport{Path: abs, Findings: []rq.Finding{}}
	switch strings.ToLower(filepath.Ext(abs)) {
	case ".ipa":
		r.Kind = "ipa"
	case ".xcodeproj", ".xcworkspace":
		r.Kind, r.Project = strings.TrimPrefix(filepath.Ext(abs), "."), abs
	default:
		ents, _ := os.ReadDir(abs)
		for _, e := range ents {
			if x := filepath.Ext(e.Name()); x == ".xcworkspace" || (x == ".xcodeproj" && r.Project == "") {
				r.Kind, r.Project = strings.TrimPrefix(x, "."), filepath.Join(abs, e.Name())
			}
		}
	}
	if r.Kind == "" {
		return nil, fmt.Errorf("%s is not an Xcode project, workspace or .ipa", p)
	}
	r.Scheme = strings.TrimSuffix(filepath.Base(r.Project), filepath.Ext(r.Project))
	if runtime.GOOS != "darwin" {
		r.add(rq.SevError, "needs_mac", "iOS builds need Xcode on a Mac")
	} else if x, err := exec.LookPath("xcodebuild"); err != nil {
		r.add(rq.SevError, "no_xcode", "xcodebuild not found: install Xcode and run `xcode-select -s /Applications/Xcode.app`")
	} else {
		r.Xcodebuild = x
	}
	r.add(rq.SevInfo, "ios_distribution", IOSNotice)
	return r, nil
}

// iosManifest (Mac only) archives and exports a signed .ipa, then stages Payload/<bundle>/<bundle>.ipa.
// Untested here (no Mac); it is reached only when xcodebuild exists.
func (e *Engine) iosManifest(r *IOSReport, req PackRequest, team string) (rarxai.Manifest, string, string, string, []string, func(), error) {
	fail := func(err error) (rarxai.Manifest, string, string, string, []string, func(), error) {
		return rarxai.Manifest{}, "", "", "", nil, nil, err
	}
	if r.Xcodebuild == "" && r.Kind != "ipa" {
		return fail(errors.New("iOS builds need Xcode on a Mac"))
	}
	if req.AppID == "" {
		return fail(errors.New("give --app-id (the app's bundle identifier)"))
	}
	work, err := os.MkdirTemp("", "ql-ios-")
	if err != nil {
		return fail(err)
	}
	cleanup := func() { os.RemoveAll(work) }
	ipa := r.Path
	if r.Kind != "ipa" {
		flag := "-project"
		if r.Kind == "xcworkspace" {
			flag = "-workspace"
		}
		arch := filepath.Join(work, "app.xcarchive")
		if out, err := exec.Command(r.Xcodebuild, flag, r.Project, "-scheme", r.Scheme, "-configuration", "Release", "-destination", "generic/platform=iOS",
			"-archivePath", arch, "archive").CombinedOutput(); err != nil {
			cleanup()
			return fail(fmt.Errorf("xcodebuild archive: %s", lastLines(out, 6)))
		}
		opts := os.Getenv("QUICKLAUNCH_IOS_EXPORT_OPTIONS") // an ExportOptions.plist (method, teamID, signing)
		if opts == "" {
			opts = filepath.Join(work, "ExportOptions.plist")
			os.WriteFile(opts, []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>method</key><string>release-testing</string><key>signingStyle</key><string>automatic</string></dict></plist>`), 0o600)
		}
		exp := filepath.Join(work, "export")
		if out, err := exec.Command(r.Xcodebuild, "-exportArchive", "-archivePath", arch, "-exportPath", exp, "-exportOptionsPlist", opts).CombinedOutput(); err != nil {
			cleanup()
			return fail(fmt.Errorf("xcodebuild -exportArchive: %s", lastLines(out, 6)))
		}
		if ipa, err = findOutput(exp, ".ipa"); err != nil {
			// export folders are not named "release"; take any .ipa
			matches, _ := filepath.Glob(filepath.Join(exp, "*.ipa"))
			if len(matches) == 0 {
				cleanup()
				return fail(err)
			}
			ipa = matches[0]
		}
	}
	keep := filepath.Join(e.Home, "builds", fmt.Sprintf("%s-%s-%d.ipa", req.AppID, firstOf(req.Version, "0.0.0"), req.Build))
	os.MkdirAll(filepath.Dir(keep), 0o700)
	if err := copyFileMode(ipa, keep, 0o644); err != nil {
		cleanup()
		return fail(err)
	}
	stage := filepath.Join(work, "stage", req.AppID)
	os.MkdirAll(stage, 0o755)
	copyFileMode(keep, filepath.Join(stage, req.AppID+".ipa"), 0o644)
	prefix := "Payload/" + req.AppID
	m := rarxai.Manifest{
		Format: rarxai.FormatVersion, AppID: strings.ToLower(req.AppID), Name: firstOf(req.Name, req.AppID), Version: firstOf(req.Version, "0.0.0"), Build: req.Build,
		Channel: firstOf(req.Channel, "production"), Team: team,
		Platforms: []rarxai.Platform{{OS: "ios", Arch: []string{"arm64"}, MinOS: "16.0"}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: prefix, BundleID: req.AppID},
		Runtime:   rarxai.Runtime{Kind: "native", Languages: []string{}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: 1024, MinDiskMB: 100, GPU: "metal", Source: "guessed"},
		Age:       rarxai.Age{Rating: firstOf(req.Rating, "everyone"), ContentFlags: req.Flags},
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
	}
	return m, prefix, filepath.Join(work, "stage", req.AppID), keep, []string{IOSNotice}, cleanup, nil
}
