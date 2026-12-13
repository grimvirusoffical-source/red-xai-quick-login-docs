package racore

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"rottenapple/legal"
)

// Terms of Service handling. The texts live in the `legal` package and are served as they are. What is
// recorded per account is the version of the store Terms accepted (a hash of the exact text) and when.
// Whenever the text changes, the version changes, and every account that accepted an older version has to
// accept the new one before it can use the signed-in parts of the store.

// TermsAcceptance is one entry in the append-only history of acceptances.
type TermsAcceptance struct {
	ID      int64  `rx:",id"`
	Account int64  `rx:"Account"`
	Doc     string `rx:"Doc"`
	Version string `rx:"Version"`
	Ms      int64  `rx:"Ms"`
	IPHash  string `rx:"IPHash"`
}

func (s *Service) legalDocs() []legal.Doc {
	s.legalMu.RLock()
	defer s.legalMu.RUnlock()
	if len(s.legalOverride) > 0 {
		return s.legalOverride
	}
	if len(s.cfg.LegalDocs) > 0 {
		return s.cfg.LegalDocs
	}
	return legal.All()
}

// SetLegalDocs replaces the texts while the service runs (tests; a future reload).
func (s *Service) SetLegalDocs(d []legal.Doc) {
	s.legalMu.Lock()
	s.legalOverride = d
	s.legalMu.Unlock()
}

// CurrentTerms is the store's own Terms (the document every account must accept).
func (s *Service) CurrentTerms() legal.Doc {
	for _, d := range s.legalDocs() {
		if d.Required {
			return d
		}
	}
	return legal.Doc{ID: "none"}
}

// termsOwed reports whether the account has to accept the current Terms.
func (s *Service) termsOwed(a *Account) bool {
	cur := s.CurrentTerms()
	return cur.Version != "" && a.TosVersion != cur.Version
}

// termsExempt lists the signed-in routes that stay open to an account that owes acceptance: reading and
// accepting the Terms, and an account's own rights over its data (age, consent, deletion).
func termsExempt(path string) bool {
	return strings.HasPrefix(path, "/v1/legal") || strings.HasPrefix(path, "/v1/account/")
}

// recordTerms records that the account accepted a version of the store Terms.
func (s *Service) recordTerms(ctx context.Context, id int64, version, ip string) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	now := s.nowMs()
	a.TosVersion, a.TosAcceptedMs = version, now
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return nil, err
	}
	return a, s.logTermsLocked(ctx, a.ID, s.CurrentTerms().ID, version, ip, now)
}

func (s *Service) logTermsLocked(ctx context.Context, acct int64, doc, version, ip string, now int64) error {
	aid, err := s.nextID(ctx, fAccounts, "tos")
	if err != nil {
		return err
	}
	h := ""
	if ip != "" {
		h = s.HashIP(ip)
	}
	return s.put(ctx, fAccounts, "TermsAcceptance", aid, &TermsAcceptance{ID: aid, Account: acct, Doc: doc, Version: version, Ms: now, IPHash: h}, nil)
}

// AcceptTerms records an acceptance of a document by a signed-in account. For the store's own Terms the
// version must be the current one (accepting an old text proves nothing). For an app's Terms (RedX,
// Gendragoon) it is recorded in the history only.
func (s *Service) AcceptTerms(ctx context.Context, a *Account, doc, version, ip string) (*Account, error) {
	var d *legal.Doc
	for _, x := range s.legalDocs() {
		if x.ID == doc {
			x := x
			d = &x
		}
	}
	if d == nil {
		return nil, errNotFound
	}
	if version != d.Version {
		return nil, aerr(409, "tos_changed", "that is not the current text; reload and read it first")
	}
	if d.Required {
		return s.recordTerms(ctx, a.ID, version, ip)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return a, s.logTermsLocked(ctx, a.ID, d.ID, version, ip, s.nowMs())
}

// TermsHistory lists an account's acceptances, oldest first.
func (s *Service) TermsHistory(ctx context.Context, acct int64) ([]TermsAcceptance, error) {
	s.mu.Lock()
	recs, err := s.st.List(ctx, fAccounts, "TermsAcceptance")
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var out []TermsAcceptance
	for _, r := range recs {
		var t TermsAcceptance
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		if t.Account == acct {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Service) legalRoutes(pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	pub("GET /v1/legal", func(w http.ResponseWriter, r *http.Request) error {
		docs := s.legalDocs()
		out := make([]legal.Doc, len(docs))
		for i, d := range docs {
			d.Markdown = ""
			out[i] = d
		}
		writeJSON(w, 200, map[string]interface{}{"docs": out, "support": SupportEmail, "discord": DiscordURL})
		return nil
	})
	pub("GET /v1/legal/{id}", func(w http.ResponseWriter, r *http.Request) error {
		for _, d := range s.legalDocs() {
			if d.ID == r.PathValue("id") {
				writeJSON(w, 200, map[string]interface{}{"doc": d, "support": SupportEmail, "discord": DiscordURL})
				return nil
			}
		}
		return errNotFound
	})
	ses("POST /v1/legal/accept", false, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Doc     string `json:"doc"`
			Version string `json:"version"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.Doc == "" {
			in.Doc = s.CurrentTerms().ID
		}
		_, a := sessOf(r)
		na, err := s.AcceptTerms(r.Context(), a, in.Doc, in.Version, s.clientIP(r))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"account": viewAccount(na), "terms": map[string]interface{}{"current": s.CurrentTerms().Version, "accepted": na.TosVersion, "required": s.termsOwed(na)}})
		return nil
	})
	ses("GET /v1/legal-history", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		h, err := s.TermsHistory(r.Context(), a.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"history": h})
		return nil
	})
}
