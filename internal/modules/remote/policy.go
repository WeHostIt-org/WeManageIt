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
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/terminals"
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
	// For graphical sessions (RDP and VNC): Audio plays the desktop's sound
	// in the browser, Drive maps a drive for file transfer (RDP, with
	// FileTransfer) and FixedSize keeps the desktop at the size it opened
	// with. Off by default.
	Audio     bool `json:"audio"`
	Drive     bool `json:"drive"`
	FixedSize bool `json:"fixedSize"`
	// VNCWithoutCredential lets a VNC connection without a Credential open:
	// whoever reaches such a desktop uses it. Off by default.
	VNCWithoutCredential bool `json:"vncWithoutCredential"`
	// RA5. SharedTyping lets the owner of a terminal session choose others
	// who may type in it (off by default). Commands is the command policy
	// for terminal lines. BlockedExtensions are file name extensions SFTP
	// transfers refuse; ScanFiles sends every transferred file to the
	// installation's malware scanner first. ChangeWindows are Change
	// Calendar windows its connections may be opened in (beside Days);
	// ChangeFreezes closes them while a change freeze covers their Server.
	SharedTyping      bool           `json:"sharedTyping"`
	Commands          []CommandInput `json:"commands"`
	BlockedExtensions []string       `json:"blockedExtensions"`
	ScanFiles         bool           `json:"scanFiles"`
	ChangeWindows     []string       `json:"changeWindows"`
	ChangeFreezes     bool           `json:"changeFreezes"`
	// Controls.
	RecordingRequired bool `json:"recordingRequired"`
	StepUp            bool `json:"stepUp"`
	ApprovalRequired  bool `json:"approvalRequired"`
	BreakGlass        bool `json:"breakGlass"`
	MaxMinutes        int  `json:"maxMinutes"`
	IdleMinutes       int  `json:"idleMinutes"`
	// ApproverGroups are the IDs of groups of the approval workspace whose
	// members answer access requests it covers; empty leaves them to
	// administrators. ApproverNames name them for the page.
	ApproverGroups []string          `json:"approverGroups"`
	ApproverNames  map[string]string `json:"approverNames,omitempty"`
	UpdatedBy      string            `json:"updatedBy,omitempty"`
	UpdatedAt      *time.Time        `json:"updatedAt,omitempty"`
	// Missing lists what the policy names that no longer exists: people,
	// groups, approver groups, connections and folders. A policy with
	// missing approver groups refuses requests until it is fixed.
	Missing []string `json:"missing,omitempty"`
	// loc is TimeZone, read once when the policy is loaded.
	loc *time.Location
	// rules are Commands compiled; windowOn says whether one of
	// ChangeWindows was on when the policy was loaded (policies).
	rules    []terminals.CommandRule
	windowOn bool
}

// CommandInput is one rule of a policy's command policy: a regular
// expression (RE2) and what a matching line does.
type CommandInput struct {
	Pattern string `json:"pattern"`
	Action  string `json:"action"`
}

// Command policy and file transfer limits.
const (
	maxCommandRules   = 50
	maxCommandPattern = 300
	maxExtensions     = 50
	maxChangeWindows  = 20
)

// patterns caches compiled command patterns, at most maxPatterns of them:
// a full cache starts over, so patterns saved and changed over time never
// grow it without bound.
var (
	patternsMu sync.Mutex
	patterns   = map[string]*regexp.Regexp{}
)

const maxPatterns = 2048

func compiled(pattern string) *regexp.Regexp {
	patternsMu.Lock()
	re, ok := patterns[pattern]
	patternsMu.Unlock()
	if ok {
		return re
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	patternsMu.Lock()
	if len(patterns) >= maxPatterns {
		patterns = map[string]*regexp.Regexp{}
	}
	patterns[pattern] = re
	patternsMu.Unlock()
	return re
}

func compileRules(in []CommandInput, group int) []terminals.CommandRule {
	out := []terminals.CommandRule{}
	for _, c := range in {
		re := compiled(c.Pattern)
		if re != nil {
			out = append(out, terminals.CommandRule{Pattern: c.Pattern, Action: c.Action, Group: group, Re: re})
		}
	}
	return out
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
 clipboard,clipboard_kb,file_transfer,transfer_mb,recording_required,step_up,approval_required,break_glass,max_minutes,idle_minutes,approver_groups,updated_by,updated_at,audio,drive,fixed_size,vnc_without_credential,
 shared_typing,commands,blocked_extensions,scan_files,change_windows,change_freezes`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	var days []int32
	var start, end int
	var at time.Time
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Enabled, &p.Principals, &p.Connections, &p.Folders, &p.Tags, &days, &start, &end, &p.TimeZone,
		&p.Protocols, &p.Clipboard, &p.ClipboardKB, &p.FileTransfer, &p.TransferMB, &p.RecordingRequired, &p.StepUp, &p.ApprovalRequired, &p.BreakGlass,
		&p.MaxMinutes, &p.IdleMinutes, &p.ApproverGroups, &p.UpdatedBy, &at, &p.Audio, &p.Drive, &p.FixedSize, &p.VNCWithoutCredential,
		&p.SharedTyping, &p.Commands, &p.BlockedExtensions, &p.ScanFiles, &p.ChangeWindows, &p.ChangeFreezes)
	if p.Commands == nil {
		p.Commands = []CommandInput{}
	}
	p.Days = []int{}
	for _, d := range days {
		p.Days = append(p.Days, int(d))
	}
	p.Start, p.End = clock(start), clock(end)
	p.UpdatedAt = &at
	p.loc = zone(p.TimeZone)
	return p, err
}

// zones caches time zones by name: a zone is read from the time zone
// database once, not on every check.
var zones sync.Map

// zone is a time zone by name, or nil when this build cannot read it.
func zone(name string) *time.Location {
	if v, ok := zones.Load(name); ok {
		return v.(*time.Location)
	}
	loc, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		loc = nil
	}
	zones.Store(name, loc)
	return loc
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
	windows := []string{}
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		p.rules = compileRules(p.Commands, len(out))
		windows = append(windows, p.ChangeWindows...)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Change Calendar windows are read once for every policy: a policy
	// naming windows is closed when the calendar cannot say (no Change
	// Calendar here, or it could not be read).
	if len(windows) > 0 && m.Calendar != nil {
		on, err := m.Calendar.WindowsOn(ctx, windows, m.now())
		if err == nil {
			for i := range out {
				for _, w := range out[i].ChangeWindows {
					out[i].windowOn = out[i].windowOn || on[w]
				}
			}
		}
	}
	return out, nil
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

// namesExplicitly reports whether a policy names one of the principals
// other than the Everyone group.
func (p Policy) namesExplicitly(principals []string) bool {
	return slices.ContainsFunc(p.Principals, func(x string) bool { return x != everyonePrincipal && slices.Contains(principals, x) })
}

// open reports whether t falls in the policy's hours: its weekly schedule
// and, when it names any, one of its Change Calendar windows (as loaded).
func (p Policy) open(t time.Time) bool {
	if len(p.ChangeWindows) > 0 && !p.windowOn {
		return false
	}
	if len(p.Days) == 0 {
		return true
	}
	loc := p.loc
	if loc == nil {
		loc = zone(p.TimeZone)
	}
	if loc == nil {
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
	// Requestable: a policy that names the person (not only through
	// Everyone) and covers chosen connections, folders or tags asks for
	// approval here, so they may see and request it without Connect access.
	Requestable bool `json:"requestable"`
	// BreakGlass: such a policy allows break-glass here.
	BreakGlass   bool `json:"breakGlass"`
	Clipboard    bool `json:"clipboard"`
	ClipboardKB  int  `json:"clipboardKb"`
	FileTransfer bool `json:"fileTransfer"`
	TransferMB   int  `json:"transferMb"`
	// Audio and Drive are allowed only when every policy that applies
	// allows them; FixedSize when any sets it.
	Audio     bool `json:"audio"`
	Drive     bool `json:"drive"`
	FixedSize bool `json:"fixedSize"`
	// VNCWithoutCredential needs every policy that applies to allow it.
	VNCWithoutCredential bool `json:"vncWithoutCredential"`
	MaxMinutes           int  `json:"maxMinutes"`
	IdleMinutes          int  `json:"idleMinutes"`
	// RA5: SharedTyping only when every policy that applies allows it;
	// Commands and BlockedExtensions from all of them; ScanFiles and
	// ChangeFreezes when any sets them.
	SharedTyping      bool                    `json:"sharedTyping"`
	Commands          []terminals.CommandRule `json:"-"`
	BlockedExtensions []string                `json:"blockedExtensions"`
	ScanFiles         bool                    `json:"scanFiles"`
	ChangeFreezes     bool                    `json:"changeFreezes"`
	// approvals are the sets of approvers the policies that require
	// approval ask for, one per distinct set: group IDs of the approval
	// workspace, or none for administrators. A request needs an answer
	// from each set.
	approvals [][]string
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
			set := slices.Clone(p.ApproverGroups)
			slices.Sort(set)
			set = slices.Compact(set)
			if !slices.ContainsFunc(out.approvals, func(x []string) bool { return slices.Equal(x, set) }) {
				out.approvals = append(out.approvals, set)
			}
		}
		// Only a policy that names the person and chooses what it covers
		// lets them see and ask for more than they could open.
		explicit := p.namesExplicitly(principals) && len(p.Connections)+len(p.Folders)+len(p.Tags) > 0
		out.Requestable = out.Requestable || p.ApprovalRequired && explicit
		out.BreakGlass = out.BreakGlass || p.BreakGlass && explicit
		out.FixedSize = out.FixedSize || p.FixedSize
		out.Commands = append(out.Commands, p.rules...)
		for _, e := range p.BlockedExtensions {
			if !slices.Contains(out.BlockedExtensions, e) {
				out.BlockedExtensions = append(out.BlockedExtensions, e)
			}
		}
		out.ScanFiles = out.ScanFiles || p.ScanFiles
		out.ChangeFreezes = out.ChangeFreezes || p.ChangeFreezes
		if first {
			out.Clipboard, out.ClipboardKB, out.FileTransfer, out.TransferMB = p.Clipboard, p.ClipboardKB, p.FileTransfer, p.TransferMB
			out.Audio, out.Drive = p.Audio, p.Drive
			out.VNCWithoutCredential = p.VNCWithoutCredential
			out.SharedTyping = p.SharedTyping
		} else {
			out.VNCWithoutCredential = out.VNCWithoutCredential && p.VNCWithoutCredential
			out.SharedTyping = out.SharedTyping && p.SharedTyping
			out.Audio = out.Audio && p.Audio
			out.Drive = out.Drive && p.Drive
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
		out.Drive = false
	}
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
		p.Drive = false
	}
	if err := m.validateRA5(ctx, p); err != nil {
		return err
	}
	if len(p.ApproverGroups) > maxApproverGroups {
		return fmt.Errorf("Name up to %d approver groups", maxApproverGroups)
	}
	groups := []string{}
	for _, g := range p.ApproverGroups {
		g = strings.ToLower(strings.TrimSpace(g))
		if !anyUUID.MatchString(g) {
			return errors.New("Choose approver groups of the approval workspace")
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
		names, err := m.approverGroups(ctx, set.ApprovalWorkspace, groups)
		if err != nil {
			return err
		}
		if len(names) != len(groups) {
			return errors.New("Choose approver groups that exist in the approval workspace")
		}
	}
	// Break-glass and Approval Required let the people a policy names see
	// and ask for connections they could not open before. Break-glass gives
	// access at once, so it is never given to everyone or to every
	// connection.
	if p.BreakGlass {
		if len(p.Connections)+len(p.Folders)+len(p.Tags) == 0 {
			return errors.New("Choose the connections, folders or tags break-glass covers: it cannot cover every connection")
		}
		for _, pr := range p.Principals {
			if pr == everyonePrincipal || m.isEveryone(ctx, pr) {
				return errors.New("Break-glass cannot be given to Everyone: name the people or groups who may use it")
			}
		}
	}
	return nil
}

// isEveryone reports whether a principal is the Everyone group.
func (m *Module) isEveryone(ctx context.Context, principal string) bool {
	id, ok := strings.CutPrefix(principal, "group:")
	if !ok {
		return false
	}
	var everyone bool
	if err := m.DB.QueryRow(ctx, `SELECT everyone FROM iam_groups WHERE id::text=$1`, id).Scan(&everyone); err != nil {
		// Unknown: treated as Everyone, so break-glass is refused.
		return true
	}
	return everyone
}

// approverGroups are the names of the approval workspace's groups by ID,
// for the groups that still exist.
func (m *Module) approverGroups(ctx context.Context, workspace string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM workspace_groups WHERE workspace_id::text=$1 AND id::text=ANY($2)`, workspace, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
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
	ctx := r.Context()
	names := m.principalNames(ctx, all)
	if err := m.markMissing(ctx, list, names); err != nil {
		platform.Error(w, 500, "Could not load access policies")
		return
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
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE remote_policies SET audio=$1,drive=$2,fixed_size=$3,vnc_without_credential=$12,shared_typing=$6,commands=$7,blocked_extensions=$8,scan_files=$9,change_windows=$10,change_freezes=$11
 WHERE tenant_id=$4 AND id::text=$5`, in.Audio, in.Drive, in.FixedSize, t, id, in.SharedTyping, in.Commands, in.BlockedExtensions, in.ScanFiles, in.ChangeWindows, in.ChangeFreezes, in.VNCWithoutCredential)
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
	m.forgetGates()
	// A policy that now requires recording, or sets other limits, applies
	// to sessions already open.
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
	m.forgetGates()
	m.applyRules(context.WithoutCancel(ctx))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// markMissing names each policy's people and approver groups and lists
// what it names that no longer exists, so the page can show it.
func (m *Module) markMissing(ctx context.Context, list []Policy, names map[string]string) error {
	set, err := m.accessSettings(ctx)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, p := range list {
		ids = append(ids, p.ApproverGroups...)
	}
	groups := map[string]string{}
	if set.ApprovalWorkspace != "" {
		if groups, err = m.approverGroups(ctx, set.ApprovalWorkspace, ids); err != nil {
			return err
		}
	}
	folders, err := m.folders(ctx)
	if err != nil {
		return err
	}
	conns := map[string]bool{}
	for i := range list {
		p := &list[i]
		p.PrincipalNames, p.ApproverNames, p.Missing = map[string]string{}, map[string]string{}, []string{}
		for _, pr := range p.Principals {
			p.PrincipalNames[pr] = names[pr]
			if names[pr] == "" {
				p.Missing = append(p.Missing, "A person or group it applies to")
			}
		}
		for _, g := range p.ApproverGroups {
			if name, ok := groups[g]; ok {
				p.ApproverNames[g] = name
			} else {
				p.Missing = append(p.Missing, "An approver group")
			}
		}
		for _, id := range p.Connections {
			ok, seen := conns[id]
			if !seen {
				_, err := m.one(ctx, id)
				ok = err == nil
				conns[id] = ok
			}
			if !ok {
				p.Missing = append(p.Missing, "A connection")
			}
		}
		for _, f := range p.Folders {
			if _, ok := folders[f]; !ok && f != ServersFolder {
				p.Missing = append(p.Missing, "A folder")
			}
		}
		slices.Sort(p.Missing)
		p.Missing = slices.Compact(p.Missing)
	}
	return nil
}
