// Package quicklaunch is the Quick Launch core: inspect a macOS app bundle at the file level
// (magic bytes, Mach-O structure, Info.plist, bundle layout), guess hardware requirements, check
// services against what a key may use, pack and sign a .rarxai, and upload it to ra-core.
package quicklaunch

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"rottenapple/rarxai"
)

// Severity of a finding.
type Severity string

const (
	SevError Severity = "error"
	SevWarn  Severity = "warn"
	SevInfo  Severity = "info"
)

// Finding is one result of inspection.
type Finding struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Path     string   `json:"path,omitempty"`
	Message  string   `json:"message"`
}

// Report is what Inspect found.
type Report struct {
	Path       string                 `json:"path"`
	Kind       string                 `json:"kind"` // app-bundle | not-a-bundle
	BundleName string                 `json:"bundleName"`
	BundleID   string                 `json:"bundleId"`
	Version    string                 `json:"version"`
	BuildNum   string                 `json:"build"`
	Executable string                 `json:"executable"`
	PlistMinOS string                 `json:"plistMinOS"`
	Archs      []string               `json:"archs"`
	MainExec   *MachOInfo             `json:"mainExec,omitempty"`
	Frameworks []string               `json:"frameworks"` // imported system framework/library names (union)
	Files      int                    `json:"files"`
	Bytes      int64                  `json:"bytes"`
	Runtimes   []string               `json:"bundledRuntimes"`
	Findings   []Finding              `json:"findings"`
	Plist      map[string]interface{} `json:"-"`
}

// OK reports whether there are no error findings.
func (r *Report) OK() bool {
	for _, f := range r.Findings {
		if f.Severity == SevError {
			return false
		}
	}
	return true
}

// Errors returns the error findings.
func (r *Report) Errors() []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Severity == SevError {
			out = append(out, f)
		}
	}
	return out
}

func (r *Report) add(sev Severity, code, p, format string, a ...interface{}) {
	r.Findings = append(r.Findings, Finding{Severity: sev, Code: code, Path: p, Message: fmt.Sprintf(format, a...)})
}

// InspectOptions bound the work.
type InspectOptions struct {
	MaxFiles  int   // default 200000
	MaxMachOs int   // Mach-O files parsed in detail beyond the main executable (default 300)
	MaxBytes  int64 // default 4 GiB
}

func (o *InspectOptions) defaults() {
	if o.MaxFiles == 0 {
		o.MaxFiles = 200000
	}
	if o.MaxMachOs == 0 {
		o.MaxMachOs = 300
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = 4 << 30
	}
}

func head(p string, n int) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, n)
	m, err := io.ReadFull(f, b)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	return b[:m], err
}

// Inspect examines an .app bundle directory and never executes anything in it.
func Inspect(p string, opt InspectOptions) (*Report, error) {
	opt.defaults()
	r := &Report{Path: p, Kind: "not-a-bundle", Archs: []string{}, Frameworks: []string{}, Runtimes: []string{}}
	li, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	r.BundleName = strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	if !li.IsDir() {
		// A file named like an app: say what it really is.
		h, _ := head(p, 16)
		r.add(SevError, "not_a_bundle", "", "%s is a file, not an app bundle directory (contents look like: %s)", filepath.Base(p), Sniff(h))
		return r, nil
	}
	if !strings.HasSuffix(strings.ToLower(filepath.Base(p)), ".app") {
		r.add(SevError, "not_an_app", "", "%s does not end in .app", filepath.Base(p))
		return r, nil
	}
	r.Kind = "app-bundle"

	// Info.plist
	ip := filepath.Join(p, "Contents", "Info.plist")
	pb, err := os.ReadFile(ip)
	switch {
	case err != nil:
		r.add(SevError, "no_info_plist", "Contents/Info.plist", "Contents/Info.plist is missing or unreadable")
	case len(pb) > 4<<20:
		r.add(SevError, "plist_unreadable", "Contents/Info.plist", "Info.plist is larger than 4 MiB")
	default:
		pl, perr := ParsePlist(pb)
		if perr != nil {
			r.add(SevError, "plist_unreadable", "Contents/Info.plist", "Info.plist cannot be parsed: %v", perr)
		} else {
			r.Plist = pl
			r.BundleID = plistString(pl, "CFBundleIdentifier")
			r.Executable = plistString(pl, "CFBundleExecutable")
			r.Version = plistString(pl, "CFBundleShortVersionString")
			r.BuildNum = plistString(pl, "CFBundleVersion")
			r.PlistMinOS = plistString(pl, "LSMinimumSystemVersion")
			if n := plistString(pl, "CFBundleName"); n != "" {
				r.BundleName = n
			}
			if r.BundleID == "" {
				r.add(SevError, "no_bundle_id", "Contents/Info.plist", "CFBundleIdentifier is missing")
			}
			if r.Executable == "" {
				r.add(SevError, "no_executable_key", "Contents/Info.plist", "CFBundleExecutable is missing")
			}
			if plistString(pl, "CFBundlePackageType") != "" && plistString(pl, "CFBundlePackageType") != "APPL" {
				r.add(SevError, "not_an_application", "Contents/Info.plist", "CFBundlePackageType is %q, not APPL", plistString(pl, "CFBundlePackageType"))
			}
		}
	}

	// Main executable
	var mainRel string
	if r.Executable != "" {
		if strings.ContainsAny(r.Executable, "/\\") || r.Executable == ".." || r.Executable == "." {
			r.add(SevError, "bad_executable_name", "", "CFBundleExecutable %q is not a plain file name", r.Executable)
		} else {
			mainRel = path.Join("Contents", "MacOS", r.Executable)
			mp := filepath.Join(p, filepath.FromSlash(mainRel))
			mi, merr := os.Lstat(mp)
			switch {
			case merr != nil:
				r.add(SevError, "no_executable", mainRel, "main executable %s does not exist", mainRel)
			case !mi.Mode().IsRegular():
				r.add(SevError, "bad_executable", mainRel, "main executable is not a regular file (symlinks are not accepted here)")
			default:
				h, _ := head(mp, 16)
				k := Sniff(h)
				switch k {
				case KindMachO, KindFat:
					mi2, perr := ParseMachOFile(mp)
					if perr != nil {
						r.add(SevError, "macho_unreadable", mainRel, "Mach-O cannot be parsed: %v", perr)
					} else {
						r.MainExec = mi2
						r.Archs = mi2.Archs()
					}
				default:
					r.add(SevError, "executable_not_macho", mainRel, "main executable is not a Mach-O binary (looks like: %s)", k)
				}
			}
		}
	}
	if r.MainExec != nil {
		r.checkMainExec(mainRel)
	}

	// Walk the bundle.
	fw := map[string]bool{}
	for _, s := range sliceLibs(r.MainExec) {
		fw[s] = true
	}
	machoCount := 0
	var total int64
	werr := filepath.WalkDir(p, func(fp string, d fs.DirEntry, werr error) error {
		if werr != nil {
			r.add(SevError, "unreadable", fp, "cannot read: %v", werr)
			return nil
		}
		if fp == p {
			return nil
		}
		rel, _ := filepath.Rel(p, fp)
		rel = filepath.ToSlash(rel)
		r.Files++
		if r.Files > opt.MaxFiles {
			r.add(SevError, "too_many_files", "", "more than %d files", opt.MaxFiles)
			return fs.SkipAll
		}
		low := strings.ToLower(rel)
		for _, el := range strings.Split(low, "/") {
			for _, sfx := range []string{".kext", ".pkg", ".mpkg"} {
				if strings.HasSuffix(el, sfx) {
					r.add(SevError, "forbidden_item", rel, "%s items (kernel extensions and installer packages) are not allowed", sfx)
				}
			}
		}
		info, ierr := d.Info()
		if ierr != nil {
			r.add(SevError, "unreadable", rel, "cannot stat: %v", ierr)
			return nil
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			t, _ := os.Readlink(fp)
			// path inside the app root, so ".." can't climb above the bundle
			if rarxai.SymlinkEscapes(rel, t) {
				r.add(SevError, "symlink_escape", rel, "symlink target %q leaves the bundle", t)
			}
			return nil
		case d.IsDir():
			return nil
		case !mode.IsRegular():
			r.add(SevError, "special_file", rel, "device, pipe or socket files are not allowed")
			return nil
		}
		if mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			r.add(SevError, "setuid", rel, "setuid/setgid/sticky bit set")
		}
		if linkCount(info) > 1 {
			r.add(SevError, "hardlink", rel, "hard-linked file (link count %d)", linkCount(info))
		}
		total += info.Size()
		if total > opt.MaxBytes {
			r.add(SevError, "too_big", "", "bundle larger than %d bytes", opt.MaxBytes)
			return fs.SkipAll
		}
		h, herr := head(fp, 16)
		if herr != nil {
			r.add(SevError, "unreadable", rel, "cannot read: %v", herr)
			return nil
		}
		k := Sniff(h)
		exec := mode.Perm()&0o111 != 0
		switch k {
		case KindELF:
			r.add(SevError, "wrong_os_binary", rel, "Linux (ELF) executable inside a macOS app")
		case KindPE:
			r.add(SevError, "wrong_os_binary", rel, "Windows (PE) executable inside a macOS app")
		case KindFat64:
			r.add(SevWarn, "fat64", rel, "64-bit fat Mach-O is not inspected")
		case KindMachO, KindFat:
			if rel == mainRel {
				return nil
			}
			machoCount++
			if machoCount <= opt.MaxMachOs {
				mi, perr := ParseMachOFile(fp)
				if perr != nil {
					r.add(SevWarn, "macho_unreadable", rel, "Mach-O cannot be parsed: %v", perr)
					return nil
				}
				for _, s := range mi.Slices {
					for _, l := range s.Libraries {
						fw[l] = true
					}
					if s.Platform != 0 && s.Platform != 1 {
						r.add(SevError, "wrong_platform", rel, "%s slice targets platform %d, not macOS", s.Arch, s.Platform)
					}
				}
				if r.MainExec != nil && strings.HasPrefix(rel, "Contents/Frameworks/") {
					for _, ma := range r.MainExec.Archs() {
						if !mi.HasArch(ma) && (ma == "arm64" || ma == "x86_64") {
							r.add(SevWarn, "missing_arch_slice", rel, "library has no %s slice but the main executable does", ma)
						}
					}
				}
			}
		case KindScript:
			if exec {
				r.add(SevWarn, "script_executable", rel, "executable script (needs review)")
			}
		case KindJavaCls, KindZip, KindPlistB, KindEmpty, KindOther:
		}
		lowBase := strings.ToLower(path.Base(rel))
		switch {
		case strings.HasPrefix(rel, "Contents/Frameworks/Electron Framework.framework/") && !contains(r.Runtimes, "electron"):
			r.Runtimes = append(r.Runtimes, "electron")
		case strings.HasPrefix(rel, "Contents/Frameworks/Python.framework/") && !contains(r.Runtimes, "python"):
			r.Runtimes = append(r.Runtimes, "python")
		case (strings.Contains(rel, "/jre/") || strings.Contains(rel, "/runtime/Contents/Home/") || lowBase == "libjvm.dylib") && !contains(r.Runtimes, "java"):
			r.Runtimes = append(r.Runtimes, "java")
		}
		return nil
	})
	if werr != nil {
		return nil, werr
	}
	r.Bytes = total
	for l := range fw {
		r.Frameworks = append(r.Frameworks, l)
	}
	sort.Strings(r.Frameworks)
	sort.Strings(r.Runtimes)
	if machoCount > opt.MaxMachOs {
		r.add(SevInfo, "macho_limit", "", "%d Mach-O files in the bundle; only the first %d were parsed", machoCount, opt.MaxMachOs)
	}
	return r, nil
}

func contains(s []string, v string) bool {
	for _, e := range s {
		if e == v {
			return true
		}
	}
	return false
}

func sliceLibs(m *MachOInfo) []string {
	if m == nil {
		return nil
	}
	var out []string
	for _, s := range m.Slices {
		out = append(out, s.Libraries...)
	}
	return out
}

// checkMainExec applies the Mach-O rules to the main executable.
func (r *Report) checkMainExec(rel string) {
	m := r.MainExec
	var minoses []uint32
	for _, s := range m.Slices {
		if s.LegacyArch {
			r.add(SevError, "unsupported_arch", rel, "%s slice is not supported (arm64 and x86_64 only)", s.Arch)
		}
		if s.Platform != 0 && s.Platform != 1 {
			r.add(SevError, "wrong_platform", rel, "%s slice targets platform %d, not macOS (1)", s.Arch, s.Platform)
		}
		if s.Platform == 0 {
			r.add(SevWarn, "no_platform", rel, "%s slice has no platform/min-OS load command", s.Arch)
		}
		if s.FileType != "exec" {
			r.add(SevError, "not_executable_type", rel, "%s slice is a %s, not an executable", s.Arch, s.FileType)
		}
		if (s.Arch == "arm64" || s.Arch == "arm64e") && !s.HasSig {
			r.add(SevWarn, "unsigned_arm64", rel, "arm64 slice has no code signature; Apple silicon will not run it unsigned (ad-hoc signing is enough)")
		}
		if v, ok := ParseVersion(s.MinOS); ok {
			minoses = append(minoses, v)
		}
	}
	if m.Fat {
		r.add(SevInfo, "fat_binary", rel, "universal binary: %s", strings.Join(m.Archs(), ", "))
	}
	// Info.plist vs the binary
	if r.Plist != nil {
		for _, a := range plistStrings(r.Plist, "LSArchitecturePriority") {
			if !m.HasArch(a) {
				r.add(SevError, "arch_mismatch", "Contents/Info.plist", "LSArchitecturePriority lists %q but the executable has only %s", a, strings.Join(m.Archs(), ", "))
			}
		}
		if r.PlistMinOS != "" {
			pv, ok := ParseVersion(r.PlistMinOS)
			if !ok {
				r.add(SevWarn, "bad_min_os", "Contents/Info.plist", "LSMinimumSystemVersion %q is not a version", r.PlistMinOS)
			} else {
				for _, mv := range minoses {
					if pv < mv {
						r.add(SevWarn, "min_os_mismatch", "Contents/Info.plist", "LSMinimumSystemVersion %s is lower than the binary's minimum macOS %s", r.PlistMinOS, versionString(mv))
						break
					}
				}
			}
		}
	}
}
