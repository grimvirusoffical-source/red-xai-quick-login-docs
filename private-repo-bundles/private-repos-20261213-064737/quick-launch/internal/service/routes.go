package service

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
)

var safeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func (s *Server) routes(route func(string, scope, handler)) {
	e := s.E
	ctx := func(r *http.Request) context.Context { return r.Context() }

	route("GET /api/health", scopeNone, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return map[string]interface{}{"ok": true, "app": "QuickLaunch", "version": engine.Version}, nil
	})
	route("POST /api/pair", scopeNone, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Code, Name string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		o := r.Header.Get("Origin")
		if !s.extOrigin(o, true) {
			return nil, &apiErr{403, "origin", "only QuickLaunch's own browser extension pairs this way (allowed IDs: quicklaunch config extension-ids)"}
		}
		t, err := s.pair(strings.TrimSpace(in.Code), in.Name)
		if err != nil {
			return nil, err
		}
		if err := s.pinOrigin(o); err != nil {
			return nil, err
		}
		return map[string]string{"token": t, "scope": "ext"}, nil
	})
	route("POST /api/pair/code", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return map[string]string{"code": s.newPairCode(), "expiresIn": "5 minutes"}, nil
	})
	route("GET /api/pair/list", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var out []string
		for _, v := range s.extTokens() {
			out = append(out, v)
		}
		return map[string]interface{}{"paired": out}, nil
	})
	route("POST /api/pair/revoke-all", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		e.Secrets.Delete(secExtTokens)
		e.Secrets.Delete(secExtOrigins)
		return map[string]bool{"ok": true}, nil
	})

	// state
	route("GET /api/state", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		c := e.Config()
		out := map[string]interface{}{"version": engine.Version, "build": engine.Build(), "publisher": engine.Publisher, "about": engine.AboutText, "theme": c.Theme, "store": map[string]interface{}{"url": c.Store.URL, "account": c.Store.Account, "email": c.Store.Email,
			"teamCert": c.Store.TeamCert, "certificate": c.Store.CertPath != ""}, "uploads": c.Uploads, "secretBackend": e.Secrets.Backend()}
		if s.scopeOf(r) == scopeUI {
			out["home"] = e.Home
		}
		return out, nil
	})
	route("POST /api/theme", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Theme string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return map[string]string{"theme": in.Theme}, e.SetTheme(in.Theme)
	})
	route("GET /api/doctor", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.Doctor(ctx(r)), nil
	})

	// store account
	route("POST /api/login", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in engine.LoginInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.Login(ctx(r), in)
	})
	route("POST /api/login/session", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Email, Password, Code string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		err := e.LoginSession(ctx(r), in.Email, in.Password, in.Code)
		secrets.Wipe([]byte(in.Password))
		return map[string]bool{"ok": err == nil}, err
	})
	route("POST /api/logout", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return map[string]bool{"ok": true}, e.Logout()
	})
	route("GET /api/identity", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) { return e.Identity(ctx(r)) })
	route("GET /api/context", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) { return e.Context(ctx(r)) })
	route("GET /api/plans", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) { return e.Plans(ctx(r)) })

	// build
	route("POST /api/check", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Path string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.Check(in.Path)
	})
	route("POST /api/pack", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in engine.PackRequest
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if in.Splash.Mode == "custom" || in.Splash.Mode == "skip" {
			if p, err := e.Policy(ctx(r), 0); err == nil {
				in.SplashAllowed = p.Splash.Custom
			}
		}
		return e.Pack(in)
	})
	route("POST /api/upload", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Path string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if _, err := os.Stat(in.Path); err != nil {
			return nil, bad("%v", err)
		}
		return s.jobView(s.startUpload(in.Path, "")), nil
	})
	// extensions send the package bytes (they have no file paths)
	route("PUT /api/upload/file", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		name := safeName.ReplaceAllString(filepath.Base(r.Header.Get("X-File-Name")), "_")
		if !strings.HasSuffix(name, ".rarxai") {
			return nil, bad("send a .rarxai package (pack it in QuickLaunch first)")
		}
		dir := filepath.Join(e.Home, "incoming")
		os.MkdirAll(dir, 0o700)
		f, err := os.CreateTemp(dir, "ext-*-"+name)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(f, io.LimitReader(r.Body, 4<<30))
		f.Close()
		if err != nil {
			os.Remove(f.Name())
			return nil, err
		}
		if _, err := engine.PackageInfo(f.Name()); err != nil {
			os.Remove(f.Name())
			return nil, bad("not a valid .rarxai package: %v", err)
		}
		return s.jobView(s.startUpload(f.Name(), f.Name())), nil
	})
	route("GET /api/jobs/{id}", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		j, ok := s.job(r.PathValue("id"))
		if !ok {
			return nil, &apiErr{404, "not_found", "no such job"}
		}
		return s.jobView(j), nil
	})
	route("GET /api/uploads", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.Config().Uploads, nil
	})
	route("GET /api/upload-status/{id}", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.UploadStatus(ctx(r), r.PathValue("id"))
	})

	// review
	route("GET /api/policy", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.Policy(ctx(r), qInt(r, "build"))
	})
	route("POST /api/submit", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in engine.SubmitRequest
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.Submit(ctx(r), in)
	})
	route("GET /api/status", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		if v := qInt(r, "version"); v > 0 {
			return e.VersionStatus(ctx(r), v)
		}
		app := r.URL.Query().Get("app")
		if app == "" {
			return nil, bad("give ?version= or ?app=")
		}
		a, v, err := e.AppStatus(ctx(r), app)
		return map[string]interface{}{"app": a, "versions": v}, err
	})
	route("POST /api/push", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Dir, Submit, Code string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.Push(ctx(r), in.Dir, in.Submit, in.Code)
	})

	// test hours
	route("POST /api/tests/start", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			BuildID int64  `json:"buildId"`
			AppID   string `json:"appId"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		o, err := e.StartTest(ctx(r), in.BuildID, in.AppID, "")
		if err != nil {
			return nil, err
		}
		id := "t_" + randHex(6)
		s.mu.Lock()
		s.tests[id] = o
		s.mu.Unlock()
		return map[string]interface{}{"id": id, "session": o}, nil
	})
	route("POST /api/tests/end", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			ID      string `json:"id"`
			Crashed bool   `json:"crashed"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		s.mu.Lock()
		o, ok := s.tests[in.ID]
		delete(s.tests, in.ID)
		s.mu.Unlock()
		if !ok {
			return nil, &apiErr{404, "not_found", "no such running test session"}
		}
		return e.EndTest(context.WithoutCancel(ctx(r)), o, 0, in.Crashed)
	})
	route("GET /api/tests/open", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := map[string]*engine.OpenTest{}
		for k, v := range s.tests {
			out[k] = v
		}
		return out, nil
	})
	route("GET /api/tests/progress", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.TestProgress(ctx(r), qInt(r, "build"))
	})
	route("POST /api/tests/sync", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.SyncSessions(ctx(r))
	})
	route("GET /api/tests/records", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.Records(qInt(r, "build"))
	})
	route("GET /api/upload-device", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.UploadDeviceInfo(ctx(r))
	})
	route("POST /api/upload-device/register", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name, Code string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.RegisterDevice(ctx(r), in.Name, in.Code)
	})
	route("GET /api/testers", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.Testers(ctx(r), r.URL.Query().Get("app"))
	})
	route("POST /api/testers/invite", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ App, Email string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.InviteTester(ctx(r), in.App, in.Email)
	})
	route("POST /api/testers/release", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			App   string `json:"app"`
			Build int64  `json:"build"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.ReleaseToTesters(ctx(r), in.Build, in.App)
	})
	route("GET /api/tester/invites", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		l, n, err := e.MyInvites(ctx(r))
		return map[string]interface{}{"invites": l, "notice": n}, err
	})
	route("POST /api/tester/answer", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			ID     int64  `json:"id"`
			Accept bool   `json:"accept"`
			Code   string `json:"code"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.AnswerInvite(ctx(r), in.ID, in.Accept, in.Code)
	})
	route("GET /api/tester/apps", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.TesterApps(ctx(r))
	})
	route("POST /api/tester/download", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			App  int64  `json:"app"`
			Code string `json:"code"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		p, b, err := e.DownloadTesterBuild(ctx(r), in.App, in.Code, "")
		return map[string]interface{}{"path": p, "build": b}, err
	})
	route("GET /api/device", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		id, err := e.DeviceID()
		return map[string]string{"deviceId": id}, err
	})

	// listing / Quick Post
	route("POST /api/listing/validate", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in engine.ListingDraft
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return map[string]interface{}{"problems": engine.ValidateListing(in)}, nil
	})
	route("POST /api/listing/template", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name, Genre string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return engine.Template(in.Name, in.Genre), nil
	})
	route("POST /api/listing/generate", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			AI    engine.AIConfig     `json:"ai"`
			Facts string              `json:"facts"`
			Base  engine.ListingDraft `json:"base"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		id, err := e.Identity(ctx(r))
		if err != nil {
			return nil, err
		}
		return e.GenerateListing(ctx(r), id.QuickPost, in.AI, in.Facts, in.Base)
	})
	route("POST /api/listing/push", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			AppID   string              `json:"appId"`
			Listing engine.ListingDraft `json:"listing"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		a, err := e.EnsureApp(ctx(r), in.AppID, in.Listing.Name)
		if err != nil {
			return nil, err
		}
		return e.PushListing(ctx(r), a.ID, in.Listing)
	})

	// connections
	route("GET /api/connections", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		return e.Connections(ctx(r)), nil
	})
	route("POST /api/connect/redx/begin", scopeExt, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Host, Pin string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.BeginRedX(in.Host, in.Pin, "http://"+s.Addr+"/redx-callback")
	})
	route("POST /api/connect/redx/finish", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Code, State string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.FinishRedX(ctx(r), in.Code, in.State)
	})
	route("POST /api/connect/redx/key", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Host, DB, Key string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		c, err := e.ConnectRedXKey(ctx(r), in.Host, in.DB, in.Key)
		secrets.Wipe([]byte(in.Key))
		return c, err
	})
	route("POST /api/connect/gendragoon", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Base, Grant string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.ConnectGendragoon(ctx(r), in.Base, in.Grant)
	})
	route("POST /api/disconnect", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Service string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		msg, err := e.DisconnectCtx(ctx(r), in.Service)
		return map[string]interface{}{"ok": err == nil, "detail": msg}, err
	})

	// secrets: metadata only, values are write-only
	route("GET /api/secrets", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		l, err := e.Secrets.List()
		out := l[:0]
		for _, x := range l { // Accounts, Secrets & Variables items have their own page
			if !strings.HasPrefix(x.Name, "asv.") {
				out = append(out, x)
			}
		}
		return map[string]interface{}{"backend": e.Secrets.Backend(), "secrets": out}, err
	})
	route("POST /api/secrets/set", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name, Value, Category, Note string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if strings.HasPrefix(in.Name, "asv.") {
			return nil, bad("names starting with asv. belong to the Accounts, Secrets & Variables page")
		}
		v := []byte(in.Value)
		err := e.Secrets.Set(in.Name, v, secrets.SetOptions{Category: in.Category, Note: in.Note})
		secrets.Wipe(v)
		return map[string]interface{}{"ok": err == nil, "name": in.Name, "length": len(in.Value)}, err
	})
	route("POST /api/secrets/delete", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Name string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if strings.HasPrefix(in.Name, "asv.") {
			return nil, bad("manage this on the Accounts, Secrets & Variables page")
		}
		return map[string]bool{"ok": true}, e.Secrets.Delete(in.Name)
	})
}

func (s *Server) jobView(j *Job) map[string]interface{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	return map[string]interface{}{"id": j.ID, "file": j.Path, "sent": j.Sent, "total": j.Total, "state": j.State, "error": j.Error, "build": j.Build}
}

// hRedXCallback finishes a RedX connect that the console sent back to this computer. The state in the
// URL must match an open request (it is single use), so a stray link cannot connect anything.
func (s *Server) hRedXCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	q := r.URL.Query()
	msg := "RedX is connected. You can close this tab."
	if c, err := s.E.FinishRedX(r.Context(), q.Get("code"), q.Get("state")); err != nil {
		w.WriteHeader(400)
		msg = "RedX connect failed: " + err.Error()
	} else {
		msg = fmt.Sprintf("RedX workspace %s is connected to QuickLaunch. You can close this tab.", c.Workspace)
	}
	fmt.Fprintf(w, `<!doctype html><meta charset=utf-8><title>QuickLaunch</title><body style="background:#0b0b14;color:#e8e6ff;font:16px system-ui;padding:3rem"><h1 style="color:#8b7bff">QuickLaunch</h1><p>%s</p>`, html.EscapeString(msg))
}
