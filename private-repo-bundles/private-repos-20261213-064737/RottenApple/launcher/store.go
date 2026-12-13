package launcher

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"rottenapple"
	"rottenapple/rarxai"
	"strings"
	"time"
)

// Listing is the part of a store listing the launcher uses.
type Listing struct {
	ID         int64    `json:"id"`
	AppID      string   `json:"appId"`
	Name       string   `json:"name"`
	Tagline    string   `json:"tagline"`
	AgeRating  string   `json:"ageRating"`
	Archs      []string `json:"archs"`
	Platforms  []string `json:"platforms,omitempty"` // "os-arch" of the live build, e.g. windows-x86_64
	MinOS      string   `json:"minOS"`
	PriceCents int64    `json:"priceCents"`
	Version    string   `json:"version"`
	Build      int      `json:"build"`
	UpdatedMs  int64    `json:"updatedMs"`
}

// Quote is the store's price for this viewer.
type Quote struct {
	App      int64  `json:"app"`
	ListCent int64  `json:"listCents"`
	PayCents int64  `json:"payCents"`
	Free     bool   `json:"free"`
	Owned    bool   `json:"owned"`
	Tier     string `json:"tier"`
}

// StoreClient talks to one store. Token is a session token (ra_sess_...): purchases refuse anything
// else on the server, and the launcher never puts a token in a URL.
type StoreClient struct {
	Base     string // origin
	Token    string
	HTTP     *http.Client
	CacheDir string        // listing cache (optional)
	TTL      time.Duration // default 10 minutes
	Now      func() time.Time
	DeviceID string // the launcher's device id (see device.go); sent so a device ban holds
}

// MaxDownloadBytes is the default cap on a package download (the spec's 4 GiB package limit).
const MaxDownloadBytes int64 = 4 << 30

// ErrStore wraps store failures with the server's own message.
type StoreError struct {
	Status int
	Code   string
	Msg    string
	Base   string // the store's origin, for the appeal link
}

func (e *StoreError) Error() string {
	if e.Refused() {
		return fmt.Sprintf("store refused this: %s (%d %s)%s", e.Msg, e.Status, e.Code, e.appealHint())
	}
	return fmt.Sprintf("store: %s (%d %s)", e.Msg, e.Status, e.Code)
}

// Refused is true when the store turned this account, device or network away on purpose (a ban, a block or a
// temporary restriction). The launcher stops the install and shows the store's reason.
func (e *StoreError) Refused() bool {
	if e.Status != 403 {
		return false
	}
	switch e.Code {
	case "blocked", "banned", "restricted", "suspended":
		return true
	}
	return false
}

func (e *StoreError) appealHint() string {
	if e.Base == "" {
		return ""
	}
	return " To appeal, open " + strings.TrimRight(e.Base, "/") + "/#/appeal"
}

// IsRefused reports whether err is a store refusal of the kind described above.
func IsRefused(err error) bool {
	var se *StoreError
	return errors.As(err, &se) && se.Refused()
}

func (c *StoreClient) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (c *StoreClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *StoreClient) req(ctx context.Context, method, path string, body interface{}) (*http.Response, error) {
	if !ValidStoreOrigin(c.Base) {
		return nil, errors.New("store origin is not valid")
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		r.Header.Set("Authorization", "Bearer "+c.Token)
	}
	r.Header.Set("User-Agent", "RottenAppleLauncher/1")
	r.Header.Set("X-RA-Launcher", rottenapple.Version()) // the store serves dev-hub packages only to launchers that read them
	if c.DeviceID != "" {
		r.Header.Set("X-RA-Device", c.DeviceID)
	}
	return c.client().Do(r)
}

func (c *StoreClient) readErr(resp *http.Response) error {
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	_ = json.Unmarshal(b, &e)
	se := &StoreError{Status: resp.StatusCode, Code: e.Error, Msg: e.Message, Base: c.Base}
	if se.Msg == "" {
		se.Msg = http.StatusText(resp.StatusCode)
	}
	return se
}

func (c *StoreClient) getJSON(ctx context.Context, path string, out interface{}) error {
	resp, err := c.req(ctx, "GET", path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return c.readErr(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

type cached struct {
	FetchedMs int64   `json:"fetchedMs"`
	Listing   Listing `json:"listing"`
}

func (c *StoreClient) cachePath(appID string) string {
	if c.CacheDir == "" || !ValidAppID(appID) {
		return ""
	}
	return filepath.Join(c.CacheDir, "listing-"+appID+".json")
}

// Listing fetches the listing for a bundle id. A fresh cache entry is returned without a request; if
// the network fails, a stale entry is returned with stale=true so the launcher can still show the
// app it already knows about (and say so).
func (c *StoreClient) Listing(ctx context.Context, appID string) (l *Listing, stale bool, err error) {
	if !ValidAppID(appID) {
		return nil, false, errors.New("bad app id")
	}
	ttl := c.TTL
	if ttl == 0 {
		ttl = 10 * time.Minute
	}
	var hit *cached
	if p := c.cachePath(appID); p != "" {
		if b, e := os.ReadFile(p); e == nil {
			var ch cached
			if json.Unmarshal(b, &ch) == nil && ch.Listing.AppID == appID {
				// Age-restricted listings are never served from the cache to a visitor who is not signed in:
				// the cache is per computer, the age rules are per account.
				if ch.Listing.AgeRating != "" && ch.Listing.AgeRating != "everyone" && c.Token == "" {
					goto fetch
				}
				hit = &ch
				if c.now().UnixMilli()-ch.FetchedMs < ttl.Milliseconds() && c.Token == "" {
					return &ch.Listing, false, nil
				}
			}
		}
	}
fetch:
	var fresh Listing
	err = c.getJSON(ctx, "/v1/catalog/lookup?appId="+url.QueryEscape(appID), &fresh)
	if err != nil {
		var se *StoreError
		if hit != nil && !errors.As(err, &se) { // network trouble, not "the store said no"
			return &hit.Listing, true, nil
		}
		if errors.As(err, &se) && se.Status == 404 {
			// Apps above an account's age group are hidden, not refused, so a 404 can mean that.
			return nil, false, &StoreError{Status: 404, Msg: "This app was not found. It may not be available for your account's age group, or you may need to sign in."}
		}
		return nil, false, err
	}
	if fresh.AppID != appID {
		return nil, false, errors.New("store returned a different app")
	}
	if p := c.cachePath(appID); p != "" {
		if os.MkdirAll(c.CacheDir, 0o700) == nil {
			b, _ := json.Marshal(cached{FetchedMs: c.now().UnixMilli(), Listing: fresh})
			_ = writeFileAtomic(p, b, 0o600)
		}
	}
	return &fresh, false, nil
}

// Quote asks what this viewer would pay and whether they own the app.
func (c *StoreClient) Quote(ctx context.Context, listingID int64) (*Quote, error) {
	var q Quote
	if err := c.getJSON(ctx, fmt.Sprintf("/v1/catalog/apps/%d/quote", listingID), &q); err != nil {
		return nil, err
	}
	return &q, nil
}

// Buy places a purchase with a fresh idempotency key. method is a provider token.
func (c *StoreClient) Buy(ctx context.Context, listingID int64, method string) error {
	if c.Token == "" {
		return errors.New("sign in first")
	}
	var k [10]byte
	_, _ = rand.Read(k[:])
	resp, err := c.req(ctx, "POST", fmt.Sprintf("/v1/catalog/apps/%d/purchase", listingID), map[string]string{"method": method, "idem": "launcher-" + hex.EncodeToString(k[:])})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return c.readErr(resp)
	}
	return nil
}

// Claim takes a free app into the library.
func (c *StoreClient) Claim(ctx context.Context, listingID int64) error {
	resp, err := c.req(ctx, "POST", fmt.Sprintf("/v1/catalog/apps/%d/claim", listingID), map[string]string{})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return c.readErr(resp)
	}
	return nil
}

// Download streams the live package to dst (written to dst+".part" and renamed once complete and the
// length matches). max caps the bytes accepted.
func (c *StoreClient) Download(ctx context.Context, appID string, listingID int64, dst string, max int64) error {
	_, err := c.DownloadWithReceipt(ctx, appID, listingID, dst, max)
	return err
}

// DownloadWithReceipt is Download plus the store's signed review receipt for the served build (nil when
// the store sends none, i.e. it has no store key). The receipt is checked by InstallFile, not here.
func (c *StoreClient) DownloadWithReceipt(ctx context.Context, appID string, listingID int64, dst string, max int64) (*rarxai.Signed, error) {
	if max <= 0 {
		max = MaxDownloadBytes
	}
	resp, err := c.req(ctx, "GET", fmt.Sprintf("/v1/catalog/apps/%d/download", listingID), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, c.readErr(resp)
	}
	if resp.ContentLength > max {
		return nil, errors.New("package is larger than the limit")
	}
	var receipt *rarxai.Signed
	if h := resp.Header.Get("X-RA-Receipt"); h != "" {
		raw, err := base64.StdEncoding.DecodeString(h)
		if err != nil || len(raw) > 64<<10 {
			return nil, errors.New("the store sent a malformed review receipt")
		}
		receipt = new(rarxai.Signed)
		if err := json.Unmarshal(raw, receipt); err != nil {
			return nil, errors.New("the store sent a malformed review receipt")
		}
	}
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, max+1))
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = errors.New("package is larger than the limit")
	}
	if err == nil && resp.ContentLength >= 0 && n != resp.ContentLength {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return nil, err
	}
	return receipt, nil
}

// Status fetches the store's signed status ticket (GET /v1/status). It is verified by Launcher.SetStatus.
func (c *StoreClient) Status(ctx context.Context) (*rarxai.Signed, error) {
	resp, err := c.req(ctx, "GET", "/v1/status", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, c.readErr(resp)
	}
	var s rarxai.Signed
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoginResult is the step the store answers with.
type LoginResult struct {
	Token string `json:"token"`
	Step  string `json:"step"` // ok | totp | enroll
	// TermsRequired is true when the store's Terms were never accepted by this account, or changed since.
	TermsRequired bool `json:"termsRequired"`
}

// LegalDoc is one Terms text from the store. Markdown is empty in the list.
type LegalDoc struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Version  string `json:"version"`
	Markdown string `json:"markdown"`
	AppID    string `json:"appId"`
	Required bool   `json:"required"`
}

// Legal lists the store's legal documents (public, no sign-in needed).
func (c *StoreClient) Legal(ctx context.Context) ([]LegalDoc, error) {
	var out struct {
		Docs []LegalDoc `json:"docs"`
	}
	if err := c.getJSON(ctx, "/v1/legal", &out); err != nil {
		return nil, err
	}
	return out.Docs, nil
}

// LegalText fetches one document with its text.
func (c *StoreClient) LegalText(ctx context.Context, id string) (*LegalDoc, error) {
	var out struct {
		Doc LegalDoc `json:"doc"`
	}
	if err := c.getJSON(ctx, "/v1/legal/"+url.PathEscape(id), &out); err != nil {
		return nil, err
	}
	return &out.Doc, nil
}

// AcceptTerms records that the signed-in account accepted a version of a document.
func (c *StoreClient) AcceptTerms(ctx context.Context, doc, version string) error {
	return c.post(ctx, "/v1/legal/accept", map[string]string{"doc": doc, "version": version}, nil)
}

func (c *StoreClient) post(ctx context.Context, path string, body, out interface{}) error {
	resp, err := c.req(ctx, "POST", path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return c.readErr(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// Login signs in with the account password. Step "totp" means a code is needed next; the launcher does
// not enroll authenticators (that is done on the store's website). The session token is held in memory
// only: writing it to the OS keychain is not built.
func (c *StoreClient) Login(ctx context.Context, email, password string) (*LoginResult, error) {
	var r LoginResult
	if err := c.post(ctx, "/v1/login", map[string]string{"email": email, "password": password, "deviceId": c.DeviceID}, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// VerifyTOTP completes a "totp" step for the token currently set on the client.
func (c *StoreClient) VerifyTOTP(ctx context.Context, code string) error {
	return c.post(ctx, "/v1/2fa/verify", map[string]string{"code": code}, nil)
}

// Me is what the store says about the signed-in account that the launcher needs.
type Me struct {
	MaxRating     string `json:"maxRating"`     // everyone | 13+ | 18+ : the highest app rating this account may install
	Under13Closed bool   `json:"under13Closed"` // a legacy under-13 account: installs nothing
}

// Me fetches GET /v1/me.
func (c *StoreClient) Me(ctx context.Context) (*Me, error) {
	var m Me
	if err := c.getJSON(ctx, "/v1/me", &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Logout ends the session on the server.
func (c *StoreClient) Logout(ctx context.Context) error {
	return c.post(ctx, "/v1/logout", map[string]string{}, nil)
}

// Requirements is the data block and links of the live build's signed manifest, as the store recorded
// them at upload. The launcher checks the downloaded package against it before installing.
type Requirements struct {
	AppID   string        `json:"appId"`
	Version string        `json:"version"`
	Data    *rarxai.Data  `json:"data"`
	Links   []rarxai.Link `json:"links"`
}

// Requirements fetches what the live build of a listing needs from this machine.
func (c *StoreClient) Requirements(ctx context.Context, listingID int64) (*Requirements, error) {
	var r Requirements
	if err := c.getJSON(ctx, fmt.Sprintf("/v1/catalog/apps/%d/requirements", listingID), &r); err != nil {
		return nil, err
	}
	return &r, nil
}
