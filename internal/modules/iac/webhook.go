package iac

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// hookEvent is what a webhook delivery asks for.
type hookEvent struct {
	Kind string // push or merge_request; "" to ignore
	// Branch is the pushed branch, or the merge request's target.
	Branch string
	// For merge requests: its number, head commit, source branch, author
	// and whether it comes from a fork.
	Number       string
	Commit       string
	SourceBranch string
	Author       string
	Fork         bool
	Reason       string
}

// readEvent reads a push or a merge request from a provider's delivery.
// Only opened, updated and reopened merge requests count.
func readEvent(provider string, h http.Header, body []byte) hookEvent {
	if git.IsPushEvent(provider, h) {
		var e struct {
			Ref     string `json:"ref"`
			Deleted bool   `json:"deleted"`
			After   string `json:"after"`
		}
		if json.Unmarshal(body, &e) != nil || e.Deleted || e.After == strings.Repeat("0", 40) || !strings.HasPrefix(e.Ref, "refs/heads/") {
			return hookEvent{Reason: "Not a push to a branch"}
		}
		return hookEvent{Kind: "push", Branch: strings.TrimPrefix(e.Ref, "refs/heads/")}
	}
	switch {
	case provider == "gitlab" && h.Get("X-Gitlab-Event") == "Merge Request Hook":
		var e struct {
			User struct {
				Username string `json:"username"`
			} `json:"user"`
			Attrs struct {
				IID             int    `json:"iid"`
				Action          string `json:"action"`
				State           string `json:"state"`
				SourceProjectID int64  `json:"source_project_id"`
				TargetProjectID int64  `json:"target_project_id"`
				SourceBranch    string `json:"source_branch"`
				TargetBranch    string `json:"target_branch"`
				LastCommit      struct {
					ID string `json:"id"`
				} `json:"last_commit"`
			} `json:"object_attributes"`
		}
		if json.Unmarshal(body, &e) != nil {
			return hookEvent{Reason: "Invalid merge request event"}
		}
		a := e.Attrs
		if a.State != "opened" || (a.Action != "open" && a.Action != "update" && a.Action != "reopen") {
			return hookEvent{Reason: "Only opened and updated merge requests are planned"}
		}
		return hookEvent{Kind: "merge_request", Branch: a.TargetBranch, Number: "!" + strconv.Itoa(a.IID), Commit: strings.ToLower(a.LastCommit.ID),
			SourceBranch: a.SourceBranch, Author: strings.ToLower(e.User.Username), Fork: a.SourceProjectID != a.TargetProjectID}
	case (provider == "github" && h.Get("X-Github-Event") == "pull_request") || ((provider == "gitea" || provider == "forgejo") && (h.Get("X-Gitea-Event") == "pull_request" || h.Get("X-Forgejo-Event") == "pull_request")):
		var e struct {
			Action string `json:"action"`
			Number int    `json:"number"`
			PR     struct {
				State string `json:"state"`
				User  struct {
					Login string `json:"login"`
				} `json:"user"`
				Head struct {
					SHA  string `json:"sha"`
					Ref  string `json:"ref"`
					Repo struct {
						FullName string `json:"full_name"`
					} `json:"repo"`
				} `json:"head"`
				Base struct {
					Ref  string `json:"ref"`
					Repo struct {
						FullName string `json:"full_name"`
					} `json:"repo"`
				} `json:"base"`
			} `json:"pull_request"`
		}
		if json.Unmarshal(body, &e) != nil {
			return hookEvent{Reason: "Invalid pull request event"}
		}
		if e.PR.State != "open" || (e.Action != "opened" && e.Action != "synchronize" && e.Action != "synchronized" && e.Action != "reopened") {
			return hookEvent{Reason: "Only opened and updated merge requests are planned"}
		}
		return hookEvent{Kind: "merge_request", Branch: e.PR.Base.Ref, Number: "#" + strconv.Itoa(e.Number), Commit: strings.ToLower(e.PR.Head.SHA),
			SourceBranch: e.PR.Head.Ref, Author: strings.ToLower(e.PR.User.Login), Fork: e.PR.Head.Repo.FullName == "" || !strings.EqualFold(e.PR.Head.Repo.FullName, e.PR.Base.Repo.FullName)}
	}
	return hookEvent{Reason: "Only pushes and merge requests start plans"}
}

// webhook starts plans for a signed push or merge request delivery
// (POST /hooks/iac/{id}). It authenticates the delivery with the
// project's own secret before reading anything else from it.
func (m *Module) webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Webhook payload exceeds 1 MiB")
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	var owner tenant.ID
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT tenant_id,webhook_secret FROM iac_projects WHERE id=$1`, id).Scan(&owner, &sealed) != nil || sealed == "" {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	ctx := tenant.With(r.Context(), owner)
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, id, int64(owner)))
	if err != nil {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	secret, _, err := m.Vault.OpenFor("iac.webhook", p.ID, sealed)
	repo, repoErr := m.Git.Repository(ctx, p.RepositoryID)
	if err != nil || repoErr != nil || !git.VerifyPushSignature(repo.Provider, secret, body, r.Header) {
		platform.Error(w, 401, "Invalid webhook authentication")
		return
	}
	branch := p.Branch
	if branch == "" {
		branch = repo.Branch
	}
	ev := readEvent(repo.Provider, r.Header, body)
	switch {
	case ev.Kind == "":
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": ev.Reason})
		return
	case ev.Branch != branch:
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "Only the project's branch is planned"})
		return
	case ev.Kind == "push" && !p.PushPlans:
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "Plans on push are off for this project"})
		return
	case ev.Kind == "merge_request" && !p.MergeRequestPlans:
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "Merge request plans are off for this project"})
		return
	case ev.Kind == "merge_request" && ev.Fork && !p.ForkPlans:
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "Plans of merge requests from forks are off for this project"})
		return
	case ev.Kind == "merge_request" && !fullSHA(ev.Commit):
		platform.Error(w, 400, "The merge request names no commit")
		return
	}
	// The person webhook runs act as: whoever set the secret, while they
	// are active and may still start plans.
	var actor platform.User
	if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, m.webhookOwner(ctx, p.ID)).Scan(&actor.ID, &actor.Username, &actor.Role) != nil ||
		(actor.Role != "admin" && (m.HasRight == nil || !m.HasRight(ctx, actor.ID, "iac.plan"))) {
		platform.Error(w, 403, "The person who set the webhook may no longer start plans; set it again")
		return
	}
	t := trigger{Kind: ev.Kind}
	if ev.Kind == "merge_request" {
		t.Commit, t.MergeRequest = ev.Commit, ev.Number
		t.Untrusted = ev.Fork || !contains(p.TrustedAuthors, ev.Author)
		if !t.Untrusted {
			// A trusted plan gets the environment's Credentials, so its
			// commit must be the head of the merge request's branch in
			// the repository itself, not just what the delivery says.
			check, cancel := context.WithTimeout(ctx, 30*time.Second)
			src, err := m.Git.Resolve(check, repo)
			if err == nil {
				head := src.Repo
				head.Branch, head.Commit = ev.SourceBranch, ""
				var sha string
				if sha, err = git.RemoteHead(check, head, src.Credential); err == nil && sha != ev.Commit {
					err = git.ErrCommitNotOnBranch
				}
			}
			cancel()
			if err != nil {
				t.Untrusted = true
			}
		}
	}
	if actor.Role != "admin" {
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: "right:iac.plan", Role: actor.Role})
		actor.Role = "admin"
	}
	ctx = platform.WithUser(ctx, actor)
	var queued []string
	for _, e := range m.hookEnvironments(ctx, p.ID) {
		run, j, err := m.queue(ctx, actor, p, e, t)
		if err != nil {
			jobs.Accepted(w, j, err)
			return
		}
		queued = append(queued, run.ID)
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "iac.webhook.plan", Resource: "iac-project:" + p.ID,
		Outcome: "success", Address: platform.ClientAddress(r), Details: map[string]any{"event": ev.Kind, "runs": queued, "untrusted": t.Untrusted}})
	platform.JSON(w, 202, map[string]any{"status": "queued", "runIds": queued})
}

// webhookOwner is the ID of the person webhook runs act as.
func (m *Module) webhookOwner(ctx context.Context, project string) string {
	var id string
	_ = m.DB.QueryRow(ctx, `SELECT webhook_owner FROM iac_projects WHERE id=$1`, project).Scan(&id)
	return id
}

// hookEnvironments reads a project's environments for a webhook, at most
// ten, so one delivery does bounded work.
func (m *Module) hookEnvironments(ctx context.Context, project string) []Environment {
	list, err := m.environments(ctx, project)
	if err != nil {
		return nil
	}
	if len(list) > 10 {
		list = list[:10]
	}
	return list
}
