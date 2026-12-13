package racore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"redx/box"
)

// RedXStore talks to a real redxd over its REST API (docs/HOSTING.md §3). The key is a RedX key
// with write scope on the database (admin scope is needed once to create the database and for the
// path-pattern List query, which RedX makes admin-only when an access policy exists).
type RedXStore struct {
	Base string // e.g. http://127.0.0.1:7777
	Key  string // never logged
	DB   string // RedX database name
	HTTP *http.Client
}

// NewRedXStore creates a client. The HTTP client has no overall timeout so pack uploads can
// stream; every call is bounded by its context.
func NewRedXStore(base, key, db string) *RedXStore {
	return &RedXStore{Base: strings.TrimRight(base, "/"), Key: key, DB: db, HTTP: &http.Client{}}
}

// EnsureDB creates the database if needed (idempotent).
func (s *RedXStore) EnsureDB(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{"name": s.DB})
	st, b, err := s.do(ctx, "POST", "/v1/dbs", bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}
	if st == 200 || st == 201 || st == 409 {
		return nil
	}
	if strings.Contains(string(b), "exists") {
		return nil
	}
	if st == 403 {
		// A key minted for one database (the connection RedX hands out) cannot create databases. That is fine
		// when the database already exists: check by reading its stats, which a db-scoped key may do.
		if c, _, err := s.do(ctx, "GET", s.dbPath("stats"), nil, nil); err == nil && c == 200 {
			return nil
		}
		return fmt.Errorf("redx: database %q does not exist and this key may not create it (ask the RedX admin to create it, or connect with a host-admin key): %w", s.DB, statusErr(st, b))
	}
	return statusErr(st, b)
}

func escPath(p string) string {
	e := (&url.URL{Path: p}).EscapedPath()
	e = strings.ReplaceAll(e, "[", "%5B")
	return strings.ReplaceAll(e, "]", "%5D")
}

func recPath(file, boxName string, id int64) string {
	return fmt.Sprintf("%s:%s[ID=%d]", file, boxName, id)
}

func (s *RedXStore) dbPath(rest string) string { return "/v1/db/" + url.PathEscape(s.DB) + "/" + rest }

func (s *RedXStore) do(ctx context.Context, method, path string, body io.Reader, hdr map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.Base+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return resp.StatusCode, b, err
}

func statusErr(st int, b []byte) error {
	if st == 401 || st == 403 {
		return fmt.Errorf("%w (HTTP %d)", ErrStoreAuth, st)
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
	return fmt.Errorf("redx: HTTP %d: %s", st, e.Error)
}

func (s *RedXStore) Get(ctx context.Context, file, boxName string, id int64) (*box.Box, bool, error) {
	st, b, err := s.do(ctx, "GET", s.dbPath("path/"+escPath(recPath(file, boxName, id))), nil, nil)
	if err != nil {
		return nil, false, err
	}
	if st == 404 {
		return nil, false, nil
	}
	if st != 200 {
		return nil, false, statusErr(st, b)
	}
	var r struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, false, err
	}
	v, err := box.ParseValue(r.Value)
	if err != nil || v.Kind != box.KindBox {
		return nil, false, fmt.Errorf("redx: record %s is not a box: %v", recPath(file, boxName, id), err)
	}
	return v.Box, true, nil
}

func (s *RedXStore) Put(ctx context.Context, file, boxName string, id int64, body *box.Box, ttl *TTL) error {
	if isVolatile(file) && ttl == nil {
		return ErrTTLRequired
	}
	if !isVolatile(file) && ttl != nil {
		return ErrTTLForbidden
	}
	p := s.dbPath("path/" + escPath(recPath(file, boxName, id)))
	if ttl != nil {
		p += "?ttl=" + strconv.Itoa(ttl.Seconds)
		if ttl.Sliding {
			p += "&sliding=true"
		}
	}
	st, b, err := s.do(ctx, "PUT", p, strings.NewReader(box.BoxValue(body).String()), map[string]string{"Content-Type": "text/x-redx-box"})
	if err != nil {
		return err
	}
	if st != 200 && st != 201 {
		return statusErr(st, b)
	}
	return nil
}

func (s *RedXStore) Delete(ctx context.Context, file, boxName string, id int64) error {
	st, b, err := s.do(ctx, "DELETE", s.dbPath("path/"+escPath(recPath(file, boxName, id))), nil, nil)
	if err != nil {
		return err
	}
	if st == 404 || st == 200 || st == 204 {
		return nil
	}
	return statusErr(st, b)
}

func (s *RedXStore) List(ctx context.Context, file, boxName string) ([]Record, error) {
	q, _ := json.Marshal(map[string]string{"q": fmt.Sprintf("%s:%s[ID=*]", file, boxName)})
	st, b, err := s.do(ctx, "POST", s.dbPath("query"), bytes.NewReader(q), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return nil, err
	}
	if st == 404 {
		return nil, nil
	}
	if st == 400 || st == 403 || st == 405 || st == 501 {
		// The native path query is not available (an older host, or a database policy that refuses it).
		// BoxQL (RedX 0.3.0+) lists the matching paths; each record is then read on its own.
		return s.listViaBoxQL(ctx, file, boxName)
	}
	if st != 200 {
		return nil, statusErr(st, b)
	}
	var r struct {
		Results []string `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []Record
	for _, txt := range r.Results {
		v, err := box.ParseValue(txt)
		if err != nil || v.Kind != box.KindBox {
			return nil, fmt.Errorf("redx: list returned a non-box value")
		}
		var id int64
		if e := v.Box.Get("Id", 0, false); e != nil {
			if f, ok := e.Value.Float(); ok {
				id = int64(f)
			}
		}
		out = append(out, Record{ID: id, Body: v.Box})
	}
	return out, nil
}

func packURL(db, pack, name string) string {
	return "/v1/db/" + url.PathEscape(db) + "/pack/" + url.PathEscape(pack) + "/file/" + escPath(name)
}

func (s *RedXStore) PackPut(ctx context.Context, pack, name string, r io.Reader, size int64, sha256hex string) error {
	req, err := http.NewRequestWithContext(ctx, "PUT", s.Base+packURL(s.DB, pack, name), r)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Content-Type", "application/octet-stream")
	if sha256hex != "" {
		req.Header.Set("X-Redx-SHA256", sha256hex)
	}
	c := *s.HTTP
	c.Timeout = 0
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		return statusErr(resp.StatusCode, b)
	}
	return nil
}

func (s *RedXStore) PackGet(ctx context.Context, pack, name string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.Base+packURL(s.DB, pack, name), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	resp, err := (&http.Client{Timeout: 0}).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 404 {
		resp.Body.Close()
		return nil, ErrNoPack
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		return nil, statusErr(resp.StatusCode, b)
	}
	return resp.Body, nil
}

func (s *RedXStore) PackDelete(ctx context.Context, pack, name string) error {
	st, b, err := s.do(ctx, "DELETE", packURL(s.DB, pack, name), nil, nil)
	if err != nil {
		return err
	}
	if st == 404 || st == 200 || st == 204 {
		return nil
	}
	return statusErr(st, b)
}

// WaitReady polls /healthz until the host answers or the context ends.
func (s *RedXStore) WaitReady(ctx context.Context) error {
	for {
		st, _, err := s.do(ctx, "GET", "/healthz", nil, nil)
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

// boxqlQuote quotes a file name for BoxQL ("name.red-xai.db").
func boxqlQuote(name string) string { return strconv.Quote(name) }

var pathIDRe = regexp.MustCompile(`\[ID=(\d+)\]$`)

// listViaBoxQL lists a box type with POST /v1/db/{db}/bx, which returns the record paths, and reads each record
// with GET. It costs one request per record, so it is only the fallback for List.
func (s *RedXStore) listViaBoxQL(ctx context.Context, file, boxName string) ([]Record, error) {
	q, _ := json.Marshal(map[string]string{"q": fmt.Sprintf("{Get[]} = %s:%s[ID=*] -> ID", boxqlQuote(file), boxName)})
	st, b, err := s.do(ctx, "POST", s.dbPath("bx"), bytes.NewReader(q), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return nil, err
	}
	if st == 404 {
		return nil, nil
	}
	if st != 200 {
		return nil, statusErr(st, b)
	}
	var r struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []Record
	for _, p := range r.Paths {
		m := pathIDRe.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		id, _ := strconv.ParseInt(m[1], 10, 64)
		bx, ok, err := s.Get(ctx, file, boxName, id)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, Record{ID: id, Body: bx})
		}
	}
	return out, nil
}
