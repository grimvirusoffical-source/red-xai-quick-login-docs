// Package fakestore is a FAKE, local-only stand-in for the two store routes QuickLaunch proposes but
// ra-core does not have (docs/STORE_CONTRACT.md):
//
//	PUT /v1/dev/builds/{id}/review-kit      reviewer notes, steps, test accounts, screenshots
//	PUT /v1/dev/builds/{id}/test-evidence   this computer's signed test-session records (not counted)
//	GET /v1/review/builds/{id}/test-data    what a reviewer (owner/admin) would read
//
// Everything else, including test hours, review eligibility and the three-path submit rule, is the
// real ra-core handler behind it. Fake answers carry "source": "fake-store" and the header
// X-QuickLaunch-Fake: review-kit.
package fakestore

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"quicklaunch/internal/testhours"
)

// Store wraps an ra-core handler.
type Store struct {
	Inner http.Handler
	Now   func() time.Time

	mu       sync.Mutex
	evidence map[int64]evRec
	kits     map[int64]json.RawMessage
}

type evRec struct {
	Bundle   testhours.Bundle
	SHA      string
	Rejected int
}

func New(inner http.Handler, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{Inner: inner, Now: now, evidence: map[int64]evRec{}, kits: map[int64]json.RawMessage{}}
}

type who struct {
	account int64
	roles   []string
}

func (s *Store) call(r *http.Request, method, path string, out interface{}) int {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", r.Header.Get("Authorization"))
	req.RemoteAddr = r.RemoteAddr
	rec := httptest.NewRecorder()
	s.Inner.ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 {
		json.Unmarshal(rec.Body.Bytes(), out)
	}
	return rec.Code
}

func (s *Store) identify(r *http.Request) *who {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case strings.HasPrefix(tok, "ra_pat_"):
		var x struct {
			Account int64    `json:"account"`
			Roles   []string `json:"roles"`
		}
		if s.call(r, "GET", "/v1/token/whoami", &x) == 200 {
			return &who{x.Account, x.Roles}
		}
	case strings.HasPrefix(tok, "ra_sess_"):
		var x struct {
			Account struct {
				ID    int64    `json:"id"`
				Roles []string `json:"roles"`
			} `json:"account"`
		}
		if s.call(r, "GET", "/v1/me", &x) == 200 {
			return &who{x.Account.ID, x.Account.Roles}
		}
	}
	return nil
}

// canEdit asks ra-core whether the caller may see the build's review state (team or staff).
func (s *Store) canEdit(r *http.Request, build int64) bool {
	return s.call(r, "GET", "/v1/dev/builds/"+strconv.FormatInt(build, 10)+"/review-eligibility", nil) == 200
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-QuickLaunch-Fake", "review-kit")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, errCode, msg string) {
	writeJSON(w, code, map[string]string{"error": errCode, "message": msg, "source": "fake-store"})
}

func buildOf(p, prefix, suffix string) (int64, bool) {
	if !strings.HasPrefix(p, prefix) || !strings.HasSuffix(p, suffix) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(p, prefix), suffix), 10, 64)
	return n, err == nil && n > 0
}

func (s *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if b, ok := buildOf(p, "/v1/dev/builds/", "/review-kit"); ok && r.Method == "PUT" {
		if !s.canEdit(r, b) {
			fail(w, 404, "not_found", "no such build on your team")
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if !json.Valid(raw) {
			fail(w, 400, "invalid_request", "the review kit must be JSON")
			return
		}
		s.mu.Lock()
		s.kits[b] = raw
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"bundleId": "kit_" + strconv.FormatInt(b, 10), "source": "fake-store"})
		return
	}
	if b, ok := buildOf(p, "/v1/dev/builds/", "/test-evidence"); ok && r.Method == "PUT" {
		if !s.canEdit(r, b) {
			fail(w, 404, "not_found", "no such build on your team")
			return
		}
		var in testhours.Bundle
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&in); err != nil || in.BuildID != b {
			fail(w, 400, "invalid_request", "send a test-data bundle for this build")
			return
		}
		l := testhours.NewLedger()
		rej := 0
		for _, rec := range in.Records {
			if a := l.Add(rec, s.Now()); a.Status == "rejected" || rec.Record.BuildID != b {
				rej++
			}
		}
		bd, sum := testhours.MakeBundle(l.Records(b), b, s.Now())
		s.mu.Lock()
		s.evidence[b] = evRec{bd, sum, rej}
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"bundleId": "tde_" + sum[:16], "sha256": sum, "progress": bd.Progress, "rejected": rej, "source": "fake-store"})
		return
	}
	if b, ok := buildOf(p, "/v1/review/builds/", "/test-data"); ok && r.Method == "GET" {
		wh := s.identify(r)
		if wh == nil || !(has(wh.roles, "owner") || has(wh.roles, "admin")) {
			fail(w, 403, "forbidden", "reviewers only")
			return
		}
		s.mu.Lock()
		ev, kit := s.evidence[b], s.kits[b]
		s.mu.Unlock()
		// the counted hours are ra-core's
		var elig json.RawMessage
		s.call(r, "GET", "/v1/dev/builds/"+strconv.FormatInt(b, 10)+"/review-eligibility", &elig)
		writeJSON(w, 200, map[string]interface{}{"eligibility": elig, "evidence": ev.Bundle, "evidenceSha256": ev.SHA, "evidenceRejected": ev.Rejected,
			"kit": json.RawMessage(orNull(kit)), "source": "fake-store"})
		return
	}
	s.Inner.ServeHTTP(w, r)
}

func orNull(b []byte) []byte {
	if len(b) == 0 {
		return []byte("null")
	}
	return bytes.TrimSpace(b)
}

func has(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}
