package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/automation"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/readiness"
	"wemanageit/internal/modules/registries"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/updatebot"
	"wemanageit/internal/modules/updates"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// updateBotSources are the modules update proposals read and act through.
// What an edition does not serve is left out: WeSecureIt has neither Git
// repositories nor Stacks, and proposes updates of Servers' containers.
type updateBotSources struct {
	db         *pgxpool.Pool
	env        *environments.Module
	registries *registries.Module
	git        *git.Module
	stacks     *stacks.Module
	containers *containers.Module
	automation *automation.Module
	fleets     *fleets.Module
	updates    *updates.Module
	changes    *changes.Module
	alerts     *alerts.Module
	has        func(string) bool
}

func (s updateBotSources) wire(m *updatebot.Module) {
	m.Tags, m.Digest = s.registries.RemoteTags, s.registries.RemoteDigest
	m.Configured, m.Annotations = s.registries.Configured, s.registries.Annotations
	m.Containers = s.containers.ListLive
	m.ReplaceImage, m.RemoveContainer, m.TagImage = s.containers.ReplaceImage, s.containers.RemoveNow, s.containers.TagImage
	m.Pull = s.containers.Pull
	m.Audit = func(ctx context.Context, e platform.AuditEntry) error { return platform.WriteAudit(ctx, s.db, e) }
	m.Owned, m.Foreign = s.owned, workload.LabelsUntrusted
	m.ContainerResource = func(ctx context.Context, environmentID, name string) (string, error) {
		p, err := s.containers.PrepareRedeploy(ctx, environmentID, name, false)
		return p.Resource, err
	}
	m.Updates, m.Decisions = s.updates, s.has("updates")
	m.Kinds = []string{updatebot.Server}
	if s.has("stacks") {
		m.Kinds = append([]string{updatebot.Stack}, m.Kinds...)
		m.Stack, m.SaveStack = s.stack, s.stacks.RefreshDefinition
		m.RedeployStack = s.stacks.PrepareRedeploy
	}
	if s.has("git") {
		m.Kinds = append([]string{updatebot.Repository}, m.Kinds...)
		m.Git, m.Affected = s.git, s.affected
	}
	if s.has("backuppolicies") {
		m.BackupGate = s.updates.BackupGate
	}
	if s.has("fleets") {
		m.Policy = func(ctx context.Context, environmentID, name, image string) error {
			e, _, err := s.env.Get(ctx, environmentID)
			if err != nil {
				return errors.New("Server unavailable")
			}
			return s.fleets.ImagePolicy(ctx, e, name, image, io.Discard)
		}
	}
	if s.has("vulnerabilities") {
		m.Vulnerabilities = s.vulnerabilities
	}
	if s.has("uptime") {
		m.Monitors = s.monitors
	}
	if s.has("changes") {
		request := func(ctx context.Context, c updatebot.Change) changes.Request {
			return changes.Request{Kind: "updatebot.apply", Resource: c.Resource, Label: c.Label, Servers: c.Servers, Stacks: c.Stacks, Actor: c.Actor, Origin: platform.ChangeOrigin(ctx)}
		}
		m.Decide = func(ctx context.Context, c updatebot.Change) error {
			tx, err := s.db.Begin(ctx)
			if err != nil {
				return errors.New("the change calendar could not be read")
			}
			defer tx.Rollback(ctx)
			_, record, err := s.changes.Decide(ctx, tx, request(ctx, c))
			if err != nil {
				return err
			}
			if err = record(""); err != nil {
				return err
			}
			return tx.Commit(ctx)
		}
		m.Blocked = func(ctx context.Context, c updatebot.Change) (string, error) {
			d, err := s.changes.Check(ctx, request(ctx, c))
			// An approval was used up when the update was queued.
			if err != nil || d.Allowed() || !slices.ContainsFunc(d.Freezes, func(f changes.FreezeRef) bool { return f.Mode == "block" }) {
				return "", err
			}
			return d.Reason, nil
		}
	}
	if s.has("alerts") {
		m.Notify = s.notify
	}
}

// updateBotEvidence is what the inventory, Readiness and the deploy
// policies say of what an update restarts.
type updateBotEvidence struct {
	updateBotSources
	inventory  *inventory.Module
	readiness  *readiness.Module
	compliance *compliance.Module
}

func (s updateBotEvidence) wire(m *updatebot.Module) {
	if s.has("inventory") {
		m.Owner = s.owner
		if s.has("readiness") {
			m.Readiness = s.levels
		}
	}
	if s.has("compliance") && s.has("stacks") {
		m.Rules = s.rules
	}
}

// part names a Stack or container in the inventory.
func part(a updatebot.Affected) (kind, id string) {
	if a.Kind == updatebot.Stack {
		return "stack", a.ID
	}
	return "container", a.EnvironmentID + "/" + a.Name
}

func (s updateBotEvidence) owner(ctx context.Context, a updatebot.Affected) (id, name string) {
	kind, ref := part(a)
	if ref == "" {
		return "", ""
	}
	id, err := s.inventory.OwnerOf(ctx, kind+":"+ref)
	if err != nil || id == "" {
		return "", ""
	}
	if s.db.QueryRow(ctx, `SELECT name FROM iam_groups WHERE id::text=$1`, id).Scan(&name) != nil {
		return "", ""
	}
	return id, name
}

func (s updateBotEvidence) levels(ctx context.Context, a updatebot.Affected) []updatebot.Readiness {
	kind, ref := part(a)
	if ref == "" {
		return nil
	}
	ids, err := s.inventory.ServicesFor(ctx, kind, ref)
	if err != nil {
		return nil
	}
	cards, err := s.readiness.Cards(ctx, ids)
	if err != nil {
		return nil
	}
	out := []updatebot.Readiness{}
	for _, c := range cards[:min(len(cards), 10)] {
		r := updatebot.Readiness{Service: c.Name, Score: c.Score}
		if c.Level != nil {
			r.Level = c.Level.Name
		}
		out = append(out, r)
	}
	return out
}

// rules checks a saved Stack as the update leaves its files. Files the bot
// did not read are left out, and settings kept on the Server are unknown.
func (s updateBotEvidence) rules(ctx context.Context, a updatebot.Affected, read func(string) (string, bool)) []updatebot.RuleResult {
	if a.ID == "" {
		return nil
	}
	f, err := s.stacks.WebhookTarget(ctx, a.ID)
	if err != nil {
		return nil
	}
	files := []string{}
	if g := f.Configuration.Git; f.Configuration.Source == "git" && g != nil {
		for _, path := range g.Files() {
			if text, ok := read(path); ok {
				files = append(files, text)
			}
		}
	} else if text, ok := read(updatebot.StackPath); ok {
		files = append(files, text)
		for _, x := range f.Configuration.Files {
			files = append(files, x.Content)
		}
	}
	if len(files) == 0 {
		return nil
	}
	d := stacks.PlannedDeployment(f.Name, f.Configuration, files)
	out := []updatebot.RuleResult{}
	for _, n := range s.compliance.StackNotes(ctx, a.EnvironmentID, compliance.Deployment{Project: d.Project, Source: deploypolicy.Source{Files: d.Files, Variables: d.Variables, Partial: d.Partial, Services: d.Services, Missing: d.Missing}}) {
		out = append(out, updatebot.RuleResult{Mode: n.Mode, Message: n.Message})
	}
	return out[:min(len(out), 50)]
}

// owned says why a repository, Stack or Server is not the bot's to change:
// it works with the platform's accounts, and a tenant's things are updated
// by the tenant's people.
func (s updateBotSources) owned(ctx context.Context, kind, id string) (string, error) {
	table, what := "", ""
	switch kind {
	case updatebot.Repository:
		table, what = "git_repositories", "repository"
	case updatebot.Stack:
		table, what = "stacks", "Stack"
	case updatebot.Server:
		table, what = "environments", "Server"
	default:
		return "", errors.New("Unknown source")
	}
	var owner int64
	if err := s.db.QueryRow(ctx, `SELECT tenant_id FROM `+table+` WHERE id::text=$1`, id).Scan(&owner); err != nil {
		return "", errors.New(what + " not found")
	}
	if tenant.ID(owner) != tenant.Platform {
		return "This " + what + " belongs to a tenant, whose people update it", nil
	}
	return "", nil
}

// stack is a saved Stack the bot may change: one whose Compose file is kept
// in WeManageIt and that is the platform's own.
func (s updateBotSources) stack(ctx context.Context, id string) (updatebot.StackFile, error) {
	why, err := s.owned(ctx, updatebot.Stack, id)
	if err != nil {
		return updatebot.StackFile{}, err
	}
	if why != "" {
		return updatebot.StackFile{Refusal: why}, nil
	}
	f, err := s.stacks.WebhookTarget(ctx, id)
	if err != nil {
		return updatebot.StackFile{}, errors.New("Stack not found")
	}
	out := updatebot.StackFile{ID: f.ID, Name: f.Name, EnvironmentID: f.EnvironmentID, Definition: f.Definition, Version: f.Version}
	switch f.Configuration.Source {
	case "host":
		out.Refusal = "This Stack uses files on its Server, so WeManageIt cannot change its versions"
	case "git":
		out.Refusal = "This Stack deploys from Git. Add its repository instead, so updates are proposed there"
	default:
		o, err := s.automation.StackOwner(ctx, f.EnvironmentID, f.Name, f.Definition)
		if err != nil {
			return out, err
		}
		if o != nil {
			out.Refusal = "This Stack is managed from the repository " + o.Repository + ". Add that instead, so updates are proposed there"
		}
	}
	return out, nil
}

// affected lists the Stacks that deploy files of a repository: Git Stacks,
// the repository's own deployment and Resource Syncs over the files.
func (s updateBotSources) affected(ctx context.Context, repositoryID, branch string, paths []string) ([]updatebot.Affected, error) {
	out := []updatebot.Affected{}
	add := func(a updatebot.Affected) {
		if !slices.ContainsFunc(out, func(o updatebot.Affected) bool { return o.EnvironmentID == a.EnvironmentID && o.Name == a.Name }) {
			out = append(out, a)
		}
	}
	list, err := s.stacks.GitStacks(ctx, repositoryID)
	if err != nil {
		return nil, err
	}
	var own string
	_ = s.db.QueryRow(ctx, `SELECT branch FROM git_repositories WHERE id::text=$1`, repositoryID).Scan(&own)
	if branch == "" {
		branch = own
	}
	for _, x := range list {
		g := x.Configuration.Git
		if on := g.Branch; (on == "" && own != branch) || (on != "" && on != branch) || g.Commit != "" {
			continue
		}
		if slices.ContainsFunc(g.Files(), func(f string) bool { return slices.Contains(paths, f) }) {
			add(updatebot.Affected{Kind: updatebot.Stack, ID: x.ID, Name: x.Name, EnvironmentID: x.EnvironmentID})
		}
	}
	if own != branch {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT COALESCE(t.id::text,''),g.project,g.environment_id::text FROM git_repositories g LEFT JOIN stacks t ON t.environment_id=g.environment_id AND t.name=g.project
 WHERE g.id::text=$1 AND g.environment_id IS NOT NULL AND g.project<>'' AND g.commit_pin='' AND g.compose_path=ANY($2)`, repositoryID, paths)
	if err != nil {
		return nil, err
	}
	direct, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (updatebot.Affected, error) {
		a := updatebot.Affected{Kind: updatebot.Stack}
		err := r.Scan(&a.ID, &a.Name, &a.EnvironmentID)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	for _, a := range direct {
		add(a)
	}
	return out, nil
}

// vulnerabilities counts the open findings of the newest scan of an image:
// by digest when ref is one, else by the reference it runs under.
func (s updateBotSources) vulnerabilities(ctx context.Context, name, ref string) (updatebot.Counts, bool) {
	var c updatebot.Counts
	var id string
	err := s.db.QueryRow(ctx, `SELECT a.id::text FROM vuln_artifacts a WHERE a.kind='image' AND a.coverage<>'pending' AND (EXISTS(SELECT 1 FROM jsonb_array_elements_text(a.digests) d WHERE d=$2 OR d LIKE '%@'||$2)
 OR EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id AND l.reference=$2) OR a.name=$2) ORDER BY a.created_at DESC LIMIT 1`, name, ref).Scan(&id)
	if err != nil {
		return c, false
	}
	err = s.db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE lower(severity)='critical'),count(*) FILTER (WHERE lower(severity)='high'),count(*) FILTER (WHERE lower(severity)='medium'),count(*) FILTER (WHERE lower(severity)='low')
 FROM vuln_findings WHERE artifact_id::text=$1 AND resolved_at IS NULL AND NOT disputed`, id).Scan(&c.Critical, &c.High, &c.Medium, &c.Low)
	return c, err == nil
}

// monitors lists the uptime monitors bound to what an update restarts.
func (s updateBotSources) monitors(ctx context.Context, targets []updatebot.Affected) ([]updatebot.Link, error) {
	out := []updatebot.Link{}
	for _, a := range targets {
		rows, err := s.db.Query(ctx, `SELECT id::text,name FROM uptime_monitors WHERE tenant_id=1 AND active AND ((resource->>'kind'='stack' AND $1='stack' AND $2<>'' AND resource->>'id'=$2)
 OR (resource->>'kind'='container' AND resource->>'environmentId'=$3 AND (($1='container' AND resource->>'name'=$4) OR ($1='stack' AND starts_with(resource->>'name',$4||'-'))))) ORDER BY name LIMIT 20`, a.Kind, a.ID, a.EnvironmentID, a.Name)
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (updatebot.Link, error) {
			l := updatebot.Link{Kind: "monitor"}
			err := r.Scan(&l.ID, &l.Name)
			return l, err
		})
		if err != nil {
			return nil, err
		}
		for _, l := range list {
			if !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
	}
	return out, nil
}

// notify records a proposal's news as an alert event, which the Alerters
// and notification routes deliver.
func (s updateBotSources) notify(ctx context.Context, n updatebot.Notice) {
	level, title := "info", "Image update proposed: "+n.Title
	switch n.Event {
	case "applied":
		title = "Image update applied: " + n.Title
	case "blocked":
		level, title = "warning", "Image update held back: "+n.Title
	case "tampered":
		level, title = "critical", "Image update request was changed: "+n.Title
	case "failed":
		level, title = "critical", "Image update failed: "+n.Title
	}
	details := map[string]string{"source": n.Source, "event": n.Event}
	if n.URL != "" {
		details["request"] = n.URL
	}
	err := s.alerts.Notify(ctx, alerts.Event{Key: "update-proposal:" + n.ProposalID + ":" + n.Event, Type: alerts.UpdateProposal, Level: level,
		ResourceKind: "update-proposal", ResourceID: n.ProposalID, ResourceName: n.Source, Title: title, Message: n.Message, Details: details})
	if err != nil {
		slog.ErrorContext(ctx, "Update proposals: the notification failed", "proposal_id", n.ProposalID, "error", err)
	}
}
