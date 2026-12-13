package rarxai

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// The payload is one deterministic archive ("RAAR1"): entries sorted by path, no timestamps,
// no owners, normalized modes. Entry layout:
//
//	u8  kind    1 = file, 2 = dir, 3 = symlink, 0xFF = end marker (no more fields)
//	u32 mode    permission bits only (0644/0755 for files, 0755 for dirs, 0777 for symlinks)
//	u16 pathLen
//	... path    forward-slash, relative, UTF-8
//	u64 size    file: byte count of the data that follows; symlink: length of the target; dir: 0
//	... data    file bytes / symlink target
//
// All integers are big-endian. The stream starts with the 8-byte tag "RAAR1\0\0\0".
const archiveTag = "RAAR1\x00\x00\x00"

const (
	kindFile    = 1
	kindDir     = 2
	kindSymlink = 3
	kindEnd     = 0xFF
)

// Limits bound what the parser accepts (SPEC §8.2 parser rules).
type Limits struct {
	MaxFiles    int   // entries of any kind
	MaxFileSize int64 // single file
	MaxTotal    int64 // sum of file sizes
	MaxPathLen  int
	MaxDepth    int
}

// DefaultLimits are conservative defaults; the spec's size proposal is 4 GiB total.
func DefaultLimits() Limits {
	return Limits{MaxFiles: 200000, MaxFileSize: 4 << 30, MaxTotal: 4 << 30, MaxPathLen: 1024, MaxDepth: 64}
}

// ErrArchive wraps archive structure and policy violations.
var ErrArchive = errors.New("invalid archive")

func aErr(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrArchive, fmt.Sprintf(format, a...))
}

// forbiddenSuffixes are items that may never ship (SPEC §8.2, §8.4): kernel extensions and
// installer packages (arbitrary root code).
var forbiddenSuffixes = []string{".kext", ".pkg", ".mpkg"}

// ValidatePath applies the path rules: relative, forward slashes, no "." or ".." elements, no
// empty elements, no control characters, valid UTF-8, no backslash, no NUL.
func ValidatePath(p string) error {
	if p == "" {
		return errors.New("empty path")
	}
	if !utf8.ValidString(p) {
		return errors.New("path is not valid UTF-8")
	}
	if strings.HasPrefix(p, "/") {
		return errors.New("absolute path")
	}
	if strings.ContainsRune(p, '\\') {
		return errors.New("backslash in path")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return errors.New("control character in path")
		}
	}
	for _, el := range strings.Split(p, "/") {
		switch el {
		case "", ".", "..":
			return fmt.Errorf("bad path element %q", el)
		}
	}
	return nil
}

// foldKey is the key used for the case-insensitive collision check (APFS is case-insensitive by
// default). Unicode normalization (NFC/NFD) is NOT applied: the standard library has no
// normalizer. Non-ASCII names that differ only by normalization form can still collide on APFS.
func foldKey(p string) string { return strings.ToLower(p) }

// Entry is one archive entry as read.
type Entry struct {
	Kind   int
	Mode   uint32
	Path   string
	Size   int64
	Target string // symlinks
}

// IsFile etc.
func (e Entry) IsFile() bool    { return e.Kind == kindFile }
func (e Entry) IsDir() bool     { return e.Kind == kindDir }
func (e Entry) IsSymlink() bool { return e.Kind == kindSymlink }

// SymlinkEscapes reports whether target, resolved relative to the directory of linkPath, leaves
// the archive root. Absolute targets always escape.
func SymlinkEscapes(linkPath, target string) bool {
	if target == "" || strings.HasPrefix(target, "/") || strings.ContainsRune(target, '\\') || strings.ContainsRune(target, 0) {
		return true
	}
	joined := path.Join(path.Dir(linkPath), target)
	return joined == ".." || strings.HasPrefix(joined, "../")
}

type walkItem struct {
	rel     string
	abs     string
	kind    int
	mode    uint32
	size    int64
	target  string
	isExecu bool
}

// WriteArchive packs dir into w and returns the entry count. The directory must satisfy every
// parser rule; offending content makes the pack fail rather than being silently skipped.
// Sources of non-determinism (mtimes, owners, directory order) are not recorded.
func WriteArchive(w io.Writer, dir string, lim Limits) (files int, err error) {
	return WriteArchivePrefixed(w, dir, "", lim)
}

// WriteArchivePrefixed is WriteArchive with every entry placed under prefix ("Payload/App.app"
// style, forward slashes, no leading or trailing slash). Directory entries for each prefix element
// are added. Use it to pack a bundle directory without copying it into a staging tree.
func WriteArchivePrefixed(w io.Writer, dir, prefix string, lim Limits) (files int, err error) {
	var items []walkItem
	if prefix != "" {
		if err := ValidatePath(prefix); err != nil {
			return 0, aErr("prefix: %v", err)
		}
		parts := strings.Split(prefix, "/")
		for i := range parts {
			items = append(items, walkItem{rel: strings.Join(parts[:i+1], "/"), kind: kindDir, mode: 0o755})
		}
	}
	rootInfo, err := os.Lstat(dir)
	if err != nil {
		return 0, err
	}
	if !rootInfo.IsDir() {
		return 0, aErr("%s is not a directory", dir)
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if prefix != "" {
			rel = prefix + "/" + rel
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		it := walkItem{rel: rel, abs: p}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			t, e := os.Readlink(p)
			if e != nil {
				return e
			}
			it.kind, it.target, it.size, it.mode = kindSymlink, t, int64(len(t)), 0o777
		case info.IsDir():
			it.kind, it.mode = kindDir, 0o755
		case info.Mode().IsRegular():
			it.kind, it.size = kindFile, info.Size()
			it.mode = 0o644
			if info.Mode().Perm()&0o111 != 0 {
				it.mode = 0o755
			}
			if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				return aErr("%s: setuid/setgid/sticky files are not allowed", rel)
			}
		default:
			return aErr("%s: devices, pipes and sockets are not allowed", rel)
		}
		items = append(items, it)
		return nil
	})
	if err != nil {
		return 0, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })

	// Validate the same way the reader will, so what we write always parses.
	v := newValidator(lim)
	for _, it := range items {
		if err := v.add(Entry{Kind: it.kind, Mode: it.mode, Path: it.rel, Size: it.size, Target: it.target}); err != nil {
			return 0, err
		}
	}

	if err := v.finish(); err != nil {
		return 0, err
	}

	bw := bufio.NewWriterSize(w, 1<<20)
	if _, err := bw.WriteString(archiveTag); err != nil {
		return 0, err
	}
	var hdr [4 + 2]byte
	var sz [8]byte
	for _, it := range items {
		if err := bw.WriteByte(byte(it.kind)); err != nil {
			return 0, err
		}
		binary.BigEndian.PutUint32(hdr[0:4], it.mode)
		binary.BigEndian.PutUint16(hdr[4:6], uint16(len(it.rel)))
		bw.Write(hdr[:])
		bw.WriteString(it.rel)
		binary.BigEndian.PutUint64(sz[:], uint64(it.size))
		bw.Write(sz[:])
		switch it.kind {
		case kindFile:
			f, err := os.Open(it.abs)
			if err != nil {
				return 0, err
			}
			n, err := io.Copy(bw, io.LimitReader(f, it.size))
			f.Close()
			if err != nil {
				return 0, err
			}
			if n != it.size {
				return 0, aErr("%s changed while packing", it.rel)
			}
		case kindSymlink:
			bw.WriteString(it.target)
		}
	}
	if err := bw.WriteByte(kindEnd); err != nil {
		return 0, err
	}
	return len(items), bw.Flush()
}

// validator enforces the cross-entry rules.
type validator struct {
	lim     Limits
	seen    map[string]string // fold key -> original
	dirs    map[string]bool
	n       int
	total   int64
	lastRel string
	links   []Entry
}

func newValidator(lim Limits) *validator {
	return &validator{lim: lim, seen: map[string]string{}, dirs: map[string]bool{}}
}

func (v *validator) add(e Entry) error {
	if v.lim.MaxFiles > 0 && v.n >= v.lim.MaxFiles {
		return aErr("more than %d entries", v.lim.MaxFiles)
	}
	v.n++
	if v.lim.MaxPathLen > 0 && len(e.Path) > v.lim.MaxPathLen {
		return aErr("path too long (%d bytes)", len(e.Path))
	}
	if err := ValidatePath(e.Path); err != nil {
		return aErr("%q: %v", e.Path, err)
	}
	if v.lim.MaxDepth > 0 && strings.Count(e.Path, "/")+1 > v.lim.MaxDepth {
		return aErr("%q: nested deeper than %d", e.Path, v.lim.MaxDepth)
	}
	if e.Mode&^0o777 != 0 {
		return aErr("%q: setuid/setgid/sticky or unknown mode bits (%#o)", e.Path, e.Mode)
	}
	low := strings.ToLower(e.Path)
	for _, sfx := range forbiddenSuffixes {
		for _, el := range strings.Split(low, "/") {
			if strings.HasSuffix(el, sfx) {
				return aErr("%q: %s items are not allowed", e.Path, sfx)
			}
		}
	}
	fk := foldKey(e.Path)
	if prev, ok := v.seen[fk]; ok {
		if prev == e.Path {
			return aErr("duplicate path %q", e.Path)
		}
		return aErr("paths %q and %q collide on a case-insensitive volume", prev, e.Path)
	}
	v.seen[fk] = e.Path
	// Parent must be a directory entry that appeared earlier (sorted order guarantees parents first).
	if i := strings.LastIndexByte(e.Path, '/'); i >= 0 {
		parent := e.Path[:i]
		if !v.dirs[foldKey(parent)] {
			return aErr("%q: parent directory entry is missing or not a directory", e.Path)
		}
	}
	switch e.Kind {
	case kindDir:
		if e.Size != 0 {
			return aErr("%q: directory with data", e.Path)
		}
		v.dirs[fk] = true
	case kindFile:
		if v.lim.MaxFileSize > 0 && e.Size > v.lim.MaxFileSize {
			return aErr("%q: file larger than %d bytes", e.Path, v.lim.MaxFileSize)
		}
		v.total += e.Size
		if v.lim.MaxTotal > 0 && v.total > v.lim.MaxTotal {
			return aErr("archive larger than %d bytes", v.lim.MaxTotal)
		}
	case kindSymlink:
		if SymlinkEscapes(e.Path, e.Target) {
			return aErr("%q: symlink target %q leaves the bundle", e.Path, e.Target)
		}
		if int64(len(e.Target)) != e.Size {
			return aErr("%q: symlink size mismatch", e.Path)
		}
		v.links = append(v.links, e)
	default:
		return aErr("%q: unknown entry kind %d", e.Path, e.Kind)
	}
	// strictly increasing byte order
	if v.lastRel != "" && e.Path <= v.lastRel {
		return aErr("entries are not in strictly increasing path order at %q", e.Path)
	}
	v.lastRel = e.Path
	return nil
}

// maxLinkHops bounds symlink resolution (as the kernel's ELOOP limit does).
const maxLinkHops = 40

// finish runs the checks that need the whole entry list. Every symlink is resolved the way the system
// will resolve it, following other symlinks in the archive on the way (QA: macOS frameworks need
// Foo.framework/Foo -> Versions/Current/Foo with Versions/Current -> A). The resolution must stay inside
// the bundle at every step, end within maxLinkHops, and not loop. Entries can never be written through a
// symlink (every parent must be a directory entry), so this is the whole check.
func (v *validator) finish() error {
	links := map[string]Entry{}
	for _, l := range v.links {
		links[foldKey(l.Path)] = l
	}
	for _, l := range v.links {
		if err := resolveInside(links, l); err != nil {
			return err
		}
	}
	return nil
}

func resolveInside(links map[string]Entry, l Entry) error {
	var cur []string
	if d := path.Dir(l.Path); d != "." {
		cur = strings.Split(d, "/")
	}
	todo := strings.Split(l.Target, "/")
	hops := 0
	for len(todo) > 0 {
		el := todo[0]
		todo = todo[1:]
		switch el {
		case "", ".":
			continue
		case "..":
			if len(cur) == 0 {
				return aErr("%q: symlink target %q leaves the bundle", l.Path, l.Target)
			}
			cur = cur[:len(cur)-1]
			continue
		}
		cur = append(cur, el)
		next, isLink := links[foldKey(strings.Join(cur, "/"))]
		if !isLink {
			continue
		}
		if hops++; hops > maxLinkHops {
			return aErr("%q: symlink target %q loops or nests more than %d links deep", l.Path, l.Target, maxLinkHops)
		}
		// replace the link by its target, relative to the link's own directory
		cur = cur[:len(cur)-1]
		todo = append(strings.Split(next.Target, "/"), todo...)
	}
	return nil
}

// ReadArchive parses the archive from r, validating every entry, and calls fn for each one. For a
// regular file, data reads exactly the file's bytes and must be fully consumed or not at all (the
// reader skips any remainder). The returned count is the number of entries. The stream must end
// with the end marker and contain nothing after it.
func ReadArchive(r io.Reader, lim Limits, fn func(e Entry, data io.Reader) error) (int, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	tag := make([]byte, len(archiveTag))
	if _, err := io.ReadFull(br, tag); err != nil || string(tag) != archiveTag {
		return 0, aErr("bad archive tag")
	}
	v := newValidator(lim)
	count := 0
	var hdr [4 + 2]byte
	var sz [8]byte
	for {
		k, err := br.ReadByte()
		if err != nil {
			return count, aErr("truncated archive (no end marker)")
		}
		if k == kindEnd {
			break
		}
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return count, aErr("truncated entry header")
		}
		mode := binary.BigEndian.Uint32(hdr[0:4])
		plen := int(binary.BigEndian.Uint16(hdr[4:6]))
		if plen == 0 || (lim.MaxPathLen > 0 && plen > lim.MaxPathLen) {
			return count, aErr("bad path length %d", plen)
		}
		pb := make([]byte, plen)
		if _, err := io.ReadFull(br, pb); err != nil {
			return count, aErr("truncated path")
		}
		if _, err := io.ReadFull(br, sz[:]); err != nil {
			return count, aErr("truncated size")
		}
		u := binary.BigEndian.Uint64(sz[:])
		if u > 1<<62 {
			return count, aErr("absurd entry size")
		}
		e := Entry{Kind: int(k), Mode: mode, Path: string(pb), Size: int64(u)}
		if e.Kind == kindSymlink {
			if e.Size > 4096 {
				return count, aErr("%q: symlink target too long", e.Path)
			}
			tb := make([]byte, e.Size)
			if _, err := io.ReadFull(br, tb); err != nil {
				return count, aErr("truncated symlink target")
			}
			e.Target = string(tb)
		}
		if err := v.add(e); err != nil {
			return count, err
		}
		count++
		if e.Kind == kindFile {
			lr := &io.LimitedReader{R: br, N: e.Size}
			if fn != nil {
				if err := fn(e, lr); err != nil {
					return count, err
				}
			}
			if _, err := io.Copy(io.Discard, lr); err != nil {
				return count, err
			}
			if lr.N != 0 {
				return count, aErr("%q: truncated file data", e.Path)
			}
		} else if fn != nil {
			if err := fn(e, nil); err != nil {
				return count, err
			}
		}
	}
	if _, err := br.ReadByte(); err != io.EOF {
		return count, aErr("data after end marker")
	}
	if err := v.finish(); err != nil {
		return count, err
	}
	return count, nil
}

// Extract unpacks an archive under dest (which must exist and be empty or not exist). Paths are
// re-checked against dest after cleaning. Symlinks are created only when they stay inside.
func Extract(r io.Reader, dest string, lim Limits) (int, error) {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return 0, err
	}
	return ReadArchive(r, lim, func(e Entry, data io.Reader) error {
		target := filepath.Join(absDest, filepath.FromSlash(e.Path))
		if !strings.HasPrefix(target, absDest+string(filepath.Separator)) {
			return aErr("%q escapes the destination", e.Path)
		}
		switch e.Kind {
		case kindDir:
			return os.MkdirAll(target, 0o755)
		case kindSymlink:
			return os.Symlink(e.Target, target)
		case kindFile:
			f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fs.FileMode(e.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, data); err != nil {
				f.Close()
				return err
			}
			return f.Close()
		}
		return nil
	})
}
