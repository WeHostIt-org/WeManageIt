package appcatalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/platform"
)

// Drift is something set up for an app that is no longer as it was made.
type Drift struct {
	Step   string `json:"step"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
	// Repairable says the repair makes it again.
	Repairable bool `json:"repairable"`
}

// Installation is an installed app.
type Installation struct {
	ID            string `json:"id"`
	Source        string `json:"source"`
	App           string `json:"app"`
	AppName       string `json:"appName"`
	Icon          string `json:"icon"`
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	Name          string `json:"name"`
	// State is installing, active, updating, failed or removing.
	State   string `json:"state"`
	Message string `json:"message"`
	Version string `json:"version"`
	// Latest is the catalog's version when it is newer.
	Latest    string    `json:"latest"`
	URL       string    `json:"url"`
	Tile      bool      `json:"tile"`
	Health    Health    `json:"health"`
	Steps     []Step    `json:"steps"`
	JobID     string    `json:"jobId"`
	Execution string    `json:"execution"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// InstallationDetail adds what its page shows.
type InstallationDetail struct {
	Installation
	StackID string `json:"stackId"`
	Notes   string `json:"notes"`
	// Values are the settings; secrets are left out and named in Secrets.
	Values     map[string]string      `json:"values"`
	Secrets    []string               `json:"secrets"`
	Options    Options                `json:"options"`
	Manifest   *appmanifest.Manifest  `json:"manifest"`
	Inspection appmanifest.Inspection `json:"inspection"`
	Drift      []Drift                `json:"drift"`
	// SignOn is the client an identity provider made, without its secret.
	SignOn    *SignOnView               `json:"signOn"`
	NextNotes []appmanifest.UpgradeNote `json:"nextNotes"`
}

func view(i *install, h Health, latest *appmanifest.Manifest) Installation {
	out := Installation{ID: i.id, Source: i.source, App: i.app, AppName: i.manifest.Name, Icon: i.manifest.Icon, EnvironmentID: i.env, Server: i.server, Name: i.name, State: i.state, Message: i.message,
		Version: i.manifest.Version, URL: i.url, Tile: i.options.Tile, Health: h, Steps: i.steps, JobID: i.job, Execution: i.jobState, CreatedBy: i.by, CreatedAt: i.created, UpdatedAt: i.updated}
	if out.Steps == nil {
		out.Steps = []Step{}
	}
	if latest != nil && latest.Newer(i.manifest.Version, i.manifest.Revision) {
		out.Latest = latest.Version
	}
	// An execution that ended without finishing its work (a restart, a
	// cancellation) leaves the state behind; say so instead of waiting.
	if slices.Contains([]string{"installing", "updating", "removing"}, i.state) && slices.Contains([]string{"failed", "cancelled", "succeeded"}, i.jobState) {
		out.State = "failed"
		if out.Message == "" {
			out.Message = "The execution ended before it finished"
		}
	}
	return out
}

func (m *Module) listInstalls(w http.ResponseWriter, r *http.Request) {
	out, err := m.Installed(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the installed apps")
		return
	}
	platform.JSON(w, 200, out)
}

// Installed lists every installed app with its containers' health, read
// from all servers at once.
func (m *Module) Installed(ctx context.Context) ([]Installation, error) {
	list, err := m.installs(ctx, `WHERE i.state<>'removed' ORDER BY i.name,i.created_at`)
	if err != nil {
		return nil, err
	}
	apps, err := m.catalog(ctx, "", "")
	if err != nil {
		return nil, err
	}
	latest := map[string]*appmanifest.Manifest{}
	for _, a := range apps {
		latest[a.key()] = a.manifest
	}
	type read struct {
		list []container
		err  error
	}
	servers := map[string]*read{}
	for _, i := range list {
		servers[i.env] = &read{}
	}
	var wg sync.WaitGroup
	for env, s := range servers {
		wg.Go(func() { s.list, s.err = m.containers(ctx, env) })
	}
	wg.Wait()
	out := []Installation{}
	for _, i := range list {
		h := Health{State: "unknown", Detail: "The containers on " + i.server + " could not be read"}
		if s := servers[i.env]; s.err == nil {
			h = healthOf(s.list, i.name)
		}
		out = append(out, view(i, h, latest[i.source+"/"+i.app]))
	}
	return out, nil
}

func (m *Module) installed(w http.ResponseWriter, r *http.Request) (*install, bool) {
	i, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "App not found")
		return nil, false
	}
	return i, true
}

// idle answers 409 while an execution works on the app.
func idle(w http.ResponseWriter, i *install) bool {
	if i.jobState == "pending" || i.jobState == "running" {
		platform.Error(w, 409, "An execution is working on this app")
		return false
	}
	return true
}

func (m *Module) getInstall(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var latest *appmanifest.Manifest
	if f, err := m.find(ctx, i.source, i.app); err == nil {
		latest = f.manifest
	}
	out := InstallationDetail{Installation: view(i, m.health(ctx, i), latest), Notes: i.manifest.Notes, Values: map[string]string{}, Secrets: []string{}, Options: i.options, Manifest: i.manifest, NextNotes: []appmanifest.UpgradeNote{}}
	for _, v := range i.manifest.Variables {
		if v.Type == "secret" {
			if i.sealed.Values[v.Name] != "" {
				out.Secrets = append(out.Secrets, v.Name)
			}
			continue
		}
		out.Values[v.Name] = i.sealed.Values[v.Name]
	}
	if out.Latest != "" {
		out.NextNotes = latest.Passed(i.manifest.Version)
	}
	if c := i.sealed.SSO; c != nil {
		out.SignOn = &SignOnView{c.Provider, c.Issuer, c.Discovery, c.ClientID}
	}
	out.Inspection, _ = i.manifest.Preview()
	out.StackID, _ = m.Stacks.Lookup(ctx, i.env, i.name)
	out.Drift = m.drift(ctx, i, out.Health)
	platform.JSON(w, 200, out)
}

// drift compares what was made for an app with what is there.
func (m *Module) drift(ctx context.Context, i *install, h Health) []Drift {
	out := []Drift{}
	if i.state != "active" {
		return out
	}
	add := func(step, detail string, repairable bool) {
		out = append(out, Drift{step, stepLabels[step], detail, repairable})
	}
	definition, saved, err := m.Stacks.Saved(ctx, i.env, i.name)
	switch {
	case err != nil:
	case !saved:
		add("deploy", "The app's Stack was removed from WeManageIt", true)
	case !carries(definition, i.id):
		add("deploy", errNotOurs{i.name, i.server}.Error(), false)
	case definition != i.sealed.Rendered:
		add("deploy", "The Stack's Compose file was changed since the app was installed. A repair puts the app's own back", true)
	case h.State == "stopped":
		add("deploy", h.Detail, true)
	}
	if h.State == "unhealthy" {
		add("health", h.Detail, false)
	}
	for _, s := range i.steps {
		if s.State == "failed" && s.Key != "deploy" {
			if s.Key != "health" {
				add(s.Key, "It could not be set up: "+s.Detail, true)
			}
			continue
		}
		if s.State != "done" {
			continue
		}
		var there bool
		switch s.Key {
		case "monitor":
			if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_monitors WHERE id::text=$1)`, s.Ref).Scan(&there) == nil && !there {
				add(s.Key, "The monitor was removed", true)
			}
		case "backup":
			var on bool
			err := m.DB.QueryRow(ctx, `SELECT count(*)>0,COALESCE(bool_or(enabled),false) FROM backup_policies WHERE id::text=$1`, s.Ref).Scan(&there, &on)
			if err == nil && !there {
				add(s.Key, "The backup policy was removed", true)
			} else if err == nil && !on {
				add(s.Key, "The backup policy is turned off", false)
			}
		case "domain":
			if i.options.Domain.Mode != "router" || m.Routers == nil {
				continue
			}
			if l, err := m.Routers(ctx); err == nil && !slices.ContainsFunc(l, func(r Router) bool { return r.ID == i.options.Domain.Router }) {
				add(s.Key, "The proxy connection that served "+i.options.Domain.Host+" is gone", false)
			}
		case "database":
			if _, err := m.databaseServer(ctx, i); err != nil {
				add(s.Key, err.Error(), false)
			}
		case "sso":
			if i.options.SSO.Provider == "" {
				continue
			}
			if _, there, err := m.provider(ctx, i.options.SSO.Provider); err == nil && !there {
				add(s.Key, "The identity provider connection that registered the app is gone", false)
			}
		}
	}
	return out
}

func (m *Module) repair(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok || !idle(w, i) {
		return
	}
	var in struct {
		// Steps to make again; empty is everything that drifted.
		Steps []string `json:"steps"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Steps) > 10 || slices.ContainsFunc(in.Steps, func(s string) bool { return stepLabels[s] == "" }) {
		platform.Error(w, 400, "Choose steps of this app")
		return
	}
	if i.state == "removing" {
		platform.Error(w, 409, "This app is being uninstalled; uninstall it again to finish")
		return
	}
	if err := m.owns(r.Context(), i); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if len(in.Steps) == 0 {
		for _, d := range m.drift(r.Context(), i, m.health(r.Context(), i)) {
			if d.Repairable {
				in.Steps = append(in.Steps, d.Step)
			}
		}
		if i.state != "active" {
			in.Steps = []string{"database", "sso", "deploy", "domain", "monitor", "backup", "tile"}
		}
		if len(in.Steps) == 0 {
			platform.Error(w, 409, "Nothing needs a repair")
			return
		}
	}
	if m.start(w, r, "appcatalog.repair", i.id, i.name, "Repair "+i.manifest.Name+" ("+i.name+")", payload{InstallID: i.id, EnvironmentID: i.env, Steps: in.Steps}) {
		platform.Audit(m.DB, r, "appcatalog.repair", i.id+" "+strings.Join(in.Steps, ","), "queued")
	}
}

func (m *Module) runRepair(ctx context.Context, x *run) error {
	i := x.i
	// An app that never came up, or whose update was cut short, is
	// deployed as it was last known to work.
	i.next = nil
	if err := m.owns(ctx, i); err != nil {
		return errors.Join(err, m.save(ctx, i))
	}
	deploy := i.state != "active" || slices.Contains(x.in.Steps, "deploy")
	if i.options.Database.Install != "" && ((deploy && i.step("database").State != "done") || slices.Contains(x.in.Steps, "database")) {
		if err := m.provideDatabase(ctx, x); err != nil && i.state != "active" {
			return err
		}
	}
	if i.options.SSO.Provider != "" && ((deploy && i.step("sso").State != "done") || (i.state == "active" && slices.Contains(x.in.Steps, "sso"))) {
		before := i.sealed.Rendered
		err := m.signOn(ctx, x)
		if err != nil && i.state != "active" && i.manifest.SSO != nil && i.manifest.SSO.Fills != nil {
			return err
		}
		deploy = deploy || i.sealed.Rendered != before
	}
	if deploy {
		if err := m.up(ctx, x, i.sealed.Rendered); err != nil {
			i.state, i.message = "failed", "The app did not start: "+err.Error()
			i.mark("deploy", "failed", err.Error(), "")
			return errors.Join(err, m.save(ctx, i))
		}
		i.state, i.message = "active", ""
		i.mark("deploy", "done", "Deployed again", "")
		if err := m.save(ctx, i); err != nil {
			return err
		}
	}
	if err := m.healthy(ctx, x); err != nil {
		i.mark("health", "failed", err.Error(), "")
	} else {
		i.mark("health", "done", "Every container runs", "")
	}
	drifted := []string{}
	for _, d := range m.drift(ctx, i, Health{State: "healthy"}) {
		drifted = append(drifted, d.Step)
	}
	keys := []string{}
	for _, k := range []string{"domain", "monitor", "backup", "tile"} {
		n := slices.IndexFunc(i.steps, func(s Step) bool { return s.Key == k })
		if n < 0 || !slices.Contains(x.in.Steps, k) {
			continue
		}
		// What is still there is left alone, so a repair never makes a
		// second one.
		if i.steps[n].State == "done" && !slices.Contains(drifted, k) && k != "domain" {
			continue
		}
		i.steps[n].State = "pending"
		keys = append(keys, k)
	}
	m.wire(ctx, x, keys)
	return m.save(ctx, i)
}

// UpdateInput moves an app to the catalog's version, or changes its
// settings. Values left out keep what they are.
type UpdateInput struct {
	Values      map[string]string `json:"values"`
	Accept      []string          `json:"accept"`
	BackupFirst bool              `json:"backupFirst"`
	// Reviewed is what the update's review answered for this input.
	Reviewed Reviewed `json:"reviewed"`
}

func (m *Module) planUpdate(ctx context.Context, i *install, in UpdateInput) (found, built, Plan) {
	f, err := m.find(ctx, i.source, i.app)
	if err != nil {
		// The catalog may be gone; its settings can still change.
		f = found{source: i.source, name: "No longer in a catalog", manifest: i.manifest, raw: i.raw}
	}
	// A catalog never moves an app back.
	if !f.manifest.Newer(i.manifest.Version, i.manifest.Revision) {
		f.manifest, f.raw = i.manifest, i.raw
	}
	values := map[string]string{}
	for _, v := range f.manifest.Variables {
		if old, ok := i.sealed.Values[v.Name]; ok {
			values[v.Name] = old
		}
	}
	for k, v := range in.Values {
		values[k] = v
	}
	// A secret sent empty keeps the one there is.
	for _, n := range f.manifest.Secrets() {
		if values[n] == "" {
			if old := i.sealed.Values[n]; old != "" {
				values[n] = old
			}
		}
	}
	accept := slices.Clone(in.Accept)
	// What was accepted at install stays accepted. An ID holds the risk's
	// content, so one that changed asks again.
	accept = append(accept, ids(i.dangers())...)
	p := InstallInput{EnvironmentID: i.env, Name: i.name, Values: values, Accept: accept, Options: i.options}
	b, v := m.plan(ctx, i.id, f, &p, i)
	if v.Reviewed != (Reviewed{}) {
		v.Reviewed = b.digest(f, &p, i.id, appmanifest.Digest([]byte(i.raw)), in.BackupFirst)
	}
	v.Action, v.Runs = "Update App", "Redeploys the app now, as an execution you can follow. Its volumes stay."
	from := i.manifest.Version
	if f.manifest.Version == from && f.manifest.Revision == i.manifest.Revision {
		v.Action = "Change Settings"
	} else {
		v.Fact("From", from)
		if min := f.manifest.Upgrade.MinimumVersion; min != "" && appmanifest.Compare(from, min) < 0 {
			v.Check("Version", platform.CheckUnmet, "Version "+f.manifest.Version+" takes over from "+min+" or later; this app runs "+from)
		}
		for _, n := range f.manifest.Passed(from) {
			state := "Note"
			if n.Breaking {
				state = "Breaking Change"
			}
			v.Check(state+" in "+n.Version, platform.CheckWarning, n.Text)
		}
	}
	if i.state != "active" {
		v.Check("State", platform.CheckUnmet, "Repair the app first")
	} else if err := m.owns(ctx, i); err != nil {
		v.Check("Stack", platform.CheckUnmet, err.Error())
	}
	policy := m.policyOf(i)
	switch {
	case in.BackupFirst && policy == "":
		v.Check("Backup", platform.CheckUnmet, "This app has no backup policy to run first")
	case in.BackupFirst:
		v.Check("Backup", platform.CheckMet, "Runs the policy "+policyName(i.name)+" first, and stops when it fails")
	default:
		v.Check("Backup", platform.CheckWarning, "No backup is taken first")
	}
	v.Effect("The app is unavailable while its containers are replaced.")
	if i.manifest.Serves != nil {
		if users, err := m.databaseUsers(ctx, i.id); err == nil && len(users) > 0 {
			v.Effect("So are the apps that use its databases: " + strings.Join(users, ", ") + ".")
		}
	}
	v.Effect("When it is not healthy afterwards, the version before is deployed again. Changes the new version made to its data are not undone; a backup is what restores those.")
	return f, b, v
}

// inspection is what the installed app does, with its values in it.
func (i *install) inspection() appmanifest.Inspection {
	b, err := build(i.id, i.name, i.manifest, i.sealed.Values, i.options)
	if err != nil {
		return appmanifest.Inspection{}
	}
	return b.inspection
}

// dangers are the risks the app is installed with, as they were accepted.
func (i *install) dangers() []appmanifest.Risk { return i.inspection().Dangers() }

func (m *Module) policyOf(i *install) string {
	for _, s := range i.steps {
		if s.Key == "backup" && s.State == "done" {
			return s.Ref
		}
	}
	return ""
}

func (m *Module) updateReview(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok {
		return
	}
	var in UpdateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	_, _, v := m.planUpdate(r.Context(), i, in)
	v.send(w)
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok || !idle(w, i) {
		return
	}
	var in UpdateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	f, b, v := m.planUpdate(ctx, i, in)
	if !v.confirmed(w, in.Reviewed) {
		return
	}
	fresh := b.inspection.Unaccepted(ids(i.dangers()))
	if len(fresh) > 0 && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	pending := m.seal(next{Manifest: f.raw, Sealed: sealed{Values: b.values, Generated: append(slices.Clone(i.sealed.Generated), b.generated...), Rendered: b.rendered, SSO: i.sealed.SSO}, URL: b.url, Target: b.target})
	tag, err := m.DB.Exec(ctx, `UPDATE appcat_installs SET state='updating',next=$2,message='',updated_at=now() WHERE id=$1 AND state='active' AND updated_at=$3`, i.id, pending, i.updated)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This app changed since you opened it")
		return
	}
	if !m.start(w, r, "appcatalog.update", i.id, i.name, "Update "+f.manifest.Name+" ("+i.name+") to "+f.manifest.Version, payload{InstallID: i.id, EnvironmentID: i.env, BackupFirst: in.BackupFirst}) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE appcat_installs SET state='active',next='' WHERE id=$1 AND state='updating'`, i.id)
		return
	}
	for _, d := range fresh {
		platform.Audit(m.DB, r, "appcatalog.risk.accept", i.id+" "+d.ID, "success")
	}
	platform.Audit(m.DB, r, "appcatalog.update", i.id+" "+i.manifest.Version+" to "+f.manifest.Version, "queued")
}

func ids(list []appmanifest.Risk) []string {
	out := []string{}
	for _, r := range list {
		out = append(out, r.ID)
	}
	return out
}

func (m *Module) runUpdate(ctx context.Context, x *run) error {
	i := x.i
	stop := func(err error) error {
		i.state, i.next, i.message = "active", nil, err.Error()
		return errors.Join(err, m.save(ctx, i))
	}
	if i.next == nil {
		return stop(errors.New("There is nothing to update to"))
	}
	n := *i.next
	to, err := appmanifest.Parse([]byte(n.Manifest))
	if err != nil {
		return stop(err)
	}
	to = i.options.shared(to)
	if err := m.owns(ctx, i); err != nil {
		return stop(err)
	}
	if x.in.BackupFirst {
		policies := []string{m.policyOf(i)}
		if policies[0] == "" || m.Backup == nil {
			return stop(errors.New("The app has no backup policy to run first"))
		}
		if i.options.Database.Install != "" {
			// Its database is in the shared server's backup, not in its own.
			if s, err := m.databaseServer(ctx, i); err == nil && m.policyOf(s) != "" {
				policies = append(policies, m.policyOf(s))
			}
		}
		fmt.Fprintln(x.out, "Backing the app up first.")
		for _, policy := range policies {
			p, err := m.Backup(ctx, policy)
			if err == nil {
				if err = m.Jobs.Lease(ctx, p.Resource); err == nil {
					err = m.Jobs.RunNow(ctx, p, x.out)
					m.Jobs.Release(ctx, p.Resource)
				}
			}
			if err == nil {
				continue
			}
			return stop(fmt.Errorf("The backup before the update failed, so nothing was changed: %w", err))
		}
	}
	// Another database password has to work before the app uses it, and the
	// old one again when the update goes back.
	repassword := i.options.Database.Install != "" && to.Database != nil && n.Sealed.Values[to.Database.Password] != i.sealed.Values[i.manifest.Database.Password]
	if repassword {
		if err := m.provide(ctx, i, n.Sealed.Values); err != nil {
			return stop(fmt.Errorf("The new database password was not set, so nothing was changed: %w", err))
		}
	}
	if err = m.up(ctx, x, n.Sealed.Rendered); err == nil {
		err = m.healthy(ctx, x)
	}
	if err != nil {
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
		defer cancel()
		fmt.Fprintf(x.out, "The update did not work (%s). Deploying version %s again.\n", err, i.manifest.Version)
		if repassword {
			if e := m.provide(back, i, i.sealed.Values); e != nil {
				fmt.Fprintln(x.out, "The database password before could not be set again:", e)
			}
		}
		if e := m.up(back, x, i.sealed.Rendered); e != nil {
			i.state, i.next, i.message = "failed", nil, "The update failed ("+err.Error()+") and so did going back ("+e.Error()+")"
			i.mark("deploy", "failed", e.Error(), "")
			return errors.Join(err, e, m.save(ctx, i))
		}
		return stop(fmt.Errorf("The update to %s failed and version %s runs again: %w", to.Version, i.manifest.Version, err))
	}
	moved := n.URL != i.url || n.Target != i.target()
	i.manifest, i.raw, i.sealed, i.url, i.next, i.state, i.message = to, n.Manifest, n.Sealed, n.URL, nil, "active", ""
	i.mark("deploy", "done", "Version "+to.Version, "")
	i.mark("health", "done", "Every container runs", "")
	if err := m.save(ctx, i); err != nil {
		return err
	}
	if moved {
		// A new port or address: what points at the old one follows. The
		// client stays the same, so the app need not start again for it.
		if i.sealed.SSO != nil {
			_ = m.signOn(ctx, x)
		}
		for _, k := range []string{"domain", "monitor"} {
			if n := slices.IndexFunc(i.steps, func(s Step) bool { return s.Key == k && s.State == "done" }); n >= 0 {
				if k == "monitor" {
					if err := m.unmake(ctx, x, k); err != nil {
						fmt.Fprintln(x.out, err)
						continue
					}
				}
				i.steps[n].State = "pending"
			}
		}
		m.wire(ctx, x, []string{"domain", "monitor"})
	}
	return m.save(ctx, i)
}

// Remove says what an uninstall takes away besides the containers and the
// route.
type Remove struct {
	// Confirm repeats the app's name when volumes are deleted.
	Confirm string `json:"confirm"`
	Volumes bool   `json:"volumes"`
	Monitor bool   `json:"monitor"`
	Backup  bool   `json:"backup"`
}

func (m *Module) planRemove(ctx context.Context, i *install, in Remove) platform.Review {
	v := platform.Review{Action: "Uninstall App", Runs: "Uninstalls the app now, as an execution you can follow."}
	v.Fact("App", i.manifest.Name+" "+i.manifest.Version)
	v.Fact("Server", i.server)
	v.Fact("Name", i.name)
	if err := m.owns(ctx, i); err != nil && onlyRecord(i, err) && !in.Volumes {
		v.Effect("The app never came up, and another Stack has its name now. Only the app's entry here is removed.")
		return v
	} else if err != nil {
		v.Check("Stack", platform.CheckUnmet, err.Error())
	}
	if i.manifest.Serves != nil {
		if users, err := m.databaseUsers(ctx, i.id); err != nil {
			v.Check("Databases", platform.CheckUnmet, "The apps that use this server could not be read")
		} else if len(users) > 0 {
			v.Check("Databases", platform.CheckUnmet, strings.Join(users, ", ")+" use this server. Uninstall them first")
		}
	}
	v.Change(platform.ReviewChange{Name: i.name, Kind: "Stack", Effect: "remove", Detail: fmt.Sprintf("%d services", len(serviceNames(i))), Where: i.server})
	in2, _ := i.manifest.Preview()
	for _, x := range in2.Volumes {
		c := platform.ReviewChange{Name: i.name + "_" + x, Kind: "Volume", Effect: "skip", Detail: "Kept", Where: i.server}
		if in.Volumes {
			c.Effect, c.Detail = "remove", "Deleted with everything in it"
		}
		v.Change(c)
	}
	for _, s := range i.steps {
		if s.State != "done" {
			continue
		}
		c := platform.ReviewChange{Kind: s.Label, Effect: "remove", Detail: s.Detail}
		switch s.Key {
		case "domain":
			c.Name = i.options.Domain.Host
		case "monitor":
			c.Name = monitorName(i.manifest, i.name)
			if !in.Monitor {
				c.Effect = "skip"
			}
		case "database":
			c.Name, c.Detail = i.options.Database.Name, "Deleted with everything in it"
			if !in.Volumes {
				c.Effect, c.Detail = "skip", "Kept, with its user locked"
			}
		case "sso":
			if i.options.SSO.Provider == "" {
				continue
			}
			c.Name, c.Detail = monitorName(i.manifest, i.name), "Its client stops working"
		case "backup":
			c.Name, c.Detail = policyName(i.name), "Snapshots already taken stay in the repository"
			if !in.Backup {
				c.Effect = "skip"
			}
		default:
			continue
		}
		v.Change(c)
	}
	if in.Volumes {
		v.Effect("The app's data on " + i.server + " is deleted. This cannot be undone.")
		if in.Confirm != i.name {
			v.Check("Confirmation", platform.CheckUnmet, "Type "+i.name+" to delete its volumes")
		}
	} else if len(in2.Volumes) > 0 {
		v.Effect("The app's data stays in its volumes. Installing it again under the same name uses them, with the same secrets.")
	}
	return v
}

func (m *Module) uninstallReview(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok {
		return
	}
	var in Remove
	if platform.Decode(w, r, &in) {
		platform.SendReview(w, m.planRemove(r.Context(), i, in))
	}
}

func (m *Module) uninstall(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok || !idle(w, i) {
		return
	}
	var in Remove
	if !platform.Decode(w, r, &in) {
		return
	}
	if v := m.planRemove(r.Context(), i, in); v.Blocked {
		platform.Error(w, 409, refused(v))
		return
	}
	if in.Volumes && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	if !m.start(w, r, "appcatalog.remove", i.id, i.name, "Uninstall "+i.manifest.Name+" ("+i.name+")", payload{InstallID: i.id, EnvironmentID: i.env, Remove: &in}) {
		return
	}
	outcome := "volumes kept"
	if in.Volumes {
		outcome = "volumes deleted"
	}
	platform.Audit(m.DB, r, "appcatalog.uninstall", i.id+" "+i.name+", "+outcome, "queued")
}

// runRemove can run again after it failed: what is gone is passed over.
func (m *Module) runRemove(ctx context.Context, x *run) error {
	i, in := x.i, x.in.Remove
	if in == nil {
		return errors.New("Invalid uninstall")
	}
	if err := m.owns(ctx, i); err != nil && onlyRecord(i, err) && !in.Volumes {
		i.state, i.next, i.message = "removed", nil, ""
		return m.save(ctx, i)
	} else if err != nil {
		i.message = err.Error()
		return errors.Join(err, m.save(ctx, i))
	}
	i.state, i.next = "removing", nil
	if err := m.save(ctx, i); err != nil {
		return err
	}
	fail := func(err error) error {
		i.state, i.message = "failed", "The uninstall did not finish: "+err.Error()
		return errors.Join(err, m.save(ctx, i))
	}
	// The route goes first, so nobody is sent to an app being taken down.
	if err := m.unmake(ctx, x, "domain"); err != nil {
		return fail(err)
	}
	if _, saved, err := m.Stacks.Saved(ctx, i.env, i.name); err != nil {
		return fail(err)
	} else if saved {
		if err := m.compose(ctx, x, "down"); err != nil {
			return fail(err)
		}
		if err := m.Stacks.Forget(ctx, i.env, i.name, x.user); err != nil {
			return fail(err)
		}
	}
	if err := m.signOff(ctx, x); err != nil {
		return fail(err)
	}
	for key, chosen := range map[string]bool{"monitor": in.Monitor, "backup": in.Backup} {
		if chosen {
			if err := m.unmake(ctx, x, key); err != nil {
				return fail(err)
			}
		}
	}
	if err := m.dropDatabase(ctx, x, in.Volumes); err != nil {
		return fail(err)
	}
	if in.Volumes {
		preview, err := i.manifest.Preview()
		if err != nil {
			return fail(err)
		}
		for _, v := range preview.Volumes {
			name := i.name + "_" + v
			err := m.call(ctx, x.user, "DELETE", "/api/environments/"+i.env+"/volumes/"+url.PathEscape(name), nil, nil)
			var gone *apiError
			if errors.As(err, &gone) && gone.status == 404 {
				continue
			}
			if err != nil {
				return fail(fmt.Errorf("Volume %s: %w", name, err))
			}
			fmt.Fprintln(x.out, "Deleted the volume", name)
		}
		// The secrets opened data that is gone.
		i.sealed = sealed{Values: map[string]string{}, Generated: []string{}}
	}
	i.state, i.message = "removed", ""
	return m.save(ctx, i)
}

// Export is an app as it is installed, without its secrets.
type Export struct {
	App         string            `json:"app"`
	Name        string            `json:"name"`
	Server      string            `json:"server"`
	Version     string            `json:"version"`
	URL         string            `json:"url"`
	Values      map[string]string `json:"values"`
	Secrets     []string          `json:"secrets"`
	Options     Options           `json:"options"`
	Manifest    string            `json:"manifest"`
	InstalledAt time.Time         `json:"installedAt"`
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok {
		return
	}
	e := Export{App: i.source + "/" + i.app, Name: i.name, Server: i.server, Version: i.manifest.Version, URL: i.url, Values: map[string]string{}, Secrets: i.manifest.Secrets(), Options: i.options, Manifest: i.raw, InstalledAt: i.created}
	for k, v := range i.sealed.Values {
		if !slices.Contains(e.Secrets, k) {
			e.Values[k] = v
		}
	}
	platform.Audit(m.DB, r, "appcatalog.export", i.id, "success")
	platform.JSON(w, 200, e)
}

// reveal shows an app's secrets, such as a generated administrator
// password, to an administrator who just signed in.
func (m *Module) reveal(w http.ResponseWriter, r *http.Request) {
	i, ok := m.installed(w, r)
	if !ok || (m.StepUp != nil && !m.StepUp(w, r)) {
		return
	}
	out := map[string]string{}
	for _, n := range i.manifest.Secrets() {
		if v := i.sealed.Values[n]; v != "" {
			out[n] = v
		}
	}
	platform.Audit(m.DB, r, "appcatalog.secrets.reveal", i.id, "success")
	w.Header().Set("Cache-Control", "no-store")
	client := ""
	if i.sealed.SSO != nil {
		client = i.sealed.SSO.ClientSecret
	}
	platform.JSON(w, 200, map[string]any{"values": out, "clientSecret": client})
}
