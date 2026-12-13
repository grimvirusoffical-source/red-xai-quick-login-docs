package launcher

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"rottenapple/connect"
)

// ConnectEnv builds the connect.Env pieces that depend on the library and the store this window uses.
// Callers fill in Dir, Secrets, Open and Install as they can.
func (u *UIServer) ConnectEnv(env connect.Env) connect.Env {
	env.Installed = func(s connect.Service) bool {
		if _, err := u.L.Get(s.AppID); err == nil {
			return true
		}
		return connect.SystemInstalled(s)
	}
	env.GitHubURL = func(s connect.Service) string { return s.GitHub }
	env.StoreInstallLink = func(s connect.Service) string {
		u.mu.Lock()
		st := u.store
		u.mu.Unlock()
		if st == "" || !ValidStoreOrigin(st) {
			return ""
		}
		return "rottenapple://install?app=" + s.AppID + "&store=" + url.QueryEscape(st)
	}
	return env
}

type connectView struct {
	connect.Service
	Installed  bool                `json:"installed"`
	Connection *connect.Connection `json:"connection,omitempty"`
}

func (u *UIServer) connectRoutes(api func(string, string, func(http.ResponseWriter, *http.Request) (interface{}, error))) {
	api("GET", "/api/connect", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		conns, err := u.Connect.Connections()
		if err != nil {
			return nil, err
		}
		pend, err := u.Connect.Pending()
		if err != nil {
			return nil, err
		}
		var vs []connectView
		for _, s := range connect.Ordered() {
			v := connectView{Service: s}
			if _, err := u.L.Get(s.AppID); err == nil || connect.SystemInstalled(s) {
				v.Installed = true
			}
			if c, ok := conns[s.ID]; ok {
				c := c
				v.Connection = &c
			}
			vs = append(vs, v)
		}
		return map[string]interface{}{"services": vs, "pending": pend}, nil
	})
	type beginIn struct {
		Service, Request, Host, Pin, Invite string
	}
	api("POST", "/api/connect/begin", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in beginIn
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.Connect.Begin(in.Service, in.Request, in.Host, in.Pin, in.Invite)
	})
	// link takes a rottenapple://connect or ...-callback link the operating system handed over.
	api("POST", "/api/connect/app", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ App, Host, Pin, Request string }
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.BeginAppLink(in.App, in.Host, in.Pin, in.Request)
	})
	api("POST", "/api/connect/link", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Link string }
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.HandleConnectLink(r.Context(), in.Link)
	})
	api("POST", "/api/connect/consent", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct {
			ID  string
			Yes bool
		}
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.Connect.Consent(in.ID, in.Yes)
	})
	api("POST", "/api/connect/continue", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ ID string }
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.Connect.Continue(r.Context(), in.ID)
	})
	api("POST", "/api/connect/paste", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ ID, Text string }
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.Connect.Paste(r.Context(), in.ID, in.Text)
	})
	api("POST", "/api/connect/cancel", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ ID string }
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		return u.Connect.Cancel(in.ID)
	})
	api("POST", "/api/connect/disconnect", func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Service string }
		if err := decodeBody(r, &in); err != nil {
			return nil, err
		}
		msg, err := u.Connect.Disconnect(in.Service)
		return map[string]string{"message": msg}, err
	})
}

// ConnectLinkResult is what a connect or callback link produces.
type ConnectLinkResult struct {
	Request    *connect.Request    `json:"request,omitempty"`
	Connection *connect.Connection `json:"connection,omitempty"`
}

// HandleConnectLink is the one entry for rottenapple://connect and the service callbacks. A connect
// link only creates (or resumes) a request and shows the person the consent screen: it never opens
// anything by itself. A callback is accepted only for a request this launcher made and is still
// waiting for it.
func (u *UIServer) HandleConnectLink(ctx context.Context, link string) (*ConnectLinkResult, error) {
	d, err := ParseDeepLink(link)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch d.Action {
	case "connect":
		r, err := u.Connect.Begin(d.Service, d.Request, d.Host, d.Pin, d.Invite)
		if err != nil {
			return nil, err
		}
		return &ConnectLinkResult{Request: r}, nil
	case "callback":
		c, err := u.Connect.HandleCallback(ctx, d.Service, d.Code, d.State, d.Host, d.Pin)
		if err != nil {
			return nil, err
		}
		return &ConnectLinkResult{Connection: c}, nil
	}
	return nil, errors.New("not a connect link")
}
