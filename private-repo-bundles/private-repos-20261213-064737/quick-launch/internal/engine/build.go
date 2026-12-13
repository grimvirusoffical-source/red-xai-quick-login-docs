package engine

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"quicklaunch/internal/winpack"
	rq "rottenapple/quicklaunch"
	"rottenapple/rarxai"
)

func filepathAbs(p string) (string, error) { return filepath.Abs(p) }

// CheckResult is inspect + guess.
type CheckResult struct {
	Target  string           `json:"target"`            // macos | windows | android | ios
	Report  *rq.Report       `json:"report,omitempty"`  // macOS .app
	Windows *winpack.Report  `json:"windows,omitempty"` // Windows program
	Android *AndroidReport   `json:"android,omitempty"` // Android project or package
	IOS     *IOSReport       `json:"ios,omitempty"`     // iOS project
	Guess   rq.HardwareGuess `json:"guess"`
	OK      bool             `json:"ok"`
	Errors  []rq.Finding     `json:"errors"`
}

// Check inspects a build down to the file level (magic bytes, Mach-O, Info.plist, forbidden items).
// It never runs the build.
func (e *Engine) Check(path string) (*CheckResult, error) {
	t, err := ResolveTarget(path, Target{})
	if err != nil {
		// still inspect what it looks like, so `check` explains itself
		if k := DetectKind(path); k != "" {
			return e.checkAs(path, Target{OS: k})
		}
		return nil, err
	}
	return e.checkAs(path, t)
}

func (e *Engine) checkAs(path string, t Target) (*CheckResult, error) {
	switch t.OS {
	case "windows":
		w, err := winpack.Inspect(path)
		if err != nil {
			return nil, err
		}
		if t.Arch != "" && w.Arch != "" && w.Arch != t.Arch {
			w.Findings = append(w.Findings, rq.Finding{Severity: rq.SevError, Code: "arch_mismatch", Path: w.Main,
				Message: fmt.Sprintf("--target %s, but %s is built for %s (%s); use --target %s, or build the program for %s",
					t, w.Main, Target{OS: "windows", Arch: w.Arch}.String(), w.Arch, Target{OS: "windows", Arch: w.Arch}, t)})
		}
		return &CheckResult{Target: "windows", Windows: w, OK: w.OK(), Errors: w.Errors()}, nil
	case "android":
		a, err := InspectAndroid(path)
		if err != nil {
			return nil, err
		}
		return &CheckResult{Target: "android", Android: a, OK: a.OK(), Errors: a.Errors()}, nil
	case "ios":
		i, err := InspectIOS(path)
		if err != nil {
			return nil, err
		}
		return &CheckResult{Target: "ios", IOS: i, OK: i.OK(), Errors: i.Errors()}, nil
	}
	rep, err := rq.Inspect(path, rq.InspectOptions{})
	if err != nil {
		return nil, err
	}
	errs := rep.Errors()
	if errs == nil {
		errs = []rq.Finding{}
	}
	if t.Arch != "" && !containsStr(rep.Archs, t.Arch) && !(t.Arch == "arm64" && containsStr(rep.Archs, "arm64e")) {
		errs = append(errs, rq.Finding{Severity: rq.SevError, Code: "arch_mismatch", Message: fmt.Sprintf("--target %s, but the app is built for %s", t, strings.Join(rep.Archs, ", "))})
		rep.Findings = append(rep.Findings, errs[len(errs)-1])
	}
	return &CheckResult{Target: "macos", Report: rep, Guess: rq.Guess(rep), OK: len(errs) == 0, Errors: errs}, nil
}

// ImportSigningKey stores a developer key (hex file from ra-ca or the store) in the secret store
// and keeps the matching certificate (public) in the home.
func (e *Engine) ImportSigningKey(keyFile, certFile string) (*rarxai.Cert, error) {
	kb, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(kb)))
	for i := range kb {
		kb[i] = 0
	}
	if err != nil || len(k) != ed25519.PrivateKeySize {
		return nil, errors.New("the key file is not an Ed25519 developer key")
	}
	cb, err := os.ReadFile(certFile)
	if err != nil {
		return nil, err
	}
	var cert rarxai.Cert
	if err := json.Unmarshal(cb, &cert); err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	if !ed25519.PublicKey(cert.PublicKey).Equal(ed25519.PrivateKey(k).Public()) {
		return nil, errors.New("the key does not belong to that certificate")
	}
	if err := e.setSecret(SecSigningKey, hex.EncodeToString(k), "Signing"); err != nil {
		return nil, err
	}
	for i := range k {
		k[i] = 0
	}
	dst := filepath.Join(e.Home, "certs", "developer.cert.json")
	os.MkdirAll(filepath.Dir(dst), 0o700)
	if err := os.WriteFile(dst, cb, 0o644); err != nil {
		return nil, err
	}
	return &cert, e.Update(func(c *Config) { c.Store.CertPath, c.Store.TeamCert = dst, cert.Subject.TeamID })
}

func (e *Engine) signer() (ed25519.PrivateKey, rarxai.Cert, error) {
	var cert rarxai.Cert
	cp := e.Config().Store.CertPath
	if cp == "" {
		return nil, cert, errors.New("no developer certificate: run `quicklaunch keys import --key dev.key --cert dev.cert.json`")
	}
	cb, err := os.ReadFile(cp)
	if err != nil {
		return nil, cert, err
	}
	if err := json.Unmarshal(cb, &cert); err != nil {
		return nil, cert, err
	}
	h, err := e.secret(SecSigningKey)
	if err != nil {
		return nil, cert, err
	}
	if h == "" {
		return nil, cert, errors.New("no signing key in the secret store: run `quicklaunch keys import`")
	}
	k, err := hex.DecodeString(h)
	if err != nil || len(k) != ed25519.PrivateKeySize {
		return nil, cert, errors.New("the stored signing key is damaged")
	}
	return k, cert, nil
}

// SplashOptions choose the launcher splash. custom and skip need the Mega licence (or staff); the
// launcher plays the default splash for anyone else.
type SplashOptions struct {
	Mode       string `json:"mode"` // default | custom | skip
	Asset      string `json:"asset,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
}

// PackRequest describes one pack.
type PackRequest struct {
	Path     string            `json:"path"`
	Out      string            `json:"out"`
	Services []string          `json:"services"`
	Channel  string            `json:"channel"`
	Rating   string            `json:"rating"`
	Flags    []string          `json:"flags"`
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Build    int               `json:"build"`
	Splash   SplashOptions     `json:"splash"`
	Hardware *rq.HardwareGuess `json:"hardware,omitempty"` // declared requirements; nil = Guess
	// Target: "" / auto = this computer's OS for desktop apps (see ResolveTarget); e.g. windows-x64.
	Target string `json:"target,omitempty"`
	// AppID is needed for Windows programs (no bundle id inside); Android reads it from the project.
	AppID string `json:"appId,omitempty"`
	// Android signing and build choices (see android.go).
	Android AndroidOptions `json:"android,omitempty"`
	Data    *rarxai.Data   `json:"data,omitempty"`
	Links   []rarxai.Link  `json:"links,omitempty"`
	// SplashAllowed is set by the caller after checking the policy (Mega or staff).
	SplashAllowed bool `json:"-"`
}

// PackResult describes the written package.
type PackResult struct {
	Target      string       `json:"target"`
	Artifact    string       `json:"artifact,omitempty"` // signed APK/AAB/IPA for mobile targets
	Out         string       `json:"out"`
	Size        int64        `json:"size"`
	SHA256      string       `json:"sha256"`
	PayloadRoot string       `json:"payloadRoot"`
	AppID       string       `json:"appId"`
	Version     string       `json:"version"`
	Build       int          `json:"build"`
	Services    []string     `json:"services"`
	Warnings    []string     `json:"warnings"`
	Check       *CheckResult `json:"check"`
}

// Pack inspects, builds the manifest, and writes a .rarxai signed with the developer key.
func (e *Engine) Pack(r PackRequest) (*PackResult, error) {
	key, cert, err := e.signer()
	if err != nil {
		return nil, err
	}
	defer func() {
		for i := range key {
			key[i] = 0
		}
	}()
	want, err := ParseTarget(r.Target)
	if err != nil {
		return nil, err
	}
	t, err := ResolveTarget(r.Path, want)
	if err != nil {
		return nil, err
	}
	chk, err := e.checkAs(r.Path, t)
	if err != nil {
		return nil, err
	}
	if chk.Windows != nil {
		if chk.Windows.Staged != "" {
			defer os.RemoveAll(chk.Windows.Staged)
		}
		if t.Arch == "" {
			t.Arch = chk.Windows.Arch
		}
	}
	if !chk.OK {
		return &PackResult{Check: chk}, &BlockingError{Problems: chk.Errors}
	}
	team := cert.Subject.TeamID
	if team == "" {
		team = e.Config().Store.TeamCert
	}
	var m rarxai.Manifest
	var prefix string
	src := r.Path
	var extraWarn []string
	var artifact string // the signed APK/AAB/IPA (mobile targets)
	switch t.OS {
	case "windows":
		m, prefix, err = winpack.ManifestFor(chk.Windows, winpack.Options{AppID: r.AppID, Name: r.Name, Version: r.Version, Build: r.Build, Team: team,
			Services: r.Services, Channel: r.Channel, Rating: r.Rating, Flags: r.Flags, Data: r.Data, Links: r.Links, Tool: "quicklaunch/" + Version})
		src = chk.Windows.Dir()
	case "android":
		var cleanup func()
		m, prefix, src, artifact, extraWarn, cleanup, err = e.androidManifest(chk.Android, r, team, t)
		if cleanup != nil {
			defer cleanup()
		}
	case "ios":
		var cleanup func()
		m, prefix, src, artifact, extraWarn, cleanup, err = e.iosManifest(chk.IOS, r, team)
		if cleanup != nil {
			defer cleanup()
		}
	default:
		m, prefix, err = rq.ManifestFor(chk.Report, r.Path, rq.ManifestOptions{Team: team, Services: r.Services, Channel: r.Channel, Rating: r.Rating, Flags: r.Flags,
			Name: r.Name, Version: r.Version, Build: r.Build, Hardware: r.Hardware, Data: r.Data, Links: r.Links, Tool: "quicklaunch/" + Version})
		if err == nil && t.Arch != "" {
			m.Platforms[0].Arch = []string{t.Arch}
		}
		if err == nil {
			staged, rw, serr := stageWithoutLinkChains(r.Path)
			if serr != nil {
				return &PackResult{Check: chk}, serr
			}
			if staged != "" {
				defer os.RemoveAll(filepath.Dir(staged))
				src = staged
				extraWarn = append(extraWarn, fmt.Sprintf("%d framework symlink(s) point through Versions/Current, which Rotten Apple's package format refuses (store gap, docs/PLATFORMS.md#store-gaps); the package carries them pointing straight at the real files (e.g. %s -> %s). Your bundle and its code signature are unchanged", len(rw), rw[0].Path, rw[0].To))
			}
		}
	}
	if err != nil {
		return &PackResult{Check: chk}, err
	}
	warns := extraWarn
	if r.Hardware != nil && t.OS == "macos" {
		m.Hardware.Source = "declared"
	}
	switch r.Splash.Mode {
	case "", "default":
	case "custom", "skip":
		if !r.SplashAllowed {
			warns = append(warns, "a custom or skipped splash needs the Mega developer licence (the store refuses it otherwise); this build uses the default Rotten Apple splash")
			break
		}
		m.Launcher.Splash = rarxai.Splash{Mode: r.Splash.Mode, Asset: r.Splash.Asset, DurationMs: r.Splash.DurationMs}
		if r.Splash.Mode == "custom" {
			fi, err := os.Stat(filepath.Join(src, filepath.FromSlash(r.Splash.Asset)))
			if err != nil {
				return nil, fmt.Errorf("custom splash: %s is not in the bundle (the path is relative to the .app)", r.Splash.Asset)
			}
			if fi.Size() > rarxai.MaxSplashBytes {
				return nil, fmt.Errorf("custom splash: %s is over 15 MB", r.Splash.Asset)
			}
			m.Launcher.Splash.Asset = prefix + "/" + r.Splash.Asset
		}
	default:
		return nil, fmt.Errorf("splash mode must be default, custom or skip")
	}
	if r.Out == "" {
		r.Out = filepath.Join(e.Home, "builds", fmt.Sprintf("%s-%s-%d.rarxai", m.AppID, m.Version, m.Build))
		os.MkdirAll(filepath.Dir(r.Out), 0o700)
	}
	b, err := rarxai.Pack(rarxai.PackOptions{SrcDir: src, Prefix: prefix, Manifest: m, Key: key, Chain: []rarxai.Cert{cert}, Out: r.Out, Tool: "quicklaunch/" + Version})
	if err != nil {
		if gap := storeGap(m, err); gap != nil {
			gap.Artifact = artifact
			return &PackResult{Target: t.String(), Check: chk, Warnings: warns, Artifact: artifact}, gap
		}
		return nil, err
	}
	return &PackResult{Target: t.String(), Artifact: artifact, Out: r.Out, Size: b.Size, SHA256: b.SHA256, PayloadRoot: b.PayloadRoot, AppID: b.Manifest.AppID, Version: b.Manifest.Version,
		Build: b.Manifest.Build, Services: b.Manifest.ServiceIDs(), Warnings: append(warns, b.Warnings...), Check: chk}, nil
}

// SignManifest writes a detached signature for a manifest file with the stored key.
func (e *Engine) SignManifest(manifest, out string) (string, error) {
	key, _, err := e.signer()
	if err != nil {
		return "", err
	}
	defer func() {
		for i := range key {
			key[i] = 0
		}
	}()
	b, err := os.ReadFile(manifest)
	if err != nil {
		return "", err
	}
	sig, err := rq.SignManifest(b, key)
	if err != nil {
		return "", err
	}
	if out == "" {
		out = manifest + ".sig"
	}
	return out, os.WriteFile(out, sig.Encode(), 0o644)
}

// VerifyResult is a verified package.
type VerifyResult struct {
	AppID    string   `json:"appId"`
	Version  string   `json:"version"`
	Build    int      `json:"build"`
	Team     string   `json:"team"`
	Signer   string   `json:"signer"`
	Root     string   `json:"payloadRoot"`
	Files    int      `json:"files"`
	Services []string `json:"services"`
	Splash   string   `json:"splash"`
}

// Verify checks a package against trusted roots (hex Ed25519, test roots allowed unless production).
func (e *Engine) Verify(path string, roots map[string]string, production bool) (*VerifyResult, error) {
	var rs []rarxai.TrustRoot
	for name, h := range roots {
		k, err := hex.DecodeString(h)
		if err != nil || len(k) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("bad root key for %s", name)
		}
		rs = append(rs, rarxai.TrustRoot{Name: name, PublicKey: k, Test: !production})
	}
	if len(rs) == 0 {
		return nil, errors.New("verify needs at least one trusted root")
	}
	v, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Chain: rarxai.ChainPolicy{Roots: rs, Production: production}})
	if err != nil {
		return nil, err
	}
	m := v.Manifest
	return &VerifyResult{AppID: m.AppID, Version: m.Version, Build: m.Build, Team: m.Team, Signer: v.Leaf.Subject.Name, Root: v.Root, Files: v.Files,
		Services: m.ServiceIDs(), Splash: m.Launcher.Splash.Mode}, nil
}

func openPackage(path string) (*rarxai.Package, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	p, err := rarxai.Parse(f, st.Size())
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid .rarxai: %w", path, err)
	}
	return p, nil
}

// PackageInfo reads a package's manifest without trusting it.
func PackageInfo(path string) (*rarxai.Manifest, error) {
	p, err := openPackage(path)
	if err != nil {
		return nil, err
	}
	return p.Manifest, nil
}

func containsStr(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// StoreGapError says the store's package format does not accept this platform yet. QuickLaunch built
// and signed the app itself (Artifact); only the .rarxai wrapper is refused by rottenapple/rarxai.
// BlockingError is a pack refused by the checks; the message names every problem (QA L3).
type BlockingError struct {
	Problems []rq.Finding `json:"problems"`
}

func (b *BlockingError) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "the build has %d blocking problem(s):", len(b.Problems))
	for _, f := range b.Problems {
		sb.WriteString("\n  - ")
		if f.Code != "" {
			sb.WriteString(f.Code + ": ")
		}
		sb.WriteString(f.Message)
		if f.Path != "" && !strings.Contains(f.Message, f.Path) {
			sb.WriteString(" (" + f.Path + ")")
		}
	}
	return sb.String()
}

type StoreGapError struct {
	Platform string
	Artifact string
	Cause    error
}

func (g *StoreGapError) Error() string {
	s := fmt.Sprintf("store gap: Rotten Apple's package format does not accept platform %q yet (%v)", g.Platform, g.Cause)
	if g.Artifact != "" {
		s += "; the signed app itself is at " + g.Artifact
	}
	return s + " (see docs/PLATFORMS.md#store-gaps)"
}

func (g *StoreGapError) Unwrap() error { return g.Cause }

func storeGap(m rarxai.Manifest, err error) *StoreGapError {
	if len(m.Platforms) == 0 || !errors.Is(err, rarxai.ErrManifest) {
		return nil
	}
	p := m.Platforms[0].OS
	if p == "macos" || p == "windows" {
		if !strings.Contains(err.Error(), "arch") {
			return nil
		}
	}
	if strings.Contains(err.Error(), "platform os") || strings.Contains(err.Error(), "arch ") {
		return &StoreGapError{Platform: p + "/" + strings.Join(m.Platforms[0].Arch, ","), Cause: err}
	}
	return nil
}
