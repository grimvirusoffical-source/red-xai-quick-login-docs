package quicklaunch

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
)

var (
	fixDir   string
	machoARM []byte
	machoX86 []byte
	elfBin   []byte
	peBin    []byte
)

const fixtureSrc = `package main

import "fmt"

func main() { fmt.Println("fixture") }
`

func crossBuild(dir, goos, goarch string) ([]byte, error) {
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte(fixtureSrc), 0o644); err != nil {
		return nil, err
	}
	out := filepath.Join(dir, fmt.Sprintf("fix-%s-%s", goos, goarch))
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, src)
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOFLAGS=")
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go build %s/%s: %v\n%s", goos, goarch, err, b)
	}
	return os.ReadFile(out)
}

func TestMain(m *testing.M) {
	var err error
	fixDir, err = os.MkdirTemp("", "ql-fixtures-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(fixDir)
	for _, t := range []struct {
		os, arch string
		dst      *[]byte
	}{{"darwin", "arm64", &machoARM}, {"darwin", "amd64", &machoX86}, {"linux", "amd64", &elfBin}, {"windows", "amd64", &peBin}} {
		b, err := crossBuild(fixDir, t.os, t.arch)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		*t.dst = b
	}
	code := m.Run()
	os.RemoveAll(fixDir)
	os.Exit(code)
}

// fatOf builds a fat Mach-O from thin binaries (as `lipo -create` does, 16 KiB alignment).
func fatOf(thin ...[]byte) []byte {
	type ent struct {
		cpu, sub uint32
		data     []byte
		off      uint32
	}
	var ents []ent
	for _, t := range thin {
		bo := binary.LittleEndian
		cpu, sub := bo.Uint32(t[4:8]), bo.Uint32(t[8:12])
		ents = append(ents, ent{cpu: cpu, sub: sub, data: t})
	}
	const align = 14
	hdr := 8 + 20*len(ents)
	off := uint32((hdr + (1<<align - 1)) &^ (1<<align - 1))
	var buf bytes.Buffer
	binary.Write(&buf, binary.BigEndian, uint32(0xCAFEBABE))
	binary.Write(&buf, binary.BigEndian, uint32(len(ents)))
	for i := range ents {
		ents[i].off = off
		binary.Write(&buf, binary.BigEndian, ents[i].cpu)
		binary.Write(&buf, binary.BigEndian, ents[i].sub)
		binary.Write(&buf, binary.BigEndian, off)
		binary.Write(&buf, binary.BigEndian, uint32(len(ents[i].data)))
		binary.Write(&buf, binary.BigEndian, uint32(align))
		off += uint32((len(ents[i].data) + (1<<align - 1)) &^ (1<<align - 1))
	}
	for _, e := range ents {
		for uint32(buf.Len()) < e.off {
			buf.WriteByte(0)
		}
		buf.Write(e.data)
	}
	return buf.Bytes()
}

func xmlPlist(kv map[string]string, arrays map[string][]string) string {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
`)
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "<key>%s</key><string>%s</string>\n", k, kv[k])
	}
	for k, a := range arrays {
		fmt.Fprintf(&b, "<key>%s</key><array>", k)
		for _, e := range a {
			fmt.Fprintf(&b, "<string>%s</string>", e)
		}
		b.WriteString("</array>\n")
	}
	b.WriteString("</dict></plist>\n")
	return b.String()
}

type bundleSpec struct {
	name     string // "Demo"
	exec     []byte
	execName string
	plist    string
	extra    map[string][]byte // rel path inside the .app -> content (mode 0644)
}

// makeApp writes <tmp>/<name>.app and returns its path.
func makeApp(t testing.TB, s bundleSpec) string {
	t.Helper()
	if s.name == "" {
		s.name = "Demo"
	}
	if s.execName == "" {
		s.execName = s.name
	}
	if s.plist == "" {
		s.plist = xmlPlist(map[string]string{
			"CFBundleIdentifier": "com.example." + "demo", "CFBundleExecutable": s.execName, "CFBundleName": s.name,
			"CFBundleShortVersionString": "1.2.3", "CFBundleVersion": "45", "CFBundlePackageType": "APPL", "LSMinimumSystemVersion": "11.0",
		}, nil)
	}
	app := filepath.Join(t.TempDir(), s.name+".app")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755))
	must(os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(s.plist), 0o644))
	if s.exec != nil {
		must(os.WriteFile(filepath.Join(app, "Contents", "MacOS", s.execName), s.exec, 0o755))
	}
	for rel, c := range s.extra {
		p := filepath.Join(app, filepath.FromSlash(rel))
		must(os.MkdirAll(filepath.Dir(p), 0o755))
		must(os.WriteFile(p, c, 0o644))
	}
	return app
}

// ---- binary plist encoder for tests

type bpEnc struct {
	objs [][]byte
}

func (e *bpEnc) add(b []byte) int { e.objs = append(e.objs, b); return len(e.objs) - 1 }

func (e *bpEnc) str(s string) int {
	var b []byte
	if len(s) < 15 {
		b = []byte{0x50 | byte(len(s))}
	} else {
		if len(s) > 255 {
			panic("test encoder: strings up to 255 bytes")
		}
		b = []byte{0x5F, 0x10, byte(len(s))}
	}
	return e.add(append(b, s...))
}
func (e *bpEnc) i64(v int64) int {
	b := []byte{0x13, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint64(b[1:], uint64(v))
	b[0] = 0x13
	return e.add(b)
}
func (e *bpEnc) boolean(v bool) int {
	if v {
		return e.add([]byte{0x09})
	}
	return e.add([]byte{0x08})
}
func (e *bpEnc) array(refs ...int) int {
	b := []byte{0xA0 | byte(len(refs))}
	for _, r := range refs {
		b = append(b, byte(r))
	}
	return e.add(b)
}
func (e *bpEnc) dict(keys, vals []int) int {
	b := []byte{0xD0 | byte(len(keys))}
	for _, r := range keys {
		b = append(b, byte(r))
	}
	for _, r := range vals {
		b = append(b, byte(r))
	}
	return e.add(b)
}

func (e *bpEnc) finish(top int) []byte {
	out := []byte("bplist00")
	offs := make([]int, len(e.objs))
	for i, o := range e.objs {
		offs[i] = len(out)
		out = append(out, o...)
	}
	tableOff := len(out)
	for _, o := range offs {
		out = append(out, byte(o))
	}
	tr := make([]byte, 32)
	tr[6], tr[7] = 1, 1
	binary.BigEndian.PutUint64(tr[8:], uint64(len(e.objs)))
	binary.BigEndian.PutUint64(tr[16:], uint64(top))
	binary.BigEndian.PutUint64(tr[24:], uint64(tableOff))
	return append(out, tr...)
}

type bytesReaderAt []byte

func (b bytesReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(b)) {
		return 0, ioEOF
	}
	n := copy(p, b[off:])
	if n < len(p) {
		return n, ioEOF
	}
	return n, nil
}

var ioEOF = io.EOF
