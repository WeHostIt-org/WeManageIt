package iac

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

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
	// Commit is the pushed commit, or the merge request's head; Number a
	// merge request's number and Fork whether it comes from a fork. None
	// of it decides trust: a merge request's plan is untrusted until a
	// person approves its commit in WeManageIt.
	Number string
	Commit string
	Fork   bool
	Reason string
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
		return hookEvent{Kind: "push", Branch: strings.TrimPrefix(e.Ref, "refs/heads/"), Commit: strings.ToLower(e.After)}
	}
	switch {
	case provider == "gitlab" && h.Get("X-Gitlab-Event") == "Merge Request Hook":
		var e struct {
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
			Fork: a.SourceProjectID != a.TargetProjectID}
	case (provider == "github" && h.Get("X-Github-Event") == "pull_request") || ((provider == "gitea" || provider == "forgejo") && (h.Get("X-Gitea-Event") == "pull_request" || h.Get("X-Forgejo-Event") == "pull_request")):
		var e struct {
			Action string `json:"action"`
			Number int    `json:"number"`
			PR     struct {
				State string `json:"state"`
				Head  struct {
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
			Fork: e.PR.Head.Repo.FullName == "" || !strings.EqualFold(e.PR.Head.Repo.FullName, e.PR.Base.Repo.FullName)}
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
	var projectTenant tenant.ID
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT tenant_id,webhook_secret FROM iac_projects WHERE id=$1`, id).Scan(&projectTenant, &sealed) != nil || sealed == "" {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	// An archived tenant's projects take no pushes (stage 8): the answer
	// is the one for a webhook that does not exist.
	if platform.TenantArchived(r.Context(), m.DB, projectTenant) {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	ctx := tenant.With(r.Context(), projectTenant)
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, id, int64(projectTenant)))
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
	case !fullSHA(ev.Commit):
		platform.Error(w, 400, "The delivery names no commit")
		return
	}
	// The person webhook runs act as: whoever set or last confirmed the
	// webhook, while they are active, may start plans and see the project.
	owner := m.webhookOwner(ctx, p.ID)
	if owner == "" {
		platform.Error(w, 403, "Webhook plans are paused until someone confirms the webhook after the project changed")
		return
	}
	actor, err := m.mayPlan(ctx, owner, p)
	if err != nil {
		platform.Error(w, 403, "The person who set the webhook may no longer start plans of this project; confirm it again")
		return
	}
	// A delivery is acted on once: a repeated delivery ID is ignored.
	if delivery := deliveryID(r.Header); delivery != "" {
		tag, err := m.DB.Exec(ctx, `INSERT INTO iac_deliveries(project_id,delivery,tenant_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.ID, delivery, int64(projectTenant))
		if err != nil {
			platform.Error(w, 503, "Webhook unavailable")
			return
		}
		if tag.RowsAffected() == 0 {
			platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "This delivery was already received"})
			return
		}
	}
	t := trigger{Kind: ev.Kind, Commit: ev.Commit}
	if ev.Kind == "merge_request" {
		// Nothing in a delivery decides trust: the plan gets no Credential
		// or secret until a person approves this commit in WeManageIt.
		t.MergeRequest, t.Untrusted = ev.Number, true
	} else {
		// A push plan runs with Credentials, so its commit must be the
		// branch's head at the Git host, not just what the delivery says.
		head, err := m.branchHead(ctx, p)
		if err != nil {
			platform.Error(w, 502, "Could not ask the Git host for the branch's head")
			return
		}
		if head != ev.Commit {
			platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "The pushed commit is not the branch's head"})
			return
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
		if errors.Is(err, errTooMany) {
			platform.Error(w, 429, err.Error())
			return
		}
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

// deliveryID is a delivery's own ID, which providers keep on redelivery.
func deliveryID(h http.Header) string {
	for _, k := range []string{"X-Gitlab-Event-UUID", "X-Github-Delivery", "X-Gitea-Delivery", "X-Forgejo-Delivery", "X-Gogs-Delivery"} {
		if v := strings.TrimSpace(h.Get(k)); v != "" && len(v) <= 200 {
			return k + ":" + v
		}
	}
	return ""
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
