package service

import (
	"net/http"
	"strings"
	"time"

	"quicklaunch/internal/asv"
	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
)

// UI routes of the "Accounts, Secrets & Variables" page (UI token). The page shows values only
// through a reveal session (unlocked with a read-scoped API token) and copies them without showing.
func (s *Server) asvRoutes(route func(string, scope, handler)) {
	a := s.E.ASV
	route("GET /api/asv/items", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		l, err := a.List()
		if l == nil {
			l = []asv.Item{}
		}
		return map[string]interface{}{"items": l, "backend": s.E.Secrets.Backend(), "idleSeconds": int(a.Idle / time.Second)}, err
	})
	route("POST /api/asv/items/set", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name, Kind, Value, Username, URL, Env, Note string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		v := []byte(in.Value)
		defer secrets.Wipe(v)
		it := asv.Item{Name: strings.TrimSpace(in.Name), Kind: in.Kind, Username: in.Username, URL: in.URL, Env: in.Env, Note: in.Note}
		return a.Put("ui", it, v)
	})
	route("POST /api/asv/items/delete", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.Delete("ui", in.Name)
	})
	// copy: the value goes to the page only to be put on the clipboard (the page clears it again)
	route("POST /api/asv/copy", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		v, _, err := a.Value("ui", "copy", in.Name)
		if err != nil {
			return nil, err
		}
		defer secrets.Wipe(v)
		return map[string]interface{}{"value": string(v), "clearAfterSeconds": 30}, nil
	})
	route("POST /api/asv/reveal", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Token string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		id, t, err := a.Unlock(strings.TrimSpace(in.Token))
		if err != nil {
			return nil, &apiErr{403, "reveal", "reveal mode needs a valid API token with the read scope: " + err.Error()}
		}
		return map[string]interface{}{"session": id, "token": t.Name, "idleSeconds": int(a.Idle / time.Second)}, nil
	})
	route("POST /api/asv/reveal/ping", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Session string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if _, err := a.RevealActive(in.Session, true); err != nil {
			return nil, &apiErr{403, "locked", "reveal mode is locked"}
		}
		return map[string]bool{"unlocked": true}, nil
	})
	route("POST /api/asv/reveal/status", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Session string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		_, err := a.RevealActive(in.Session, false)
		return map[string]bool{"unlocked": err == nil}, nil
	})
	route("POST /api/asv/reveal/lock", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Session string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		a.Lock(in.Session)
		return map[string]bool{"unlocked": false}, nil
	})
	route("POST /api/asv/reveal/value", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Session, Name string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		t, err := a.RevealActive(in.Session, true)
		if err != nil {
			return nil, &apiErr{403, "locked", "reveal mode is locked"}
		}
		v, _, err := a.Value("ui:"+t.ID, "reveal", in.Name)
		if err != nil {
			return nil, err
		}
		defer secrets.Wipe(v)
		return map[string]string{"value": string(v)}, nil
	})
	route("GET /api/asv/tokens", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		l, err := a.Tokens()
		now := time.Now()
		out := []map[string]interface{}{}
		for _, t := range l {
			out = append(out, map[string]interface{}{"id": t.ID, "name": t.Name, "prefix": t.Prefix, "scopes": t.Scopes, "createdAt": t.CreatedAt,
				"expiresAt": t.ExpiresAt, "lastUsed": t.LastUsed, "status": t.Status(now)})
		}
		return map[string]interface{}{"tokens": out}, err
	})
	route("POST /api/asv/tokens/create", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			Name   string
			Scopes []string
			Days   int
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if in.Days == 0 {
			in.Days = 30
		}
		sec, t, err := a.CreateToken("ui", in.Name, in.Scopes, time.Duration(in.Days)*24*time.Hour)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"token": sec, "id": t.ID, "expiresAt": t.ExpiresAt, "shownOnce": true}, nil
	})
	route("POST /api/asv/tokens/revoke", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ ID string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.Revoke("ui", in.ID)
	})
	route("GET /api/asv/audit", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		l, err := a.Audit(200)
		if l == nil {
			l = []asv.AuditEntry{}
		}
		return map[string]interface{}{"entries": l}, err
	})
	route("GET /api/asv/connect", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		base := "http://" + s.Addr
		return map[string]interface{}{"mcpHttp": base + "/mcp", "rest": base + "/v1/asv", "docs": "docs/AI_CONNECT.md",
			"stdioCommand": "quicklaunch mcp", "tokenEnv": "QUICKLAUNCH_API_TOKEN", "version": engine.Version}, nil
	})
}
