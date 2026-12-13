package racore

// Owner moderation records (docs/MODERATION.md, shared spec /integration/OWNER_MODERATION.md). They live in
// the moderation file next to the older moderation records.

// Sanction kinds. Owners can apply kick, ip, device, full and terminate. The automatic rules can only
// apply warn, restrict and suspend, plus short IP blocks; permanent bans are proposed to the owner.
const (
	SKick      = "kick"
	SIP        = "ip"
	SDevice    = "device"
	SFull      = "full"
	STerminate = "terminate"
	SWarn      = "warn"
	SRestrict  = "restrict"
	SSuspend   = "suspend"
)

// Sources.
const (
	SourceOwner = "owner"
	SourceAuto  = "auto"
)

// Sanction is one entry of the spec's "bans" table, and also covers the automatic graduated actions.
type Sanction struct {
	ID        int64    `rx:",id" json:"id"`
	Kind      string   `rx:"Kind" json:"kind"`
	Account   int64    `rx:"Account" json:"account"`
	IPs       []string `rx:"IPs" json:"ips"`         // salted hashes, never raw addresses
	Devices   []string `rx:"Devices" json:"devices"` // device ids as sent by the client
	StartsMs  int64    `rx:"StartsMs" json:"startsMs"`
	EndsMs    int64    `rx:"EndsMs" json:"endsMs"` // 0 = forever
	Reason    string   `rx:"Reason" json:"reason"` // shown to the person
	Source    string   `rx:"Source" json:"source"`
	CreatedBy int64    `rx:"CreatedBy" json:"createdBy"`
	Rule      string   `rx:"Rule" json:"rule,omitempty"`
	Strike    int64    `rx:"Strike" json:"strike,omitempty"`
	Active    bool     `rx:"Active" json:"active"`
	LiftedMs  int64    `rx:"LiftedMs" json:"liftedMs,omitempty"`
	LiftedBy  int64    `rx:"LiftedBy" json:"liftedBy,omitempty"`
	LiftNote  string   `rx:"LiftNote" json:"liftNote,omitempty"`
	BanID     int64    `rx:"BanId" json:"-"`           // the Ban record holding the account ban
	TermAtMs  int64    `rx:"TermAtMs" json:"termAtMs"` // terminate: when the account is deleted
	TermDone  bool     `rx:"TermDone" json:"termDone"`
	Expired   bool     `rx:"Expired" json:"expired"`
	CreatedMs int64    `rx:"CreatedMs" json:"createdMs"`
}

// Strike counts toward the automatic ladder. Strikes expire after 90 days and are cleared by an accepted appeal.
type Strike struct {
	ID        int64  `rx:",id" json:"id"`
	Account   int64  `rx:"Account" json:"account"`
	Rule      string `rx:"Rule" json:"rule"`
	Sanction  int64  `rx:"Sanction" json:"sanction"`
	CreatedMs int64  `rx:"CreatedMs" json:"createdMs"`
	ExpiresMs int64  `rx:"ExpiresMs" json:"expiresMs"`
	Cleared   bool   `rx:"Cleared" json:"cleared"`
}

// Appeal statuses.
const (
	AppealOpen     = "open"
	AppealAccepted = "accepted"
	AppealDeclined = "declined"
)

// Appeal is a person's objection to one sanction. One open appeal per sanction.
type Appeal struct {
	ID           int64  `rx:",id" json:"id"`
	Account      int64  `rx:"Account" json:"account"`
	Sanction     int64  `rx:"Sanction" json:"sanction"`
	Text         string `rx:"Text" json:"text"`
	AttachPack   string `rx:"AttachPack" json:"-"`
	AttachName   string `rx:"AttachName" json:"attachName,omitempty"`
	AttachMime   string `rx:"AttachMime" json:"attachMime,omitempty"`
	Status       string `rx:"Status" json:"status"`
	Decision     string `rx:"Decision" json:"decision,omitempty"` // the reason shown to the person
	DecidedBy    int64  `rx:"DecidedBy" json:"decidedBy,omitempty"`
	DecidedMs    int64  `rx:"DecidedMs" json:"decidedMs,omitempty"`
	AllowAgainMs int64  `rx:"AllowAgainMs" json:"allowAgainMs,omitempty"` // after a decline: one more appeal from this time
	CreatedMs    int64  `rx:"CreatedMs" json:"createdMs"`
}

// OwnerAudit is one entry of the append-only, hash-chained owner log. ID is the sequence number.
type OwnerAudit struct {
	ID       int64  `rx:",id" json:"seq"`
	Ms       int64  `rx:"Ms" json:"ms"`
	Actor    int64  `rx:"Actor" json:"actor"`
	Source   string `rx:"Source" json:"source"` // owner | auto | system
	Kind     string `rx:"Kind" json:"kind"`
	Subject  string `rx:"Subject" json:"subject"`
	IPHash   string `rx:"IpHash" json:"ip"`
	Reason   string `rx:"Reason" json:"reason"`
	Detail   string `rx:"Detail" json:"detail"`
	PrevHash string `rx:"PrevHash" json:"prevHash"`
	Hash     string `rx:"Hash" json:"hash"`
}

// OwnerAuditHead points at the newest entry.
type OwnerAuditHead struct {
	ID   int64  `rx:",id"`
	Seq  int64  `rx:"Seq"`
	Hash string `rx:"Hash"`
}

// AccountLinks is the account-to-IP and account-to-device association built from sign-in history.
type AccountLinks struct {
	ID      int64    `rx:",id"` // account id
	IPs     []string `rx:"IPs"`
	Devices []string `rx:"Devices"`
}

// Review item kinds: things the automatic rules may not decide.
const (
	ItemProposeBan       = "propose_ban"
	ItemProposeTerminate = "propose_terminate"
	ItemBanEvasion       = "ban_evasion"
	ItemCrossApp         = "cross_app_signal"
	ItemAppHold          = "app_hold"
)

// ReviewItem is an entry in the owner's review queue.
type ReviewItem struct {
	ID        int64  `rx:",id" json:"id"`
	Kind      string `rx:"Kind" json:"kind"`
	Account   int64  `rx:"Account" json:"account"`
	App       int64  `rx:"App" json:"app,omitempty"`
	Rule      string `rx:"Rule" json:"rule"`
	Detail    string `rx:"Detail" json:"detail"`
	Subject   string `rx:"Subject" json:"subject,omitempty"` // cross-app signal: what was flagged (a hash)
	State     string `rx:"State" json:"state"`               // open | approved | dismissed
	Note      string `rx:"Note" json:"note,omitempty"`
	DecidedBy int64  `rx:"DecidedBy" json:"decidedBy,omitempty"`
	DecidedMs int64  `rx:"DecidedMs" json:"decidedMs,omitempty"`
	CreatedMs int64  `rx:"CreatedMs" json:"createdMs"`
}

// AppReport is a person's report of an app.
type AppReport struct {
	ID        int64  `rx:",id" json:"id"`
	App       int64  `rx:"App" json:"app"`
	Reporter  int64  `rx:"Reporter" json:"reporter"`
	Reason    string `rx:"Reason" json:"reason"`
	CreatedMs int64  `rx:"CreatedMs" json:"createdMs"`
}
