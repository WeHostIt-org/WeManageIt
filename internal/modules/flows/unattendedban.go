package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// --- Bans without an Approval --------------------------------------------------

// CrowdSec: Ban Address can ban without asking, when someone who may ban
// addresses saved the Flow that way. Their grant is for that version of the
// Flow only, and for bans within the node's limits; any other ban asks for
// an Approval as the node always did. A ban still goes through Core's own
// route, so protected addresses, the run's own rights and CrowdSec's
// approval policy hold either way.

const schemaUnattended = `
CREATE TABLE IF NOT EXISTS flow_unattended_grants (
 flow_id uuid NOT NULL REFERENCES flows(id) ON DELETE CASCADE, node_id text NOT NULL,
 version int NOT NULL, settings text NOT NULL,
 granted_by text NOT NULL, granted_by_name text NOT NULL, granted_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (flow_id, node_id));
CREATE TABLE IF NOT EXISTS flow_unattended_bans (
 flow_id uuid NOT NULL REFERENCES flows(id) ON DELETE CASCADE, node_id text NOT NULL,
 run_id text NOT NULL, path text NOT NULL, idx int NOT NULL, fingerprint text NOT NULL,
 at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (run_id, path, idx, fingerprint));
CREATE INDEX IF NOT EXISTS flow_unattended_bans_recent ON flow_unattended_bans(flow_id, node_id, at);`

const (
	defaultBansPerHour = 10
	maxBansPerHour     = 1000
	defaultLongestBan  = "24h"
	maxLongestBan      = 365 * 24 * time.Hour
)

// unattendedSpecs are the settings, shown once the switch is on.
var unattendedSpecs = []ParamSpec{
	{Name: "unattended", Label: "Ban Without an Approval", Type: "boolean", Default: false,
		Description: "Bans within the limits below run at once; any other ban still asks for an Approval. Only an administrator can save this, with a recent sign-in."},
	{Name: "maxBansPerHour", Label: "Most Bans per Hour", Type: "number", Default: defaultBansPerHour, ShowWhen: show("unattended", true),
		Description: "From 1 to 1000, counted for this node over the last hour. Empty is 10."},
	{Name: "maxDuration", Label: "Longest Ban", Type: "string", Default: defaultLongestBan, ShowWhen: show("unattended", true),
		Description: "Such as 4h or 7d, up to 365d. Empty is 24h."},
	{Name: "allowedTypes", Label: "Allowed Types", Type: "multiOptions", Options: crowdsecBanTypes, Choices: []Choice{{Value: "ban", Label: "Ban"}, {Value: "captcha", Label: "Captcha"}, {Value: "throttle", Label: "Throttle"}}, Default: []any{"ban"}, ShowWhen: show("unattended", true)},
	{Name: "allowRanges", Label: "Allow Ranges", Type: "boolean", Default: false, ShowWhen: show("unattended", true),
		Description: "Off bans single addresses only without an Approval."},
}

// banLimits are what a node may ban without an Approval.
type banLimits struct {
	PerHour int
	Longest time.Duration
	Types   []string
	Ranges  bool
}

// unattendedLimits reads the node's limits; on is false when it always asks.
// They are plain values, never expressions: what a run was given must not
// move them.
func unattendedLimits(n *Node) (l banLimits, on bool, problems []string) {
	p := n.Parameters
	flag := func(name, label string) bool {
		v, ok := p[name].(bool)
		if p[name] != nil && !ok {
			problems = append(problems, label+" is on or off, not an expression")
		}
		return v
	}
	if on = flag("unattended", "Ban Without an Approval"); !on {
		return l, false, problems
	}
	l = banLimits{PerHour: defaultBansPerHour, Types: []string{"ban"}, Ranges: flag("allowRanges", "Allow Ranges")}
	if v := p["maxBansPerHour"]; v != nil {
		f, ok := v.(float64)
		if !ok || f != math.Trunc(f) || f < 1 || f > maxBansPerHour {
			problems = append(problems, fmt.Sprintf("Most Bans per Hour is a whole number from 1 to %d", maxBansPerHour))
		}
		l.PerHour = int(f)
	}
	longest := defaultLongestBan
	if v := p["maxDuration"]; v != nil && v != "" {
		longest, _ = v.(string)
	}
	var err error
	if l.Longest, err = banDuration(longest); err != nil || l.Longest < time.Minute || l.Longest > maxLongestBan {
		problems = append(problems, "Longest Ban is from 1m to 365d, such as 4h or 7d")
	}
	if v := p["allowedTypes"]; v != nil {
		l.Types = strList(v)
		if len(l.Types) == 0 || slices.ContainsFunc(l.Types, func(t string) bool { return !slices.Contains(crowdsecBanTypes, t) }) {
			problems = append(problems, "Allowed Types are one or more of "+strings.Join(crowdsecBanTypes, ", "))
		}
	}
	return l, true, problems
}

// banDuration reads a duration as CrowdSec: Ban Address takes it: a Go
// duration, or days as 7d.
func banDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 12)
		return time.Duration(n) * 24 * time.Hour, err
	}
	return time.ParseDuration(s)
}

// outside says why a checked ban is not within the limits, or "".
func (l banLimits) outside(q crowdsecRequest) string {
	d, err := time.ParseDuration(str(q.Params["duration"]))
	switch {
	case err != nil || d > l.Longest:
		return fmt.Sprintf("%s would be banned for longer than %s", q.Value, l.Longest)
	case !slices.Contains(l.Types, str(q.Params["type"])):
		return fmt.Sprintf("the type %s is not one of the allowed types", str(q.Params["type"]))
	}
	if _, err := netip.ParseAddr(q.Value); err != nil && !l.Ranges {
		return q.Value + " is a range"
	}
	return ""
}

// unattendedNodes are a graph's nodes that ban without an Approval, with
// their settings as JSON.
func unattendedNodes(g *Graph) map[string]string {
	out := map[string]string{}
	if g == nil {
		return out
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Type != "wmi.crowdsec.ban" {
			continue
		}
		if _, on, _ := unattendedLimits(n); on {
			b, _ := json.Marshal(n.Parameters)
			out[n.ID] = string(b)
		}
	}
	return out
}

// unattendedStepUp asks for a recent sign-in before a Flow is saved whose
// nodes ban without an Approval, unless its graph stays exactly as it was
// allowed: any part of it can change what is banned. It reports false after
// answering.
func (m *Module) unattendedStepUp(w http.ResponseWriter, r *http.Request, id string, g *Graph) bool {
	want := unattendedNodes(g)
	if len(want) == 0 {
		return true
	}
	if m.StepUp == nil {
		platform.Error(w, 403, errUnattended.Message)
		return false
	}
	if id != "" && m.sameUnattended(r.Context(), id, g, want) {
		return true
	}
	return m.StepUp(w, r)
}

// sameUnattended reports whether g is the graph a Flow has now, with every
// one of the nodes in want allowed for it.
func (m *Module) sameUnattended(ctx context.Context, id string, g *Graph, want map[string]string) bool {
	f, err := m.load(ctx, "", id)
	if err != nil || f.Graph == nil {
		return false
	}
	now, _ := json.Marshal(f.Graph)
	next, _ := json.Marshal(g)
	if !bytes.Equal(now, next) {
		return false
	}
	var allowed []string
	if err = m.DB.QueryRow(ctx, `SELECT COALESCE(array_agg(node_id),'{}') FROM flow_unattended_grants WHERE flow_id::text=$1 AND version=$2`, id, f.Version).Scan(&allowed); err != nil {
		return false
	}
	for node := range want {
		if !slices.Contains(allowed, node) {
			return false
		}
	}
	return true
}

// errUnattended refuses a save by someone who cannot allow bans.
var errUnattended = &SaveError{403, "This Flow bans addresses without an Approval, so only an administrator in their own right can save it, not through delegation, an AI client or another Flow. Turn off Ban Without an Approval, or ask an administrator"}

// mayAllowUnattended reports whether u, as ctx's request, may let a Flow
// ban without an Approval: a person who may ban addresses themselves, with
// a role of their own, where a recent sign-in can be asked for.
func (m *Module) mayAllowUnattended(ctx context.Context, u platform.User) bool {
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return false
	}
	if _, flow := platform.FlowRun(ctx); flow {
		return false
	}
	if d, ok := platform.DelegationFrom(ctx); (ok && d.Role != "admin") || platform.RaisedWithoutGrant(ctx) {
		return false
	}
	return m.StepUp != nil && m.WMI != nil && m.WMI.MayBan != nil && m.WMI.MayBan(ctx, u.ID)
}

// lockUnattended makes a node's runs and the saves of its Flow take turns
// until tx ends.
func lockUnattended(ctx context.Context, tx pgx.Tx, flow, node string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.flows.unattended'),hashtext($1))`, flow+"/"+node)
	return err
}

// grantUnattended records, with the version of a Flow being saved, who let
// its nodes ban without an Approval. Every save grants anew, since any part
// of a Flow can change what is banned, so whoever saves must be able to
// allow it (mayAllowUnattended).
func (m *Module) grantUnattended(ctx context.Context, tx pgx.Tx, id string, g *Graph, u platform.User) error {
	want := unattendedNodes(g)
	if len(want) > 0 && !m.mayAllowUnattended(ctx, u) {
		return errUnattended
	}
	// A run that is deciding finishes first; the next one sees this save.
	var nodes []string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(node_id),'{}') FROM flow_unattended_grants WHERE flow_id::text=$1`, id).Scan(&nodes); err != nil {
		return err
	}
	for node := range want {
		nodes = append(nodes, node)
	}
	slices.Sort(nodes)
	for _, node := range slices.Compact(nodes) {
		if err := lockUnattended(ctx, tx, id, node); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `DELETE FROM flow_unattended_grants WHERE flow_id::text=$1 RETURNING node_id,settings`, id)
	if err != nil {
		return err
	}
	had := map[string]string{}
	for rows.Next() {
		var node, settings string
		if err = rows.Scan(&node, &settings); err != nil {
			rows.Close()
			return err
		}
		had[node] = settings
	}
	if err = rows.Err(); err != nil {
		return err
	}
	audit := func(action, node string, details map[string]any) error {
		details["node"] = node
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: id, Outcome: "success", Details: details})
	}
	for i := range nodesOf(g) {
		n := &g.Nodes[i]
		settings, on := want[n.ID]
		if !on {
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO flow_unattended_grants(flow_id,node_id,version,settings,granted_by,granted_by_name) SELECT id,$2,version,$3,$4,$5 FROM flows WHERE id::text=$1`,
			id, n.ID, settings, u.ID, u.Username); err != nil {
			return err
		}
		if had[n.ID] != settings {
			l, _, _ := unattendedLimits(n)
			if err = audit("flow.crowdsec.unattended.allow", n.Name, map[string]any{"maxBansPerHour": l.PerHour, "maxDuration": l.Longest.String(), "allowedTypes": l.Types, "allowRanges": l.Ranges}); err != nil {
				return err
			}
		}
		delete(had, n.ID)
	}
	for node := range had {
		if err = audit("flow.crowdsec.unattended.stop", node, map[string]any{}); err != nil {
			return err
		}
	}
	return nil
}

func nodesOf(g *Graph) []Node {
	if g == nil {
		return nil
	}
	return g.Nodes
}

// plannedBan is a ban Core checked, at the item it runs for.
type plannedBan struct {
	Index int
	Plan  crowdsecRequest
}

// unattended returns who let the node make these bans without an Approval,
// after counting them against its hourly limit; ok is false when it must
// ask, and the run's log says why. All of them are within the limits, or a
// person decides on all of them.
func (r *graphRun) unattended(ctx context.Context, c *NodeCall, bans []plannedBan) (by approved, ok bool, err error) {
	l, on, problems := unattendedLimits(c.Node)
	if !on {
		return by, false, nil
	}
	ask := func(why string) (approved, bool, error) {
		r.logf("%s: asks for an Approval, because %s.", c.Node.Name, why)
		return approved{}, false, nil
	}
	switch {
	case len(problems) > 0:
		return ask("its limits are not valid")
	case r.p.Test:
		return ask("this is a test run")
	case r.toolCall != "":
		return ask("an AI Agent called it")
	case strings.Contains(c.Path, ">"):
		return ask("it runs in a sub-Flow")
	case r.m.WMI.MayBan == nil:
		return ask("Core cannot check who allowed it")
	}
	// A run that asked waits for the answer, whatever changed since.
	var asked bool
	if err = r.m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM approvals WHERE kind='flow' AND run_id=$1 AND key=$2)`, r.id, c.Path+"#gate").Scan(&asked); err != nil {
		return by, false, err
	}
	if asked {
		return by, false, nil
	}
	for _, b := range bans {
		if why := l.outside(b.Plan); why != "" {
			return ask(why)
		}
	}
	tx, err := r.m.DB.Begin(ctx)
	if err != nil {
		return by, false, err
	}
	defer tx.Rollback(ctx)
	// Saving the Flow waits for this, and other runs' counts do too.
	if err = lockUnattended(ctx, tx, r.p.FlowID, c.Node.ID); err != nil {
		return by, false, err
	}
	err = tx.QueryRow(ctx, `SELECT g.granted_by,g.granted_by_name FROM flow_unattended_grants g JOIN flows f ON f.id=g.flow_id
 WHERE g.flow_id::text=$1 AND g.node_id=$2 AND g.version=$3 AND f.version=$3`, r.p.FlowID, c.Node.ID, r.p.Version).Scan(&by.ByID, &by.By)
	if err == pgx.ErrNoRows {
		return ask("the Flow changed since this run started, or nobody allowed it since the Flow was restored")
	}
	if err != nil {
		return approved{}, false, err
	}
	if !r.m.WMI.MayBan(ctx, by.ByID) {
		return ask(by.By + ", who allowed it, may no longer ban addresses")
	}
	if _, err = tx.Exec(ctx, `DELETE FROM flow_unattended_bans WHERE flow_id::text=$1 AND node_id=$2 AND at<now()-interval '1 day'`, r.p.FlowID, c.Node.ID); err != nil {
		return approved{}, false, err
	}
	for _, b := range bans {
		// A resumed run's bans are counted already.
		if _, err = tx.Exec(ctx, `INSERT INTO flow_unattended_bans(flow_id,node_id,run_id,path,idx,fingerprint,at) VALUES($1,$2,$3,$4,$5,$6,clock_timestamp()) ON CONFLICT DO NOTHING`,
			r.p.FlowID, c.Node.ID, r.id, c.Path, b.Index, b.Plan.Fingerprint); err != nil {
			return approved{}, false, err
		}
	}
	var hour int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM flow_unattended_bans WHERE flow_id::text=$1 AND node_id=$2 AND at>clock_timestamp()-interval '1 hour'`, r.p.FlowID, c.Node.ID).Scan(&hour); err != nil {
		return approved{}, false, err
	}
	if hour > l.PerHour {
		return ask(fmt.Sprintf("this would make %d bans within an hour and its limit is %d", hour, l.PerHour))
	}
	if err = tx.Commit(ctx); err != nil {
		return approved{}, false, err
	}
	r.logf("%s: bans without an Approval, as %s allowed.", c.Node.Name, by.By)
	return by, true, nil
}
