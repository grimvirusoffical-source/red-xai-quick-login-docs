package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	rconnect "rottenapple/connect"
)

// QuickLaunch connects to RedX, Gendragoon and the store independently: any order works, and
// none needs another first. (Apps packaged by QuickLaunch declare their own RedX/Gendragoon needs in
// the manifest; the launcher connects those per app.)

// ConnectProvider is QuickLaunch's id in RedX's connect registry. RedX does not list it yet, so
// RedX shows "Unverified app (quicklaunch)" and the admin types the id to approve.
const ConnectProvider = "quicklaunch"

type pendingConnect struct {
	Service   string `json:"service"`
	Host      string `json:"host"`
	Pin       string `json:"pin,omitempty"`
	State     string `json:"state"`
	Verifier  string `json:"verifier"`
	Callback  string `json:"callback,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

func randB64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (e *Engine) pending() (map[string]pendingConnect, error) {
	m := map[string]pendingConnect{}
	s, err := e.secret(SecPending)
	if err != nil || s == "" {
		return m, err
	}
	_ = json.Unmarshal([]byte(s), &m)
	now := e.Now().Unix()
	for k, p := range m {
		if now-p.CreatedAt > 30*60 {
			delete(m, k)
		}
	}
	return m, nil
}

func (e *Engine) savePending(m map[string]pendingConnect) error {
	if len(m) == 0 {
		err := e.Secrets.Delete(SecPending)
		if err != nil && !strings.Contains(err.Error(), "no such") {
			return err
		}
		return nil
	}
	b, _ := json.Marshal(m)
	return e.setSecret(SecPending, string(b), "QuickLaunch")
}

// RedXBegin is the start of a RedX connect request.
type RedXBegin struct {
	Link       string `json:"link"`       // redx://connect?…
	ConsoleURL string `json:"consoleUrl"` // https://host/#/connect?… (fragment is never sent to the server)
	State      string `json:"state"`
	Callback   string `json:"callback,omitempty"`
	Note       string `json:"note"`
}

func normHost(h string) (string, error) {
	h = strings.TrimRight(strings.TrimSpace(h), "/")
	u, err := url.Parse(h)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("bad host %q (want https://host:port)", h)
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return "", errors.New("RedX over plain http is only allowed on this computer; use https")
	}
	return h, nil
}

// BeginRedX creates the PKCE request. callback may be "" (code paste only) or a loopback
// http://127.0.0.1:<port>/redx-callback served by QuickLaunch.
func (e *Engine) BeginRedX(host, pin, callback string) (*RedXBegin, error) {
	h, err := normHost(host)
	if err != nil {
		return nil, err
	}
	state, verifier := randB64(24), randB64(48)
	sum := sha256.Sum256([]byte(verifier))
	ch := base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{"v": {"1"}, "provider": {ConnectProvider}, "state": {state}, "pkce_challenge": {ch}, "host": {h}, "name": {"QuickLaunch on " + hostname()}}
	if callback != "" {
		q.Set("callback", callback)
	}
	if pin != "" {
		q.Set("pin", pin)
	}
	m, err := e.pending()
	if err != nil {
		return nil, err
	}
	for k, p := range m { // a newer request supersedes the older one for the same host
		if p.Service == "redx" && p.Host == h {
			delete(m, k)
		}
	}
	m[state] = pendingConnect{Service: "redx", Host: h, Pin: pin, State: state, Verifier: verifier, Callback: callback, CreatedAt: e.Now().Unix()}
	if err := e.savePending(m); err != nil {
		return nil, err
	}
	return &RedXBegin{Link: "redx://connect?" + q.Encode(), ConsoleURL: h + "/#/connect?" + q.Encode(), State: state, Callback: callback,
		Note: "Open the console link on the RedX host, approve QuickLaunch (RedX lists it as an unverified app: type \"quicklaunch\" to confirm), then paste the RX-… code here, or let the callback finish it."}, nil
}

func hostname() string {
	h, _ := os.Hostname()
	if h == "" {
		return runtime.GOOS
	}
	return h
}

// FinishRedX trades the pairing code for a workspace key (POST /v1/connect/exchange).
func (e *Engine) FinishRedX(ctx context.Context, code, state string) (*Connection, error) {
	m, err := e.pending()
	if err != nil {
		return nil, err
	}
	var p *pendingConnect
	if state != "" {
		for k, v := range m {
			if subtle.ConstantTimeCompare([]byte(k), []byte(state)) == 1 && v.Service == "redx" {
				v := v
				p = &v
			}
		}
	} else { // code paste: the only open RedX request
		for _, v := range m {
			if v.Service == "redx" {
				if p != nil {
					return nil, errors.New("more than one RedX request is open; give the state too")
				}
				v := v
				p = &v
			}
		}
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, errors.New("give the code RedX showed (RX-…)")
	}
	if p == nil {
		return nil, errors.New("no open RedX connect request matches (it may have expired after 30 minutes); start again")
	}
	cl := &rconnect.Client{Timeout: 15 * time.Second}
	if e.HTTP != nil && e.HTTP.Transport != nil {
		cl.Transport = e.HTTP.Transport
	}
	out, err := cl.Exchange(ctx, p.Host, p.Pin, rconnect.ExchangeIn{Code: strings.TrimSpace(code), PKCEVerifier: p.Verifier, State: p.State, DeviceLabel: "QuickLaunch on " + hostname()})
	if err != nil {
		var se *rconnect.ServiceError
		if errors.As(err, &se) && se.Status == 404 {
			return nil, errors.New("this RedX has no connect endpoints (RedX 0.4.2 and older); use `quicklaunch connect redx --host H --key -` with a key made in the RedX console")
		}
		return nil, err
	}
	if err := e.setSecret(SecRedXKey, out.Key, "RedX"); err != nil {
		return nil, err
	}
	delete(m, p.State)
	e.savePending(m)
	c := Connection{Host: p.Host, Pin: p.Pin, Workspace: out.Workspace.DB, Method: "connect", KeyID: out.KeyID, Scope: out.Scope, Prefix: out.Prefix,
		DataPath: out.Endpoints["path"], RevokePath: out.Endpoints["revoke"], ConnectedAt: e.nowStr()}
	if v, err := e.redxHealth(ctx, p.Host); err == nil {
		c.Version = v
	}
	// prove the key works on its workspace (a read the least-privilege key is allowed)
	if st, err := e.get(ctx, p.Host+"/v1/db/"+url.PathEscape(c.Workspace)+"/stats", out.Key, nil); err != nil || st != 200 {
		c.Note = fmt.Sprintf("the key was issued but reading the workspace answered HTTP %d", st)
	}
	return &c, e.Update(func(cf *Config) { cf.RedX = c })
}

func isLoopbackHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func (e *Engine) get(ctx context.Context, u, bearer string, out interface{}) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return 0, err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		if bearer != "" {
			return 0, errors.New(strings.ReplaceAll(err.Error(), bearer, "[key]"))
		}
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if out != nil && resp.StatusCode < 300 {
		json.Unmarshal(b, out)
	}
	return resp.StatusCode, nil
}

func (e *Engine) redxHealth(ctx context.Context, host string) (string, error) {
	var h struct{ Status, Version string }
	st, err := e.get(ctx, host+"/healthz", "", &h)
	if err != nil {
		return "", err
	}
	if st != 200 || h.Status != "ok" {
		return "", fmt.Errorf("RedX /healthz answered %d", st)
	}
	return h.Version, nil
}

// ConnectRedXKey saves a key made in the RedX console (works with every RedX version). The key is
// checked by reading the database's stats.
func (e *Engine) ConnectRedXKey(ctx context.Context, host, db, key string) (*Connection, error) {
	h, err := normHost(host)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, errors.New("give the RedX key")
	}
	if db == "" {
		db = "quicklaunch"
	}
	v, err := e.redxHealth(ctx, h)
	if err != nil {
		return nil, fmt.Errorf("cannot reach RedX at %s: %w", h, err)
	}
	st, err := e.get(ctx, h+"/v1/db/"+url.PathEscape(db)+"/stats", key, nil)
	if err != nil {
		return nil, err
	}
	if st == 401 || st == 403 {
		return nil, fmt.Errorf("RedX refused the key for database %s (HTTP %d)", db, st)
	}
	c := Connection{Host: h, Workspace: db, Method: "manual-key", Version: v, ConnectedAt: e.nowStr()}
	if st != 200 {
		c.Note = fmt.Sprintf("the key was accepted; database stats answered HTTP %d (the database may be empty)", st)
	}
	if err := e.setSecret(SecRedXKey, key, "RedX"); err != nil {
		return nil, err
	}
	return &c, e.Update(func(cf *Config) { cf.RedX = c })
}

// ConnectGendragoon redeems a grant made in Gendragoon (POST /provider/v1/connect/redeem). The
// provider API is PROPOSED (Gendragoon branch feature/provider-v1, not deployed); QuickLaunch is
// tested against a fake that follows the plan.
func (e *Engine) ConnectGendragoon(ctx context.Context, base, grant string) (*Connection, error) {
	h, err := normHost(base)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(grant) == "" {
		return nil, errors.New("give the grant from Gendragoon (Settings → Connections → Connect an app)")
	}
	body, _ := json.Marshal(map[string]interface{}{"grant": strings.TrimSpace(grant), "client_instance": map[string]string{"label": "QuickLaunch on " + hostname(), "platform": runtime.GOOS}})
	req, err := http.NewRequestWithContext(ctx, "POST", h+"/provider/v1/connect/redeem", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach Gendragoon: %w", err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == 404 {
		return nil, errors.New("this Gendragoon has no provider API (/provider/v1) yet")
	}
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		var er struct{ Error string }
		json.Unmarshal(rb, &er)
		return nil, fmt.Errorf("Gendragoon refused the grant (HTTP %d %s)", resp.StatusCode, er.Error)
	}
	var out struct {
		Key     string `json:"key"`
		KeyID   string `json:"keyId"`
		Binding struct {
			ID            string `json:"id"`
			WorkspaceName string `json:"workspaceName"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(rb, &out); err != nil || !strings.HasPrefix(out.Key, "gdpk_") {
		return nil, errors.New("Gendragoon's answer did not carry a provider key")
	}
	if err := e.setSecret(SecGDKey, out.Key, "Gendragoon"); err != nil {
		return nil, err
	}
	c := Connection{Host: h, Workspace: out.Binding.WorkspaceName, Method: "grant", KeyID: out.KeyID, ConnectedAt: e.nowStr(),
		Note: "Gendragoon provider API v1 is proposed and not live yet"}
	return &c, e.Update(func(cf *Config) { cf.Gendragoon = c })
}

// LinkState is one connection with a live check.
type LinkState struct {
	Service   string      `json:"service"`
	Connected bool        `json:"connected"`
	Live      string      `json:"live"` // ok | unreachable | refused | not-checked
	Detail    string      `json:"detail,omitempty"`
	Conn      *Connection `json:"connection,omitempty"`
	Mocked    string      `json:"mocked,omitempty"` // what is not real yet
}

// Connections reports the store, RedX and Gendragoon, checking each that is set up.
func (e *Engine) Connections(ctx context.Context) []LinkState {
	cf := e.Config()
	var out []LinkState
	st := LinkState{Service: "store", Live: "not-checked"}
	if cf.Store.URL != "" {
		st.Conn = &Connection{Host: cf.Store.URL}
		if ci, err := e.Context(ctx); err == nil {
			st.Connected, st.Live, st.Detail = true, "ok", fmt.Sprintf("team %s, level %d", ci.TeamName, ci.Level)
		} else {
			st.Live, st.Detail = "refused", err.Error()
		}
	}
	st.Mocked = "the review-kit and test-evidence routes are a QuickLaunch proposal (FAKE in the dev store); test hours, review eligibility and the three review paths are ra-core's own"
	out = append(out, st)
	rx := LinkState{Service: "redx", Live: "not-checked", Mocked: "connect needs RedX 0.4.3+ (tested against RedX main 1844c23); RedX does not list QuickLaunch as a verified provider yet, so the console asks to type \"quicklaunch\"; 0.4.2 and older need a console key"}
	if cf.RedX.Host != "" {
		c := cf.RedX
		rx.Conn, rx.Connected = &c, true
		if v, err := e.redxHealth(ctx, c.Host); err == nil {
			rx.Live, rx.Detail = "ok", "RedX "+v
		} else {
			rx.Live, rx.Detail = "unreachable", err.Error()
		}
	}
	out = append(out, rx)
	gd := LinkState{Service: "gendragoon", Live: "not-checked", Mocked: "Gendragoon /provider/v1 is not deployed; tested against a fake that follows the plan"}
	if cf.Gendragoon.Host != "" {
		c := cf.Gendragoon
		gd.Conn, gd.Connected = &c, true
		key, _ := e.secret(SecGDKey)
		var h struct{ OK bool }
		if code, err := e.get(ctx, c.Host+"/provider/v1/health", key, &h); err == nil && code == 200 && h.OK {
			gd.Live = "ok"
		} else if err != nil {
			gd.Live, gd.Detail = "unreachable", err.Error()
		} else {
			gd.Live, gd.Detail = "refused", fmt.Sprintf("HTTP %d", code)
		}
	}
	out = append(out, gd)
	return out
}

// Disconnect forgets a RedX or Gendragoon link on this computer (revoke it in that app too).
func (e *Engine) Disconnect(service string) error {
	_, err := e.DisconnectCtx(context.Background(), service)
	return err
}

// RevokeRedX asks RedX to revoke the key it issued through the connect flow (POST
// /v1/connect/revoke with the key itself). Keys pasted from the console are not revocable this way.
func (e *Engine) RevokeRedX(ctx context.Context) (string, error) {
	c := e.Config().RedX
	if c.Method != "connect" || c.Host == "" {
		return "", nil
	}
	key, err := e.secret(SecRedXKey)
	if err != nil || key == "" {
		return "", nil
	}
	path := c.RevokePath
	if path == "" {
		path = "/v1/connect/revoke"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Host+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return "", errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
	}
	defer resp.Body.Close()
	var r struct {
		Revoked bool   `json:"revoked"`
		KeyID   string `json:"key_id"`
		Code    string `json:"code"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&r)
	switch {
	case resp.StatusCode == 200 && r.Revoked:
		return "revoked on RedX (key " + r.KeyID + ")", nil
	case resp.StatusCode == 401:
		return "RedX no longer accepts the key (already revoked)", nil
	default:
		return "", fmt.Errorf("RedX did not revoke the key: HTTP %d %s", resp.StatusCode, r.Code)
	}
}

// DisconnectCtx is Disconnect that also revokes a RedX connect key on the host first. If RedX cannot
// be reached the local link is still forgotten and the message says to revoke it in the console.
func (e *Engine) DisconnectCtx(ctx context.Context, service string) (string, error) {
	switch service {
	case "redx":
		msg, err := e.RevokeRedX(ctx)
		if err != nil {
			msg = err.Error() + "; revoke it under Connected apps in the RedX console"
		}
		e.Secrets.Delete(SecRedXKey)
		return msg, e.Update(func(c *Config) { c.RedX = Connection{} })
	}
	return "", e.disconnectOther(service)
}

func (e *Engine) disconnectOther(service string) error {
	switch service {
	case "redx":
		e.Secrets.Delete(SecRedXKey)
		return e.Update(func(c *Config) { c.RedX = Connection{} })
	case "gendragoon":
		e.Secrets.Delete(SecGDKey)
		return e.Update(func(c *Config) { c.Gendragoon = Connection{} })
	case "store":
		return e.Logout()
	}
	return fmt.Errorf("unknown service %q", service)
}
