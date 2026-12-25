package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

// FileAssignment gives the files of a tree to Servers.
type FileAssignment struct {
	ID         string `json:"id"`
	TreeID     string `json:"treeId"`
	TreePath   string `json:"treePath"`
	Folder     string `json:"folder"`
	TargetKind string `json:"targetKind"` // server, host_group or stack
	TargetRef  string `json:"targetRef"`
	TargetName string `json:"targetName"`
	UID        int    `json:"uid"`
	GID        int    `json:"gid"`
	// Production: a change waits until it is released.
	Production bool         `json:"production"`
	Reload     []FileReload `json:"reload"`
	Reason     string       `json:"reason"`
	CreatedBy  string       `json:"createdBy"`
	CreatedAt  time.Time    `json:"createdAt"`
	EndsAt     *time.Time   `json:"endsAt"`
	EndedAt    *time.Time   `json:"endedAt"`
	// Unreleased are the trees with a newer version than the released one.
	Unreleased []FileRelease  `json:"unreleased"`
	Deliveries []FileDelivery `json:"deliveries"`
	// Pending are Servers that joined the host group later. They get the
	// files once an administrator approved them.
	Pending []PendingTarget `json:"pending"`

	released map[string]int
}

// FileRelease is a tree whose change waits. Released 0 is never.
type FileRelease struct {
	TreeID   string `json:"treeId"`
	Path     string `json:"path"`
	Released int    `json:"released"`
	Latest   int    `json:"latest"`
}

// FileReload tells a container about changed files.
type FileReload struct {
	Container string `json:"container"`
	// Signal is sent to it; "restart" restarts it.
	Signal string `json:"signal"`
}

// FileDelivery is the state of an assignment on one Server.
type FileDelivery struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	State    string `json:"state"` // delivered, failed or offline
	// Digest is a keyed fingerprint of what was delivered last.
	Digest      string     `json:"digest"`
	Versions    string     `json:"versions"`
	Path        string     `json:"path"`
	Message     string     `json:"message"`
	Swap        bool       `json:"swap"`
	DeliveredAt *time.Time `json:"deliveredAt"`
	CheckedAt   time.Time  `json:"checkedAt"`
	// DriftAt is when the files were last found changed on the Server.
	DriftAt *time.Time `json:"driftAt"`
}

// AssignmentInput creates one.
type AssignmentInput struct {
	TreeID     string       `json:"treeId"`
	Folder     string       `json:"folder"`
	TargetKind string       `json:"targetKind"`
	TargetRef  string       `json:"targetRef"`
	UID        int          `json:"uid"`
	GID        int          `json:"gid"`
	Production bool         `json:"production"`
	Reload     []FileReload `json:"reload"`
	Reason     string       `json:"reason"`
	EndsAt     *time.Time   `json:"endsAt"`
}

var (
	containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	signals       = []string{"HUP", "USR1", "USR2", "TERM", "restart"}
)

// ---- assignments -------------------------------------------------------------

func (m *Module) assignments(ctx context.Context, all map[string]Tree, where string, args ...any) ([]FileAssignment, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,tree_id::text,folder,target_kind,target_ref,target_name,uid,gid,production,reload,released,reason,created_by,created_at,ends_at,ended_at FROM config_assignments WHERE `+where+` ORDER BY folder,created_at DESC LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileAssignment{}
	for rows.Next() {
		a := FileAssignment{Reload: []FileReload{}, Unreleased: []FileRelease{}, Deliveries: []FileDelivery{}, Pending: []PendingTarget{}}
		if err = rows.Scan(&a.ID, &a.TreeID, &a.Folder, &a.TargetKind, &a.TargetRef, &a.TargetName, &a.UID, &a.GID, &a.Production, &a.Reload, &a.released, &a.Reason, &a.CreatedBy, &a.CreatedAt, &a.EndsAt, &a.EndedAt); err != nil {
			return nil, err
		}
		a.TreePath = all[a.TreeID].Path
		if a.Production {
			for _, t := range chain(all, a.TreeID) {
				if n := a.released[t.ID]; n != t.Version {
					a.Unreleased = append(a.Unreleased, FileRelease{t.ID, t.Path, n, t.Version})
				}
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) listAssignments(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out, err := m.assignmentList(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the assignments")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) assignmentList(ctx context.Context) ([]FileAssignment, error) {
	all, err := m.trees(ctx)
	if err != nil {
		return nil, err
	}
	out, err := m.assignments(ctx, all, `ended_at IS NULL OR ended_at>now()-interval '30 days'`)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT d.assignment_id::text,d.server_id,COALESCE(e.name,''),d.state,d.digest,d.versions,d.path,d.message,d.swap,d.delivered_at,d.checked_at,d.drift_at FROM config_deliveries d LEFT JOIN environments e ON e.id::text=d.server_id ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	by := map[string][]FileDelivery{}
	for rows.Next() {
		var id string
		var d FileDelivery
		var versions map[string]int
		if err = rows.Scan(&id, &d.ServerID, &d.Server, &d.State, &d.Digest, &versions, &d.Path, &d.Message, &d.Swap, &d.DeliveredAt, &d.CheckedAt, &d.DriftAt); err != nil {
			return nil, err
		}
		names := []string{}
		for tree, n := range versions {
			names = append(names, fmt.Sprintf("%s %d", or(all[tree].Path, "?"), n))
		}
		slices.Sort(names)
		d.Versions = strings.Join(names, ", ")
		by[id] = append(by[id], d)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	rows.Close()
	ctx = tenant.AsPlatform(ctx)
	s, err := m.settings(ctx, m.DB)
	for i := range out {
		if list := by[out[i].ID]; list != nil {
			out[i].Deliveries = list
		}
		if err == nil && out[i].EndedAt == nil {
			var waiting []string
			_, waiting, err = m.waitingFiles(ctx, s, all, out[i])
			out[i].Pending = m.targetNamed(ctx, waiting)
		}
	}
	return out, err
}

func (m *Module) assign(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in AssignmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	reason, err := checkReason(in.Reason)
	switch {
	case err != nil:
	case !agentprotocol.SecretFolderName(in.Folder):
		err = errors.New("A folder has 1 to 63 small letters, digits and dashes")
	case stackFolderName.MatchString(in.Folder):
		err = errors.New("Folders of this form are for the secrets of Stacks. Choose another name")
	case in.UID < 0 || in.GID < 0 || in.UID > 1<<31-2 || in.GID > 1<<31-2:
		err = errors.New("The owner and the group are numbers from 0")
	case len(in.Reload) > 10:
		err = errors.New("Tell at most 10 containers")
	case in.EndsAt != nil && !in.EndsAt.After(m.now()):
		err = errors.New("The end must be in the future")
	case in.TargetKind != "server" && in.TargetKind != "host_group" && in.TargetKind != "stack":
		err = errors.New("Choose a Server, a host group or a Stack")
	}
	for _, x := range in.Reload {
		if err == nil && (!containerName.MatchString(x.Container) || !slices.Contains(signals, x.Signal)) {
			err = errors.New("Name a container and how to tell it: HUP, USR1, USR2, TERM or restart")
		}
	}
	name := ""
	if err == nil {
		var ok bool
		if name, ok = m.choice(ctx, in.TargetKind, in.TargetRef); !ok {
			err = errors.New("This Server, host group or Stack does not exist")
		}
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	// A folder that was a production one cannot become another kind to get
	// around its releases.
	if !in.Production {
		var was bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM config_assignments WHERE folder=$1 AND production)`, in.Folder).Scan(&was); err != nil {
			platform.Error(w, 500, "Could not save the assignment")
			return
		}
		if was {
			platform.Error(w, 409, "This folder was assigned as production. Assign it as production again, or use another folder")
			return
		}
	}
	if in.Reload == nil {
		in.Reload = []FileReload{}
	}
	// Assigning puts the values on Servers, where whoever may open one can
	// read them, whether the assignment is called production or not.
	all, err := m.trees(ctx)
	var files merged
	if err == nil {
		files, err = m.merge(ctx, all, in.TreeID, nil)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	}
	secrets := files.secretsIn()
	now, err := m.joined(tenant.AsPlatform(ctx), in.TargetKind, in.TargetRef)
	if err != nil {
		platform.Error(w, 500, "Could not find the Servers")
		return
	}
	where := name
	if in.TargetKind == "host_group" {
		where += " (" + or(targetNames(m.targetNamed(tenant.AsPlatform(ctx), now)), "no Server yet") + ")"
	}
	if !m.mayDisclose(w, r, secrets, "the folder "+in.Folder+" on "+strings.ReplaceAll(in.TargetKind, "_", " ")+" "+where+", with the config files "+all[in.TreeID].Path, sharedvalues.Print(files.files, files.values, in.UID, in.GID, in.Production, in.EndsAt), reason) {
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The row's lock keeps the tree from being archived meanwhile.
		var path string
		if err := tx.QueryRow(ctx, `SELECT name FROM config_trees WHERE id::text=$1 AND archived_at IS NULL FOR UPDATE`, in.TreeID).Scan(&path); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO config_assignments(id,tree_id,folder,target_kind,target_ref,target_name,uid,gid,production,reload,reason,created_by,ends_at) VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			id, in.TreeID, in.Folder, in.TargetKind, in.TargetRef, name, in.UID, in.GID, in.Production, in.Reload, reason, u.Username, in.EndsAt); err != nil {
			return err
		}
		if err := recordTargets(ctx, tx, "files", id, now, u.ID, ""); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.files.assign", "config-assignment/"+in.Folder, "success", nil, map[string]any{"tree": path, "target": in.TargetKind + " " + name, "production": in.Production, "reason": reason, "references": secrets})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Config files not found")
		return
	case taken(err):
		platform.Error(w, 409, "Another assignment uses this folder")
		return
	case err != nil:
		platform.Error(w, 500, "Could not save the assignment")
		return
	}
	m.wakeFiles()
	m.answerAssignment(w, r, id, 201)
}

func (m *Module) answerAssignment(w http.ResponseWriter, r *http.Request, id string, status int) {
	list, err := m.assignmentList(r.Context())
	if err == nil {
		for _, a := range list {
			if a.ID == id {
				platform.JSON(w, status, a)
				return
			}
		}
	}
	platform.Error(w, 500, "Could not load the assignment")
}

func (m *Module) endAssignment(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) || !m.stepUp(w, r) {
		return
	}
	id := r.PathValue("id")
	err := pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) error {
		var folder string
		if err := tx.QueryRow(r.Context(), `UPDATE config_assignments SET ended_at=now() WHERE id::text=$1 AND ended_at IS NULL RETURNING folder`, id).Scan(&folder); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "secret.files.unassign", "config-assignment/"+folder, "success", nil, nil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Assignment not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not end the assignment")
		return
	}
	m.wakeFiles()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ReleaseInput releases what waits. Versions are the ones that were looked
// at; a newer one is not released with them.
type ReleaseInput struct {
	Reason   string         `json:"reason"`
	Versions map[string]int `json:"versions"`
}

type releaseTarget struct {
	Assignment string         `json:"a"`
	Versions   map[string]int `json:"v"`
	Secrets    []string       `json:"s"`
}

// release lets a production assignment have the versions named, once
// another administrator agreed if the settings ask for one.
func (m *Module) release(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in ReleaseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	all, err := m.trees(ctx)
	var list []FileAssignment
	if err == nil {
		list, err = m.assignments(ctx, all, `id::text=$1 AND ended_at IS NULL AND production`, id)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the assignment")
		return
	}
	if len(list) == 0 {
		platform.Error(w, 404, "Assignment not found")
		return
	}
	a, what := list[0], []string{}
	for _, t := range chain(all, a.TreeID) {
		n, ok := in.Versions[t.ID]
		if !ok || n < 1 || n > t.Version {
			platform.Error(w, 400, "Say which version of each tree to release")
			return
		}
		if n != a.released[t.ID] {
			what = append(what, fmt.Sprintf("%s version %d (now %d)", t.Path, n, a.released[t.ID]))
		}
	}
	if len(in.Versions) != len(chain(all, a.TreeID)) || len(what) == 0 {
		platform.Error(w, 400, "There is nothing to release")
		return
	}
	x, err := m.merge(ctx, all, a.TreeID, in.Versions)
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	} else if s := m.problem(ctx, x); s != "" {
		platform.Error(w, 409, s)
		return
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	// An older version can name a secret that nobody agreed to for this
	// assignment: what was assigned is the newest one.
	fresh := []string{}
	latest, err := m.merge(ctx, all, a.TreeID, nil)
	var now merged
	if err == nil && len(a.released) > 0 {
		now, err = m.merge(ctx, all, a.TreeID, a.released)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	}
	for _, n := range x.secretsIn() {
		if !slices.Contains(latest.secretsIn(), n) && !slices.Contains(now.secretsIn(), n) {
			fresh = append(fresh, n)
		}
	}
	if !m.mayDisclose(w, r, fresh, "the folder "+a.Folder+" on "+a.TargetName, sharedvalues.Print(x.files, x.values), reason) {
		return
	}
	target := releaseTarget{id, in.Versions, x.secretsIn()}
	if s.FilesApprover {
		raw, _ := json.Marshal(target)
		_, err = m.askAdmin(ctx, r, releaseKind, reason, string(raw), "Release config files to "+a.TargetName, "The folder "+a.Folder+" then gets "+strings.Join(what, ", ")+".", "secret.files.release")
		switch {
		case errors.Is(err, errPending) || errors.Is(err, errNobody):
			platform.Error(w, 409, err.Error())
		case err != nil:
			platform.Error(w, 500, "Could not ask for approval")
		default:
			platform.JSON(w, 202, StoreResult{State: "waiting"})
		}
		return
	}
	if err = m.releaseNow(ctx, target, u, reason, ""); err != nil {
		if errors.Is(err, errReleased) {
			platform.Error(w, 409, err.Error())
			return
		}
		// The Change Calendar says why it refuses.
		platform.Error(w, 409, clipped(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, StoreResult{State: "done"})
}

var errReleased = errors.New("The assignment ended or changed meanwhile")

func (m *Module) releaseNow(ctx context.Context, t releaseTarget, u platform.User, reason, approver string) error {
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var folder, kind, ref string
		if err := tx.QueryRow(ctx, `UPDATE config_assignments SET released=$2 WHERE id::text=$1 AND ended_at IS NULL AND production RETURNING folder,target_kind,target_ref`, t.Assignment, t.Versions).Scan(&folder, &kind, &ref); err != nil {
			return errReleased
		}
		if m.Frozen != nil {
			servers, err := m.targetServers(ctx, kind, ref)
			if err != nil {
				return err
			}
			record, err := m.Frozen(ctx, tx, Change{Resource: "config-assignment/" + folder, Label: "Release config files " + folder, Servers: servers, Actor: u})
			if err != nil {
				return err
			}
			if record != nil {
				if err = record(""); err != nil {
					return err
				}
			}
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, Action: "secret.files.release", Resource: "config-assignment/" + folder, Outcome: "success", Category: "change",
			Details: map[string]any{"versions": t.Versions, "reason": reason, "approver": approver, "references": t.Secrets}})
	})
	if err == nil {
		m.wakeFiles()
	}
	return err
}

// releaseAnswered releases what another administrator approved, for the
// person who asked, if that is still an administrator.
func (m *Module) releaseAnswered(ctx context.Context, a approvals.Approval, userID, reason, target string) {
	_, _ = m.DB.Exec(ctx, `UPDATE secret_admin_requests SET state='done' WHERE id::text=$1`, a.RunID)
	var t releaseTarget
	u, err := m.activeAdmin(ctx, userID)
	if err != nil || json.Unmarshal([]byte(target), &t) != nil {
		return
	}
	if err = m.releaseNow(ctx, t, u, reason, a.Responder); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, Action: "secret.files.release", Resource: "config-assignment/" + t.Assignment, Outcome: "failure", Category: "change",
			Details: map[string]any{"reason": reason, "approver": a.Responder, "error": clipped(err.Error(), 300)}})
	}
}

// ---- delivery ----------------------------------------------------------------

// wakeFiles makes the next round of deliveries start now.
func (m *Module) wakeFiles() {
	select {
	case m.filesWake <- struct{}{}:
	default:
	}
}

// ServerConnected is told when a Server's agent has started: after a
// restart its memory is empty.
func (m *Module) ServerConnected(string) { m.wakeFiles() }

func (m *Module) runFiles(ctx context.Context) {
	for {
		wait := 5 * time.Minute
		if s, err := m.settings(ctx, m.DB); err == nil {
			wait = time.Duration(s.FilesMinutes) * time.Minute
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-m.filesWake:
			t.Stop()
		}
		if err := m.SyncFiles(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Secrets: config files were not checked", "error", err)
		}
	}
}

func (m *Module) syncNow(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	m.wakeFiles()
	if err := m.SyncFiles(r.Context()); err != nil {
		platform.Error(w, 500, "Could not check the Servers")
		return
	}
	m.listAssignments(w, r)
}

// targetServers are the Servers an assignment reaches now. A Server that is
// gone, a tag taken off or a removed Stack is not among them.
func (m *Module) targetServers(ctx context.Context, kind, ref string) ([]string, error) {
	where := map[string]string{
		"server":     `id::text=$1`,
		"host_group": `$1=ANY(SELECT lower(t) FROM unnest(tags) t)`,
		"stack":      `id=(SELECT environment_id FROM stacks WHERE environment_id::text||'/'||name=$1)`,
	}[kind]
	if where == "" {
		return nil, errors.New("unknown target")
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments WHERE tenant_id=1 AND `+where, ref)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// due is what a Server should have in one folder. Without files it keeps
// what it has, and problem says why.
type wanted struct {
	a     FileAssignment
	files []agentprotocol.SecretFile
	// sensitive are the paths of those that hold a secret.
	sensitive []string
	digest    string
	versions  map[string]int
	problem   string
	// remove says that it may not keep them either: somebody revoked the
	// agreement they were given under.
	remove bool
	// stack is set for the values of a Stack's bindings (stackfiles.go).
	stack string
}

// SyncFiles brings every Server to what is assigned to it: it asks what is
// there, sends what is missing or was changed, and removes what is no
// longer assigned. A tree that cannot be rendered changes nothing.
func (m *Module) SyncFiles(ctx context.Context) error {
	if m.Deliver == nil {
		return nil
	}
	m.delivering.Lock()
	defer m.delivering.Unlock()
	ctx = tenant.AsPlatform(ctx)
	if _, err := m.DB.Exec(ctx, `UPDATE config_assignments SET ended_at=now() WHERE ended_at IS NULL AND ends_at<=$1`, m.now()); err != nil {
		return err
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return err
	}
	all, err := m.trees(ctx)
	if err != nil {
		return err
	}
	list, err := m.assignments(ctx, all, `ended_at IS NULL`)
	if err != nil {
		return err
	}
	if err = m.tendTargets(ctx); err != nil {
		return err
	}
	servers := map[string]map[string]*wanted{}
	at := func(server string) map[string]*wanted {
		if servers[server] == nil {
			servers[server] = map[string]*wanted{}
		}
		return servers[server]
	}
	// A Server that had something is asked too, so it can be taken away.
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT server_id FROM config_deliveries`)
	if err != nil {
		return err
	}
	known, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range known {
		at(id)
	}
	for _, a := range list {
		// What joined later waits for an approval, where it needs one.
		ids, _, err := m.waitingFiles(ctx, s, all, a)
		if err == nil {
			err = recordTargets(ctx, m.DB, "files", a.ID, ids, "", "")
		}
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		x := &wanted{a: a}
		var versions map[string]int
		if a.Production {
			versions = a.released
			if len(versions) == 0 {
				x.problem = "It waits for its first release"
			}
		}
		if x.problem == "" {
			y, err := m.merge(ctx, all, a.TreeID, versions)
			if err == nil {
				x.files, x.sensitive, err = m.render(ctx, y)
				x.versions = y.versions
			}
			if err == nil {
				for i := range x.files {
					x.files[i].UID, x.files[i].GID = a.UID, a.GID
				}
				err = agentprotocol.SecretFiles{Name: a.Folder, Files: x.files}.Check()
			}
			if err != nil {
				x.files, x.problem = nil, clipped(err.Error(), 300)
			} else {
				x.digest = agentprotocol.Digest(x.files)
			}
		}
		for _, id := range ids {
			at(strings.TrimPrefix(id, "server:"))[a.Folder] = x
		}
	}
	of, err := m.wantStacks(ctx, func(server, folder string, x *wanted) { at(server)[folder] = x })
	if err != nil {
		return err
	}
	for _, id := range of {
		at(id)
	}
	var wait sync.WaitGroup
	slots := make(chan struct{}, 8)
	for id, want := range servers {
		wait.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wait.Done() }()
			m.syncServer(ctx, id, want, s)
		}()
	}
	wait.Wait()
	return ctx.Err()
}

func (m *Module) syncServer(ctx context.Context, id string, want map[string]*wanted, s Settings) {
	stay := agentprotocol.SecretFiles{KeepHours: s.FilesKeepHours, DropOnStop: s.FilesDropOnStop, Ends: map[string]time.Time{}}
	if s.FilesDropSensitive {
		stay.Drop = map[string][]string{}
	}
	for name, x := range want {
		if stay.Drop != nil && len(x.sensitive) > 0 {
			stay.Drop[name] = x.sensitive
		}
		if x.a.EndsAt != nil {
			stay.Ends[name] = *x.a.EndsAt
		}
	}
	record := func(x *wanted, state, message string, drift, sent bool, at agentprotocol.SecretFilesState) {
		if x.stack != "" {
			return // The Stack's executions tell.
		}
		digest := ""
		if sent {
			digest = m.fingerprint("files:" + x.digest)
		}
		path := ""
		if at.Dir != "" {
			path = strings.TrimRight(at.Dir, "/") + "/" + x.a.Folder
		}
		versions := x.versions
		if versions == nil {
			versions = map[string]int{}
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO config_deliveries(assignment_id,server_id,state,digest,versions,message,swap,path,delivered_at,checked_at,drift_at,key_id)
 VALUES($1::uuid,$2,$3,$4,CASE WHEN $4='' THEN '{}'::jsonb ELSE $5 END,$6,$7,$8,CASE WHEN $4<>'' THEN now() END,now(),CASE WHEN $9 THEN now() END,$10)
 ON CONFLICT(assignment_id,server_id) DO UPDATE SET state=EXCLUDED.state,
 message=CASE WHEN EXCLUDED.state='delivered' AND EXCLUDED.digest='' AND config_deliveries.state='delivered' THEN config_deliveries.message ELSE EXCLUDED.message END,checked_at=now(),drift_at=COALESCE(EXCLUDED.drift_at,config_deliveries.drift_at),
 path=CASE WHEN EXCLUDED.path='' THEN config_deliveries.path ELSE EXCLUDED.path END,swap=CASE WHEN EXCLUDED.path='' THEN config_deliveries.swap ELSE EXCLUDED.swap END,
 digest=CASE WHEN EXCLUDED.digest='' THEN config_deliveries.digest ELSE EXCLUDED.digest END,key_id=CASE WHEN EXCLUDED.digest='' THEN config_deliveries.key_id ELSE EXCLUDED.key_id END,versions=CASE WHEN EXCLUDED.digest='' THEN config_deliveries.versions ELSE EXCLUDED.versions END,delivered_at=COALESCE(EXCLUDED.delivered_at,config_deliveries.delivered_at)`,
			x.a.ID, id, state, digest, versions, message, at.Swap, path, drift, m.Vault.ID()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Secrets: a delivery of config files was not recorded", "error", err)
		}
	}
	now, err := m.Deliver(ctx, id, "status", stay)
	if err != nil {
		for _, x := range want {
			state := "failed"
			if strings.Contains(err.Error(), "offline") {
				state = "offline"
			}
			record(x, state, clipped(err.Error(), 300), false, false, now)
		}
		// A Server that is gone cannot be told; its agent removes the files
		// by itself after the time set for that.
		for _, table := range []string{"config_deliveries", "secret_stack_files"} {
			_, _ = m.DB.Exec(ctx, `DELETE FROM `+table+` d WHERE server_id=$1 AND NOT EXISTS(SELECT 1 FROM environments e WHERE e.id::text=d.server_id)`, id)
		}
		return
	}
	there := map[string]string{}
	for _, f := range now.Folders {
		there[f.Name] = f.Digest
	}
	left := false
	for name := range there {
		if want[name] != nil {
			continue
		}
		_, err := m.Deliver(ctx, id, "remove", agentprotocol.SecretFiles{Name: name})
		m.filesAudit(ctx, "secret.files.remove", id, name, nil, err)
		left = left || err != nil
	}
	// What could not be removed is tried again: the Server stays known.
	_, _ = m.DB.Exec(ctx, `DELETE FROM config_deliveries d USING config_assignments a WHERE a.id=d.assignment_id AND d.server_id=$1 AND NOT (d.assignment_id::text=ANY($2)) AND NOT $3`, id, assignmentIDs(want), left)
	_, _ = m.DB.Exec(ctx, `DELETE FROM secret_stack_files WHERE server_id=$1 AND path<>'' AND NOT (stack_id=ANY($2)) AND NOT $3`, id, stackIDs(want), left)
	for _, folder := range slices.Sorted(maps.Keys(want)) {
		x := want[folder]
		if _, has := there[folder]; has && x.remove {
			_, err := m.Deliver(ctx, id, "remove", agentprotocol.SecretFiles{Name: folder})
			m.filesAudit(ctx, "secret.files.remove", id, folder, nil, err)
		}
		if x.problem != "" {
			record(x, "failed", x.problem, false, false, now)
			continue
		}
		if there[folder] == x.digest {
			record(x, "delivered", "", false, false, now)
			if x.stack != "" {
				continue
			}
			// A replacement of the master key emptied it.
			_, _ = m.DB.Exec(ctx, `UPDATE config_deliveries SET digest=$3,key_id=$4 WHERE assignment_id=$1::uuid AND server_id=$2 AND digest=''`, x.a.ID, id, m.fingerprint("files:"+x.digest), m.Vault.ID())
			continue
		}
		var last string
		if x.stack == "" {
			_ = m.DB.QueryRow(ctx, `SELECT digest FROM config_deliveries WHERE assignment_id=$1::uuid AND server_id=$2`, x.a.ID, id).Scan(&last)
		}
		// The same files as last time and not there any more: somebody
		// changed them, unless the folder is gone (the Server restarted).
		_, had := there[folder]
		drift := had && last == m.fingerprint("files:"+x.digest)
		after, err := m.Deliver(ctx, id, "sync", agentprotocol.SecretFiles{Name: folder, Files: x.files, KeepHours: stay.KeepHours, DropOnStop: stay.DropOnStop, Drop: stay.Drop, Ends: stay.Ends})
		m.filesAudit(ctx, "secret.files.deliver", id, folder, x.versions, err)
		if err != nil {
			record(x, "failed", clipped(err.Error(), 300), drift, false, now)
			continue
		}
		message := ""
		for _, h := range x.a.Reload {
			if m.Reload == nil {
				break
			}
			if err := m.Reload(ctx, id, h); err != nil {
				message = clipped("Delivered, but "+h.Container+" could not be told: "+err.Error(), 300)
			}
		}
		record(x, "delivered", message, drift, true, after)
	}
}

func assignmentIDs(want map[string]*wanted) []string {
	out := []string{}
	for _, x := range want {
		if x.stack == "" {
			out = append(out, x.a.ID)
		}
	}
	return out
}

func stackIDs(want map[string]*wanted) []string {
	out := []string{}
	for _, x := range want {
		if x.stack != "" {
			out = append(out, x.stack)
		}
	}
	return out
}

func (m *Module) filesAudit(ctx context.Context, action, server, folder string, versions map[string]int, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: action, Resource: "config-assignment/" + folder, Outcome: outcome, Category: "change",
		Details: map[string]any{"server": server, "versions": versions}})
}

// fileUsages are the secrets config files name, for the usage map.
func (m *Module) fileUsages(ctx context.Context, shared map[string]bool) ([]Usage, error) {
	all, err := m.trees(ctx)
	if err != nil {
		return nil, err
	}
	list, err := m.assignments(ctx, all, `ended_at IS NULL`)
	if err != nil {
		return nil, err
	}
	out := []Usage{}
	add := func(t Tree, server, detail string, x merged) {
		for _, name := range x.secretsIn() {
			key := SourceShared + ":" + name
			if strings.Contains(name, "://") {
				key = SourceReference + ":" + name
			} else if !shared[name] {
				continue
			}
			out = append(out, Usage{Kind: "config_file", Ref: t.ID + server, Name: t.Path, ServerID: server, Detail: detail, secret: key})
		}
	}
	assigned := map[string]bool{}
	for _, a := range list {
		versions := map[string]int(nil)
		if a.Production && len(a.released) > 0 {
			versions = a.released
		}
		x, err := m.merge(ctx, all, a.TreeID, versions)
		if err != nil {
			return nil, err
		}
		servers, err := m.targetServers(ctx, a.TargetKind, a.TargetRef)
		if err != nil {
			return nil, err
		}
		for _, id := range servers {
			assigned[a.TreeID] = true
			add(all[a.TreeID], id, "Folder "+a.Folder, x)
		}
	}
	for id, t := range all {
		if t.ArchivedAt != nil || assigned[id] {
			continue
		}
		x, err := m.merge(ctx, all, id, nil)
		if err != nil {
			return nil, err
		}
		add(t, "", "Not assigned", x)
	}
	return out, nil
}
func clipped(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
