package service

import (
	"net"
	"net/http"
	"regexp"
	"strconv"

	"quicklaunch/internal/engine"
)

var (
	sessionRe = regexp.MustCompile(`^cs_(test|live)_[A-Za-z0-9]{1,200}$`)
	idemRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{8,80}$`)
)

// billingRoutes: the themed checkout page (web/checkout.html) talks only to these; the store does the rest.
func (s *Server) billingRoutes(route func(string, scope, handler)) {
	e := s.E
	route("GET /api/billing/offers", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		cfg, err := e.BillingOffers(r.Context())
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"publishableKey": cfg["publishableKey"], "enabled": cfg["enabled"], "items": engine.OffersFrom(cfg), "quickPost": engine.PickOffers(cfg, engine.QuickPostPlans)}, nil
	})
	route("POST /api/billing/checkout", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		var in struct{ Item, IdempotencyKey string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		ok := false
		for _, k := range engine.QuickLaunchOffers {
			ok = ok || k == in.Item
		}
		if !ok {
			return nil, bad("QuickLaunch sells %v", engine.QuickLaunchOffers)
		}
		if !idemRe.MatchString(in.IdempotencyKey) {
			return nil, bad("idempotencyKey must be 8-80 letters, digits, . _ -")
		}
		// belt and braces (QA): ask the store what is on sale now and refuse anything else
		cfg, err := e.BillingOffers(r.Context())
		if err != nil {
			return nil, err
		}
		if !engine.OnSale(cfg, in.Item) {
			return nil, bad("%s is not on sale right now", in.Item)
		}
		_, p, _ := net.SplitHostPort(s.Addr)
		port, _ := strconv.Atoi(p)
		return e.BillingCheckout(r.Context(), in.Item, in.IdempotencyKey, port)
	})
	route("GET /api/billing/status", scopeUI, func(w http.ResponseWriter, r *http.Request) (interface{}, error) {
		sid := r.URL.Query().Get("session")
		if !sessionRe.MatchString(sid) {
			return nil, bad("bad session id")
		}
		return e.BillingStatus(r.Context(), sid)
	})
}
