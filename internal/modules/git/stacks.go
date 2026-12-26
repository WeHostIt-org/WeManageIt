package git

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Git Stacks: Compose Stacks whose source is a saved repository. The
// stacks module runs them; this file fetches their commits, checks their
// repositories, receives their webhooks, and converts repository
// deployments into them.

// FetchStack fetches a Git Stack's commit with its files: a tar of the
// commit and the contents of its Compose files.
func (m *Module) FetchStack(ctx context.Context, g stacks.GitSource, envFiles []string, out io.Writer) (*stacks.GitCheckout, error) {
	repo, err := m.getRepo(ctx, g.RepositoryID)
	if err != nil {
		return nil, errors.New("The Stack's Git repository was deleted")
	}
	if g.Branch != "" {
		repo.Branch = g.Branch
	}
	repo.Commit = ""
	c, err := m.credential(ctx, repo)
	if err != nil {
		return nil, err
	}
	if g.Commit != "" {
		fmt.Fprintf(out, "Fetching %s at %s with its files.\n", repo.Name, g.Commit[:12])
	} else {
		fmt.Fprintf(out, "Fetching %s (%s) with its files.\n", repo.Name, repo.Branch)
	}
	tree, err := OpenTree(ctx, repo, c, g.Commit)
	if err != nil {
		return nil, err
	}
	closeTree := true
	defer func() {
		if closeTree {
			tree.Close()
		}
	}()
	files := []string{}
	for _, f := range g.Files() {
		content, err := tree.Read(f)
		if err != nil {
			return nil, err
		}
		files = append(files, content)
	}
	// Env files the repository has are kept with the deploy, keys only.
	env := []stacks.RecordFile{}
	for _, f := range envFiles {
		if mode, err := tree.run(1024, "ls-tree", tree.commit, "--", f); err != nil || strings.TrimSpace(mode) == "" {
			continue
		}
		if content, err := tree.Read(f); err == nil {
			env = append(env, stacks.RecordFile{Path: f, Content: stacks.MaskEnv(content)})
		}
	}
	file, err := os.CreateTemp("", "wmi-git-stack-*.tar")
	if err != nil {
		return nil, err
	}
	err = tree.Archive(file, MaxTree)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(file.Name())
		return nil, err
	}
	commit := tree.Commit()
	tree.Close()
	closeTree = false
	fmt.Fprintf(out, "Resolved commit %s.\n", commit)
	return &stacks.GitCheckout{Commit: commit, Branch: repo.Branch, Archive: file.Name(), Files: files, EnvFiles: env, Close: func() { os.Remove(file.Name()) }}, nil
}

// StackRepository checks that a Git Stack's repository exists.
func (m *Module) StackRepository(ctx context.Context, id string) error {
	if _, err := m.getRepo(ctx, id); err != nil {
		return errors.New("Choose a saved Git repository")
	}
	return nil
}

// StackPlace is where a Git Stack's files come from.
func (m *Module) StackPlace(ctx context.Context, g stacks.GitSource) (string, string, error) {
	repo, err := m.getRepo(ctx, g.RepositoryID)
	if err != nil {
		return "", "", errors.New("The Stack's Git repository was deleted")
	}
	return repo.URL, branchOf(g, repo), nil
}

// branchOf is the branch a Git Stack follows.
func branchOf(g stacks.GitSource, repo Repo) string {
	if g.Branch != "" {
		return g.Branch
	}
	return repo.Branch
}

// stackHook receives a Git Stack's webhook: /hooks/stack/{id}/deploy
// deploys the pushed commit, /hooks/stack/{id}/refresh records it.
func (m *Module) stackHook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	action := r.PathValue("action")
	if action != "deploy" && action != "refresh" {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024*1024))
	if err != nil {
		platform.Error(w, 413, "Webhook payload exceeds 1 MiB")
		return
	}
	s, err := m.Stacks.WebhookTarget(r.Context(), r.PathValue("id"))
	if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil || s.Configuration.Webhook == nil || !s.Configuration.Webhook.Enabled {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	repo, err := m.getRepo(r.Context(), s.Configuration.Git.RepositoryID)
	if err != nil {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	var sealed, owner string
	if m.DB.QueryRow(r.Context(), `SELECT webhook_secret,COALESCE(webhook_owner::text,'') FROM stacks WHERE id=$1`, s.ID).Scan(&sealed, &owner) != nil || sealed == "" {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	secret, err := m.Vault.Open(sealed)
	provider := repo.Provider
	if s.Configuration.Webhook.Auth != "" {
		provider = s.Configuration.Webhook.Auth
	}
	if err != nil || !validSignature(provider, secret, body, r.Header) {
		platform.Error(w, 401, "Invalid webhook authentication")
		return
	}
	var event struct {
		Ref     string `json:"ref"`
		Deleted bool   `json:"deleted"`
		After   string `json:"after"`
	}
	if json.Unmarshal(body, &event) != nil {
		platform.Error(w, 400, "Invalid event JSON")
		return
	}
	g := s.Configuration.Git
	if !pushEvent(provider, r.Header) || event.Ref != "refs/heads/"+branchOf(*g, repo) || event.Deleted || !fullSHA.MatchString(event.After) || g.Commit != "" {
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "Only pushes to the Stack's unpinned branch trigger work"})
		return
	}
	var user platform.User
	if owner == "" || m.DB.QueryRow(r.Context(), `SELECT id,username,role FROM users WHERE id::text=$1 AND status='active'`, owner).Scan(&user.ID, &user.Username, &user.Role) != nil || user.Role != "admin" {
		platform.Error(w, 403, "The administrator who set this webhook's secret is no longer active; set it again")
		return
	}
	digest := sha256.Sum256(append([]byte(action+":"), body...))
	if prior, ok := m.delivered(r.Context(), s.ID, hex.EncodeToString(digest[:])); ok {
		platform.JSON(w, 200, map[string]string{"status": "duplicate", "jobId": prior})
		return
	}
	if m.Pushed != nil && branchOf(*g, repo) == repo.Branch {
		go m.Pushed(context.WithoutCancel(r.Context()), repo.ID)
	}
	var job jobs.Job
	if action == "refresh" {
		job, err = m.Jobs.Enqueue(r.Context(), user, "git.stack-refresh", "git-stack:"+s.ID, s.Name+" · webhook refresh", stackRefresh{StackID: s.ID, Commit: event.After})
	} else {
		var p jobs.Prepared
		p, err = m.Stacks.PreparePush(r.Context(), s.ID, event.After, s.Configuration.Webhook.ForceDeploy)
		if err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		job, err = m.Jobs.Enqueue(r.Context(), user, p.Kind, p.Resource, p.Label+" · push "+event.After[:12], p.Payload)
	}
	if err != nil {
		jobs.Accepted(w, job, err)
		return
	}
	m.recordDelivery(r.Context(), s.ID, hex.EncodeToString(digest[:]), job.ID)
	jobs.Accepted(w, job, nil)
}

// delivered finds a Stack webhook delivery already accepted.
func (m *Module) delivered(ctx context.Context, stack, digest string) (string, bool) {
	var job string
	err := m.DB.QueryRow(ctx, `SELECT job_id::text FROM git_stack_deliveries WHERE stack_id::text=$1 AND digest=$2`, stack, digest).Scan(&job)
	return job, err == nil
}

func (m *Module) recordDelivery(ctx context.Context, stack, digest, job string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO git_stack_deliveries(stack_id,digest,job_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, stack, digest, job)
}

type stackRefresh struct {
	StackID, Commit string
}

func (m *Module) refreshStack(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in stackRefresh
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid Git Stack refresh")
	}
	return m.Stacks.RefreshGit(ctx, in.StackID, in.Commit, out)
}

// fanOut deploys the Git Stacks of a repository with webhooks on, for a
// push to /hooks/git/{id}: repositories converted to Git Stacks keep the
// webhook their provider already calls.
func (m *Module) fanOut(ctx context.Context, repo Repo, branch, commit string, user platform.User) ([]string, error) {
	list, err := m.Stacks.GitStacks(ctx, repo.ID)
	if err != nil {
		return nil, err
	}
	queued := []string{}
	for _, s := range list {
		g, hook := s.Configuration.Git, s.Configuration.Webhook
		if hook == nil || !hook.Enabled || g.Commit != "" || branchOf(*g, repo) != branch {
			continue
		}
		p, err := m.Stacks.PreparePush(ctx, s.ID, commit, hook.ForceDeploy)
		if err != nil {
			return queued, err
		}
		j, err := m.Jobs.Enqueue(ctx, user, p.Kind, p.Resource, p.Label+" · push "+commit[:12], p.Payload)
		if err != nil {
			return queued, err
		}
		queued = append(queued, j.ID)
	}
	return queued, nil
}

// stackSecret sets a Git Stack's webhook secret: generated, or the
// administrator's own (24–256 characters). It is shown once.
func (m *Module) stackSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Secret string `json:"secret"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	custom := in.Secret != ""
	if custom && (len(in.Secret) < 24 || len(in.Secret) > 256 || strings.ContainsAny(in.Secret, "\x00\r\n")) {
		platform.Error(w, 400, "Use a secret of 24–256 characters on one line")
		return
	}
	if !custom {
		in.Secret = strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	}
	id := r.PathValue("id")
	s, err := m.Stacks.WebhookTarget(r.Context(), id)
	if err != nil || s.Configuration.Source != "git" {
		platform.Error(w, 404, "Git Stack not found")
		return
	}
	u := platform.CurrentUser(r)
	tag, err := m.DB.Exec(r.Context(), `UPDATE stacks SET webhook_secret=$2,webhook_owner=$3 WHERE id=$1`, id, m.Vault.Seal(in.Secret), u.ID)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 500, "Could not set the webhook secret")
		return
	}
	outcome := "generated"
	if custom {
		outcome = "custom"
	}
	platform.Audit(m.DB, r, "stack.webhook.secret", id, outcome)
	out := map[string]string{"deploy": "/hooks/stack/" + id + "/deploy", "refresh": "/hooks/stack/" + id + "/refresh"}
	if !custom {
		out["secret"] = in.Secret
	}
	platform.JSON(w, 200, out)
}

// ConvertResult is what converting a repository deployment did.
type ConvertResult struct {
	StackID string `json:"stackId"`
	Adopted bool   `json:"adopted"`
}

// convert turns a repository's deployment into a Git Stack: the saved
// Stack of the same server and project is adopted (keeping its id,
// environment, shared values, arguments and update policies) or created,
// the repository keeps only its source settings, and its automation and
// deploy triggers move to the Stack. Nothing is deployed.
func (m *Module) convert(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if m.repoLocked(w, r, id) {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	res, err := m.Convert(r.Context(), id, in.Version, platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

// Convert converts one repository deployment (see convert); version 0
// skips the edit check.
func (m *Module) Convert(ctx context.Context, id string, version int, actor platform.User) (ConvertResult, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return ConvertResult{}, errors.New("Repository storage unavailable")
	}
	defer tx.Rollback(ctx)
	repo, err := scanRepo(tx.QueryRow(ctx, `SELECT `+repoColumns+` FROM git_repositories WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return ConvertResult{}, errors.New("Repository not found")
	}
	if version != 0 && version != repo.Version {
		return ConvertResult{}, errors.New("The repository changed; reload it before converting")
	}
	if repo.EnvironmentID == "" || repo.Project == "" || repo.ComposePath == "" {
		return ConvertResult{}, errors.New("This repository does not deploy a Compose project")
	}
	// Automation, triggers and Resource Syncs belong to modules a test Core
	// may leave out; Postgres resolves table names before running a query.
	var syncs, automations, triggers, managed bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('gitops_resources') IS NOT NULL,to_regclass('gitops_automations') IS NOT NULL,to_regclass('webhook_triggers') IS NOT NULL`).Scan(&syncs, &automations, &triggers); err != nil {
		return ConvertResult{}, err
	}
	if syncs {
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM gitops_resources WHERE kind='repository' AND key=$1)`, repo.Name).Scan(&managed); err != nil {
			return ConvertResult{}, err
		}
	}
	if managed {
		return ConvertResult{}, errors.New("A Resource Sync manages this repository; declare the Git Stack in its TOML instead")
	}
	var snapshot string
	if err = tx.QueryRow(ctx, `SELECT snapshot FROM git_repositories WHERE id=$1`, id).Scan(&snapshot); err != nil {
		return ConvertResult{}, err
	}
	definition := ""
	if snapshot != "" {
		if definition, err = m.Vault.Open(snapshot); err != nil {
			return ConvertResult{}, err
		}
	}
	dir, file := path.Split(repo.ComposePath)
	git := &stacks.GitSource{RepositoryID: repo.ID, Commit: repo.Commit, RunDirectory: strings.TrimSuffix(dir, "/"), FilePaths: []string{file}}
	c := stacks.Configuration{Source: "git", Files: []stacks.ComposeFile{}, HostFiles: []string{}, Bindings: map[string]string{}, Arguments: map[string][]string{}, IgnoredServices: []string{}}
	var stackID, sealed string
	adopted := false
	err = tx.QueryRow(ctx, `SELECT id::text,configuration FROM stacks WHERE environment_id::text=$1 AND name=$2 FOR UPDATE`, repo.EnvironmentID, repo.Project).Scan(&stackID, &sealed)
	switch {
	case err == nil:
		adopted = true
		if sealed != "" {
			raw, err := m.Vault.Open(sealed)
			if err != nil || json.Unmarshal([]byte(raw), &c) != nil {
				return ConvertResult{}, errors.New("Could not read the existing Stack's settings")
			}
		}
		// Stack commands run only for a Stack of host files; a Git Stack
		// with them could not run its actions.
		if c.HasScripts() {
			return ConvertResult{}, fmt.Errorf("The Stack %s runs commands for some actions. Set its actions back to Compose (Default) under Commands first, then convert", repo.Project)
		}
		c.Source, c.Files, c.HostFiles = "git", []stacks.ComposeFile{}, []string{}
	case errors.Is(err, pgx.ErrNoRows):
		stackID = platform.ID()
	default:
		return ConvertResult{}, err
	}
	c.Git = git
	if repo.Webhook && repo.AutoDeploy {
		c.Webhook = &stacks.Webhook{Enabled: true}
	}
	raw, _ := json.Marshal(c)
	if adopted {
		_, err = tx.Exec(ctx, `UPDATE stacks SET definition=$2,configuration=$3,repository_id=$4,git_commit=$5,git_latest=$5,saved_by=$6,updated_at=now(),version=version+1 WHERE id=$1`, stackID, m.Vault.Seal(definition), m.Vault.Seal(string(raw)), repo.ID, repo.LastCommit, actor.Username)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,configuration,repository_id,git_commit,git_latest,saved_by) VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8)`, stackID, repo.EnvironmentID, repo.Project, m.Vault.Seal(definition), m.Vault.Seal(string(raw)), repo.ID, repo.LastCommit, actor.Username)
	}
	if err != nil {
		return ConvertResult{}, errors.New("Could not save the Git Stack")
	}
	// The repository keeps its source settings and webhook; /hooks/git
	// now deploys its Git Stacks.
	if _, err = tx.Exec(ctx, `UPDATE git_repositories SET environment_id=NULL,project='',compose_path='',auto_deploy=false,repository_files=false,version=version+1 WHERE id=$1`, repo.ID); err != nil {
		return ConvertResult{}, err
	}
	if automations {
		if _, err = tx.Exec(ctx, `UPDATE gitops_automations SET target_kind='stack',target_id=$2,version=version+1,attempted_commit='' WHERE target_kind='repository' AND target_id::text=$1`, repo.ID, stackID); err != nil {
			return ConvertResult{}, fmt.Errorf("Could not move the repository's automation: %w", err)
		}
	}
	if triggers {
		if _, err = tx.Exec(ctx, `UPDATE webhook_triggers SET action='stack.deploy',target_id=$2,version=version+1 WHERE repository_id::text=$1 AND action='git.deploy'`, repo.ID, stackID); err != nil {
			return ConvertResult{}, fmt.Errorf("Could not move the repository's triggers: %w", err)
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'git.repository.convert',$2,$3)`, actor.Username, repo.ID, "stack "+stackID); err != nil {
		return ConvertResult{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ConvertResult{}, err
	}
	return ConvertResult{StackID: stackID, Adopted: adopted}, nil
}

// StackHead returns the commit at the head of a Git Stack's branch, or its
// pin, for polling.
func (m *Module) StackHead(ctx context.Context, g stacks.GitSource) (string, error) {
	if g.Commit != "" {
		return strings.ToLower(g.Commit), nil
	}
	r, err := m.getRepo(ctx, g.RepositoryID)
	if err != nil {
		return "", errors.New("Repository not found")
	}
	r.Branch, r.Commit = branchOf(g, r), ""
	c, err := m.credential(ctx, r)
	if err != nil {
		return "", err
	}
	head := m.head
	if head == nil {
		head = RemoteHead
	}
	return head(ctx, r, c)
}
