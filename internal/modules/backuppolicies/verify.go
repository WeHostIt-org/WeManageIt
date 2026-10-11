package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/platform"
)

// schemaVerify (version 11) keeps each repository's last integrity check
// and its check schedule.
const schemaVerify = `ALTER TABLE backup_repositories ADD COLUMN verify_status text NOT NULL DEFAULT '',ADD COLUMN verify_mode text NOT NULL DEFAULT '',
 ADD COLUMN verify_message text NOT NULL DEFAULT '',ADD COLUMN verify_packs jsonb NOT NULL DEFAULT '[]',ADD COLUMN verify_server text NOT NULL DEFAULT '',
 ADD COLUMN verified_at timestamptz,ADD COLUMN verify_schedule text NOT NULL DEFAULT '',ADD COLUMN verify_timezone text NOT NULL DEFAULT 'UTC',
 ADD COLUMN verify_check_mode text NOT NULL DEFAULT 'metadata',ADD COLUMN verify_sample integer NOT NULL DEFAULT 10,
 ADD COLUMN verify_environment uuid REFERENCES environments(id) ON DELETE SET NULL,
 ADD COLUMN verify_procedure_id uuid REFERENCES procedures(id) ON DELETE SET NULL,ADD COLUMN verify_schedule_id uuid REFERENCES schedules(id) ON DELETE SET NULL;
INSERT INTO module_migrations VALUES('backuppolicies',11);`

// Verification is a repository's last integrity check: ok, damaged or
// failed, in which mode, the packs restic named, and what to do.
type Verification struct {
	Status   string    `json:"status"`
	Mode     string    `json:"mode"`
	Message  string    `json:"message"`
	Packs    []string  `json:"packs"`
	Server   string    `json:"server"`
	At       time.Time `json:"at"`
	Guidance []string  `json:"guidance"`
}

// VerifySchedule checks a repository's integrity on its own cron schedule,
// in Mode (metadata, sampled reading Sample percent of the data, or full)
// from EnvironmentID's agent. An empty Schedule turns it off.
type VerifySchedule struct {
	Schedule      string     `json:"schedule"`
	Timezone      string     `json:"timezone"`
	Mode          string     `json:"mode"`
	Sample        int        `json:"sample"`
	EnvironmentID string     `json:"environmentId"`
	NextRun       *time.Time `json:"nextRun,omitempty"`
}

var verifyModes = map[string]string{"metadata": "metadata", "sampled": "sampled data", "full": "all data"}

// checkMode validates an integrity check's mode, defaulting to metadata.
func checkMode(mode string, sample int) (string, int, error) {
	if mode == "" {
		mode = "metadata"
	}
	if _, ok := verifyModes[mode]; !ok {
		return "", 0, errors.New("Choose a check mode: metadata, sampled or full")
	}
	if mode != "sampled" {
		return mode, 0, nil
	}
	if sample < 1 || sample > 100 {
		return "", 0, errors.New("Read 1–100% of the data in a sampled check")
	}
	return mode, sample, nil
}

// modeLabel describes a check mode for labels and output.
func modeLabel(mode string, sample int) string {
	if mode == "sampled" {
		return fmt.Sprintf("%d%% of the data", sample)
	}
	return verifyModes[mode]
}

// guidance is what to do after a check: restic's repair steps for a
// damaged repository, naming the packs restic reported.
func guidance(status string, packs []string) []string {
	switch status {
	case "damaged":
		out := []string{"Read restic's troubleshooting guide first: https://restic.readthedocs.io/en/stable/077_troubleshooting.html"}
		if len(packs) > 0 {
			out = append(out, "restic repair packs "+strings.Join(packs, " ")+" — salvages what can be read from the damaged packs and removes them")
		}
		return append(out,
			"restic repair index — rebuilds the index from the packs that are there",
			"restic repair snapshots --forget — removes references to data that is gone from the snapshots",
			"Back up again, then run a full check to confirm the repository is sound")
	case "failed":
		return []string{"The check could not run. Test the repository's connection from the same server, and check the server's agent"}
	}
	return []string{}
}

// verifyRepository checks a repository's integrity in the payload's mode,
// records the result on the repository, and fails with what to do when it
// is damaged.
func (m *Module) verifyRepository(ctx context.Context, in Maintenance, dest agentprotocol.BackupDestination, server string, out io.Writer) error {
	fmt.Fprintf(out, "Checking the integrity of %s from %s, reading %s.\n", dest.Name, server, modeLabel(in.Mode, in.Sample))
	catcher := &resultCatcher{w: out}
	agentErr := m.agent(ctx, in.EnvironmentID, "verify", agentprotocol.Backup{Name: "verify", Destinations: []agentprotocol.BackupDestination{dest},
		Verify: &agentprotocol.BackupVerify{Mode: in.Mode, Sample: in.Sample}}, catcher)
	catcher.Flush()
	var res agentprotocol.BackupVerifyResult
	if catcher.raw == nil || json.Unmarshal(catcher.raw, &res) != nil {
		if agentErr != nil {
			res = agentprotocol.BackupVerifyResult{Status: "failed", Error: agentErr.Error()}
		} else {
			res = agentprotocol.BackupVerifyResult{Status: "failed", Error: "The server's agent cannot check repositories; upgrade it"}
		}
	}
	if res.Packs == nil {
		res.Packs = []string{}
	}
	packs, _ := json.Marshal(res.Packs)
	if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_repositories SET verify_status=$2,verify_mode=$3,verify_message=$4,verify_packs=$5,verify_server=$6,verified_at=now() WHERE id::text=$1`,
		in.RepositoryID, res.Status, modeLabel(in.Mode, in.Sample), res.Error, packs, server); err != nil {
		return err
	}
	steps := guidance(res.Status, res.Packs)
	switch res.Status {
	case "ok":
		fmt.Fprintf(out, "%s has no errors (%.0fs).\n", dest.Name, res.Seconds)
		return nil
	case "damaged":
		fmt.Fprintln(out, "To repair it:")
		for _, s := range steps {
			fmt.Fprintln(out, "  "+s)
		}
		if len(res.Packs) > 0 {
			return fmt.Errorf("%s. Affected packs: %s. See the repair steps above", res.Error, strings.Join(res.Packs, ", "))
		}
		return errors.New(res.Error + ". See the repair steps above")
	}
	return errors.New("Could not check the repository: " + res.Error)
}

// lastVerification reads a repository's last check, if any.
func lastVerification(status, mode, message, server string, packs []byte, at *time.Time) *Verification {
	if at == nil {
		return nil
	}
	v := &Verification{Status: status, Mode: mode, Message: message, Server: server, At: *at, Packs: []string{}}
	_ = json.Unmarshal(packs, &v.Packs)
	v.Guidance = guidance(status, v.Packs)
	return v
}

// VerifyScheduleName names a repository's managed check Procedure and
// Schedule.
func VerifyScheduleName(repository string) string { return "Repository check: " + repository }

// saveVerifySchedule sets or clears a repository's check schedule, through
// a managed Procedure and Schedule like a policy's.
func (m *Module) saveVerifySchedule(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VerifySchedule
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Schedule = strings.TrimSpace(in.Schedule)
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	var err error
	if in.Mode, in.Sample, err = checkMode(in.Mode, in.Sample); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Schedule != "" {
		if _, err := m.agentServer(r.Context(), in.EnvironmentID); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err := schedules.Next(in.Schedule, in.Timezone, m.now()); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the check schedule")
		return
	}
	defer tx.Rollback(r.Context())
	var name string
	var procedure, schedule *string
	err = tx.QueryRow(r.Context(), `SELECT name,verify_procedure_id::text,verify_schedule_id::text FROM backup_repositories WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).
		Scan(&name, &procedure, &schedule)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Repository not found")
		return
	}
	if err == nil {
		err = m.syncVerifySchedule(r.Context(), tx, r.PathValue("id"), name, in, platform.CurrentUser(r).ID, procedure, schedule)
	}
	var env any
	if in.EnvironmentID != "" {
		env = in.EnvironmentID
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `UPDATE backup_repositories SET verify_schedule=$2,verify_timezone=$3,verify_check_mode=$4,verify_sample=$5,verify_environment=$6 WHERE id::text=$1`,
			r.PathValue("id"), in.Schedule, in.Timezone, in.Mode, max(in.Sample, 1), env)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	var conflict *nameConflict
	if errors.As(err, &conflict) {
		platform.Error(w, 409, conflict.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the check schedule")
		return
	}
	platform.Audit(m.DB, r, "backup.repository.verify-schedule", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// syncVerifySchedule creates, updates or removes a repository's managed
// check Procedure and Schedule.
func (m *Module) syncVerifySchedule(ctx context.Context, tx pgx.Tx, id, repository string, in VerifySchedule, owner string, procedure, schedule *string) error {
	if in.Schedule == "" {
		if schedule != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM schedules WHERE id::text=$1`, *schedule); err != nil {
				return err
			}
		}
		if procedure != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM procedures WHERE id::text=$1`, *procedure); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE backup_repositories SET verify_procedure_id=NULL,verify_schedule_id=NULL WHERE id::text=$1`, id)
		return err
	}
	name := VerifyScheduleName(repository)
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE name=$1 AND id::text IS DISTINCT FROM $2) OR EXISTS(SELECT 1 FROM schedules WHERE name=$1 AND id::text IS DISTINCT FROM $3)`,
		name, procedure, schedule).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return &nameConflict{name}
	}
	stages, _ := json.Marshal([]procedures.Stage{{Name: "Check integrity", Steps: []procedures.Step{{Action: "backup.verify", Targets: []string{id}, Tags: []string{}}}}})
	procedureID := ""
	if procedure != nil {
		tag, err := tx.Exec(ctx, `UPDATE procedures SET name=$2,version=version+1 WHERE id::text=$1`, *procedure, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			procedureID = *procedure
		}
	}
	if procedureID == "" {
		procedureID = platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO procedures(id,name,description,definition,owner_id) VALUES($1,$2,$3,$4,$5)`, procedureID, name,
			"Checks the integrity of the backup repository "+repository+". Its schedule is set on the repository.", stages, owner); err != nil {
			return err
		}
	}
	next, err := schedules.Next(in.Schedule, in.Timezone, m.now())
	if err != nil {
		return err
	}
	scheduleID := ""
	if schedule != nil {
		tag, err := tx.Exec(ctx, `UPDATE schedules SET name=$2,procedure_id=$3,expression=$4,timezone=$5,enabled=true,next_run=$6,owner_id=$7,version=version+1 WHERE id::text=$1`,
			*schedule, name, procedureID, in.Schedule, in.Timezone, next, owner)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			scheduleID = *schedule
		}
	}
	if scheduleID == "" {
		scheduleID = platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO schedules(id,name,procedure_id,expression,timezone,missed_policy,enabled,next_run,owner_id) VALUES($1,$2,$3,$4,$5,'once',true,$6,$7)`,
			scheduleID, name, procedureID, in.Schedule, in.Timezone, next, owner); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE backup_repositories SET verify_procedure_id=$2,verify_schedule_id=$3 WHERE id::text=$1`, id, procedureID, scheduleID)
	return err
}

// PrepareVerify prepares a repository's integrity check for a Procedure
// step, in the mode and from the server of its check schedule (or, without
// one, metadata from the server of a policy using it).
func (m *Module) PrepareVerify(ctx context.Context, id string) (jobs.Prepared, error) {
	var mode string
	var sample int
	var env *string
	if m.DB.QueryRow(ctx, `SELECT verify_check_mode,verify_sample,verify_environment::text FROM backup_repositories WHERE id::text=$1`, id).Scan(&mode, &sample, &env) != nil {
		return jobs.Prepared{}, errors.New("Repository not found")
	}
	server := ""
	if env != nil {
		server = *env
	} else {
		var err error
		if server, err = m.syncServer(ctx, id); err != nil {
			return jobs.Prepared{}, err
		}
	}
	return m.PrepareMaintenance(ctx, Maintenance{RepositoryID: id, EnvironmentID: server, Action: "verify", Mode: mode, Sample: sample})
}

// RepositoryTargets lists repositories for Procedure steps.
func (m *Module) RepositoryTargets(ctx context.Context) ([]procedures.Target, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM backup_repositories ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []procedures.Target{}
	for rows.Next() {
		t := procedures.Target{Kind: "backup-repository", Tags: []string{}}
		if err = rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
