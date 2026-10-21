package delivery

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Rules are a workspace's delivery settings: where it promotes to, how it
// is protected, and its Git synchronization.
type Rules struct {
	WorkspaceID string `json:"workspaceId"`
	// PromotesTo pairs a development workspace with its production one.
	PromotesTo *string `json:"promotesTo"`
	// PromotesFrom names the workspaces paired with this one.
	PromotesFrom string `json:"promotesFrom"`
	// Protected refuses direct changes: items arrive by promotion.
	Protected bool `json:"protected"`
	// RequireApprovals promotions here need, from someone other than the
	// requester; RequireCI needs the promoted items' tests to pass.
	RequireApprovals int  `json:"requireApprovals"`
	RequireCI        bool `json:"requireCi"`
	// Restrictions on forking the workspace, apps open to anyone, and
	// public links to runs.
	RestrictForks       bool `json:"restrictForks"`
	RestrictPublicApps  bool `json:"restrictPublicApps"`
	RestrictPublicLinks bool `json:"restrictPublicLinks"`
	// BypassUsers (usernames) and BypassGroups (workspace groups) may skip
	// protection, approvals, CI and restrictions.
	BypassUsers  []string `json:"bypassUsers"`
	BypassGroups []string `json:"bypassGroups"`
	// PathPrefix keeps the workspace's HTTP route paths (/prefix/...), App
	// paths and email trigger addresses (prefix-...) apart from other
	// workspaces' copies; definitions leave it out.
	PathPrefix string  `json:"pathPrefix"`
	Git        GitSync `json:"git"`
	Version    int     `json:"version"`
}

// GitSync keeps the workspace's definitions in a Git repository.
type GitSync struct {
	RepositoryID *string `json:"repositoryId"`
	// Path is the directory in the repository ("" for its root).
	Path string `json:"path"`
	// Push commits deployments; Pull deploys commits (polled every
	// IntervalSeconds, or at once from the webhook); Prune deletes items
	// removed from Git.
	Push            bool       `json:"push"`
	Pull            bool       `json:"pull"`
	Prune           bool       `json:"prune"`
	IntervalSeconds int        `json:"intervalSeconds"`
	Commit          string     `json:"commit"`
	Status          string     `json:"status"`
	Error           string     `json:"error"`
	SyncedAt        *time.Time `json:"syncedAt"`
	// Webhook is the URL the repository calls on push, with the secret as
	// ?secret= for providers that cannot send a header. Prefer sending the
	// secret in a header instead: Authorization: Bearer, X-WMI-Token or
	// X-Gitlab-Token, or sign the body (X-Hub-Signature-256,
	// X-Gitea-Signature, X-Forgejo-Signature). POST
	// /api/workspaces/{id}/git/secret rotates it.
	Webhook string `json:"webhook,omitempty"`
	secret  string
	owner   string
}

func (m *Module) registerRules(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces/{id}/delivery", m.getRules)
	mux.HandleFunc("PUT /api/workspaces/{id}/delivery", m.saveRules)
}

const ruleColumns = `w.id::text,d.promotes_to::text,COALESCE(d.protected,false),COALESCE(d.require_approvals,0),COALESCE(d.require_ci,false),
 COALESCE(d.restrict_forks,false),COALESCE(d.restrict_public_apps,false),COALESCE(d.restrict_public_links,false),COALESCE(d.bypass_users,'{}'),
 COALESCE(d.bypass_groups,'{}'),d.git_repository_id::text,COALESCE(d.git_path,''),COALESCE(d.git_push,false),COALESCE(d.git_pull,false),
 COALESCE(d.git_prune,false),COALESCE(d.git_interval,60),COALESCE(d.git_commit,''),COALESCE(d.git_status,''),COALESCE(d.git_error,''),d.git_synced_at,
 COALESCE(d.git_secret,''),COALESCE(d.owner_id::text,''),COALESCE(d.version,0),COALESCE(d.path_prefix,''),
 COALESCE((SELECT string_agg(s.name,', ' ORDER BY s.name) FROM delivery_settings p JOIN workspaces s ON s.id=p.workspace_id WHERE p.promotes_to=w.id),'')`

func scanRules(row pgx.Row) (Rules, error) {
	var r Rules
	err := row.Scan(&r.WorkspaceID, &r.PromotesTo, &r.Protected, &r.RequireApprovals, &r.RequireCI, &r.RestrictForks, &r.RestrictPublicApps,
		&r.RestrictPublicLinks, &r.BypassUsers, &r.BypassGroups, &r.Git.RepositoryID, &r.Git.Path, &r.Git.Push, &r.Git.Pull, &r.Git.Prune,
		&r.Git.IntervalSeconds, &r.Git.Commit, &r.Git.Status, &r.Git.Error, &r.Git.SyncedAt, &r.Git.secret, &r.Git.owner, &r.Version, &r.PathPrefix, &r.PromotesFrom)
	return r, err
}

// rules reads a workspace's rules (the defaults when none are saved).
func (m *Module) rules(ctx context.Context, ws string) (Rules, error) {
	return scanRules(m.DB.QueryRow(ctx, `SELECT `+ruleColumns+` FROM workspaces w LEFT JOIN delivery_settings d ON d.workspace_id=w.id WHERE w.id::text=$1`, ws))
}

func (m *Module) shownRules(ctx context.Context, r Rules) Rules {
	if r.Git.secret != "" && m.Base != nil {
		if secret, err := m.gitSecret(ctx, r.WorkspaceID, r.Git.secret); err == nil {
			r.Git.Webhook = m.webhookURL(ctx, r.WorkspaceID, secret)
		}
	}
	return r
}

func (m *Module) getRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rules, err := m.rules(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	platform.JSON(w, 200, m.shownRules(r.Context(), rules))
}

func (in *Rules) validate() error {
	switch {
	case in.RequireApprovals < 0 || in.RequireApprovals > 10:
		return errors.New("Require up to 10 approvals")
	case len(in.BypassUsers) > 100 || len(in.BypassGroups) > 100:
		return errors.New("Name up to 100 bypass users and groups")
	case in.Git.IntervalSeconds != 0 && (in.Git.IntervalSeconds < 10 || in.Git.IntervalSeconds > 86400):
		return errors.New("Poll Git every 10 seconds to a day")
	case strings.Contains(in.Git.Path, "..") || strings.HasPrefix(in.Git.Path, "/"):
		return errors.New("Use a repository-relative directory")
	case (in.Git.Push || in.Git.Pull) && in.Git.RepositoryID == nil:
		return errors.New("Choose the Git repository")
	case in.PromotesTo != nil && *in.PromotesTo == in.WorkspaceID:
		return errors.New("A workspace cannot promote to itself")
	case in.PathPrefix != "" && !prefixPattern.MatchString(in.PathPrefix):
		return errors.New("Use a path prefix of lowercase letters, digits and dashes")
	}
	if in.Git.IntervalSeconds == 0 {
		in.Git.IntervalSeconds = 60
	}
	in.Git.Path = strings.Trim(in.Git.Path, "/")
	return nil
}

func (m *Module) saveRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Rules
	if !platform.Decode(w, r, &in) {
		return
	}
	in.WorkspaceID = r.PathValue("id")
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	current, err := m.rules(r.Context(), in.WorkspaceID)
	if err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	// Protection would be pointless if anyone could turn it off.
	u := platform.CurrentUser(r)
	if current.Protected && len(current.BypassUsers)+len(current.BypassGroups) > 0 && !m.bypasses(r.Context(), current, u) {
		platform.Error(w, 403, "Only the workspace's bypass users and groups change its protection")
		return
	}
	// The webhook secret is stored sealed (a legacy clear one is sealed now).
	secret, err := m.sealedGitSecret(current.Git.secret)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO delivery_settings(workspace_id,promotes_to,protected,require_approvals,require_ci,restrict_forks,
 restrict_public_apps,restrict_public_links,bypass_users,bypass_groups,git_repository_id,git_path,git_push,git_pull,git_prune,git_interval,git_secret,owner_id,path_prefix)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$20)
 ON CONFLICT(workspace_id) DO UPDATE SET promotes_to=$2,protected=$3,require_approvals=$4,require_ci=$5,restrict_forks=$6,restrict_public_apps=$7,
 restrict_public_links=$8,bypass_users=$9,bypass_groups=$10,git_repository_id=$11,git_path=$12,git_push=$13,git_pull=$14,git_prune=$15,git_interval=$16,
 owner_id=$18,path_prefix=$20,git_commit=CASE WHEN delivery_settings.git_repository_id IS DISTINCT FROM $11 OR delivery_settings.git_path<>$12 THEN '' ELSE delivery_settings.git_commit END,
 version=delivery_settings.version+1 WHERE delivery_settings.version=$19`,
		in.WorkspaceID, in.PromotesTo, in.Protected, in.RequireApprovals, in.RequireCI, in.RestrictForks, in.RestrictPublicApps, in.RestrictPublicLinks,
		nonNil(in.BypassUsers), nonNil(in.BypassGroups), in.Git.RepositoryID, in.Git.Path, in.Git.Push, in.Git.Pull, in.Git.Prune, in.Git.IntervalSeconds,
		secret, u.ID, in.Version, in.PathPrefix)
	if err != nil {
		platform.Error(w, 400, "Choose an existing workspace and repository")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them")
		return
	}
	platform.Audit(m.DB, r, "delivery.settings.save", in.WorkspaceID, "success")
	saved, _ := m.rules(r.Context(), in.WorkspaceID)
	platform.JSON(w, 200, m.shownRules(r.Context(), saved))
}

var prefixPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
