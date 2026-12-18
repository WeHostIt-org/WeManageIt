package cloud

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// IaC-managed servers and pools.
//
// Cloud asks Infrastructure as Code (through the hooks below, set by
// server.go, so Cloud imports no IaC code) which of its servers an IaC
// environment manages: those show a Managed By IaC badge, and the Servers
// tab filters managed and unmanaged ones.
//
// A pool with the IaC backend does not create or destroy servers itself.
// Its members are the connection's servers the environment's built-in
// state holds and whose own labels name the environment
// (wmi_environment_id, from the wmi_tags variable): state alone is the
// repository's word, not the provider's. The pool decides nothing while
// the state's index is missing or behind, or while state and Cloud
// disagree on the servers;
// when it decides to grow or shrink, it queues a plan of the environment
// with the count variable set to the new size, as the administrator who
// set the pool up. The plan is reviewed and applied in IaC through its
// Approvals and the Change Calendar; it never applies by itself, and the
// pool waits while one is pending, while an apply of the environment waits
// or runs, and after a plan that changed nothing (a repository tfvars file
// may set the variable) until its servers change.

// schemaV5 adds the IaC backend to pools.
const schemaV5 = `
ALTER TABLE cloud_pools ADD COLUMN backend text NOT NULL DEFAULT 'cloud' CHECK(backend IN ('cloud','iac')),
 ADD COLUMN iac_environment_id text NOT NULL DEFAULT '', ADD COLUMN iac_variable text NOT NULL DEFAULT '',
 ADD COLUMN iac_target text NOT NULL DEFAULT '', ADD COLUMN iac_by_id text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('cloud',5);`

// IacRef names the IaC environment that manages a server.
type IacRef struct {
	ProjectID     string `json:"projectId"`
	Project       string `json:"project"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Address       string `json:"address"`
}

// IacHooks connect Cloud to Infrastructure as Code; any may be nil (the
// edition has no IaC), which hides the badge and refuses IaC pools.
type IacHooks struct {
	// Managed maps a provider's server IDs to the environment managing
	// them, for a person in ctx who may read IaC and see the project.
	Managed func(ctx context.Context, provider string, externalIDs []string) map[string]IacRef
	// Readable says the person in ctx may see an environment's project.
	Readable func(ctx context.Context, environmentID string) bool
	// Members lists the provider's server IDs an environment's built-in
	// state holds, and whether the index is the newest state version.
	Members func(ctx context.Context, environmentID, provider string) ([]string, bool)
	// Target checks that userID may scale an environment through variable,
	// and names it.
	Target func(ctx context.Context, userID, environmentID, variable string) (string, error)
	// Pending says an autoscale plan or an apply of the environment waits.
	Pending func(ctx context.Context, environmentID string) bool
	// Settled says the newest autoscale plan asked for count from the same
	// number of servers and changed nothing.
	Settled func(ctx context.Context, environmentID, variable string, from, count int) bool
	// Plan queues a plan with variable set to count, from the servers the
	// pool counted, as userID.
	Plan func(ctx context.Context, userID, environmentID, variable string, from, count int, pool, reason string) (string, error)
}

// ErrIacPending is Plan's answer while an autoscale plan waits.
var ErrIacPending = errors.New("An autoscale plan waits in IaC")

// ErrIacRefused marks Plan's answers that stop the pool until someone saves
// it again; any other error is temporary and the pool tries again later.
var ErrIacRefused = errors.New("IaC refused the plan")

type iacRefusal struct{ error }

func (r iacRefusal) Is(target error) bool { return target == ErrIacRefused }

// IacRefused wraps an error as ErrIacRefused, keeping its message.
func IacRefused(err error) error { return iacRefusal{err} }

// labelEnvironment is the label (or tag) that names a server's IaC
// environment, written by the wmi_tags variable.
const labelEnvironment = "wmi_environment_id"

// markManaged sets ManagedBy on servers an IaC environment manages: in its
// state, and labelled with the environment by the provider.
func (m *Module) markManaged(ctx context.Context, list []Server) {
	if m.Iac.Managed == nil {
		return
	}
	by := map[string][]string{}
	for _, s := range list {
		if s.ExternalID != "" {
			by[s.Provider] = append(by[s.Provider], s.ExternalID)
		}
	}
	found := map[string]map[string]IacRef{}
	for provider, ids := range by {
		found[provider] = m.Iac.Managed(ctx, provider, ids)
	}
	for i := range list {
		ref, ok := found[list[i].Provider][list[i].ExternalID]
		if ok && list[i].ExternalID != "" && list[i].Tags[labelEnvironment] == ref.EnvironmentID {
			r := ref
			list[i].ManagedBy = &r
		}
	}
}

// filterManaged keeps the servers IaC manages (managed) or not (unmanaged).
func filterManaged(list []Server, which string) []Server {
	if which != "managed" && which != "unmanaged" {
		return list
	}
	out := []Server{}
	for _, s := range list {
		if (s.ManagedBy != nil) == (which == "managed") {
			out = append(out, s)
		}
	}
	return out
}

// providerOf is a connection's provider kind (hetzner, digitalocean).
func (m *Module) providerOf(ctx context.Context, connection string) string {
	var p string
	if m.DB == nil {
		return ""
	}
	_ = m.DB.QueryRow(ctx, `SELECT provider FROM cloud_providers WHERE id::text=$1`, connection).Scan(&p)
	return p
}

// iacMembers are the connection's live servers the pool's IaC environment
// state holds and whose labels name the environment.
func (m *Module) iacMembers(ctx context.Context, p Pool) ([]member, error) {
	if m.Iac.Members == nil {
		return nil, errors.New("IaC is not available")
	}
	ids, _ := m.Iac.Members(ctx, p.IacEnvironmentID, m.providerOf(ctx, p.ProviderID))
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,state,COALESCE(environment_id::text,''),bound,external_id,drain_at,protected OR provider_protected,volumes,created_at,origin,ownership,
 NULL::timestamptz FROM cloud_servers s WHERE provider_id::text=$1 AND external_id=ANY($2) AND state = ANY($3) AND tags->>'`+labelEnvironment+`'=$4 ORDER BY created_at DESC,id`,
		p.ProviderID, ids, liveStates, p.IacEnvironmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []member
	for rows.Next() {
		var x member
		if err := rows.Scan(&x.id, &x.name, &x.state, &x.env, &x.bound, &x.ext, &x.drainAt, &x.protected, &x.volumes, &x.createdAt, &x.origin, &x.ownership, &x.askedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// fillIac counts an IaC pool's members, which have no pool record, and
// shows its IaC target only to people who may see the environment.
func (m *Module) fillIac(ctx context.Context, p *Pool) {
	if p.Backend != "iac" {
		return
	}
	if m.Iac.Readable == nil || !m.Iac.Readable(ctx, p.IacEnvironmentID) {
		p.IacTarget = ""
	}
	list, _ := m.iacMembers(ctx, *p)
	p.Size, p.Enrolled, p.Pending, p.Draining = len(list), 0, 0, 0
	for _, x := range list {
		switch x.state {
		case "enrolled":
			p.Enrolled++
		case "requested", "creating", "booting":
			p.Pending++
		}
	}
	p.IacPending = m.Iac.Pending != nil && m.Iac.Pending(ctx, p.IacEnvironmentID)
}

// decideIac decides for an IaC pool: the same signal, thresholds,
// cooldowns and limits as a Cloud pool, but one step to a new size, never
// a drain. It decides nothing while a plan or apply waits, while the
// state's index is missing or behind, while state and Cloud disagree on
// the servers, or after a plan for the same change changed nothing.
// Scaling in needs the connection to allow destroying servers and the
// person the pool acts as to hold the Destroy Cloud Servers right.
func (m *Module) decideIac(ctx context.Context, p Pool, c Connection, list []member, now time.Time) decision {
	size := len(list)
	if m.Iac.Pending == nil || m.Iac.Plan == nil || m.Iac.Members == nil {
		return none("IaC is not available in this edition", "", size)
	}
	if m.Iac.Pending(ctx, p.IacEnvironmentID) {
		return none("Waiting for the autoscale plan, or an apply of the environment, to finish in IaC", "", size)
	}
	ids, indexed := m.Iac.Members(ctx, p.IacEnvironmentID, m.providerOf(ctx, p.ProviderID))
	if !indexed {
		return none("Waiting for the environment's built-in state to be indexed; the pool counts its servers from it", "", size)
	}
	if len(ids) != size {
		return none(fmt.Sprintf("The environment's state holds %d servers of this connection and Cloud matches %d labelled with the environment; waiting until they agree", len(ids), size), "", size)
	}
	d := m.decideIacStep(ctx, p, c, list, now)
	if d.action == "none" {
		return d
	}
	if m.Iac.Settled != nil && m.Iac.Settled(ctx, p.IacEnvironmentID, p.IacVariable, size, d.target) {
		return none(fmt.Sprintf("The last plan with %s = %d changed nothing (a tfvars file in the repository may set it); waiting until the servers change", p.IacVariable, d.target), d.signal, size)
	}
	return d
}

func (m *Module) decideIacStep(ctx context.Context, p Pool, c Connection, list []member, now time.Time) decision {
	size := len(list)
	if size < p.MinSize {
		n := min(p.MinSize-size, p.MaxStep)
		return decision{action: "out", count: n, target: size + n, reason: fmt.Sprintf("add %d: the pool has fewer than its least servers (%d)", n, p.MinSize)}
	}
	var enrolled []string
	for _, x := range list {
		if x.state == "enrolled" && x.env != "" {
			enrolled = append(enrolled, x.env)
		}
	}
	if m.Samples == nil {
		return none("Host metrics are not available in this edition", "", size)
	}
	samples, err := m.Samples(ctx, enrolled, now.Add(-time.Duration(p.SustainMinutes)*time.Minute))
	if err != nil {
		return none("Could not read the host metrics", "", size)
	}
	sig := readSignal(p, enrolled, samples, now)
	if !sig.OK || sig.Dir == 0 {
		return none(sig.Reason, sig.Text, size)
	}
	lower := strings.ToLower(sig.Reason[:1]) + sig.Reason[1:]
	if sig.Dir > 0 {
		if size >= p.MaxSize {
			return none("At the most servers: "+lower, sig.Text, size)
		}
		if p.LastOutAt != nil && now.Sub(*p.LastOutAt) < time.Duration(p.CooldownOutMinutes)*time.Minute {
			return none("Waiting after the last scale-out", sig.Text, size)
		}
		n := min(p.MaxStep, p.MaxSize-size)
		return decision{action: "out", count: n, target: size + n, signal: sig.Text, reason: fmt.Sprintf("add %d: %s", n, lower)}
	}
	switch {
	case !p.ScaleIn:
		return none("Scale-in is off: "+lower, sig.Text, size)
	case size <= p.MinSize:
		return none("At the least servers: "+lower, sig.Text, size)
	case !c.Destroy:
		return none("The connection does not allow destroying servers: "+lower, sig.Text, size)
	case m.HasRight == nil || !m.HasRight(ctx, p.iacBy, DestroyRight):
		return none("The person this pool acts as does not hold the Destroy Cloud Servers right: "+lower, sig.Text, size)
	case p.LastInAt != nil && now.Sub(*p.LastInAt) < time.Duration(p.CooldownInMinutes)*time.Minute:
		return none("Waiting after the last scale-in", sig.Text, size)
	case p.LastOutAt != nil && now.Sub(*p.LastOutAt) < time.Duration(p.CooldownInMinutes)*time.Minute:
		return none("Waiting after the last scale-out", sig.Text, size)
	}
	return decision{action: "in", count: 1, target: size - 1, signal: sig.Text, reason: "remove 1: " + lower}
}

// iacScale queues the plan an IaC pool decided on and records it. The
// evaluation is claimed first, so two Cores never both ask. A refusal (the
// person can no longer plan the environment, it is gone) stops the pool;
// a pending plan or a temporary error (a full queue, the database) waits
// for the next evaluation.
func (m *Module) iacScale(ctx context.Context, p Pool, now time.Time, d decision) {
	claimed := none("Asking IaC for a plan with "+p.IacVariable+" = "+fmt.Sprint(d.target), d.signal, p.Size)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	if ok, err := m.claimEvaluation(ctx, tx, p); err != nil || !ok {
		_ = tx.Rollback(ctx)
		return
	}
	if err = m.writeDecision(ctx, tx, p, now, claimed, []string{}); err != nil || tx.Commit(ctx) != nil {
		_ = tx.Rollback(ctx)
		return
	}
	p.EvaluatedAt = &now
	run, err := m.Iac.Plan(ctx, p.iacBy, p.IacEnvironmentID, p.IacVariable, p.Size, d.target, p.Name, d.reason)
	switch {
	case errors.Is(err, ErrIacPending):
		m.record(ctx, p, now, none("Waiting for the autoscale plan to be reviewed and applied in IaC", d.signal, p.Size), nil)
		return
	case errors.Is(err, ErrIacRefused):
		m.stopPool(ctx, p, "The IaC plan could not start: "+clip(err.Error(), 200)+"; an administrator who may plan the environment saves the pool again", "warning")
		return
	case err != nil:
		m.record(ctx, p, now, none("The IaC plan could not start this time; trying again at the next evaluation", d.signal, p.Size), nil)
		return
	}
	d.reason = fmt.Sprintf("Asked IaC for a plan with %s = %d to %s; review and apply it in IaC", p.IacVariable, d.target, d.reason)
	tx, err = m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if ok, err := m.claimEvaluation(ctx, tx, p); err != nil || !ok {
		return
	}
	if err = m.writeDecision(ctx, tx, p, now, d, []string{}); err != nil {
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: autoscaler.Username, ActorID: autoscaler.ID, Action: "cloud.pool.iac_plan", Resource: p.ID, Outcome: "success",
		Details: map[string]any{"pool": p.Name, "run": run, "target": d.target, "reason": d.reason}}); err != nil {
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err == nil {
		_ = tx.Commit(ctx)
	}
}

// iacBy is who an IaC pool's plans act as: the administrator who saved it
// last, checked when they saved it.
func iacBy(in PoolInput, userID string) string {
	if in.Backend != "iac" {
		return ""
	}
	return userID
}
