package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// sandbox confines the files local tools may touch to a few directories. Paths are made absolute
// and symlinks are resolved BEFORE the check, so a link inside an allowed directory that points
// outside it is refused.
type sandbox struct{ roots []string }

func newSandbox(roots []string) (*sandbox, error) {
	sb := &sandbox{}
	for _, r := range roots {
		abs, err := filepath.Abs(r)
		if err != nil {
			return nil, err
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, fmt.Errorf("allowed directory %q: %w", r, err)
		}
		fi, err := os.Stat(real)
		if err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("allowed directory %q is not a directory", r)
		}
		sb.roots = append(sb.roots, real)
	}
	return sb, nil
}

func (sb *sandbox) inside(real string) bool {
	for _, r := range sb.roots {
		rel, err := filepath.Rel(r, real)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

var errOutside = errors.New("that path is outside the directories this server may use (--allow-dir)")

// existing resolves a path that must exist.
func (sb *sandbox) existing(p string) (string, error) {
	if len(sb.roots) == 0 {
		return "", errOutside
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", errors.New("bad path")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errors.New("no such file or directory")
	}
	if !sb.inside(real) {
		return "", errOutside
	}
	return real, nil
}

// newFile resolves a path that must NOT exist yet, inside an allowed directory.
func (sb *sandbox) newFile(p string) (string, error) {
	if len(sb.roots) == 0 {
		return "", errOutside
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", errors.New("bad path")
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", errors.New("the output directory does not exist")
	}
	target := filepath.Join(dir, filepath.Base(abs))
	if !sb.inside(target) {
		return "", errOutside
	}
	if _, err := os.Lstat(target); err == nil {
		return "", errors.New("the output file already exists; choose a new name")
	}
	return target, nil
}
