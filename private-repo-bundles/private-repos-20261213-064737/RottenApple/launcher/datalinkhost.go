package launcher

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"rottenapple/connect"
	"rottenapple/datalink"
)

// The launcher's half of an app's data link (docs/CONNECT.md, joint design 6.3 and 6.4 option A).

// DataNeededError is the launch gate's refusal: the app requires RedX and cannot start yet.
type DataNeededError struct{ Check datalink.Check }

func (e *DataNeededError) Error() string { return e.Check.Message }

// appLink returns the app's data link and its key, if there is one.
func appLink(m *connect.Manager, appID string) (*connect.Connection, string, bool) {
	if m == nil {
		return nil, "", false
	}
	c, ok := m.AppConnection("redx", appID)
	if !ok {
		return nil, "", false
	}
	k, err := m.AppKey("redx", appID)
	if err != nil || k == "" {
		return nil, "", false
	}
	return c, k, true
}

// DataGate is the launch-time check: an app whose verified manifest requires RedX starts only with a
// live link to a RedX that answers and is new enough. Apps that declare no database are not affected.
func DataGate(ctx context.Context, m *connect.Manager, client *http.Client, in *Installed) datalink.Check {
	n := datalink.NeedsOf(in.Data)
	if !n.RedX {
		return datalink.Check{OK: true}
	}
	c, _, ok := appLink(m, in.AppID)
	host := datalink.DefaultHost
	if ok {
		host = c.Host
	}
	return datalink.Gate(ctx, client, n, ok, host)
}

// storeFor builds the data proxy for a running app.
func (h *Host) storeFor(app *Installed) (*datalink.Store, error) {
	n := datalink.NeedsOf(app.Data)
	if !n.RedX {
		return nil, fail(errNotAvail, "this app declares no RedX database")
	}
	c, key, ok := appLink(h.Connect, app.AppID)
	if !ok {
		return nil, fail(errNotAvail, "RedX is not connected for this app; the person connects it in the launcher")
	}
	scope := n.Scope
	if c.Scope == "read" { // never more than RedX granted
		scope = "read"
	}
	return &datalink.Store{Base: c.Host, DB: c.Workspace, Key: key, Scope: scope, File: datalink.FileFor(n.Prefix), Client: h.DataHTTP}, nil
}

func dataErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, datalink.ErrReadOnly):
		return fail(errForbidden, "%s", err.Error())
	case errors.Is(err, datalink.ErrTooLarge), errors.Is(err, datalink.ErrBadKey), errors.Is(err, datalink.ErrQueryRefused), errors.Is(err, datalink.ErrCollision):
		return fail(errParams, "%s", err.Error())
	case errors.Is(err, datalink.ErrUnavailable):
		return fail(errNotAvail, "unavailable: %s", err.Error())
	}
	var re *rpcErr
	if errors.As(err, &re) {
		return err
	}
	return fail(errNotAvail, "%s", err.Error())
}

// dataCall runs one data.* method for a running app.
func (h *Host) dataCall(ctx context.Context, app *Installed, method string, raw []byte) (interface{}, error) {
	if method == "data.storageBind" {
		return nil, fail(errNotAvail, "binding storage happens in RedX (Gendragoon or custom); the launcher does not carry it yet")
	}
	st, err := h.storeFor(app)
	if method == "data.info" {
		n := datalink.NeedsOf(app.Data)
		out := map[string]interface{}{"linked": err == nil, "needs": n}
		if err == nil {
			out["workspace"], out["scope"], out["file"] = st.DB, st.Scope, st.File+".red-xai.db"
			if hh, perr := datalink.Probe(ctx, h.DataHTTP, st.Base); perr == nil {
				out["redx"] = hh.Version
			} else {
				out["redx"] = "unavailable"
			}
		}
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var p struct {
		Key    string                 `json:"key"`
		Value  string                 `json:"value"`
		Q      string                 `json:"q"`
		Params map[string]interface{} `json:"params"`
	}
	if e := param(raw, &p); e != nil {
		return nil, e
	}
	switch method {
	case "data.get":
		v, found, err := st.Get(ctx, p.Key)
		if err != nil {
			return nil, dataErr(err)
		}
		return map[string]interface{}{"found": found, "value": v}, nil
	case "data.put":
		if err := st.Put(ctx, p.Key, p.Value); err != nil {
			return nil, dataErr(err)
		}
		return map[string]bool{"ok": true}, nil
	case "data.delete":
		if err := st.Delete(ctx, p.Key); err != nil {
			return nil, dataErr(err)
		}
		return map[string]bool{"ok": true}, nil
	case "data.query":
		res, err := st.Query(ctx, p.Q, p.Params)
		if err != nil {
			return nil, dataErr(err)
		}
		return res, nil
	}
	return nil, fail(errNoMethod, "unknown method")
}

// BeginAppLink starts the per-app RedX connect request for an installed app, from its verified manifest.
func (u *UIServer) BeginAppLink(appID, host, pin, resume string) (*connect.Request, error) {
	if u.Connect == nil {
		return nil, errors.New("connections are not set up in this launcher")
	}
	in, err := u.L.Get(appID)
	if err != nil {
		return nil, err
	}
	n := datalink.NeedsOf(in.Data)
	if !n.RedX {
		return nil, fmt.Errorf("%s declares no RedX database", in.Name)
	}
	if n.Mode == "app" {
		return nil, errors.New("this app uses its developer's own RedX; there is nothing to connect on this computer")
	}
	if host == "" {
		host = datalink.DefaultHost
	}
	return u.Connect.BeginApp("redx", connect.AppAsk{AppID: in.AppID, Scope: n.Scope, Prefix: n.Prefix, Engines: n.Engines}, resume, host, pin)
}

// DataCheck is the launch gate's verdict (an alias so callers need not import datalink).
type DataCheck = datalink.Check
