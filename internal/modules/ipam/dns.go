package ipam

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// DNS records are written through plugins with the platform's accounts, so
// zones and changes are the platform's.
const dnsSchema = `CREATE TABLE ipam_zones(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,provider text NOT NULL,zone text NOT NULL,vrf_id uuid REFERENCES ipam_vrfs(id) ON DELETE SET NULL,ttl integer NOT NULL DEFAULT 3600,
 created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL DEFAULT '');
CREATE TABLE ipam_dns_changes(id uuid PRIMARY KEY,at timestamptz NOT NULL,requested_by text NOT NULL,requested_by_id text NOT NULL,state text NOT NULL CHECK(state IN ('approval','running','applied','failed','rejected')),
 changes jsonb NOT NULL,message text NOT NULL DEFAULT '',approval_id text NOT NULL DEFAULT '',decided_by text NOT NULL DEFAULT '',finished_at timestamptz);
CREATE INDEX ipam_dns_changes_at ON ipam_dns_changes(at DESC);
`

// ApprovalKind is the kind of approvals DNS changes open.
const ApprovalKind = "network-dns"

// Provider is a plugin connection that lists DHCP leases, keeps DNS records
// or both.
type Provider struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Leases bool   `json:"leases"`
	DNS    bool   `json:"dns"`
}

// Zone is a DNS zone as a provider has it.
type Zone struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Records []Record `json:"records"`
}

// Record is a DNS record as a provider has it.
type Record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
}

// RecordChange creates a record (From is empty) or changes one that still
// holds From.
type RecordChange struct {
	Zone string `json:"zone"`
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
	TTL  int    `json:"ttl"`
}

// RecordResult is what a provider says about one change, in order.
type RecordResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// DNSZone is a zone whose records follow the plan.
type DNSZone struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	// Zone is the provider's own ID of it.
	Zone            string `json:"zone"`
	RoutingDomainID string `json:"routingDomainId"`
	TTL             int    `json:"ttl"`
}

// Drift is a record that differs from the plan.
type Drift struct {
	// Key names this difference; it changes with any part of it.
	Key  string `json:"key"`
	Zone string `json:"zone"`
	Type string `json:"type"`
	Name string `json:"name"`
	// State is missing, different or extra. Extra records are only shown:
	// nothing is ever deleted at the provider.
	State string `json:"state"`
	Have  string `json:"have"`
	Want  string `json:"want"`

	provider, zone, record string
	ttl                    int
}

// DriftReport compares every zone with the plan.
type DriftReport struct {
	Rows    []Drift  `json:"rows"`
	Matches int      `json:"matches"`
	Errors  []string `json:"errors"`
}

// DNSChange is a request to change records.
type DNSChange struct {
	ID          string         `json:"id"`
	At          time.Time      `json:"at"`
	RequestedBy string         `json:"requestedBy"`
	State       string         `json:"state"`
	Message     string         `json:"message"`
	DecidedBy   string         `json:"decidedBy"`
	FinishedAt  *time.Time     `json:"finishedAt"`
	Rows        []DNSChangeRow `json:"rows"`
}

// DNSChangeRow is one record of a request and what became of it.
type DNSChangeRow struct {
	Key    string `json:"key"`
	Zone   string `json:"zone"`
	Type   string `json:"type"`
	Name   string `json:"name"`
	From   string `json:"from"`
	To     string `json:"to"`
	Result string `json:"result"`
}

func (m *Module) zones(ctx context.Context) ([]DNSZone, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,provider,zone,COALESCE(vrf_id::text,''),ttl FROM ipam_zones ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DNSZone])
}

func bareName(s string) string { return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".")) }

func inZone(name, zone string) bool { return name == zone || strings.HasSuffix(name, "."+zone) }

// reverseName is the name of an address's PTR record.
func reverseName(a netip.Addr) string {
	b := a.AsSlice()
	parts := []string{}
	if a.Is4() {
		for i := len(b) - 1; i >= 0; i-- {
			parts = append(parts, fmt.Sprint(b[i]))
		}
		return strings.Join(parts, ".") + ".in-addr.arpa"
	}
	h := hex.EncodeToString(b)
	for i := len(h) - 1; i >= 0; i-- {
		parts = append(parts, h[i:i+1])
	}
	return strings.Join(parts, ".") + ".ip6.arpa"
}

// named is an address with a DNS name.
type named struct {
	vrf, name string
	address   netip.Addr
}

// zoneFor is the longest configured zone a name lies in.
func zoneFor(zones []DNSZone, vrf, name string) (DNSZone, bool) {
	var best DNSZone
	for _, z := range zones {
		if z.RoutingDomainID == vrf && inZone(name, z.Name) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best, best.ID != ""
}

// drift compares what the plan asks for with what providers have. have maps
// a zone's ID to its records; a zone missing from it was not read.
func drift(zones []DNSZone, list []named, have map[string][]Record) ([]Drift, int) {
	type slot struct{ zone, typ, name string }
	want := map[slot][]string{}
	byID := map[string]DNSZone{}
	for _, z := range zones {
		byID[z.ID] = z
	}
	add := func(vrf, typ, name, content string) {
		if z, ok := zoneFor(zones, vrf, name); ok {
			s := slot{z.ID, typ, name}
			if !slices.Contains(want[s], content) {
				want[s] = append(want[s], content)
			}
		}
	}
	for _, a := range list {
		if a.name == "" {
			continue
		}
		typ := "A"
		if a.address.Is6() {
			typ = "AAAA"
		}
		add(a.vrf, typ, a.name, a.address.String())
		add(a.vrf, "PTR", reverseName(a.address), a.name)
	}
	held := map[slot][]Record{}
	slots := []slot{}
	for s := range want {
		slots = append(slots, s)
	}
	for id, records := range have {
		z := byID[id]
		for _, r := range records {
			r.Type, r.Name = strings.ToUpper(strings.TrimSpace(r.Type)), bareName(r.Name)
			switch r.Type {
			case "A", "AAAA":
				a, err := ParseAddress(r.Content)
				if err != nil {
					continue
				}
				r.Content = a.String()
			case "PTR":
				r.Content = bareName(r.Content)
			default:
				continue
			}
			if !inZone(r.Name, z.Name) {
				continue
			}
			s := slot{id, r.Type, r.Name}
			if _, ok := want[s]; !ok {
				if len(held[s]) == 0 {
					slots = append(slots, s)
				}
			}
			held[s] = append(held[s], r)
		}
	}
	sort.Slice(slots, func(i, j int) bool {
		a, b := slots[i], slots[j]
		return byID[a.zone].Name+" "+a.name+" "+a.typ < byID[b.zone].Name+" "+b.name+" "+b.typ
	})
	out, matches := []Drift{}, 0
	for _, s := range slots {
		if _, read := have[s.zone]; !read {
			continue
		}
		z := byID[s.zone]
		missing, spare := []string{}, []Record{}
		for _, w := range want[s] {
			if slices.ContainsFunc(held[s], func(r Record) bool { return r.Content == w }) {
				matches++
			} else {
				missing = append(missing, w)
			}
		}
		for _, r := range held[s] {
			if !slices.Contains(want[s], r.Content) {
				spare = append(spare, r)
			}
		}
		row := func(state, had, wants, record string) {
			d := Drift{Zone: z.Name, Type: s.typ, Name: s.name, State: state, Have: had, Want: wants, provider: z.Provider, zone: z.Zone, record: record, ttl: z.TTL}
			sum := sha256.Sum256([]byte(strings.Join([]string{z.ID, z.Provider, z.Zone, s.typ, s.name, state, had, wants, record}, "\n")))
			d.Key = hex.EncodeToString(sum[:16])
			out = append(out, d)
		}
		for _, w := range missing {
			if len(spare) > 0 {
				row("different", spare[0].Content, w, spare[0].ID)
				spare = spare[1:]
				continue
			}
			row("missing", "", w, "")
		}
		for _, r := range spare {
			row("extra", r.Content, "", r.ID)
		}
	}
	return out, matches
}

func (m *Module) drift(ctx context.Context) (DriftReport, error) {
	out := DriftReport{Rows: []Drift{}, Errors: []string{}}
	zones, err := m.zones(ctx)
	if err != nil || len(zones) == 0 {
		return out, err
	}
	if m.Records == nil {
		return out, bad("No plugin that keeps DNS records is installed")
	}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(vrf_id::text,''),dns_name,host(address) FROM ipam_addresses WHERE tenant_id=1 AND dns_name<>'' AND status IN ('assigned','dhcp') ORDER BY address`)
	if err != nil {
		return out, err
	}
	list := []named{}
	for rows.Next() {
		var n named
		var text string
		if err = rows.Scan(&n.vrf, &n.name, &text); err != nil {
			break
		}
		if n.address, err = netip.ParseAddr(text); err == nil {
			list = append(list, n)
		}
	}
	rows.Close()
	if err = errors.Join(err, rows.Err()); err != nil {
		return out, err
	}
	have := map[string][]Record{}
	read := map[string][]Zone{}
	failed := map[string]bool{}
	for _, z := range zones {
		if _, ok := read[z.Provider]; !ok && !failed[z.Provider] {
			got, err := m.Records(ctx, z.Provider)
			if err != nil {
				failed[z.Provider] = true
				out.Errors = append(out.Errors, clip(z.Name+": "+err.Error(), 500))
				continue
			}
			read[z.Provider] = got
		}
		if failed[z.Provider] {
			continue
		}
		i := slices.IndexFunc(read[z.Provider], func(x Zone) bool { return x.ID == z.Zone })
		if i < 0 {
			out.Errors = append(out.Errors, z.Name+": the provider no longer lists this zone")
			continue
		}
		have[z.ID] = read[z.Provider][i].Records
		if have[z.ID] == nil {
			have[z.ID] = []Record{}
		}
	}
	out.Rows, out.Matches = drift(zones, list, have)
	return out, nil
}

// request asks to bring some differences in step. With approval it waits
// for one, otherwise the records change now.
func (m *Module) request(ctx context.Context, u platform.User, s Settings, keys []string, entry platform.AuditEntry) (DNSChange, error) {
	if len(keys) == 0 || len(keys) > 100 {
		return DNSChange{}, bad("Choose 1 to 100 records")
	}
	report, err := m.drift(ctx)
	if err != nil {
		return DNSChange{}, err
	}
	c := DNSChange{ID: platform.ID(), At: m.now(), RequestedBy: u.Username, State: "running", Rows: []DNSChangeRow{}}
	for _, key := range keys {
		i := slices.IndexFunc(report.Rows, func(d Drift) bool { return d.Key == key })
		if i < 0 || slices.ContainsFunc(c.Rows, func(r DNSChangeRow) bool { return r.Key == key }) {
			return c, clash("The records changed since you looked. Load the comparison again")
		}
		d := report.Rows[i]
		if d.State == "extra" {
			return c, bad("%s is not in the plan. Remove it at the provider, or give the address its name", d.Name)
		}
		c.Rows = append(c.Rows, DNSChangeRow{Key: d.Key, Zone: d.Zone, Type: d.Type, Name: d.Name, From: d.Have, To: d.Want})
	}
	if s.ApproveDNS {
		c.State = "approval"
	}
	rows, _ := json.Marshal(c.Rows)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return c, err
	}
	defer tx.Rollback(ctx)
	approval := ""
	if s.ApproveDNS {
		if m.OpenApproval == nil {
			return c, clash("DNS changes need an approval, and Approvals are not part of this edition. Turn the approval off in Settings")
		}
		lines := []string{}
		for _, r := range c.Rows[:min(len(c.Rows), 20)] {
			from := r.From
			if from == "" {
				from = "nothing"
			}
			lines = append(lines, fmt.Sprintf("%s %s: %s to %s", r.Type, r.Name, from, r.To))
		}
		if len(c.Rows) > 20 {
			lines = append(lines, fmt.Sprintf("and %d more", len(c.Rows)-20))
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: c.ID, Key: "change", SourceID: c.ID, SourceName: "Network Inventory",
			Title: fmt.Sprintf("Change %d DNS records", len(c.Rows)), Description: strings.Join(lines, "\n"), RequireAuth: true, DisallowSelf: true, Groups: s.ApprovalGroups, Roles: []string{"admin"}, Timeout: 7 * 24 * time.Hour, StartedBy: u})
		if err != nil {
			return c, clash("%s", err)
		}
		approval = a.ID
	}
	if _, err = tx.Exec(ctx, `INSERT INTO ipam_dns_changes(id,at,requested_by,requested_by_id,state,changes,approval_id) VALUES($1::uuid,$2,$3,$4,$5,$6::jsonb,$7)`, c.ID, c.At, u.Username, u.ID, c.State, string(rows), approval); err != nil {
		return c, err
	}
	entry.Action, entry.Resource, entry.Outcome = "ipam.dns.request", c.ID, "success"
	entry.Details = map[string]any{"records": c.Rows, "approval": s.ApproveDNS}
	if err = platform.WriteAudit(ctx, tx, entry); err != nil {
		return c, err
	}
	if err = tx.Commit(ctx); err != nil {
		return c, err
	}
	if !s.ApproveDNS {
		err = m.carryOut(context.WithoutCancel(ctx), c.ID, u.Username)
	}
	if err != nil {
		return c, err
	}
	return m.change(ctx, c.ID)
}

const changeColumns = `SELECT id::text,at,requested_by,state,message,decided_by,finished_at,changes FROM ipam_dns_changes`

func scanChange(r pgx.CollectableRow) (DNSChange, error) {
	var c DNSChange
	var rows []byte
	if err := r.Scan(&c.ID, &c.At, &c.RequestedBy, &c.State, &c.Message, &c.DecidedBy, &c.FinishedAt, &rows); err != nil {
		return c, err
	}
	return c, json.Unmarshal(rows, &c.Rows)
}

func (m *Module) change(ctx context.Context, id string) (DNSChange, error) {
	rows, err := m.DB.Query(ctx, changeColumns+` WHERE id::text=$1`, id)
	if err != nil {
		return DNSChange{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanChange)
}

func (m *Module) changes(ctx context.Context) ([]DNSChange, error) {
	rows, err := m.DB.Query(ctx, changeColumns+` ORDER BY at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanChange)
	if out == nil {
		out = []DNSChange{}
	}
	return out, err
}

// carryOut changes the records of a request that are still as they were when
// it was made. Whatever moved since is left alone.
func (m *Module) carryOut(ctx context.Context, id, by string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c, err := m.change(ctx, id)
	if err != nil {
		return err
	}
	finish := func(state, message string) error {
		rows, _ := json.Marshal(c.Rows)
		// One transaction: a change that shows as finished is audited.
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		tag, err := tx.Exec(ctx, `UPDATE ipam_dns_changes SET state=$2,message=$3,changes=$4::jsonb,finished_at=$5 WHERE id::text=$1 AND state='running'`, id, state, clip(message, 1000), string(rows), m.now())
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		outcome := "success"
		if state != "applied" {
			outcome = "failed"
		}
		if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: by, Action: "ipam.dns.apply", Resource: id, Outcome: outcome, Details: map[string]any{"records": c.Rows}}); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	report, err := m.drift(ctx)
	if err != nil {
		return finish("failed", err.Error())
	}
	byProvider := map[string][]int{}
	now := map[int]Drift{}
	for i := range c.Rows {
		j := slices.IndexFunc(report.Rows, func(d Drift) bool { return d.Key == c.Rows[i].Key })
		if j < 0 {
			c.Rows[i].Result = "Left alone: it changed since"
			continue
		}
		now[i] = report.Rows[j]
		byProvider[now[i].provider] = append(byProvider[now[i].provider], i)
	}
	failed := 0
	for provider, list := range byProvider {
		changes := []RecordChange{}
		for _, i := range list {
			d := now[i]
			changes = append(changes, RecordChange{Zone: d.zone, ID: d.record, Type: d.Type, Name: d.Name, From: d.Have, To: d.Want, TTL: d.ttl})
		}
		results, err := m.Apply(ctx, provider, id, changes)
		for n, i := range list {
			switch {
			case err != nil:
				c.Rows[i].Result = "Failed: " + clip(err.Error(), 300)
			case n >= len(results):
				c.Rows[i].Result = "Failed: the provider did not answer"
			case !results[n].OK:
				c.Rows[i].Result = "Failed: " + clip(results[n].Error, 300)
			default:
				c.Rows[i].Result = "Done"
				continue
			}
			failed++
		}
	}
	if failed > 0 {
		return finish("failed", fmt.Sprintf("%d of %d records did not change", failed, len(c.Rows)))
	}
	return finish("applied", "")
}

// ApprovalResolved carries out an approved request, or ends it.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	state, message := "rejected", a.Failure()
	if a.State == "approved" {
		state, message = "running", ""
	}
	tag, err := m.DB.Exec(ctx, `UPDATE ipam_dns_changes SET state=$2,message=$3,decided_by=$4,finished_at=CASE WHEN $2='rejected' THEN now() END WHERE id::text=$1 AND state='approval'`, a.RunID, state, clip(message, 1000), a.Responder)
	if err == nil && tag.RowsAffected() == 1 && state == "running" {
		go func() { _ = m.carryOut(context.WithoutCancel(ctx), a.RunID, a.Responder) }()
	}
}
