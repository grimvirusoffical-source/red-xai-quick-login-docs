package quicklaunch

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// FileKind is what the first bytes of a file say it is.
type FileKind string

const (
	KindMachO   FileKind = "macho"
	KindFat     FileKind = "macho-fat"
	KindFat64   FileKind = "macho-fat64"
	KindELF     FileKind = "elf"
	KindPE      FileKind = "pe"
	KindScript  FileKind = "script"
	KindZip     FileKind = "zip"
	KindPlistB  FileKind = "bplist"
	KindEmpty   FileKind = "empty"
	KindOther   FileKind = "other"
	KindJavaCls FileKind = "java-class"
)

// Sniff classifies a file by magic bytes. It never trusts the extension.
func Sniff(head []byte) FileKind {
	if len(head) == 0 {
		return KindEmpty
	}
	if len(head) >= 4 {
		m := binary.BigEndian.Uint32(head[:4])
		switch m {
		case 0xFEEDFACE, 0xFEEDFACF, 0xCEFAEDFE, 0xCFFAEDFE:
			return KindMachO
		case 0xCAFEBABE, 0xBEBAFECA:
			// Fat headers and Java class files share 0xCAFEBABE. A fat header's arch count is
			// small (< 20); a class file's next field is a minor version then a major >= 45.
			if len(head) >= 8 {
				n := binary.BigEndian.Uint32(head[4:8])
				if n >= 1 && n < 20 {
					return KindFat
				}
				return KindJavaCls
			}
			return KindFat
		case 0xCAFEBABF, 0xBFBAFECA:
			return KindFat64
		}
		if head[0] == 0x7F && head[1] == 'E' && head[2] == 'L' && head[3] == 'F' {
			return KindELF
		}
		if head[0] == 'P' && head[1] == 'K' && head[2] == 3 && head[3] == 4 {
			return KindZip
		}
	}
	if len(head) >= 2 && head[0] == 'M' && head[1] == 'Z' {
		return KindPE
	}
	if len(head) >= 2 && head[0] == '#' && head[1] == '!' {
		return KindScript
	}
	if bytes.HasPrefix(head, []byte("bplist00")) {
		return KindPlistB
	}
	return KindOther
}

// SliceInfo describes one architecture slice of a Mach-O file.
type SliceInfo struct {
	Arch       string // arm64 | x86_64 | arm64e | i386 | arm | other(<cpu>)
	FileType   string // exec | dylib | bundle | object | other
	Platform   int    // LC_BUILD_VERSION platform; 1 = macOS; 0 = not present (legacy LC_VERSION_MIN_MACOSX is mapped to 1)
	MinOS      string // "13.0"
	SDK        string
	HasSig     bool // LC_CODE_SIGNATURE present (not verified)
	Libraries  []string
	UsesSwift  bool
	LegacyArch bool
}

// MachOInfo describes a Mach-O (thin or fat) file.
type MachOInfo struct {
	Fat    bool
	Slices []SliceInfo
}

// Archs lists the architectures.
func (m *MachOInfo) Archs() []string {
	var out []string
	for _, s := range m.Slices {
		out = append(out, s.Arch)
	}
	sort.Strings(out)
	return out
}

// HasArch reports whether a slice has arch a.
func (m *MachOInfo) HasArch(a string) bool {
	for _, s := range m.Slices {
		if s.Arch == a {
			return true
		}
	}
	return false
}

func cpuName(c macho.Cpu, sub uint32) (string, bool) {
	switch c {
	case macho.CpuAmd64:
		return "x86_64", false
	case macho.CpuArm64:
		if sub&0xFFFFFF == 2 {
			return "arm64e", false
		}
		return "arm64", false
	case macho.Cpu386:
		return "i386", true
	case macho.CpuArm:
		return "arm", true
	case macho.CpuPpc, macho.CpuPpc64:
		return "ppc", true
	}
	return fmt.Sprintf("cpu(%d)", uint32(c)), true
}

func fileTypeName(t macho.Type) string {
	switch t {
	case macho.TypeExec:
		return "exec"
	case macho.TypeDylib:
		return "dylib"
	case macho.TypeBundle:
		return "bundle"
	case macho.TypeObj:
		return "object"
	}
	return "other"
}

func versionString(v uint32) string {
	major, minor, patch := v>>16, (v>>8)&0xff, v&0xff
	if patch != 0 {
		return fmt.Sprintf("%d.%d.%d", major, minor, patch)
	}
	return fmt.Sprintf("%d.%d", major, minor)
}

// ParseVersion turns "13.0.1" into the packed xxxx.yy.zz form (major<<16|minor<<8|patch).
func ParseVersion(s string) (uint32, bool) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) == 0 || len(parts) > 3 || parts[0] == "" {
		return 0, false
	}
	var v [3]uint32
	for i, p := range parts {
		var n uint32
		if p == "" {
			return 0, false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + uint32(c-'0')
			if n > 255 && i > 0 || n > 65535 {
				return 0, false
			}
		}
		v[i] = n
	}
	return v[0]<<16 | v[1]<<8 | v[2], true
}

const (
	lcSegment64        = 0x19
	lcCodeSignature    = 0x1d
	lcVersionMinMacOSX = 0x24
	lcBuildVersion     = 0x32
)

func sliceFromFile(f *macho.File) SliceInfo {
	arch, legacy := cpuName(f.Cpu, f.SubCpu)
	si := SliceInfo{Arch: arch, FileType: fileTypeName(f.Type), LegacyArch: legacy}
	bo := f.ByteOrder
	for _, l := range f.Loads {
		raw, ok := l.(macho.LoadBytes)
		if !ok || len(raw) < 8 {
			continue
		}
		cmd := bo.Uint32(raw[0:4])
		switch cmd {
		case lcBuildVersion:
			if len(raw) >= 20 {
				si.Platform = int(bo.Uint32(raw[8:12]))
				si.MinOS = versionString(bo.Uint32(raw[12:16]))
				si.SDK = versionString(bo.Uint32(raw[16:20]))
			}
		case lcVersionMinMacOSX:
			if len(raw) >= 16 && si.Platform == 0 {
				si.Platform = 1
				si.MinOS = versionString(bo.Uint32(raw[8:12]))
				si.SDK = versionString(bo.Uint32(raw[12:16]))
			}
		case lcCodeSignature:
			si.HasSig = true
		}
	}
	libs, _ := f.ImportedLibraries()
	si.Libraries = libs
	for _, s := range libs {
		if strings.Contains(s, "libswiftCore") {
			si.UsesSwift = true
		}
	}
	return si
}

// ErrNotMachO is returned for files that are not Mach-O.
var ErrNotMachO = errors.New("not a Mach-O file")

// ParseMachO parses a thin or fat Mach-O from r.
func ParseMachO(r io.ReaderAt) (*MachOInfo, error) {
	var head [8]byte
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return nil, ErrNotMachO
	}
	switch Sniff(head[:]) {
	case KindMachO:
		f, err := macho.NewFile(r)
		if err != nil {
			return nil, fmt.Errorf("mach-o: %w", err)
		}
		defer f.Close()
		return &MachOInfo{Slices: []SliceInfo{sliceFromFile(f)}}, nil
	case KindFat:
		ff, err := macho.NewFatFile(r)
		if err != nil {
			return nil, fmt.Errorf("fat mach-o: %w", err)
		}
		defer ff.Close()
		info := &MachOInfo{Fat: true}
		for _, a := range ff.Arches {
			info.Slices = append(info.Slices, sliceFromFile(a.File))
		}
		return info, nil
	case KindFat64:
		return nil, errors.New("64-bit fat headers are not supported")
	}
	return nil, ErrNotMachO
}

// ParseMachOFile opens path.
func ParseMachOFile(path string) (*MachOInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseMachO(f)
}
