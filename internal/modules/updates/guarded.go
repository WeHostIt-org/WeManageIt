package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// ContainerState is a container's image, whether it runs, its health (empty
// without a health check; missing when the container is gone) and how many
// volumes and bind mounts it can write data to.
type ContainerState struct {
	Name       string `json:"name"`
	Image      string `json:"image"`
	ImageID    string `json:"imageId"`
	Running    bool   `json:"running"`
	Health     string `json:"health"`
	DataMounts int    `json:"dataMounts"`
}

// Decision is a data-restore decision an update left: it was rolled back
// (or could not be) after the new version ran with write access to data,
// which may have changed. Pending decisions hold back further updates of
// the target until an administrator keeps the data or restores it.
type Decision struct {
	ID            string           `json:"id"`
	At            time.Time        `json:"at"`
	EnvironmentID string           `json:"environmentId"`
	Environment   string           `json:"environment"`
	Kind          string           `json:"kind"`
	Target        string           `json:"target"`
	Name          string           `json:"name"`
	JobID         string           `json:"jobId"`
	Reason        string           `json:"reason"`
	Containers    []ContainerState `json:"containers"`
	// Decision is empty while pending, then keep or restore.
	Decision  string     `json:"decision"`
	Note      string     `json:"note"`
	DecidedAt *time.Time `json:"decidedAt"`
	DecidedBy string     `json:"decidedBy"`
}

// guarded is a queued update: the redeploy with fresh images, then the
// health check and rollback around it.
type guarded struct {
	EnvironmentID string        `json:"environmentId"`
	Kind          string        `json:"kind"`
	Target        string        `json:"target"`
	Name          string        `json:"name"`
	Services      []string      `json:"services,omitempty"`
	Update        jobs.Prepared `json:"update"`
}

// guard wraps a prepared redeploy into a guarded update on the same
// resource, so it still waits for other work on the container or stack.
func guard(g guarded) (jobs.Prepared, error) {
	return jobs.Prepare("updates.apply", g.Update.Resource, "Update · "+g.Update.Label, g)
}

// pending says whether a target has a data decision waiting.
func (m *Module) pending(ctx context.Context, env, kind, target string) bool {
	var p bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM image_update_decisions WHERE environment_id::text=$1 AND kind=$2 AND target=$3 AND decision='')`, env, kind, target).Scan(&p)
	return p
}

// affected lists the containers an update replaces: the container, or the
// stack's containers (of the services updated).
func (m *Module) affected(ctx context.Context, g guarded) ([]string, error) {
	if g.Kind == "container" {
		return []string{g.Target}, nil
	}
	list, err := m.Containers(ctx, g.EnvironmentID)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, row := range list {
		labels, _ := row["Labels"].(map[string]any)
		project, _ := labels["com.docker.compose.project"].(string)
		service, _ := labels["com.docker.compose.service"].(string)
		list, _ := row["Names"].([]any)
		if project != g.Name || len(list) == 0 || (len(g.Services) > 0 && !slices.Contains(g.Services, service)) {
			continue
		}
		name, _ := list[0].(string)
		names = append(names, strings.TrimPrefix(name, "/"))
	}
	slices.Sort(names)
	return names, nil
}

// runGuarded records the containers, updates them, watches their health
// for the health window and, when they are not healthy, puts the previous
// images back. A rollback after the new version could write data leaves a
// data decision.
func (m *Module) runGuarded(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var g guarded
	if json.Unmarshal(raw, &g) != nil || (g.Kind != "container" && g.Kind != "stack") {
		return errors.New("Invalid image update")
	}
	job := jobs.ExecutionID(ctx)
	if m.States == nil {
		return errors.New("Container states are unavailable")
	}
	names, err := m.affected(ctx, g)
	if err != nil {
		return err
	}
	before, err := m.States(ctx, g.EnvironmentID, names)
	if err != nil {
		return err
	}
	for _, s := range before {
		fmt.Fprintf(out, "Before: %s runs %s (%s).\n", s.Name, s.Image, short(s.ImageID))
	}
	updateErr := m.Jobs.RunNow(ctx, g.Update, out)
	s, _, _ := m.settings(ctx)
	wait := time.Duration(s.HealthSeconds) * time.Second
	var after []ContainerState
	var problem string
	if wait <= 0 {
		// 0 seconds turns the health check off; only what runs is read.
		if after, err = m.States(ctx, g.EnvironmentID, names); err != nil {
			after = before
		}
	} else {
		if updateErr == nil {
			fmt.Fprintf(out, "Watching health for %s.\n", wait)
		}
		after, problem = m.healthy(ctx, g.EnvironmentID, before, wait)
	}
	changed := false
	for i, a := range after {
		if a.ImageID != before[i].ImageID {
			changed = true
		}
	}
	if updateErr != nil && !changed && problem == "" {
		m.event(ctx, g.EnvironmentID, g.Kind, g.Target, "", "", "failed", "The update failed and left the containers as they were: "+updateErr.Error(), job)
		return updateErr
	}
	if updateErr == nil && wait <= 0 {
		m.event(ctx, g.EnvironmentID, g.Kind, g.Target, "", "", "updated", "Updated "+g.Name+"; its health was not checked", job)
		fmt.Fprintln(out, "The health check is off (0 seconds), so the update is kept as it is.")
		return nil
	}
	if updateErr == nil && problem == "" {
		m.event(ctx, g.EnvironmentID, g.Kind, g.Target, "", "", "updated", fmt.Sprintf("Updated %s; healthy for %s", g.Name, wait), job)
		fmt.Fprintln(out, "Healthy: the update is kept.")
		return nil
	}
	if problem == "" {
		problem = "the update failed: " + updateErr.Error()
	}
	fmt.Fprintf(out, "Not healthy: %s. Rolling back to the previous images.\n", problem)
	result, ok := m.rollback(context.WithoutCancel(ctx), g, before, out)
	outcome := "rolled-back"
	if !ok {
		outcome = "rollback-failed"
	}
	message := "Not healthy after the update (" + problem + "). " + result
	if reason := m.AskAboutData(ctx, g.EnvironmentID, g.Kind, g.Target, g.Name, before); reason != "" {
		message += ". " + reason + ": decide whether to keep it or restore it from the backup before the update; updates wait until then"
		fmt.Fprintln(out, reason+". A data decision is pending; further updates wait for it.")
	}
	m.event(context.WithoutCancel(ctx), g.EnvironmentID, g.Kind, g.Target, "", "", outcome, message, job)
	return errors.New(message)
}

// Healthy is healthy for update proposals: a problem with one of the
// containers within wait, or an empty string, with their last states.
func (m *Module) Healthy(ctx context.Context, env string, before []ContainerState, wait time.Duration) ([]ContainerState, string) {
	return m.healthy(ctx, env, before, wait)
}

// Pending says whether a container or saved stack waits for a data
// decision, which holds back every update of it.
func (m *Module) Pending(ctx context.Context, env, kind, target string) bool {
	return m.pending(ctx, env, kind, target)
}

// HealthWindow is how long updated containers must stay healthy; 0 means
// their health is not checked.
func (m *Module) HealthWindow(ctx context.Context) time.Duration {
	s, _, _ := m.settings(ctx)
	return time.Duration(s.HealthSeconds) * time.Second
}

// AskAboutData leaves a data decision when an update that was rolled back
// ran with write access to data, and returns why; an empty string when no
// data was in reach.
func (m *Module) AskAboutData(ctx context.Context, env, kind, target, name string, before []ContainerState) string {
	data := 0
	for _, s := range before {
		data += s.DataMounts
	}
	if data == 0 {
		return ""
	}
	reason := fmt.Sprintf("%s ran the new version with write access to %d volume(s) or mount(s), so its data may have changed", name, data)
	b, _ := json.Marshal(before)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO image_update_decisions(id,at,environment_id,kind,target,name,job_id,reason,containers) VALUES($1,$2,$3::uuid,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9)`,
		platform.ID(), m.now(), env, kind, target, name, jobs.ExecutionID(ctx), reason, b)
	return reason
}

// healthy watches the containers for the health window: each one that ran
// before must keep running and none may turn unhealthy. It ends early when
// every container reports healthy from its own health check.
func (m *Module) healthy(ctx context.Context, env string, before []ContainerState, wait time.Duration) ([]ContainerState, string) {
	names := make([]string, len(before))
	for i, s := range before {
		names[i] = s.Name
	}
	deadline := time.Now().Add(wait)
	for {
		after, err := m.States(ctx, env, names)
		if err != nil {
			return before, "could not read the containers: " + err.Error()
		}
		problem, settled := "", true
		for i, s := range after {
			switch {
			case s.Health == "missing" && before[i].Health != "missing":
				problem = s.Name + " is gone"
			case before[i].Running && !s.Running:
				problem = s.Name + " is not running"
			case s.Health == "unhealthy":
				problem = s.Name + " is unhealthy"
			}
			if s.Health != "healthy" {
				settled = false
			}
			if problem != "" {
				return after, problem
			}
		}
		if settled || !time.Now().Before(deadline) {
			for _, s := range after {
				if s.Health == "starting" {
					return after, s.Name + " is still starting after the health window"
				}
			}
			return after, ""
		}
		select {
		case <-ctx.Done():
			return after, "cancelled while watching health"
		case <-time.After(min(2*time.Second, time.Until(deadline))):
		}
	}
}

// rollback tags each container's previous image with its reference again,
// redeploys without pulling and checks the previous images run.
func (m *Module) rollback(ctx context.Context, g guarded, before []ContainerState, out io.Writer) (string, bool) {
	if m.TagImage == nil || m.Redeploy == nil {
		return "Rollback is unavailable", false
	}
	for _, s := range before {
		if s.ImageID == "" || s.Image == "" || strings.Contains(s.Image, "@") || strings.HasPrefix(s.Image, "sha256:") {
			continue
		}
		if err := m.TagImage(ctx, g.EnvironmentID, s.ImageID, s.Image); err != nil {
			return "Rollback failed: could not tag " + short(s.ImageID) + " as " + s.Image + ": " + err.Error(), false
		}
	}
	p, err := m.Redeploy(ctx, g.EnvironmentID, g.Kind, g.Target, g.Services)
	if err == nil {
		err = m.Jobs.RunNow(ctx, p, out)
	}
	if err != nil {
		return "Rollback failed: redeploying " + g.Name + ": " + err.Error(), false
	}
	names := make([]string, len(before))
	for i, s := range before {
		names[i] = s.Name
	}
	after, err := m.States(ctx, g.EnvironmentID, names)
	if err != nil {
		return "Rollback failed: " + err.Error(), false
	}
	for i, s := range after {
		if before[i].ImageID != "" && s.ImageID != before[i].ImageID {
			return "Rollback failed: " + s.Name + " runs " + short(s.ImageID) + ", not " + short(before[i].ImageID), false
		}
	}
	fmt.Fprintln(out, "Rolled back: the previous images run again.")
	return "Rolled back to the previous images", true
}

func short(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}

// decisions lists pending data decisions and the 20 latest made.
func (m *Module) decisions(ctx context.Context) ([]Decision, error) {
	rows, err := m.DB.Query(ctx, `(SELECT d.id::text,d.at,d.environment_id::text,e.name,d.kind,d.target,d.name,COALESCE(d.job_id::text,''),d.reason,d.containers,d.decision,d.note,d.decided_at,d.decided_by
 FROM image_update_decisions d JOIN environments e ON e.id=d.environment_id WHERE d.decision='' ORDER BY d.at DESC)
 UNION ALL (SELECT d.id::text,d.at,d.environment_id::text,e.name,d.kind,d.target,d.name,COALESCE(d.job_id::text,''),d.reason,d.containers,d.decision,d.note,d.decided_at,d.decided_by
 FROM image_update_decisions d JOIN environments e ON e.id=d.environment_id WHERE d.decision<>'' ORDER BY d.decided_at DESC LIMIT 20)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Decision{}
	for rows.Next() {
		var d Decision
		if err = rows.Scan(&d.ID, &d.At, &d.EnvironmentID, &d.Environment, &d.Kind, &d.Target, &d.Name, &d.JobID, &d.Reason, &d.Containers, &d.Decision, &d.Note, &d.DecidedAt, &d.DecidedBy); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// decide records a data decision: keep the data as the new version left
// it, or restore it from the backup before the update (done separately,
// as a reviewed restore). Updates of the target resume either way.
func (m *Module) decide(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Decision != "keep" && in.Decision != "restore" {
		platform.Error(w, 400, "decision must be keep or restore")
		return
	}
	if in.Note = strings.TrimSpace(in.Note); len(in.Note) > 1000 {
		platform.Error(w, 400, "Keep the note under 1000 characters")
		return
	}
	var d Decision
	err := m.DB.QueryRow(r.Context(), `UPDATE image_update_decisions SET decision=$2,note=$3,decided_at=$4,decided_by=$5 WHERE id::text=$1 AND decision=''
 RETURNING id::text,at,environment_id::text,kind,target,name,COALESCE(job_id::text,''),reason,containers,decision,note,decided_at,decided_by`,
		r.PathValue("id"), in.Decision, in.Note, m.now(), platform.CurrentUser(r).Username).
		Scan(&d.ID, &d.At, &d.EnvironmentID, &d.Kind, &d.Target, &d.Name, &d.JobID, &d.Reason, &d.Containers, &d.Decision, &d.Note, &d.DecidedAt, &d.DecidedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM image_update_decisions WHERE id::text=$1)`, r.PathValue("id")).Scan(&exists)
		if exists {
			platform.Error(w, 409, "This decision was already made")
		} else {
			platform.Error(w, 404, "Decision not found")
		}
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	_ = m.DB.QueryRow(r.Context(), `SELECT name FROM environments WHERE id::text=$1`, d.EnvironmentID).Scan(&d.Environment)
	message := "Kept the data as the new version left it"
	if d.Decision == "restore" {
		message = "Restoring the data from the backup before " + d.At.UTC().Format(time.RFC3339)
	}
	if d.Note != "" {
		message += ": " + d.Note
	}
	m.event(r.Context(), d.EnvironmentID, d.Kind, d.Target, "", "", "decided", message+" ("+platform.CurrentUser(r).Username+")", d.JobID)
	platform.Audit(m.DB, r, "image-updates.decision."+d.Decision, d.ID, "success")
	platform.JSON(w, 200, d)
}
