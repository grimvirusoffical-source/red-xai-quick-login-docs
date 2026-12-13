package scan

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
)

// HashDeny is the hash deny-list scanner: any file (or the whole package) whose SHA-256 is on the
// list is a high-severity finding. It ships EMPTY. Filling it is an operational job (fed from the
// store's own takedowns and, later, a threat feed); until then it only catches what you add.
type HashDeny struct {
	mu     sync.RWMutex
	hashes map[string]string // hex sha256 -> label
}

// NewHashDeny returns an empty deny-list.
func NewHashDeny() *HashDeny { return &HashDeny{hashes: map[string]string{}} }

func (*HashDeny) Name() string { return "hash-denylist" }

func validHex256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Add puts a SHA-256 (hex, either case) on the list with a short label.
func (h *HashDeny) Add(sha256hex, label string) error {
	sha256hex = strings.ToLower(strings.TrimSpace(sha256hex))
	if !validHex256(sha256hex) {
		return fmt.Errorf("denylist: %q is not a SHA-256 in hex", sha256hex)
	}
	if len(label) > 100 {
		label = label[:100]
	}
	h.mu.Lock()
	if h.hashes == nil {
		h.hashes = map[string]string{}
	}
	h.hashes[sha256hex] = label
	h.mu.Unlock()
	return nil
}

// Len is the number of entries.
func (h *HashDeny) Len() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.hashes)
}

// LoadFile replaces the list with the file's entries: one per line, "<sha256> [label]", blank lines
// and lines starting with # ignored. A bad line fails the whole load and leaves the old list.
func (h *HashDeny) LoadFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	next := map[string]string{}
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		hash, label, _ := strings.Cut(line, " ")
		hash = strings.ToLower(hash)
		if !validHex256(hash) {
			return fmt.Errorf("denylist %s line %d: not a SHA-256 in hex", path, n)
		}
		next[hash] = strings.TrimSpace(label)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	h.hashes = next
	h.mu.Unlock()
	return nil
}

func (h *HashDeny) Scan(ctx context.Context, t *Target) ([]Finding, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.hashes) == 0 {
		return nil, nil
	}
	var out []Finding
	if label, ok := h.hashes[t.ContainerSHA256]; ok && t.ContainerSHA256 != "" {
		out = append(out, Finding{Code: "hash.denied.package", Severity: High, Message: "this exact package is on the deny-list: " + label})
	}
	for i := range t.Files {
		if label, ok := h.hashes[t.Files[i].SHA256]; ok {
			out = append(out, Finding{Code: "hash.denied.file", Severity: High, Path: t.Files[i].Path, Message: "this exact file is on the deny-list: " + label})
		}
	}
	return out, nil
}
