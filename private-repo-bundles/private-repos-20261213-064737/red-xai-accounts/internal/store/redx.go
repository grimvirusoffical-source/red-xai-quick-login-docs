package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RedXStore keeps every record in a dedicated RedX database over the RedX host API (RedX 0.4.x). The service
// key (Key) is a RedX key scoped to that database; it is never logged, printed or put in an error.
//
// Layout: kind "tos_grant" lives in the file "rxa-tos-grant.red-xai.db"; a record is the Box at
// "rxa-tos-grant.red-xai.db:Record[ID=<n>]" where n = the first 52 bits of SHA-256(key).
type RedXStore struct {
	Base string
	Key  string
	DB   string
	HTTP *http.Client
}

// NewRedX returns a RedX-backed store.
func NewRedX(base, key, db string) *RedXStore {
	return &RedXStore{Base: strings.TrimRight(base, "/"), Key: key, DB: db, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// String never includes the key.
func (s *RedXStore) String() string { return fmt.Sprintf("RedXStore{%s db=%q}", s.Base, s.DB) }

// FileFor is the RedX file that holds a kind.
func FileFor(kind string) string { return "rxa-" + strings.ReplaceAll(kind, "_", "-") + ".red-xai.db" }

// IDFor is the RedX record id of a key.
func IDFor(key string) int64 {
	h := sha256.Sum256([]byte(key))
	return int64(binary.BigEndian.Uint64(h[:8]) >> 12)
}

func recPath(kind, key string) string {
	return fmt.Sprintf("%s:Record[ID=%d]", FileFor(kind), IDFor(key))
}

func escPath(p string) string {
	e := (&url.URL{Path: p}).EscapedPath()
	e = strings.ReplaceAll(e, "[", "%5B")
	return strings.ReplaceAll(e, "]", "%5D")
}

func (s *RedXStore) dbPath(rest string) string { return "/v1/db/" + url.PathEscape(s.DB) + "/" + rest }

var keyShape = regexp.MustCompile(`rx_live_[A-Za-z0-9]+`)

func (s *RedXStore) do(ctx context.Context, method, path string, body []byte, ctype string) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.Base+path, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return 0, nil, errors.New(s.scrub(err.Error()))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return resp.StatusCode, b, err
}

func (s *RedXStore) scrub(t string) string {
	if s.Key != "" {
		t = strings.ReplaceAll(t, s.Key, "[redacted]")
	}
	return keyShape.ReplaceAllString(t, "rx_live_[redacted]")
}

func (s *RedXStore) statusErr(st int, b []byte) error {
	if st == 401 || st == 403 {
		return fmt.Errorf("redx: the service key was refused (HTTP %d)", st)
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &e)
	if e.Error == "" {
		e.Error = strings.TrimSpace(string(b))
	}
	if len(e.Error) > 300 {
		e.Error = e.Error[:300]
	}
	return fmt.Errorf("redx: HTTP %d: %s", st, s.scrub(e.Error))
}

// EnsureDB creates the database when the key may (idempotent); a database-scoped key that cannot create it is
// fine when the database already exists.
func (s *RedXStore) EnsureDB(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{"name": s.DB})
	st, b, err := s.do(ctx, "POST", "/v1/dbs", body, "application/json")
	if err != nil {
		return err
	}
	if st == 200 || st == 201 || st == 409 || strings.Contains(string(b), "exists") {
		return nil
	}
	if st == 403 {
		if c, _, err := s.do(ctx, "GET", s.dbPath("stats"), nil, ""); err == nil && c == 200 {
			return nil
		}
	}
	return s.statusErr(st, b)
}

// Ping checks the host is up and the key works on the database.
func (s *RedXStore) Ping(ctx context.Context) error {
	st, b, err := s.do(ctx, "GET", s.dbPath("stats"), nil, "")
	if err != nil {
		return err
	}
	if st != 200 {
		return s.statusErr(st, b)
	}
	return nil
}

func decodeRecord(txt string) (map[string]any, error) {
	v, err := FromBox(txt)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("redx: record is not a box")
	}
	return m, nil
}

func (s *RedXStore) Get(ctx context.Context, kind, key string) (map[string]any, bool, error) {
	st, b, err := s.do(ctx, "GET", s.dbPath("path/"+escPath(recPath(kind, key))), nil, "")
	if err != nil {
		return nil, false, err
	}
	if st == 404 {
		return nil, false, nil
	}
	if st != 200 {
		return nil, false, s.statusErr(st, b)
	}
	var r struct {
		Value *string `json:"value"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.Value == nil {
		return nil, false, errors.New("redx: unexpected response shape")
	}
	m, err := decodeRecord(*r.Value)
	if err != nil {
		return nil, false, err
	}
	if k, _ := m["key"].(string); k != key {
		return nil, false, nil // another key with the same id: not ours
	}
	return m, true, nil
}

func (s *RedXStore) Put(ctx context.Context, kind, key string, rec map[string]any) error {
	cur, ok, err := s.getRaw(ctx, kind, key)
	if err != nil {
		return err
	}
	if ok {
		if k, _ := cur["key"].(string); k != key {
			return ErrCollision
		}
	}
	rec["key"] = key
	body, err := json.Marshal(map[string]any{"value": rec})
	if err != nil {
		return err
	}
	st, b, err := s.do(ctx, "PUT", s.dbPath("path/"+escPath(recPath(kind, key))), body, "application/json")
	if err != nil {
		return err
	}
	if st != 200 && st != 201 && st != 204 {
		return s.statusErr(st, b)
	}
	return nil
}

func (s *RedXStore) getRaw(ctx context.Context, kind, key string) (map[string]any, bool, error) {
	st, b, err := s.do(ctx, "GET", s.dbPath("path/"+escPath(recPath(kind, key))), nil, "")
	if err != nil || st == 404 {
		return nil, false, err
	}
	if st != 200 {
		return nil, false, s.statusErr(st, b)
	}
	var r struct {
		Value *string `json:"value"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.Value == nil {
		return nil, false, errors.New("redx: unexpected response shape")
	}
	m, err := decodeRecord(*r.Value)
	return m, err == nil, err
}

func (s *RedXStore) Delete(ctx context.Context, kind, key string) error {
	if _, ok, err := s.Get(ctx, kind, key); err != nil || !ok {
		return err
	}
	st, b, err := s.do(ctx, "DELETE", s.dbPath("path/"+escPath(recPath(kind, key))), nil, "")
	if err != nil {
		return err
	}
	if st == 404 || st == 200 || st == 204 {
		return nil
	}
	return s.statusErr(st, b)
}

var pathIDRe = regexp.MustCompile(`\[ID=(\d+)\]$`)

// List reads every record of a kind: the path query when the host allows it, else BoxQL (paths) plus one read
// per record.
func (s *RedXStore) List(ctx context.Context, kind string) ([]map[string]any, error) {
	q, _ := json.Marshal(map[string]string{"q": FileFor(kind) + ":Record[ID=*]"})
	st, b, err := s.do(ctx, "POST", s.dbPath("query"), q, "application/json")
	if err != nil {
		return nil, err
	}
	if st == 404 {
		return nil, nil
	}
	if st == 200 {
		var r struct {
			Results []string `json:"results"`
		}
		if err := json.Unmarshal(b, &r); err == nil {
			out := make([]map[string]any, 0, len(r.Results))
			for _, txt := range r.Results {
				m, err := decodeRecord(txt)
				if err != nil {
					return nil, err
				}
				out = append(out, m)
			}
			return out, nil
		}
	}
	return s.listViaBoxQL(ctx, kind)
}

func (s *RedXStore) listViaBoxQL(ctx context.Context, kind string) ([]map[string]any, error) {
	q, _ := json.Marshal(map[string]any{"q": "{Get[]} = " + strconv.Quote(FileFor(kind)) + ":Record[ID=*] -> ID", "params": map[string]any{}})
	st, b, err := s.do(ctx, "POST", s.dbPath("bx"), q, "application/json")
	if err != nil {
		return nil, err
	}
	if st == 404 {
		return nil, nil
	}
	if st != 200 {
		return nil, s.statusErr(st, b)
	}
	var r struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, p := range r.Paths {
		if pathIDRe.FindStringSubmatch(p) == nil {
			continue
		}
		st, b, err := s.do(ctx, "GET", s.dbPath("path/"+escPath(p)), nil, "")
		if err != nil {
			return nil, err
		}
		if st != 200 {
			continue
		}
		var v struct {
			Value *string `json:"value"`
		}
		if json.Unmarshal(b, &v) != nil || v.Value == nil {
			continue
		}
		m, err := decodeRecord(*v.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// WaitReady polls /healthz until the host answers or ctx ends.
func (s *RedXStore) WaitReady(ctx context.Context) error {
	for {
		st, _, err := s.do(ctx, "GET", "/healthz", nil, "")
		if err == nil && st == 200 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("redx host not ready: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}
