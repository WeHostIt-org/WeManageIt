package secrets

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

var _ = platform.AuditSecrets("POST /api/secrets/{id}/rotate", "value")

func (m *Module) registerRotation(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secrets/{id}/rotation", m.getRotation)
	mux.HandleFunc("PUT /api/secrets/{id}/rotation", m.savePolicy)
	mux.HandleFunc("POST /api/secrets/{id}/rotate", m.rotateNow)
	mux.HandleFunc("GET /api/secret-rotations", m.listRuns)
	mux.HandleFunc("GET /api/secret-rotations/rotators", m.listRotators)
	mux.HandleFunc("GET /api/secret-rotations/{run}", m.getRun)
	mux.HandleFunc("POST /api/secret-rotations/{run}/resolve", m.resolveRun)
	mux.HandleFunc("POST /api/secret-rotations/incident", m.incident)
}

// PlanStep is one step a rotation would take.
type PlanStep struct {
	Name   string `json:"name"`
	Target string `json:"target"`
}

// Rotation is one secret's policy, what a rotation would do and its past
// runs.
type Rotation struct {
	CanRotate bool `json:"canRotate"`
	// Fields are a Credential's fields to choose from.
	Fields []string   `json:"fields"`
	Policy *Policy    `json:"policy"`
	Plan   []PlanStep `json:"plan"`
	// Overlap: the old and the new value both work for a while.
	Overlap bool  `json:"overlap"`
	Runs    []Run `json:"runs"`
}

// plan lists the steps without taking any.
func (m *Module) plan(x Secret, p Policy, r Rotator, usages []Usage) []PlanStep {
	out := []PlanStep{{"Check what uses it", ""}, {"Check the current value", ""}, {"Create the new value", ""}, {"Apply it at its source", r.Info().Label}, {"Verify the new value", ""}, {"Update " + x.SourceLabel, p.Field}}
	for _, u := range usages {
		if u.Redeploy {
			name := u.Name
			if u.Server != "" {
				name += " on " + u.Server
			}
			out = append(out, PlanStep{"Deploy again", name})
		}
	}
	return append(out, PlanStep{"Verify again", ""}, PlanStep{"Revoke the old value", ""})
}

func (m *Module) getRotation(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := Rotation{CanRotate: x.CanRotate, Plan: []PlanStep{}}
	var usages []Usage
	var err error
	if out.Fields, err = m.rotationFields(ctx, x); err == nil {
		out.Policy, err = m.policy(ctx, m.DB, x.ID)
	}
	if err == nil {
		out.Runs, err = m.runs(ctx, x.ID, 20)
	}
	if err == nil {
		usages, err = m.usagesOf(ctx, m.DB, x.ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the rotation")
		return
	}
	if out.Policy != nil {
		if how, ok := m.rotator(ctx, out.Policy.Rotator); ok {
			out.Plan, out.Overlap = m.plan(x, *out.Policy, how, usages), how.Info().Overlap
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) listRotators(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out := []RotatorInfo{}
	for _, x := range m.allRotators(r.Context()) {
		out = append(out, x.Info())
	}
	platform.JSON(w, 200, out)
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	in := Policy{EveryDays: 90, Approval: true, Batch: 1, PauseSeconds: 10}
	if !platform.Decode(w, r, &in) {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	how, known := m.rotator(r.Context(), in.Rotator)
	if in.Config == nil {
		in.Config = map[string]string{}
	}
	err := in.validate()
	switch {
	case !x.CanRotate:
		err = errGone
	case err != nil:
	case !known:
		err = errors.New("Choose how the secret is rotated")
	case how.Info().Supplied && (in.Enabled || in.OnOffboarding):
		err = errors.New("A value a person supplies cannot be rotated on a schedule")
	default:
		if err = m.checkField(r.Context(), x, in.Field, how); err == nil {
			err = checkConfig(how, in.Config)
		}
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	before, err := m.policy(ctx, m.DB, x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not save the rotation policy")
		return
	}
	// Without an approval the change is made with nobody watching.
	if !in.Approval && (before == nil || before.Approval) && !m.stepUp(w, r) {
		return
	}
	in.NextAt = nil
	if in.Enabled {
		next := m.now().Add(time.Duration(in.EveryDays) * 24 * time.Hour)
		if before != nil && before.Enabled && before.EveryDays == in.EveryDays && before.NextAt != nil {
			next = *before.NextAt
		}
		in.NextAt = &next
	}
	u := platform.CurrentUser(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO secret_rotation_policies(secret_id,enabled,every_days,rotator,config,approval,grace_minutes,batch,pause_seconds,on_offboarding,next_at,updated_by,updated_by_name,field)
 SELECT $1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$15 WHERE $14::int=0
 ON CONFLICT(secret_id) DO NOTHING`, x.ID, in.Enabled, in.EveryDays, in.Rotator, in.Config, in.Approval, in.GraceMinutes, in.Batch, in.PauseSeconds, in.OnOffboarding, in.NextAt, u.ID, u.Username, in.Version, in.Field)
		if err == nil && tag.RowsAffected() == 0 {
			tag, err = tx.Exec(ctx, `UPDATE secret_rotation_policies SET enabled=$2,every_days=$3,rotator=$4,config=$5,approval=$6,grace_minutes=$7,batch=$8,pause_seconds=$9,on_offboarding=$10,next_at=$11,
 updated_by=$12,updated_by_name=$13,field=$15,updated_at=now(),version=version+1 WHERE secret_id=$1::uuid AND version=$14`, x.ID, in.Enabled, in.EveryDays, in.Rotator, in.Config, in.Approval, in.GraceMinutes, in.Batch, in.PauseSeconds, in.OnOffboarding, in.NextAt, u.ID, u.Username, in.Version, in.Field)
			if err == nil && tag.RowsAffected() == 0 {
				return errConflict
			}
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.rotation.policy", x.Source+"/"+x.Name, "success", before, in)
	})
	if errors.Is(err, errConflict) {
		platform.Error(w, 409, "The rotation policy changed since you opened it. Reload it and try again.")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the rotation policy")
		return
	}
	saved, err := m.policy(ctx, m.DB, x.ID)
	if err != nil || saved == nil {
		platform.Error(w, 500, "Could not load the rotation policy")
		return
	}
	platform.JSON(w, 200, saved)
}

// RotateInput starts a rotation. Value is only for the Supplied Value
// rotator.
type RotateInput struct {
	Reason string `json:"reason"`
	Value  string `json:"value"`
}

func startError(w http.ResponseWriter, err error) {
	if errors.Is(err, errActive) || errors.Is(err, errGone) {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Error(w, 400, err.Error())
}

func (m *Module) rotateNow(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in RotateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := m.policy(ctx, m.DB, x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the rotation policy")
		return
	}
	if p == nil {
		platform.Error(w, 409, "Set how this secret is rotated first")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	run, err := m.start(ctx, x, *p, startInput{trigger: "manual", reason: reason, value: in.Value, user: platform.CurrentUser(r), waits: s.rotationsWait(x), self: true, record: m.requested(ctx, r, x, "manual", reason)})
	if err != nil {
		startError(w, err)
		return
	}
	platform.JSON(w, 202, run)
}

// requested audits a rotation someone started, with its run.
func (m *Module) requested(ctx context.Context, r *http.Request, x Secret, trigger, reason string) func(tx pgx.Tx) error {
	return func(tx pgx.Tx) error {
		return platform.AuditTx(ctx, tx, r, "secret.rotate.request", x.Source+"/"+x.Name, "success", nil, map[string]any{"trigger": trigger, "reason": reason})
	}
}

func (m *Module) listRuns(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out, err := m.runs(r.Context(), "", 100)
	if err != nil {
		platform.Error(w, 500, "Could not load rotations")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) loadRun(w http.ResponseWriter, r *http.Request) (Run, bool) {
	x, err := m.run(r.Context(), r.PathValue("run"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Rotation not found")
		return x, false
	}
	if err == nil {
		x.Steps, err = m.steps(r.Context(), x.ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the rotation")
		return x, false
	}
	return x, true
}

func (m *Module) getRun(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	if x, ok := m.loadRun(w, r); ok {
		platform.JSON(w, 200, x)
	}
}

// ResolveInput settles a rotation in its grace period or a stuck one:
// rollback puts the old value back, revoke ends the old value now, and
// close only forgets the values a stuck one kept.
type ResolveInput struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

func (m *Module) resolveRun(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in ResolveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err == nil && in.Action != "rollback" && in.Action != "revoke" && in.Action != "close" {
		err = errors.New("Choose rollback, revoke or close")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	run, ok := m.loadRun(w, r)
	if !ok {
		return
	}
	if run.State != "stuck" && (run.State != "grace" || in.Action == "close") {
		platform.Error(w, 409, "This rotation needs no decision")
		return
	}
	if in.Action != "close" && !run.KeepsValues {
		platform.Error(w, 409, "Core no longer has the values of this rotation. Check that the secret works, then close the rotation.")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE secret_rotation_runs SET state='running' WHERE id::text=$1 AND state=$2`, run.ID, run.State)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errConflict
		}
		if in.Action == "close" {
			_, err = tx.Exec(ctx, `UPDATE secret_rotation_runs SET state='closed',new_value='',old_value='',finished_at=now() WHERE id::text=$1`, run.ID)
		} else {
			err = m.enqueue(ctx, tx, run, in.Action, platform.CurrentUser(r))
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.rotate."+in.Action, run.Source+"/"+run.SecretName, "success", nil, map[string]any{"run": run.ID, "reason": reason})
	})
	switch {
	case errors.Is(err, errConflict):
		platform.Error(w, 409, "This rotation changed in the meantime. Reload it.")
		return
	case err != nil:
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Action == "close" && m.Resolve != nil {
		_ = m.Resolve(ctx, "secret_rotation:"+run.SecretID, "Closed by "+platform.CurrentUser(r).Username)
	}
	if run, ok = m.loadRun(w, r); ok {
		platform.JSON(w, 200, run)
	}
}

// IncidentInput rotates every secret something on a Server uses. Without
// Start it only says what would happen.
type IncidentInput struct {
	ServerID string `json:"serverId"`
	Reason   string `json:"reason"`
	Start    bool   `json:"start"`
}

// IncidentItem is one secret of a Server.
type IncidentItem struct {
	SecretID string `json:"secretId"`
	Name     string `json:"name"`
	Source   string `json:"source"`
	// Rotates: it can be rotated from here; Note says why not, or what
	// happened to it.
	Rotates bool   `json:"rotates"`
	Note    string `json:"note"`
	RunID   string `json:"runId"`
}

// IncidentPlan answers an incident rotation.
type IncidentPlan struct {
	Items   []IncidentItem `json:"items"`
	Started int            `json:"started"`
}

func (m *Module) incident(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in IncidentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	reason := ""
	if in.ServerID == "" {
		platform.Error(w, 400, "Choose a Server")
		return
	}
	if in.Start {
		var err error
		if reason, err = checkReason(in.Reason); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if !m.stepUp(w, r) {
			return
		}
	}
	fail := func() { platform.Error(w, 500, "Could not work out which secrets the Server uses") }
	if err := m.Scan(ctx); err != nil {
		fail()
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT s.id::text,s.name FROM secret_usages u JOIN secret_inventory s ON s.id=u.secret_id AND s.gone_at IS NULL WHERE u.server_id=$1 ORDER BY s.name,1`, in.ServerID)
	if err != nil {
		fail()
		return
	}
	var ids []string
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	s, err := m.settings(ctx, m.DB)
	if err != nil || rows.Err() != nil {
		fail()
		return
	}
	out := IncidentPlan{Items: []IncidentItem{}}
	for _, id := range ids {
		x, err := m.one(ctx, id)
		if err != nil {
			fail()
			return
		}
		p, err := m.policy(ctx, m.DB, id)
		if err != nil {
			fail()
			return
		}
		item := IncidentItem{SecretID: id, Name: x.Name, Source: x.SourceLabel}
		switch {
		case !x.CanRotate:
			item.Note = "Change it where it is kept"
		case p == nil:
			item.Note = "It has no rotation policy"
		case p.Rotator == "supplied":
			item.Note = "Its new value has to be supplied"
		default:
			item.Rotates = true
		}
		if item.Rotates && in.Start {
			run, err := m.start(ctx, x, *p, startInput{trigger: "incident", reason: reason, user: platform.CurrentUser(r), waits: s.rotationsWait(x), self: true, record: m.requested(ctx, r, x, "incident", reason)})
			if err != nil {
				item.Rotates, item.Note = false, err.Error()
			} else {
				item.RunID = run.ID
				out.Started++
			}
		}
		out.Items = append(out.Items, item)
	}
	platform.JSON(w, 200, out)
}
