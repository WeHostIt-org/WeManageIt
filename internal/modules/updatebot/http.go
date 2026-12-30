package updatebot

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Overview is the bot's settings and numbers.
type Overview struct {
	Settings Settings `json:"settings"`
	// Kinds are the source kinds this edition offers.
	Kinds   []string `json:"kinds"`
	Sources int      `json:"sources"`
	Images  int      `json:"images"`
	// Outdated counts images with a newer version: in all, by the size of
	// the change, by how long it has been out, and those whose version in
	// use has critical or high findings.
	Outdated OutdatedCounts `json:"outdated"`
	Skipped  int            `json:"skipped"`
	Ignored  int            `json:"ignored"`
	// Open and Waiting are the backlog: proposals to review, and those the
	// limits or windows hold back.
	Open    int `json:"open"`
	Waiting int `json:"waiting"`
	Failed  int `json:"failed"`
	// HoursToUpdate is the mean time from first seeing a version to
	// running it, over the updates applied in the last 90 days; nil when
	// there were none.
	HoursToUpdate *float64 `json:"hoursToUpdate"`
	Applied       int      `json:"applied"`
}

// OutdatedCounts breaks outdated images down.
type OutdatedCounts struct {
	Total  int `json:"total"`
	Digest int `json:"digest"`
	Patch  int `json:"patch"`
	Minor  int `json:"minor"`
	Major  int `json:"major"`
	Week   int `json:"week"`
	Month  int `json:"month"`
	Older  int `json:"older"`
	Severe int `json:"severe"`
}

func readable(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin", "operator")
}

func fail(w http.ResponseWriter, what string) { platform.Error(w, 500, "Could not "+what) }

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	ctx := r.Context()
	o := Overview{Kinds: m.Kinds}
	var err error
	if o.Settings, err = m.settings(ctx); err != nil {
		fail(w, "load update proposals")
		return
	}
	now := m.now()
	err = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM updatebot_sources WHERE kind=ANY($2)),count(*),
 count(*) FILTER (WHERE state='outdated'),count(*) FILTER (WHERE state='outdated' AND change='digest'),count(*) FILTER (WHERE state='outdated' AND change='patch'),
 count(*) FILTER (WHERE state='outdated' AND change='minor'),count(*) FILTER (WHERE state='outdated' AND change='major'),
 count(*) FILTER (WHERE state='outdated' AND since>$1::timestamptz-interval '7 days'),count(*) FILTER (WHERE state='outdated' AND since<=$1::timestamptz-interval '7 days' AND since>$1::timestamptz-interval '30 days'),
 count(*) FILTER (WHERE state='outdated' AND since<=$1::timestamptz-interval '30 days'),
 count(*) FILTER (WHERE state='outdated' AND ((counts->>'critical')::int>0 OR (counts->>'high')::int>0)),
 count(*) FILTER (WHERE state IN ('skipped','error')),count(*) FILTER (WHERE state IN ('ignored','held')) FROM updatebot_images`, now, m.Kinds).
		Scan(&o.Sources, &o.Images, &o.Outdated.Total, &o.Outdated.Digest, &o.Outdated.Patch, &o.Outdated.Minor, &o.Outdated.Major, &o.Outdated.Week, &o.Outdated.Month, &o.Outdated.Older, &o.Outdated.Severe, &o.Skipped, &o.Ignored)
	if err == nil {
		err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state IN ('open','applying','watching')),count(*) FILTER (WHERE state='failed' AND updated_at>$1::timestamptz-interval '30 days'),
 (SELECT COALESCE(sum(waiting),0) FROM updatebot_sources),
 count(*) FILTER (WHERE state='applied' AND NOT revert AND applied_at>$1::timestamptz-interval '90 days'),
 (avg(extract(epoch FROM applied_at-since)/3600) FILTER (WHERE state='applied' AND NOT revert AND since IS NOT NULL AND applied_at>$1::timestamptz-interval '90 days'))::float8 FROM updatebot_proposals`, now).
			Scan(&o.Open, &o.Failed, &o.Waiting, &o.Applied, &o.HoursToUpdate)
	}
	if err != nil {
		fail(w, "load update proposals")
		return
	}
	platform.JSON(w, 200, o)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.RefreshMinutes < 1 || in.RefreshMinutes > 1440 {
		platform.Error(w, 400, "Read open requests every 1 to 1440 minutes")
		return
	}
	hosts := []string{}
	for _, h := range in.PublicHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if !hostPattern.MatchString(h) {
			platform.Error(w, 400, "Public registries are host names, such as ghcr.io")
			return
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) > 50 {
		platform.Error(w, 400, "At most 50 public registries")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE updatebot_settings SET enabled=$1,public_hosts=$2,notify=$3,refresh_minutes=$5,release_notes=$6,version=version+1 WHERE version=$4`, in.Enabled, hosts, in.Notify, in.Version, in.RefreshMinutes, in.ReleaseNotes)
	if err != nil {
		fail(w, "save the settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the settings; reload and try again")
		return
	}
	platform.Audit(m.DB, r, "update-bot.settings", "update-bot", "success")
	s, _ := m.settings(r.Context())
	platform.JSON(w, 200, s)
}

// ---- sources ------------------------------------------------------------------

// SourceInput is a source as it is saved.
type SourceInput struct {
	Name            string   `json:"name"`
	Kind            string   `json:"kind"`
	TargetID        string   `json:"targetId"`
	EnvironmentID   string   `json:"environmentId"`
	Branch          string   `json:"branch"`
	Include         []string `json:"include"`
	Exclude         []string `json:"exclude"`
	Enabled         bool     `json:"enabled"`
	IntervalMinutes int      `json:"intervalMinutes"`
	Policy          Policy   `json:"policy"`
	Version         int      `json:"version"`
}

func (m *Module) checkSource(ctx context.Context, in *SourceInput) error {
	in.Name = oneLine(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return errors.New("Name the source, in at most 100 characters")
	}
	if !slices.Contains(m.Kinds, in.Kind) {
		return errors.New("This edition does not offer that kind of source")
	}
	if in.IntervalMinutes < 60 || in.IntervalMinutes > 43200 {
		return errors.New("Scan every 60 minutes to 30 days")
	}
	if err := validGlobs(in.Include); err != nil {
		return err
	}
	if err := validGlobs(in.Exclude); err != nil {
		return err
	}
	if in.Include == nil {
		in.Include = []string{}
	}
	if in.Exclude == nil {
		in.Exclude = []string{}
	}
	if err := in.Policy.validate(); err != nil {
		return err
	}
	switch in.Kind {
	case Repository:
		var provider string
		var account bool
		if m.DB.QueryRow(ctx, `SELECT provider,account_id IS NOT NULL FROM git_repositories WHERE id::text=$1`, in.TargetID).Scan(&provider, &account) != nil {
			return errors.New("Choose a saved Git repository")
		}
		if !account || !slices.Contains([]string{"gitlab", "github", "gitea", "forgejo"}, provider) {
			return errors.New("The repository needs an account with a token at GitLab, GitHub, Gitea or Forgejo, so the bot can open requests")
		}
		if in.Branch != "" && !git.ValidBranch(in.Branch) {
			return errors.New("That is not a branch name")
		}
		if in.EnvironmentID != "" && !m.exists(ctx, `SELECT 1 FROM environments WHERE id::text=$1`, in.EnvironmentID) {
			return errors.New("Choose a saved Server for the registry credentials")
		}
	case Stack:
		f, err := m.Stack(ctx, in.TargetID)
		if err != nil {
			return errors.New("Choose a saved Stack")
		}
		if f.Refusal != "" {
			return errors.New(f.Refusal)
		}
		in.EnvironmentID, in.Branch = "", ""
	case Server:
		if !m.exists(ctx, `SELECT 1 FROM environments WHERE id::text=$1 AND kind<>'kubernetes'`, in.TargetID) {
			return errors.New("Choose a Server that runs containers")
		}
		in.EnvironmentID, in.Branch = in.TargetID, ""
	}
	return m.owned(ctx, Source{Kind: in.Kind, TargetID: in.TargetID, EnvironmentID: in.EnvironmentID})
}

func (m *Module) exists(ctx context.Context, sql string, args ...any) bool {
	var one int
	return m.DB.QueryRow(ctx, sql, args...).Scan(&one) == nil
}

func (m *Module) listSources(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	list, err := m.sources(r.Context())
	if err != nil {
		fail(w, "load the sources")
		return
	}
	list = slices.DeleteFunc(list, func(s Source) bool { return !slices.Contains(m.Kinds, s.Kind) })
	platform.JSON(w, 200, list)
}

func duplicate(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && e.Code == "23505"
}

func (m *Module) createSource(w http.ResponseWriter, r *http.Request) { m.saveSource(w, r, "") }
func (m *Module) updateSource(w http.ResponseWriter, r *http.Request) {
	m.saveSource(w, r, r.PathValue("id"))
}

func (m *Module) saveSource(w http.ResponseWriter, r *http.Request, id string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in := SourceInput{Policy: DefaultPolicy(), Enabled: true, IntervalMinutes: 1440}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if id != "" {
		old, err := m.source(ctx, id)
		if err != nil {
			platform.Error(w, 404, "Source not found")
			return
		}
		// What a source reads never changes: its proposals belong to it.
		if in.Kind != old.Kind || in.TargetID != old.TargetID || in.Branch != old.Branch {
			platform.Error(w, 400, "A source keeps its repository, Stack or Server; add another one instead")
			return
		}
	}
	if err := m.checkSource(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var err error
	action := "update-bot.source.update"
	if id == "" {
		id, action = platform.ID(), "update-bot.source.create"
		column := map[string]string{Repository: "repository_id", Stack: "stack_id", Server: ""}[in.Kind]
		if column == "" {
			_, err = m.DB.Exec(ctx, `INSERT INTO updatebot_sources(id,name,kind,environment_id,include,exclude,enabled,interval_minutes,policy,owner_id,next_scan) VALUES($1,$2,'server',$3,$4,$5,$6,$7,$8,$9,$10)`,
				id, in.Name, in.TargetID, in.Include, in.Exclude, in.Enabled, in.IntervalMinutes, jsonOf(in.Policy), u.ID, m.now())
		} else {
			_, err = m.DB.Exec(ctx, `INSERT INTO updatebot_sources(id,name,kind,`+column+`,environment_id,branch,include,exclude,enabled,interval_minutes,policy,owner_id,next_scan) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12,$13)`,
				id, in.Name, in.Kind, in.TargetID, in.EnvironmentID, in.Branch, in.Include, in.Exclude, in.Enabled, in.IntervalMinutes, jsonOf(in.Policy), u.ID, m.now())
		}
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(ctx, `UPDATE updatebot_sources SET name=$2,environment_id=NULLIF($3,'')::uuid,include=$4,exclude=$5,enabled=$6,interval_minutes=$7,policy=$8,owner_id=$9,next_scan=LEAST(next_scan,$11::timestamptz),error='',version=version+1 WHERE id::text=$1 AND version=$10`,
			id, in.Name, in.EnvironmentID, in.Include, in.Exclude, in.Enabled, in.IntervalMinutes, jsonOf(in.Policy), u.ID, in.Version, m.now())
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone else changed the source; reload and try again")
			return
		}
	}
	if duplicate(err) {
		platform.Error(w, 409, "There is a source for this already")
		return
	}
	if err != nil {
		fail(w, "save the source")
		return
	}
	platform.Audit(m.DB, r, action, id, "success")
	s, err := m.source(ctx, id)
	if err != nil {
		fail(w, "load the source")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) deleteSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM updatebot_sources WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		fail(w, "remove the source")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Source not found")
		return
	}
	platform.Audit(m.DB, r, "update-bot.source.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) scanNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.source(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Source not found")
		return
	}
	if !slices.Contains(m.Kinds, s.Kind) {
		platform.Error(w, 400, "This edition does not offer that kind of source")
		return
	}
	j, err := m.queueScan(r.Context(), s, platform.CurrentUser(r))
	jobs.Accepted(w, j, err)
}

// ---- images, rules and ignores ---------------------------------------------------

func (m *Module) listImages(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	q := r.URL.Query()
	rows, err := m.DB.Query(r.Context(), `SELECT i.source_id::text,s.name,i.path,i.place,i.kind,i.line,i.reference,i.state,i.change,i.target,i.message,i.scanned,i.counts,COALESCE(i.proposal_id::text,''),i.since,i.checked_at
 FROM updatebot_images i JOIN updatebot_sources s ON s.id=i.source_id WHERE s.kind=ANY($1) AND ($2='' OR i.source_id::text=$2) AND ($3='' OR i.state=$3) AND ($4='' OR strpos(lower(i.reference||' '||i.path||' '||i.place),lower($4))>0)
 ORDER BY (i.state='outdated') DESC,(i.state='error') DESC,(i.counts->>'critical')::int DESC NULLS LAST,(i.counts->>'high')::int DESC NULLS LAST,i.since NULLS LAST,i.reference,i.path,i.place LIMIT 1000`,
		m.Kinds, q.Get("source"), q.Get("state"), q.Get("q"))
	if err != nil {
		fail(w, "load the images")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Image, error) {
		var i Image
		err := row.Scan(&i.SourceID, &i.Source, &i.Path, &i.Where, &i.Kind, &i.Line, &i.Reference, &i.State, &i.Change, &i.Target, &i.Message, &i.Scanned, &i.Counts, &i.ProposalID, &i.Since, &i.CheckedAt)
		return i, err
	})
	if err != nil {
		fail(w, "load the images")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	list, err := m.rules(r.Context())
	if err != nil {
		fail(w, "load the rules")
		return
	}
	platform.JSON(w, 200, list)
}

// RulesInput is every rule, in order.
type RulesInput struct {
	Rules []Rule `json:"rules"`
}

func (m *Module) saveRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RulesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Rules) > 200 {
		platform.Error(w, 400, "At most 200 rules")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, "save the rules")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM updatebot_rules`); err != nil {
		fail(w, "save the rules")
		return
	}
	for i, x := range in.Rules {
		if err := x.validate(); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if x.SourceID != "" && !m.exists(ctx, `SELECT 1 FROM updatebot_sources WHERE id::text=$1`, x.SourceID) {
			platform.Error(w, 400, "A rule names a source that is gone")
			return
		}
		if _, err = tx.Exec(ctx, `INSERT INTO updatebot_rules(id,position,source_id,image,reach,pin,allow,group_name,enabled) VALUES($1,$2,NULLIF($3,'')::uuid,$4,$5,$6,$7,$8,$9)`,
			platform.ID(), i, x.SourceID, strings.TrimSpace(x.Image), x.Reach, x.Pin, x.Allow, oneLine(x.Group), x.Enabled); err != nil {
			fail(w, "save the rules")
			return
		}
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, "save the rules")
		return
	}
	platform.Audit(m.DB, r, "update-bot.rules", "update-bot", "success")
	m.soon(ctx, "")
	m.listRules(w, r)
}

func (m *Module) listIgnores(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	list, err := m.ignores(r.Context())
	if err != nil {
		fail(w, "load the ignored images")
		return
	}
	platform.JSON(w, 200, list)
}

// IgnoreInput leaves an image, or one tag of it, out for Days, or for good
// when Days is 0.
type IgnoreInput struct {
	Image  string `json:"image"`
	Tag    string `json:"tag"`
	Reason string `json:"reason"`
	Days   int    `json:"days"`
}

func (m *Module) createIgnore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in IgnoreInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Image, in.Tag, in.Reason = strings.TrimSpace(in.Image), strings.TrimSpace(in.Tag), oneLine(in.Reason)
	switch {
	case validGlobs([]string{in.Image}) != nil:
		platform.Error(w, 400, "Name the image, such as postgres or ghcr.io/team/*")
		return
	case in.Tag != "" && !imageref.ValidTag(in.Tag):
		platform.Error(w, 400, "That is not a tag")
		return
	case in.Reason == "" || len(in.Reason) > 300:
		platform.Error(w, 400, "Say why, in at most 300 characters")
		return
	case in.Days < 0 || in.Days > 3650:
		platform.Error(w, 400, "Ignore for 1 to 3650 days, or 0 for no end")
		return
	}
	var until *time.Time
	if in.Days > 0 {
		t := m.now().AddDate(0, 0, in.Days)
		until = &t
	}
	id := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO updatebot_ignores(id,image,tag,reason,expires_at,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, in.Image, in.Tag, in.Reason, until, m.now(), platform.CurrentUser(r).Username); err != nil {
		fail(w, "ignore the image")
		return
	}
	platform.Audit(m.DB, r, "update-bot.ignore", id, "success")
	m.soon(r.Context(), "")
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) deleteIgnore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM updatebot_ignores WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		fail(w, "stop ignoring the image")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Not ignored")
		return
	}
	platform.Audit(m.DB, r, "update-bot.ignore.delete", r.PathValue("id"), "success")
	m.soon(r.Context(), "")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ---- proposals ----------------------------------------------------------------

func (m *Module) listProposals(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	q := r.URL.Query()
	where := `s.kind=ANY($1) AND ($2='' OR p.source_id::text=$2)`
	switch q.Get("state") {
	case "":
	case "open":
		where += ` AND p.state IN ('open','applying','watching')`
	case "past":
		where += ` AND p.state NOT IN ('open','applying','watching')`
	default:
		platform.Error(w, 400, "state is open or past")
		return
	}
	list, err := m.proposals(r.Context(), where+` ORDER BY (p.state IN ('open','applying','watching')) DESC,p.updated_at DESC,p.id LIMIT 200`, m.Kinds, q.Get("source"))
	if err != nil {
		fail(w, "load the proposals")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getProposal(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	p, err := m.proposal(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Proposal not found")
		return
	}
	platform.JSON(w, 200, p)
}

// open loads an open proposal and its source for a change to it.
func (m *Module) change(w http.ResponseWriter, r *http.Request, states ...string) (Source, Proposal, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return Source{}, Proposal{}, false
	}
	p, err := m.proposal(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Proposal not found")
		return Source{}, p, false
	}
	s, err := m.source(r.Context(), p.SourceID)
	if err != nil || !slices.Contains(m.Kinds, s.Kind) {
		platform.Error(w, 404, "Proposal not found")
		return s, p, false
	}
	if !slices.Contains(states, p.State) {
		platform.Error(w, 409, "This proposal is "+p.State+"; reload the page")
		return s, p, false
	}
	return s, p, true
}

// applyNow merges a request, or queues the update of a Stack or container.
func (m *Module) applyNow(w http.ResponseWriter, r *http.Request) {
	s, p, ok := m.change(w, r, Open)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if err := m.blocked(ctx, s, p); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if s.Kind != Repository {
		j, err := m.queueApply(ctx, s, p, u, false)
		if err == nil {
			platform.Audit(m.DB, r, "update-bot.apply", p.ID, "success")
		}
		jobs.Accepted(w, j, err)
		return
	}
	if err := m.refresh(ctx, s, p); err != nil {
		platform.Error(w, 502, sentence(err))
		return
	}
	p, err := m.proposal(ctx, p.ID)
	if err != nil || p.State != Open {
		platform.JSON(w, 200, p)
		return
	}
	switch {
	case p.Conflict:
		platform.Error(w, 409, "The request conflicts with its branch")
		return
	case p.Checks == "failed" || p.Checks == "pending":
		platform.Error(w, 409, "The request's checks have not passed")
		return
	}
	if err := m.served(ctx, s, p); err != nil {
		platform.Error(w, 409, sentence(err))
		return
	}
	if err = m.merge(ctx, s, p, u, false); err != nil {
		platform.Audit(m.DB, r, "update-bot.apply", p.ID, "failure")
		platform.Error(w, 409, sentence(err))
		return
	}
	platform.Audit(m.DB, r, "update-bot.apply", p.ID, "success")
	p, _ = m.proposal(ctx, p.ID)
	platform.JSON(w, 200, p)
}

func (m *Module) closeNow(w http.ResponseWriter, r *http.Request) {
	s, p, ok := m.change(w, r, Open)
	if !ok {
		return
	}
	if s.Kind == Repository && p.Number > 0 && !p.Edited && p.Tampered == "" {
		if err := m.Git.CloseRequest(r.Context(), s.TargetID, p.Number); err != nil {
			platform.Error(w, 502, "The request could not be closed: "+err.Error())
			return
		}
	}
	m.finish(r.Context(), p, Closed, "Closed by "+platform.CurrentUser(r).Username+", so these versions are not proposed again.")
	platform.Audit(m.DB, r, "update-bot.close", p.ID, "success")
	p, _ = m.proposal(r.Context(), p.ID)
	platform.JSON(w, 200, p)
}

// rollbackNow proposes a revert for a merged proposal, or queues the way
// back of an applied one.
func (m *Module) rollbackNow(w http.ResponseWriter, r *http.Request) {
	s, p, ok := m.change(w, r, Applied, Broken, Watching)
	if !ok {
		return
	}
	if s.Kind == Repository {
		if p.Revert || p.AppliedAt == nil {
			platform.Error(w, 409, "Only a merged update can be reverted")
			return
		}
		if _, err := m.revert(r.Context(), s, p); err != nil {
			if duplicate(err) {
				platform.Error(w, 409, "A revert of this update is open already")
				return
			}
			platform.Error(w, 409, sentence(err))
			return
		}
		platform.Audit(m.DB, r, "update-bot.revert", p.ID, "success")
		platform.JSON(w, 200, p)
		return
	}
	if p.State != Applied {
		platform.Error(w, 409, "Only an applied update can be rolled back")
		return
	}
	j, err := m.queueRollback(r.Context(), s, p, platform.CurrentUser(r))
	if err == nil {
		platform.Audit(m.DB, r, "update-bot.rollback", p.ID, "success")
	}
	jobs.Accepted(w, j, err)
}

func (m *Module) listEvents(w http.ResponseWriter, r *http.Request) {
	if !readable(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT v.at,COALESCE(v.source_id::text,''),COALESCE(s.name,''),COALESCE(v.proposal_id::text,''),v.outcome,v.message FROM updatebot_events v LEFT JOIN updatebot_sources s ON s.id=v.source_id
 WHERE s.kind=ANY($1) AND ($2='' OR v.proposal_id::text=$2) ORDER BY v.id DESC LIMIT 100`, m.Kinds, r.URL.Query().Get("proposal"))
	if err != nil {
		fail(w, "load the activity")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Event, error) {
		var e Event
		err := row.Scan(&e.At, &e.SourceID, &e.Source, &e.ProposalID, &e.Outcome, &e.Message)
		return e, err
	})
	if err != nil {
		fail(w, "load the activity")
		return
	}
	platform.JSON(w, 200, list)
}
