package compliance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Baseline is an approved snapshot of a server's packages, users,
// privileged groups, sudo rules, listening ports, enabled units, SSH keys
// and firewall, which later scans are compared with.
type Baseline struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Selector    Selector            `json:"selector"`
	Snapshot    map[string][]string `json:"snapshot"`
	Allow       map[string][]string `json:"allow"`
	Source      string              `json:"sourceEnvironmentId,omitempty"`
	Status      string              `json:"status"`
	CreatedBy   string              `json:"createdBy"`
	ApprovedBy  string              `json:"approvedBy,omitempty"`
	ApprovedAt  *time.Time          `json:"approvedAt,omitempty"`
	Version     int                 `json:"version"`
	Differences int                 `json:"differences"`
}

// BaselineInput creates a baseline from a server's current facts.
type BaselineInput struct {
	Name        string              `json:"name"`
	Environment string              `json:"environmentId"`
	Selector    Selector            `json:"selector"`
	Allow       map[string][]string `json:"allow"`
}

// BaselineAccept accepts drift items into a baseline.
type BaselineAccept struct {
	Drift []string `json:"drift"`
}

// baselineSections are the parts of a snapshot, in the order shown.
var baselineSections = []string{"packages", "users", "privileged", "sudoers", "ports", "units", "keys", "firewall"}

// Snapshot normalizes facts into sorted entries per section: an entry is
// "<name>" plus, after " = ", what may change ("openssl = 3.0.15").
func Snapshot(facts map[string]any) map[string][]string {
	out := map[string][]string{}
	for _, s := range baselineSections {
		out[s] = []string{}
	}
	if pk, ok := facts["packages"].(map[string]any); ok {
		for name, v := range pk {
			out["packages"] = append(out["packages"], name+" = "+fmt.Sprint(v))
		}
	}
	if users, ok := facts["users"].([]any); ok {
		for _, raw := range users {
			u, _ := raw.(map[string]any)
			out["users"] = append(out["users"], fmt.Sprint(u["name"])+" = uid "+fmt.Sprint(u["uid"])+" "+fmt.Sprint(u["shell"]))
		}
	}
	if groups, ok := facts["groups"].(map[string]any); ok {
		for _, g := range []string{"sudo", "wheel", "admin", "docker", "root", "adm", "Administrators", "Backup Operators", "Remote Desktop Users", "Hyper-V Administrators", "Remote Management Users"} {
			for _, member := range asStrings(groups[g]) {
				out["privileged"] = append(out["privileged"], g+":"+member)
			}
		}
	}
	if rules, ok := facts["sudoers"].([]any); ok {
		for _, raw := range rules {
			r, _ := raw.(map[string]any)
			np := ""
			if b, _ := r["nopasswd"].(bool); b {
				np = " NOPASSWD"
			}
			out["sudoers"] = append(out["sudoers"], fmt.Sprint(r["who"])+" -> "+fmt.Sprint(r["runas"])+" "+fmt.Sprint(r["commands"])+np)
		}
	}
	if ports, ok := facts["ports"].([]any); ok {
		for _, raw := range ports {
			p, _ := raw.(map[string]any)
			entry := fmt.Sprint(p["proto"]) + "/" + fmt.Sprint(p["port"]) + " = " + fmt.Sprint(p["process"])
			if !slices.Contains(out["ports"], entry) {
				out["ports"] = append(out["ports"], entry)
			}
		}
	}
	if units, ok := facts["units"].(map[string]any); ok {
		out["units"] = append(out["units"], asStrings(units["enabled"])...)
	}
	if keys, ok := facts["keys"].([]any); ok {
		for _, raw := range keys {
			k, _ := raw.(map[string]any)
			out["keys"] = append(out["keys"], fmt.Sprint(k["user"])+" "+fmt.Sprint(k["type"])+" "+fmt.Sprint(k["fingerprint"]))
		}
	}
	if fw, ok := facts["firewall"].(map[string]any); ok {
		if chains, ok := fw["chains"].([]any); ok {
			for _, raw := range chains {
				c, _ := raw.(map[string]any)
				out["firewall"] = append(out["firewall"], fmt.Sprint(c["table"])+" "+fmt.Sprint(c["chain"])+" = "+fmt.Sprint(c["policy"]))
			}
		}
	}
	for _, s := range baselineSections {
		sort.Strings(out[s])
	}
	return out
}

func entryName(e string) string {
	name, _, _ := strings.Cut(e, " = ")
	return name
}

func allowed(patterns []string, entry string) bool {
	for _, p := range patterns {
		if prefix, ok := strings.CutSuffix(p, "*"); ok && strings.HasPrefix(entry, prefix) || p == entry || p == entryName(entry) {
			return true
		}
	}
	return false
}

// readSections is Snapshot of only the sections the facts can speak for: a
// scan reads the facts its benchmarks need, and reading one may fail.
func readSections(facts map[string]any) map[string][]string {
	out := Snapshot(facts)
	for _, section := range baselineSections {
		family := section
		if section == "privileged" {
			family = "groups"
		}
		if _, ok := facts[family]; !ok {
			delete(out, section)
		}
	}
	return out
}

// CompareBaseline lists how current facts differ from a baseline, in the
// sections that were read.
func CompareBaseline(b Baseline, current map[string][]string) []DriftItem {
	items := []DriftItem{}
	for _, section := range baselineSections {
		if _, read := current[section]; !read {
			continue
		}
		want := map[string]string{}
		for _, e := range b.Snapshot[section] {
			want[entryName(e)] = e
		}
		have := map[string]string{}
		for _, e := range current[section] {
			have[entryName(e)] = e
		}
		names := []string{}
		for n := range want {
			names = append(names, n)
		}
		for n := range have {
			if _, ok := want[n]; !ok {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			w, inWant := want[n]
			h, inHave := have[n]
			key := section + " " + n
			switch {
			case inWant && !inHave:
				if !allowed(b.Allow[section], w) {
					items = append(items, DriftItem{Key: key, Kind: "missing", Desired: w, Actual: ""})
				}
			case !inWant && inHave:
				if !allowed(b.Allow[section], h) {
					items = append(items, DriftItem{Key: key, Kind: "extra", Desired: "", Actual: h})
				}
			case w != h:
				if !allowed(b.Allow[section], h) {
					items = append(items, DriftItem{Key: key, Kind: "changed", Desired: w, Actual: h, Diff: "- " + w + "\n+ " + h})
				}
			}
		}
	}
	return items
}

const baselineColumns = `id::text,name,selector,snapshot,allow,COALESCE(source_environment::text,''),status,created_by,approved_by,approved_at,version`

func scanBaseline(row pgx.Row) (Baseline, error) {
	var b Baseline
	var sel, snap, allow []byte
	err := row.Scan(&b.ID, &b.Name, &sel, &snap, &allow, &b.Source, &b.Status, &b.CreatedBy, &b.ApprovedBy, &b.ApprovedAt, &b.Version)
	if err == nil {
		_ = json.Unmarshal(sel, &b.Selector)
		b.Snapshot = map[string][]string{}
		_ = json.Unmarshal(snap, &b.Snapshot)
		b.Allow = map[string][]string{}
		_ = json.Unmarshal(allow, &b.Allow)
	}
	return b, err
}

func (m *Module) loadBaselines(ctx context.Context) ([]Baseline, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Baseline{}
	for rows.Next() {
		b, err := scanBaseline(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// baselineFor is the approved baseline that selects a server: one made
// from the server itself wins over a group or tag baseline.
func (m *Module) baselineFor(ctx context.Context, server AssetInfo) (Baseline, bool) {
	list, err := m.loadBaselines(ctx)
	if err != nil {
		return Baseline{}, false
	}
	var found *Baseline
	for i := range list {
		b := &list[i]
		if b.Status != "approved" || !b.Selector.matches(server) {
			continue
		}
		if found == nil || (len(b.Selector.Assets) > 0 && len(found.Selector.Assets) == 0) {
			found = b
		}
	}
	if found == nil {
		return Baseline{}, false
	}
	return *found, true
}

// compareBaseline is run after each server scan.
func (m *Module) compareBaseline(ctx context.Context, server AssetInfo, facts map[string]any, jobID string, out io.Writer) error {
	b, ok := m.baselineFor(ctx, server)
	if !ok {
		return nil
	}
	current := readSections(facts)
	if len(current) == 0 {
		return nil
	}
	items := CompareBaseline(b, current)
	// Package versions changed by reviewed host update plans or remediation
	// runs since the baseline was approved advance the baseline.
	if b.ApprovedAt != nil {
		var reviewed bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM host_package_runs WHERE environment_id::text=$1 AND status='succeeded' AND finished_at>$2)
 OR EXISTS(SELECT 1 FROM vuln_runs WHERE status IN ('succeeded','partial','no-change','needs-you','waiting-upstream','no-fix') AND finished_at>$2 AND steps::text LIKE '%'||$1||'%')`, server.Environment, *b.ApprovedAt).Scan(&reviewed)
		if reviewed && len(b.Selector.Assets) > 0 {
			kept := []DriftItem{}
			changedPackages := false
			for _, it := range items {
				if strings.HasPrefix(it.Key, "packages ") && it.Kind == "changed" {
					changedPackages = true
					continue
				}
				kept = append(kept, it)
			}
			if changedPackages {
				advanced := b.Snapshot
				advanced["packages"] = current["packages"]
				if _, err := m.DB.Exec(ctx, `UPDATE compliance_baselines SET snapshot=$2,version=version+1,approved_at=now() WHERE id::text=$1`, b.ID, jsonb(advanced)); err == nil {
					_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: "compliance.baseline.advance", Resource: b.ID, Outcome: "success",
						Details: map[string]any{"server": server.Environment, "why": "packages changed by a reviewed update or remediation run"}})
				}
				items = kept
			}
		}
	}
	fmt.Fprintf(out, "Baseline %s: %d difference(s).\n", b.Name, len(items))
	// What earlier scans found in the sections this one did not read stays.
	rows, err := m.DB.Query(ctx, `SELECT key,kind,desired,actual,diff FROM compliance_drift WHERE detector='host' AND asset=$1 AND resolved_at IS NULL ORDER BY key`, server.Key)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var it DriftItem
		if err := rows.Scan(&it.Key, &it.Kind, &it.Desired, &it.Actual, &it.Diff); err != nil {
			return err
		}
		section, _, _ := strings.Cut(it.Key, " ")
		if _, read := current[section]; !read {
			items = append(items, it)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return m.recordDrift(ctx, "host", server, items, jobID)
}

func (m *Module) baselines(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	list, err := m.loadBaselines(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load baselines")
		return
	}
	reach := reachOf(r)
	out := []Baseline{}
	for _, b := range list {
		if b.Source != "" && !reach("server", b.Source) && !platform.Everything(reach) {
			continue
		}
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM compliance_drift WHERE detector='host' AND resolved_at IS NULL`).Scan(&b.Differences)
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createBaseline(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in BaselineInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		platform.Error(w, 400, "Give the baseline a name of up to 100 characters")
		return
	}
	if in.Environment == "" || !reachOf(r)("server", in.Environment) && !platform.Everything(reachOf(r)) {
		platform.Error(w, 404, "Server not found")
		return
	}
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT facts FROM compliance_facts WHERE asset=$1`, ServerKey(in.Environment)).Scan(&raw); err != nil {
		platform.Error(w, 409, "Scan the server first; a baseline is made from its latest facts")
		return
	}
	var facts map[string]any
	_ = json.Unmarshal(raw, &facts)
	if in.Selector.empty() {
		in.Selector = Selector{Assets: []string{ServerKey(in.Environment)}}
	}
	if in.Allow == nil {
		in.Allow = map[string][]string{}
	}
	u := platform.CurrentUser(r)
	status := "pending"
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_baselines(id,name,selector,snapshot,allow,source_environment,status,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		id, in.Name, jsonb(in.Selector), jsonb(Snapshot(facts)), jsonb(in.Allow), in.Environment, status, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the baseline")
		return
	}
	platform.Audit(m.DB, r, "compliance.baseline.create", id, "success")
	b, _ := scanBaseline(m.DB.QueryRow(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines WHERE id=$1`, id))
	platform.JSON(w, 201, b)
}

func (m *Module) approveBaseline(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	b, err := scanBaseline(m.DB.QueryRow(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Baseline not found")
		return
	}
	if b.Status == "approved" {
		platform.Error(w, 409, "This baseline is approved already")
		return
	}
	if b.CreatedBy == u.Username && m.separated(ctx) {
		platform.Error(w, 403, "Duties are separated: someone else approves the baselines you create")
		return
	}
	if _, err = m.DB.Exec(ctx, `UPDATE compliance_baselines SET status='approved',approved_by=$2,approved_at=now() WHERE id=$1`, b.ID, u.Username); err != nil {
		platform.Error(w, 500, "Could not approve the baseline")
		return
	}
	platform.Audit(m.DB, r, "compliance.baseline.approve", b.ID, "success")
	b, _ = scanBaseline(m.DB.QueryRow(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines WHERE id=$1`, b.ID))
	platform.JSON(w, 200, b)
}

// separated reports whether separation of duties is on.
func (m *Module) separated(ctx context.Context) bool {
	var on bool
	_ = m.DB.QueryRow(ctx, `SELECT separate_duties FROM iam_settings LIMIT 1`).Scan(&on)
	return on
}

// acceptBaseline takes drift items into the baseline: a new version,
// pending approval unless an administrator accepts without separation of
// duties.
func (m *Module) acceptBaseline(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in BaselineAccept
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	b, err := scanBaseline(m.DB.QueryRow(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Baseline not found")
		return
	}
	reach := reachOf(r)
	changed := 0
	for _, id := range in.Drift {
		var d Drift
		if err := m.DB.QueryRow(ctx, `SELECT detector,asset,key,kind,desired,actual,COALESCE(environment_id::text,'') FROM compliance_drift WHERE id::text=$1`, id).Scan(&d.Detector, &d.Asset, &d.Key, &d.Kind, &d.Desired, &d.Actual, &d.Environment); err != nil || d.Detector != "host" || !visible(reach, d.Asset, d.Environment) {
			platform.Error(w, 400, "Only host drift of servers you may see can be accepted")
			return
		}
		section, name, _ := strings.Cut(d.Key, " ")
		list := b.Snapshot[section]
		list = slices.DeleteFunc(list, func(e string) bool { return entryName(e) == name })
		if d.Kind != "missing" {
			list = append(list, d.Actual)
		}
		sort.Strings(list)
		b.Snapshot[section] = list
		changed++
	}
	if changed == 0 {
		platform.Error(w, 400, "Name the drift items to accept")
		return
	}
	u := platform.CurrentUser(r)
	status := "pending"
	if u.Role == "admin" && !m.separated(ctx) {
		status = "approved"
	}
	if _, err = m.DB.Exec(ctx, `UPDATE compliance_baselines SET snapshot=$2,version=version+1,status=$3,approved_by=CASE WHEN $3='approved' THEN $4 ELSE '' END,
 approved_at=CASE WHEN $3='approved' THEN now() ELSE NULL END WHERE id=$1`, b.ID, jsonb(b.Snapshot), status, u.Username); err != nil {
		platform.Error(w, 500, "Could not update the baseline")
		return
	}
	if status == "approved" {
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_drift SET resolved_at=now() WHERE id::text=ANY($1)`, in.Drift)
	}
	platform.Audit(m.DB, r, "compliance.baseline.accept", b.ID, "success")
	b, _ = scanBaseline(m.DB.QueryRow(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines WHERE id=$1`, b.ID))
	platform.JSON(w, 200, b)
}

func (m *Module) removeBaseline(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `DELETE FROM compliance_baselines WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Baseline not found")
		return
	}
	platform.Audit(m.DB, r, "compliance.baseline.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
