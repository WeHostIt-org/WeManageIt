package observability

// Provisioning as code (docs/OBSERVABILITY.md#provisioning-as-code): a
// bundle, in YAML or JSON, declares data sources, dashboard folders,
// dashboards, alert rules, time intervals and the notification policy
// tree. Each bundle has a source name; what a bundle
// made is marked "Provisioned from <source>" and is read-only on pages and
// in the API until the bundle drops it. Applying the same bundle again
// changes nothing; an item left out of the bundle is removed.
//
// Bundles arrive three ways: files in OBSERVE_PROVISIONING_DIR (read at
// start and every five minutes, source file:<name>), the API (POST
// /api/observe/provisioning/plan and /apply, which a Git pipeline or
// GitOps automation calls with source git:<repository>), and the CLI's
// applyProvisioningBundle, the same call.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/bundle"
	"wemanageit/internal/telemetry/grafana"
)

// ProvisionBundle is one bundle.
type ProvisionBundle struct {
	APIVersion    string              `json:"apiVersion"`
	Datasources   []ProvisionSource   `json:"datasources"`
	Folders       []bundle.Folder     `json:"folders"`
	Dashboards    []bundle.Dashboard  `json:"dashboards"`
	TimeIntervals []ProvisionInterval `json:"timeIntervals"`
	Policies      *Policy             `json:"policies"`
	Rules         []ProvisionRuleFile `json:"rules"`
}

// ProvisionInterval is a time interval in a bundle.
type ProvisionInterval struct {
	Name          string             `json:"name"`
	TimeIntervals []TimeIntervalSpec `json:"time_intervals"`
}

// ProvisionRuleFile is a Prometheus rule file or Grafana alerting
// provisioning file, with the folder its groups go in.
type ProvisionRuleFile struct {
	Format   string `json:"format"` // prometheus (default) or grafana
	FolderID string `json:"folderId"`
	// Folder is the folder's uid, in place of its ID.
	Folder  string `json:"folder"`
	Content string `json:"content"`
	// File is the path of the rule file beside the bundle, for a bundle
	// that is itself a file.
	File        string            `json:"file"`
	Datasources map[string]string `json:"datasources"`
}

// ProvisionInput asks for a plan or an apply.
type ProvisionInput struct {
	Source  string `json:"source"`
	Content string `json:"content"`
}

// ProvisionChange is one change a bundle makes. Its kind is datasource,
// folder, dashboard, time_interval, policies or rule; a rule's name is its
// group and title.
type ProvisionChange = bundle.Change

// ProvisionDashboardsFunc is dashboards.Module.Provision.
type ProvisionDashboardsFunc = func(ctx context.Context, u platform.User, source string, folders []bundle.Folder, dashboards []bundle.Dashboard, dry bool) ([]ProvisionChange, map[string]string, error)

// ProvisionResult is a plan or what an apply did.
type ProvisionResult struct {
	Source  string            `json:"source"`
	Applied bool              `json:"applied"`
	Changes []ProvisionChange `json:"changes"`
	Errors  []string          `json:"errors"`

	// sensitive says that the plan sets what needs a recent sign-in:
	// credentials, private network access or a route through an agent.
	sensitive bool
}

var provisionSource = regexp.MustCompile(`^[a-z]+:[^\x00-\x1f]{1,200}$`)

// ParseBundle reads a YAML or JSON bundle.
func ParseBundle(text string) (ProvisionBundle, error) {
	var b ProvisionBundle
	var raw any
	if err := yaml.Unmarshal([]byte(text), &raw); err != nil {
		return b, fmt.Errorf("the bundle is not YAML or JSON: %v", err)
	}
	j, err := json.Marshal(raw)
	if err != nil {
		return b, errors.New("the bundle holds values JSON cannot carry")
	}
	dec := json.NewDecoder(strings.NewReader(string(j)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return b, fmt.Errorf("bundle: %v", err)
	}
	if b.APIVersion != "observe.wemanageit/v1" {
		return b, errors.New(`apiVersion must be "observe.wemanageit/v1"`)
	}
	return b, nil
}

func ruleKey(folder, group, title string) string { return folder + "\x00" + group + "\x00" + title }

// provision plans a bundle and, unless dry, applies it, as the person in
// r. Conflicts (an item of the same name made by hand or by another
// source) stop the apply before anything changes.
func (m *Module) provision(r *http.Request, source string, b ProvisionBundle, dry bool) (ProvisionResult, error) {
	ctx := r.Context()
	res := ProvisionResult{Source: source, Changes: []ProvisionChange{}, Errors: []string{}}
	fail := func(kind, name, msg string) {
		res.Changes = append(res.Changes, ProvisionChange{Kind: kind, Name: name, Action: "error", Error: msg})
		res.Errors = append(res.Errors, kind+" "+name+": "+msg)
	}

	// Data sources, folders and dashboards.
	srcs, err := m.planSources(ctx, source, b.Datasources)
	if err != nil {
		return res, err
	}
	folderIDs := map[string]string{}
	var dashChanges []ProvisionChange
	switch {
	case m.ProvisionDashboards != nil:
		if dashChanges, folderIDs, err = m.ProvisionDashboards(ctx, user(r), source, b.Folders, b.Dashboards, true); err != nil {
			return res, err
		}
	case len(b.Folders)+len(b.Dashboards) > 0:
		fail("dashboard", "all", "dashboards are not part of this server")
	}
	res.sensitive = srcs.sensitive
	for _, c := range append(srcs.changes, dashChanges...) {
		if c.Error != "" {
			fail(c.Kind, c.Name, c.Error)
		} else {
			res.Changes = append(res.Changes, c)
		}
	}

	// Time intervals.
	type have struct {
		id, prov string
		specs    []byte
	}
	existing := map[string]have{}
	rows, err := m.DB.Query(ctx, `SELECT id::text, name, provisioned_from, intervals FROM obs_time_intervals`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var h have
		var name string
		if rows.Scan(&h.id, &name, &h.prov, &h.specs) == nil {
			existing[name] = h
		}
	}
	rows.Close()
	names := map[string]bool{}
	for n := range existing {
		names[n] = true
	}
	wantIv := map[string]bool{}
	for _, iv := range b.TimeIntervals {
		wantIv[iv.Name] = true
		names[iv.Name] = true
		if msg := checkIntervalInput(TimeInterval{Name: iv.Name, TimeIntervals: iv.TimeIntervals}); msg != "" {
			fail("time_interval", iv.Name, msg)
			continue
		}
		h, ok := existing[iv.Name]
		switch {
		case !ok:
			res.Changes = append(res.Changes, ProvisionChange{Kind: "time_interval", Name: iv.Name, Action: "create"})
		case h.prov != source:
			fail("time_interval", iv.Name, "a time interval with this name exists and is not from this source")
		default:
			now, _ := json.Marshal(iv.TimeIntervals)
			action := "update"
			if jsonEqual(now, h.specs) {
				action = "unchanged"
			}
			res.Changes = append(res.Changes, ProvisionChange{Kind: "time_interval", Name: iv.Name, Action: action})
		}
	}
	var staleIv []string
	for n, h := range existing {
		if h.prov == source && !wantIv[n] {
			staleIv = append(staleIv, n)
			delete(names, n)
			res.Changes = append(res.Changes, ProvisionChange{Kind: "time_interval", Name: n, Action: "delete"})
		}
	}

	// The policy tree.
	tree, _, err := m.loadPolicies(ctx)
	if err != nil {
		return res, err
	}
	if b.Policies != nil {
		count := 0
		switch {
		case tree.active() && tree.ProvisionedFrom != source:
			fail("policies", "tree", "the policy tree was not made by this source; empty it first or provision it from one place")
		case len(b.Policies.Matchers) > 0 || len(b.Policies.MuteTimeIntervals) > 0 || len(b.Policies.ActiveTimeIntervals) > 0:
			fail("policies", "tree", "the root policy has no matchers or time intervals")
		default:
			if msg := checkPolicy(*b.Policies, 0, names, &count); msg != "" {
				fail("policies", "tree", msg)
			} else {
				now, _ := json.Marshal(b.Policies)
				was, _ := json.Marshal(tree.Root)
				action := "update"
				if !tree.active() {
					action = "create"
				} else if jsonEqual(now, was) {
					action = "unchanged"
				}
				res.Changes = append(res.Changes, ProvisionChange{Kind: "policies", Name: "tree", Action: action})
			}
		}
	} else if tree.ProvisionedFrom == source {
		res.Changes = append(res.Changes, ProvisionChange{Kind: "policies", Name: "tree", Action: "delete"})
	}
	// Stale intervals the remaining tree still uses cannot go.
	if b.Policies == nil && tree.ProvisionedFrom != source {
		for _, n := range staleIv {
			if usesInterval(tree.Root, n) {
				fail("time_interval", n, "dropped from the bundle but policies still use it")
			}
		}
	}

	// Alert rules.
	type ruleHave struct{ uid, prov string }
	rulesHave := map[string]ruleHave{}
	rrows, err := m.DB.Query(ctx, `SELECT r.uid, r.title, g.name, coalesce(g.folder_id::text,''), r.provisioned_from FROM obs_rules r JOIN obs_rule_groups g ON g.id=r.group_id`)
	if err != nil {
		return res, err
	}
	for rrows.Next() {
		var uid, title, group, folder, prov string
		if rrows.Scan(&uid, &title, &group, &folder, &prov) == nil {
			rulesHave[ruleKey(folder, group, title)] = ruleHave{uid, prov}
		}
	}
	rrows.Close()
	type ruleWant struct {
		uid string
		in  RuleInput
	}
	var toSave []ruleWant
	wantRule := map[string]bool{}
	for i, f := range b.Rules {
		var list []RuleInput
		if f.Folder != "" {
			id, ok := folderIDs[f.Folder]
			if f.FolderID != "" || !ok {
				msg := "there is no folder with the uid " + f.Folder
				if f.FolderID != "" {
					msg = "name the folder by folder or by folderId, not both"
				}
				fail("rule", fmt.Sprintf("file %d", i+1), msg)
				continue
			}
			f.FolderID = id
		}
		switch f.Format {
		case "", "prometheus":
			groups, err := grafana.ParseRuleFile([]byte(f.Content))
			if err != nil {
				fail("rule", fmt.Sprintf("file %d", i+1), err.Error())
				continue
			}
			list = convertPrometheus(groups, f.FolderID)
		case "grafana":
			p, err := grafana.ParseGrafanaAlertProvisioning([]byte(f.Content))
			if err != nil {
				fail("rule", fmt.Sprintf("file %d", i+1), err.Error())
				continue
			}
			list = convertGrafana(p, f.FolderID, f.Datasources)
		default:
			fail("rule", fmt.Sprintf("file %d", i+1), "format must be prometheus or grafana")
			continue
		}
		for _, in := range list {
			key := ruleKey(in.Group.FolderID, in.Group.Name, in.Title)
			name := in.Group.Name + " / " + in.Title
			if wantRule[key] {
				fail("rule", name, "the bundle names this rule twice")
				continue
			}
			wantRule[key] = true
			cp := in
			qs, err := checkRule(&cp)
			if err == nil {
				// Sources this bundle adds are not there yet to look up.
				if qs, err = srcs.known(qs); err == nil {
					_, err = m.scopeForSave(r, cp, qs)
				}
			}
			if err != nil {
				fail("rule", name, err.Error())
				continue
			}
			h, ok := rulesHave[key]
			switch {
			case !ok:
				res.Changes = append(res.Changes, ProvisionChange{Kind: "rule", Name: name, Action: "create"})
				toSave = append(toSave, ruleWant{"", in})
			case h.prov != source:
				fail("rule", name, "a rule with this title exists in the group and is not from this source")
			default:
				res.Changes = append(res.Changes, ProvisionChange{Kind: "rule", Name: name, Action: "update"})
				toSave = append(toSave, ruleWant{h.uid, in})
			}
		}
	}
	var staleRules []string
	for key, h := range rulesHave {
		if h.prov == source && !wantRule[key] {
			parts := strings.SplitN(key, "\x00", 3)
			staleRules = append(staleRules, h.uid)
			res.Changes = append(res.Changes, ProvisionChange{Kind: "rule", Name: parts[1] + " / " + parts[2], Action: "delete"})
		}
	}
	sort.SliceStable(res.Changes, func(i, j int) bool {
		if res.Changes[i].Kind != res.Changes[j].Kind {
			return res.Changes[i].Kind > res.Changes[j].Kind
		}
		return res.Changes[i].Name < res.Changes[j].Name
	})
	if dry || len(res.Errors) > 0 {
		return res, nil
	}

	// Apply: data sources, folders and dashboards, then intervals, the tree
	// that names them and rules, then what the bundle dropped.
	if err := m.applySources(r, source, srcs); err != nil {
		return res, err
	}
	if m.ProvisionDashboards != nil {
		done, _, err := m.ProvisionDashboards(ctx, user(r), source, b.Folders, b.Dashboards, false)
		if err != nil {
			return res, err
		}
		for _, c := range done {
			if c.Error != "" {
				fail(c.Kind, c.Name, c.Error)
			}
		}
		if len(res.Errors) > 0 {
			return res, nil
		}
	}
	for _, iv := range b.TimeIntervals {
		specs, _ := json.Marshal(iv.TimeIntervals)
		if h, ok := existing[iv.Name]; ok {
			if !jsonEqual(specs, h.specs) {
				if _, err := m.DB.Exec(ctx, `UPDATE obs_time_intervals SET intervals=$2, version=version+1, updated_at=now() WHERE id::text=$1`, h.id, specs); err != nil {
					return res, err
				}
			}
		} else if _, err := m.DB.Exec(ctx, `INSERT INTO obs_time_intervals(id, name, intervals, provisioned_from) VALUES($1,$2,$3,$4)`, uuid.NewString(), iv.Name, specs, source); err != nil {
			return res, err
		}
	}
	by := user(r).Username
	if b.Policies != nil {
		if err := m.storePolicies(ctx, *b.Policies, -1, by, source); err != nil {
			return res, err
		}
	} else if tree.ProvisionedFrom == source {
		if err := m.storePolicies(ctx, Policy{}, -1, by, ""); err != nil {
			return res, err
		}
	}
	for _, rw := range toSave {
		if _, err := m.saveRule(r, rw.uid, rw.in, saveOpts{provisioned: source}); err != nil {
			res.Errors = append(res.Errors, "rule "+rw.in.Group.Name+" / "+rw.in.Title+": "+err.Error())
		}
	}
	for _, uid := range staleRules {
		var id, title string
		if m.DB.QueryRow(ctx, `SELECT id::text, title FROM obs_rules WHERE uid=$1`, uid).Scan(&id, &title) == nil {
			m.resolveRaised(ctx, id, title)
			_, _ = m.DB.Exec(ctx, `DELETE FROM obs_rules WHERE id::text=$1`, id)
		}
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM obs_rule_groups g WHERE NOT EXISTS (SELECT 1 FROM obs_rules r WHERE r.group_id=g.id)`)
	for _, n := range staleIv {
		_, _ = m.DB.Exec(ctx, `DELETE FROM obs_time_intervals WHERE name=$1 AND provisioned_from=$2`, n, source)
	}
	if err := m.dropSources(r, srcs); err != nil {
		return res, err
	}
	m.forgetPolicies()
	m.publishNow("/observe/time-intervals")
	m.publishSoon("/observe/rules")
	res.Applied = true
	changed := 0
	for _, c := range res.Changes {
		if c.Action != "unchanged" {
			changed++
		}
	}
	m.audit(r, "observability.provisioning.apply", "provisioning:"+source, "success", map[string]any{"changes": changed, "errors": len(res.Errors)})
	return res, nil
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return string(p) == string(q)
}

func (m *Module) registerProvisioning(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/observe/provisioning/plan", m.provisionHTTP(true))
	mux.HandleFunc("POST /api/observe/provisioning/apply", m.provisionHTTP(false))
}

func (m *Module) provisionHTTP(dry bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.requireObsAdmin(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		var in ProvisionInput
		if !platform.Decode(w, r, &in) {
			return
		}
		if !provisionSource.MatchString(in.Source) || strings.HasPrefix(in.Source, "file:") {
			platform.Error(w, 400, "source: a name such as git:infra/observe (file: is kept for files on the server)")
			return
		}
		b, err := ParseBundle(in.Content)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if err := readFiles(&b, nil); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if !dry && len(b.Datasources) > 0 {
			plan, err := m.provision(r, in.Source, b, true)
			if err != nil {
				platform.Error(w, 500, "The bundle could not be applied")
				return
			}
			if plan.sensitive && len(plan.Errors) == 0 {
				if r.Header.Get("Authorization") != "" {
					platform.Error(w, 403, "An API key cannot set a data source's credentials, private network access or agent; declare that data source in a bundle in OBSERVE_PROVISIONING_DIR")
					return
				}
				if !m.stepUp(w, r) {
					return
				}
			}
		}
		res, err := m.provision(r, in.Source, b, dry)
		if err != nil {
			platform.Error(w, 500, "The bundle could not be applied")
			return
		}
		status := 200
		if !dry && len(res.Errors) > 0 && !res.Applied {
			status = 409
		}
		platform.JSON(w, status, res)
	}
}

// readFiles fills in what a bundle keeps in other files. read is nil for a
// bundle that did not come from a file.
func readFiles(b *ProvisionBundle, read func(path string) ([]byte, error)) error {
	get := func(path string, given bool) ([]byte, error) {
		if given {
			return nil, fmt.Errorf("file %s: give the content or a file, not both", path)
		}
		if read == nil {
			return nil, fmt.Errorf("file %s: only bundles in OBSERVE_PROVISIONING_DIR can name files; put the content in the bundle", path)
		}
		text, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("file %s cannot be read: %v", path, err)
		}
		return text, nil
	}
	for i := range b.Rules {
		if f := &b.Rules[i]; f.File != "" {
			text, err := get(f.File, f.Content != "")
			if err != nil {
				return err
			}
			f.Content = string(text)
		}
	}
	for i := range b.Dashboards {
		if d := &b.Dashboards[i]; d.File != "" {
			text, err := get(d.File, len(d.Dashboard) > 0)
			if err != nil {
				return err
			}
			if d.Dashboard, err = json.Marshal(string(text)); err != nil {
				return err
			}
		}
	}
	return nil
}

// readBeside reads a file under dir. A path or a link cannot lead out of it.
func readBeside(dir, path string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, 8<<20+1))
	if err == nil && len(text) > 8<<20 {
		return nil, errors.New("it is larger than 8 MiB")
	}
	return text, err
}

// provisionFiles applies every bundle in dir, as an administrator named
// "provisioning", each with the source file:<name>.
func (m *Module) provisionFiles(ctx context.Context, dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.y*ml"))
	more, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	files = append(files, more...)
	sort.Strings(files)
	u := platform.User{ID: "", Username: "provisioning", Role: "admin"}
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil || len(text) > 8<<20 {
			slog.Warn("Observe provisioning: cannot read file", "file", filepath.Base(f))
			continue
		}
		source := "file:" + filepath.Base(f)
		b, err := ParseBundle(string(text))
		if err != nil {
			slog.Warn("Observe provisioning: bad bundle", "file", filepath.Base(f), "error", err)
			continue
		}
		if err := readFiles(&b, func(path string) ([]byte, error) { return readBeside(dir, path) }); err != nil {
			slog.Warn("Observe provisioning: bad bundle", "file", filepath.Base(f), "error", err)
			continue
		}
		req, _ := http.NewRequestWithContext(platform.WithUser(ctx, u), "POST", "/api/observe/provisioning/apply", nil)
		res, err := m.provision(req, source, b, false)
		if err != nil || len(res.Errors) > 0 {
			slog.Warn("Observe provisioning: not applied", "file", filepath.Base(f), "errors", strings.Join(res.Errors, "; "))
		}
	}
}

func (m *Module) provisionLoop(ctx context.Context) {
	dir := os.Getenv("OBSERVE_PROVISIONING_DIR")
	if dir == "" {
		return
	}
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		m.provisionFiles(ctx, dir)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
