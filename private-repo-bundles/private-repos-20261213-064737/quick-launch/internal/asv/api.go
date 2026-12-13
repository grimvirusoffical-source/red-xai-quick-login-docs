package asv

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"quicklaunch/internal/secrets"
)

// ItemInput is what a client sends to create or replace an item.
type ItemInput struct {
	Value    *string `json:"value,omitempty"`
	Kind     string  `json:"kind,omitempty"`
	Username string  `json:"username,omitempty"`
	URL      string  `json:"url,omitempty"`
	Env      string  `json:"env,omitempty"`
	Note     string  `json:"note,omitempty"`
}

// encodeValue returns the value as text, or base64 when it is not UTF-8.
func encodeValue(v []byte) (string, string) {
	if utf8.Valid(v) {
		return string(v), "utf-8"
	}
	return base64.StdEncoding.EncodeToString(v), "base64"
}

// Ops are the operations shared by the REST API and the MCP server, with the token check.
type Ops struct {
	E     *Env
	Actor string // "api" or "mcp"
}

func (o Ops) auth(secret, scope string) (Token, error) { return o.E.Authenticate(secret, scope) }

// ListFor lists items for a read-scoped token.
func (o Ops) ListFor(secret, kind string) ([]Item, error) {
	t, err := o.auth(secret, ScopeRead)
	if err != nil {
		return nil, err
	}
	l, err := o.E.List()
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, it := range l {
		if kind == "" || it.Kind == kind {
			out = append(out, it)
		}
	}
	o.E.audit(o.Actor+":"+t.ID, "list", "", true, "")
	return out, nil
}

// GetFor returns an item and its value for a read-scoped token.
func (o Ops) GetFor(secret, name string) (map[string]interface{}, error) {
	t, err := o.auth(secret, ScopeRead)
	if err != nil {
		return nil, err
	}
	v, it, err := o.E.Value(o.Actor+":"+t.ID, "get", name)
	if err != nil {
		return nil, err
	}
	s, enc := encodeValue(v)
	secrets.Wipe(v)
	return map[string]interface{}{"item": it, "value": s, "encoding": enc}, nil
}

// SetFor creates or replaces an item for a write-scoped token.
func (o Ops) SetFor(secret, name string, in ItemInput) (Item, error) {
	t, err := o.auth(secret, ScopeWrite)
	if err != nil {
		return Item{}, err
	}
	var v []byte
	if in.Value != nil {
		v = []byte(*in.Value)
	}
	// merge: fields left empty keep their current value
	it := Item{Name: name}
	if old, err := o.E.Info(name); err == nil {
		it = old
	}
	for dst, src := range map[*string]string{&it.Kind: in.Kind, &it.Username: in.Username, &it.URL: in.URL, &it.Env: in.Env, &it.Note: in.Note} {
		if src != "" {
			*dst = src
		}
	}
	r, err := o.E.Put(o.Actor+":"+t.ID, it, v)
	secrets.Wipe(v)
	return r, err
}

// DeleteFor deletes an item for a write-scoped token.
func (o Ops) DeleteFor(secret, name string) error {
	t, err := o.auth(secret, ScopeWrite)
	if err != nil {
		return err
	}
	return o.E.Delete(o.Actor+":"+t.ID, name)
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func status(err error) (int, string) {
	switch {
	case errors.Is(err, ErrUnauthorized):
		return 401, "unauthorized"
	case errors.Is(err, ErrScope):
		return 403, "scope"
	case errors.Is(err, ErrNotFound):
		return 404, "not_found"
	}
	return 400, "bad_request"
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// originOK: AI clients send no Origin; a browser page may only call from the service's own origin.
func originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "" || o == "http://"+r.Host
}

// RESTHandler serves /v1/asv/… (mount it behind the service's Host check).
func (e *Env) RESTHandler() http.Handler {
	ops := Ops{E: e, Actor: "api"}
	mux := http.NewServeMux()
	fail := func(w http.ResponseWriter, err error) {
		c, k := status(err)
		writeJSON(w, c, map[string]string{"error": k, "message": err.Error()})
	}
	mux.HandleFunc("GET /v1/asv/whoami", func(w http.ResponseWriter, r *http.Request) {
		t, err := e.Authenticate(bearer(r), "")
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"id": t.ID, "name": t.Name, "scopes": t.Scopes, "expiresAt": t.ExpiresAt})
	})
	mux.HandleFunc("GET /v1/asv/items", func(w http.ResponseWriter, r *http.Request) {
		l, err := ops.ListFor(bearer(r), r.URL.Query().Get("kind"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"items": l})
	})
	mux.HandleFunc("GET /v1/asv/items/{name}", func(w http.ResponseWriter, r *http.Request) {
		m, err := ops.GetFor(bearer(r), r.PathValue("name"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, m)
	})
	mux.HandleFunc("PUT /v1/asv/items/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in ItemInput
		dec := json.NewDecoder(io.LimitReader(r.Body, secrets.MaxSecret*2))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(w, errors.New("bad JSON"))
			return
		}
		it, err := ops.SetFor(bearer(r), r.PathValue("name"), in)
		if in.Value != nil {
			*in.Value = ""
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"item": it})
	})
	mux.HandleFunc("DELETE /v1/asv/items/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := ops.DeleteFor(bearer(r), r.PathValue("name")); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !originOK(r) {
			writeJSON(w, 403, map[string]string{"error": "origin", "message": "browser pages may not call this API"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}
