// Package datalink is the launcher side of an app's data link to RedX (docs/CONNECT.md, joint design 6.3
// and 6.4 option A): what the signed manifest asks for, finding RedX and checking its version, and the
// proxy behind the data.* launcher methods. The app never holds the RedX key; the launcher does, and it
// enforces the manifest's scope and the size limits before anything reaches RedX.
//
// What is real and what is not: the proxy speaks RedX 0.4.0's BoxQL over HTTP (POST /v1/db/{db}/bx) and
// is tested against a real redxd. Getting the key (the per-app connect flow) uses RedX 0.4.3's
// /v1/connect/* endpoints and is tested end to end against a real redxd 0.4.3 (launcher, RA_REDX_BIN).
package datalink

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
	"regexp"
	"strconv"
	"strings"
	"time"

	"rottenapple/rarxai"
)

// Limits for data.* calls. The launcher's socket caps a message at 64 KB, so values stay well below it.
const (
	MaxKeyBytes   = 256
	MaxValueBytes = 48 << 10
	MaxQueryBytes = 4 << 10
)

// Errors the data.* methods answer with.
var (
	ErrReadOnly     = errors.New("data: this app may only read its workspace")
	ErrTooLarge     = errors.New("data: value too large (48 KB per value; large files are not carried by the launcher)")
	ErrBadKey       = errors.New("data: a key is 1 to 256 bytes of printable text")
	ErrCollision    = errors.New("data: key collision; use a different key")
	ErrQueryRefused = errors.New("data: only a {Get[]} on the app's own file is allowed")
	ErrUnavailable  = errors.New("data: RedX is unavailable")
)

// Needs is the data request of a signed manifest, in the words the install sheet uses.
type Needs struct {
	RedX     bool     `json:"redx"`
	Required bool     `json:"required"`
	MinRedx  string   `json:"minRedx,omitempty"`
	Scope    string   `json:"scope,omitempty"`
	Mode     string   `json:"mode,omitempty"`
	Prefix   string   `json:"prefix,omitempty"`
	Engines  []string `json:"engines,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Storage  string   `json:"storage,omitempty"` // gendragoon | custom | ""
	// External is a database the app connects to itself (postgres, mysql, sqlite, mongodb, http); Host is
	// the developer's server for mode app. The launcher holds no key for it; it only shows it.
	External string   `json:"external,omitempty"`
	Host     string   `json:"host,omitempty"`
	Lines    []string `json:"lines"`
}

// NeedsOf reads a data block (nil = the app keeps no database).
func NeedsOf(d *rarxai.Data) Needs {
	n := Needs{Lines: []string{}}
	if d != nil && d.Database.Kind == "none" && d.Storage != nil && d.Storage.Kind != "none" {
		n.Lines = append(n.Lines, "Provides storage that other apps can use (it needs no RedX database itself).")
		return n
	}
	if d != nil {
		if name, ok := rarxai.ExternalDBKinds[d.Database.Kind]; ok {
			db := d.Database
			n.External, n.Host, n.Mode, n.Required, n.Reason = db.Kind, db.Host, db.Mode, db.Required, db.Reason
			switch {
			case db.Kind == "sqlite":
				n.Lines = append(n.Lines, "Keeps its data in a local SQLite file on this computer.")
			case db.Mode == "user":
				n.Lines = append(n.Lines, "Asks you for your own "+name+" server and stores its data there.")
			default:
				n.Lines = append(n.Lines, "Sends its data to a "+name+" server run by its developer at "+db.Host+".")
			}
			if db.Reason != "" {
				n.Lines = append(n.Lines, "Why: "+db.Reason)
			}
			return n
		}
	}
	if d == nil || d.Database.Kind != "redx" {
		return n
	}
	db := d.Database
	n.RedX, n.Required, n.MinRedx, n.Scope, n.Mode, n.Prefix, n.Engines, n.Reason = true, db.Required, db.MinRedx, db.Scope, db.Mode, db.Prefix, db.Engines, db.Reason
	if db.Mode == "app" {
		n.Lines = append(n.Lines, "Sends its data to its developer's own RedX server.")
	} else {
		n.Lines = append(n.Lines, "Stores its data in your RedX. RedX is required to use it.")
	}
	if db.Reason != "" {
		n.Lines = append(n.Lines, "Why: "+db.Reason)
	}
	if db.MinRedx != "" {
		n.Lines = append(n.Lines, "Needs RedX "+db.MinRedx+" or later.")
	}
	if db.Scope == "read" {
		n.Lines = append(n.Lines, "Reads its workspace only.")
	}
	if d.Storage != nil && d.Storage.Kind != "none" {
		n.Storage = d.Storage.Kind
		n.Lines = append(n.Lines, "Can use Gendragoon or your own storage for its files (optional).")
	}
	return n
}

var verRe = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)`)

// AtLeast reports whether version have is at least min (x.y.z; anything after the patch number is ignored).
// An unreadable version is never "at least" anything.
func AtLeast(have, min string) bool {
	if min == "" {
		return true
	}
	h, m := verRe.FindStringSubmatch(have), verRe.FindStringSubmatch(min)
	if h == nil || m == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		a, _ := strconv.Atoi(h[i])
		b, _ := strconv.Atoi(m[i])
		if a != b {
			return a > b
		}
	}
	return true
}

// Health is what RedX's /healthz says.
type Health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// DefaultHost is where a local RedX listens by default.
const DefaultHost = "http://127.0.0.1:7777"

// Probe asks a RedX host for its version. A refused connection means "not running here".
func Probe(ctx context.Context, client *http.Client, host string) (*Health, error) {
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(host, "/")+"/healthz", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%w: /healthz answered %d", ErrUnavailable, resp.StatusCode)
	}
	var h Health
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&h); err != nil || h.Version == "" {
		return nil, fmt.Errorf("%w: that is not a RedX host", ErrUnavailable)
	}
	return &h, nil
}

// Check is the launch-time verdict for an app's data needs.
type Check struct {
	OK      bool   `json:"ok"`
	Reason  string `json:"reason,omitempty"` // no_link | redx_down | redx_too_old
	Message string `json:"message,omitempty"`
	Version string `json:"version,omitempty"`
}

// Gate decides whether an app may start (joint design 6.3 step 6): an app that requires RedX starts only
// with a live data link to a RedX that is running and new enough.
func Gate(ctx context.Context, client *http.Client, n Needs, linked bool, host string) Check {
	if !n.RedX || !n.Required {
		return Check{OK: true}
	}
	if !linked {
		return Check{Reason: "no_link", Message: "RedX needed: this app stores its data in RedX. Connect it to your RedX (or install RedX from the store), then try again."}
	}
	h, err := Probe(ctx, client, host)
	if err != nil {
		return Check{Reason: "redx_down", Message: "RedX is not answering at " + host + ". Start RedX, then try again."}
	}
	if !AtLeast(h.Version, n.MinRedx) {
		return Check{Reason: "redx_too_old", Version: h.Version, Message: "This app needs RedX " + n.MinRedx + " or later; yours is " + h.Version + ". Update RedX with Rotten Apple, then try again."}
	}
	return Check{OK: true, Version: h.Version}
}

// Store is one app's workspace, reached through the launcher.
type Store struct {
	Base   string // RedX origin
	DB     string // the workspace (database) name
	Key    string // the link's key; never leaves the launcher
	Scope  string // read | write
	File   string // the box file the app's records live in
	Client *http.Client
}

var fileRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,62}$`)

// FileFor maps the manifest prefix to the file name used in the workspace ("appdata" by default).
func FileFor(prefix string) string {
	f := strings.NewReplacer("/", "_", ".", "_").Replace(prefix)
	if f == "" || !fileRe.MatchString(f) {
		return "appdata"
	}
	return f
}

func recID(key string) int64 {
	h := sha256.Sum256([]byte(key))
	return int64(binary.BigEndian.Uint64(h[:8])&(1<<53-1)) + 1 // safe in JSON numbers
}

func checkKey(k string) error {
	if k == "" || len(k) > MaxKeyBytes || strings.ContainsAny(k, "\x00\r\n") {
		return ErrBadKey
	}
	return nil
}

// Result is RedX's BoxQL answer (the fields used here).
type Result struct {
	Columns  []string        `json:"columns"`
	Rows     [][]interface{} `json:"rows"`
	Count    int             `json:"count"`
	Affected int             `json:"affected"`
}

// bx runs one BoxQL command. A 404 (the file does not exist yet) answers nil, nil when read is true.
func (s *Store) bx(ctx context.Context, q string, params map[string]interface{}, read ...bool) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]interface{}{"q": q, "params": params})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(s.Base, "/")+"/v1/db/"+s.DB+"/bx", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Content-Type", "application/json")
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 404 && len(read) > 0 && read[0] && strings.Contains(string(b), "unknown file") {
		return nil, nil
	}
	if resp.StatusCode != 200 {
		msg := strings.TrimSpace(string(b))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, fmt.Errorf("data: RedX answered %d: %s", resp.StatusCode, msg)
	}
	return b, nil
}

// file is the full RedX file name the app's records live in.
func (s *Store) file() string {
	f := s.File
	if f == "" {
		f = "appdata"
	}
	return f + ".red-xai.db"
}

// Get reads one value.
func (s *Store) Get(ctx context.Context, key string) (string, bool, error) {
	if err := checkKey(key); err != nil {
		return "", false, err
	}
	raw, err := s.bx(ctx, fmt.Sprintf(`{Get[]} = %q:KV[ID=$id] -> [K, V]`, s.file()), map[string]interface{}{"id": recID(key)}, true)
	if err != nil || raw == nil {
		return "", false, err
	}
	var r Result
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", false, err
	}
	if len(r.Rows) == 0 || len(r.Rows[0]) < 2 {
		return "", false, nil
	}
	k, _ := r.Rows[0][0].(string)
	v, _ := r.Rows[0][1].(string)
	if k != key {
		return "", false, nil // another key hashed to the same record: not ours
	}
	return v, true, nil
}

// Put writes one value (needs write scope).
func (s *Store) Put(ctx context.Context, key, value string) error {
	if s.Scope != "write" {
		return ErrReadOnly
	}
	if err := checkKey(key); err != nil {
		return err
	}
	if len(value) > MaxValueBytes {
		return ErrTooLarge
	}
	// refuse to overwrite another key that hashed to the same record
	raw, err := s.bx(ctx, fmt.Sprintf(`{Get[]} = %q:KV[ID=$id] -> [K]`, s.file()), map[string]interface{}{"id": recID(key)}, true)
	if err != nil {
		return err
	}
	if raw != nil {
		var r Result
		if json.Unmarshal(raw, &r) == nil && len(r.Rows) > 0 && len(r.Rows[0]) > 0 {
			if k, _ := r.Rows[0][0].(string); k != "" && k != key {
				return ErrCollision
			}
		}
	}
	_, err = s.bx(ctx, fmt.Sprintf(`{Set[]} = %q:KV[ID=$id] = [ {K[]} = $k, {V[]} = $v ]`, s.file()), map[string]interface{}{"id": recID(key), "k": key, "v": value})
	return err
}

// Delete removes one value (needs write scope). Deleting a missing key is not an error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if s.Scope != "write" {
		return ErrReadOnly
	}
	if err := checkKey(key); err != nil {
		return err
	}
	if _, ok, err := s.Get(ctx, key); err != nil || !ok {
		return err
	}
	_, err := s.bx(ctx, fmt.Sprintf(`{Delete[]} = %q:KV[ID=$id]`, s.file()), map[string]interface{}{"id": recID(key)})
	return err
}

var getRe = regexp.MustCompile(`^\s*\{Get\[\]\}\s*=\s*"([^"\\]+)"\s*:`)

// Query runs a read-only BoxQL {Get[]} on the app's own file (written in quotes with its full name, for
// example "saves.red-xai.db":KV[...]), with parameters. Anything else is refused
// here, before RedX sees it; RedX also enforces the key's database and scope.
func (s *Store) Query(ctx context.Context, q string, params map[string]interface{}) (json.RawMessage, error) {
	if len(q) > MaxQueryBytes {
		return nil, ErrTooLarge
	}
	m := getRe.FindStringSubmatch(q)
	if m == nil || m[1] != s.file() || strings.Contains(q, "@>") {
		return nil, ErrQueryRefused
	}
	raw, err := s.bx(ctx, q, params, true)
	if raw == nil && err == nil {
		raw = json.RawMessage(`{"rows":[],"count":0}`)
	}
	return raw, err
}
