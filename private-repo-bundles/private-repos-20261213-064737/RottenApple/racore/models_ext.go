package racore

// Records added after the first P2 slice: recovery, profile access tokens and the store catalog.
// Files: recovery data lives in accounts.red-xai.db, tokens in store.red-xai.db, the catalog and
// review state in catalog.red-xai.db (SPEC §20.1).
const (
	fCatalog = "catalog.red-xai.db"
)

// Recovery policies (Config.RecoveryPolicy; SPEC D7).
const (
	// RecoveryOwnerApproved is the SPEC's proposal: recovery codes plus a slow, owner-approved recovery.
	RecoveryOwnerApproved = "owner-approved"
	// RecoveryCodesOnly keeps the recovery codes but offers no account recovery after they are lost.
	RecoveryCodesOnly = "codes-only"
	// RecoveryNone is the original wording ("lose it and you are out"): no codes, no recovery.
	RecoveryNone = "none"
)

// Account flag set while an account must enrol a new authenticator before it can do anything else.
const flagReenroll2FA = "reenroll_2fa"

// RecoveryCode is one slot in a RecoveryCodeSet. Only a lookup id and an argon2id hash are stored.
type RecoveryCode struct {
	ID     int64  `rx:",id"` // slot number
	Lookup string `rx:"Lookup"`
	Hash   string `rx:"Hash"`
	UsedMs int64  `rx:"UsedMs"` // 0 = unused
}

// RecoveryCodeSet is accounts.red-xai.db:RecoveryCodeSet, one per account (id = account id).
type RecoveryCodeSet struct {
	ID         int64          `rx:",id"`
	Generation int            `rx:"Generation"`
	CreatedMs  int64          `rx:"CreatedMs"`
	Codes      []RecoveryCode `rx:"Code,boxes"`
}

// Recovery request states.
const (
	RecPending   = "pending"
	RecApproved  = "approved"
	RecDenied    = "denied"
	RecCancelled = "cancelled"
	RecExpired   = "expired"
	RecCompleted = "completed"
)

// RecoveryRequest is the owner-approved, delayed recovery of a lost authenticator.
type RecoveryRequest struct {
	ID           int64  `rx:",id" json:"id"`
	Account      int64  `rx:"Account" json:"account"`
	State        string `rx:"State" json:"state"`
	RequestedMs  int64  `rx:"RequestedMs" json:"requestedMs"`
	EarliestMs   int64  `rx:"EarliestMs" json:"earliestMs"` // completion is refused before this
	ExpiresMs    int64  `rx:"ExpiresMs" json:"expiresMs"`
	ClaimHash    string `rx:"ClaimHash" json:"-"`
	CancelHash   string `rx:"CancelHash" json:"-"`
	IPHash       string `rx:"IpHash" json:"ipHash"`
	Device       string `rx:"Device" json:"device"`
	Note         string `rx:"Note" json:"note"`
	IDCheck      string `rx:"IdCheck" json:"idCheck"` // unavailable | verified | not_verified
	DecidedBy    int64  `rx:"DecidedBy" json:"decidedBy"`
	DecidedMs    int64  `rx:"DecidedMs" json:"decidedMs"`
	DecisionNote string `rx:"DecisionNote" json:"decisionNote"`
	CompletedMs  int64  `rx:"CompletedMs" json:"completedMs"`
}

// ---- profile access tokens

// Profile token apps: each app has its own tokens (SPEC §12.1).
const (
	AppStore       = "store"
	AppQuickLaunch = "quicklaunch"
	AppRedXDB      = "redxdb"
	AppRedXHost    = "redxhost"
)

// ProfileToken is store.red-xai.db:ProfileToken. The secret is never stored, only an argon2id hash.
type ProfileToken struct {
	ID            int64    `rx:",id" json:"id"`
	LookupID      string   `rx:"LookupId" json:"lookupId"`
	Hash          string   `rx:"Hash" json:"-"`
	Account       int64    `rx:"Account" json:"account"`
	App           string   `rx:"App" json:"app"`
	Name          string   `rx:"Name" json:"name"`
	Scopes        []string `rx:"Scopes" json:"scopes"`
	ExpiresMs     int64    `rx:"ExpiresMs" json:"expiresMs"` // 0 only when NeverExpires
	NeverExpires  bool     `rx:"NeverExpires" json:"neverExpires"`
	Dangerous     bool     `rx:"Dangerous" json:"dangerous"` // never expires, or lives longer than a year
	Status        string   `rx:"Status" json:"status"`       // active | revoked | expired_unused
	CreatedMs     int64    `rx:"CreatedMs" json:"createdMs"`
	LastUsedMs    int64    `rx:"LastUsedMs" json:"lastUsedMs"`
	LastUsedIPH   string   `rx:"LastUsedIpHash" json:"lastUsedIpHash"`
	RevokedMs     int64    `rx:"RevokedMs" json:"revokedMs"`
	RevokedReason string   `rx:"RevokedReason" json:"revokedReason"`
}

// TokenLookup finds a ProfileToken by its public lookup id.
type TokenLookup struct {
	ID    int64  `rx:",id"`
	Key   string `rx:"Key"`
	Token int64  `rx:"Token"`
}

// ---- catalog and review (catalog.red-xai.db)

// CatalogApp is the store entry of an app: listing text, genres, age rating, Core Players choice
// and the resubmission counter of the current review series.
type CatalogApp struct {
	ID           int64    `rx:",id" json:"id"`
	AppID        string   `rx:"AppId" json:"appId"` // bundle id; same string as the build's app id
	Team         int64    `rx:"Team" json:"team"`
	Name         string   `rx:"Name" json:"name"`
	Tagline      string   `rx:"Tagline" json:"tagline"`
	Description  string   `rx:"Description" json:"description"`
	Genres       []string `rx:"Genres" json:"genres"`
	Tags         []string `rx:"Tags" json:"tags"`
	AgeRating    string   `rx:"AgeRating" json:"ageRating"` // everyone | 13+ | 18+ ("" until the dev sets it)
	ContentFlags []string `rx:"ContentFlags" json:"contentFlags"`
	CorePlayers  string   `rx:"CorePlayers" json:"corePlayers"` // "" (genre default) | in | out
	MinOS        string   `rx:"MinOS" json:"minOS"`
	MinRAMMB     int      `rx:"MinRamMB" json:"minRamMB"`
	Archs        []string `rx:"Archs" json:"archs"`
	// Platforms of the live build ("os-arch"), set when a version is approved. Empty for apps approved
	// before platforms were recorded: those are macOS (Archs).
	Platforms   []string `rx:"Platforms" json:"platforms"`
	ReqSource   string   `rx:"ReqSource" json:"reqSource"`   // declared | guessed | measured
	PriceCents  int64    `rx:"PriceCents" json:"priceCents"` // list price in US cents; 0 = free
	Status      string   `rx:"Status" json:"status"`         // draft (never approved) | live
	LiveVersion int64    `rx:"LiveVersion" json:"liveVersion"`
	// Resubmits counts resubmissions in the current review series (reset when a version is approved).
	Resubmits        int   `rx:"Resubmits" json:"resubmits"`
	PolicyRejections int   `rx:"PolicyRejections" json:"policyRejections"` // malware / policy rejections; never reset
	CreatedMs        int64 `rx:"CreatedMs" json:"createdMs"`
	UpdatedMs        int64 `rx:"UpdatedMs" json:"updatedMs"`
	// Owner moderation (appmod.go): "" | held (hidden, may expire) | removed (hidden until the owner restores it).
	ModState   string `rx:"ModState" json:"modState,omitempty"`
	ModReason  string `rx:"ModReason" json:"modReason,omitempty"`
	ModUntilMs int64  `rx:"ModUntilMs" json:"modUntilMs,omitempty"`
	ModSource  string `rx:"ModSource" json:"modSource,omitempty"`
	// PendingChange is the latest listing change of this live app sent to review (listingreview.go);
	// 0 = none was ever sent. Its state says whether it is still pending.
	PendingChange int64 `rx:"PendingChange" json:"pendingChange,omitempty"`
}

// CatalogKey finds a CatalogApp by its bundle id.
type CatalogKey struct {
	ID  int64  `rx:",id"`
	Key string `rx:"Key"`
	App int64  `rx:"App"`
}

// Review states (SPEC §13.1, trimmed to what is implemented; see review.go for the transitions).
const (
	VSubmitted        = "submitted"
	VScanning         = "scanning"
	VInReview         = "in_review"
	VApproved         = "approved"
	VRejected         = "rejected"
	VChangesRequested = "changes_requested"
	VWithdrawn        = "withdrawn"
)

// AppVersion is one submission of one build for review.
type AppVersion struct {
	ID             int64  `rx:",id" json:"id"`
	App            int64  `rx:"App" json:"app"`
	Build          int64  `rx:"Build" json:"build"`
	Version        string `rx:"Version" json:"version"`
	BuildNum       int    `rx:"BuildNum" json:"buildNum"`
	State          string `rx:"State" json:"state"`
	Attempt        int    `rx:"Attempt" json:"attempt"` // 1 = first submission in the series
	PrevVersion    int64  `rx:"PrevVersion" json:"prevVersion"`
	Resubmission   bool   `rx:"Resubmission" json:"resubmission"`
	Paid           bool   `rx:"Paid" json:"paid"`             // this resubmission was beyond the free limit and paid for (stub)
	FastReview     bool   `rx:"FastReview" json:"fastReview"` // has a decision SLA (paid review, expedited, or a Mega free expedite)
	Expedited      bool   `rx:"Expedited" json:"expedited"`   // the ≤6h decision SLA ($50 paid or a Mega free weekly expedite); FastReview is also true
	ReviewPath     string `rx:"ReviewPath" json:"reviewPath"` // mega | paid_review | expedited_review | test_hours | staff (testhours.go)
	PaymentRef     string `rx:"PaymentRef" json:"paymentRef"`
	ScanVerdict    string `rx:"ScanVerdict" json:"scanVerdict"` // "" | clean | needs_review | block | incomplete
	ScanHigh       int    `rx:"ScanHigh" json:"scanHigh"`
	ScanMedium     int    `rx:"ScanMedium" json:"scanMedium"`
	ScanLow        int    `rx:"ScanLow" json:"scanLow"`
	ScanAttempts   int    `rx:"ScanAttempts" json:"scanAttempts"`
	SubmittedMs    int64  `rx:"SubmittedMs" json:"submittedMs"`
	ScanStartedMs  int64  `rx:"ScanStartedMs" json:"scanStartedMs"`
	InReviewMs     int64  `rx:"InReviewMs" json:"inReviewMs"`
	SLADueMs       int64  `rx:"SlaDueMs" json:"slaDueMs"` // fast or expedited review only
	DecidedMs      int64  `rx:"DecidedMs" json:"decidedMs"`
	DecidedBy      int64  `rx:"DecidedBy" json:"decidedBy"` // 0 = the system
	DecisionCode   string `rx:"DecisionCode" json:"decisionCode"`
	DecisionReason string `rx:"DecisionReason" json:"decisionReason"`
	Seq            int    `rx:"Seq" json:"seq"` // transitions so far; makes each ReviewEvent id deterministic
}

// ReviewEvent records one transition (actor, time, reason).
type ReviewEvent struct {
	ID      int64  `rx:",id" json:"id"`
	Version int64  `rx:"Version" json:"version"`
	App     int64  `rx:"App" json:"app"`
	Actor   int64  `rx:"Actor" json:"actor"` // 0 = the system
	From    string `rx:"From" json:"from"`
	To      string `rx:"To" json:"to"`
	Reason  string `rx:"Reason" json:"reason"`
	Ms      int64  `rx:"Ms" json:"ms"`
	Seq     int    `rx:"Seq" json:"seq"`
}

// ScanFinding is one stored scanner finding.
type ScanFinding struct {
	ID       int64  `rx:",id" json:"id"`
	Scanner  string `rx:"Scanner" json:"scanner"`
	Severity string `rx:"Severity" json:"severity"`
	Code     string `rx:"Code" json:"code"`
	Path     string `rx:"Path" json:"path"`
	Message  string `rx:"Message" json:"message"`
}

// ScanRun is the stored result of scanning one version (id = version id).
type ScanRun struct {
	ID         int64         `rx:",id" json:"id"`
	Verdict    string        `rx:"Verdict" json:"verdict"`
	Scanners   []string      `rx:"Scanners" json:"scanners"`
	Failed     []string      `rx:"Failed" json:"failed"` // scanners that errored
	Truncated  bool          `rx:"Truncated" json:"truncated"`
	StartedMs  int64         `rx:"StartedMs" json:"startedMs"`
	DoneMs     int64         `rx:"DoneMs" json:"doneMs"`
	Disclaimer string        `rx:"Disclaimer" json:"disclaimer"`
	Findings   []ScanFinding `rx:"Finding,boxes" json:"findings"`
}

// AppIDForLog is the version's id in text, for audit details.
func (v *AppVersion) AppIDForLog() string { return "version " + itoa(v.ID) + " of app " + itoa(v.App) }
