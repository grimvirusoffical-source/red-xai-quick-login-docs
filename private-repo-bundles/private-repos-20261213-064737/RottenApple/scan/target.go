package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"rottenapple/rarxai"
)

// File is one regular file of the payload as the scanners see it.
type File struct {
	Path      string
	Size      int64
	SHA256    string // of the whole file, hex
	Head      []byte // the first MaxHead bytes (nil once the retention budget is spent)
	Truncated bool   // Head is shorter than the file
	Mode      uint32
}

// Target is what scanners inspect: the manifest, and every regular file with its hash and head.
type Target struct {
	Manifest        *rarxai.Manifest
	ContainerSHA256 string // of the whole .rarxai file, hex ("" when unknown)
	Files           []File
}

// AnyTruncated reports whether any file was only partly retained.
func (t *Target) AnyTruncated() bool {
	for i := range t.Files {
		if t.Files[i].Truncated {
			return true
		}
	}
	return false
}

// LoadOptions bound memory use.
type LoadOptions struct {
	MaxHead  int64 // bytes kept per file, default 8 MiB
	MaxTotal int64 // bytes kept over all files, default 128 MiB
	Limits   rarxai.Limits
}

// LoadTarget reads a .rarxai. It parses structure and hashes the content; it does NOT verify the
// signature (ra-core verified it at upload) and never extracts to disk or executes anything.
func LoadTarget(r io.ReaderAt, size int64, o LoadOptions) (*Target, error) {
	if o.MaxHead <= 0 {
		o.MaxHead = 8 << 20
	}
	if o.MaxTotal <= 0 {
		o.MaxTotal = 128 << 20
	}
	if o.Limits == (rarxai.Limits{}) {
		o.Limits = rarxai.DefaultLimits()
	}
	pkg, err := rarxai.Parse(r, size)
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(r, 0, size)); err != nil {
		return nil, fmt.Errorf("scan: hashing the package: %w", err)
	}
	t := &Target{Manifest: pkg.Manifest, ContainerSHA256: hex.EncodeToString(h.Sum(nil))}
	var kept int64
	_, err = rarxai.ReadArchive(pkg.Payload(), o.Limits, func(e rarxai.Entry, data io.Reader) error {
		if !e.IsFile() {
			return nil
		}
		fh := sha256.New()
		f := File{Path: e.Path, Size: e.Size, Mode: e.Mode}
		want := o.MaxHead
		if rest := o.MaxTotal - kept; rest < want {
			want = rest
		}
		if want < 0 {
			want = 0
		}
		var head []byte
		if want > 0 {
			head = make([]byte, 0, minInt64(want, e.Size))
			buf, err := io.ReadAll(io.TeeReader(io.LimitReader(data, want), fh))
			if err != nil {
				return err
			}
			head = append(head, buf...)
		}
		n, err := io.Copy(fh, data) // the rest: hashed, not kept
		if err != nil {
			return err
		}
		f.SHA256 = hex.EncodeToString(fh.Sum(nil))
		f.Head = head
		f.Truncated = n > 0 || (want == 0 && e.Size > 0)
		kept += int64(len(head))
		t.Files = append(t.Files, f)
		return nil
	})
	if err != nil {
		if errors.Is(err, rarxai.ErrArchive) {
			return nil, fmt.Errorf("scan: %w", err)
		}
		return nil, fmt.Errorf("scan: reading the payload: %w", err)
	}
	return t, nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
