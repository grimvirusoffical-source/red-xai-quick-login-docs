package racore

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rottenapple/rarxai"
)

func demoLogin(t *testing.T, base, email, password string) string {
	t.Helper()
	resp, err := http.Post(base+"/v1/login", "application/json", strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Token, Step string }
	json.NewDecoder(resp.Body).Decode(&out)
	if out.Step != "ok" {
		t.Fatalf("login %s: step %q", email, out.Step)
	}
	return out.Token
}

func TestDownloadNeedsOwnershipAndServesASignedPackage(t *testing.T) {
	w, err := NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Svc.Handler())
	defer srv.Close()
	quiet, star := w.Apps["Quiet Notes"], w.Apps["Star Drift"]
	if quiet == 0 || star == 0 {
		t.Fatalf("demo apps: %v", w.Apps)
	}
	get := func(tok string, id int64) (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", srv.URL+"/v1/catalog/apps/"+itoa(id)+"/download", nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	if r, _ := get("", quiet); r.StatusCode != 401 {
		t.Fatalf("anonymous: %d", r.StatusCode)
	}
	tok := demoLogin(t, srv.URL, w.Emails.User, w.Password)
	if r, _ := get(tok, quiet); r.StatusCode != 403 {
		t.Fatalf("not owned: %d", r.StatusCode)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/v1/catalog/apps/"+itoa(quiet)+"/claim", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+tok)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("claim: %v %v", err, resp)
	}
	r, body := get(tok, quiet)
	if r.StatusCode != 200 || r.Header.Get("X-RA-Version") == "" || r.Header.Get("Content-Disposition") == "" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("owned: %d %v", r.StatusCode, r.Header)
	}
	pkg, err := rarxai.Parse(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("the download is not a package: %v", err)
	}
	if pkg.Manifest.AppID != "com.demo.quiet-notes" && !strings.Contains(pkg.Manifest.AppID, "quiet") {
		t.Logf("manifest app id %q", pkg.Manifest.AppID)
	}
	// an unpaid paid app stays closed
	if r, _ := get(tok, star); r.StatusCode != 403 {
		t.Fatalf("paid app, not bought: %d", r.StatusCode)
	}
	// the listing tells the launcher which build is live
	resp, _ := http.Get(srv.URL + "/v1/catalog/apps/" + itoa(quiet))
	var view CatalogView
	json.NewDecoder(resp.Body).Decode(&view)
	resp.Body.Close()
	if view.Build != pkg.Manifest.Build || view.Version != pkg.Manifest.Version {
		t.Fatalf("listing %q build %d vs package %q build %d", view.Version, view.Build, pkg.Manifest.Version, pkg.Manifest.Build)
	}
}
