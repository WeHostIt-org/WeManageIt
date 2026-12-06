package imports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/migrate"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// call runs a request against Core's API as user, in-process.
func (m *Module) call(ctx context.Context, user platform.User, method, path string, body, out any) error {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(platform.WithUser(ctx, user), method, "http://core"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		return errors.New(e.Error)
	}
	if out != nil {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}

var (
	lowerName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	buildName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	dockerName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
	valueName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	invalidChar = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// slug turns a name into lowercase letters, digits, hyphens and underscores.
func slug(s string, extra string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if extra != "" {
		s = regexp.MustCompile(`[^a-z0-9_`+regexp.QuoteMeta(extra)+`-]+`).ReplaceAllString(s, "-")
	} else {
		s = invalidChar.ReplaceAllString(s, "-")
	}
	s = strings.Trim(s, "-_.")
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

func short(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

// target is what an item creates in WeManageIt.
type target struct {
	name string
	env  string // environment ID for server-scoped items
}

type planned struct {
	servers []Server
	items   []Item
	targets map[string]target
	envs    map[string]string // source server → environment ID
	// projects holds the Compose projects already on each environment.
	projects map[string]map[string]bool
}

// engine holds what a mapped environment already runs.
type engine struct {
	containers, networks, volumes, projects map[string]bool
	err                                     error
}

func (m *Module) engines(ctx context.Context, user platform.User, ids []string) map[string]*engine {
	out := map[string]*engine{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			e := &engine{containers: map[string]bool{}, networks: map[string]bool{}, volumes: map[string]bool{}, projects: map[string]bool{}}
			var rows []struct {
				Names []string
			}
			var nets []struct{ Name string }
			var vols []struct{ Name string }
			var projects []struct {
				Name string `json:"name"`
			}
			base := "/api/environments/" + id
			for _, err := range []error{m.call(ctx, user, "GET", base+"/containers", nil, &rows), m.call(ctx, user, "GET", base+"/networks", nil, &nets),
				m.call(ctx, user, "GET", base+"/volumes", nil, &vols), m.call(ctx, user, "GET", base+"/compose-projects", nil, &projects)} {
				if err != nil && e.err == nil {
					e.err = err
				}
			}
			for _, r := range rows {
				for _, n := range r.Names {
					e.containers[strings.TrimPrefix(n, "/")] = true
				}
			}
			for _, n := range nets {
				e.networks[n.Name] = true
			}
			for _, v := range vols {
				e.volumes[v.Name] = true
			}
			for _, p := range projects {
				e.projects[p.Name] = true
			}
			mu.Lock()
			out[id] = e
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// existing reads the names WeManageIt already uses, per kind.
func (m *Module) existing(ctx context.Context) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	for kind, query := range map[string]string{
		"git-account": `SELECT name FROM git_accounts`, "registry": `SELECT name FROM registries`, "variable": `SELECT name FROM stack_values`,
		"repository": `SELECT name FROM git_repositories`, "checkout": `SELECT name FROM checkouts`, "stack": `SELECT environment_id::text||'/'||name FROM stacks`,
		"build": `SELECT name FROM builds`, "action": `SELECT name FROM actions`, "procedure": `SELECT name FROM procedures`, "schedule": `SELECT name FROM schedules`,
		"alerter": `SELECT name FROM alerters`, "user": `SELECT lower(username) FROM users`,
	} {
		rows, err := m.DB.Query(ctx, query)
		if err != nil {
			return nil, err
		}
		names := map[string]bool{}
		for rows.Next() {
			var n string
			if err = rows.Scan(&n); err != nil {
				rows.Close()
				return nil, err
			}
			names[n] = true
		}
		rows.Close()
		out[kind] = names
	}
	return out, nil
}

// plan works out each item's target and status against WeManageIt now.
func (m *Module) plan(ctx context.Context, user platform.User, s stored) (planned, error) {
	inv := s.inv
	p := planned{targets: map[string]target{}, envs: map[string]string{}, projects: map[string]map[string]bool{}}
	type env struct{ id, name, kind, endpoint string }
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,endpoint FROM environments ORDER BY name`)
	if err != nil {
		return p, err
	}
	envs := []env{}
	for rows.Next() {
		var e env
		if err = rows.Scan(&e.id, &e.name, &e.kind, &e.endpoint); err != nil {
			rows.Close()
			return p, err
		}
		envs = append(envs, e)
	}
	rows.Close()
	envName := map[string]string{}
	endpoint := map[string]string{}
	var tags map[string][]string
	tags = map[string][]string{}
	for _, e := range envs {
		envName[e.id] = e.name
		endpoint[e.id] = e.endpoint
	}
	if trows, err := m.DB.Query(ctx, `SELECT id::text,tags FROM environments`); err == nil {
		for trows.Next() {
			var id string
			var t []string
			if trows.Scan(&id, &t) == nil {
				tags[id] = t
			}
		}
		trows.Close()
	}
	for _, srv := range inv.Servers {
		id, chosen := s.mapping[srv.Name]
		if !chosen && srv.Kind == "docker" {
			// Map by name until the administrator chooses.
			for _, e := range envs {
				if e.kind == "docker" && strings.EqualFold(e.name, srv.Name) {
					id = e.id
				}
			}
		}
		if envName[id] == "" {
			id = ""
		}
		if id != "" {
			p.envs[srv.Name] = id
		}
		p.servers = append(p.servers, Server{Name: srv.Name, Kind: srv.Kind, Connection: srv.Connection, Tags: append([]string{}, srv.Tags...), EnvironmentID: id, Environment: envName[id]})
	}
	ids := []string{}
	for _, id := range p.envs {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	engines := m.engines(ctx, user, ids)
	for id, e := range engines {
		p.projects[id] = e.projects
	}
	have, err := m.existing(ctx)
	if err != nil {
		return p, err
	}
	saved := m.savedRepositories(ctx)
	var title string
	_ = m.DB.QueryRow(ctx, `SELECT value->>'instanceName' FROM settings WHERE key='general'`).Scan(&title)

	add := func(it Item, t target) {
		if it.Notes == nil {
			it.Notes = []string{}
		}
		if r, ok := s.results[it.Key]; ok {
			r := r
			it.Result = &r
		}
		it.Selected = it.Status == "new" && it.Kind != "user" && it.Kind != "setting"
		p.items = append(p.items, it)
		p.targets[it.Key] = t
	}
	// scoped sets the status of an item on a source server.
	scoped := func(it *Item, server string) (string, *engine) {
		id := p.envs[server]
		if id == "" {
			it.Status = "unmapped"
			it.Detail = "Map " + server + " to an environment to import this"
			return "", nil
		}
		e := engines[id]
		if e != nil && e.err != nil {
			it.Notes = append(it.Notes, "Could not read "+envName[id]+": "+e.err.Error())
		}
		return id, e
	}
	renamed := func(it *Item, original string) {
		if it.Name != original {
			it.Notes = append(it.Notes, fmt.Sprintf("Named %q in WeManageIt (was %q)", it.Name, original))
		}
	}
	status := func(exists bool) string {
		if exists {
			return "exists"
		}
		return "new"
	}

	if inv.Title != "" {
		add(Item{Key: "setting:title", Kind: "setting", Name: "Workspace name", Status: status(inv.Title == title), Detail: inv.Title}, target{name: short(inv.Title)})
	}
	for _, srv := range p.servers {
		it := Item{Key: "environment:" + srv.Name, Kind: "environment", Name: srv.Name, Server: srv.Name}
		switch {
		case srv.Kind != "docker":
			it.Status, it.Detail = "unsupported", srv.Connection+": connect it under Kubernetes or Environments by hand"
		case srv.EnvironmentID == "":
			it.Status, it.Detail = "unmapped", srv.Connection+". Enroll a WeManageIt agent there (Servers → Add server) or connect its Docker engine, then map it"
		default:
			missing := []string{}
			for _, t := range srv.Tags {
				if !slices.Contains(tags[srv.EnvironmentID], t) {
					missing = append(missing, t)
				}
			}
			it.Status = status(len(missing) == 0)
			it.Detail = "Maps to " + srv.Environment
			if len(missing) > 0 {
				it.Detail += "; adds tags " + strings.Join(missing, ", ")
			}
		}
		add(it, target{env: srv.EnvironmentID, name: srv.Environment})
	}
	for _, a := range inv.GitAccounts {
		name := short(a.Name)
		it := Item{Key: "git-account:" + a.Name, Kind: "git-account", Name: name, Status: status(have["git-account"][name]), Detail: a.Domain + " as " + a.Username}
		if a.Token == "" {
			it.Notes = append(it.Notes, "The source did not provide its token; add it under Git repositories → Accounts")
		}
		add(it, target{name: name})
	}
	for _, r := range inv.Registries {
		name := short(r.Name)
		it := Item{Key: "registry:" + r.Name, Kind: "registry", Name: name, Status: status(have["registry"][name]), Detail: r.Address + " as " + r.Username}
		if r.Secret == "" {
			it.Notes = append(it.Notes, "The source did not provide its password; add it under Registries")
		}
		add(it, target{name: name})
	}
	for _, v := range inv.Variables {
		name := v.Name
		if !valueName.MatchString(name) {
			name = regexp.MustCompile(`[^A-Za-z0-9_]`).ReplaceAllString(name, "_")
			if name == "" || (name[0] >= '0' && name[0] <= '9') {
				name = "_" + name
			}
		}
		it := Item{Key: "variable:" + v.Name, Kind: "variable", Name: name, Status: status(have["variable"][name]), Detail: map[bool]string{true: "Secret value", false: "Plain value"}[v.Secret]}
		renamed(&it, v.Name)
		add(it, target{name: name})
	}
	built := map[string]bool{}
	for _, b := range inv.Builds {
		built[b.Repo] = true
	}
	for _, r := range inv.Repositories {
		if !r.Standalone && !built[r.Name] {
			continue // Created with the stack that deploys from it.
		}
		name := short(r.Name)
		it := Item{Key: "repository:" + r.Name, Kind: "repository", Name: name, Status: status(have["repository"][name]), Detail: r.URL + " @ " + r.Branch}
		if r.Account != "" {
			it.Detail += " with " + r.Account
		}
		// A repository already saved with the same remote is used instead
		// of a copy.
		if same, ok := sameRemote(saved, r.URL); ok {
			name, it.Name, it.Status = same.name, same.name, "exists"
			it.Notes = append(it.Notes, "Uses repository "+same.name+", which has the same remote, instead of saving a copy")
		}
		add(it, target{name: name})
		if r.Server != "" {
			name := slug(r.Name, "")
			c := Item{Key: "checkout:" + r.Name, Kind: "checkout", Name: name, Server: r.Server, Detail: "Checks out " + r.Name}
			if id, _ := scoped(&c, r.Server); id != "" {
				if !strings.HasPrefix(endpoint[id], "agent://") {
					c.Status, c.Detail = "unsupported", "Checkouts run on agent-managed servers; "+envName[id]+" is a direct Docker connection"
					add(c, target{name: name, env: id})
					continue
				}
				c.Status = status(have["checkout"][name])
				c.Detail += " on " + envName[id]
				if r.OnClone != "" || r.OnPull != "" {
					c.Detail += " with its clone and pull commands"
				}
			}
			renamed(&c, r.Name)
			add(c, target{name: name, env: p.envs[r.Server]})
		}
	}
	for _, n := range inv.Networks {
		it := Item{Key: "network:" + n.Server + "/" + n.Name, Kind: "network", Name: n.Name, Server: n.Server, Detail: n.Driver}
		if n.Subnet != "" {
			it.Detail += " " + n.Subnet
		}
		if id, e := scoped(&it, n.Server); id != "" {
			it.Status = status(e != nil && e.networks[n.Name])
		}
		add(it, target{name: n.Name, env: p.envs[n.Server]})
	}
	for _, v := range inv.Volumes {
		it := Item{Key: "volume:" + v.Server + "/" + v.Name, Kind: "volume", Name: v.Name, Server: v.Server, Detail: v.Driver + " volume; its data is not copied"}
		if id, e := scoped(&it, v.Server); id != "" {
			it.Status = status(e != nil && e.volumes[v.Name])
			if it.Status == "exists" {
				it.Detail = v.Driver + " volume"
			}
		}
		add(it, target{name: v.Name, env: p.envs[v.Server]})
	}
	for _, st := range inv.Stacks {
		name := slug(st.Project, "")
		if !lowerName.MatchString(name) {
			name = slug(st.Name, "")
		}
		it := Item{Key: "stack:" + st.Server + "/" + st.Name, Kind: "stack", Name: name, Server: st.Server}
		switch {
		case st.Repo != "":
			files := st.Files
			if len(files) == 0 {
				files = []string{st.File}
			}
			it.Detail = "Git Stack of " + strings.Join(files, ", ") + " from repository " + st.Repo
			if r, ok := repoOf(inv, st.Repo); ok {
				if same, ok := sameRemote(saved, r.URL); ok {
					it.Notes = append(it.Notes, "Uses repository "+same.name+", which has the same remote, instead of saving a copy")
				}
			}
		case len(st.HostFiles) > 0:
			it.Detail = "Compose files on the server: " + strings.Join(st.HostFiles, ", ")
		default:
			it.Detail = fmt.Sprintf("Compose definition (%d lines)", strings.Count(st.Compose, "\n")+1)
		}
		if st.EnvFile != "" {
			it.Detail += ", with its environment variables"
		}
		if id, e := scoped(&it, st.Server); id != "" {
			it.Status = status(have["stack"][id+"/"+name])
			if e != nil && e.projects[name] {
				it.Notes = append(it.Notes, "The Compose project already runs on "+envName[id]+"; WeManageIt adopts it without redeploying")
			}
			direct := !strings.HasPrefix(endpoint[id], "agent://") && !strings.HasPrefix(endpoint[id], "unix://")
			switch {
			case len(st.HostFiles) > 0 && direct:
				it.Status, it.Detail = "unsupported", "Host files need an agent-managed server or the local Docker socket"
			case st.Repo != "" && direct:
				// Without the agent it becomes a Git deployment of one file.
				it.Status = status(have["repository"][short(name)])
				it.Detail = st.File + " from repository " + st.Repo + ", deployed from Git; Git Stacks need the agent on " + envName[id]
			}
		}
		renamed(&it, st.Name)
		add(it, target{name: name, env: p.envs[st.Server]})
	}
	for _, b := range inv.Builds {
		name := slug(b.Name, ".")
		it := Item{Key: "build:" + b.Name, Kind: "build", Name: name, Server: b.Server, Detail: "Builds " + b.Image}
		switch {
		case b.Repo != "":
			it.Detail += " from repository " + b.Repo
		case b.DockerfileContent != "":
			it.Detail += " from its Dockerfile"
		default:
			it.Detail += " from files on its server"
		}
		if b.Server == "" {
			it.Status, it.Detail = "unmapped", "Its builder is not a server; create the build by hand"
		} else if id, _ := scoped(&it, b.Server); id != "" {
			it.Status = status(have["build"][name])
		}
		renamed(&it, b.Name)
		add(it, target{name: name, env: p.envs[b.Server]})
	}
	for _, c := range inv.Containers {
		name := c.Name
		if !dockerName.MatchString(name) {
			name = slug(name, ".")
		}
		it := Item{Key: "container:" + c.Server + "/" + c.Name, Kind: "container", Name: name, Server: c.Server}
		if c.Build != "" {
			it.Detail = "Image from build " + c.Build
		} else {
			it.Detail = c.Image
		}
		if c.Running {
			it.Detail += "; running at the source"
		}
		if len(c.Args) > 0 {
			it.Detail += "; options " + strings.Join(c.Args, " ")
		}
		if id, e := scoped(&it, c.Server); id != "" {
			it.Status = status(e != nil && e.containers[name])
			if it.Status == "exists" {
				it.Detail = "Already on " + envName[id]
			}
		}
		renamed(&it, c.Name)
		add(it, target{name: name, env: p.envs[c.Server]})
	}
	for _, a := range inv.Actions {
		name := short(a.Name)
		add(Item{Key: "action:" + a.Name, Kind: "action", Name: name, Status: status(have["action"][name]), Detail: fmt.Sprintf("TypeScript, %d lines", strings.Count(a.Script, "\n")+1),
			Notes: []string{"Komodo Actions call Komodo's API; review the script before running it"}}, target{name: name})
	}
	for _, pr := range inv.Procedures {
		name := short(pr.Name)
		steps := 0
		for _, st := range pr.Stages {
			steps += len(st.Steps)
		}
		it := Item{Key: "procedure:" + pr.Name, Kind: "procedure", Name: name, Detail: fmt.Sprintf("%d stage(s), %d step(s)", len(pr.Stages), steps), Notes: append([]string{}, pr.Notes...)}
		if pr.Schedule != nil {
			it.Detail += "; scheduled " + pr.Schedule.Expression + " " + pr.Schedule.Timezone
		}
		if steps == 0 {
			it.Status = "unsupported"
			it.Detail = "None of its steps have a WeManageIt equivalent"
		} else {
			it.Status = status(have["procedure"][name])
		}
		add(it, target{name: name})
	}
	for _, a := range inv.Alerters {
		name := short(a.Name)
		it := Item{Key: "alerter:" + a.Name, Kind: "alerter", Name: name, Status: status(have["alerter"][name]), Detail: a.Kind}
		if len(a.Types) > 0 {
			it.Detail += " for " + strings.Join(a.Types, ", ")
		}
		if !a.Enabled {
			it.Detail += "; disabled"
		}
		add(it, target{name: name})
	}
	for _, u := range inv.Users {
		role := "operator"
		if u.Admin {
			role = "admin"
		}
		it := Item{Key: "user:" + u.Username, Kind: "user", Name: u.Username, Status: status(have["user"][strings.ToLower(u.Username)]), Detail: role + "; created disabled, without a password",
			Notes: []string{"Set a password or link single sign-on, then enable the account under Security → Users"}}
		if len(strings.TrimSpace(u.Username)) < 3 {
			it.Status, it.Detail = "unsupported", "WeManageIt usernames need at least 3 characters"
		}
		add(it, target{name: role})
	}
	return p, nil
}

// savedRepository is a repository WeManageIt already has, for imports to
// reuse rather than save a copy of the same remote.
type savedRepository struct{ id, name, url, branch string }

// savedRepositories lists the saved repositories that are sources only
// (not themselves deployments), by name.
func (m *Module) savedRepositories(ctx context.Context) []savedRepository {
	out := []savedRepository{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,branch FROM git_repositories WHERE environment_id IS NULL ORDER BY name`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r savedRepository
		if rows.Scan(&r.id, &r.name, &r.url, &r.branch) == nil {
			out = append(out, r)
		}
	}
	return out
}

// sameRemote finds the saved repository with the same remote as url
// (gitmodule.SameRemote: scheme, .git, trailing slash, host case and SSH
// or HTTPS forms aside).
func sameRemote(saved []savedRepository, url string) (savedRepository, bool) {
	for _, r := range saved {
		if gitmodule.SameRemote(r.url, url) {
			return r, true
		}
	}
	return savedRepository{}, false
}

// repoOf finds a repository of the import by name.
func repoOf(inv migrate.Inventory, name string) (migrate.Repo, bool) {
	for _, r := range inv.Repositories {
		if r.Name == name {
			return r, true
		}
	}
	return migrate.Repo{}, false
}
