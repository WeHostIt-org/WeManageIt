package backuppolicies

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

const schemaKeys = `CREATE TABLE backup_repository_keys(id uuid PRIMARY KEY,repository_id uuid NOT NULL REFERENCES backup_repositories(id) ON DELETE CASCADE,
 version integer NOT NULL,password text NOT NULL,restic_key text NOT NULL DEFAULT '',state text NOT NULL CHECK(state IN ('pending','active','retired','failed')),
 created_by text NOT NULL,created_at timestamptz NOT NULL,retired_at timestamptz,message text NOT NULL DEFAULT '',UNIQUE(repository_id,version));
CREATE TABLE backup_key_reveals(id uuid PRIMARY KEY,repository_id uuid NOT NULL REFERENCES backup_repositories(id) ON DELETE CASCADE,
 version integer NOT NULL,revealed_by text NOT NULL,reason text NOT NULL,at timestamptz NOT NULL);
INSERT INTO module_migrations VALUES('backuppolicies',19);`

// KeyVersion is one version of a repository's data key password: the
// restic key it added, and whether it is the one in use (active), was
// replaced (retired), is being added (pending) or did not finish (failed;
// its password is kept, since it may still open the repository).
// Passwords are never listed.
type KeyVersion struct {
	Version   int        `json:"version"`
	ResticKey string     `json:"resticKey"`
	State     string     `json:"state"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	RetiredAt *time.Time `json:"retiredAt"`
	Message   string     `json:"message"`
}

// KeyReveal records who revealed a repository's password, and why.
type KeyReveal struct {
	Version    int       `json:"version"`
	RevealedBy string    `json:"revealedBy"`
	Reason     string    `json:"reason"`
	At         time.Time `json:"at"`
}

// RepositoryKeys is a repository's key versions, reveals and, read from a
// server, the restic keys the repository holds.
type RepositoryKeys struct {
	Shared   bool                      `json:"shared"`
	Versions []KeyVersion              `json:"versions"`
	Reveals  []KeyReveal               `json:"reveals"`
	Keys     []agentprotocol.BackupKey `json:"keys"`
	Error    string                    `json:"error,omitempty"`
}

// KeyRotation rotates a repository's key from a server: to NewPassword
// (bring your own), or a generated one when it is empty.
type KeyRotation struct {
	EnvironmentID string `json:"environmentId"`
	NewPassword   string `json:"newPassword"`
}

// KeyRotated is a finished rotation: the new version, the restic key it
// added and the one it removed, and the keys afterwards.
type KeyRotated struct {
	Version int                       `json:"version"`
	Added   string                    `json:"added"`
	Removed string                    `json:"removed"`
	Keys    []agentprotocol.BackupKey `json:"keys"`
}

// runKeys runs a key operation on a repository from a server.
func (m *Module) runKeys(ctx context.Context, environmentID string, dest agentprotocol.BackupDestination, op agentprotocol.BackupKeys) (agentprotocol.BackupKeysResult, error) {
	var res agentprotocol.BackupKeysResult
	if m.Agent == nil {
		return res, errors.New("Server agents are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var out bytes.Buffer
	if err := m.agent(ctx, environmentID, "keys", agentprotocol.Backup{Name: "keys", Destinations: []agentprotocol.BackupDestination{dest}, Keys: &op}, &out); err != nil {
		return res, err
	}
	if json.Unmarshal(out.Bytes(), &res) != nil || res.Keys == nil {
		return res, errors.New("The server's agent cannot manage keys; upgrade it")
	}
	return res, nil
}

// ensureVersions records the password in use as version 1 when a
// repository has no versions yet.
func (m *Module) ensureVersions(ctx context.Context, tx pgx.Tx, repository string) error {
	_, err := tx.Exec(ctx, `INSERT INTO backup_repository_keys(id,repository_id,version,password,state,created_by,created_at,message)
 SELECT $2,r.id,1,r.password,'active','',r.created_at,'The password the repository was added with' FROM backup_repositories r
 WHERE r.id::text=$1 AND r.password_secret='' AND NOT EXISTS(SELECT 1 FROM backup_repository_keys k WHERE k.repository_id=r.id)`, repository, platform.ID())
	return err
}

func (m *Module) listKeys(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var shared string
	if m.DB.QueryRow(ctx, `SELECT password_secret FROM backup_repositories WHERE id::text=$1`, id).Scan(&shared) != nil {
		platform.Error(w, 404, "Repository not found")
		return
	}
	out := RepositoryKeys{Shared: shared != "", Versions: []KeyVersion{}, Reveals: []KeyReveal{}, Keys: []agentprotocol.BackupKey{}}
	rows, err := m.DB.Query(ctx, `SELECT version,restic_key,state,created_by,created_at,retired_at,message FROM backup_repository_keys WHERE repository_id::text=$1 ORDER BY version DESC`, id)
	if err == nil {
		for rows.Next() {
			var v KeyVersion
			if rows.Scan(&v.Version, &v.ResticKey, &v.State, &v.CreatedBy, &v.CreatedAt, &v.RetiredAt, &v.Message) == nil {
				out.Versions = append(out.Versions, v)
			}
		}
		rows.Close()
		rows, err = m.DB.Query(ctx, `SELECT version,revealed_by,reason,at FROM backup_key_reveals WHERE repository_id::text=$1 ORDER BY at DESC LIMIT 20`, id)
	}
	if err == nil {
		for rows.Next() {
			var v KeyReveal
			if rows.Scan(&v.Version, &v.RevealedBy, &v.Reason, &v.At) == nil {
				out.Reveals = append(out.Reveals, v)
			}
		}
		rows.Close()
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the keys")
		return
	}
	if env := r.URL.Query().Get("environmentId"); env != "" {
		dest, _, err := m.destination(ctx, id)
		if err == nil {
			var res agentprotocol.BackupKeysResult
			if res, err = m.runKeys(ctx, env, dest, agentprotocol.BackupKeys{Op: "list"}); err == nil && res.Error != "" {
				err = errors.New(res.Error)
			}
			out.Keys = res.Keys
		}
		if err != nil {
			out.Error = err.Error()
		}
		if out.Keys == nil {
			out.Keys = []agentprotocol.BackupKey{}
		}
	}
	platform.JSON(w, 200, out)
}

// rotateKey adds a key for a new password (brought or generated), checks
// it opens the repository, removes the old key and makes the new password
// the one in use. The new password is kept before the agent changes
// anything, so an interrupted rotation never loses access.
func (m *Module) rotateKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in KeyRotation
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var shared string
	if m.DB.QueryRow(ctx, `SELECT password_secret FROM backup_repositories WHERE id::text=$1`, id).Scan(&shared) != nil {
		platform.Error(w, 404, "Repository not found")
		return
	}
	if shared != "" {
		platform.Error(w, 409, "This repository's password is the shared value "+shared+"; rotate it outside "+product()+" and update the shared value")
		return
	}
	if in.NewPassword == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		in.NewPassword = base64.RawURLEncoding.EncodeToString(b)
	}
	if len(in.NewPassword) < 12 || len(in.NewPassword) > 1024 || strings.ContainsAny(in.NewPassword, "\r\n") {
		platform.Error(w, 400, "Bring a password of 12–1024 characters on one line, or leave it empty to generate one")
		return
	}
	dest, _, err := m.destination(ctx, id)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.NewPassword == dest.Password {
		platform.Error(w, 400, "The new password is the one in use")
		return
	}
	u := platform.CurrentUser(r)
	var version int
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := m.ensureVersions(ctx, tx, id); err != nil {
			return err
		}
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_repository_keys WHERE repository_id::text=$1 AND state='pending')`, id).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return errors.New("busy")
		}
		return tx.QueryRow(ctx, `INSERT INTO backup_repository_keys(id,repository_id,version,password,state,created_by,created_at)
 SELECT $1,$2::uuid,COALESCE(MAX(version),0)+1,$3,'pending',$4,$5 FROM backup_repository_keys WHERE repository_id=$2::uuid RETURNING version`,
			platform.ID(), id, m.Vault.Seal(in.NewPassword), u.Username, m.now()).Scan(&version)
	})
	if err != nil {
		if err.Error() == "busy" {
			platform.Error(w, 409, "A rotation of this repository is in progress")
			return
		}
		platform.Error(w, 500, "Could not prepare the new key")
		return
	}
	res, agentErr := m.runKeys(ctx, in.EnvironmentID, dest, agentprotocol.BackupKeys{Op: "rotate", NewPassword: in.NewPassword})
	if agentErr == nil && res.Error != "" {
		agentErr = errors.New(res.Error)
	}
	wctx := context.WithoutCancel(ctx)
	if agentErr != nil {
		message := agentErr.Error()
		if res.Added == "" {
			message = "Not added: " + message
		}
		_, _ = m.DB.Exec(wctx, `UPDATE backup_repository_keys SET state='failed',message=$3,restic_key=$4 WHERE repository_id::text=$1 AND version=$2`, id, version, message, res.Added)
		platform.Audit(m.DB, r, "backup.key.rotate", id, "failed")
		platform.Error(w, 502, message)
		return
	}
	err = pgx.BeginFunc(wctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(wctx, `UPDATE backup_repository_keys SET state='retired',retired_at=$3,restic_key=CASE WHEN restic_key='' THEN $4 ELSE restic_key END WHERE repository_id::text=$1 AND state='active' AND version<>$2`, id, version, m.now(), res.Removed); err != nil {
			return err
		}
		if _, err := tx.Exec(wctx, `UPDATE backup_repository_keys SET state='active',restic_key=$3,message='' WHERE repository_id::text=$1 AND version=$2`, id, version, res.Added); err != nil {
			return err
		}
		_, err := tx.Exec(wctx, `UPDATE backup_repositories SET password=$2,version=version+1 WHERE id::text=$1`, id, m.Vault.Seal(in.NewPassword))
		return err
	})
	if err != nil {
		// The new password is kept as pending; it opens the repository.
		platform.Error(w, 500, "The key was rotated, but saving it failed; version "+strconv.Itoa(version)+" holds the new password")
		return
	}
	platform.Audit(m.DB, r, "backup.key.rotate", id, "success")
	platform.JSON(w, 200, KeyRotated{Version: version, Added: res.Added, Removed: res.Removed, Keys: res.Keys})
}

// removeKey revokes another restic key from a repository, such as one
// added outside WeManageIt or left by a rotation that did not finish.
func (m *Module) removeKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string `json:"environmentId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	dest, _, err := m.destination(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	res, err := m.runKeys(ctx, in.EnvironmentID, dest, agentprotocol.BackupKeys{Op: "remove", KeyID: r.PathValue("key")})
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if err != nil {
		platform.Audit(m.DB, r, "backup.key.remove", r.PathValue("id"), "failed")
		platform.Error(w, 409, err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE backup_repository_keys SET state='retired',retired_at=$3,message='Removed from the repository' WHERE repository_id::text=$1 AND restic_key<>'' AND $2 LIKE restic_key||'%' AND state='failed'`, r.PathValue("id"), r.PathValue("key"), m.now())
	platform.Audit(m.DB, r, "backup.key.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, res)
}

// revealKey returns the password in use, for recovery without Core, to an
// administrator who signed in within five minutes and gives a reason.
// Each reveal is recorded with the repository.
func (m *Module) revealKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.RecentSignIn == nil || !m.RecentSignIn(w, r) {
		if m.RecentSignIn == nil {
			platform.Error(w, 403, "Reveals are unavailable")
		}
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Reason = strings.TrimSpace(in.Reason); len(in.Reason) < 5 || len(in.Reason) > 500 {
		platform.Error(w, 400, "Say why you need the password (5–500 characters)")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	dest, _, err := m.destination(ctx, id)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var version int
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error { return m.ensureVersions(ctx, tx, id) })
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(MAX(version),0) FROM backup_repository_keys WHERE repository_id::text=$1 AND state='active'`, id).Scan(&version)
	if _, err = m.DB.Exec(ctx, `INSERT INTO backup_key_reveals(id,repository_id,version,revealed_by,reason,at) VALUES($1,$2,$3,$4,$5,$6)`,
		platform.ID(), id, version, platform.CurrentUser(r).Username, in.Reason, m.now()); err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	platform.Audit(m.DB, r, "backup.key.reveal", id, "success")
	platform.JSON(w, 200, map[string]any{"repository": dest.Repository, "password": dest.Password, "version": version})
}
