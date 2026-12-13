package racore

// Cap is a capability from SPEC §3.2 that ra-core implements.
type Cap string

// Capabilities (rows of SPEC §3.2 that are in this slice).
const (
	CapOwnerPage       Cap = "owner.page"
	CapAdminManage     Cap = "admin.manage"     // create / suspend / delete admins
	CapApprovalsConfig Cap = "approvals.config" // toggle approvals mode, choose admins
	CapApprovalsDecide Cap = "approvals.decide" // approve / deny queued admin commands
	CapWarnKick        Cap = "mod.warn_kick"    // on a user, dev or artist
	CapBan             Cap = "mod.ban"          // ban / IP ban / device ban on a user, dev or artist
	CapModOnAdmin      Cap = "mod.on_admin"     // any command on another admin
	CapModOnOwner      Cap = "mod.on_owner"     // any command on the owner
	CapUnban           Cap = "mod.unban"        // unban / reduce a ban (admin: own actions only)
	CapUnbanDevice     Cap = "mod.unban_device" // device unban: owner only (SPEC §5.1)
	CapApproveDev      Cap = "dev.approve_cert" // approve developer certificate
	CapUploadNoMac     Cap = "build.upload_nomac"
	CapSeeDevPage      Cap = "dev.page"
	CapKeysCreate      Cap = "keys.create"
	CapSeatsManage     Cap = "team.seats"
	CapAuditAll        Cap = "audit.all"
	CapAuditOwn        Cap = "audit.own"
	CapSetLevel        Cap = "team.set_level"
)

// capRoles is the role → capability table. It is the source of truth for the implemented rows.
// "dev" includes the team-admin case for seats; team-member limits (◐) are applied from the seat
// role in teams.go / keys.go, not here. matrix_test.go compares this table with an independent
// literal transcription of SPEC §3.2.
var capRoles = map[Cap]map[string]bool{
	CapOwnerPage:       {RoleOwner: true},
	CapAdminManage:     {RoleOwner: true},
	CapApprovalsConfig: {RoleOwner: true},
	CapApprovalsDecide: {RoleOwner: true},
	CapWarnKick:        {RoleOwner: true, RoleAdmin: true},
	CapBan:             {RoleOwner: true, RoleAdmin: true},
	CapModOnAdmin:      {RoleOwner: true},
	CapModOnOwner:      {},
	CapUnban:           {RoleOwner: true, RoleAdmin: true}, // admin: own actions only, enforced in mod.go
	CapUnbanDevice:     {RoleOwner: true},
	CapApproveDev:      {RoleOwner: true, RoleAdmin: true},
	CapUploadNoMac:     {RoleOwner: true, RoleAdmin: true},
	CapSeeDevPage:      {RoleOwner: true, RoleAdmin: true, RoleDev: true},
	CapKeysCreate:      {RoleOwner: true, RoleAdmin: true, RoleDev: true},
	CapSeatsManage:     {RoleOwner: true, RoleDev: true}, // dev must also hold a team-admin seat
	CapAuditAll:        {RoleOwner: true},
	CapAuditOwn:        {RoleOwner: true, RoleAdmin: true},
	CapSetLevel:        {RoleOwner: true},
}

// approvalCapable lists the capabilities the SPEC marks "A": an admin using them can be routed
// through the owner's approval queue.
var approvalCapable = map[Cap]bool{CapWarnKick: true, CapBan: true, CapUnban: true, CapApproveDev: true}

// RoleCan reports whether any of the roles grants c.
func RoleCan(roles []string, c Cap) bool {
	for _, r := range roles {
		if capRoles[c][r] {
			return true
		}
	}
	return false
}

// Can reports whether the account holds c by role.
func (a *Account) Can(c Cap) bool { return RoleCan(a.Roles, c) }

// ApprovalCapable reports whether c can be queued for owner approval.
func ApprovalCapable(c Cap) bool { return approvalCapable[c] }
