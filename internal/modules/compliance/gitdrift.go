package compliance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Git Stack drift (docs/design/git-stack-drift.md): what runs for a Git
// Stack compared with its repository. The git module reads Git and the
// Server; this detector, git-stack, records items, findings and a summary
// per Stack. The stack detector keeps comparing the running containers
// with the definition deployed (services and images).

// GitStackRef names a Git Stack.
type GitStackRef struct{ ID, Name, Environment string }

// GitStackCheck is one Git Stack's drift: its items and what was compared.
type GitStackCheck struct {
	Items []DriftItem
	// Head is the branch's head (or the pin); Deployed the commit
	// WeManageIt deployed; Compared the commit the Server's files were
	// compared with; DiskCommit the commit the directory says it holds
	// (Source manifest or git).
	Head, Deployed, Pinned, Compared, DiskCommit, DiskSource, Directory string
	Behind                                                              int
	BehindUnknown                                                       bool
	FilesChecked                                                        int
	// Note explains a partial check (no access to the Server's files).
	Note string
}

// GitStackSource lists Git Stacks and checks one (the git module).
type GitStackSource interface {
	GitStackList(ctx context.Context) ([]GitStackRef, error)
	CheckGitStack(ctx context.Context, id string) (GitStackCheck, error)
}

// ErrDriftBusy skips a Stack while it is being deployed.
var ErrDriftBusy = errors.New("A deploy of this Stack is running; checked after it")

// Item categories of git-stack drift, by key, and their default severity;
// Settings → Drift severities override them as git-stack.<category>.
var gitStackCategories = []string{"git-stack.behind", "git-stack.commit", "git-stack.files", "git-stack.env", "git-stack.unchecked"}

var gitStackSeverity = map[string]string{"behind": "low", "commit": "medium", "files": "medium", "env": "medium", "unchecked": "low"}

// GitStackCategory is an item key's category.
func GitStackCategory(key string) string {
	switch {
	case key == "behind":
		return "behind"
	case key == "commit":
		return "commit"
	case strings.HasPrefix(key, "env "):
		return "env"
	case key == "unchecked":
		return "unchecked"
	}
	return "files"
}

func (m *Module) gitStackDrift(ctx context.Context, asset, jobID string, out io.Writer) error {
	list, err := m.GitStacks.GitStackList(ctx)
	if err != nil {
		return err
	}
	s, _ := m.Settings(ctx)
	checked := 0
	for _, ref := range list {
		if asset != "" && asset != StackKey(ref.ID) {
			continue
		}
		c, err := m.GitStacks.CheckGitStack(ctx, ref.ID)
		if errors.Is(err, ErrDriftBusy) {
			fmt.Fprintf(out, "Git Stack %s: %v.\n", ref.Name, err)
			continue
		}
		if err != nil {
			// Git could not be read: keep the last items, record the error.
			fmt.Fprintf(out, "Git Stack %s: %v\n", ref.Name, err)
			_, _ = m.DB.Exec(ctx, `INSERT INTO compliance_stack_checks(stack_id,checked_at,error) VALUES($1,now(),$2)
 ON CONFLICT(stack_id) DO UPDATE SET checked_at=now(),error=excluded.error`, ref.ID, truncate(redactString(err.Error()), 500))
			m.publishStackDrift(ctx, ref.ID)
			continue
		}
		m.gitStackSeverities(ctx, s, StackKey(ref.ID), c.Items)
		a := m.describe(ctx, StackKey(ref.ID))
		a.Environment = ref.Environment
		if err := m.recordDrift(ctx, "git-stack", a, c.Items, jobID); err != nil {
			return err
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_stack_checks(stack_id,checked_at,head,deployed,pinned,compared,disk_commit,disk_source,directory,behind,behind_unknown,files_checked,note,error)
 VALUES($1,now(),$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'')
 ON CONFLICT(stack_id) DO UPDATE SET checked_at=now(),head=excluded.head,deployed=excluded.deployed,pinned=excluded.pinned,compared=excluded.compared,disk_commit=excluded.disk_commit,
 disk_source=excluded.disk_source,directory=excluded.directory,behind=excluded.behind,behind_unknown=excluded.behind_unknown,files_checked=excluded.files_checked,note=excluded.note,error=''`,
			ref.ID, c.Head, c.Deployed, c.Pinned, c.Compared, c.DiskCommit, c.DiskSource, c.Directory, c.Behind, c.BehindUnknown, c.FilesChecked, truncate(c.Note, 500)); err != nil {
			return err
		}
		m.publishStackDrift(ctx, ref.ID)
		checked++
		if len(c.Items) > 0 {
			fmt.Fprintf(out, "Git Stack %s: %d drifted item(s).\n", ref.Name, len(c.Items))
		}
	}
	fmt.Fprintf(out, "Checked %d Git Stacks against Git.\n", checked)
	return nil
}

// gitStackSeverities sets each item's severity: its category's default or
// setting, and medium for "behind" once it outlasts BehindAlertHours.
func (m *Module) gitStackSeverities(ctx context.Context, s Settings, asset string, items []DriftItem) {
	for i := range items {
		cat := GitStackCategory(items[i].Key)
		sev := s.DriftSeverity["git-stack."+cat]
		if sev == "" {
			sev = gitStackSeverity[cat]
		}
		if cat == "behind" && s.GitStacks.BehindAlertHours > 0 && severityRank[sev] < severityRank["medium"] {
			var since time.Time
			if m.DB.QueryRow(ctx, `SELECT first_seen FROM compliance_drift WHERE detector='git-stack' AND asset=$1 AND key='behind' AND resolved_at IS NULL`, asset).Scan(&since) == nil &&
				m.now().Sub(since) >= time.Duration(s.GitStacks.BehindAlertHours)*time.Hour {
				sev = "medium"
			}
		}
		items[i].Severity = sev
	}
}

// publishStackDrift tells open Stack pages and the Drift tab to refetch.
func (m *Module) publishStackDrift(ctx context.Context, id string) {
	_ = live.Publish(ctx, m.DB, "/stacks/"+id+"/drift")
	_ = live.Publish(ctx, m.DB, "/compliance/drift")
}

// StackDriftSummary is GET /api/stacks/{id}/drift: the last check and
// the Stack's open drift (git-stack and stack detectors). Env values are
// never part of it.
type StackDriftSummary struct {
	CheckedAt     *time.Time       `json:"checkedAt"`
	Head          string           `json:"head"`
	Deployed      string           `json:"deployed"`
	Pinned        string           `json:"pinned,omitempty"`
	Compared      string           `json:"compared"`
	DiskCommit    string           `json:"diskCommit"`
	DiskSource    string           `json:"diskSource"`
	Directory     string           `json:"directory"`
	Behind        int              `json:"behind"`
	BehindUnknown bool             `json:"behindUnknown"`
	FilesChecked  int              `json:"filesChecked"`
	Note          string           `json:"note,omitempty"`
	Error         string           `json:"error,omitempty"`
	Counts        map[string]int   `json:"counts"`
	Items         []StackDriftItem `json:"items"`
}

// StackDriftItem is an open drift item with its category: behind, commit,
// files, env, unchecked (git-stack), or images and services (stack).
type StackDriftItem struct {
	Drift
	Category string `json:"category"`
	// Pending says the item is within the grace period: no finding yet.
	Pending bool `json:"pending"`
}

func stackCategory(d Drift) string {
	if d.Detector == "git-stack" {
		return GitStackCategory(d.Key)
	}
	if strings.HasSuffix(d.Key, ": image") {
		return "images"
	}
	return "services"
}

func (m *Module) loadStackDrift(ctx context.Context, id string, reach platform.Reach) (StackDriftSummary, error) {
	out := StackDriftSummary{Counts: map[string]int{}, Items: []StackDriftItem{}}
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT checked_at,head,deployed,pinned,compared,disk_commit,disk_source,directory,behind,behind_unknown,files_checked,note,error FROM compliance_stack_checks WHERE stack_id=$1`, id).
		Scan(&at, &out.Head, &out.Deployed, &out.Pinned, &out.Compared, &out.DiskCommit, &out.DiskSource, &out.Directory, &out.Behind, &out.BehindUnknown, &out.FilesChecked, &out.Note, &out.Error)
	if err == nil {
		out.CheckedAt = &at
	}
	s, _ := m.Settings(ctx)
	key := StackKey(id)
	for _, detector := range []string{"git-stack", "stack"} {
		list, err := m.loadDrift(ctx, driftFilter{asset: key, detector: detector, state: "open"}, reach)
		if err != nil {
			return out, err
		}
		for _, d := range list {
			cat := stackCategory(d)
			pending := detector == "git-stack" && m.now().Sub(d.FirstSeen) < time.Duration(s.GitStacks.GraceMinutes)*time.Minute
			out.Items = append(out.Items, StackDriftItem{Drift: d, Category: cat, Pending: pending})
			out.Counts[cat]++
		}
	}
	return out, nil
}

func (m *Module) stackDriftSummary(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	id := r.PathValue("id")
	if !visible(reachOf(r), StackKey(id), "") || !validKey(StackKey(id)) {
		platform.Error(w, 404, "Stack not found")
		return
	}
	out, err := m.loadStackDrift(r.Context(), id, reachOf(r))
	if err != nil {
		platform.Error(w, 500, "Could not load drift")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) stackDriftCheck(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	id := r.PathValue("id")
	asset := StackKey(id)
	if !validKey(asset) || !visible(reachOf(r), asset, "") {
		platform.Error(w, 404, "Stack not found")
		return
	}
	in := DriftRequest{Asset: asset}
	j, err := m.enqueue(r.Context(), platform.CurrentUser(r), "compliance.drift", "compliance-drift:"+asset+":", "Check the Stack for configuration drift", in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "compliance.drift.check", asset, "success")
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}
