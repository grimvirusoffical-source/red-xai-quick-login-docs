// Package winpack inspects a Windows app (a folder with one top-level .exe, or a single portable .exe)
// and builds a Rotten Apple manifest for it (platform windows, arch x86_64 or arm64).
//
// Layout in the .rarxai: Payload/<Folder>/... with the main program at Payload/<Folder>/<Main>.exe.
// rarxai's entry.path must be a directory, and the manifest has no field for the program inside it, so
// the rule matches the macOS one ("one executable in Contents/MacOS"): exactly one .exe at the top of
// the folder. Helpers belong in sub-folders. See docs/PLATFORMS.md#store-gaps for the store-side gaps.
package winpack

import (
	"bytes"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"rottenapple"
	rq "rottenapple/quicklaunch"
	"rottenapple/rarxai"
	"rottenapple/services"
)

// Report is what Inspect found.
type Report struct {
	Path     string       `json:"path"`
	Folder   string       `json:"folder"` // payload folder name
	Main     string       `json:"main"`   // main .exe, relative to the folder
	Arch     string       `json:"arch"`   // x86_64 | arm64 (rarxai names)
	Machine  string       `json:"machine"`
	GUI      bool         `json:"gui"`
	PEFiles  int          `json:"peFiles"`
	Files    int          `json:"files"`
	Bytes    int64        `json:"bytes"`
	Runtimes []string     `json:"bundledRuntimes"`
	Findings []rq.Finding `json:"findings"`
	// Staged is set when the input was a single .exe: the temporary folder holding it (remove after packing).
	Staged string `json:"-"`
}

func (r *Report) add(sev rq.Severity, code, p, f string, a ...interface{}) {
	r.Findings = append(r.Findings, rq.Finding{Severity: sev, Code: code, Path: p, Message: fmt.Sprintf(f, a...)})
}

// OK reports whether there are no error findings.
func (r *Report) OK() bool { return len(r.Errors()) == 0 }

// Errors returns the error findings.
func (r *Report) Errors() []rq.Finding {
	out := []rq.Finding{}
	for _, f := range r.Findings {
		if f.Severity == rq.SevError {
			out = append(out, f)
		}
	}
	return out
}

// Dir is the folder that becomes the payload.
func (r *Report) Dir() string {
	if r.Staged != "" {
		return filepath.Join(r.Staged, r.Folder)
	}
	return r.Path
}

// Looks reports whether p looks like a Windows app (a .exe, or a folder with a .exe at its top).
func Looks(p string) bool {
	st, err := os.Stat(p)
	if err != nil {
		return false
	}
	if !st.IsDir() {
		return strings.EqualFold(filepath.Ext(p), ".exe")
	}
	if strings.EqualFold(filepath.Ext(p), ".app") {
		return false
	}
	ents, _ := os.ReadDir(p)
	for _, e := range ents {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".exe") {
			return true
		}
	}
	return false
}

var machines = map[uint16]string{pe.IMAGE_FILE_MACHINE_AMD64: "x86_64", pe.IMAGE_FILE_MACHINE_ARM64: "arm64", pe.IMAGE_FILE_MACHINE_I386: "x86", pe.IMAGE_FILE_MACHINE_ARMNT: "arm"}

const fileDLL = 0x2000

// Inspect looks at a Windows app without running it.
func Inspect(p string) (*Report, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	r := &Report{Path: abs, Findings: []rq.Finding{}, Runtimes: []string{}}
	if !st.IsDir() {
		if !strings.EqualFold(filepath.Ext(abs), ".exe") {
			return nil, fmt.Errorf("%s is not a .exe or an app folder", p)
		}
		// a portable single-file app: stage it as <Name>/<Name>.exe
		tmp, err := os.MkdirTemp("", "ql-winapp-")
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
		if err := os.MkdirAll(filepath.Join(tmp, name), 0o755); err != nil {
			return nil, err
		}
		if err := copyFile(abs, filepath.Join(tmp, name, filepath.Base(abs))); err != nil {
			os.RemoveAll(tmp)
			return nil, err
		}
		r.Staged, r.Folder = tmp, name
	} else {
		r.Folder = filepath.Base(abs)
	}
	dir := r.Dir()
	if strings.EqualFold(filepath.Ext(dir), ".app") {
		r.add(rq.SevError, "macos_bundle", "", "this is a macOS .app; pack it with --target macos")
		return r, nil
	}
	var tops []string
	machinesSeen := map[string]bool{}
	err = filepath.Walk(dir, func(fp string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, fp)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			t, _ := os.Readlink(fp)
			if filepath.IsAbs(t) || strings.HasPrefix(path.Clean(path.Join(path.Dir(rel), filepath.ToSlash(t))), "..") {
				r.add(rq.SevError, "symlink_escape", rel, "link points outside the app folder")
			}
			return nil
		}
		if fi.IsDir() {
			if strings.EqualFold(filepath.Ext(fp), ".app") {
				r.add(rq.SevError, "wrong_os_bundle", rel, "macOS .app inside a Windows app")
			}
			return nil
		}
		r.Files++
		r.Bytes += fi.Size()
		low := strings.ToLower(rel)
		switch {
		case strings.HasSuffix(low, "resources/app.asar") || strings.HasSuffix(low, "resources/electron.asar"):
			addOnce(&r.Runtimes, "electron")
		case strings.HasPrefix(path.Base(low), "python3") && strings.HasSuffix(low, ".dll"):
			addOnce(&r.Runtimes, "python")
		case strings.HasSuffix(low, "/jvm.dll"):
			addOnce(&r.Runtimes, "java")
		}
		for _, bad := range []string{".msi", ".pkg", ".dmg"} {
			if strings.HasSuffix(low, bad) {
				r.add(rq.SevError, "installer_inside", rel, "installers inside an app are not allowed (ship the installed files)")
			}
		}
		h := make([]byte, 4)
		if f, err := os.Open(fp); err == nil {
			io.ReadFull(f, h)
			f.Close()
		}
		if isMachO(h) {
			r.add(rq.SevError, "wrong_os_binary", rel, "macOS (Mach-O) binary inside a Windows app")
		}
		if h[0] == 'M' && h[1] == 'Z' && (strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".dll")) {
			r.PEFiles++
			if m, _, isDLL, err := peInfo(fp); err == nil {
				if !isDLL {
					machinesSeen[m] = true
				}
			} else {
				r.add(rq.SevError, "bad_pe", rel, "not a valid Windows program: %v", err)
			}
		}
		if !strings.Contains(rel, "/") && strings.HasSuffix(low, ".exe") {
			tops = append(tops, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(tops)
	switch len(tops) {
	case 0:
		r.add(rq.SevError, "no_exe", "", "no .exe at the top of the folder")
		return r, nil
	case 1:
		r.Main = tops[0]
	default:
		r.add(rq.SevError, "many_exe", "", "more than one .exe at the top of the folder (%s): keep only the main program there and move helpers (updaters, uninstallers) into a sub-folder; the store has no field yet to name the main program", strings.Join(tops, ", "))
		return r, nil
	}
	m, gui, isDLL, err := peInfo(filepath.Join(dir, r.Main))
	if err != nil {
		r.add(rq.SevError, "bad_pe", r.Main, "not a valid Windows program: %v", err)
		return r, nil
	}
	if isDLL {
		r.add(rq.SevError, "main_is_dll", r.Main, "the main .exe is a DLL")
	}
	r.Machine, r.GUI = m, gui
	switch m {
	case "x86_64", "arm64":
		r.Arch = m
	case "x86", "arm":
		r.add(rq.SevError, "unsupported_arch", r.Main, "%s (32-bit) programs are not supported; build for x64 or arm64", m)
	default:
		r.add(rq.SevError, "unsupported_arch", r.Main, "unknown machine type %s", m)
	}
	for k := range machinesSeen {
		if k != r.Arch && r.Arch != "" {
			r.add(rq.SevWarn, "mixed_arch", "", "the folder also has %s programs; the main program is %s", k, r.Arch)
		}
	}
	if !gui {
		r.add(rq.SevWarn, "console_app", r.Main, "a console program: it opens a terminal window when started from the launcher")
	}
	return r, nil
}

func peInfo(p string) (machine string, gui, isDLL bool, err error) {
	f, err := pe.Open(p)
	if err != nil {
		return "", false, false, err
	}
	defer f.Close()
	machine = machines[f.FileHeader.Machine]
	if machine == "" {
		machine = fmt.Sprintf("0x%04x", f.FileHeader.Machine)
	}
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		gui = oh.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	case *pe.OptionalHeader32:
		gui = oh.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	}
	return machine, gui, f.FileHeader.Characteristics&fileDLL != 0, nil
}

func isMachO(h []byte) bool {
	for _, m := range [][]byte{{0xcf, 0xfa, 0xed, 0xfe}, {0xce, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe}, {0xfe, 0xed, 0xfa, 0xcf}} {
		if bytes.Equal(h, m) {
			return true
		}
	}
	return false
}

func addOnce(l *[]string, v string) {
	for _, x := range *l {
		if x == v {
			return
		}
	}
	*l = append(*l, v)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Options are the developer's choices (a Windows program has no bundle id or plist to read them from).
type Options struct {
	AppID, Name, Version string
	Build                int
	Team                 string
	Services             []string
	Channel, Rating      string
	Flags                []string
	MinOS                string // default 10.0
	MinRAMMB, MinDiskMB  int
	Tool                 string
	Data                 *rarxai.Data
	Links                []rarxai.Link
}

// ManifestFor builds the manifest template and the payload prefix ("Payload/<Folder>").
func ManifestFor(r *Report, o Options) (rarxai.Manifest, string, error) {
	if !r.OK() {
		var msgs []string
		for _, f := range r.Errors() {
			msgs = append(msgs, f.Code+": "+f.Message)
		}
		return rarxai.Manifest{}, "", fmt.Errorf("the app has %d blocking problem(s): %s", len(msgs), strings.Join(msgs, "; "))
	}
	if o.AppID == "" {
		return rarxai.Manifest{}, "", errors.New("a Windows app needs --app-id (reverse-DNS, e.g. com.example.app): Windows programs carry no bundle id")
	}
	for _, s := range o.Services {
		if !services.Valid(s) {
			return rarxai.Manifest{}, "", fmt.Errorf("unknown service %q", s)
		}
	}
	prefix := "Payload/" + r.Folder
	kind := "native"
	if len(r.Runtimes) > 0 {
		kind = r.Runtimes[0]
	}
	disk := o.MinDiskMB
	if disk == 0 {
		disk = int(r.Bytes>>20)*2 + 50
	}
	ram := o.MinRAMMB
	if ram == 0 {
		ram = 512
		if kind == "electron" {
			ram = 1024
		}
	}
	m := rarxai.Manifest{
		Format:    rarxai.FormatVersion,
		AppID:     strings.ToLower(o.AppID),
		Name:      first(o.Name, strings.TrimSuffix(r.Main, filepath.Ext(r.Main))),
		Version:   first(o.Version, "0.0.0"),
		Build:     o.Build,
		Channel:   first(o.Channel, "production"),
		Team:      o.Team,
		Platforms: []rarxai.Platform{{OS: "windows", Arch: []string{r.Arch}, MinOS: first(o.MinOS, "10.0")}},
		// rarxai (5f74151+) runs a Windows build from its .exe entry: entry.type "exe", path = the main program
		Entry:    rarxai.EntryPoint{Type: "exe", Path: prefix + "/" + filepath.ToSlash(r.Main), BundleID: strings.ToLower(o.AppID)},
		Runtime:  rarxai.Runtime{Kind: kind, Languages: []string{}, Bundled: true},
		Hardware: rarxai.Hardware{MinRAMMB: ram, MinDiskMB: disk, GPU: "none", Source: "guessed"},
		Age:      rarxai.Age{Rating: first(o.Rating, "everyone"), ContentFlags: o.Flags},
		Launcher: rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:   rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
	}
	if o.MinRAMMB != 0 || o.MinDiskMB != 0 {
		m.Hardware.Source = "declared"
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

func first(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}
