package launcher

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"rottenapple/rarxai"
	"strings"
	"sync"
	"time"

	"rottenapple/connect"
)

// UIServer serves the launcher UI and its small JSON API on loopback. A native shell (or Chrome --app)
// opens http://127.0.0.1:<port>/enter?t=<token> once; that sets an HttpOnly, SameSite=Strict cookie and
// every API call needs the cookie AND the X-RA-UI header AND an exact Host header (so a web page in some
// other browser tab, or a DNS-rebinding trick, cannot drive the launcher).
type UIServer struct {
	L        *Launcher
	Settings *SettingsStore
	Host     *Host
	Launches *Launches
	Flow     *Flow
	// Connect, when set, serves the "connect a service" page (docs/CONNECT.md).
	Connect *connect.Manager
	// Sign-in state for the one store this window is using. Held in memory only.
	Token string // one-time entry token
	Addr  string // host:port the server answers to (set by Listen)

	mu       sync.Mutex
	store    string
	sess     *StoreClient // client for the signed-in (or half signed-in) store
	signedIn bool
	step     string
	terms    bool // the store's Terms are owed by this account
	pending  map[string]pendingInstall
	pendRun  string
	entered  bool
	cookie   string
}

type pendingInstall struct {
	cr *ConfirmRequest
	sc *StoreClient
	at time.Time
}

// NewUIServer wires the pieces. Flow.Stores is replaced so installs use the window's signed-in store.
func NewUIServer(l *Launcher, st *SettingsStore, h *Host, ls *Launches) *UIServer {
	u := &UIServer{L: l, Settings: st, Host: h, Launches: ls, Token: randHex(16), cookie: randHex(24), pending: map[string]pendingInstall{}}
	u.Flow = &Flow{L: l, Stores: u.storeFor}
	if ls != nil && ls.MaxRating == nil {
		ls.MaxRating = u.maxRating
		ls.SignedIn = u.isSignedIn
	}
	if ls != nil && ls.Tests == nil { // C17: tester builds record test hours with the window's account
		ls.Tests = func() TestRecorder {
			if c := u.signedInClient(); c != nil {
				return c
			}
			return nil
		}
	}
	if l.StatusSource == nil { // QA B6: every launch from the window refreshes the status ticket
		l.StatusSource = u.statusFromStore
	}
	if l.LicenseSource == nil { // paid installs: the window's signed-in account's license ticket
		l.LicenseSource = func(ctx context.Context) (*rarxai.Signed, error) {
			if c := u.signedInClient(); c != nil {
				return c.Licenses(ctx)
			}
			return nil, errors.New("not signed in")
		}
	}
	if h != nil && h.Listing == nil {
		// In-app store services answer from the window's signed-in store. Purchases need the purchase
		// sheet, which the window does not have yet: pay.purchase is refused until it does.
		SDKHooks(h, u.Flow, u.signedInClient, nil)
	}
	return u
}

func (u *UIServer) isSignedIn() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.sess != nil && u.signedIn
}

// maxRating asks the store which age ratings the signed-in account may start. Not signed in: all-ages
// only (QA B12; sign in to start a rated app). Signed in but the store does not answer: all-ages only
// (fail closed).
func (u *UIServer) maxRating() string {
	u.mu.Lock()
	sc, signed := u.sess, u.signedIn
	u.mu.Unlock()
	if sc == nil || !signed {
		return "everyone"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	me, err := sc.Me(ctx)
	if err != nil || me.MaxRating == "" {
		return "everyone"
	}
	return me.MaxRating
}

// statusFromStore fetches the status ticket from the store the window is using. No store yet: an error,
// so the cached ticket decides.
func (u *UIServer) statusFromStore(ctx context.Context) (*rarxai.Signed, error) {
	u.mu.Lock()
	sc := u.sess
	u.mu.Unlock()
	if sc == nil {
		return nil, errors.New("no store selected")
	}
	pub := &StoreClient{Base: sc.Base, CacheDir: sc.CacheDir, DeviceID: sc.DeviceID}
	return pub.Status(ctx)
}

// signedInClient is the window's store client when someone is signed in, else nil.
func (u *UIServer) signedInClient() *StoreClient {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.sess == nil || !u.signedIn {
		return nil
	}
	c := *u.sess
	return &c
}

func (u *UIServer) storeFor(origin string) (*StoreClient, error) {
	if !ValidStoreOrigin(origin) {
		return nil, errors.New("that is not a valid store address")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	sc := &StoreClient{Base: origin, CacheDir: u.L.Dir + "/cache", DeviceID: u.L.DeviceID()}
	if u.sess != nil && u.sess.Base == origin && u.signedIn {
		sc.Token = u.sess.Token
	}
	return sc, nil
}

// Listen starts the server on a random loopback port and returns the entry URL.
func (u *UIServer) Listen(ctx context.Context) (entry string, shutdown func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	u.Addr = ln.Addr().String()
	srv := &http.Server{Handler: u.Handler(), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 2 * time.Minute}
	go srv.Serve(ln)
	return "http://" + u.Addr + "/enter?t=" + u.Token, func() {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}, nil
}

const uiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; object-src 'none'"

// Handler is the whole UI.
func (u *UIServer) Handler() http.Handler {
	sub, _ := fs.Sub(UIFS, "ui")
	static := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	api := func(method, path string, h func(http.ResponseWriter, *http.Request) (interface{}, error)) {
		mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
			v, err := h(w, r)
			if err != nil {
				code, msg := 400, err.Error()
				var se *StoreError
				switch {
				case errors.As(err, &se):
					code = 502
					if se.Status == 402 || se.Status == 403 || se.Status == 404 || se.Status == 401 {
						code = se.Status
					}
					msg = se.Msg
					if se.Code == "tos_required" { // the Terms changed while this window was open
						u.mu.Lock()
						u.terms = true
						u.mu.Unlock()
						msg = "The store's Terms changed or were not accepted yet. Open Terms and Privacy in the Library footer, read them and accept to continue."
					}
					if se.Refused() {
						msg = se.Error() // the store's reason, its reference and where to appeal
					}
				case errors.Is(err, ErrNeedsSignIn):
					code = 401
				case errors.As(err, new(*DataNeededError)):
					var dn *DataNeededError
					errors.As(err, &dn)
					writeUIJSON(w, 409, map[string]string{"error": "redx_needed", "reason": dn.Check.Reason, "message": dn.Check.Message})
					return
				case errors.Is(err, ErrNotInstalled):
					code = 404
				}
				writeUIJSON(w, code, map[string]string{"error": "failed", "message": msg})
				return
			}
			writeUIJSON(w, 200, v)
		})
	}
	mux.HandleFunc("GET /enter", u.hEnter)
	api("GET", "/api/ui", u.hUI)
	api("GET", "/api/session", u.hSession)
	api("POST", "/api/signin", u.hSignin)
	api("POST", "/api/signin/totp", u.hTOTP)
	api("POST", "/api/signout", u.hSignout)
	api("GET", "/api/legal", u.hLegal)
	api("POST", "/api/legal/accept", u.hLegalAccept)
	api("GET", "/api/apps", u.hApps)
	api("POST", "/api/install/prepare", u.hPrepare)
	api("POST", "/api/install/confirm", u.hConfirm)
	api("POST", "/api/install/cancel", u.hCancel)
	api("POST", "/api/update/check", u.hUpdateCheck)
	api("POST", "/api/update", u.hUpdate)
	api("POST", "/api/rollback", u.hRollback)
	api("POST", "/api/uninstall", u.hUninstall)
	api("POST", "/api/launch", u.hLaunch)
	api("POST", "/api/launch/go", u.hLaunchGo)
	api("POST", "/api/splash/done", u.hSplashDone)
	api("GET", "/api/settings", u.hSettingsGet)
	api("POST", "/api/settings", u.hSettingsSet)
	api("POST", "/api/settings/button", u.hSettingsButton)
	api("POST", "/api/window/{kind}", u.hWindow)
	if u.Connect != nil {
		u.connectRoutes(api)
	}
	mux.HandleFunc("GET /splash-asset/{app}", u.hSplashAsset)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/chrome.html", http.StatusFound) })
	mux.Handle("/", static)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", uiCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if r.Host != u.Addr { // DNS rebinding
			http.Error(w, "bad host", http.StatusMisdirectedRequest)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if !u.authed(r) {
				writeUIJSON(w, 401, map[string]string{"error": "not_entered", "message": "open the launcher window to use this"})
				return
			}
			if r.Header.Get("X-RA-UI") != "1" || (r.Method != "GET" && !sameOrigin(r)) {
				writeUIJSON(w, 403, map[string]string{"error": "bad_request", "message": "not from the launcher window"})
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		} else if r.URL.Path != "/enter" && !u.authed(r) {
			http.Error(w, "open the launcher window to use this", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "" || o == "http://"+r.Host
}

func (u *UIServer) authed(r *http.Request) bool {
	c, err := r.Cookie("ra_ui")
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(u.cookie)) == 1
}

func writeUIJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func decodeBody(r *http.Request, v interface{}) error {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

// hEnter trades the one-time token for the cookie. The token works once.
func (u *UIServer) hEnter(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	ok := !u.entered && subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("t")), []byte(u.Token)) == 1
	if ok {
		u.entered = true
	}
	u.mu.Unlock()
	if !ok {
		http.Error(w, "this link has already been used", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ra_ui", Value: u.cookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	q := ""
	if app := r.URL.Query().Get("app"); ValidAppID(app) {
		q = "?app=" + url.QueryEscape(app)
	}
	page := "chrome.html"
	if p := r.URL.Query().Get("page"); p == "library.html" || p == "settings.html" {
		page = p // lets a shell (and the tests) open one page directly
	}
	http.Redirect(w, r, "/"+page+q, http.StatusFound)
}

func (u *UIServer) appFrom(r *http.Request) (*Installed, error) {
	return u.L.Get(r.URL.Query().Get("app"))
}

func (u *UIServer) hUI(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	out := map[string]interface{}{"appearance": "dark", "title": "Rotten Apple", "style": "poison"}
	if r.URL.Query().Get("app") == "" {
		return out, nil
	}
	in, err := u.appFrom(r)
	if err != nil {
		return nil, err
	}
	v := u.Settings.List(in)
	out["appearance"], out["style"], out["title"] = v["launcher.appearance"], u.Settings.EffectiveStyle(in), in.Name
	out["reduceMotion"] = v["launcher.reduceMotion"] == "true"
	out["largeText"] = v["launcher.largeText"] == "true"
	out["profilePicture"] = in.ProfilePic // the picture itself is chosen in settings; not built yet
	return out, nil
}

func (u *UIServer) hSession(http.ResponseWriter, *http.Request) (interface{}, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return map[string]interface{}{"store": u.store, "signedIn": u.signedIn, "step": u.step, "termsRequired": u.signedIn && u.terms}, nil
}

func (u *UIServer) hSignin(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ Store, Email, Password string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	if !ValidStoreOrigin(in.Store) {
		return nil, errors.New("that is not a valid store address (https, or http on this computer)")
	}
	sc := &StoreClient{Base: in.Store, DeviceID: u.L.DeviceID()}
	res, err := sc.Login(r.Context(), in.Email, in.Password)
	if err != nil {
		return nil, err
	}
	sc.Token = res.Token
	u.L.ClearLicense() // a license belongs to one account
	u.mu.Lock()
	defer u.mu.Unlock()
	u.store, u.sess, u.step, u.terms = in.Store, sc, res.Step, res.TermsRequired
	u.signedIn = res.Step == "ok"
	if res.Step == "enroll" {
		u.sess, u.step = nil, ""
		return nil, errors.New("this account has no authenticator yet; set one up on the store's website first")
	}
	return map[string]interface{}{"store": u.store, "signedIn": u.signedIn, "step": u.step, "termsRequired": u.signedIn && u.terms}, nil
}

func (u *UIServer) hTOTP(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ Code string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	u.mu.Lock()
	sc := u.sess
	u.mu.Unlock()
	if sc == nil {
		return nil, errors.New("sign in first")
	}
	if err := sc.VerifyTOTP(r.Context(), in.Code); err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.signedIn, u.step = true, "ok"
	return map[string]interface{}{"store": u.store, "signedIn": true, "step": "ok", "termsRequired": u.terms}, nil
}

func (u *UIServer) hSignout(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	u.mu.Lock()
	sc := u.sess
	u.sess, u.signedIn, u.step, u.terms = nil, false, "", false
	store := u.store
	u.mu.Unlock()
	u.L.ClearLicense()
	if sc != nil {
		_ = sc.Logout(r.Context())
	}
	return map[string]interface{}{"store": store, "signedIn": false, "step": ""}, nil
}

func (u *UIServer) hApps(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	list, err := u.L.List()
	if err != nil {
		return nil, err
	}
	type row struct {
		Installed
		Running bool `json:"running"`
	}
	out := []row{}
	for _, a := range list {
		out = append(out, row{a, u.Launches.RunFor(a.AppID) != nil})
	}
	return map[string]interface{}{"apps": out}, nil
}

func (u *UIServer) hPrepare(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ Link string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	cr, sc, err := u.Flow.Prepare(r.Context(), in.Link)
	if err != nil {
		if errors.Is(err, ErrDeepLink) {
			return nil, errors.New("that is not a link the launcher accepts")
		}
		return nil, err
	}
	// Known stores = the one this window is signed in to.
	u.mu.Lock()
	cr.KnownStore = u.store != "" && u.store == cr.Link.Store
	id := randHex(8)
	for k, p := range u.pending { // expire old sheets
		if time.Since(p.at) > 10*time.Minute {
			delete(u.pending, k)
		}
	}
	u.pending[id] = pendingInstall{cr, sc, time.Now()}
	u.mu.Unlock()
	// The app's own Terms (RedX, Gendragoon) come from the LINK's store, signed in or not: the person must
	// see them before installing (QA B3). Legal texts are public on the store.
	var terms interface{}
	if docs, err := sc.Legal(r.Context()); err == nil {
		for _, d := range docs {
			if d.AppID != "" && d.AppID == cr.Listing.AppID {
				terms = map[string]string{"id": d.ID, "title": d.Title, "version": d.Version}
				break
			}
		}
	}
	return map[string]interface{}{"id": id, "terms": terms, "name": cr.Listing.Name, "version": cr.Listing.Version, "store": cr.Link.Store, "knownStore": cr.KnownStore,
		"appId": cr.Listing.AppID, "needs": cr.Needs, "needsKnown": cr.NeedsKnown, "redx": cr.RedX, "installed": cr.Installed, "needsPayment": cr.NeedsPayment, "payCents": cr.PayCents, "owned": !cr.NeedsPayment && cr.PayCents > 0}, nil
}

func (u *UIServer) hConfirm(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ ID, Method string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	u.mu.Lock()
	p, ok := u.pending[in.ID]
	delete(u.pending, in.ID)
	u.mu.Unlock()
	if !ok {
		return nil, errors.New("that install sheet has expired; look the link up again")
	}
	sc, _ := u.storeFor(p.cr.Link.Store) // the token as it is now, not as it was when the sheet opened
	f := *u.Flow
	f.Pay = func(ConfirmRequest) string { return in.Method }
	inst, err := f.installListing(r.Context(), sc, p.cr)
	if err != nil {
		return nil, err
	}
	return inst, nil
}

func (u *UIServer) hCancel(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ ID string }
	_ = decodeBody(r, &in)
	u.mu.Lock()
	delete(u.pending, in.ID)
	u.mu.Unlock()
	return map[string]bool{"ok": true}, nil
}

func (u *UIServer) hUpdateCheck(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ App string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	u.mu.Lock()
	store := u.store
	u.mu.Unlock()
	if store == "" {
		return nil, errors.New("sign in to a store first")
	}
	return u.Flow.CheckUpdate(r.Context(), store, in.App)
}

func (u *UIServer) hUpdate(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ App string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	u.mu.Lock()
	store := u.store
	u.mu.Unlock()
	if store == "" {
		return nil, errors.New("sign in to a store first")
	}
	if u.Launches.RunFor(in.App) != nil {
		return nil, errors.New("quit the app before updating it")
	}
	return u.Flow.Update(r.Context(), store, in.App)
}

func (u *UIServer) hRollback(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ App string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	if u.Launches.RunFor(in.App) != nil {
		return nil, errors.New("quit the app first")
	}
	return u.L.Rollback(in.App)
}

func (u *UIServer) hUninstall(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct {
		App      string
		KeepData bool `json:"keepData"`
	}
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	if u.Launches.RunFor(in.App) != nil {
		return nil, errors.New("quit the app first")
	}
	cur, _ := u.L.Get(in.App)
	if err := u.L.Uninstall(in.App, in.KeepData); err != nil {
		return nil, err
	}
	out := map[string]interface{}{"ok": true}
	// Uninstalling revokes the app's RedX key (RedX 0.4.3+) and forgets it on this computer; the workspace
	// itself is kept. An older or unreachable RedX cannot revoke: the key id is shown to revoke by hand.
	if u.Connect != nil && cur != nil && cur.Data != nil {
		if keyID, revoked, err := u.Connect.DisconnectApp("redx", in.App); err == nil && keyID != "" {
			if revoked {
				out["message"] = "Uninstalled. Its RedX key " + keyID + " was revoked; its RedX workspace is kept."
			} else {
				out["message"] = "Uninstalled. Its RedX workspace is kept. RedX could not revoke the key " + keyID + " now; revoke it in RedX's Connected apps list if you no longer want it."
			}
		}
	}
	return out, nil
}

func (u *UIServer) hLaunch(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ App string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	if u.Launches.RunFor(in.App) != nil {
		return nil, errors.New("already running")
	}
	run, err := u.Launches.Prepare(in.App)
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	if old := u.pendRun; old != "" {
		u.Launches.Cancel(old)
	}
	u.pendRun = run.ID
	u.mu.Unlock()
	return map[string]interface{}{"run": run.ID, "plan": run.Plan, "style": run.Style}, nil
}

func (u *UIServer) hLaunchGo(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ Run string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	u.mu.Lock()
	if u.pendRun == in.Run {
		u.pendRun = ""
	}
	u.mu.Unlock()
	run, err := u.Launches.Go(in.Run)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"started": true, "app": run.App}, nil
}

// hSplashDone is called by splash.js when the animation ends: now the app starts.
func (u *UIServer) hSplashDone(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	u.mu.Lock()
	id := u.pendRun
	u.pendRun = ""
	u.mu.Unlock()
	if id == "" {
		return map[string]bool{"started": false}, nil
	}
	if _, err := u.Launches.Go(id); err != nil {
		return nil, err
	}
	return map[string]bool{"started": true}, nil
}

func (u *UIServer) hSettingsGet(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	in, err := u.appFrom(r)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"name": in.Name, "schema": Schema(in), "values": u.Settings.List(in)}, nil
}

func (u *UIServer) hSettingsSet(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ App, ID, Value string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	app, err := u.L.Get(in.App)
	if err != nil {
		return nil, err
	}
	// The user, in the launcher's own window, may change anything in the schema, including the fixed ones.
	return map[string]bool{"ok": true}, u.Settings.Set(app, in.ID, in.Value)
}

func (u *UIServer) hSettingsButton(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ App, ID string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	app, err := u.L.Get(in.App)
	if err != nil {
		return nil, err
	}
	d := find(Schema(app), in.ID)
	if d == nil || d.Type != "button" {
		return nil, ErrNoSuchSetting
	}
	ok := u.Host.Push(in.App, "settings.buttonPressed", map[string]interface{}{"id": in.ID})
	return map[string]bool{"delivered": ok}, nil
}

func (u *UIServer) hWindow(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	kind := r.PathValue("kind")
	app := r.URL.Query().Get("app")
	if !ValidAppID(app) {
		return nil, errors.New("no app")
	}
	if kind == "force" {
		return map[string]bool{"ok": true}, u.Launches.Force(app)
	}
	k := WindowKind(kind)
	if !k.Valid() {
		return nil, fmt.Errorf("unknown window action")
	}
	out, err := u.Host.Win.Request(app, k)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"outcome": out}, nil
}

// hSplashAsset serves an installed app's custom splash image. Only still images are ever served, and only
// the file the signed manifest named; the path comes from the library record, never from the request.
func (u *UIServer) hSplashAsset(w http.ResponseWriter, r *http.Request) {
	in, err := u.L.Get(r.PathValue("app"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cs, _ := CustomSplashFor(in, buildDirOf(u.L.appDir(in.AppID), in.Entry))
	if cs == nil {
		http.NotFound(w, r)
		return
	}
	ct := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp"}[strings.ToLower(filepath.Ext(in.SplashAsset))]
	f, err := os.Open(filepath.Join(buildDirOf(u.L.appDir(in.AppID), in.Entry), filepath.FromSlash(in.SplashAsset)))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", ct)
	io.Copy(w, io.LimitReader(f, MaxCustomBytes))
}

// Where to get help. The same routes are in every legal text and in the store's footer.
const (
	SupportEmail = "support@infected-nation.com"
	DiscordURL   = "https://discord.gg/8ESRPHcu2"
)

// legalClient picks the store whose Terms to show: the one this window uses, or the one typed into the
// sign-in form (validated like any store address) before anyone is signed in.
func (u *UIServer) legalClient(r *http.Request) (*StoreClient, error) {
	u.mu.Lock()
	base := u.store
	u.mu.Unlock()
	if q := r.URL.Query().Get("store"); q != "" {
		base = q
	}
	if !ValidStoreOrigin(base) {
		return nil, errors.New("enter the store address first")
	}
	return &StoreClient{Base: base, DeviceID: u.L.DeviceID()}, nil
}

// hLegal: GET /api/legal lists the store's documents; with ?doc=ID it returns that text. The text is shown
// by the page as plain text, never as HTML.
func (u *UIServer) hLegal(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	sc, err := u.legalClient(r)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{"support": SupportEmail, "discord": DiscordURL}
	if id := r.URL.Query().Get("doc"); id != "" {
		d, err := sc.LegalText(r.Context(), id)
		if err != nil {
			return nil, err
		}
		out["doc"] = d
	}
	docs, err := sc.Legal(r.Context())
	if err != nil {
		return nil, err
	}
	out["docs"] = docs
	u.mu.Lock()
	out["termsRequired"] = u.signedIn && u.terms
	out["store"] = sc.Base
	u.mu.Unlock()
	return out, nil
}

func (u *UIServer) hLegalAccept(w http.ResponseWriter, r *http.Request) (interface{}, error) {
	var in struct{ Doc, Version string }
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	u.mu.Lock()
	sc := u.sess
	signed := u.signedIn
	u.mu.Unlock()
	if sc == nil || !signed {
		return nil, ErrNeedsSignIn
	}
	if err := sc.AcceptTerms(r.Context(), in.Doc, in.Version); err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if in.Doc == "" || in.Doc == "rotten-apple" {
		u.terms = false
	}
	return map[string]interface{}{"termsRequired": u.terms}, nil
}
