package work

// Development events: what a forge's webhook says, read into one shape
// whatever the forge, then linked to the issues it names, and moving them
// when the project says so. Deployments are kept for the Delivery report.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV24 adds the second forge, the rules that move issues and the
// deployments.
const schemaV24 = `
ALTER TABLE work_hooks DROP CONSTRAINT IF EXISTS work_hooks_kind_check;
ALTER TABLE work_hooks ADD CONSTRAINT work_hooks_kind_check CHECK(kind IN ('gitlab','github','generic','outbound'));
CREATE TABLE IF NOT EXISTS work_dev_rules(
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 event text NOT NULL CHECK(event IN ('branch_created','merge_request_opened','merge_request_merged','deployment_succeeded')),
 status_id uuid NOT NULL REFERENCES work_statuses(id) ON DELETE RESTRICT,
 environment text NOT NULL DEFAULT '' CHECK(length(environment)<=100),
 PRIMARY KEY(project_id,event));
CREATE TABLE IF NOT EXISTS work_deployments(
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 ref text NOT NULL CHECK(length(ref) BETWEEN 1 AND 300),
 environment text NOT NULL DEFAULT '',
 succeeded boolean NOT NULL,
 issue_keys text[] NOT NULL DEFAULT '{}',
 finished_at timestamptz NOT NULL,
 PRIMARY KEY(project_id,ref));
CREATE INDEX IF NOT EXISTS work_deployments_at ON work_deployments(project_id,finished_at);
INSERT INTO module_migrations VALUES('work',24) ON CONFLICT DO NOTHING;`

// DevEvents are the development events that may move an issue.
var DevEvents = []string{"branch_created", "merge_request_opened", "merge_request_merged", "deployment_succeeded"}

// DevRule moves an issue to a status when a development event names it.
type DevRule struct {
	Event    string `json:"event"`
	StatusID string `json:"statusId"`
	// Environment narrows deployment_succeeded; empty is any.
	Environment string `json:"environment"`
}

// devRef is one thing a forge event names: what to link, the text its issue
// keys are read from, and the event it is, when it may move an issue.
type devRef struct {
	kind, ref, title, url, text string
	// state is how a merge request, pipeline or deployment stands (RefInput).
	state              string
	event, environment string
	// sha finds a deployment's issues through its commit, when its text
	// names none; finished says the deployment ended, and how.
	sha                 string
	finished, succeeded bool
}

const noCommit = "0000000000000000000000000000000000000000"

func shortTitle(message string) string {
	first, _, _ := strings.Cut(message, "\n")
	return first
}

// gitlabRefs reads a GitLab event.
func gitlabRefs(body []byte) ([]devRef, error) {
	var e struct {
		ObjectKind string `json:"object_kind"`
		Ref        string `json:"ref"`
		Before     string `json:"before"`
		Project    struct {
			WebURL string `json:"web_url"`
		} `json:"project"`
		ObjectAttributes struct {
			ID     int64  `json:"id"`
			IID    int64  `json:"iid"`
			Title  string `json:"title"`
			Ref    string `json:"ref"`
			Status string `json:"status"`
			URL    string `json:"url"`
			Source string `json:"source_branch"`
			Action string `json:"action"`
		} `json:"object_attributes"`
		Commits []struct {
			ID      string `json:"id"`
			Message string `json:"message"`
			URL     string `json:"url"`
		} `json:"commits"`
		// Deployment events.
		DeploymentID  int64  `json:"deployment_id"`
		Status        string `json:"status"`
		Environment   string `json:"environment"`
		DeployableURL string `json:"deployable_url"`
		CommitURL     string `json:"commit_url"`
		CommitTitle   string `json:"commit_title"`
		Commit        struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	if json.Unmarshal(body, &e) != nil {
		return nil, fmt.Errorf("the body is not a GitLab event")
	}
	a := e.ObjectAttributes
	switch e.ObjectKind {
	case "pipeline":
		id := strconv.FormatInt(a.ID, 10)
		return []devRef{{kind: "pipeline", state: pipelineState(a.Status), ref: id, title: "Pipeline " + id + " " + a.Status, url: e.Project.WebURL + "/-/pipelines/" + id, text: a.Ref + " " + e.Commit.Message}}, nil
	case "deployment":
		x := devRef{kind: "deployment", ref: strconv.FormatInt(e.DeploymentID, 10), title: "Deployment to " + e.Environment + " " + e.Status, url: e.DeployableURL,
			text: e.Ref + " " + e.CommitTitle, environment: e.Environment, sha: e.CommitURL[strings.LastIndex(e.CommitURL, "/")+1:]}
		x.outcome(e.Status == "success", e.Status == "failed")
		return []devRef{x}, nil
	case "merge_request":
		id := strconv.FormatInt(a.IID, 10)
		x := devRef{kind: "merge_request", ref: id, title: "!" + id + " " + a.Title, url: a.URL, text: a.Title + " " + a.Source}
		switch a.Action {
		case "open", "reopen":
			x.event, x.state = "merge_request_opened", "open"
		case "merge":
			x.event, x.state = "merge_request_merged", "merged"
		case "close":
			x.state = "closed"
		}
		return []devRef{x}, nil
	case "push":
		branch := strings.TrimPrefix(e.Ref, "refs/heads/")
		refs := []devRef{{kind: "branch", ref: branch, title: branch, url: e.Project.WebURL + "/-/tree/" + url.PathEscape(branch), text: branch}}
		if e.Before == noCommit {
			refs[0].event = "branch_created"
		}
		for i, c := range e.Commits {
			if i < 20 {
				refs = append(refs, devRef{kind: "commit", ref: Cut(c.ID, 40), title: Cut(c.ID, 8) + " " + shortTitle(c.Message), url: c.URL, text: c.Message})
			}
		}
		return refs, nil
	}
	return nil, nil
}

// githubRefs reads an event of GitHub, or of a forge that speaks as it does
// (Gitea and Forgejo).
func githubRefs(event string, body []byte) ([]devRef, error) {
	var e struct {
		Action     string `json:"action"`
		Ref        string `json:"ref"`
		Before     string `json:"before"`
		Deleted    bool   `json:"deleted"`
		Repository struct {
			HTMLURL string `json:"html_url"`
		} `json:"repository"`
		Commits []struct {
			ID      string `json:"id"`
			Message string `json:"message"`
			URL     string `json:"url"`
		} `json:"commits"`
		PullRequest struct {
			Number  int64  `json:"number"`
			Title   string `json:"title"`
			HTMLURL string `json:"html_url"`
			Merged  bool   `json:"merged"`
			Head    struct {
				Ref string `json:"ref"`
			} `json:"head"`
		} `json:"pull_request"`
		WorkflowRun struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			HTMLURL    string `json:"html_url"`
			HeadBranch string `json:"head_branch"`
			HeadCommit struct {
				Message string `json:"message"`
			} `json:"head_commit"`
		} `json:"workflow_run"`
		Deployment struct {
			ID          int64  `json:"id"`
			Ref         string `json:"ref"`
			SHA         string `json:"sha"`
			Environment string `json:"environment"`
			Description string `json:"description"`
		} `json:"deployment"`
		DeploymentStatus struct {
			State     string `json:"state"`
			TargetURL string `json:"target_url"`
		} `json:"deployment_status"`
	}
	if json.Unmarshal(body, &e) != nil {
		return nil, fmt.Errorf("the body is not a GitHub event")
	}
	switch event {
	case "push":
		branch, ok := strings.CutPrefix(e.Ref, "refs/heads/")
		if !ok || e.Deleted {
			return nil, nil
		}
		refs := []devRef{{kind: "branch", ref: branch, title: branch, url: e.Repository.HTMLURL + "/tree/" + url.PathEscape(branch), text: branch}}
		if e.Before == noCommit {
			refs[0].event = "branch_created"
		}
		for i, c := range e.Commits {
			if i < 20 {
				refs = append(refs, devRef{kind: "commit", ref: Cut(c.ID, 40), title: Cut(c.ID, 8) + " " + shortTitle(c.Message), url: c.URL, text: c.Message})
			}
		}
		return refs, nil
	case "pull_request":
		p := e.PullRequest
		id := strconv.FormatInt(p.Number, 10)
		x := devRef{kind: "merge_request", ref: id, title: "#" + id + " " + p.Title, url: p.HTMLURL, text: p.Title + " " + p.Head.Ref}
		switch {
		case e.Action == "opened" || e.Action == "reopened":
			x.event, x.state = "merge_request_opened", "open"
		case e.Action == "closed" && p.Merged:
			x.event, x.state = "merge_request_merged", "merged"
		case e.Action == "closed":
			x.state = "closed"
		}
		return []devRef{x}, nil
	case "workflow_run":
		run := e.WorkflowRun
		state := run.Conclusion
		if state == "" {
			state = run.Status
		}
		return []devRef{{kind: "pipeline", state: pipelineState(state), ref: strconv.FormatInt(run.ID, 10), title: run.Name + " " + state, url: run.HTMLURL, text: run.HeadBranch + " " + run.HeadCommit.Message}}, nil
	case "deployment_status":
		d, state := e.Deployment, e.DeploymentStatus.State
		x := devRef{kind: "deployment", ref: strconv.FormatInt(d.ID, 10), title: "Deployment to " + d.Environment + " " + state, url: e.DeploymentStatus.TargetURL,
			text: d.Ref + " " + d.Description, environment: d.Environment, sha: d.SHA}
		x.outcome(state == "success", state == "failure" || state == "error")
		return []devRef{x}, nil
	}
	return nil, nil
}

// pipelineState reads a forge's word for how a pipeline stands.
func pipelineState(s string) string {
	switch s {
	case "success":
		return "succeeded"
	case "failed", "failure", "timed_out", "startup_failure":
		return "failed"
	}
	return "running"
}

func (x *devRef) outcome(succeeded, failed bool) {
	x.finished, x.succeeded = succeeded || failed, succeeded
	if succeeded {
		x.event, x.state = "deployment_succeeded", "succeeded"
	} else if failed {
		x.state = "failed"
	}
}

// devEvent links what a forge event names to the project's issues, as the
// webhook's person, and moves them where the project's rules say.
//
// The events come from a webhook of the project, or from a Git connection of
// Delivery Metrics (GitDelivery).
func (m *Module) devEvent(ctx context.Context, r *http.Request, projectID, key string, refs []devRef) (linked, moved int, err error) {
	keys := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(key) + `-[0-9]{1,9}\b`)
	rules, err := m.devRules(ctx, projectID)
	if err != nil {
		return 0, 0, err
	}
	done, went, seen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, x := range refs {
		if u, err := url.Parse(x.url); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			x.url = ""
		}
		var names []string
		for _, k := range keys.FindAllString(Cut(x.text, 5000), 20) {
			if k = strings.ToUpper(k); !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
		if len(names) == 0 && x.sha != "" {
			names = m.keysOfCommit(ctx, projectID, x.sha)
		}
		var here []string
		for _, k := range names {
			if !seen[k] {
				if len(seen) >= maxHookKeys {
					continue
				}
				seen[k] = true
			}
			code, _, err := m.callJSON(ctx, r, "POST", "/api/work/issues/"+url.PathEscape(k)+"/refs",
				map[string]any{"kind": x.kind, "ref": Cut(x.ref, 300), "title": Cut(x.title, 300), "url": Cut(x.url, 2000), "state": x.state})
			if err != nil || code >= 300 {
				continue
			}
			done[k] = true
			here = append(here, k)
			m.emitCode(ctx, x, k)
			if m.devMove(ctx, r, rules, x, k) {
				went[k] = true
			}
		}
		if x.finished && x.ref != "" {
			if here == nil {
				here = []string{}
			}
			if _, err := m.DB.Exec(ctx, `INSERT INTO work_deployments(tenant_id,project_id,ref,environment,succeeded,issue_keys,finished_at) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(project_id,ref) DO UPDATE SET succeeded=EXCLUDED.succeeded,issue_keys=EXCLUDED.issue_keys,finished_at=EXCLUDED.finished_at`,
				tenantOf(ctx), projectID, Cut(x.ref, 300), Cut(x.environment, 100), x.succeeded, here, m.now()); err != nil {
				return len(done), len(went), err
			}
		}
	}
	return len(done), len(went), nil
}

// emitCode tells Flows what a development event that names an issue was.
func (m *Module) emitCode(ctx context.Context, x devRef, key string) {
	typ := x.event
	switch {
	case x.kind == "commit":
		typ = "commit_pushed"
	case x.kind == "pipeline" && x.state == "succeeded":
		typ = "build_succeeded"
	case x.kind == "pipeline" && x.state == "failed":
		typ = "build_failed"
	case x.kind == "deployment" && x.finished && !x.succeeded:
		typ = "deployment_failed"
	}
	if typ == "" || m.Event == nil {
		return
	}
	var id string
	if m.DB.QueryRow(ctx, `SELECT id::text FROM work_issues WHERE tenant_id=$1 AND key=$2 AND deleted_at IS NULL`, tenantOf(ctx), key).Scan(&id) != nil {
		return
	}
	m.emitFlows(ctx, id, "work.code."+typ, "", map[string]any{"ref": Cut(x.ref, 300), "title": Cut(x.title, 300), "url": Cut(x.url, 2000), "environment": Cut(x.environment, 100)})
}

// keysOfCommit is the project's issues a commit was linked to.
func (m *Module) keysOfCommit(ctx context.Context, projectID, sha string) []string {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT i.key FROM work_refs f JOIN work_issues i ON i.id=f.issue_id AND i.tenant_id=f.tenant_id
 WHERE f.tenant_id=$1 AND i.project_id::text=$2 AND f.kind='commit' AND f.ref=$3 ORDER BY 1 LIMIT 20`, tenantOf(ctx), projectID, sha)
	if err != nil {
		return nil
	}
	list, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	return list
}

// devMove moves an issue where a rule for the event says, if the webhook's
// person may use a transition there that needs nothing more. A finished
// issue stays finished.
func (m *Module) devMove(ctx context.Context, r *http.Request, rules []DevRule, x devRef, key string) bool {
	i := slices.IndexFunc(rules, func(d DevRule) bool {
		return d.Event == x.event && (d.Environment == "" || strings.EqualFold(d.Environment, x.environment))
	})
	if x.event == "" || i < 0 {
		return false
	}
	to := rules[i].StatusID
	var status, category string
	if m.DB.QueryRow(ctx, `SELECT s.id::text,s.category FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.key=$2`, tenantOf(ctx), key).Scan(&status, &category) != nil ||
		status == to || category == "done" {
		return false
	}
	path := "/api/work/issues/" + url.PathEscape(key) + "/transition"
	code, b, err := m.callJSON(ctx, r, "GET", path+"s", nil)
	var list Transitions
	if err != nil || code != 200 || json.Unmarshal(b, &list) != nil {
		return false
	}
	for _, t := range list.Transitions {
		if t.ToID != to || t.Approval || len(t.Missing) > 0 {
			continue
		}
		in := map[string]any{"transition": t.ID}
		if t.ToCategory == "done" {
			in["resolution"] = "done"
		}
		code, _, err := m.callJSON(ctx, r, "POST", path, in)
		return err == nil && code == 200
	}
	return false
}

func (m *Module) devRules(ctx context.Context, projectID string) ([]DevRule, error) {
	rows, err := m.DB.Query(ctx, `SELECT event,status_id::text,environment FROM work_dev_rules WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY event`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[DevRule])
	if list == nil {
		list = []DevRule{}
	}
	return list, err
}

func (m *Module) getDevRules(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	list, err := m.devRules(r.Context(), p.ID)
	if err != nil {
		fail(w, err, "Rules")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) putDevRules(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var in []DevRule
	if !platform.Decode(w, r, &in) {
		return
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		fail(w, err, "Rules")
		return
	}
	seen := map[string]bool{}
	for i := range in {
		d := &in[i]
		if !slices.Contains(DevEvents, d.Event) || seen[d.Event] {
			platform.Error(w, 400, "Each rule has its own event: "+strings.Join(DevEvents, ", "))
			return
		}
		seen[d.Event] = true
		if !slices.ContainsFunc(statuses, func(s Status) bool { return s.ID == d.StatusID && !s.Archived }) {
			platform.Error(w, 400, "Choose a status for each rule")
			return
		}
		if d.Environment, err = line(d.Environment, 100, "Environment"); err != nil {
			fail(w, err, "Rules")
			return
		}
		if d.Event != "deployment_succeeded" {
			d.Environment = ""
		}
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM work_dev_rules WHERE tenant_id=$1 AND project_id::text=$2`, tenantOf(ctx), p.ID); err != nil {
			return err
		}
		for _, d := range in {
			if _, err := tx.Exec(ctx, `INSERT INTO work_dev_rules(tenant_id,project_id,event,status_id,environment) VALUES($1,$2,$3,$4,$5)`, tenantOf(ctx), p.ID, d.Event, d.StatusID, d.Environment); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.devrules.update", p.Key, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Rules")
		return
	}
	m.getDevRules(w, r)
}

// DeliveryReport is how a project's changes reach its environments: the four
// measures delivery teams compare, from the deployments its webhooks told.
type DeliveryReport struct {
	Days         int      `json:"days"`
	Environments []string `json:"environments"`
	Deployments  int      `json:"deployments"`
	Failed       int      `json:"failed"`
	// PerWeek is successful deployments a week.
	PerWeek float64 `json:"perWeek"`
	// LeadHours is the median time from an issue's first commit, branch or
	// merge request to its deployment; RestoreHours from a failed deployment
	// to the next good one. Null without any.
	LeadHours    *float64       `json:"leadHours"`
	RestoreHours *float64       `json:"restoreHours"`
	Weeks        []DeliveryWeek `json:"weeks"`
}

// DeliveryWeek counts a week's deployments; Start is its Monday.
type DeliveryWeek struct {
	Start     string `json:"start"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
}

func median(list []float64) *float64 {
	if len(list) == 0 {
		return nil
	}
	slices.Sort(list)
	x := list[len(list)/2]
	if len(list)%2 == 0 {
		x = (x + list[len(list)/2-1]) / 2
	}
	x = math.Round(x*10) / 10
	return &x
}

func monday(t time.Time) time.Time {
	t = t.UTC().Truncate(24 * time.Hour)
	return t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))
}

// deliveryReport answers a project's delivery measures. The lead time comes
// from the issues the person sees only.
func (m *Module) deliveryReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 7 || days > 365 {
		days = 90
	}
	env, now := r.URL.Query().Get("environment"), m.now().UTC()
	since := now.AddDate(0, 0, -days)
	out := DeliveryReport{Days: days, Weeks: []DeliveryWeek{}}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT environment FROM work_deployments WHERE tenant_id=$1 AND project_id::text=$2 AND environment<>'' ORDER BY 1 LIMIT 100`, tenantOf(ctx), p.ID)
	if err == nil {
		out.Environments, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		fail(w, err, "Report")
		return
	}
	if out.Environments == nil {
		out.Environments = []string{}
	}
	type deployment struct {
		Environment string
		Succeeded   bool
		At          time.Time
		// Started is when work on each of its issues first showed.
		Started []time.Time
	}
	rows, err = m.DB.Query(ctx, `SELECT d.environment,d.succeeded,d.finished_at,
 COALESCE((SELECT array_agg(f.first) FROM (SELECT min(f.created_at) AS first FROM work_refs f JOIN work_issues i ON i.id=f.issue_id AND i.tenant_id=f.tenant_id
  WHERE f.tenant_id=d.tenant_id AND i.key=ANY(d.issue_keys) AND f.kind IN('branch','commit','merge_request') AND `+v.sees("i")+` GROUP BY i.id) f),'{}')
 FROM work_deployments d WHERE d.tenant_id=$1 AND d.project_id::text=$2 AND d.finished_at>=$3 AND ($4='' OR d.environment=$4) ORDER BY d.finished_at LIMIT 5000`, tenantOf(ctx), p.ID, since, env)
	if err != nil {
		fail(w, err, "Report")
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[deployment])
	if err != nil {
		fail(w, err, "Report")
		return
	}
	for at := monday(since); !at.After(now); at = at.AddDate(0, 0, 7) {
		out.Weeks = append(out.Weeks, DeliveryWeek{Start: at.Format("2006-01-02")})
	}
	var lead, restore []float64
	broken := map[string]time.Time{}
	for _, d := range list {
		week := &out.Weeks[int(monday(d.At).Sub(monday(since)).Hours()/24/7)]
		out.Deployments++
		if !d.Succeeded {
			week.Failed++
			out.Failed++
			if _, ok := broken[d.Environment]; !ok {
				broken[d.Environment] = d.At
			}
			continue
		}
		week.Succeeded++
		if at, ok := broken[d.Environment]; ok {
			restore = append(restore, d.At.Sub(at).Hours())
			delete(broken, d.Environment)
		}
		for _, s := range d.Started {
			if s.Before(d.At) {
				lead = append(lead, d.At.Sub(s).Hours())
			}
		}
	}
	out.PerWeek = math.Round(float64(out.Deployments-out.Failed)/float64(days)*70) / 10
	out.LeadHours, out.RestoreHours = median(lead), median(restore)
	platform.JSON(w, 200, out)
}
