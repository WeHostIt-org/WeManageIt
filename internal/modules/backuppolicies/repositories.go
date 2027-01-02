package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/backupenv"
	"wemanageit/internal/errsummary"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// Restic repository types; a local repository is an absolute path on the
// policy's server.
var schemes = []string{"s3:", "sftp:", "rest:", "rclone:", "b2:", "azure:", "gs:", "swift:"}

// reservedRepositoryEnv are set by the agent for each run. Which other
// variables a repository may set is backupenv's allow-list for its backend
// (checkRepositoryEnv).
var reservedRepositoryEnv = []string{"RESTIC_REPOSITORY", "RESTIC_REPOSITORY_FILE", "RESTIC_PASSWORD", "RESTIC_PASSWORD_FILE", "RESTIC_PASSWORD_COMMAND", "RESTIC_CACHE_DIR", "RESTIC_PROGRESS_FPS", "RESTIC_CACERT", "PATH"}

func validURL(u string) bool {
	if u == "" || len(u) > 2048 || strings.ContainsAny(u, "\x00\r\n") || strings.HasPrefix(u, "-") {
		return false
	}
	if strings.HasPrefix(u, "/") || filepath.IsAbs(u) || absolute(u) {
		return true
	}
	return slices.ContainsFunc(schemes, func(s string) bool { return strings.HasPrefix(u, s) && len(u) > len(s) })
}

// checkEnv validates write-only variables.
func checkEnv(env map[string]string, allowed func(string) bool) error {
	if len(env) > 64 {
		return errors.New("Use at most 64 variables")
	}
	for k, v := range env {
		if !envKey.MatchString(k) || !allowed(k) || len(v) > 8192 || strings.ContainsRune(v, 0) {
			return fmt.Errorf("Variable %q needs a name of letters, digits and _ that %s does not set itself, and a value up to 8 KiB", k, product())
		}
	}
	return nil
}

// checkRepositoryEnv checks the variables a repository hands restic, as
// the agent receives them: only those its backend reads (backupenv's
// allow-list), and no rclone options that run programs or touch files on
// the server. Shared values count as set.
func checkRepositoryEnv(d destination, env, shared map[string]string) error {
	final, _ := d.prepare(withShared(env, shared))
	return backupenv.Check(d.url, final)
}

// mergeEnv applies write-only rules: an empty value keeps the saved one.
func mergeEnv(saved, in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if v == "" {
			if old, ok := saved[k]; ok {
				out[k] = old
			}
			continue
		}
		out[k] = v
	}
	return out
}

func (m *Module) sealEnv(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	raw, _ := json.Marshal(env)
	return m.Vault.Seal(string(raw))
}

func (m *Module) openEnv(sealed string) (map[string]string, error) {
	env := map[string]string{}
	if sealed == "" {
		return env, nil
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil || json.Unmarshal([]byte(raw), &env) != nil {
		return nil, errors.New("Could not decrypt saved variables")
	}
	return env, nil
}

func keys(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k := range env {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *Module) listRepositories(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT b.id,b.name,b.kind,b.config,b.url,b.password<>'',b.env,b.version,b.created_at,b.enabled,b.check_state,b.check_message,b.check_server,b.checked_at,b.password_secret,b.shared_env,b.imported_at,b.imported_by,b.size_bytes,b.uncompressed_bytes,b.measured_snapshots,b.measured_at,b.measured_from,b.immutability,b.synced_at,b.sync_error,b.verify_status,b.verify_mode,b.verify_message,b.verify_packs,b.verify_server,b.verified_at,
 b.verify_schedule,b.verify_timezone,b.verify_check_mode,b.verify_sample,COALESCE(b.verify_environment::text,''),(SELECT s.next_run FROM schedules s WHERE s.id=b.verify_schedule_id),(SELECT count(*) FROM backup_snapshots s WHERE s.repository_id=b.id),
 (SELECT count(*) FROM backup_policy_repositories p WHERE p.repository_id=b.id) FROM backup_repositories b ORDER BY b.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load repositories")
		return
	}
	defer rows.Close()
	out := []Repository{}
	for rows.Next() {
		var repo Repository
		var env string
		var check RepositoryCheck
		var checked *time.Time
		var sizeBytes, uncompressed *int64
		var measuredSnapshots *int
		var measuredAt *time.Time
		var measuredFrom string
		var vStatus, vMode, vMessage, vServer string
		var vPacks []byte
		var vAt *time.Time
		var schedule VerifySchedule
		if err = rows.Scan(&repo.ID, &repo.Name, &repo.Kind, &repo.Config, &repo.URL, &repo.HasPassword, &env, &repo.Version, &repo.CreatedAt,
			&repo.Enabled, &check.State, &check.Message, &check.Server, &checked, &repo.PasswordSecret, &repo.SharedEnv, &repo.ImportedAt, &repo.ImportedBy, &sizeBytes, &uncompressed, &measuredSnapshots, &measuredAt, &measuredFrom, &repo.Immutability, &repo.SyncedAt, &repo.SyncError, &vStatus, &vMode, &vMessage, &vPacks, &vServer, &vAt,
			&schedule.Schedule, &schedule.Timezone, &schedule.Mode, &schedule.Sample, &schedule.EnvironmentID, &schedule.NextRun, &repo.Snapshots, &repo.Policies); err != nil {
			platform.Error(w, 500, "Could not load repositories")
			return
		}
		values, err := m.openEnv(env)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		repo.EnvKeys = keys(values)
		repo.SyncExplained = errsummary.Explain(repo.SyncError)
		if d, err := resolveDestination(repo.Kind, repo.Config, repo.URL); err == nil {
			repo.Immutability = effectiveImmutability(repo.Immutability, d)
		}
		if checked != nil {
			check.At = *checked
			repo.Check = &check
		}
		if measuredAt != nil && sizeBytes != nil {
			repo.Size = &Measurement{Bytes: *sizeBytes, At: *measuredAt, Server: measuredFrom}
			if uncompressed != nil {
				repo.Size.Uncompressed = *uncompressed
			}
			if measuredSnapshots != nil {
				repo.Size.Snapshots = *measuredSnapshots
			}
		}
		repo.Active, repo.Queue = m.queue(r.Context(), repo.ID)
		repo.Verify = lastVerification(vStatus, vMode, vMessage, vServer, vPacks, vAt)
		if schedule.Schedule != "" {
			repo.VerifySchedule = &schedule
		}
		out = append(out, repo)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveRepository(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RepositoryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.URL = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL)
	if in.Name == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "Use a name up to 80 characters")
		return
	}
	if in.Kind == "" {
		in.Kind = "restic"
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	dest, err := resolveDestination(in.Kind, in.Config, in.URL)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.URL = dest.url
	if !slices.Contains(Immutabilities, in.Immutability) {
		platform.Error(w, 400, "Immutability is append-only, object-lock or empty")
		return
	}
	config, _ := json.Marshal(in.Config)
	enabled := in.Enabled == nil || *in.Enabled
	if err := m.checkShared(r.Context(), in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.keepShared(r.Context(), r.PathValue("id"), in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.SharedEnv == nil {
		in.SharedEnv = map[string]string{}
	}
	shared, _ := json.Marshal(in.SharedEnv)
	// One record per repository: policies share it.
	var other string
	if m.DB.QueryRow(r.Context(), `SELECT name FROM backup_repositories WHERE rtrim(url,'/')=rtrim($1,'/') AND id::text<>$2`, in.URL, r.PathValue("id")).Scan(&other) == nil {
		platform.Error(w, 409, "The repository "+other+" is already this location. Let the policies share it instead of adding it twice")
		return
	}
	if len(in.Password) > 4096 || strings.ContainsRune(in.Password, 0) {
		platform.Error(w, 400, "The password is limited to 4096 characters")
		return
	}
	if err := checkEnv(in.Env, func(k string) bool { return !slices.Contains(reservedRepositoryEnv, k) }); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := checkPrivateKey(in.Env["SFTP_PRIVATE_KEY"]); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	version := 1
	if id == "" {
		if in.Password == "" && in.PasswordSecret == "" {
			platform.Error(w, 400, "Enter the repository password, or choose the shared secret that holds it. restic encrypts the repository with it, and it is needed to restore")
			return
		}
		env := mergeEnv(nil, in.Env)
		if err := checkRepositoryEnv(dest, env, in.SharedEnv); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if missing := dest.missing(withShared(env, in.SharedEnv)); len(missing) > 0 {
			platform.Error(w, 400, "Enter the credentials: "+strings.Join(missing, ", "))
			return
		}
		id = platform.ID()
		password := ""
		if in.Password != "" {
			password = m.Vault.Seal(in.Password)
		}
		_, err = m.DB.Exec(r.Context(), `INSERT INTO backup_repositories(id,name,kind,config,url,password,env,enabled,password_secret,shared_env,immutability) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, in.Name, in.Kind, config, in.URL, password, m.sealEnv(env), enabled, in.PasswordSecret, shared, in.Immutability)
	} else {
		var password, env string
		err = m.DB.QueryRow(r.Context(), `SELECT password,env FROM backup_repositories WHERE id::text=$1`, id).Scan(&password, &env)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Repository not found")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not load the repository")
			return
		}
		saved, err := m.openEnv(env)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		if in.Password != "" {
			password = m.Vault.Seal(in.Password)
		}
		merged := mergeEnv(saved, in.Env)
		if err := checkRepositoryEnv(dest, merged, in.SharedEnv); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if in.PasswordSecret != "" {
			// The shared secret replaces a saved password.
			password = ""
		} else if password == "" {
			platform.Error(w, 400, "Enter the repository password, or choose the shared secret that holds it")
			return
		}
		if missing := dest.missing(withShared(merged, in.SharedEnv)); len(missing) > 0 {
			platform.Error(w, 400, "Enter the credentials: "+strings.Join(missing, ", "))
			return
		}
		// A changed location or password needs a new test.
		err = m.DB.QueryRow(r.Context(), `UPDATE backup_repositories SET name=$3,url=$4,password=$5,env=$6,kind=$7,config=$8,enabled=$9,password_secret=$10,shared_env=$11,immutability=$12,
 checked_at=CASE WHEN url=$4 AND password=$5 AND env=$6 AND password_secret=$10 AND shared_env=$11::jsonb THEN checked_at END,version=version+1 WHERE id::text=$1 AND version=$2 RETURNING version`,
			id, in.Version, in.Name, in.URL, password, m.sealEnv(merged), in.Kind, config, enabled, in.PasswordSecret, shared, in.Immutability).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This repository changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "backup_repositories_name_key") {
			platform.Error(w, 409, "Another repository already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the repository")
		return
	}
	platform.Audit(m.DB, r, "backup.repository.save", id, "success")
	// Snapshots of a deleted record at this location are this one's again.
	reattached, err := m.reattach(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not reattach the repository's snapshots")
		return
	}
	platform.JSON(w, 200, map[string]any{"id": id, "version": version, "reattached": reattached})
}

func (m *Module) removeRepository(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var used int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM backup_policy_repositories WHERE repository_id::text=$1`, r.PathValue("id")).Scan(&used); err != nil {
		platform.Error(w, 500, "Could not delete the repository")
		return
	}
	if used > 0 {
		platform.Error(w, 409, fmt.Sprintf("%d backup policies save to this repository; remove it from them first", used))
		return
	}
	// Its check schedule goes with it.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM schedules WHERE id=(SELECT verify_schedule_id FROM backup_repositories WHERE id::text=$1)`, r.PathValue("id"))
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM procedures WHERE id=(SELECT verify_procedure_id FROM backup_repositories WHERE id::text=$1)`, r.PathValue("id"))
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM backup_repositories WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not delete the repository")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Repository not found")
		return
	}
	platform.Audit(m.DB, r, "backup.repository.delete", r.PathValue("id"), "success")
	// The catalog keeps the repository's snapshots until it is added again.
	var kept int
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM backup_snapshots WHERE repository_key=$1`, r.PathValue("id")).Scan(&kept)
	platform.JSON(w, 200, map[string]any{"ok": true, "snapshotsKept": kept})
}

// draftDestination builds a repository being edited as the agent receives
// it, with the saved secrets of id where it leaves them empty.
func (m *Module) draftDestination(ctx context.Context, id string, in RepositoryInput) (agentprotocol.BackupDestination, error) {
	if in.Kind == "" {
		in.Kind = "restic"
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	dest, err := resolveDestination(in.Kind, in.Config, strings.TrimSpace(in.URL))
	if err != nil {
		return agentprotocol.BackupDestination{}, err
	}
	ctx = toRepository(ctx, id, in.Name, in.Kind, in.Config, strings.TrimSpace(in.URL))
	password, saved := in.Password, map[string]string{}
	if id != "" {
		var sealedPassword, sealedEnv string
		if m.DB.QueryRow(ctx, `SELECT password,env FROM backup_repositories WHERE id::text=$1`, id).Scan(&sealedPassword, &sealedEnv) != nil {
			return agentprotocol.BackupDestination{}, errors.New("Repository not found")
		}
		if password == "" {
			if password, err = m.Vault.Open(sealedPassword); err != nil {
				return agentprotocol.BackupDestination{}, errors.New("Could not decrypt the repository's password")
			}
		}
		if saved, err = m.openEnv(sealedEnv); err != nil {
			return agentprotocol.BackupDestination{}, err
		}
	}
	if in.PasswordSecret != "" {
		if password, err = m.sharedValue(ctx, in.PasswordSecret); err != nil {
			return agentprotocol.BackupDestination{}, err
		}
	}
	if password == "" {
		return agentprotocol.BackupDestination{}, errors.New("Enter the repository password to test it")
	}
	values, err := m.resolveShared(ctx, mergeEnv(saved, in.Env), in.SharedEnv)
	if err != nil {
		return agentprotocol.BackupDestination{}, err
	}
	env, files := dest.prepare(values)
	if err := backupenv.Check(dest.url, env); err != nil {
		return agentprotocol.BackupDestination{}, err
	}
	return agentprotocol.BackupDestination{ID: id, Name: in.Name, Repository: dest.url, Password: password, Env: env, Files: files}, nil
}

// testRepository opens a repository from a server, without changing it,
// and keeps the result for a saved one.
func (m *Module) testRepository(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	server, err := m.agentServer(r.Context(), in.EnvironmentID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var dest agentprotocol.BackupDestination
	if in.Repository != nil {
		dest, err = m.draftDestination(r.Context(), in.ID, *in.Repository)
	} else {
		dest, _, err = m.destination(r.Context(), in.ID)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	checks, err := m.check(r.Context(), in.EnvironmentID, []agentprotocol.BackupDestination{dest})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	check := RepositoryCheck{State: checks[0].State, Message: checks[0].Message, Server: server, At: m.now()}
	if in.Repository == nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE backup_repositories SET check_state=$2,check_message=$3,check_server=$4,checked_at=$5 WHERE id::text=$1`,
			in.ID, check.State, check.Message, check.Server, check.At)
	}
	platform.Audit(m.DB, r, "backup.repository.test", in.ID, check.State)
	platform.JSON(w, 200, check)
}

// withShared adds the variables shared values will set, for checks.
func withShared(env, shared map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range env {
		out[k] = v
	}
	for k := range shared {
		out[k] = "shared"
	}
	return out
}

// checkShared checks the shared values a repository uses: they exist, and
// a variable comes from one place.
func (m *Module) checkShared(ctx context.Context, in RepositoryInput) error {
	names := map[string]string{}
	if in.PasswordSecret != "" {
		names["RESTIC_PASSWORD"] = in.PasswordSecret
	}
	for k, v := range in.SharedEnv {
		if _, inline := in.Env[k]; inline {
			return fmt.Errorf("Set %s from a shared value or here, not both", k)
		}
		if !envKey.MatchString(k) || slices.Contains(reservedRepositoryEnv, k) {
			return fmt.Errorf("Variable %q needs a name of letters, digits and _ that %s does not set itself", k, product())
		}
		names[k] = v
	}
	if len(names) == 0 {
		return nil
	}
	if err := sharedvalues.Validate(names); err != nil {
		return errors.New("Choose shared values by their names")
	}
	for _, name := range names {
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, name).Scan(&exists) != nil || !exists {
			return fmt.Errorf("There is no shared value %s", name)
		}
	}
	return nil
}

// sharedValue reads one shared value.
func (m *Module) sharedValue(ctx context.Context, name string) (string, error) {
	values, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, map[string]string{"V": name})
	if err != nil {
		return "", err
	}
	return values["V"], nil
}

// resolveShared adds the variables shared values set to the saved ones.
func (m *Module) resolveShared(ctx context.Context, env, shared map[string]string) (map[string]string, error) {
	if len(shared) == 0 {
		return env, nil
	}
	values, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, shared)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range env {
		out[k] = v
	}
	for k, v := range values {
		out[k] = v
	}
	return out, nil
}
