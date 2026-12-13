package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// FAKE Gendragoon: follows the proposed /provider/v1 plan (GENDRAGOON-REDX.md §2); nothing real is deployed.
func TestGendragoonConnectAgainstFake(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /provider/v1/connect/redeem", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Grant string `json:"grant"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		if in.Grant != "gdg_good" {
			w.WriteHeader(403)
			json.NewEncoder(w).Encode(map[string]string{"error": "bad_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"key": "gdpk_fake_123456", "keyId": "k1", "binding": map[string]string{"id": "b1", "workspaceName": "Josh's workspace"}})
	})
	mux.HandleFunc("GET /provider/v1/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"ok":true}`)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	e, _ := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	ctx := context.Background()
	if _, err := e.ConnectGendragoon(ctx, srv.URL, "gdg_bad"); err == nil {
		t.Fatal("bad grant accepted")
	}
	c, err := e.ConnectGendragoon(ctx, srv.URL, "gdg_good")
	if err != nil || c.Workspace != "Josh's workspace" {
		t.Fatalf("%v %+v", err, c)
	}
	if v, _ := e.Secrets.Get(SecGDKey); string(v) != "gdpk_fake_123456" {
		t.Fatal("key not stored")
	}
	for _, l := range e.Connections(ctx) {
		if l.Service == "gendragoon" && (!l.Connected || l.Mocked == "") {
			t.Fatalf("%+v", l)
		}
	}
	if _, err := e.ConnectGendragoon(ctx, "http://example.com", "gdg_good"); err == nil {
		t.Fatal("plain http to a remote host allowed")
	}
}
