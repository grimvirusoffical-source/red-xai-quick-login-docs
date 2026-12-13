// Package accounts is the Red-XAI Accounts core: one shared account database for every Red-XAI app.
// Every path (hosted page, quick sign-up from an app, OIDC) goes through this package, so every rule is
// enforced in one place.
package accounts

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/didit"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/mail"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// Terms is the current Red-XAI Accounts Terms of Service and Privacy Policy.
type Terms struct {
	Version        string `json:"version"`
	Title          string `json:"title"`
	Text           string `json:"text"`
	PrivacyVersion string `json:"privacyVersion"`
	PrivacyText    string `json:"privacyText"`
}

// Config wires the service.
type Config struct {
	Store    store.Store
	DataKey  *crypto.DataKey
	Argon    crypto.ArgonParams
	Mail     mail.Sender
	SMS      sms.Provider
	Didit    didit.Verifier
	Resolver rules.Resolver // DNS for the email check; nil skips the DNS check (tests only)
	Now      func() time.Time
	// Issuer is the public base URL (links in emails, OIDC issuer).
	Issuer string
	// OwnerEmails come from deploy config (REDXAI_OWNER_EMAILS). Nothing is hard-coded.
	OwnerEmails []string
	Terms       Terms
	Logf        func(string, ...any)
	// Production enables production-only rules (refusing RFC 2606 example email domains). Off in --dev and tests.
	Production bool
}

func (s *Service) emailPolicy() rules.EmailPolicy {
	return rules.EmailPolicy{BlockReservedExamples: s.cfg.Production}
}

// Error is a rule or request error with an HTTP status and a stable code.
type Error = rules.Error

func aerr(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

func ferr(status int, field, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg, Field: field}
}

// Lifetimes and limits.
const (
	SessionLifetime   = 30 * 24 * time.Hour
	SessionIdle       = 7 * 24 * time.Hour
	TosGrantLifetime  = 30 * time.Minute
	ChallengeLifetime = 10 * time.Minute
	VerifyLifetime    = 48 * time.Hour
	ResetLifetime     = 30 * time.Minute
	CodeLifetime      = 60 * time.Second
	RefreshLifetime   = 30 * 24 * time.Hour
	LockoutFailures   = 10
	LockoutWindow     = 15 * time.Minute
	LockoutDuration   = 15 * time.Minute
	MaxCodeAttempts   = 5
)

// Service is the accounts core. One process per database (it serializes its own read-modify-write cycles).
type Service struct {
	cfg Config
	st  store.Store
	mu  sync.Mutex // guards account read-modify-write and index uniqueness
	seq sync.Mutex // guards audit/event counters

	loginIP, loginAcct, signupIP, validateIP, forgotIP, forgotEmail, mailAcct, smsCooldown, smsIP *limiter
}

// New validates the config.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.Argon.MemoryKiB == 0 {
		cfg.Argon = crypto.DefaultArgon
	}
	if cfg.Mail == nil {
		cfg.Mail = mail.LogSender{Logf: cfg.Logf}
	}
	if cfg.SMS == nil {
		cfg.SMS = &sms.Fake{Logf: cfg.Logf}
	}
	if cfg.DataKey == nil {
		panic("accounts: DataKey is required")
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	clock := func() time.Time { return cfg.Now() }
	s := &Service{cfg: cfg, st: cfg.Store,
		loginIP:     newLimiter(clock, 30, 15*time.Minute),
		loginAcct:   newLimiter(clock, LockoutFailures, LockoutWindow),
		signupIP:    newLimiter(clock, 20, time.Hour),
		validateIP:  newLimiter(clock, 240, time.Minute),
		forgotIP:    newLimiter(clock, 10, time.Hour),
		forgotEmail: newLimiter(clock, 3, time.Hour),
		mailAcct:    newLimiter(clock, 5, time.Hour),
		smsCooldown: newLimiter(clock, 1, 30*time.Second),
		smsIP:       newLimiter(clock, 20, time.Hour),
	}
	return s
}

// Config returns the configuration (holds no plain secrets).
func (s *Service) Config() Config { return s.cfg }

func (s *Service) now() time.Time { return s.cfg.Now() }
func (s *Service) nowMs() int64   { return s.cfg.Now().UnixMilli() }

// Terms returns the current terms.
func (s *Service) Terms() Terms { return s.cfg.Terms }

// Init creates the built-in "accounts" app (the hosted account pages) when missing.
func (s *Service) Init(ctx context.Context) error {
	var a App
	ok, err := store.GetAs(ctx, s.st, kindApp, AccountsApp, &a)
	if err != nil || ok {
		return err
	}
	_, err = s.RegisterApp(ctx, "system", App{ID: AccountsApp, Name: "Red-XAI Accounts", Public: true, FirstParty: true,
		MinAge: rules.CentralMinAge, RedirectURIs: []string{s.cfg.Issuer + "/account"}})
	return err
}

func (s *Service) isOwnerEmail(email string) bool {
	f := rules.FoldEmail(email)
	for _, e := range s.cfg.OwnerEmails {
		if rules.FoldEmail(e) == f && f != "" {
			return true
		}
	}
	return false
}

// ParseOwnerEmails splits REDXAI_OWNER_EMAILS.
func ParseOwnerEmails(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func without(l []string, s string) []string {
	out := []string{}
	for _, x := range l {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}
