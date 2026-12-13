package launcher

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"rottenapple/rarxai"
)

// R61: a newer .rarxai in the app's GitHub releases installs only when the store has a receipt for its
// payload root (approved); otherwise it is reported pending review and nothing changes.
func TestUpdateFromGitHubNeedsAnApprovedRoot(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	const id = "com.acme.ghapp"
	gh := func(m *rarxai.Manifest) {
		m.Update.Sources = []rarxai.UpdateSource{{Kind: "redx"}, {Kind: "github", Repo: "acme/ghapp"}}
	}
	b1, b2 := p.pack(t, id, 1, gh), p.pack(t, id, 2, gh)
	r1, _ := receiptFor(t, priv, l, b1)
	r2, m2 := receiptFor(t, priv, l, b2)
	if _, err := l.InstallFile(b1, InstallOptions{Receipt: r1}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	approved := false
	asset := b2
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/repos/acme/ghapp/releases/latest":
			fi, _ := os.Stat(asset)
			json.NewEncoder(w).Encode(map[string]interface{}{"tag_name": "v2", "assets": []map[string]interface{}{
				{"name": "notes.txt", "size": 3, "browser_download_url": "http://" + r.Host + "/x.txt"},
				{"name": "ghapp-2.rarxai", "size": fi.Size(), "browser_download_url": "http://" + r.Host + "/dl/ghapp-2.rarxai"}}})
		case r.URL.Path == "/dl/ghapp-2.rarxai":
			http.ServeFile(w, r, asset)
		case r.URL.Path == "/v1/catalog/receipts":
			if r.URL.Query().Get("app") != id || r.URL.Query().Get("root") != m2.Integrity.PayloadRoot || !approved {
				w.WriteHeader(404)
				w.Write([]byte(`{"error":"not_approved","message":"no"}`))
				return
			}
			json.NewEncoder(w).Encode(r2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := GitHubAPI
	GitHubAPI = srv.URL
	defer func() { GitHubAPI = old }()
	sc := &StoreClient{Base: srv.URL, CacheDir: t.TempDir()}
	f := &Flow{L: l, Stores: func(string) (*StoreClient, error) { return sc, nil }}
	ctx := context.Background()
	up, err := f.UpdateFromGitHub(ctx, srv.URL, id)
	if err != nil || up.State != "pending_review" || up.Build != 2 {
		t.Fatalf("%+v %v", up, err)
	}
	if in, _ := l.Get(id); in.Build != 1 {
		t.Fatal("an unapproved release was installed")
	}
	mu.Lock()
	approved = true
	mu.Unlock()
	up, err = f.UpdateFromGitHub(ctx, srv.URL, id)
	if err != nil || up.State != "installed" {
		t.Fatalf("%+v %v", up, err)
	}
	if in, _ := l.Get(id); in.Build != 2 || !in.Reviewed {
		t.Fatalf("%+v", in)
	}
	up, err = f.UpdateFromGitHub(ctx, srv.URL, id)
	if err != nil || up.State != "up_to_date" {
		t.Fatalf("%+v %v", up, err)
	}
	// a release for another app is refused
	mu.Lock()
	asset = p.pack(t, "com.other.app", 3, gh)
	mu.Unlock()
	if _, err := f.UpdateFromGitHub(ctx, srv.URL, id); err == nil || !strings.Contains(err.Error(), "different app") {
		t.Fatal(err)
	}
}
