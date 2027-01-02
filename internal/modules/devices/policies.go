package devices

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Policy says what the devices of some groups must keep to.
type Policy struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Kind is software, security, baseline or script.
	Kind      string    `json:"kind"`
	GroupIDs  []string  `json:"groupIds"`
	Spec      Spec      `json:"spec"`
	Enabled   bool      `json:"enabled"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
	// Counts are its devices by state.
	Counts map[string]int `json:"counts"`
	// Script is the Action a script policy runs.
	Script string `json:"script"`
}

// Spec is what a policy asks; a kind uses its own fields.
type Spec struct {
	// Software that must, and must not, be installed.
	Required  []Software `json:"required,omitempty"`
	Forbidden []Software `json:"forbidden,omitempty"`
	// Security.
	DiskEncryption bool `json:"diskEncryption,omitempty"`
	SecureBoot     bool `json:"secureBoot,omitempty"`
	// SecurityUpdates allows no pending security update.
	SecurityUpdates bool `json:"securityUpdates,omitempty"`
	// Restarted allows no restart waiting.
	Restarted bool `json:"restarted,omitempty"`
	// What only Windows reports: an antivirus that is on and up to date, a
	// firewall on every kind of network, and a version Microsoft still
	// gives security updates.
	Antivirus bool `json:"antivirus,omitempty"`
	Firewall  bool `json:"firewall,omitempty"`
	Supported bool `json:"supported,omitempty"`
	// ReportDays is how old a device's report may be before the policy
	// says it does not know; 7 when empty.
	ReportDays int `json:"reportDays,omitempty"`
	// ActionID is the Action a script policy runs on Server hosts, and
	// CatchUp asks to run it again on devices that missed it.
	ActionID string `json:"actionId,omitempty"`
	CatchUp  bool   `json:"catchUp,omitempty"`
}

// Software names a package, which may end in *, and the lowest version
// allowed: of a required package, or the first good one of a forbidden.
type Software struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// Finding is one thing a device does not keep to.
type Finding struct {
	What string `json:"what"`
	Have string `json:"have"`
	Want string `json:"want"`
}

// Result is how a device stands with a policy. State is compliant,
// violation, unknown or not-applicable.
type Result struct {
	PolicyID  string    `json:"policyId"`
	Policy    string    `json:"policy"`
	Kind      string    `json:"kind"`
	DeviceID  string    `json:"deviceId"`
	Device    string    `json:"device"`
	State     string    `json:"state"`
	Findings  []Finding `json:"findings"`
	Since     time.Time `json:"since"`
	CheckedAt time.Time `json:"checkedAt"`
}

// Policy states.
const (
	compliant     = "compliant"
	violation     = "violation"
	unknown       = "unknown"
	notApplicable = "not-applicable"
)

var (
	softwareName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:@/-]{0,119}\*?$`)
	softwareVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~-]{0,79}$`)
)

func (s *Spec) check(kind string) error {
	keep := Spec{ReportDays: s.ReportDays}
	if s.ReportDays == 0 {
		keep.ReportDays = 7
	}
	if keep.ReportDays < 1 || keep.ReportDays > 90 {
		return bad("A report may be 1 to 90 days old")
	}
	switch kind {
	case "software":
		if len(s.Required)+len(s.Forbidden) == 0 {
			return bad("Name software that must or must not be installed")
		}
		if len(s.Required)+len(s.Forbidden) > 200 {
			return bad("A policy names at most 200 packages")
		}
		for _, list := range [][]Software{s.Required, s.Forbidden} {
			for i := range list {
				x := &list[i]
				x.Name, x.Version = strings.TrimSpace(x.Name), strings.TrimSpace(x.Version)
				if !softwareName.MatchString(x.Name) {
					return bad("%q is not a package name. End it in * to match every name that starts with it", clean(x.Name, 60))
				}
				if x.Version != "" && !softwareVersion.MatchString(x.Version) {
					return bad("%q is not a version", clean(x.Version, 60))
				}
			}
		}
		keep.Required, keep.Forbidden = s.Required, s.Forbidden
	case "security":
		if !s.DiskEncryption && !s.SecureBoot && !s.SecurityUpdates && !s.Restarted && !s.Antivirus && !s.Firewall && !s.Supported {
			return bad("Choose what the devices must have")
		}
		keep.DiskEncryption, keep.SecureBoot, keep.SecurityUpdates, keep.Restarted = s.DiskEncryption, s.SecureBoot, s.SecurityUpdates, s.Restarted
		keep.Antivirus, keep.Firewall, keep.Supported = s.Antivirus, s.Firewall, s.Supported
	case "baseline":
	case "script":
		if !uuidPattern.MatchString(s.ActionID) {
			return bad("Choose the Action to run")
		}
		keep.ActionID, keep.CatchUp = s.ActionID, s.CatchUp
	default:
		return bad("A policy is about software, security, a baseline or a script")
	}
	*s = keep
	return nil
}

// facts is what a policy is held against.
type facts struct {
	inventory   *agentprotocol.DeviceInventoryReport
	inventoryAt *time.Time
	ownership   string
	security    *int
	restart     bool
	checkedAt   *time.Time
	drift       *Drift
	script      Script
	device      string
}

// judge holds one device to one policy. It says it does not know, rather
// than that all is well, whenever the device did not tell.
func judge(kind string, s Spec, f facts, now time.Time) (string, []Finding) {
	found := []Finding{}
	missing := false
	note := func(list *[]Finding, what, have, want string) {
		*list = append(*list, Finding{What: what, Have: have, Want: want})
	}
	lost := func(what, why string) { missing = true; note(&found, what, "", why) }
	days := s.ReportDays
	if days == 0 {
		days = 7
	}
	old := func(t *time.Time) bool { return t == nil || now.Sub(*t) > time.Duration(days)*24*time.Hour }
	var wrong []Finding
	switch kind {
	case "software":
		switch {
		case f.inventory == nil || old(f.inventoryAt):
			lost("Installed software", "The device has not reported lately")
		case slices.Contains(f.inventory.Withheld, agentprotocol.SharePackages):
			lost("Installed software", "The device does not share its packages")
		case f.inventory.Errors[agentprotocol.SharePackages] != "" || len(f.inventory.Packages) == 0:
			lost("Installed software", "The device could not list its packages")
		default:
			for _, want := range s.Required {
				best, have := "", false
				for _, p := range f.inventory.Packages {
					if matches(want.Name, p.Name) && (!have || newer(p.Version, best) > 0) {
						best, have = p.Version, true
					}
				}
				switch {
				case !have && f.inventory.Truncated:
					lost(want.Name, "The device's list of packages is cut short")
				case !have:
					note(&wrong, want.Name, "Not installed", "Installed"+from(want.Version))
				case want.Version != "" && newer(best, want.Version) < 0:
					note(&wrong, want.Name, best, want.Version+" or later")
				}
			}
			for _, no := range s.Forbidden {
				for _, p := range f.inventory.Packages {
					if matches(no.Name, p.Name) && (no.Version == "" || newer(p.Version, no.Version) < 0) {
						want := "Not installed"
						if no.Version != "" {
							want += ", or " + no.Version + " or later"
						}
						note(&wrong, p.Name, p.Version, want)
						if len(wrong) >= 100 {
							break
						}
					}
				}
			}
			if len(s.Forbidden) > 0 && f.inventory.Truncated {
				lost("Installed software", "The device's list of packages is cut short")
			}
		}
	case "security":
		if s.Antivirus || s.Firewall || s.Supported {
			switch {
			case f.inventory != nil && f.inventory.OSFamily != "windows":
				if !s.DiskEncryption && !s.SecureBoot && !s.SecurityUpdates && !s.Restarted {
					return notApplicable, []Finding{{What: "Windows security", Want: "The device does not run Windows"}}
				}
			case f.inventory == nil || old(f.inventoryAt):
				lost("Windows security", "The device has not reported lately")
			case f.inventory.Windows == nil:
				lost("Windows security", "The device could not tell")
			default:
				w := f.inventory.Windows
				if s.Antivirus {
					switch state, have := protection(w, now); state {
					case agentprotocol.SecurityOff:
						note(&wrong, "Antivirus", have, "On and up to date")
					case agentprotocol.SecurityUnknown:
						lost("Antivirus", "The device could not tell")
					}
				}
				if s.Firewall {
					if off, known := firewallOff(w); !known {
						lost("Firewall", "The device could not tell")
					} else if len(off) > 0 {
						note(&wrong, "Firewall", "Off for "+strings.Join(off, ", ")+" networks", "On")
					}
				}
				if s.Supported {
					switch up := supportOf(w, now); up.State {
					case "ended":
						note(&wrong, "Windows version", "No more security updates", "A version Microsoft supports")
					case "unknown":
						lost("Windows version", "Core does not know this version")
					}
				}
			}
		}
		if s.DiskEncryption || s.SecureBoot {
			if f.inventory == nil || old(f.inventoryAt) {
				lost("Security state", "The device has not reported lately")
			} else {
				hold := func(on bool, what, have string) {
					switch {
					case !on || have == agentprotocol.SecurityOn:
					case have == agentprotocol.SecurityOff || have == agentprotocol.SecurityPartial:
						note(&wrong, what, map[string]string{"off": "Off", "partial": "Only some disks"}[have], "On")
					default:
						lost(what, "The device could not tell")
					}
				}
				hold(s.DiskEncryption, "Disk encryption", f.inventory.Security.DiskEncryption)
				hold(s.SecureBoot, "Secure boot", f.inventory.Security.SecureBoot)
			}
		}
		if s.SecurityUpdates {
			switch {
			case f.security == nil || old(f.checkedAt):
				lost("Security updates", "Its updates were not checked lately")
			case *f.security > 0:
				note(&wrong, "Security updates", fmt.Sprintf("%d waiting", *f.security), "None waiting")
			}
		}
		if s.Restarted {
			switch {
			case f.restart:
				note(&wrong, "Restart", "Waiting", "Done")
			case old(f.inventoryAt) && old(f.checkedAt):
				lost("Restart", "The device has not reported lately")
			}
		}
	case "baseline":
		if f.ownership == "personal" {
			return notApplicable, []Finding{{What: "Baseline", Want: "Configuration files of personal devices are not read"}}
		}
		switch {
		case f.drift == nil || f.drift.At.IsZero():
			lost("Baseline", "No approved baseline covers the device, or it was never compared")
		case old(&f.drift.At):
			lost("Baseline", "The device was not compared lately")
		case f.drift.Open > 0:
			note(&wrong, "Baseline", fmt.Sprintf("%d differences", f.drift.Open), "None")
		}
	case "script":
		if f.ownership == "personal" {
			return notApplicable, []Finding{{What: f.script.Name, Want: "Scripts do not run on personal devices"}}
		}
		run, ok := f.script.Runs[f.device]
		switch {
		case !ok:
			lost(f.script.Name, fmt.Sprintf("Version %d has not run here", f.script.Version))
		case run.Status == "succeeded":
		case run.Status == "failed":
			note(&wrong, f.script.Name, first(run.Reason, "Failed"), "Succeeded")
		case run.Rejected && run.Status == "offline":
			lost(f.script.Name, fmt.Sprintf("Version %d was rejected here", f.script.Version))
		default:
			lost(f.script.Name, first(run.Reason, "It has not finished"))
		}
	}
	switch {
	case len(wrong) > 0:
		return violation, append(wrong, found...)
	case missing:
		return unknown, found
	}
	return compliant, found
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func from(version string) string {
	if version == "" {
		return ""
	}
	return ", " + version + " or later"
}

func matches(pattern, name string) bool {
	if p, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(name, p)
	}
	return pattern == name
}

// newer compares package versions the way dpkg does, which is close enough
// for RPM and apk: the epoch, then the version, then the revision after the
// last dash. In each, digits compare as numbers; elsewhere ~ comes before
// everything, the end included, and letters before other characters.
func newer(a, b string) int {
	parts := func(s string) (epoch, version, revision string) {
		version = s
		if e, rest, ok := strings.Cut(s, ":"); ok && strings.Trim(e, "0123456789") == "" {
			epoch, version = e, rest
		}
		if i := strings.LastIndexByte(version, '-'); i >= 0 {
			version, revision = version[:i], version[i+1:]
		}
		return epoch, version, revision
	}
	ea, va, ra := parts(a)
	eb, vb, rb := parts(b)
	if c := compareRuns(ea, eb); c != 0 {
		return c
	}
	if c := compareRuns(va, vb); c != 0 {
		return c
	}
	// A rule that names no revision means any of that version.
	if ra == "" || rb == "" {
		return 0
	}
	return compareRuns(ra, rb)
}

func compareRuns(a, b string) int {
	digit := func(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }
	order := func(s string) int {
		switch {
		case s == "" || digit(s):
			return 0
		case s[0] == '~':
			return -1
		case s[0]|32 >= 'a' && s[0]|32 <= 'z':
			return int(s[0])
		}
		return int(s[0]) + 256
	}
	number := func(s string) (string, string) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return strings.TrimLeft(s[:i], "0"), s[i:]
	}
	for a != "" || b != "" {
		for a != "" && !digit(a) || b != "" && !digit(b) {
			if x, y := order(a), order(b); x != y {
				return cmp.Compare(x, y)
			}
			a, b = a[1:], b[1:]
		}
		var x, y string
		x, a = number(a)
		y, b = number(b)
		if c := cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y)); c != 0 {
			return c
		}
	}
	return 0
}

const policyColumns = `p.id::text,p.name,p.description,p.kind,p.group_ids::text[],p.spec,p.enabled,p.version,p.updated_at,p.updated_by`

func scanPolicy(row pgx.Row) (Policy, error) {
	p := Policy{Counts: map[string]int{}}
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Kind, &p.GroupIDs, &p.Spec, &p.Enabled, &p.Version, &p.UpdatedAt, &p.UpdatedBy)
	return p, err
}

func (m *Module) policies(ctx context.Context) ([]Policy, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+policyColumns+` FROM device_policies p ORDER BY lower(p.name)`)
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

// evaluate holds devices to every policy that covers them; nil is all of
// them. A device that left a policy's groups loses its result.
func (m *Module) evaluate(ctx context.Context, only []string) error {
	list, err := m.policies(ctx)
	if err != nil {
		return err
	}
	groups, err := m.groups(ctx, nil)
	if err != nil {
		return err
	}
	members := map[string][]string{}
	for _, g := range groups {
		members[g.ID] = g.members
	}
	now := m.now()
	known := map[string]facts{}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,d.inventory,d.inventory_at,COALESCE(d.ownership,'company'),
 CASE WHEN COALESCE(c.result->>'error','')='' THEN (c.result->>'security')::integer END,
 COALESCE((c.result->>'rebootRequired')::boolean,false) OR COALESCE((d.inventory->'system'->>'restartNeeded')::boolean,false),c.checked_at
 FROM agents a LEFT JOIN devices d ON d.environment_id=a.id LEFT JOIN host_update_checks c ON c.environment_id=a.id WHERE NOT a.revoked AND a.approved AND ($1::text[] IS NULL OR a.id::text=ANY($1))`, only)
	if err != nil {
		return err
	}
	for rows.Next() {
		var f facts
		if err := rows.Scan(&f.device, &f.inventory, &f.inventoryAt, &f.ownership, &f.security, &f.restart, &f.checkedAt); err != nil {
			rows.Close()
			return err
		}
		known[f.device] = f
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var drift map[string]Drift
	batch := &pgx.Batch{}
	for _, p := range list {
		covered := []string{}
		var script Script
		if p.Enabled {
			for _, g := range p.GroupIDs {
				for _, d := range members[g] {
					if _, ok := known[d]; ok && !slices.Contains(covered, d) {
						covered = append(covered, d)
					}
				}
			}
		}
		if len(covered) > 0 {
			switch p.Kind {
			case "baseline":
				if drift == nil && m.Drift != nil {
					if drift, err = m.Drift(ctx); err != nil {
						return err
					}
				}
			case "script":
				script = Script{Name: "Script", Runs: map[string]ScriptRun{}}
				if m.Script != nil {
					if s, err := m.Script(ctx, p.Spec.ActionID); err == nil {
						script = s
					} else if ctx.Err() != nil {
						return ctx.Err()
					}
				}
			}
		}
		for _, d := range covered {
			f := known[d]
			f.script = script
			if x, ok := drift[d]; ok {
				f.drift = &x
			}
			state, findings := judge(p.Kind, p.Spec, f, now)
			raw, _ := json.Marshal(findings)
			batch.Queue(`INSERT INTO device_policy_results(policy_id,environment_id,state,findings,since,checked_at) SELECT $1::uuid,$2::uuid,$3,$4::jsonb,$5::timestamptz,$5::timestamptz
 WHERE EXISTS(SELECT 1 FROM device_policies WHERE id=$1::uuid AND version=$6) AND EXISTS(SELECT 1 FROM environments WHERE id=$2::uuid)
 ON CONFLICT(policy_id,environment_id) DO UPDATE SET state=EXCLUDED.state,findings=EXCLUDED.findings,checked_at=EXCLUDED.checked_at,
 since=CASE WHEN device_policy_results.state=EXCLUDED.state THEN device_policy_results.since ELSE EXCLUDED.since END`, p.ID, d, state, string(raw), now, p.Version)
		}
		batch.Queue(`DELETE FROM device_policy_results WHERE policy_id=$1::uuid AND NOT environment_id::text=ANY($2) AND ($3::text[] IS NULL OR environment_id::text=ANY($3))`, p.ID, covered, only)
	}
	if batch.Len() == 0 {
		return nil
	}
	return m.DB.SendBatch(ctx, batch).Close()
}

const resultColumns = `r.policy_id::text,p.name,p.kind,r.environment_id::text,e.name,r.state,r.findings,r.since,r.checked_at FROM device_policy_results r JOIN device_policies p ON p.id=r.policy_id JOIN environments e ON e.id=r.environment_id`

func (m *Module) results(ctx context.Context, device string) ([]Result, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+resultColumns+` WHERE r.environment_id=$1::uuid ORDER BY lower(p.name)`, device)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Result])
}

// servePolicies lists policies with how the devices the caller reaches
// stand with them.
func (m *Module) servePolicies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := m.policies(ctx)
	if err != nil {
		answer(w, err)
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT policy_id::text,environment_id::text,state FROM device_policy_results`)
	if err != nil {
		answer(w, err)
		return
	}
	type mark struct{ Policy, Device, State string }
	marks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[mark])
	if err != nil {
		answer(w, err)
		return
	}
	see, admin := reach(r, "read"), platform.CurrentUser(r).Role == "admin"
	at := map[string]int{}
	for i := range list {
		at[list[i].ID] = i
	}
	seen := map[string]bool{}
	for _, x := range marks {
		if i, ok := at[x.Policy]; ok && see(x.Device) {
			list[i].Counts[x.State]++
			seen[x.Policy] = true
		}
	}
	out := []Policy{}
	for _, p := range list {
		if admin || seen[p.ID] {
			m.nameScript(ctx, &p)
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) nameScript(ctx context.Context, p *Policy) {
	if p.Kind == "script" && m.Script != nil {
		if s, err := m.Script(ctx, p.Spec.ActionID); err == nil {
			p.Script = s.Name
		}
	}
}

// PolicyDetail is a policy with its devices.
type PolicyDetail struct {
	Policy
	Results []Result `json:"results"`
}

func (m *Module) servePolicy(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	p, err := scanPolicy(m.DB.QueryRow(ctx, `SELECT `+policyColumns+` FROM device_policies p WHERE p.id=$1::uuid`, id))
	if err != nil {
		answer(w, err)
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+resultColumns+` WHERE r.policy_id=$1::uuid ORDER BY CASE r.state WHEN 'violation' THEN 0 WHEN 'unknown' THEN 1 ELSE 2 END,lower(e.name)`, id)
	if err != nil {
		answer(w, err)
		return
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Result])
	if err != nil {
		answer(w, err)
		return
	}
	see := reach(r, "read")
	out := PolicyDetail{Policy: p, Results: []Result{}}
	for _, x := range all {
		if see(x.DeviceID) {
			out.Counts[x.State]++
			out.Results = append(out.Results, x)
		}
	}
	if platform.CurrentUser(r).Role != "admin" && len(out.Results) == 0 {
		answer(w, errGone)
		return
	}
	m.nameScript(ctx, &out.Policy)
	platform.JSON(w, 200, out)
}

// PolicyInput saves a policy.
type PolicyInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Kind        string   `json:"kind"`
	GroupIDs    []string `json:"groupIds"`
	Spec        Spec     `json:"spec"`
	Enabled     bool     `json:"enabled"`
	Version     int      `json:"version"`
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	in.Name, in.Description = clean(in.Name, 80), clean(in.Description, 500)
	err := in.Spec.check(in.Kind)
	if in.Name == "" {
		err = bad("Name the policy")
	}
	groups := []string{}
	for _, g := range in.GroupIDs {
		if !uuidPattern.MatchString(g) {
			err = bad("Choose groups from the list")
			break
		}
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	switch {
	case err != nil:
	case len(groups) == 0:
		err = bad("Choose the groups it is for")
	case id != "" && !uuidPattern.MatchString(id):
		err = errGone
	case in.Kind == "script" && m.Script != nil:
		if _, e := m.Script(ctx, in.Spec.ActionID); e != nil {
			err = bad("%s", e)
		}
	}
	if err == nil {
		var n int
		if e := m.DB.QueryRow(ctx, `SELECT count(*) FROM fleet_groups WHERE id::text=ANY($1)`, groups).Scan(&n); e != nil {
			err = e
		} else if n != len(groups) {
			err = bad("One of the groups no longer exists")
		}
	}
	if err != nil {
		answer(w, err)
		return
	}
	spec, _ := json.Marshal(in.Spec)
	created := id == ""
	if created {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO device_policies(id,name,description,kind,group_ids,spec,enabled,updated_by,updated_by_id) VALUES($1::uuid,$2,$3,$4,$5::uuid[],$6::jsonb,$7,$8,$9::uuid)`, id, in.Name, in.Description, in.Kind, groups, string(spec), in.Enabled, u.Username, u.ID)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(ctx, `UPDATE device_policies SET name=$2,description=$3,kind=$4,group_ids=$5::uuid[],spec=$6::jsonb,enabled=$7,updated_by=$8,updated_by_id=$9::uuid,updated_at=now(),version=version+1 WHERE id=$1::uuid AND version=$10`,
			id, in.Name, in.Description, in.Kind, groups, string(spec), in.Enabled, u.Username, u.ID, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			err = errStale
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		err = clash("A policy is already called %s", in.Name)
	}
	if err != nil {
		answer(w, err)
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, map[bool]string{true: "device.policy.create", false: "device.policy.update"}[created], id, "success",
		map[string]any{"name": in.Name, "kind": in.Kind, "groups": groups, "enabled": in.Enabled, "spec": in.Spec}))
	if err := m.evaluate(ctx, nil); err != nil {
		slog.ErrorContext(ctx, "Devices: policies could not be checked", "error", err)
	}
	r.SetPathValue("id", id)
	m.servePolicy(w, r)
}

func (m *Module) removePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM device_policies WHERE id=$1::uuid`, id)
	if err == nil && tag.RowsAffected() == 0 {
		err = errGone
	}
	if err != nil {
		answer(w, err)
		return
	}
	platform.Audit(m.DB, r, "device.policy.delete", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// PolicyRunInput picks the devices a script policy runs on now: missed
// ones, or all.
type PolicyRunInput struct {
	All bool `json:"all"`
}

// runPolicy starts a script policy's Action on its devices, as a host run
// that waits for its approval like any other.
func (m *Module) runPolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PolicyRunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	p, err := scanPolicy(m.DB.QueryRow(ctx, `SELECT `+policyColumns+` FROM device_policies p WHERE p.id=$1::uuid`, id))
	switch {
	case err != nil:
	case p.Kind != "script":
		err = bad("Only a script policy runs")
	case !p.Enabled:
		err = clash("The policy is off")
	case m.RunScript == nil:
		err = clash("Actions are unavailable")
	}
	if err == nil {
		err = m.evaluate(ctx, nil)
	}
	var list []string
	if err == nil {
		list, err = m.missed(ctx, p.ID, in.All)
	}
	if err == nil && len(list) == 0 {
		err = clash("Every device has run it")
	}
	if err != nil {
		answer(w, err)
		return
	}
	run, err := m.RunScript(ctx, platform.CurrentUser(r), p.Spec.ActionID, list)
	if err != nil {
		answer(w, clash("%s", err))
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "device.policy.run", p.ID, "success", map[string]any{"run": run, "devices": len(list)}))
	platform.JSON(w, 202, map[string]any{"run": run, "devices": len(list)})
}

// missed lists the devices of a script policy its script still has to run
// on.
func (m *Module) missed(ctx context.Context, policy string, all bool) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text FROM device_policy_results WHERE policy_id=$1::uuid AND state<>'not-applicable' AND ($2 OR state<>'compliant') ORDER BY 1`, policy, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// CatchUp checks the policies and catches their scripts up now, instead of
// at the next round.
func (m *Module) CatchUp(ctx context.Context) error {
	if err := m.evaluate(ctx, nil); err != nil {
		return err
	}
	return m.catchUpScripts(ctx)
}

// catchUpScripts asks to run a script again on devices that were away when
// it last ran and answer now, for policies that opted in. The run waits for
// its approval, and starts as whoever saved the policy.
func (m *Module) catchUpScripts(ctx context.Context) error {
	if m.RunScript == nil || m.Script == nil {
		return nil
	}
	list, err := m.policies(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.Kind != "script" || !p.Enabled || !p.Spec.CatchUp {
			continue
		}
		s, err := m.Script(ctx, p.Spec.ActionID)
		if err != nil {
			continue
		}
		ids, err := m.missed(ctx, p.ID, false)
		if err != nil {
			return err
		}
		again := []string{}
		for _, id := range ids {
			// Only a device the script missed: one that failed is not tried
			// again and again.
			// Nor is one asked for again that somebody rejected.
			if run, ok := s.Runs[id]; ok && run.Status == "offline" && !run.Rejected && m.Online != nil && m.Online(ctx, id) {
				again = append(again, id)
			}
		}
		if len(again) == 0 {
			continue
		}
		var u platform.User
		if err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM device_policies p JOIN users u ON u.id=p.updated_by_id AND u.status='active' AND u.role='admin' WHERE p.id=$1::uuid`, p.ID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
			continue
		}
		run, err := m.RunScript(platform.WithChangeOrigin(ctx, platform.OriginAutomation), u, p.Spec.ActionID, again)
		outcome, details := "success", map[string]any{"run": run, "devices": len(again), "catchUp": true}
		if err != nil {
			outcome, details["error"] = "failed", clean(err.Error(), 300)
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "device.policy.run", Resource: p.ID, Outcome: outcome, Details: details})
	}
	return nil
}
