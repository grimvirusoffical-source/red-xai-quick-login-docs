package rarxai

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"rottenapple/services"
)

// Container layout (SPEC §8.2, with the deviations listed in the package comment):
//
//	[0:8)    magic "RARXAI\x00\x01"
//	[8:72)   header: u32 flags(0) | u32 manifestLen | u32 treeLen | u64 payloadLen | u32 sigLen | 36 reserved zero bytes
//	manifest | tree (leaf hashes, 32 bytes each) | payload | signature block (JSON)
var Magic = []byte("RARXAI\x00\x01")

const (
	headerSize = 64
	prefixSize = 8 + headerSize
	// MaxSigBytes bounds the signature block.
	MaxSigBytes = 64 << 10
)

// SigBlock is the signature block.
type SigBlock struct {
	Alg   string `json:"alg"` // "ed25519"
	Sig   []byte `json:"sig"`
	Chain []Cert `json:"chain"`
}

// ErrFormat wraps container structure errors.
var ErrFormat = errors.New("invalid rarxai container")

// ErrSignature is returned when the signature does not verify.
var ErrSignature = errors.New("signature verification failed")

func fErr(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, a...))
}

// sigMessage is the signed byte string: domain || SHA256(manifest) || payload Merkle root || payloadLen.
func sigMessage(manifest []byte, root [HashSize]byte, payloadLen int64) []byte {
	mh := sha256.Sum256(manifest)
	var l [8]byte
	binary.BigEndian.PutUint64(l[:], uint64(payloadLen))
	msg := append([]byte("RARXAI-SIG-v1\x00"), mh[:]...)
	msg = append(msg, root[:]...)
	return append(msg, l[:]...)
}

// PackOptions drive Pack.
type PackOptions struct {
	SrcDir   string   // directory whose contents become the payload
	Prefix   string   // optional: place SrcDir under this payload path, e.g. "Payload/App.app"
	Manifest Manifest // template: Integrity and Signer are filled in
	Key      ed25519.PrivateKey
	Chain    []Cert // chain[0] is the developer certificate matching Key
	Out      string // output file
	Limits   Limits // zero = DefaultLimits
	Tool     string // signer.tool, e.g. "ql/0.1.0"
	Now      time.Time
	// UnsafeSkipServiceCheck lets Pack build a package whose bundle uses undeclared services. It exists
	// only so tests can prove the server (Verify) refuses such packages; the real QL never sets it.
	UnsafeSkipServiceCheck bool
}

// Built describes the result of Pack.
type Built struct {
	Manifest    *Manifest
	Raw         []byte // canonical manifest
	PayloadRoot string
	Size        int64
	SHA256      string             // of the whole file
	Services    []services.Finding // static scan results (services found in the bundle)
	Warnings    []string
}

// Pack builds a signed .rarxai. It refuses to build when the bundle uses a service the manifest
// does not declare (SPEC §9.5 layer 1) and warns when a declared service has no evidence in the
// bundle.
func Pack(o PackOptions) (*Built, error) {
	if len(o.Chain) == 0 {
		return nil, errors.New("packing needs a certificate chain")
	}
	if len(o.Key) != ed25519.PrivateKeySize {
		return nil, errors.New("packing needs an Ed25519 signing key")
	}
	if !bytes.Equal(o.Key.Public().(ed25519.PublicKey), o.Chain[0].PublicKey) {
		return nil, errors.New("signing key does not match the developer certificate")
	}
	lim := o.Limits
	if lim == (Limits{}) {
		lim = DefaultLimits()
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	m := o.Manifest
	if m.Team != o.Chain[0].Subject.TeamID {
		return nil, fmt.Errorf("manifest team %q does not match the certificate's team %q", m.Team, o.Chain[0].Subject.TeamID)
	}

	outDir := filepath.Dir(o.Out)
	tmp, err := os.CreateTemp(outDir, ".rarxai-payload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	nfiles, err := WriteArchivePrefixed(tmp, o.SrcDir, o.Prefix, lim)
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	leaves, plen, err := HashChunks(tmp)
	if err != nil {
		return nil, err
	}
	root := Root(leaves)

	// Layer 1: static service scan of the payload as it will ship.
	sc := services.NewScanner()
	entries := map[string]bool{}
	fileSizes := map[string]int64{}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := ReadArchive(tmp, lim, func(e Entry, data io.Reader) error {
		if e.IsDir() == !m.Entry.IsFile() && (e.IsDir() || e.IsFile()) {
			entries[e.Path] = true
		}
		if e.IsFile() {
			fileSizes[e.Path] = e.Size
			return sc.ScanReader(e.Path, data, 0)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := checkSplashAsset(m.Launcher.Splash, fileSizes); err != nil {
		return nil, err
	}
	if !entries[m.Entry.Path] {
		return nil, fmt.Errorf("entry.path %q is not %s in the payload", m.Entry.Path, m.Entry.kindWord())
	}
	if m.APKFolder() && apkInFolder(m.Entry.Path, fileSizes) != 1 {
		return nil, fmt.Errorf("an Android app-bundle entry must hold exactly one .apk directly inside %q", m.Entry.Path)
	}
	if un := sc.Undeclared(m.ServiceIDs()); len(un) > 0 && !o.UnsafeSkipServiceCheck {
		return nil, &services.UndeclaredError{Findings: un}
	}
	var warns []string
	used := services.NewSet()
	for _, f := range sc.Used() {
		used[f.Service] = struct{}{}
	}
	for _, id := range m.ServiceIDs() {
		if !used.Has(id) {
			warns = append(warns, fmt.Sprintf("service %q is declared but no use of it was found in the bundle", id))
		}
	}

	m.Integrity = Integrity{PayloadRoot: HexRoot(root), PayloadBytes: plen, FileCount: nfiles}
	m.Signer = Signer{CertFingerprint: o.Chain[0].Fingerprint(), Tool: o.Tool}
	m.CreatedAt = now.UTC().Format(time.RFC3339)
	if err := m.Validate(); err != nil {
		return nil, err
	}
	raw, err := m.Canonical()
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxManifestBytes {
		return nil, fmt.Errorf("manifest too large")
	}
	sig := ed25519.Sign(o.Key, sigMessage(raw, root, plen))
	sb, err := encodeSig(SigBlock{Alg: "ed25519", Sig: sig, Chain: o.Chain})
	if err != nil {
		return nil, err
	}

	out, err := os.CreateTemp(outDir, ".rarxai-out-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(out.Name())
	h := sha256.New()
	w := io.MultiWriter(out, h)
	var hdr [headerSize]byte
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(raw)))
	binary.BigEndian.PutUint32(hdr[8:12], uint32(len(leaves)*HashSize))
	binary.BigEndian.PutUint64(hdr[12:20], uint64(plen))
	binary.BigEndian.PutUint32(hdr[20:24], uint32(len(sb)))
	w.Write(Magic)
	w.Write(hdr[:])
	w.Write(raw)
	for _, l := range leaves {
		w.Write(l[:])
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.Copy(w, tmp); err != nil {
		return nil, err
	}
	w.Write(sb)
	if err := out.Sync(); err != nil {
		return nil, err
	}
	st, _ := out.Stat()
	if err := out.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(out.Name(), o.Out); err != nil {
		return nil, err
	}
	_ = os.Chmod(o.Out, 0o644)
	return &Built{Manifest: &m, Raw: raw, PayloadRoot: m.Integrity.PayloadRoot, Size: st.Size(), SHA256: fmt.Sprintf("%x", h.Sum(nil)), Services: sc.Used(), Warnings: warns}, nil
}

// encodeSig is the canonical encoding of the signature block (compact, struct order, no HTML
// escaping). The parser requires the stored bytes to equal it, which closes JSON malleability
// (case-insensitive keys, non-canonical base64, whitespace).
func encodeSig(sb SigBlock) ([]byte, error) {
	if sb.Chain == nil {
		sb.Chain = []Cert{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&sb); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Package is a parsed (not yet verified) container.
type Package struct {
	r          io.ReaderAt
	size       int64
	Manifest   *Manifest
	RawMan     []byte
	Leaves     [][HashSize]byte
	PayloadOff int64
	PayloadLen int64
	Sig        SigBlock
}

// Parse reads and validates the structure: header, lengths, manifest (strict) and signature block
// shape. It does not hash the payload; call Verify.
func Parse(r io.ReaderAt, size int64) (*Package, error) {
	if size < prefixSize {
		return nil, fErr("file too small")
	}
	pre := make([]byte, prefixSize)
	if _, err := r.ReadAt(pre, 0); err != nil {
		return nil, fErr("cannot read header: %v", err)
	}
	if !bytes.Equal(pre[:8], Magic) {
		return nil, fErr("bad magic")
	}
	h := pre[8:]
	if f := binary.BigEndian.Uint32(h[0:4]); f != 0 {
		return nil, fErr("unknown flags %#x", f)
	}
	mlen := int64(binary.BigEndian.Uint32(h[4:8]))
	tlen := int64(binary.BigEndian.Uint32(h[8:12]))
	plen := int64(binary.BigEndian.Uint64(h[12:20]))
	slen := int64(binary.BigEndian.Uint32(h[20:24]))
	for _, b := range h[24:] {
		if b != 0 {
			return nil, fErr("reserved header bytes are not zero")
		}
	}
	if mlen == 0 || mlen > MaxManifestBytes {
		return nil, fErr("manifest length %d out of range", mlen)
	}
	if slen == 0 || slen > MaxSigBytes {
		return nil, fErr("signature length %d out of range", slen)
	}
	if plen < 0 || plen > 1<<62 {
		return nil, fErr("payload length out of range")
	}
	if tlen != numChunks(plen)*HashSize {
		return nil, fErr("tree length %d does not match payload length %d", tlen, plen)
	}
	want := int64(prefixSize) + mlen + tlen + plen + slen
	if want != size {
		return nil, fErr("file size %d does not match header (%d)", size, want)
	}
	raw := make([]byte, mlen)
	if _, err := r.ReadAt(raw, prefixSize); err != nil {
		return nil, fErr("cannot read manifest")
	}
	man, err := ParseManifest(raw)
	if err != nil {
		return nil, err
	}
	tree := make([]byte, tlen)
	if _, err := r.ReadAt(tree, prefixSize+mlen); err != nil {
		return nil, fErr("cannot read tree")
	}
	leaves := make([][HashSize]byte, tlen/HashSize)
	for i := range leaves {
		copy(leaves[i][:], tree[i*HashSize:])
	}
	sbRaw := make([]byte, slen)
	if _, err := r.ReadAt(sbRaw, prefixSize+mlen+tlen+plen); err != nil {
		return nil, fErr("cannot read signature block")
	}
	var sb SigBlock
	dec := json.NewDecoder(bytes.NewReader(sbRaw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sb); err != nil {
		return nil, fErr("signature block: %v", err)
	}
	if dec.More() {
		return nil, fErr("signature block: trailing data")
	}
	if canon, err := encodeSig(sb); err != nil || !bytes.Equal(canon, sbRaw) {
		return nil, fErr("signature block is not in canonical form")
	}
	if sb.Alg != "ed25519" || len(sb.Sig) != ed25519.SignatureSize {
		return nil, fErr("signature block: unsupported algorithm or size")
	}
	return &Package{r: r, size: size, Manifest: man, RawMan: raw, Leaves: leaves,
		PayloadOff: prefixSize + mlen + tlen, PayloadLen: plen, Sig: sb}, nil
}

// Payload returns a reader over the payload bytes.
func (p *Package) Payload() *io.SectionReader {
	return io.NewSectionReader(p.r, p.PayloadOff, p.PayloadLen)
}

// VerifyOptions configure Verify.
type VerifyOptions struct {
	Chain  ChainPolicy
	Limits Limits // zero = DefaultLimits
	// SkipServiceScan disables the static service re-scan (tests only).
	SkipServiceScan bool
}

// Verified is the result of a successful Verify.
type Verified struct {
	Manifest *Manifest
	Leaf     *Cert
	Root     string
	Files    int
	// UsedServices are the services whose markers were found in the payload (all are declared).
	UsedServices []services.Finding
}

// Verify performs, in order: payload chunk hashes against the tree and the Merkle root against
// the manifest; certificate chain to a pinned root; the Ed25519 signature over manifest ‖ root ‖
// length; team and certificate-fingerprint binding; the strict archive parse (path rules, limits,
// entry path); and the static service scan (declared ⊇ used).
func (p *Package) Verify(o VerifyOptions) (*Verified, error) {
	lim := o.Limits
	if lim == (Limits{}) {
		lim = DefaultLimits()
	}
	// 1. chunks
	pr := p.Payload()
	buf := make([]byte, ChunkSize)
	leaves := make([][HashSize]byte, 0, len(p.Leaves))
	var off int64
	for i := 0; off < p.PayloadLen; i++ {
		n := int64(ChunkSize)
		if p.PayloadLen-off < n {
			n = p.PayloadLen - off
		}
		if _, err := pr.ReadAt(buf[:n], off); err != nil {
			return nil, fErr("cannot read payload chunk %d: %v", i, err)
		}
		lh := leafHash(buf[:n])
		if lh != p.Leaves[i] {
			return nil, fErr("payload chunk %d does not match the chunk tree", i)
		}
		leaves = append(leaves, lh)
		off += n
	}
	root := Root(leaves)
	if HexRoot(root) != p.Manifest.Integrity.PayloadRoot {
		return nil, fErr("payload root does not match the manifest")
	}
	if p.Manifest.Integrity.PayloadBytes != p.PayloadLen {
		return nil, fErr("manifest payloadBytes does not match the payload")
	}
	// 2. chain
	leaf, err := VerifyChain(p.Sig.Chain, o.Chain)
	if err != nil {
		return nil, err
	}
	// 3. signature
	if !ed25519.Verify(ed25519.PublicKey(leaf.PublicKey), sigMessage(p.RawMan, root, p.PayloadLen), p.Sig.Sig) {
		return nil, ErrSignature
	}
	if leaf.Fingerprint() != p.Manifest.Signer.CertFingerprint {
		return nil, fErr("manifest signer fingerprint does not match the signing certificate")
	}
	if leaf.Subject.TeamID != p.Manifest.Team {
		return nil, fErr("manifest team %q does not match the certificate's team %q", p.Manifest.Team, leaf.Subject.TeamID)
	}
	// 4+5. archive and services
	sc := services.NewScanner()
	hasEntry := false
	fileSizes := map[string]int64{}
	n, err := ReadArchive(p.Payload(), lim, func(e Entry, data io.Reader) error {
		if e.Path == p.Manifest.Entry.Path && (e.IsDir() && !p.Manifest.Entry.IsFile() || e.IsFile() && p.Manifest.Entry.IsFile()) {
			hasEntry = true
		}
		if e.IsFile() {
			fileSizes[e.Path] = e.Size
		}
		if e.IsFile() && !o.SkipServiceScan {
			return sc.ScanReader(e.Path, data, 0)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := checkSplashAsset(p.Manifest.Launcher.Splash, fileSizes); err != nil {
		return nil, fErr("%v", err)
	}
	if n != p.Manifest.Integrity.FileCount {
		return nil, fErr("manifest fileCount %d does not match the archive (%d)", p.Manifest.Integrity.FileCount, n)
	}
	if !hasEntry {
		return nil, fErr("entry.path %q is not %s in the payload", p.Manifest.Entry.Path, p.Manifest.Entry.kindWord())
	}
	if p.Manifest.APKFolder() && apkInFolder(p.Manifest.Entry.Path, fileSizes) != 1 {
		return nil, fErr("an Android app-bundle entry must hold exactly one .apk directly inside %q", p.Manifest.Entry.Path)
	}
	if !o.SkipServiceScan {
		if un := sc.Undeclared(p.Manifest.ServiceIDs()); len(un) > 0 {
			return nil, &services.UndeclaredError{Findings: un}
		}
	}
	return &Verified{Manifest: p.Manifest, Leaf: leaf, Root: HexRoot(root), Files: n, UsedServices: sc.Used()}, nil
}

// VerifyFile opens, parses and verifies a file.
func VerifyFile(path string, o VerifyOptions) (*Verified, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	pkg, err := Parse(f, st.Size())
	if err != nil {
		return nil, err
	}
	return pkg.Verify(o)
}

// checkSplashAsset makes sure a custom splash names a real file of an acceptable size.
func checkSplashAsset(sp Splash, files map[string]int64) error {
	if sp.Mode != "custom" {
		return nil
	}
	size, ok := files[sp.Asset]
	if !ok {
		return fmt.Errorf("launcher.splash.asset %q is not a file in the payload", sp.Asset)
	}
	if size <= 0 || size > MaxSplashBytes {
		return fmt.Errorf("launcher.splash.asset %q must be 1 byte to 15 MB (it is %d bytes)", sp.Asset, size)
	}
	return nil
}
