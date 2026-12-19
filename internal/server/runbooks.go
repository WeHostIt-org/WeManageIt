package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/platform"
)

// runbookSources are what Runbooks use from other modules.
type runbookSources struct {
	db         *pgxpool.Pool
	queue      *jobs.Module
	actions    *actions.Module
	flows      *flows.Module
	procedures *procedures.Module
	incidents  *incidents.Module
	alerts     *alerts.Module
	approvals  *approvals.Module
	canRead    func(ctx context.Context, userID, kind, id string) bool
	canRun     func(ctx context.Context, u platform.User, kind, id string) bool
}

func incidentRef(i *incidents.Incident, types []string) runbooks.IncidentRef {
	ref := runbooks.IncidentRef{ID: i.ID, Number: i.Number, Title: i.Title, AlertTypes: types}
	envs := map[string]bool{}
	for _, r := range i.Resources {
		ref.Resources = append(ref.Resources, [2]string{r.Kind, r.ID})
		if r.EnvironmentID != "" && !envs[r.EnvironmentID] {
			envs[r.EnvironmentID] = true
			ref.EnvironmentIDs = append(ref.EnvironmentIDs, r.EnvironmentID)
		}
		if r.AssetID != "" {
			ref.Assets = append(ref.Assets, r.AssetID)
		}
	}
	return ref
}

// wire connects Runbooks: Run steps start through the items' own
// scheduled-run paths as the person running the step (raised with a
// delegation the worker checks again), and incidents suggest Runbooks.
func (s runbookSources) wire(m *runbooks.Module) {
	m.Compile, m.Truthy = flows.Compile, flows.Truthy
	m.CanRead, m.CanRun, m.Approvals = s.canRead, s.canRun, s.approvals
	m.Prepare = s.prepare
	m.Outcome = func(ctx context.Context, ref string) (string, string, json.RawMessage) {
		return runOutcome(ctx, s.queue, s.actions, s.flows, ref)
	}
	m.Output = func(ctx context.Context, job string) string {
		j, err := s.queue.Get(ctx, job)
		if err != nil {
			return ""
		}
		return j.Output
	}
	m.Cancel = func(ctx context.Context, job string) error {
		u := platform.ContextUser(ctx)
		_, err := s.queue.Cancel(ctx, platform.User{ID: u.ID, Username: u.Username, Role: "admin"}, job)
		if errors.Is(err, jobs.ErrFinished) {
			return nil
		}
		return err
	}
	m.Incident = func(r *http.Request, ref string) (runbooks.IncidentRef, bool) {
		i, types, ok := s.incidents.ReadIncident(r, ref)
		if !ok {
			return runbooks.IncidentRef{}, false
		}
		return incidentRef(i, types), true
	}
	m.IncidentByID = func(ctx context.Context, id string) (runbooks.IncidentRef, bool) {
		i, types, ok := s.incidents.IncidentByID(ctx, id)
		if !ok {
			return runbooks.IncidentRef{}, false
		}
		return incidentRef(i, types), true
	}
	m.Responder, m.IncidentEvent = s.incidents.IsResponder, s.incidents.RunbookEvent
	s.approvals.RegisterKind("runbook", approvals.Kind{Resolved: m.ApprovalResolved})
	s.incidents.RunbookSuggestions = func(r *http.Request, i *incidents.Incident) any {
		ctx := r.Context()
		ref := incidentRef(i, s.incidents.SignalTypes(ctx, i.ID))
		return m.ForIncident(ctx, platform.CurrentUser(r), ref)
	}
	s.incidents.RunbookLink = func(ctx context.Context, i *incidents.Incident) (string, string) {
		return m.IncidentLink(ctx, incidentRef(i, s.incidents.SignalTypes(ctx, i.ID)))
	}
	s.alerts.RunbookLink = func(ctx context.Context, alerter, alertType string) (string, string) {
		name, hash := m.AlerterLink(ctx, alerter, alertType)
		if hash == "" {
			return "", ""
		}
		base := strings.TrimRight(s.actions.PublicURL(ctx), "/")
		if base == "" {
			return "", ""
		}
		return name, base + "/" + hash
	}
}

// prepare starts an Action, Flow or Procedure through its own scheduled-run
// path as the person running the step, raised with a delegation the
// worker checks again (Runbook Run steps and recovery plan steps).
func (s runbookSources) prepare(ctx context.Context, kind, id string, args map[string]any) (runbooks.Starter, error) {
	var start actions.Starter
	switch kind {
	case "action", "flow":
		prepare := s.actions.PrepareScheduled
		if kind == "flow" {
			prepare = s.flows.PrepareScheduled
		}
		st, _, err := prepare(ctx, id, args, false)
		if err != nil {
			return nil, err
		}
		start = st
	case "procedure":
		p, version, err := s.procedures.PrepareSchedule(ctx, id)
		if err != nil {
			return nil, err
		}
		start = func(ctx context.Context, tx pgx.Tx, u platform.User, _ bool) (string, string, error) {
			var current int
			if err := tx.QueryRow(ctx, `SELECT version FROM procedures WHERE id::text=$1 FOR UPDATE`, id).Scan(&current); err != nil || current != version {
				return "", "", errors.New("The Procedure changed; run the step again")
			}
			j, err := s.queue.EnqueueTx(ctx, tx, u, p.Kind, p.Resource, p.Label, p.Payload)
			return j.ID, "job:" + j.ID, err
		}
	default:
		return nil, errors.New("Unknown step kind")
	}
	return func(ctx context.Context, tx pgx.Tx, u platform.User) (string, string, error) {
		runner := u
		if u.Role != "admin" {
			ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: kind + ":" + id + ":execute", Role: u.Role})
			runner.Role = "admin"
		}
		return start(ctx, tx, runner, true)
	}, nil
}
