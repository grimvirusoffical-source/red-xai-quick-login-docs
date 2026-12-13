package accounts

import (
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
)

// Kinds (docs/SCHEMA.md).
const (
	kindAccount      = "account"
	kindUsername     = "username"
	kindEmail        = "email"
	kindBlockedEmail = "blocked_email"
	kindTosAccept    = "tos_acceptance"
	kindTosGrant     = "tos_grant"
	kindSession      = "session"
	kindSessionIdx   = "session_index"
	kindChallenge    = "challenge"
	kindEmailToken   = "email_token"
	kindApp          = "app"
	kindAuthCode     = "auth_code"
	kindRefresh      = "refresh_token"
	kindRefreshIdx   = "refresh_index"
	kindAudit        = "audit"
	kindEvent        = "event"
	kindCounter      = "counter"
	kindSigningKey   = "signing_key"
)

// AccountsApp is the client id of the hosted account pages.
const AccountsApp = "accounts"

// Roles.
const (
	RoleUser      = "user"
	RoleDeveloper = "developer"
)

// Account statuses.
const (
	StatusActive = "active"
	StatusBanned = "banned"
)

// 2FA methods and states.
const (
	TwoFANone       = "none"
	TwoFAPhone      = "phone"
	TwoFAApp        = "app"
	TwoFARedXAIAuth = "redxai_auth" // "Coming soon": shown, refused
	StateOff        = "off"
	StatePending    = "pending"
	StateActive     = "active"
)

// Pending steps on a session.
const (
	PendingTos      = "tos"
	Pending2FASetup = "2fa_setup"
)

// Account is one Red-XAI Account.
type Account struct {
	ID                string   `json:"key"`
	Username          string   `json:"username"`
	UsernameFolded    string   `json:"usernameFolded"`
	Email             string   `json:"email"`
	EmailFolded       string   `json:"emailFolded"`
	EmailCanonical    string   `json:"emailCanonical"`
	EmailVerified     bool     `json:"emailVerified"`
	PassHash          string   `json:"passHash"`
	PasswordChangedMs int64    `json:"passwordChangedMs"`
	DOB               string   `json:"dob"`
	Roles             []string `json:"roles"`
	Status            string   `json:"status"`
	BannedUntilMs     int64    `json:"bannedUntilMs"`
	BanReason         string   `json:"banReason"`
	TwoFactor         string   `json:"twoFactor"`
	TwoFactorState    string   `json:"twoFactorState"`
	TotpSecretEnc     string   `json:"totpSecretEnc"`
	TotpLastStep      int64    `json:"totpLastStep"`
	PhoneEnc          string   `json:"phoneEnc"`
	PhoneMasked       string   `json:"phoneMasked"`
	SMSCodeHash       string   `json:"smsCodeHash"`
	SMSCodeExpMs      int64    `json:"smsCodeExpMs"`
	SMSAttempts       int      `json:"smsAttempts"`
	No2FAAckMs        int64    `json:"no2faAckMs"`
	AdultVerified     bool     `json:"adultVerified"`
	AdultVerifiedMs   int64    `json:"adultVerifiedMs"`
	AdultVerifiedRef  string   `json:"adultVerifiedRef"`
	TosVersion        string   `json:"tosVersion"`
	TosAcceptedMs     int64    `json:"tosAcceptedMs"`
	TosApp            string   `json:"tosApp"`
	AppTos            []string `json:"appTos"` // "app=version" per app whose own terms were accepted
	ImportedFrom      string   `json:"importedFrom"`
	SignupApp         string   `json:"signupApp"`
	FalseInfoWarnedMs int64    `json:"falseInfoWarnedMs"`
	FailedLogins      int      `json:"failedLogins"`
	LockedUntilMs     int64    `json:"lockedUntilMs"`
	CreatedMs         int64    `json:"createdMs"`
	UpdatedMs         int64    `json:"updatedMs"`
}

// HasRole reports a stored role.
func (a *Account) HasRole(r string) bool { return contains(a.Roles, r) }

// Age is computed from the DOB now; it is never stored.
func (a *Account) Age(now time.Time) int { return rules.AgeFromISO(a.DOB, now) }

type indexRec struct {
	Key     string `json:"key"`
	Account string `json:"account"`
}

type blockedEmail struct {
	Key       string `json:"key"`
	Reason    string `json:"reason"`
	UntilMs   int64  `json:"untilMs"`
	CreatedMs int64  `json:"createdMs"`
}

// TosAcceptance is one row of the acceptance history.
type TosAcceptance struct {
	Key        string `json:"key"`
	Account    string `json:"account"`
	Version    string `json:"version"`
	AppVersion string `json:"appVersion"`
	App        string `json:"app"`
	AcceptedMs int64  `json:"acceptedMs"`
	IPHash     string `json:"ipHash"`
}

type tosGrant struct {
	Key        string `json:"key"`
	Stage      string `json:"stage"`
	Version    string `json:"version"`
	AppVersion string `json:"appVersion"`
	App        string `json:"app"`
	CreatedMs  int64  `json:"createdMs"`
	ReadMs     int64  `json:"readMs"`
	AgreedMs   int64  `json:"agreedMs"`
	ExpiresMs  int64  `json:"expiresMs"`
	Used       bool   `json:"used"`
}

// Session is a signed-in browser or app.
type Session struct {
	Key        string   `json:"key"`
	ID         string   `json:"id"` // public id (for listing/revoking), not the token
	Account    string   `json:"account"`
	App        string   `json:"app"`
	CreatedMs  int64    `json:"createdMs"`
	LastSeenMs int64    `json:"lastSeenMs"`
	ExpiresMs  int64    `json:"expiresMs"`
	// IdleMs is 0 for historical/default sessions, >0 for a selected idle
	// window, and -1 for an until-revoked session.
	IdleMs     int64    `json:"idleMs,omitempty"`
	Remember   string   `json:"remember,omitempty"`
	IPHash     string   `json:"ipHash"`
	UserAgent  string   `json:"userAgent"`
	Pending    []string `json:"pending"`
	AMR        []string `json:"amr"`
	Exchanged  bool     `json:"exchanged"` // already traded for OIDC tokens (session grant)
}

// Full reports whether nothing is pending.
func (s *Session) Full() bool { return len(s.Pending) == 0 }

type listIdx struct {
	Key   string   `json:"key"`
	Items []string `json:"items"`
}

type challenge struct {
	Key       string `json:"key"`
	Account   string `json:"account"`
	App       string `json:"app"`
	Method    string `json:"method"`
	CodeHash  string `json:"codeHash"`
	Attempts  int    `json:"attempts"`
	ExpiresMs int64  `json:"expiresMs"`
	IPHash    string `json:"ipHash"`
	UserAgent string `json:"userAgent"`
	Remember   string `json:"remember,omitempty"`
	CustomDays int    `json:"customDays,omitempty"`
}

type emailToken struct {
	Key       string `json:"key"`
	Account   string `json:"account"`
	Purpose   string `json:"purpose"`
	Email     string `json:"email"`
	CreatedMs int64  `json:"createdMs"`
	ExpiresMs int64  `json:"expiresMs"`
	Used      bool   `json:"used"`
}

// App is a registered OAuth client (one per Red-XAI app).
type App struct {
	ID           string   `json:"key"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirectUris"`
	SecretHash   string   `json:"secretHash"`
	Public       bool     `json:"public"`
	FirstParty   bool     `json:"firstParty"`
	MinAge       int      `json:"minAge"`
	TosVersion   string   `json:"tosVersion"` // the app's own terms (optional), shown with the central terms
	TosTitle     string   `json:"tosTitle"`
	TosText      string   `json:"tosText"`
	CreatedMs    int64    `json:"createdMs"`
}

// AppTosVersion is the version of app's own terms the account accepted ("" if none).
func (a *Account) AppTosVersion(app string) string {
	for _, x := range a.AppTos {
		if k, v, ok := cut(x, "="); ok && k == app {
			return v
		}
	}
	return ""
}

func (a *Account) setAppTos(app, v string) {
	out := []string{}
	for _, x := range a.AppTos {
		if k, _, _ := cut(x, "="); k != app {
			out = append(out, x)
		}
	}
	a.AppTos = append(out, app+"="+v)
}

func cut(s, sep string) (string, string, bool) {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):], true
		}
	}
	return s, "", false
}

// Me is what an account sees about itself (never the DOB, hashes or secrets).
type Me struct {
	ID             string   `json:"id"`
	Username       string   `json:"username"`
	Email          string   `json:"email"`
	EmailVerified  bool     `json:"emailVerified"`
	Age            int      `json:"age"`
	AgeBand        string   `json:"ageBand"`
	AdultVerified  bool     `json:"adultVerified"`
	Roles          []string `json:"roles"`
	TwoFactor      string   `json:"twoFactor"`
	TwoFactorState string   `json:"twoFactorState"`
	PhoneMasked    string   `json:"phoneMasked,omitempty"`
	TosVersion     string   `json:"tosVersion"`
	AppTos         []string `json:"appTos"`
	TosCurrent     bool     `json:"tosCurrent"`
	TosAcceptedMs  int64    `json:"tosAcceptedMs"`
	CreatedMs      int64    `json:"createdMs"`
	Owner          bool     `json:"owner"`
	Pending        []string `json:"pending"`
}

// MeOf builds the self view. sess may be nil.
func (s *Service) MeOf(a *Account, sess *Session) Me {
	age := a.Age(s.now())
	m := Me{ID: a.ID, Username: a.Username, Email: a.Email, EmailVerified: a.EmailVerified, Age: age, AgeBand: rules.Band(age),
		AdultVerified: a.AdultVerified && age >= rules.AdultAge, Roles: a.Roles, TwoFactor: a.TwoFactor, TwoFactorState: a.TwoFactorState,
		PhoneMasked: a.PhoneMasked, TosVersion: a.TosVersion, TosCurrent: a.TosVersion == s.cfg.Terms.Version, TosAcceptedMs: a.TosAcceptedMs,
		CreatedMs: a.CreatedMs, Pending: []string{}, AppTos: a.AppTos}
	if m.AppTos == nil {
		m.AppTos = []string{}
	}
	if sess != nil {
		m.Pending = sess.Pending
		m.Owner = s.IsOwner(a, sess)
	}
	if m.Roles == nil {
		m.Roles = []string{}
	}
	return m
}
