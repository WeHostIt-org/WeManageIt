package firewall

// Isolating a Server: during an attack, a person cuts it off from
// everything but the way to manage it. It is a firewall change like any
// other (rules.go): previewed, approved by the same policy, confirmed by
// Core once the agent can still reach it, and rolled back by the agent
// itself when it cannot. What was there before is kept and comes back when
// the Server is released.

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
)

const schemaIsolation = `
ALTER TABLE fw_rule_applications DROP CONSTRAINT IF EXISTS fw_rule_applications_kind_check;
ALTER TABLE fw_rule_applications ADD CONSTRAINT fw_rule_applications_kind_check CHECK(kind IN ('apply','remove','isolate','release'));
ALTER TABLE fw_hosts ADD COLUMN isolated_by uuid, ADD COLUMN isolation text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('firewall',21);`

// Isolation is a Server that was cut off, when and by whom.
type Isolation struct {
	ChangeID string     `json:"changeId"`
	By       string     `json:"by"`
	Since    *time.Time `json:"since"`

	digest   string
	previous *fwrules.Ruleset
}

func (m *Module) isolationOf(ctx context.Context, env string) *Isolation {
	var x Isolation
	var previous []byte
	if m.DB.QueryRow(ctx, `SELECT a.id::text,a.requested_by_name,a.finished_at,a.next_digest,a.previous FROM fw_hosts h JOIN fw_rule_applications a ON a.id=h.isolated_by
 WHERE h.environment_id::text=$1`, env).Scan(&x.ChangeID, &x.By, &x.Since, &x.digest, &previous) != nil {
		return nil
	}
	if previous != nil {
		_ = json.Unmarshal(previous, &x.previous)
	}
	return &x
}

// drift compares what is on an isolated Server with its isolation.
func (x *Isolation) drift(st *agentprotocol.ManagedState, busy bool) string {
	switch {
	case st == nil || st.Digest == "":
		return DriftUnknown
	case busy || st.Pending != nil:
		return DriftChanging
	case !st.Present:
		return DriftMissing
	case st.Digest != x.digest:
		return DriftDrifted
	}
	return DriftIsolated
}

// evaluateIsolation raises an alert when a Server that was isolated is not
// any more, and answers whether the Server is isolated at all.
func (m *Module) evaluateIsolation(ctx context.Context, env string, st *agentprotocol.ManagedState) bool {
	x := m.isolationOf(ctx, env)
	if x == nil {
		return false
	}
	d := x.drift(st, m.busy(ctx, env))
	if d == DriftUnknown || d == DriftChanging {
		return true
	}
	var before, server string
	if m.DB.QueryRow(ctx, `UPDATE fw_hosts h SET isolation=$2 FROM fw_hosts o JOIN environments e ON e.id=o.environment_id
 WHERE h.environment_id=o.environment_id AND h.environment_id::text=$1 RETURNING o.isolation,e.name`, env, d).Scan(&before, &server) != nil || before == d {
		return true
	}
	_ = live.Publish(ctx, m.DB, "/firewall/rules")
	switch {
	case d == DriftIsolated && before != "" && m.Resolve != nil:
		_ = m.Resolve(ctx, isolationAlert(env), server+" is isolated again")
	case d != DriftIsolated && m.Raise != nil:
		msg := "The rules that isolate " + server + " are gone, after a restart or because another program removed them. Release the Server, then isolate it again."
		if d == DriftDrifted {
			msg = "The rules that isolate " + server + " were changed on the Server. Release the Server, then isolate it again."
		}
		_ = m.Raise(ctx, alerts.Event{Key: isolationAlert(env), Type: alerts.FirewallDrift, Level: "critical", EnvironmentID: env, ResourceKind: "environment", ResourceID: env, ResourceName: server,
			Title: server + " is no longer isolated", Message: msg, Details: map[string]string{"drift": d}})
	}
	return true
}

func isolationAlert(env string) string { return "firewall-isolation:" + env }

// noteIsolation records, when a change is kept, whether it leaves the
// Server isolated.
func (m *Module) noteIsolation(ctx context.Context, c changeRow) {
	switch c.Kind {
	case "isolate":
		_, _ = m.DB.Exec(ctx, `UPDATE fw_hosts SET isolated_by=$2::uuid,isolation='isolated' WHERE environment_id::text=$1`, c.EnvironmentID, c.ID)
	case "release":
		_, _ = m.DB.Exec(ctx, `UPDATE fw_hosts SET isolated_by=NULL,isolation='' WHERE environment_id::text=$1`, c.EnvironmentID)
		if m.Resolve != nil {
			_ = m.Resolve(ctx, isolationAlert(c.EnvironmentID), c.Server+" was released")
		}
	}
	_ = live.Publish(ctx, m.DB, "/firewall/rules")
}

// prepareIsolation writes the rule set that isolates a Server, in the place
// where WeManageIt's rules already are, and otherwise in its own table,
// which also covers containers.
func (m *Module) prepareIsolation(ctx context.Context, p *ChangePreview, st *agentprotocol.ManagedState, env string) error {
	if len(st.Keep) == 0 {
		return refuse(409, "This Server's agent cannot isolate it yet; upgrade it")
	}
	engine, engines := st.Engine, writableEngines(st)
	if !st.Present {
		if engine = ""; !slices.Contains(engines, "") {
			if len(engines) == 0 {
				return refuse(409, "Nothing on this Server can be written to isolate it")
			}
			engine = engines[0]
		}
	}
	if !slices.Contains(engines, engine) {
		return refuse(409, fwrules.EngineName(engine)+" is not in use on this Server, or its agent cannot change it. It can write to "+engineNames(engines)+".")
	}
	// Core's address may answer in another order each time; the rules, and
	// so the preview, must not depend on it.
	keep := append(slices.Clone(p.probes), st.Keep...)
	slices.SortStableFunc(keep, func(a, b fwrules.Probe) int {
		if c := strings.Compare(a.Direction, b.Direction); c != 0 {
			return c
		}
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		if c := strings.Compare(a.Proto, b.Proto); c != 0 {
			return c
		}
		return strings.Compare(a.Remote, b.Remote)
	})
	rs, err := fwrules.Isolation(engine, keep, containerHost(ctx, m, env))
	if err != nil {
		return refuse(409, "The Server cannot be isolated: "+err.Error())
	}
	p.next, p.RuleSetName, p.ConfirmRuleSet = &rs, "Isolation", "isolate"
	return nil
}

// isolationWarnings say what isolating does, and what it does not.
func isolationWarnings(rs fwrules.Ruleset, docker bool) []string {
	out := []string{"Everything this Server serves stops being reachable, and open connections end. Only signing in from the management addresses and from where you are now, the agent's connection to Core and DNS stay."}
	for _, r := range rs.Rules {
		if r.Direction == fwrules.In && len(r.Ports) > 0 && slices.Contains(r.Remote, "0.0.0.0/0") {
			out = append(out, "No management addresses are set, so the ways to sign in stay open to everyone. Set them in the firewall settings to close it.")
			break
		}
	}
	if docker && rs.ForwardPolicy != fwrules.Drop {
		what := "Containers can still open connections of their own"
		if !filtersContainers(rs) {
			what = "Containers stay reachable on the ports Docker publishes and can still open connections of their own"
		}
		out = append(out, what+": "+fwrules.EngineName(rs.Engine)+" does not cover them. Stop them, or remove WeManageIt's rules there first, so its own table is used.")
	}
	if rs.Engine == "" {
		out = append(out, "A restart of the Server ends the isolation. You are alerted when that happens.")
	}
	return out
}
