package racore

// RedX files used by ra-core (SPEC §20.1). All business data is in cold `.red-xai.db` files;
// sessions and upload tickets are in a volatile `.red-xai-db-qs` file with TTLs.
const (
	fAccounts = "accounts.red-xai.db"
	fStore    = "store.red-xai.db"
	fBuilds   = "builds.red-xai.db"
	fMod      = "moderation.red-xai.db"
	fSessions = "sessions.red-xai-db-qs"

	packBuilds = "builds"
)

// Roles (SPEC §3.1).
const (
	RoleUser  = "user"
	RoleDev   = "dev"
	RoleAdmin = "admin"
	RoleOwner = "owner"
)

// Account statuses.
const (
	StatusActive    = "active"
	StatusBanned    = "banned"
	StatusDeleted   = "deleted" // deleted by the person (self-service); the email is free again
	StatusSuspended = "suspended"
)

// Counter hands out ids for one kind of record in one file.
type Counter struct {
	ID   int64  `rx:",id"`
	Key  string `rx:"Key"`
	Next int64  `rx:"Next"`
}

// Account is accounts.red-xai.db:Account (SPEC §20.2).
type Account struct {
	ID                  int64    `rx:",id"`
	Email               string   `rx:"Email"`
	EmailFolded         string   `rx:"EmailFolded"`
	PassHash            string   `rx:"PassHash"`
	Roles               []string `rx:"Roles"`
	Status              string   `rx:"Status"`
	BannedUntilMs       int64    `rx:"BannedUntilMs"`
	Totp                bool     `rx:"Totp"`
	TotpSealed          string   `rx:"TotpSealed"`        // AES-GCM sealed base32 seed
	TotpPendingSealed   string   `rx:"TotpPendingSealed"` // enrollment in progress
	TotpLastStep        int64    `rx:"TotpLastStep"`
	TotpFails           int      `rx:"TotpFails"`
	TotpLockedUntilMs   int64    `rx:"TotpLockedUntilMs"`
	Sms                 bool     `rx:"Sms"` // a verified phone is a second factor (twofactor.go)
	IdentityChangesUsed int      `rx:"IdentityChangesUsed"`
	SessionEpoch        int64    `rx:"SessionEpoch"`   // bumped to end every session
	LastKickAction      int64    `rx:"LastKickAction"` // makes kick idempotent
	ActiveBan           int64    `rx:"ActiveBan"`      // ModAction id of the ban in force
	Flags               []string `rx:"Flags"`
	// SMS second factor and the developer sign-in policy (twofactor.go). The number is sealed.
	PhoneSealed        string  `rx:"PhoneSealed"`
	PhonePendingSealed string  `rx:"PhonePendingSealed"`
	SmsCodeHash        string  `rx:"SmsCodeHash"`
	SmsCodeExpMs       int64   `rx:"SmsCodeExpMs"`
	SmsCodePurpose     string  `rx:"SmsCodePurpose"` // enroll | login
	SmsFails           int     `rx:"SmsFails"`
	SmsSent            []int64 `rx:"SmsSent"`     // send times in the last hour
	TwoFAPolicy        string  `rx:"TwoFaPolicy"` // any (default) | both
	TotpLinkSentMs     int64   `rx:"TotpLinkSentMs"`
	// The 18+ check through the ID vendor (agecheck.go): only the outcome, its date and an age bucket.
	AgeCheckRef       string `rx:"AgeCheckRef"`
	AgeCheckedMs      int64  `rx:"AgeCheckedMs"`
	AgeBucket         string `rx:"AgeBucket"`
	DevApprovedMs     int64  `rx:"DevApprovedMs"`
	CreatedMs         int64  `rx:"CreatedMs"`
	RestrictedUntilMs int64  `rx:"RestrictedUntilMs"` // temporary restriction: no purchases, uploads, ads or public sharing
	RestrictSanction  int64  `rx:"RestrictSanction"`
	TerminatedMs      int64  `rx:"TerminatedMs"` // account deleted by the owner (personal data removed)
	AgeBand           string `rx:"AgeBand"`      // under13 | 13to17 | 18plus, self-declared; "" before the age model
	TosVersion        string `rx:"TosVersion"`   // version of the store Terms last accepted; "" = never
	TosAcceptedMs     int64  `rx:"TosAcceptedMs"`
	EmailVerifiedMs   int64  `rx:"EmailVerifiedMs"` // 0 = the address was never confirmed (selfservice.go)
	DeletedMs         int64  `rx:"DeletedMs"`       // the person deleted their own account (selfservice.go)
	ParentConsentMs   int64  `rx:"ParentConsentMs"` // legacy: the removed under-13 consent flow; unused
	// The linked central Red-XAI Accounts account (rxalink.go): its OIDC sub "rxa_<26 base32>", set once,
	// never changed. It is the DevID of every developer certificate this account gets.
	RxaSub      string `rx:"RxaSub"`
	RxaUsername string `rx:"RxaUsername"` // the central username at link time (display only)
	RxaLinkedMs int64  `rx:"RxaLinkedMs"`
	// Store-owner signing certificates (ownercert.go): public, so the full certificate is kept on the account,
	// with its serial and fingerprint. The signing private key never leaves the owner's device.
	OwnerCerts []OwnerCert `rx:"OwnerCert,boxes"`
}

func (a *Account) HasRole(r string) bool {
	for _, x := range a.Roles {
		if x == r {
			return true
		}
	}
	return false
}

// EmailKey finds an account by folded email without scanning.
type EmailKey struct {
	ID      int64  `rx:",id"`
	Key     string `rx:"Key"`
	Account int64  `rx:"Account"`
}

// Seat is one slot on a team (SPEC §5.4, §20.2).
type Seat struct {
	ID          int64  `rx:",id"`
	Account     int64  `rx:"Account"` // 0 = empty slot
	ChangedAtMs int64  `rx:"ChangedAtMs"`
	Role        string `rx:"Role"` // team-admin | developer | viewer
}

// Team is store.red-xai.db:Team. Seats are nested boxes, so a seat change and the team-wide change
// log are one atomic RedX write.
type Team struct {
	ID              int64    `rx:",id"`
	Name            string   `rx:"Name"`
	Kind            string   `rx:"Kind"` // individual | team
	SeatsMax        int      `rx:"SeatsMax"`
	OwnerAccount    int64    `rx:"OwnerAccount"`
	Level           int      `rx:"Level"`
	ManualUnlocks   []string `rx:"ManualUnlocks"` // services granted one by one (level 4, SPEC §9.2)
	RecentChangesMs []int64  `rx:"RecentChangesMs"`
	Status          string   `rx:"Status"`
	CreatedMs       int64    `rx:"CreatedMs"`
	Seats           []Seat   `rx:"Seat,boxes"`
	// CertTeamID is the TeamID of every certificate and manifest of this team (rxalink.go): for an individual
	// context the owner's Red-XAI Accounts sub (rxa_…), for a team a central-style "rxt_<26 base32>". Set
	// once, immutable.
	CertTeamID string `rx:"CertTeamId"`
}

// ApiKey is store.red-xai.db:ApiKey. The secret itself is never stored, only an argon2id hash.
type ApiKey struct {
	ID          int64    `rx:",id"`
	LookupID    string   `rx:"LookupId"`
	Hash        string   `rx:"Hash"`
	Team        int64    `rx:"Team"`
	Account     int64    `rx:"Account"`
	Name        string   `rx:"Name"`
	AllServices bool     `rx:"AllServices"` // true = whatever the team has unlocked
	Services    []string `rx:"Services"`    // explicit narrowing when AllServices is false
	Env         string   `rx:"Env"`
	ExpiresMs   int64    `rx:"ExpiresMs"`
	Requires2FA bool     `rx:"Requires2FA"`
	Status      string   `rx:"Status"` // active | revoked
	CreatedMs   int64    `rx:"CreatedMs"`
	LastUsedMs  int64    `rx:"LastUsedMs"`
	// Dev hub (devhub.go): Kind "build" marks a build API key made for RottenCore / QuickLaunch ("" = an
	// older general key). Scope "individual" limits it to devices its holder registered; "team" (or "")
	// lets it work with any of the team's devices. Apps narrows it to those bundle ids (empty = all).
	Kind  string   `rx:"Kind"`
	Scope string   `rx:"Scope"`
	Apps  []string `rx:"Apps"`
	// Origin "owner-provision": made by the offline dev-provision for a store owner (ownercert.go); "" = made
	// on the Dev page. Only the argon2id hash of any key is stored.
	Origin string `rx:"Origin"`
}

// KeyLookup finds an ApiKey by its public lookup id.
type KeyLookup struct {
	ID     int64  `rx:",id"`
	Key    string `rx:"Key"`
	ApiKey int64  `rx:"ApiKey"`
}

// Session lives in sessions.red-xai-db-qs with a sliding TTL.
type Session struct {
	ID          int64  `rx:",id"`
	Key         string `rx:"Key"` // sha256 hex of the token
	Account     int64  `rx:"Account"`
	Step        string `rx:"Step"` // totp | enroll | ok
	DeviceID    string `rx:"DeviceId"`
	IPHash      string `rx:"IpHash"`
	CreatedMs   int64  `rx:"CreatedMs"`
	Epoch       int64  `rx:"Epoch"` // must equal Account.SessionEpoch
	Fresh2FAMs  int64  `rx:"Fresh2FAMs"`
	Fresh2FAVia string `rx:"Fresh2FaVia"` // totp | sms | recovery: which factor made the session fresh
	Factors     string `rx:"Factors"`     // factors proven at sign-in so far ("totp", "sms", "totp,sms")
}

// Session steps.
const (
	StepTOTP   = "totp"   // password accepted, waiting for the authenticator code
	StepEnroll = "enroll" // privileged account with no 2FA yet: only enrollment is allowed
	StepSMS    = "sms"    // waiting for a text-message code (developers with a phone factor)
	StepOK     = "ok"
)

// Build is builds.red-xai.db:Build.
type Build struct {
	ID       int64  `rx:",id" json:"id"`
	Team     int64  `rx:"Team" json:"team"`
	Account  int64  `rx:"Account" json:"account"`
	AppID    string `rx:"AppId" json:"appId"`
	Version  string `rx:"Version" json:"version"`
	BuildNum int    `rx:"BuildNum" json:"buildNum"`
	// HubFormat: the package uses the dev-hub fields (a device-bound certificate or "sdks") that launchers
	// older than Config.HubMinLauncher cannot read; the store never serves it to them (QA B6).
	HubFormat       bool     `rx:"HubFormat" json:"hubFormat,omitempty"`
	Channel         string   `rx:"Channel" json:"channel"`
	State           string   `rx:"State" json:"state"` // uploaded
	PayloadRoot     string   `rx:"PayloadRoot" json:"payloadRoot"`
	FileSHA256      string   `rx:"FileSha256" json:"fileSHA256"`
	Size            int64    `rx:"Size" json:"size"`
	Declared        []string `rx:"ServicesDeclared" json:"declared"`
	Allowed         []string `rx:"ServicesAllowed" json:"allowed"`
	Pending         []string `rx:"ServicesPending" json:"pending"`
	PackName        string   `rx:"PackName" json:"packName"`
	CertFingerprint string   `rx:"CertFingerprint" json:"certFingerprint"`
	CreatedMs       int64    `rx:"CreatedMs" json:"createdMs"`
	// From the signed manifest, so review can compare the listing with what the binary declared.
	AgeRating    string   `rx:"AgeRating" json:"ageRating"`
	ContentFlags []string `rx:"ContentFlags" json:"contentFlags"`
	// The data block of the signed manifest, as JSON ("" = none declared), so the launcher's install sheet
	// can say "stores its data in your RedX" before anything is bought or downloaded.
	DataJSON string `rx:"DataJson" json:"-"`
	// AnalyticsOptOut: the developer opted this build out of analytics (testhours.go). The free review
	// path (15 test hours) is then unavailable for it; Mega and the paid review still work.
	AnalyticsOptOut bool `rx:"AnalyticsOptOut" json:"analyticsOptOut"`
	// Platforms: "os-arch" keys from the signed manifest (macos-arm64, windows-x86_64, android-arm64,
	// ios-arm64; docs/PLATFORMS.md).
	Platforms []string `rx:"Platforms" json:"platforms"`
}

// Upload is an in-progress chunked upload (sessions file, fixed TTL).
type Upload struct {
	ID        int64  `rx:",id"`
	Token     string `rx:"Token"` // public id; the record id is hid(Token)
	Team      int64  `rx:"Team"`
	Account   int64  `rx:"Account"`
	Key       int64  `rx:"ApiKey"`
	Size      int64  `rx:"Size"`
	SHA256    string `rx:"Sha256"`
	ChunkSize int64  `rx:"ChunkSize"`
	State     string `rx:"State"` // open | committing | committed
	BuildID   int64  `rx:"BuildId"`
	CreatedMs int64  `rx:"CreatedMs"`
	Device    int64  `rx:"Device"` // registered device that signed the start (0 = exempt or rule off)
}

// ---- moderation.red-xai.db

// Moderation commands.
const (
	CmdWarn       = "warn"
	CmdKick       = "kick"
	CmdBan        = "ban"
	CmdUnban      = "unban"
	CmdIPBan      = "ip-ban"
	CmdUnbanIP    = "unban-ip"
	CmdDeviceBan  = "device-ban"
	CmdUnbanDev   = "unban-device"
	CmdApproveDev = "approve-dev" // stand-in for developer certificate approval (SPEC §3.2)
)

// ModAction states.
const (
	StatePending   = "pending"
	StateExecuting = "executing"
	StateExecuted  = "executed"
	StateDenied    = "denied"
	StateExpired   = "expired"
	StateCancelled = "cancelled"
	StateInvalid   = "invalid" // target changed in a conflicting way before approval
)

// ModAction is moderation.red-xai.db:ModAction (SPEC §20.2).
type ModAction struct {
	ID            int64  `rx:",id" json:"id"`
	Actor         int64  `rx:"Actor" json:"actor"`
	TargetKind    string `rx:"TargetKind" json:"targetKind"` // account | ip | device
	Target        int64  `rx:"Target" json:"target"`         // account id (0 for ip/device)
	TargetKey     string `rx:"TargetKey" json:"targetKey"`   // ip hash or device id
	Command       string `rx:"Command" json:"command"`
	ReasonCode    string `rx:"ReasonCode" json:"reasonCode"`
	Reason        string `rx:"Reason" json:"reason"`
	DurationMs    int64  `rx:"DurationMs" json:"durationMs"` // requested ban length; 0 = permanent
	UntilMs       int64  `rx:"UntilMs" json:"untilMs"`       // fixed when the action starts executing; 0 = permanent (or n/a)
	State         string `rx:"State" json:"state"`
	NeedsApproval bool   `rx:"NeedsApproval" json:"needsApproval"`
	RequestedMs   int64  `rx:"RequestedMs" json:"requestedMs"`
	ExpiresMs     int64  `rx:"ExpiresMs" json:"expiresMs"` // approval deadline
	DecidedBy     int64  `rx:"DecidedBy" json:"decidedBy"`
	DecidedMs     int64  `rx:"DecidedMs" json:"decidedMs"`
	DecisionNote  string `rx:"DecisionNote" json:"decisionNote"`
	ExecutedMs    int64  `rx:"ExecutedMs" json:"executedMs"`
	Outcome       string `rx:"Outcome" json:"outcome"`
	Modified      bool   `rx:"Modified" json:"modified"`
}

// Warning is a recorded warning.
type Warning struct {
	ID        int64  `rx:",id"` // = ModAction id
	Account   int64  `rx:"Account"`
	Reason    string `rx:"Reason"`
	CreatedMs int64  `rx:"CreatedMs"`
	ExpiresMs int64  `rx:"ExpiresMs"`
}

// Ban is an account ban record (id = ModAction id so execution is idempotent).
type Ban struct {
	ID        int64  `rx:",id"`
	Account   int64  `rx:"Account"`
	Actor     int64  `rx:"Actor"`
	UntilMs   int64  `rx:"UntilMs"`
	Reason    string `rx:"Reason"`
	Active    bool   `rx:"Active"`
	CreatedMs int64  `rx:"CreatedMs"`
	Sanction  int64  `rx:"Sanction"` // owner/automatic sanction that made this ban (0 for the older moderation commands)
}

// KeyedBan is an IP or device ban found by hid(key).
type KeyedBan struct {
	ID        int64  `rx:",id"`
	Key       string `rx:"Key"`
	Action    int64  `rx:"Action"`
	Actor     int64  `rx:"Actor"`
	UntilMs   int64  `rx:"UntilMs"`
	Active    bool   `rx:"Active"`
	CreatedMs int64  `rx:"CreatedMs"`
	Reason    string `rx:"Reason"`
	Sanction  int64  `rx:"Sanction"`
}

// Seen records which accounts have been seen with a device id or IP hash (ban association, SPEC §5.5).
type Seen struct {
	ID       int64   `rx:",id"`
	Key      string  `rx:"Key"`
	Accounts []int64 `rx:"Accounts"`
}

// ApprovalConfig is the owner's approvals setting (SPEC §5.3).
type ApprovalConfig struct {
	ID             int64    `rx:",id"`
	Mode           string   `rx:"Mode"` // off | all | selected
	SelectedAdmins []int64  `rx:"SelectedAdmins"`
	Commands       []string `rx:"Commands"` // empty = every command needs approval when covered
}

// AuditEntry is an append-only log record. ra-core never updates or deletes these; enforcing that
// at the RedX layer (a .red-xai-sec policy) is NOT done yet.
type AuditEntry struct {
	ID       int64  `rx:",id" json:"id"`
	Ms       int64  `rx:"Ms" json:"ms"`
	Actor    int64  `rx:"Actor" json:"actor"`
	Kind     string `rx:"Kind" json:"kind"`
	Subject  string `rx:"Subject" json:"subject"`
	ActionID int64  `rx:"ActionId" json:"actionID"`
	Detail   string `rx:"Detail" json:"detail"`
}

// App claims an app id for one team (first upload wins) and tracks the newest build number.
type App struct {
	ID          int64  `rx:",id"` // hid(AppId)
	AppID       string `rx:"AppId"`
	Team        int64  `rx:"Team"`
	LatestBuild int    `rx:"LatestBuild"`
	CreatedMs   int64  `rx:"CreatedMs"`
}
