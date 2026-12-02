package delivery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"wemanageit/internal/definitions"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

type fromGitKey struct{}

// isFromGit marks changes made by a Git pull, which are not committed
// back.
func isFromGit(ctx context.Context) bool {
	v, _ := ctx.Value(fromGitKey{}).(bool)
	return v
}

func token() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (m *Module) registerSync(private, public *http.ServeMux) {
	private.HandleFunc("POST /api/workspaces/{id}/git/push", m.pushNow)
	private.HandleFunc("POST /api/workspaces/{id}/git/pull", m.pullNow)
	private.HandleFunc("GET /api/workspaces/{id}/git/plan", m.gitPlan)
	private.HandleFunc("POST /api/workspaces/{id}/git/secret", m.rotateGitSecret)
	private.HandleFunc("GET /api/workspaces/{id}/definitions", m.exportDefinitions)
	private.HandleFunc("POST /api/workspaces/{id}/definitions", m.importDefinitions)
	public.HandleFunc("POST /hooks/workspace-git/{id}", m.gitHook)
}

// SyncResult is what a push or pull did.
type SyncResult struct {
	Commit  string   `json:"commit"`
	Changed bool     `json:"changed"`
	Changes []Change `json:"changes,omitempty"`
}

func (m *Module) setStatus(ctx context.Context, ws, status, commit string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE delivery_settings SET git_status=$2,git_error=$3,git_synced_at=now(),
 git_commit=CASE WHEN $4='' THEN git_commit ELSE $4 END WHERE workspace_id::text=$1`, ws, status, msg, commit)
}

// schedulePush commits a workspace's definitions shortly after
// deployments, batching those that come together.
func (m *Module) schedulePush(ws string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.pushes[ws]; ok {
		t.Reset(m.PushDelay)
		return
	}
	m.pushes[ws] = time.AfterFunc(m.PushDelay, func() {
		m.mu.Lock()
		delete(m.pushes, ws)
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := m.push(ctx, ws); err != nil {
			slog.ErrorContext(ctx, "Could not commit workspace to Git", "workspace_id", ws, "error", err)
		}
	})
}

// push commits the workspace's definitions when Git push is on.
func (m *Module) push(ctx context.Context, ws string) (SyncResult, error) {
	rules, err := m.rules(ctx, ws)
	if err != nil || !rules.Git.Push || rules.Git.RepositoryID == nil {
		return SyncResult{}, err
	}
	u, err := m.user(ctx, rules.Git.owner)
	if err != nil {
		m.setStatus(ctx, ws, "error", "", err)
		return SyncResult{}, err
	}
	b, err := m.Export(ctx, u, ws)
	if err != nil {
		m.setStatus(ctx, ws, "error", "", err)
		return SyncResult{}, err
	}
	files := map[string][]byte{}
	for name, body := range definitions.ToFiles(b) {
		files[path.Join(rules.Git.Path, name)] = body
	}
	// The message lists the versions deployed since the last commit.
	var lines []string
	author := u.Username
	rows, err := m.DB.Query(ctx, `SELECT kind,name,number,message,author FROM item_versions WHERE workspace_id::text=$1 AND created_at>COALESCE($2,'-infinity'::timestamptz) ORDER BY created_at`, ws, rules.Git.SyncedAt)
	if err == nil {
		for rows.Next() {
			var kind, name, message, who string
			var number int
			if rows.Scan(&kind, &name, &number, &message, &who) == nil {
				line := fmt.Sprintf("%s %s v%d", kind, name, number)
				if message != "" {
					line += ": " + message
				}
				lines, author = append(lines, line), who
			}
		}
		rows.Close()
	}
	message := "Update workspace definitions"
	if len(lines) == 1 {
		message = lines[0]
	} else if len(lines) > 1 {
		message = fmt.Sprintf("Deploy %d changes\n\n%s", len(lines), strings.Join(lines, "\n"))
	}
	repo, cred, err := m.Git.Credentials(ctx, *rules.Git.RepositoryID)
	if err != nil {
		m.setStatus(ctx, ws, "error", "", err)
		return SyncResult{}, err
	}
	var commit string
	var changed bool
	for attempt := 0; attempt < 3; attempt++ {
		commit, changed, err = git.Commit(ctx, repo, cred, definitions.Owned(rules.Git.Path), files, message, author, author+"@wemanageit")
		if !errors.Is(err, git.ErrMoved) {
			break
		}
	}
	if err != nil {
		m.setStatus(ctx, ws, "error", "", err)
		return SyncResult{}, err
	}
	m.setStatus(ctx, ws, "pushed", commit, nil)
	return SyncResult{Commit: commit, Changed: changed}, nil
}

// pull deploys the repository's definitions when they changed (always with
// force); dryRun only plans.
func (m *Module) pull(ctx context.Context, ws string, force, dryRun bool) (SyncResult, error) {
	if !dryRun {
		// One pull of a workspace at a time, across Core instances too.
		unlock, err := m.lockPull(ctx, ws)
		if err != nil {
			return SyncResult{}, err
		}
		defer unlock()
	}
	rules, err := m.rules(ctx, ws)
	if err != nil {
		return SyncResult{}, err
	}
	if rules.Git.RepositoryID == nil {
		return SyncResult{}, errors.New("Choose the workspace's Git repository first")
	}
	u, err := m.user(ctx, rules.Git.owner)
	if err != nil {
		m.setStatus(ctx, ws, "error", "", err)
		return SyncResult{}, err
	}
	repo, cred, err := m.Git.Credentials(ctx, *rules.Git.RepositoryID)
	if err != nil {
		return SyncResult{}, err
	}
	if !force && !dryRun {
		head, err := git.RemoteHead(ctx, repo, cred)
		if err != nil {
			m.setStatus(ctx, ws, "error", "", err)
			return SyncResult{}, err
		}
		if head == rules.Git.Commit {
			return SyncResult{Commit: head}, nil
		}
	}
	commit, files, err := git.Files(ctx, repo, cred, "", rules.Git.Path)
	if err != nil {
		m.setStatus(ctx, ws, "error", "", err)
		return SyncResult{}, err
	}
	b, err := definitions.FromFiles(files, "")
	if err != nil {
		if !dryRun {
			m.setStatus(ctx, ws, "error", commit, err)
		}
		return SyncResult{Commit: commit}, err
	}
	short := commit
	if len(short) > 8 {
		short = short[:8]
	}
	o := Options{Prune: rules.Git.Prune, Message: "Git " + short, DeployApps: true, DryRun: dryRun}
	changes, err := m.Apply(context.WithValue(ctx, fromGitKey{}, true), u, ws, b, o)
	if dryRun {
		return SyncResult{Commit: commit, Changes: changes}, err
	}
	failed := 0
	for _, c := range changes {
		if c.Error != "" {
			failed++
		}
	}
	switch {
	case err != nil:
		m.setStatus(ctx, ws, "error", commit, err)
	case failed > 0:
		err = fmt.Errorf("%d of the changes failed", failed)
		m.setStatus(ctx, ws, "partial", commit, err)
	default:
		m.setStatus(ctx, ws, "pulled", commit, nil)
	}
	return SyncResult{Commit: commit, Changed: true, Changes: changes}, err
}

// Run polls the repositories of workspaces that pull from Git.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(m.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rows, err := m.DB.Query(ctx, `SELECT workspace_id::text FROM delivery_settings WHERE git_pull AND git_repository_id IS NOT NULL
 AND (git_synced_at IS NULL OR git_synced_at<now()-make_interval(secs=>git_interval))`)
		if err != nil {
			continue
		}
		var due []string
		for rows.Next() {
			var ws string
			if rows.Scan(&ws) == nil {
				due = append(due, ws)
			}
		}
		rows.Close()
		for _, ws := range due {
			c, cancel := context.WithTimeout(ctx, 5*time.Minute)
			if _, err := m.pull(c, ws, false, false); err != nil {
				slog.ErrorContext(c, "Git pull of workspace failed", "workspace_id", ws, "error", err)
			}
			cancel()
		}
	}
}

func (m *Module) pushNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	res, err := m.push(r.Context(), r.PathValue("id"))
	if err == nil && res.Commit == "" {
		err = errors.New("Turn on Git push for this workspace first")
	}
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "delivery.git.push", r.PathValue("id"), res.Commit)
	platform.JSON(w, 200, res)
}

func (m *Module) pullNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	res, err := m.pull(r.Context(), r.PathValue("id"), true, false)
	platform.Audit(m.DB, r, "delivery.git.pull", r.PathValue("id"), res.Commit)
	if err != nil && res.Commit == "" {
		platform.Error(w, 409, err.Error())
		return
	}
	if err != nil {
		platform.JSON(w, 207, map[string]any{"commit": res.Commit, "changes": res.Changes, "error": err.Error()})
		return
	}
	platform.JSON(w, 200, res)
}

// gitPlan previews what pulling would change.
func (m *Module) gitPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	res, err := m.pull(r.Context(), r.PathValue("id"), true, true)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

// gitHook pulls at once when the repository says it changed. The secret
// comes from a header (see hookAuthorized) or, for older hooks, ?secret=.
func (m *Module) gitHook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "Webhook payload exceeds 1 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	rules, err := m.rules(r.Context(), r.PathValue("id"))
	if err != nil || rules.Git.secret == "" {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	secret, err := m.gitSecret(r.Context(), rules.WorkspaceID, rules.Git.secret)
	if err != nil || !hookAuthorized(secret, r.Header, r.URL.Query().Get("secret"), body) {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	if !rules.Git.Pull {
		http.Error(w, "Git pull is off for this workspace", http.StatusConflict)
		return
	}
	m.pullSoon(rules.WorkspaceID, func(ctx context.Context, ws string) error {
		_, err := m.pull(ctx, ws, false, false)
		if err != nil {
			slog.ErrorContext(ctx, "Git pull of workspace failed", "workspace_id", ws, "request_id", platform.RequestID(r.Context()), "error", err)
		}
		return err
	})
	w.WriteHeader(http.StatusAccepted)
}

// exportDefinitions returns a workspace's definitions as JSON, or as the
// file format (?format=files: {path: content}).
func (m *Module) exportDefinitions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var only []string
	if k := r.URL.Query().Get("kinds"); k != "" {
		only = strings.Split(k, ",")
	}
	b, err := m.Export(r.Context(), platform.CurrentUser(r), r.PathValue("id"), only...)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if r.URL.Query().Get("format") == "files" {
		out := map[string]string{}
		for name, body := range definitions.ToFiles(b) {
			out[name] = string(body)
		}
		platform.JSON(w, 200, out)
		return
	}
	platform.JSON(w, 200, b)
}

// ImportInput deploys definitions to a workspace: a bundle, or files in
// the file format.
type ImportInput struct {
	Bundle *Bundle           `json:"bundle"`
	Files  map[string]string `json:"files"`
	Env    string            `json:"env"`
	Prune  bool              `json:"prune"`
	Kinds  []string          `json:"kinds"`
	DryRun bool              `json:"dryRun"`
	// Message is the versions' deploy message.
	Message string `json:"message"`
}

// importDefinitions applies definitions as the caller, under the
// workspace's protection: protected workspaces take them only from bypass
// users (promotions and Git apply on their own).
func (m *Module) importDefinitions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ImportInput
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	var b Bundle
	switch {
	case in.Bundle != nil:
		b = *in.Bundle
	case in.Files != nil:
		files := map[string][]byte{}
		for k, v := range in.Files {
			files[k] = []byte(v)
		}
		var err error
		if b, err = definitions.FromFiles(files, in.Env); err != nil {
			var p definitions.Problems
			if errors.As(err, &p) {
				platform.JSON(w, 400, map[string]any{"error": "The definitions have problems", "problems": p})
				return
			}
			platform.Error(w, 400, err.Error())
			return
		}
	default:
		platform.Error(w, 400, "Send a bundle or files")
		return
	}
	ws := r.PathValue("id")
	u := platform.CurrentUser(r)
	rules, err := m.rules(r.Context(), ws)
	if err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	ctx := r.Context()
	if !in.DryRun && rules.Protected {
		if !m.bypasses(ctx, rules, u) {
			platform.Error(w, 403, "This workspace is protected: change it in development and promote")
			return
		}
		platform.Audit(m.DB, r, "delivery.protection.bypass", ws, "import")
	}
	changes, err := m.Apply(ctx, u, ws, b, Options{Prune: in.Prune, Kinds: in.Kinds, DryRun: in.DryRun, Message: in.Message, DeployApps: true})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if !in.DryRun {
		platform.Audit(m.DB, r, "delivery.import", ws, fmt.Sprintf("%d items", len(b.Items)))
	}
	platform.JSON(w, 200, map[string]any{"changes": changes})
}
