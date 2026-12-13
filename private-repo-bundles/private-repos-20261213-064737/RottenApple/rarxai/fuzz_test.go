package rarxai

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func FuzzParseManifest(f *testing.F) {
	p := newPKI(f, "tm_1")
	src := writeBundle(f, nil)
	_, b := packTo(f, p, src, baseManifest("tm_1", "crash"))
	f.Add(b.Raw)
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, in []byte) {
		m, err := ParseManifest(in)
		if err != nil {
			return
		}
		// anything accepted must re-encode to exactly the same bytes
		c, err := m.Canonical()
		if err != nil || !bytes.Equal(c, in) {
			t.Fatalf("accepted manifest is not canonical: %v", err)
		}
	})
}

func FuzzReadArchive(f *testing.F) {
	d := func(p string) rawEntry { return rawEntry{kind: kindDir, mode: 0o755, path: p} }
	fl := func(p, data string) rawEntry {
		return rawEntry{kind: kindFile, mode: 0o644, path: p, data: data, size: -1}
	}
	f.Add(buildRaw([]rawEntry{d("a"), fl("a/b", "hi"), {kind: kindSymlink, mode: 0o777, path: "a/l", data: "b", size: -1}}, "", false))
	f.Add(buildRaw(nil, "", false))
	f.Fuzz(func(t *testing.T, in []byte) {
		lim := Limits{MaxFiles: 1000, MaxFileSize: 1 << 20, MaxTotal: 4 << 20, MaxPathLen: 256, MaxDepth: 16}
		_, _ = ReadArchive(bytes.NewReader(in), lim, func(e Entry, data io.Reader) error { return nil })
	})
}

func FuzzParseContainer(f *testing.F) {
	p := newPKI(f, "tm_1")
	src := writeBundle(f, nil)
	out, _ := packTo(f, p, src, baseManifest("tm_1"))
	raw, _ := os.ReadFile(out)
	f.Add(raw)
	f.Add(raw[:80])
	f.Fuzz(func(t *testing.T, in []byte) {
		pkg, err := Parse(bytes.NewReader(in), int64(len(in)))
		if err != nil {
			return
		}
		_, _ = pkg.Verify(VerifyOptions{Chain: p.policy()})
	})
}
