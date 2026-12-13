package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocReferences: every docs page (and #anchor) that the code, scripts or UI mention
// (messages, help text, comments) exists in this repository, and the anchor names a heading (QA I2).
func TestDocReferences(t *testing.T) {
	root := filepath.Join("..", "..")
	ref := regexp.MustCompile(`docs/([A-Za-z0-9_]+\.md)(#[a-z0-9-]+)?`)
	slug := func(h string) string {
		h = strings.ToLower(strings.TrimSpace(h))
		var b strings.Builder
		for _, r := range h {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
				b.WriteRune(r)
			case r == ' ':
				b.WriteRune('-')
			}
		}
		return b.String()
	}
	anchors := map[string]map[string]bool{}
	heads := func(doc string) map[string]bool {
		if a, ok := anchors[doc]; ok {
			return a
		}
		b, err := os.ReadFile(filepath.Join(root, "docs", doc))
		if err != nil {
			anchors[doc] = nil
			return nil
		}
		a := map[string]bool{}
		inCode := false
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "```") {
				inCode = !inCode
			}
			if !inCode && strings.HasPrefix(l, "#") {
				a[slug(strings.TrimLeft(l, "#"))] = true
			}
		}
		anchors[doc] = a
		return a
	}
	n := 0
	for _, dir := range []string{"cmd", "internal", "scripts", "desktop", "extensions/src"} {
		filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if info.IsDir() {
				switch info.Name() {
				case "node_modules", "out", "testdata":
					return filepath.SkipDir
				}
				return nil
			}
			switch filepath.Ext(p) {
			case ".go", ".sh", ".js", ".py", ".html":
			default:
				return nil
			}
			if strings.HasSuffix(p, "docrefs_test.go") {
				return nil
			}
			b, _ := os.ReadFile(p)
			for _, m := range ref.FindAllStringSubmatch(string(b), -1) {
				n++
				a := heads(m[1])
				if a == nil {
					t.Errorf("%s mentions docs/%s, which does not exist", p, m[1])
				} else if m[2] != "" && !a[m[2][1:]] {
					t.Errorf("%s mentions docs/%s%s: no such heading", p, m[1], m[2])
				}
			}
			return nil
		})
	}
	if n == 0 {
		t.Fatal("no doc references found (wrong root?)")
	}
}
