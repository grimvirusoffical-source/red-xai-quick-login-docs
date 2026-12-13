package quicklaunch

import (
	"fmt"
	"rottenapple"
	"strconv"
	"strings"

	"rottenapple/rarxai"
	"rottenapple/services"
)

// ManifestOptions are the developer's choices when turning an inspected bundle into a manifest.
type ManifestOptions struct {
	Team     string
	Services []string
	Channel  string // default production
	Rating   string // default everyone
	Flags    []string
	Name     string         // default: bundle name
	Version  string         // default: CFBundleShortVersionString
	Build    int            // default: CFBundleVersion if numeric
	Hardware *HardwareGuess // nil = use Guess
	Tool     string
	// MinLauncher is the oldest launcher that may install this build; default: this release (VERSION).
	MinLauncher string
	// Data and Links are copied into the manifest as given (docs/CONNECT.md). The matching services
	// (data.redx, data.storage) are added when missing, so the cross-check passes for what was asked.
	Data  *rarxai.Data
	Links []rarxai.Link
}

// ManifestFor builds a manifest template (Integrity, Signer and CreatedAt are filled by Pack).
// The payload layout is Payload/<bundle>.app.
func ManifestFor(r *Report, bundleDir string, o ManifestOptions) (rarxai.Manifest, string, error) {
	if !r.OK() {
		return rarxai.Manifest{}, "", fmt.Errorf("the bundle has %d blocking problem(s); run `ql inspect`", len(r.Errors()))
	}
	for _, s := range o.Services {
		if !services.Valid(s) {
			return rarxai.Manifest{}, "", fmt.Errorf("unknown service %q", s)
		}
	}
	g := o.Hardware
	if g == nil {
		gg := Guess(r)
		g = &gg
	}
	appDir := bundleBase(bundleDir)
	prefix := "Payload/" + appDir
	var archs []string
	for _, a := range r.Archs {
		switch a {
		case "arm64", "arm64e":
			if !contains(archs, "arm64") {
				archs = append(archs, "arm64")
			}
		case "x86_64":
			archs = append(archs, "x86_64")
		}
	}
	m := rarxai.Manifest{
		Format:    rarxai.FormatVersion,
		AppID:     strings.ToLower(r.BundleID),
		Name:      firstNonEmpty(o.Name, r.BundleName),
		Version:   firstNonEmpty(o.Version, r.Version),
		Channel:   firstNonEmpty(o.Channel, "production"),
		Team:      o.Team,
		Platforms: []rarxai.Platform{{OS: "macos", Arch: archs, MinOS: g.MinOS}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: prefix, BundleID: r.BundleID},
		Runtime:   rarxai.Runtime{Kind: runtimeKind(r), Languages: []string{}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: g.MinRAMMB, MinDiskMB: g.MinDiskMB, GPU: g.GPU, NeuralEngine: g.NeuralEngine, Source: g.Source},
		Age:       rarxai.Age{Rating: firstNonEmpty(o.Rating, "everyone"), ContentFlags: o.Flags},
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: firstNonEmpty(o.MinLauncher, rottenapple.Version())},
	}
	if m.Version == "" {
		m.Version = "0.0.0"
	}
	if o.Build != 0 {
		m.Build = o.Build
	} else if n, err := strconv.Atoi(r.BuildNum); err == nil && n >= 0 {
		m.Build = n
	}
	svcs := append([]string{}, o.Services...)
	if o.Data != nil {
		if o.Data.Database.Kind == "redx" && !contains(svcs, "data.redx") {
			svcs = append(svcs, "data.redx")
		}
		if o.Data.Storage != nil && o.Data.Storage.Kind != "none" && !contains(svcs, "data.storage") {
			svcs = append(svcs, "data.storage")
		}
	}
	for _, s := range svcs {
		m.Services = append(m.Services, rarxai.Service{ID: s, V: 1})
	}
	m.Data, m.Links = o.Data, o.Links
	if len(o.Flags) > 0 {
		m.Age.Rating = "18+"
	}
	return m, prefix, nil
}

func bundleBase(p string) string {
	p = strings.TrimRight(p, "/\\")
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		p = p[i+1:]
	}
	return p
}

func runtimeKind(r *Report) string {
	for _, k := range []string{"electron", "python", "java"} {
		if contains(r.Runtimes, k) {
			return k
		}
	}
	return "native"
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
