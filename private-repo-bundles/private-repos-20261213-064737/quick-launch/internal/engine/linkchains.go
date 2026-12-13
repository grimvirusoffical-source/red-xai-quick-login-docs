package engine

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Rotten Apple's archive format (rottenapple/rarxai) refuses a symlink whose target passes through
// another symlink. Every macOS framework is laid out exactly like that:
//
//	Foo.framework/Foo -> Versions/Current/Foo,   Foo.framework/Versions/Current -> A
//
// so any app that embeds a framework (every Electron, Qt or Sparkle app) is refused. Until the
// format accepts in-bundle chains (a store gap, docs/PLATFORMS.md#store-gaps), QuickLaunch packs a staged copy
// in which each such link points straight at its final in-bundle target (Foo -> Versions/A/Foo).
// The staged copy hard-links the files (no extra disk space) and leaves the original bundle alone.
// These links are not covered by the code signature (a framework seals Versions/A; the app seals
// the framework by its CodeDirectory hash), so the signature stays valid.

// linkRewrite is one rewritten symlink.
type linkRewrite struct{ Path, From, To string }

// planLinkChains lists the symlinks under root whose target passes through another symlink, with the
// direct target each should get. A target that leaves root is an error.
func planLinkChains(root string) ([]linkRewrite, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	var out []linkRewrite
	err = filepath.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		t, err := os.Readlink(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(real, p)
		if filepath.IsAbs(t) {
			return fmt.Errorf("%s: absolute symlink %q", rel, t)
		}
		lexical := filepath.Join(filepath.Dir(p), t)
		// resolve physically, component by component (filepath.Join would fold "x/.." lexically
		// even when x is a symlink); the last component may itself be a link, which is allowed
		tdir, tbase := filepath.Split(t)
		var final string
		if tbase == ".." || tbase == "." {
			final, err = filepath.EvalSymlinks(filepath.Dir(p) + string(filepath.Separator) + t)
		} else {
			var parent string
			parent, err = filepath.EvalSymlinks(filepath.Dir(p) + string(filepath.Separator) + tdir)
			final = filepath.Join(parent, tbase)
		}
		if err != nil {
			return fmt.Errorf("%s: symlink %q is dangling", rel, t)
		}
		if r, _ := filepath.Rel(real, final); r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%s: symlink %q leaves the bundle", rel, t)
		}
		if final == lexical && !strings.Contains(filepath.ToSlash(t), "..") {
			return nil
		}
		nt, _ := filepath.Rel(filepath.Dir(p), final)
		if nt == t {
			return nil
		}
		// ".." inside a target is only a chain when it backs out of a symlinked directory
		if final == lexical && !passesThroughLink(filepath.Dir(p), t) {
			return nil
		}
		out = append(out, linkRewrite{Path: filepath.ToSlash(rel), From: t, To: filepath.ToSlash(nt)})
		return nil
	})
	return out, err
}

func passesThroughLink(dir, target string) bool {
	cur := dir
	for _, el := range strings.Split(filepath.ToSlash(target), "/") {
		switch el {
		case "", ".":
			continue
		case "..":
			if fi, err := os.Lstat(cur); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
				return true
			}
			cur = filepath.Dir(cur)
		default:
			cur = filepath.Join(cur, el)
		}
	}
	return false
}

// stageWithoutLinkChains returns a copy of the bundle at src with link chains flattened, or "" when
// the bundle has none. The caller removes filepath.Dir(staged).
func stageWithoutLinkChains(src string) (staged string, rewrites []linkRewrite, err error) {
	rewrites, err = planLinkChains(src)
	if err != nil || len(rewrites) == 0 {
		return "", nil, err
	}
	fix := map[string]string{}
	for _, r := range rewrites {
		fix[r.Path] = r.To
	}
	tmp, err := os.MkdirTemp("", "ql-stage-")
	if err != nil {
		return "", nil, err
	}
	dst := filepath.Join(tmp, filepath.Base(src))
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		q := filepath.Join(dst, rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			t, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if n, ok := fix[filepath.ToSlash(rel)]; ok {
				t = filepath.FromSlash(n)
			}
			return os.Symlink(t, q)
		case d.IsDir():
			fi, err := d.Info()
			if err != nil {
				return err
			}
			return os.Mkdir(q, fi.Mode().Perm()|0o700)
		case d.Type().IsRegular():
			if os.Link(p, q) == nil {
				return nil
			}
			return copyFile(p, q)
		default:
			return fmt.Errorf("%s: unsupported file type", rel)
		}
	})
	if err != nil {
		os.RemoveAll(tmp)
		return "", nil, err
	}
	return dst, rewrites, nil
}

func copyFile(a, b string) error {
	fi, err := os.Stat(a)
	if err != nil {
		return err
	}
	in, err := os.Open(a)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(b, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
