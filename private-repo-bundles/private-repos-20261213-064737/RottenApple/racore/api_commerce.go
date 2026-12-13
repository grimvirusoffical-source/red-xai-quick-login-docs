package racore

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"rottenapple/rarxai"
	"strconv"
	"strings"
	"time"

	"rottenapple/payments"
)

// HTTP routes for pricing, subscriptions, app sales, ads, staff tools and Music.
//
// Rules that hold for every route here:
//   - anything that spends money, or reads a person's orders or payments, is session-only. A profile
//     token (launcher, scripts) can read the library and entitlements and nothing else; it can never buy;
//   - a payment method is an opaque provider token in the request ("method"); card data never
//     reaches this server;
//   - every purchase carries an idempotency key ("idem"), so a retry never charges twice.

const (
	maxAdUpload    = 26 << 20
	maxTrackUpload = 66 << 20
	maxProofUpload = 6 << 20
)

type payIn struct {
	Method string `json:"method"`
	Idem   string `json:"idem"`
}

func (p payIn) method() payments.Method { return payments.Method(p.Method) }

// readUpload parses a multipart body with one file field and returns the file and the text fields.
func readUpload(w http.ResponseWriter, r *http.Request, field string, max int64) ([]byte, map[string]string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, max+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, nil, aerr(413, "upload_too_large", "the upload is too large")
		}
		return nil, nil, aerr(400, "bad_form", "send a multipart form with the file attached")
	}
	defer r.MultipartForm.RemoveAll()
	f, _, err := r.FormFile(field)
	if err != nil {
		return nil, nil, aerr(400, "file_required", "send the file in the %q field", field)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > max {
		return nil, nil, aerr(413, "upload_too_large", "the file is larger than %d MB", max>>20)
	}
	vals := map[string]string{}
	for k, v := range r.MultipartForm.Value {
		if len(v) > 0 && len(v[0]) <= 4000 {
			vals[k] = v[0]
		}
	}
	return data, vals, nil
}

func (s *Service) commerceRoutes(mux *http.ServeMux, pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	prin := func(pattern, scope string, h apiHandler) { mux.HandleFunc(pattern, s.wrap(s.withPrincipal(scope, h))) }
	opt := func(pattern string, h apiHandler) {
		mux.HandleFunc(pattern, s.wrap(s.withOptionalPrincipal("store.read", h)))
	}

	pub("GET /v1/config", s.hConfig)
	s.purchaseRoutes(ses, prin)
	s.approvedReceiptRoutes(pub)
	pub("GET /v1/token-scopes", s.hTokenScopes)
	prin("GET /v1/dev/builds", "store.builds.read", s.hDevBuilds)
	pub("GET /v1/pricing", s.hPricing)
	ses("PUT /v1/owner/pricing", true, s.hSetPricing)
	ses("GET /v1/owner/discount-apps", true, s.hDiscountApps)
	ses("PUT /v1/owner/discount-apps/{id}", true, s.hSetDiscountApp)

	// account
	prin("GET /v1/me/entitlements", "store.read", s.hEntitlements)
	prin("GET /v1/me/library", "store.read", s.hLibrary)
	ses("GET /v1/me/orders", true, s.hOrders)
	ses("GET /v1/me/subscriptions", true, s.hSubs)
	ses("POST /v1/subscriptions", true, s.hSubscribe)
	ses("POST /v1/subscriptions/{id}/cancel", true, s.hSubCancel)
	ses("POST /v1/subscriptions/{id}/resume", true, s.hSubResume)
	ses("POST /v1/subscriptions/{id}/change", true, s.hSubChange)

	// app sales
	opt("GET /v1/catalog/apps/{id}/quote", s.hQuote)
	ses("GET /v1/catalog/apps/{id}/download", true, s.hDownload)
	ses("POST /v1/catalog/apps/{id}/purchase", true, s.hPurchase)
	ses("POST /v1/catalog/apps/{id}/claim", true, s.hClaim)
	ses("POST /v1/orders/{id}/refund", true, s.hRefund)
	opt("GET /v1/catalog/apps/{id}/products", s.hProducts)
	opt("GET /v1/catalog/apps/{id}/requirements", s.hRequirements)
	prin("GET /v1/dev/apps/{id}/products", "store.read", s.hDevProducts)
	prin("PUT /v1/dev/apps/{id}/products", "store.listings.write", s.hDevProductPut)
	ses("POST /v1/catalog/apps/{id}/products/{key}/purchase", true, s.hProductPurchase)
	ses("POST /v1/catalog/apps/{id}/products/{key}/consume", true, s.hProductConsume)
	ses("POST /v1/catalog/apps/{id}/restore", true, s.hRestore)

	// ads
	pub("GET /v1/ad-templates", s.hAdTemplates)
	pub("GET /v1/ad-templates/{name}", s.hAdTemplate)
	ses("POST /v1/ads", true, s.hAdSubmit)
	ses("GET /v1/ads/mine", true, s.hAdsMine)
	ses("GET /v1/ads/queue", true, s.hAdQueue)
	ses("POST /v1/ads/{id}/decision", true, s.hAdDecide)
	ses("POST /v1/ads/{id}/renew", true, s.hAdRenew)
	ses("POST /v1/ads/{id}/takedown", true, s.hAdTakedown)
	ses("GET /v1/ads/serve", true, s.hAdServe)
	ses("POST /v1/ads/{id}/click", true, s.hAdClick)
	ses("POST /v1/ads/{id}/hide", true, s.hAdHide)
	ses("GET /v1/ads/{id}/report", true, s.hAdReport)
	mux.HandleFunc("GET /v1/ads/{id}/media", s.wrap(s.withOptionalPrincipal("store.read", s.hAdMedia)))

	// staff
	ses("GET /v1/staff/accounts", true, s.hStaffAccounts)
	ses("POST /v1/certs", true, s.hCertRequest)
	s.identityRoutes(ses)
	ses("GET /v1/certs/mine", true, s.hCertMine)
	ses("GET /v1/certs", true, s.hCertQueue)
	ses("POST /v1/certs/{id}/decision", true, s.hCertDecide)

	// music
	s.musicRoutes(mux, pub, ses)
}

// ---- config and pricing

func (s *Service) hConfig(w http.ResponseWriter, r *http.Request) error {
	_, noID := s.cfg.IDVendor.(NoIDVendor)
	prov := s.cfg.Provider.Name()
	_, off := s.cfg.Provider.(payments.Disabled)
	writeJSON(w, 200, map[string]interface{}{
		"payments": map[string]interface{}{"provider": prov, "enabled": !off, "fakeMoney": strings.HasPrefix(prov, "stub"),
			// plans and the paid review are bought on the themed Stripe page (/billing/checkout)
			"stripeCheckout": s.cfg.Stripe != nil && s.cfg.Stripe.PublishableKey != ""},
		"idVerification": map[string]interface{}{"enabled": !noID},
		"testPaymentTokens": func() []string {
			if strings.HasPrefix(prov, "stub") {
				return []string{string(payments.TokOK), string(payments.TokDeclined), string(payments.TokNoFunds), string(payments.TokOutage)}
			}
			return []string{}
		}(),
		"storeURL": s.cfg.PublicURL, "apiURL": s.cfg.APIURL,
		"musicFreeSkipsPerHour": FreeSkipsPerHr, "musicAdEvery": FreeAdEvery, "maxRoomMembers": MaxRoomMembers,
	})
	return nil
}

func (s *Service) hPricing(w http.ResponseWriter, r *http.Request) error {
	pb, err := s.PriceBook(r.Context())
	if err != nil {
		return err
	}
	type planOut struct {
		Key    string   `json:"key"`
		Name   string   `json:"name"`
		Period string   `json:"period"`
		Cents  int64    `json:"cents"`
		Grants []string `json:"grants"`
	}
	plans := []planOut{}
	for _, p := range Plans() {
		plans = append(plans, planOut{p.Key, p.Name, p.Period, pb.Value(p.PriceKey), nz(p.Grants)})
	}
	da, err := s.QualifyingApps(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"book": pb, "plans": plans, "discountApps": da})
	return nil
}

func (s *Service) hSetPricing(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Updates []PriceUpdate `json:"updates"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, a := sessOf(r)
	pb, err := s.SetPrices(r.Context(), a, sess, in.Updates)
	if err != nil {
		return err
	}
	writeJSON(w, 200, pb)
	return nil
}

func (s *Service) hDiscountApps(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	if !a.HasRole(RoleOwner) {
		return errForbidden
	}
	l, err := s.QualifyingApps(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"apps": l})
	return nil
}

func (s *Service) hSetDiscountApp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Tiers []string `json:"tiers"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	d, err := s.SetQualifyingApp(r.Context(), a, id, in.Tiers)
	if err != nil {
		return err
	}
	writeJSON(w, 200, d)
	return nil
}

// ---- account

func (s *Service) hEntitlements(w http.ResponseWriter, r *http.Request) error {
	l, err := s.ActiveEntitlements(r.Context(), princOf(r).acct.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"entitlements": l})
	return nil
}

func (s *Service) hLibrary(w http.ResponseWriter, r *http.Request) error {
	l, err := s.Library(r.Context(), princOf(r).acct)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"apps": l})
	return nil
}

func (s *Service) hOrders(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.Orders(r.Context(), a.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"orders": l})
	return nil
}

func (s *Service) hSubs(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.Subscriptions(r.Context(), a.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"subscriptions": l})
	return nil
}

func (s *Service) hSubscribe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Plan string `json:"plan"`
		payIn
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	sub, err := s.Subscribe(r.Context(), a, in.Plan, in.method(), in.Idem)
	if err != nil {
		return err
	}
	writeJSON(w, 200, sub)
	return nil
}

func (s *Service) hSubCancel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	sub, err := s.CancelSubscription(r.Context(), a, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, sub)
	return nil
}

func (s *Service) hSubResume(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	sub, err := s.ResumeSubscription(r.Context(), a, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, sub)
	return nil
}

func (s *Service) hSubChange(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Plan string `json:"plan"`
		Idem string `json:"idem"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	sub, err := s.ChangePlan(r.Context(), a, id, in.Plan, in.Idem)
	if err != nil {
		return err
	}
	writeJSON(w, 200, sub)
	return nil
}

// ---- app sales

func (s *Service) hQuote(w http.ResponseWriter, r *http.Request) error {
	if err := s.installGate(r); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	q, err := s.QuoteApp(r.Context(), viewerOf(r), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, q)
	return nil
}

func (s *Service) hPurchase(w http.ResponseWriter, r *http.Request) error {
	if err := s.installGate(r); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in payIn
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	o, q, err := s.PurchaseApp(r.Context(), a, id, in.method(), in.Idem)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"order": o, "quote": q})
	return nil
}

func (s *Service) hClaim(w http.ResponseWriter, r *http.Request) error {
	if err := s.installGate(r); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.ClaimFree(r.Context(), a, id); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]bool{"owned": true})
	return nil
}

func (s *Service) hRefund(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	o, err := s.RefundOrder(r.Context(), a, id, in.Reason)
	if err != nil {
		return err
	}
	writeJSON(w, 200, o)
	return nil
}

func (s *Service) hProducts(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.GetCatalogApp(r.Context(), viewerOf(r), id); err != nil {
		return err
	}
	l, err := s.Products(r.Context(), viewerOf(r), id, false)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"products": l})
	return nil
}

func (s *Service) hDevProducts(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.OwnApp(r.Context(), princOf(r).acct, id); err != nil {
		return err
	}
	l, err := s.Products(r.Context(), princOf(r).acct, id, true)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"products": l})
	return nil
}

func (s *Service) hDevProductPut(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in ProductInput
	if err := decode(r, &in); err != nil {
		return err
	}
	p, err := s.SetProduct(r.Context(), princOf(r).acct, id, in)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func (s *Service) hProductPurchase(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in payIn
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	o, err := s.PurchaseProduct(r.Context(), a, id, r.PathValue("key"), in.method(), in.Idem)
	if err != nil {
		return err
	}
	rc, err := s.PurchaseReceiptFor(r.Context(), o)
	if err != nil {
		return err
	}
	writeJSON(w, 200, struct {
		*Order
		Receipt *rarxai.Signed `json:"receipt,omitempty"`
	}{o, rc})
	return nil
}

func (s *Service) hProductConsume(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		N int64 `json:"n"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	left, err := s.ConsumeProduct(r.Context(), a, id, r.PathValue("key"), in.N)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]int64{"left": left})
	return nil
}

func (s *Service) hRestore(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	out, err := s.RestorePurchases(r.Context(), a, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

// ---- ads

func (s *Service) hAdTemplates(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]interface{}{"templates": AdTemplates()})
	return nil
}

// hAdTemplate serves a template as a download, never as a page: SVG can carry script, so it is sent
// as an attachment with a policy that forbids everything.
func (s *Service) hAdTemplate(w http.ResponseWriter, r *http.Request) error {
	name := strings.TrimSuffix(r.PathValue("name"), ".svg")
	svg, ok := AdTemplateSVG(name)
	if !ok {
		return errNotFound
	}
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	h.Set("Content-Disposition", `attachment; filename="`+name+`.svg"`)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=3600")
	io.WriteString(w, svg)
	return nil
}

func (s *Service) hAdSubmit(w http.ResponseWriter, r *http.Request) error {
	data, v, err := readUpload(w, r, "media", maxAdUpload)
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	ad, err := s.SubmitAd(r.Context(), a, AdInput{Placement: v["placement"], Title: v["title"], About: v["about"], Link: v["link"], Media: data,
		Method: payments.Method(v["method"]), Idem: v["idem"]})
	if err != nil {
		return err
	}
	writeJSON(w, 200, ad)
	return nil
}

func (s *Service) hAdsMine(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.OwnAds(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"ads": l})
	return nil
}

func (s *Service) hAdQueue(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.AdQueue(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"ads": l})
	return nil
}

func (s *Service) hAdDecide(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Approve bool   `json:"approve"`
		Reason  string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	ad, err := s.DecideAd(r.Context(), a, id, in.Approve, in.Reason)
	if err != nil {
		return err
	}
	writeJSON(w, 200, ad)
	return nil
}

func (s *Service) hAdRenew(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in payIn
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	ad, err := s.RenewAd(r.Context(), a, id, in.method(), in.Idem)
	if err != nil {
		return err
	}
	writeJSON(w, 200, ad)
	return nil
}

func (s *Service) hAdTakedown(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Reason            string `json:"reason"`
		AdvertiserAtFault bool   `json:"advertiserAtFault"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	ad, err := s.TakedownAd(r.Context(), a, id, in.Reason, in.AdvertiserAtFault)
	if err != nil {
		return err
	}
	writeJSON(w, 200, ad)
	return nil
}

func (s *Service) hAdServe(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	v, err := s.ServeAd(r.Context(), a, r.URL.Query().Get("placement"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"ad": v}) // "ad": null when there is nothing to show
	return nil
}

func (s *Service) hAdClick(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	u, err := s.ClickAd(r.Context(), a, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"url": u})
	return nil
}

func (s *Service) hAdHide(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.HideAd(r.Context(), a, id, in.Reason); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]bool{"hidden": true})
	return nil
}

func (s *Service) hAdReport(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	rep, err := s.Report(r.Context(), a, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, rep)
	return nil
}

func (s *Service) hAdMedia(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rc, ad, err := s.OpenAdMedia(r.Context(), viewerOf(r), id)
	if err != nil {
		return err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, AdVideoMaxBytes+1))
	if err != nil {
		return err
	}
	serveMedia(w, r, ad.MediaMime, b)
	return nil
}

// serveMedia sends user-supplied media: the type comes from our own check of the bytes, sniffing is
// off, and the policy forbids scripts and embedding, so a bad file cannot run as a page.
func serveMedia(w http.ResponseWriter, r *http.Request, mime string, b []byte) {
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b)) // handles Range
}

// ---- staff

func (s *Service) hStaffAccounts(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	l, err := s.Accounts(r.Context(), a, q.Get("q"), q.Get("role"), limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"accounts": l})
	return nil
}

func (s *Service) hCertRequest(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ProfileName string `json:"profileName"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	c, err := s.RequestCert(r.Context(), a, in.ProfileName)
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

func (s *Service) hCertMine(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	c, err := s.MyCert(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

func (s *Service) hCertQueue(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.CertQueue(r.Context(), a, r.URL.Query().Get("all") == "1")
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"requests": l})
	return nil
}

func (s *Service) hCertDecide(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, a := sessOf(r)
	c, err := s.DecideCert(r.Context(), a, sess, id, in.Approve, in.Note)
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

// hTokenScopes lists the permissions each app's profile tokens can carry (the checklist of SPEC §12.4).
func (s *Service) hTokenScopes(w http.ResponseWriter, r *http.Request) error {
	type sc struct {
		Name      string `json:"name"`
		Write     bool   `json:"write"`
		AdminOnly bool   `json:"adminOnly"`
		About     string `json:"about"`
	}
	out := map[string][]sc{}
	for app, m := range ScopeCatalog {
		for _, name := range ScopesFor(app) {
			i := m[name]
			out[app] = append(out[app], sc{name, i.write, i.adminOnly, i.about})
		}
	}
	writeJSON(w, 200, map[string]interface{}{"apps": out})
	return nil
}

// hDevBuilds lists the builds of the caller's team (the key-only /v1/builds route serves the CLI).
func (s *Service) hDevBuilds(w http.ResponseWriter, r *http.Request) error {
	t, err := s.TeamOf(r.Context(), princOf(r).acct.ID)
	if err != nil {
		return err
	}
	l, err := s.ListBuilds(r.Context(), t.ID)
	if err != nil {
		return err
	}
	if l == nil {
		l = []Build{}
	}
	writeJSON(w, 200, map[string]interface{}{"builds": l})
	return nil
}

// hDownload sends the live package. It is session-only (a profile token can never fetch software
// on someone's behalf) and the response is a download, never a page.
func (s *Service) hDownload(w http.ResponseWriter, r *http.Request) error {
	if err := s.installGate(r); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	rc, v, app, err := s.OpenLivePackage(r.Context(), a, id)
	if err != nil {
		return err
	}
	defer rc.Close()
	b, err := s.getBuild(r.Context(), v.Build)
	if err != nil {
		return err
	}
	if err := s.launcherGate(r, b); err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="`+app.AppID+`.rarxai"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-RA-Version", v.Version)
	h.Set("X-RA-Build", strconv.Itoa(v.BuildNum))
	// The review receipt (SPEC §8.2): the launcher installs this package only if the store signed it as
	// approved for exactly this payload root.
	rcpt, err := s.LiveReceipt(r.Context(), v, app)
	if err != nil {
		return err
	}
	if rcpt != nil {
		b, err := json.Marshal(rcpt)
		if err != nil {
			return err
		}
		h.Set("X-RA-Receipt", base64.StdEncoding.EncodeToString(b))
	}
	_, err = io.Copy(w, rc)
	return err
}
