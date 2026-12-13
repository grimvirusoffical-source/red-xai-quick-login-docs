// Package asv is QuickLaunch's "Accounts, Secrets & Variables" environment.
//
// Items (accounts, secrets, variables) keep their values in QuickLaunch's existing secret store
// (the AES-256-GCM file vault or the OS keychain) under "asv.item.<name>"; only public metadata
// (kind, username, URL, note, env name, times, length) is in "asv-items.json".
//
// API tokens ("qlat_…") are shown once and stored as SHA-256 hashes (in the secret store), with
// scopes (read, write), an expiry, last-used time and revocation. Every value read, write, delete,
// copy and reveal is appended to "asv-audit.jsonl" (never the value).
//
// Reveal sessions (the UI's "reveal mode") live only in memory: they end on toggle-off, idle
// timeout, when their token is revoked or expires, and on restart.
package asv

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"quicklaunch/internal/secrets"
)

// Kinds of item.
const (
	KindAccount  = "account"
	KindSecret   = "secret"
	KindVariable = "variable"
)

// Scopes of an API token.
const (
	ScopeRead  = "read"  // list items, read values, unlock reveal mode
	ScopeWrite = "write" // create, replace, delete items
)

const (
	tokenPrefix  = "qlat_"
	secTokens    = "asv.tokens"
	itemPrefix   = "asv.item."
	DefaultIdle  = 5 * time.Minute
	MaxTokenLife = 366 * 24 * time.Hour
)

var (
	ErrNotFound     = errors.New("no such item")
	ErrUnauthorized = errors.New("missing, unknown, expired or revoked API token")
	ErrScope        = errors.New("this API token lacks the needed scope")
	ErrLocked       = errors.New("reveal mode is locked")
	nameRe          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	envRe           = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

// Item is an entry's public metadata. The value is never in this struct.
type Item struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Username  string    `json:"username,omitempty"` // accounts
	URL       string    `json:"url,omitempty"`      // accounts
	Env       string    `json:"env,omitempty"`      // environment variable name (default: Name for variables/secrets)
	Note      string    `json:"note,omitempty"`
	Length    int       `json:"length"`
	Masked    string    `json:"masked"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Token is an API token's record; Hash is SHA-256 of the full token.
type Token struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Prefix    string    `json:"prefix"` // qlat_ + first 6 characters, to recognise it
	Hash      string    `json:"hash"`
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	LastUsed  time.Time `json:"lastUsed,omitempty"`
	RevokedAt time.Time `json:"revokedAt,omitempty"`
}

// Status is "active", "expired" or "revoked".
func (t Token) Status(now time.Time) string {
	switch {
	case !t.RevokedAt.IsZero():
		return "revoked"
	case !now.Before(t.ExpiresAt):
		return "expired"
	}
	return "active"
}

// Has reports whether the token carries scope s.
func (t Token) Has(s string) bool {
	for _, x := range t.Scopes {
		if x == s {
			return true
		}
	}
	return false
}

// Env is the environment: items, tokens, audit, reveal sessions.
type Env struct {
	Store *secrets.Store
	Dir   string
	Now   func() time.Time
	Idle  time.Duration

	mu      sync.Mutex
	reveals map[string]*reveal
}

type reveal struct {
	tokenID string
	last    time.Time
}

// New opens the environment in dir over the secret store.
func New(st *secrets.Store, dir string) *Env {
	return &Env{Store: st, Dir: dir, Now: time.Now, Idle: DefaultIdle, reveals: map[string]*reveal{}}
}

func (e *Env) now() time.Time { return e.Now().UTC() }

// ---- items ----

func (e *Env) itemsPath() string { return filepath.Join(e.Dir, "asv-items.json") }

func (e *Env) loadItems() (map[string]*Item, error) {
	m := map[string]*Item{}
	b, err := os.ReadFile(e.itemsPath())
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	return m, json.Unmarshal(b, &m)
}

func (e *Env) saveItems(m map[string]*Item) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	tmp := e.itemsPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, e.itemsPath())
}

// Mask shows the kind of value without any of it.
func Mask(n int) string {
	if n == 0 {
		return ""
	}
	if n > 12 {
		n = 12
	}
	return strings.Repeat("•", n)
}

// List returns all items (metadata only), sorted by name.
func (e *Env) List() ([]Item, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, err := e.loadItems()
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Info returns one item's metadata.
func (e *Env) Info(name string) (Item, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, err := e.loadItems()
	if err != nil {
		return Item{}, err
	}
	it, ok := m[name]
	if !ok {
		return Item{}, ErrNotFound
	}
	return *it, nil
}

// Put creates or replaces an item. An empty value keeps the current value (for metadata edits).
func (e *Env) Put(actor string, it Item, value []byte) (Item, error) {
	if !nameRe.MatchString(it.Name) {
		return Item{}, fmt.Errorf("name: 1-100 of A-Z a-z 0-9 . _ - (starting with a letter or digit)")
	}
	switch it.Kind {
	case "":
		it.Kind = KindSecret
	case KindAccount, KindSecret, KindVariable:
	default:
		return Item{}, fmt.Errorf("kind must be account, secret or variable")
	}
	if it.Env != "" && !envRe.MatchString(it.Env) {
		return Item{}, fmt.Errorf("env: not a valid environment variable name")
	}
	if len(it.Note) > 500 || len(it.Username) > 200 || len(it.URL) > 500 {
		return Item{}, fmt.Errorf("username, URL or note too long")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	m, err := e.loadItems()
	if err != nil {
		return Item{}, err
	}
	old := m[it.Name]
	if len(value) == 0 && old == nil {
		return Item{}, fmt.Errorf("a new item needs a value")
	}
	now := e.now().Truncate(time.Second)
	if len(value) > 0 {
		if err := e.Store.Set(itemPrefix+it.Name, value, secrets.SetOptions{Category: "asv:" + it.Kind, Note: "Accounts, Secrets & Variables"}); err != nil {
			return Item{}, err
		}
		it.Length = len(value)
	} else {
		it.Length = old.Length
	}
	it.Masked = Mask(it.Length)
	it.CreatedAt, it.UpdatedAt = now, now
	if old != nil {
		it.CreatedAt = old.CreatedAt
	}
	m[it.Name] = &it
	if err := e.saveItems(m); err != nil {
		return Item{}, err
	}
	e.audit(actor, "set", it.Name, true, "")
	return it, nil
}

// Delete removes an item and its value.
func (e *Env) Delete(actor, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, err := e.loadItems()
	if err != nil {
		return err
	}
	if _, ok := m[name]; !ok {
		e.audit(actor, "delete", name, false, "not found")
		return ErrNotFound
	}
	if err := e.Store.Delete(itemPrefix + name); err != nil && !errors.Is(err, secrets.ErrNotFound) {
		return err
	}
	delete(m, name)
	if err := e.saveItems(m); err != nil {
		return err
	}
	e.audit(actor, "delete", name, true, "")
	return nil
}

// Value reads an item's value; action names the use ("get", "copy", "reveal", "run") for the
// audit log. The caller must wipe and never log it.
func (e *Env) Value(actor, action, name string) ([]byte, Item, error) {
	it, err := e.Info(name)
	if err != nil {
		e.audit(actor, action, name, false, "not found")
		return nil, Item{}, err
	}
	v, err := e.Store.Get(itemPrefix + name)
	if err != nil {
		e.audit(actor, action, name, false, "store error")
		return nil, Item{}, err
	}
	e.audit(actor, action, name, true, "")
	return v, it, nil
}

// EnvName is the environment variable an item is exported as.
func (it Item) EnvName() string {
	if it.Env != "" {
		return it.Env
	}
	n := strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(it.Name))
	if n != "" && n[0] >= '0' && n[0] <= '9' {
		n = "_" + n
	}
	return n
}

// ---- tokens ----

func (e *Env) loadTokens() ([]Token, error) {
	var l []Token
	b, err := e.Store.Get(secTokens)
	if errors.Is(err, secrets.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer secrets.Wipe(b)
	return l, json.Unmarshal(b, &l)
}

func (e *Env) saveTokens(l []Token) error {
	b, _ := json.Marshal(l)
	return e.Store.Set(secTokens, b, secrets.SetOptions{Category: "QuickLaunch", Note: "API tokens (SHA-256 hashes only)"})
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

const b62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func random62(n int) string {
	var sb strings.Builder
	max := big.NewInt(62)
	for i := 0; i < n; i++ {
		x, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		sb.WriteByte(b62[x.Int64()])
	}
	return sb.String()
}

// CreateToken makes a token; the returned secret is shown once and never stored.
func (e *Env) CreateToken(actor, name string, scopes []string, life time.Duration) (string, Token, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return "", Token{}, fmt.Errorf("token name: 1-60 characters")
	}
	if len(scopes) == 0 {
		return "", Token{}, fmt.Errorf("give at least one scope (read, write)")
	}
	seen := map[string]bool{}
	var sc []string
	for _, s := range scopes {
		s = strings.TrimSpace(s)
		if s != ScopeRead && s != ScopeWrite {
			return "", Token{}, fmt.Errorf("unknown scope %q (read, write)", s)
		}
		if !seen[s] {
			seen[s] = true
			sc = append(sc, s)
		}
	}
	if life <= 0 {
		life = 30 * 24 * time.Hour
	}
	if life > MaxTokenLife {
		return "", Token{}, fmt.Errorf("expiry: at most 366 days")
	}
	secret := tokenPrefix + random62(43)
	now := e.now().Truncate(time.Second)
	t := Token{ID: "tok_" + random62(10), Name: name, Prefix: secret[:len(tokenPrefix)+6], Hash: hashToken(secret), Scopes: sc,
		CreatedAt: now, ExpiresAt: now.Add(life)}
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.loadTokens()
	if err != nil {
		return "", Token{}, err
	}
	l = append(l, t)
	if err := e.saveTokens(l); err != nil {
		return "", Token{}, err
	}
	e.audit(actor, "token.create", t.ID, true, t.Name+" "+strings.Join(sc, ","))
	return secret, t, nil
}

// Tokens lists token records (hashes included; they are not secrets).
func (e *Env) Tokens() ([]Token, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loadTokens()
}

// Revoke revokes a token by ID (or its qlat_ prefix) and locks any reveal session it opened.
func (e *Env) Revoke(actor, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.loadTokens()
	if err != nil {
		return err
	}
	found := false
	for i := range l {
		if (l[i].ID == id || l[i].Prefix == id) && l[i].RevokedAt.IsZero() {
			l[i].RevokedAt = e.now()
			found = true
			for k, r := range e.reveals {
				if r.tokenID == l[i].ID {
					delete(e.reveals, k)
				}
			}
		}
	}
	if !found {
		return fmt.Errorf("no active token %q", id)
	}
	e.audit(actor, "token.revoke", id, true, "")
	return e.saveTokens(l)
}

// Authenticate checks a token and the scope; it records last-used time.
func (e *Env) Authenticate(secret, scope string) (Token, error) {
	if !strings.HasPrefix(secret, tokenPrefix) || len(secret) != len(tokenPrefix)+43 {
		return Token{}, ErrUnauthorized
	}
	h := hashToken(secret)
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.loadTokens()
	if err != nil {
		return Token{}, err
	}
	now := e.now()
	for i := range l {
		if subtle.ConstantTimeCompare([]byte(l[i].Hash), []byte(h)) != 1 {
			continue
		}
		if l[i].Status(now) != "active" {
			e.audit(l[i].ID, "auth", "", false, l[i].Status(now))
			return Token{}, ErrUnauthorized
		}
		if scope != "" && !l[i].Has(scope) {
			e.audit(l[i].ID, "auth", "", false, "missing scope "+scope)
			return l[i], ErrScope
		}
		// last-used: minute resolution, so a busy client does not rewrite the store each call
		if now.Sub(l[i].LastUsed) >= time.Minute {
			l[i].LastUsed = now.Truncate(time.Second)
			e.saveTokens(l)
		}
		return l[i], nil
	}
	return Token{}, ErrUnauthorized
}

// ---- reveal mode ----

// Unlock opens a reveal session with a read-scoped token. The session ID is returned to the page.
func (e *Env) Unlock(secret string) (string, Token, error) {
	t, err := e.Authenticate(secret, ScopeRead)
	if err != nil {
		e.audit("ui", "reveal.unlock", "", false, err.Error())
		return "", Token{}, err
	}
	id := "rv_" + random62(32)
	e.mu.Lock()
	e.reveals[id] = &reveal{tokenID: t.ID, last: e.now()}
	e.mu.Unlock()
	e.audit("ui", "reveal.unlock", "", true, "via "+t.ID)
	return id, t, nil
}

// Lock ends a reveal session.
func (e *Env) Lock(id string) {
	e.mu.Lock()
	_, ok := e.reveals[id]
	delete(e.reveals, id)
	e.mu.Unlock()
	if ok {
		e.audit("ui", "reveal.lock", "", true, "")
	}
}

// RevealActive checks (and refreshes, when touch) a reveal session: it must not be idle past the
// timeout and its token must still be active.
func (e *Env) RevealActive(id string, touch bool) (Token, error) {
	e.mu.Lock()
	r, ok := e.reveals[id]
	now := e.now()
	if ok && now.Sub(r.last) > e.Idle {
		delete(e.reveals, id)
		ok = false
	}
	e.mu.Unlock()
	if !ok {
		return Token{}, ErrLocked
	}
	l, err := e.Tokens()
	if err != nil {
		return Token{}, err
	}
	for _, t := range l {
		if t.ID == r.tokenID {
			if t.Status(now) != "active" || !t.Has(ScopeRead) {
				e.Lock(id)
				return Token{}, ErrLocked
			}
			if touch {
				e.mu.Lock()
				r.last = now
				e.mu.Unlock()
			}
			return t, nil
		}
	}
	e.Lock(id)
	return Token{}, ErrLocked
}

// ---- audit ----

// AuditEntry is one line of asv-audit.jsonl.
type AuditEntry struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"` // ui | cli | mcp:<token id> | api:<token id> | <token id>
	Action string    `json:"action"`
	Item   string    `json:"item,omitempty"`
	OK     bool      `json:"ok"`
	Detail string    `json:"detail,omitempty"`
}

func (e *Env) auditPath() string { return filepath.Join(e.Dir, "asv-audit.jsonl") }

func (e *Env) audit(actor, action, item string, ok bool, detail string) {
	b, _ := json.Marshal(AuditEntry{At: e.now().Truncate(time.Millisecond), Actor: actor, Action: action, Item: item, OK: ok, Detail: detail})
	f, err := os.OpenFile(e.auditPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}

// Audit returns the last n entries (newest last).
func (e *Env) Audit(n int) ([]AuditEntry, error) {
	b, err := os.ReadFile(e.auditPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	var out []AuditEntry
	for _, l := range lines {
		var a AuditEntry
		if json.Unmarshal([]byte(l), &a) == nil {
			out = append(out, a)
		}
	}
	return out, nil
}
