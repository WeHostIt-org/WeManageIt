package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Policy is an access policy (RA3, docs/REMOTE-ACCESS.md "Access
// policies"): who it names, which connections it covers, when they may be
// opened, how, and with which controls. Policies only narrow access: they
// never let anyone open a connection they could not open without them,
// except through an approved access request or break-glass, which a
// policy must allow.
type Policy struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	// Principals are user:<id> and group:<id>.
	Principals []string `json:"principals"`
	// PrincipalNames name Principals for the page.
	PrincipalNames map[string]string `json:"principalNames,omitempty"`
	// Connections, Folders and Tags pick the connections it covers; all
	// three empty covers every connection.
	Connections []string `json:"connections"`
	Folders     []string `json:"folders"`
	Tags        []string `json:"tags"`
	// Days (0 Sunday to 6 Saturday), Start and End (HH:MM) and TimeZone are
	// when its connections may be opened; no days means at any time.
	Days     []int  `json:"days"`
	Start    string `json:"start"`
	End      string `json:"end"`
	TimeZone string `json:"timeZone"`
	// Protocols allowed; empty allows every protocol.
	Protocols []string `json:"protocols"`
	// Clipboard and FileTransfer are separate rights, off by default, with
	// their size limits. Terminal sessions have neither channel yet.
	Clipboard    bool `json:"clipboard"`
	ClipboardKB  int  `json:"clipboardKb"`
	FileTransfer bool `json:"fileTransfer"`
	TransferMB   int  `json:"transferMb"`
	// Controls.
	RecordingRequired bool `json:"recordingRequired"`
	StepUp            bool `json:"stepUp"`
	ApprovalRequired  bool `json:"approvalRequired"`
	BreakGlass        bool `json:"breakGlass"`
	MaxMinutes        int  `json:"maxMinutes"`
	IdleMinutes       int  `json:"idleMinutes"`
	// ApproverGroups are groups of the approval workspace that answer
	// access requests it covers; empty leaves them to administrators.
	ApproverGroups []string   `json:"approverGroups"`
	UpdatedBy      string     `json:"updatedBy,omitempty"`
	UpdatedAt      *time.Time `json:"updatedAt,omitempty"`
}

// Policy limits.
const (
	maxPolicies         = 200
	maxPolicyPrincipals = 50
	maxPolicyScope      = 200
	maxApproverGroups   = 10
	maxClipboardKB      = 1024
	maxTransferMB       = 10240
	maxSessionMinutes   = 1440
)

// zoneName is an IANA time zone name: letters, digits and _+- in parts.
var zoneName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9][A-Za-z0-9_+-]*){0,2}$`)

const policyColumns = `id::text,name,description,enabled,principals,connections,folders,tags,days,start_minute,end_minute,time_zone,protocols,
 clipboard,clipboard_kb,file_transfer,transfer_mb,recording_required,step_up,approval_required,break_glass,max_minutes,idle_minutes,approver_groups,updated_by,updated_at`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	var days []int32
	var start, end int
	var at time.Time
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Enabled, &p.Principals, &p.Connections, &p.Folders, &p.Tags, &days, &start, &end, &p.TimeZone,
		&p.Protocols, &p.Clipboard, &p.ClipboardKB, &p.FileTransfer, &p.TransferMB, &p.RecordingRequired, &p.StepUp, &p.ApprovalRequired, &p.BreakGlass,
		&p.MaxMinutes, &p.IdleMinutes, &p.ApproverGroups, &p.UpdatedBy, &at)
	p.Days = []int{}
	for _, d := range days {
		p.Days = append(p.Days, int(d))
	}
	p.Start, p.End = clock(start), clock(end)
	p.UpdatedAt = &at
	return p, err
}

func clock(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

func parseClock(s string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, e1 := strconv.Atoi(h)
	mm, e2 := strconv.Atoi(m)
	if e1 != nil || e2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// policies are the tenant's policies, enabled ones only when enabled.
func (m *Module) policies(ctx context.Context, enabled bool) ([]Policy, error) {
	q := `SELECT ` + policyColumns + ` FROM remote_policies WHERE tenant_id=$1`
	if enabled {
		q += ` AND enabled`
	}
	rows, err := m.DB.Query(ctx, q+` ORDER BY lower(name),id LIMIT `+strconv.Itoa(maxPolicies), int64(tenant.Of(ctx)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// covers reports whether a policy's scope covers c.
func (p Policy) covers(c Connection, folders map[string]Folder) bool {
	if len(p.Connections) == 0 && len(p.Folders) == 0 && len(p.Tags) == 0 {
		return true
	}
	if slices.Contains(p.Connections, c.ID) {
		return true
	}
	if c.FolderID == ServersFolder || isInventory(c.ID) {
		if slices.Contains(p.Folders, ServersFolder) {
			return true
		}
	} else {
		for _, f := range ancestors(folders, c.FolderID) {
			if slices.Contains(p.Folders, f) {
				return true
			}
		}
	}
	for _, t := range c.Tags {
		if slices.ContainsFunc(p.Tags, func(x string) bool { return strings.EqualFold(x, t) }) {
			return true
		}
	}
	return false
}

// names reports whether a policy names one of the principals.
func (p Policy) names(principals []string) bool {
	return slices.ContainsFunc(p.Principals, func(x string) bool { return slices.Contains(principals, x) })
}

// open reports whether t falls in the policy's hours.
func (p Policy) open(t time.Time) bool {
	if len(p.Days) == 0 {
		return true
	}
	loc, err := time.LoadLocation(p.TimeZone)
	if err != nil {
		// A zone this build cannot read: closed, never open by mistake.
		return false
	}
	t = t.In(loc)
	start, _ := parseClock(p.Start)
	end, _ := parseClock(p.End)
	now := t.Hour()*60 + t.Minute()
	day := int(t.Weekday())
	switch {
	case start == end:
		// The whole day.
		return slices.Contains(p.Days, day)
	case start < end:
		return slices.Contains(p.Days, day) && now >= start && now < end
	default:
		// Past midnight: the window opens on a listed day and ends the
		// next morning.
		return slices.Contains(p.Days, day) && now >= start || slices.Contains(p.Days, (day+6)%7) && now < end
	}
}

// Controls is what the policies that apply to one person and connection
// add up to: each control takes the strictest value among them.
type Controls struct {
	// Policies names the policies that apply.
	Policies          []string `json:"policies"`
	InHours           bool     `json:"inHours"`
	ProtocolAllowed   bool     `json:"protocolAllowed"`
	RecordingRequired bool     `json:"recordingRequired"`
	StepUp            bool     `json:"stepUp"`
	ApprovalRequired  bool     `json:"approvalRequired"`
	BreakGlass        bool     `json:"breakGlass"`
	Clipboard         bool     `json:"clipboard"`
	ClipboardKB       int      `json:"clipboardKb"`
	FileTransfer      bool     `json:"fileTransfer"`
	TransferMB        int      `json:"transferMb"`
	MaxMinutes        int      `json:"maxMinutes"`
	IdleMinutes       int      `json:"idleMinutes"`
	// approvers are the approver groups of the policies that require
	// approval.
	approvers []string
}

// combine adds up the policies naming the person that cover c.
func combine(list []Policy, principals []string, c Connection, folders map[string]Folder, now time.Time) Controls {
	out := Controls{InHours: true, ProtocolAllowed: true}
	first := true
	for _, p := range list {
		if !p.Enabled || !p.names(principals) || !p.covers(c, folders) {
			continue
		}
		out.Policies = append(out.Policies, p.Name)
		out.InHours = out.InHours && p.open(now)
		if len(p.Protocols) > 0 && !slices.Contains(p.Protocols, c.Protocol) {
			out.ProtocolAllowed = false
		}
		out.RecordingRequired = out.RecordingRequired || p.RecordingRequired
		out.StepUp = out.StepUp || p.StepUp
		if p.ApprovalRequired {
			out.ApprovalRequired = true
			out.approvers = append(out.approvers, p.ApproverGroups...)
		}
		out.BreakGlass = out.BreakGlass || p.BreakGlass
		if first {
			out.Clipboard, out.ClipboardKB, out.FileTransfer, out.TransferMB = p.Clipboard, p.ClipboardKB, p.FileTransfer, p.TransferMB
		} else {
			out.Clipboard = out.Clipboard && p.Clipboard
			out.FileTransfer = out.FileTransfer && p.FileTransfer
			out.ClipboardKB = min(out.ClipboardKB, p.ClipboardKB)
			out.TransferMB = min(out.TransferMB, p.TransferMB)
		}
		out.MaxMinutes = minSet(out.MaxMinutes, p.MaxMinutes)
		out.IdleMinutes = minSet(out.IdleMinutes, p.IdleMinutes)
		first = false
	}
	if !out.Clipboard {
		out.ClipboardKB = 0
	}
	if !out.FileTransfer {
		out.TransferMB = 0
	}
	slices.Sort(out.approvers)
	out.approvers = slices.Compact(out.approvers)
	return out
}

// minSet is the smaller of two limits where 0 means none.
func minSet(a, b int) int {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	}
	return min(a, b)
}

// validatePolicy checks and normalises a policy an administrator saves.
func (m *Module) validatePolicy(ctx context.Context, p *Policy) error {
	var ok bool
	if p.Name, ok = cleanText(p.Name, maxName); !ok || p.Name == "" {
		return errors.New("Enter a name of up to 80 characters, without control characters")
	}
	if p.Description, ok = cleanText(p.Description, maxDescription); !ok {
		return errors.New("Use a description of up to 500 characters, without control characters")
	}
	if len(p.Principals) == 0 || len(p.Principals) > maxPolicyPrincipals {
		return fmt.Errorf("Name between 1 and %d people or groups", maxPolicyPrincipals)
	}
	seen := map[string]bool{}
	principals := []string{}
	for _, pr := range p.Principals {
		norm, err := m.checkPrincipal(ctx, pr)
		if err != nil {
			return err
		}
		if !seen[norm] {
			seen[norm] = true
			principals = append(principals, norm)
		}
	}
	p.Principals = principals
	if len(p.Connections)+len(p.Folders)+len(p.Tags) > maxPolicyScope {
		return fmt.Errorf("Cover up to %d connections, folders and tags", maxPolicyScope)
	}
	conns := []string{}
	for _, id := range p.Connections {
		id = strings.TrimSpace(id)
		if _, err := m.one(ctx, id); err != nil {
			return errors.New("Choose connections that exist")
		}
		if !slices.Contains(conns, id) {
			conns = append(conns, id)
		}
	}
	p.Connections = conns
	folders := []string{}
	for _, id := range p.Folders {
		id = strings.ToLower(strings.TrimSpace(id))
		if id != ServersFolder && (!anyUUID.MatchString(id) || !m.folderExists(ctx, id)) {
			return errors.New("Choose folders that exist")
		}
		if !slices.Contains(folders, id) {
			folders = append(folders, id)
		}
	}
	p.Folders = folders
	tags := []string{}
	for _, t := range p.Tags {
		t, ok := cleanText(t, maxTag)
		if !ok || t == "" {
			return errors.New("Use tags of up to 40 characters, without control characters")
		}
		if !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	p.Tags = tags
	days := []int{}
	for _, d := range p.Days {
		if d < 0 || d > 6 {
			return errors.New("Choose days from Sunday to Saturday")
		}
		if !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	slices.Sort(days)
	p.Days = days
	if p.Start == "" {
		p.Start = "00:00"
	}
	if p.End == "" {
		p.End = "00:00"
	}
	if _, ok := parseClock(p.Start); !ok {
		return errors.New("Enter the start time as HH:MM")
	}
	if _, ok := parseClock(p.End); !ok {
		return errors.New("Enter the end time as HH:MM")
	}
	if p.TimeZone = strings.TrimSpace(p.TimeZone); p.TimeZone == "" {
		p.TimeZone = "UTC"
	}
	if !zoneName.MatchString(p.TimeZone) || strings.Contains(p.TimeZone, "..") {
		return errors.New("Choose a time zone such as Europe/Amsterdam")
	}
	if _, err := time.LoadLocation(p.TimeZone); err != nil || p.TimeZone == "Local" {
		return errors.New("Choose a time zone such as Europe/Amsterdam")
	}
	protos := []string{}
	for _, pr := range p.Protocols {
		if _, ok := protocols[pr]; !ok {
			return errors.New("Choose protocols from SSH, SFTP, RDP, VNC and Telnet")
		}
		if !slices.Contains(protos, pr) {
			protos = append(protos, pr)
		}
	}
	p.Protocols = protos
	switch {
	case p.ClipboardKB < 0 || p.ClipboardKB > maxClipboardKB:
		return fmt.Errorf("Limit the clipboard to between 0 and %d KB", maxClipboardKB)
	case p.TransferMB < 0 || p.TransferMB > maxTransferMB:
		return fmt.Errorf("Limit file transfers to between 0 and %d MB", maxTransferMB)
	case p.Clipboard && p.ClipboardKB == 0:
		return errors.New("Set how much the clipboard may carry")
	case p.FileTransfer && p.TransferMB == 0:
		return errors.New("Set how large a transferred file may be")
	case p.MaxMinutes < 0 || p.MaxMinutes > maxSessionMinutes || p.IdleMinutes < 0 || p.IdleMinutes > maxSessionMinutes:
		return fmt.Errorf("Limit sessions to between 0 (no limit) and %d minutes", maxSessionMinutes)
	}
	if !p.Clipboard {
		p.ClipboardKB = 0
	}
	if !p.FileTransfer {
		p.TransferMB = 0
	}
	if len(p.ApproverGroups) > maxApproverGroups {
		return fmt.Errorf("Name up to %d approver groups", maxApproverGroups)
	}
	groups := []string{}
	for _, g := range p.ApproverGroups {
		g, ok := cleanText(g, maxName)
		if !ok || g == "" {
			return errors.New("Name approver groups by their names, without control characters")
		}
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	p.ApproverGroups = groups
	if len(groups) > 0 {
		set, err := m.accessSettings(ctx)
		if err != nil {
			return err
		}
		if set.ApprovalWorkspace == "" {
			return errors.New("Choose the approval workspace in Access Settings before naming approver groups")
		}
		if missing := m.missingGroups(ctx, set.ApprovalWorkspace, groups); len(missing) > 0 {
			return errors.New("The approval workspace has no group named " + strings.Join(missing, ", "))
		}
	}
	return nil
}

func (m *Module) listPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.policies(r.Context(), false)
	if err != nil {
		platform.Error(w, 500, "Could not load access policies")
		return
	}
	all := []string{}
	for _, p := range list {
		all = append(all, p.Principals...)
	}
	names := m.principalNames(r.Context(), all)
	for i := range list {
		list[i].PrincipalNames = map[string]string{}
		for _, pr := range list[i].Principals {
			list[i].PrincipalNames[pr] = names[pr]
		}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Policy
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if err := m.validatePolicy(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	start, _ := parseClock(in.Start)
	end, _ := parseClock(in.End)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the access policy")
		return
	}
	defer tx.Rollback(ctx)
	t := int64(tenant.Of(ctx))
	var before any
	args := []any{in.Name, in.Description, in.Enabled, in.Principals, in.Connections, in.Folders, in.Tags, in.Days, start, end, in.TimeZone, in.Protocols,
		in.Clipboard, in.ClipboardKB, in.FileTransfer, in.TransferMB, in.RecordingRequired, in.StepUp, in.ApprovalRequired, in.BreakGlass,
		in.MaxMinutes, in.IdleMinutes, in.ApproverGroups, platform.CurrentUser(r).Username, t}
	status := 200
	if id == "" {
		var n int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM remote_policies WHERE tenant_id=$1`, t).Scan(&n); err != nil {
			platform.Error(w, 500, "Could not save the access policy")
			return
		}
		if n >= maxPolicies {
			platform.Error(w, 409, fmt.Sprintf("Remove a policy first: up to %d are kept", maxPolicies))
			return
		}
		err = tx.QueryRow(ctx, `INSERT INTO remote_policies(name,description,enabled,principals,connections,folders,tags,days,start_minute,end_minute,time_zone,protocols,
 clipboard,clipboard_kb,file_transfer,transfer_mb,recording_required,step_up,approval_required,break_glass,max_minutes,idle_minutes,approver_groups,updated_by,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25) RETURNING id::text`, args...).Scan(&id)
		status = 201
	} else {
		old, gerr := scanPolicy(tx.QueryRow(ctx, `SELECT `+policyColumns+` FROM remote_policies WHERE id::text=$1 AND tenant_id=$2 FOR UPDATE`, id, t))
		if gerr != nil {
			platform.Error(w, 404, "Access policy not found")
			return
		}
		before = old
		_, err = tx.Exec(ctx, `UPDATE remote_policies SET name=$1,description=$2,enabled=$3,principals=$4,connections=$5,folders=$6,tags=$7,days=$8,start_minute=$9,
 end_minute=$10,time_zone=$11,protocols=$12,clipboard=$13,clipboard_kb=$14,file_transfer=$15,transfer_mb=$16,recording_required=$17,step_up=$18,
 approval_required=$19,break_glass=$20,max_minutes=$21,idle_minutes=$22,approver_groups=$23,updated_by=$24,updated_at=now() WHERE tenant_id=$25 AND id::text=$26`, append(args, id)...)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the access policy")
		return
	}
	in.ID = id
	action := "remote.policy.update"
	if status == 201 {
		action = "remote.policy.create"
	}
	if err = platform.AuditTx(ctx, tx, r, action, "remote-policy:"+id, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the access policy")
		return
	}
	// A policy that now requires recording applies to sessions already open.
	m.applyRules(context.WithoutCancel(ctx))
	platform.JSON(w, status, map[string]string{"id": id})
}

func (m *Module) removePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the access policy")
		return
	}
	defer tx.Rollback(ctx)
	before, err := scanPolicy(tx.QueryRow(ctx, `DELETE FROM remote_policies WHERE id::text=$1 AND tenant_id=$2 RETURNING `+policyColumns, r.PathValue("id"), int64(tenant.Of(ctx))))
	if err != nil {
		platform.Error(w, 404, "Access policy not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.policy.delete", "remote-policy:"+before.ID, "success", before, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the access policy")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
