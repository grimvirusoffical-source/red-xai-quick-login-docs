package racore

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// matrixRow ties a capability to its SPEC §3.2 row. strict means only a plain ✔ grants it;
// otherwise a ◐ (limited, enforced elsewhere) also counts as "has the capability by role".
type matrixRow struct {
	cap    Cap
	label  string
	strict bool
}

var matrixRows = []matrixRow{
	{CapOwnerPage, "Owner page", true},
	{CapAdminManage, "Create / suspend / delete admins", true},
	{CapApprovalsConfig, "Toggle approvals mode", true},
	{CapApprovalsDecide, "Approve/deny queued admin commands", true},
	{CapWarnKick, "Warn / kick a", true},
	{CapBan, "Ban / IP ban / device ban a", true},
	{CapModOnOwner, "Any moderation command on **owner**", true},
	{CapModOnAdmin, "Any moderation command on **another admin**", true},
	{CapUnban, "Unban / reduce a ban", false},
	{CapApproveDev, "Approve developer certificate", true},
	{CapUploadNoMac, "Upload builds without a registered Mac", true},
	{CapSeeDevPage, "See the Dev page", true},
	{CapKeysCreate, "Create/rotate API keys", true},
	{CapSeatsManage, "Manage team seats", true},
	{CapAuditAll, "View audit log", true},
	{CapAuditOwn, "View audit log", false},
}

// literal is an independent transcription of the same rows for owner, admin, dev, user, typed by
// hand from SPEC §3.2 (✔=true, ✖=false, ◐ counted true only for non-strict rows).
var literal = map[Cap][4]bool{
	CapOwnerPage:       {true, false, false, false},
	CapAdminManage:     {true, false, false, false},
	CapApprovalsConfig: {true, false, false, false},
	CapApprovalsDecide: {true, false, false, false},
	CapWarnKick:        {true, true, false, false},
	CapBan:             {true, true, false, false},
	CapModOnOwner:      {false, false, false, false},
	CapModOnAdmin:      {true, false, false, false},
	CapUnban:           {true, true, false, false},
	CapApproveDev:      {true, true, false, false},
	CapUploadNoMac:     {true, true, false, false},
	CapSeeDevPage:      {true, true, true, false},
	CapKeysCreate:      {true, true, true, false},
	CapSeatsManage:     {true, false, true, false},
	CapAuditAll:        {true, false, false, false},
	CapAuditOwn:        {true, true, false, false},
}

var roleCols = []string{RoleOwner, RoleAdmin, RoleDev, RoleUser}

func TestMatrixAgainstLiteralTable(t *testing.T) {
	for c := range capRoles {
		if c == CapUnbanDevice || c == CapSetLevel {
			continue // not rows of §3.2: SPEC §5.1 (device unban owner-only) and §9.2 (level set)
		}
		if _, ok := literal[c]; !ok {
			t.Errorf("capability %s has no literal row", c)
		}
	}
	for c, want := range literal {
		for i, r := range roleCols {
			if got := RoleCan([]string{r}, c); got != want[i] {
				t.Errorf("%s for %s: code says %v, SPEC literal says %v", c, r, got, want[i])
			}
		}
	}
	// the two non-matrix rows
	if !RoleCan([]string{RoleOwner}, CapUnbanDevice) || RoleCan([]string{RoleAdmin}, CapUnbanDevice) || RoleCan([]string{RoleDev}, CapUnbanDevice) {
		t.Error("device unban must be owner only (SPEC §5.1)")
	}
	if !RoleCan([]string{RoleOwner}, CapSetLevel) || RoleCan([]string{RoleAdmin}, CapSetLevel) {
		t.Error("level set is owner only here")
	}
	// roles stack: a dev who is also a user keeps dev rights; a plain user gets nothing
	if !RoleCan([]string{RoleUser, RoleDev}, CapSeeDevPage) || RoleCan([]string{RoleUser}, CapSeeDevPage) || RoleCan(nil, CapSeeDevPage) {
		t.Error("stacking")
	}
	// the A flags
	for _, c := range []Cap{CapWarnKick, CapBan, CapUnban, CapApproveDev} {
		if !ApprovalCapable(c) {
			t.Errorf("%s should be approval-capable (A)", c)
		}
	}
	for _, c := range []Cap{CapOwnerPage, CapKeysCreate, CapSeatsManage, CapApprovalsDecide} {
		if ApprovalCapable(c) {
			t.Errorf("%s must not be approval-capable", c)
		}
	}
}

// TestMatrixAgainstSpecFile parses the live SPEC.md §3.2 table so the code cannot drift from it.
func TestMatrixAgainstSpecFile(t *testing.T) {
	data, err := os.ReadFile("../SPEC.md")
	if err != nil {
		t.Skip("SPEC.md not present")
	}
	text := string(data)
	i := strings.Index(text, "### 3.2 Matrix")
	j := strings.Index(text, "**Enforcement.**")
	if i < 0 || j < i {
		t.Fatal("cannot find the §3.2 table in SPEC.md")
	}
	rows := map[string][]string{}
	var labels []string
	for _, line := range strings.Split(text[i:j], "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "|---") || strings.HasPrefix(line, "| Capability") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 7 {
			continue
		}
		for k := range cells {
			cells[k] = strings.TrimSpace(cells[k])
		}
		rows[cells[0]] = cells[1:]
		labels = append(labels, cells[0])
	}
	if len(rows) < 20 {
		t.Fatalf("parsed only %d rows from SPEC.md", len(rows))
	}
	find := func(prefix string) []string {
		for _, l := range labels {
			if strings.HasPrefix(l, prefix) {
				return rows[l]
			}
		}
		return nil
	}
	cell := regexp.MustCompile(`^(✔|✖|◐|n/a)`)
	for _, mr := range matrixRows {
		cells := find(mr.label)
		if cells == nil {
			t.Errorf("SPEC.md has no row starting %q", mr.label)
			continue
		}
		for ri, r := range roleCols {
			col := []int{0, 1, 2, 4}[ri] // Owner, Admin, Dev, (skip Team member), User
			m := cell.FindString(cells[col])
			want := m == "✔" || (!mr.strict && m == "◐")
			if got := RoleCan([]string{r}, mr.cap); got != want {
				t.Errorf("SPEC.md row %q, %s: cell %q, code says %v", mr.label, r, cells[col], got)
			}
		}
	}
}
