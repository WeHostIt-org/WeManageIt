package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strconv"
	"strings"

	"wemanageit/internal/migrate"
	"wemanageit/internal/modules/backups"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// order creates dependencies first.
var order = []string{"setting", "environment", "git-account", "registry", "variable", "repository", "checkout", "network", "volume", "stack", "build", "container", "action", "procedure", "alerter", "user"}

// applying is the state of one apply run.
type applying struct {
	m      *Module
	ctx    context.Context
	user   platform.User
	inv    migrate.Inventory
	plan   planned
	deploy bool
	out    io.Writer
	// selected and created track keys so references can resolve.
	selected map[string]bool
}

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in run
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid saved import")
	}
	var user platform.User
	if err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1`, jobs.ExecutionID(ctx)).Scan(&user.ID, &user.Username, &user.Role); err != nil {
		return errors.New("The importing administrator is no longer available")
	}
	s, err := m.stored(ctx, in.ImportID)
	if err != nil {
		return errors.New("The import was deleted")
	}
	p, err := m.plan(ctx, user, s)
	if err != nil {
		return err
	}
	a := &applying{m: m, ctx: ctx, user: user, inv: s.inv, plan: p, deploy: in.Deploy, out: out, selected: map[string]bool{}}
	for _, k := range in.Items {
		a.selected[k] = true
	}
	results := map[string]Result{}
	created, skipped, failed := 0, 0, 0
	for _, kind := range order {
		for _, it := range p.items {
			if it.Kind != kind || !a.selected[it.Key] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if it.Status != "new" {
				reason := map[string]string{"exists": "already in WeManageIt", "unmapped": "its server is not mapped", "unsupported": "not supported"}[it.Status]
				results[it.Key] = Result{Status: "skipped", Message: reason}
				fmt.Fprintf(out, "– Skipped %s %s: %s.\n", it.Kind, it.Name, reason)
				skipped++
				continue
			}
			id, notes, err := a.apply(it)
			if err != nil {
				results[it.Key] = Result{Status: "failed", Message: err.Error()}
				fmt.Fprintf(out, "✗ %s %s: %s\n", it.Kind, it.Name, err)
				failed++
				continue
			}
			message := strings.Join(notes, " ")
			results[it.Key] = Result{Status: "created", Message: message, ID: id}
			fmt.Fprintf(out, "✓ Imported %s %s.", it.Kind, it.Name)
			if message != "" {
				fmt.Fprintf(out, " %s", message)
			}
			fmt.Fprintln(out)
			created++
		}
	}
	merged := s.results
	if merged == nil {
		merged = map[string]Result{}
	}
	for k, r := range results {
		merged[k] = r
	}
	b, _ := json.Marshal(merged)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE imports SET results=$2,applied_at=now() WHERE id=$1`, in.ImportID, b)
	fmt.Fprintf(out, "\nImported %d item(s), skipped %d, failed %d.\n", created, skipped, failed)
	if failed > 0 {
		return fmt.Errorf("%d item(s) could not be imported; the rest were", failed)
	}
	return nil
}

func (a *applying) call(method, path string, body, out any) error {
	return a.m.call(a.ctx, a.user, method, path, body, out)
}

// id finds a WeManageIt resource by name.
func (a *applying) id(table, name string) string {
	var id string
	_ = a.m.DB.QueryRow(a.ctx, `SELECT id::text FROM `+table+` WHERE name=$1`, name).Scan(&id)
	return id
}

func (a *applying) stackID(env, name string) string {
	var id string
	_ = a.m.DB.QueryRow(a.ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, env, name).Scan(&id)
	return id
}

// details saves a created resource's description and tags.
func (a *applying) details(kind, id string, meta migrate.Meta) []string {
	if meta.Description == "" && len(meta.Tags) == 0 {
		return nil
	}
	tags := []string{}
	for _, t := range meta.Tags {
		if t = strings.TrimSpace(t); t != "" && len(t) <= 40 && len(tags) < 20 {
			tags = append(tags, t)
		}
	}
	desc := meta.Description
	if len([]rune(desc)) > 500 {
		desc = string([]rune(desc)[:500])
	}
	if err := a.call("PUT", "/api/resources/"+kind+"/"+id, map[string]any{"description": desc, "tags": tags, "links": []any{}}, nil); err != nil {
		return []string{"Its tags and description were not saved: " + err.Error() + "."}
	}
	return nil
}

func (a *applying) repo(name string) (migrate.Repo, bool) {
	for _, r := range a.inv.Repositories {
		if r.Name == name {
			return r, true
		}
	}
	return migrate.Repo{}, false
}

// stackFor finds a source stack by name, preferring one on server.
func (a *applying) stackFor(name string) (migrate.InvStack, bool) {
	for _, s := range a.inv.Stacks {
		if s.Name == name {
			return s, true
		}
	}
	return migrate.InvStack{}, false
}

func (a *applying) accountID(name string) string {
	if name == "" {
		return ""
	}
	t, ok := a.plan.targets["git-account:"+name]
	if !ok {
		return ""
	}
	return a.id("git_accounts", t.name)
}

func (a *applying) apply(it Item) (string, []string, error) {
	t := a.plan.targets[it.Key]
	source := strings.TrimPrefix(it.Key, it.Kind+":")
	inv := a.inv
	var created struct {
		ID string `json:"id"`
	}
	switch it.Kind {
	case "setting":
		var s map[string]any
		if err := a.call("GET", "/api/settings", nil, &s); err != nil {
			return "", nil, err
		}
		s["instanceName"] = t.name
		return "", nil, a.call("PUT", "/api/settings", s, nil)

	case "environment":
		for _, srv := range inv.Servers {
			if srv.Name != source {
				continue
			}
			var page struct {
				Items []struct {
					ID          string            `json:"id"`
					Description string            `json:"description"`
					Tags        []string          `json:"tags"`
					Links       []json.RawMessage `json:"links"`
				} `json:"items"`
			}
			if err := a.call("GET", "/api/resources?kind=environment&limit=500", nil, &page); err != nil {
				return "", nil, err
			}
			for _, e := range page.Items {
				if e.ID != t.env {
					continue
				}
				tags := append([]string{}, e.Tags...)
				for _, tag := range srv.Tags {
					if !contains(tags, tag) && len(tags) < 20 && len(tag) <= 40 {
						tags = append(tags, tag)
					}
				}
				if e.Links == nil {
					e.Links = []json.RawMessage{}
				}
				return t.env, nil, a.call("PUT", "/api/resources/environment/"+t.env, map[string]any{"description": e.Description, "tags": tags, "links": e.Links}, nil)
			}
		}
		return "", nil, errors.New("environment not found")

	case "git-account":
		for _, g := range inv.GitAccounts {
			if g.Name == source {
				err := a.call("POST", "/api/git/accounts", map[string]any{"name": t.name, "address": "https://" + g.Domain, "username": g.Username, "token": g.Token}, &created)
				var notes []string
				if g.Token == "" {
					notes = append(notes, "Add its access token under Git repositories → Accounts.")
				}
				return created.ID, notes, err
			}
		}

	case "registry":
		for _, r := range inv.Registries {
			if r.Name == source {
				body := map[string]any{"name": t.name, "provider": r.Provider, "address": r.Address, "username": r.Username}
				var notes []string
				if r.Secret != "" {
					body["secret"] = r.Secret
				} else {
					notes = append(notes, "Add its password or token under Registries.")
				}
				err := a.call("POST", "/api/registries", body, &created)
				return created.ID, notes, err
			}
		}

	case "variable":
		for _, v := range inv.Variables {
			if v.Name == source {
				return "", nil, a.call("PUT", "/api/shared-values/"+url.PathEscape(t.name), map[string]any{"value": v.Value, "secret": v.Secret, "version": 0}, nil)
			}
		}

	case "repository":
		r, ok := a.repo(source)
		if !ok {
			break
		}
		body := map[string]any{"name": t.name, "url": r.URL, "provider": r.Provider, "branch": r.Branch, "commit": r.Commit}
		var notes []string
		if id := a.accountID(r.Account); id != "" {
			body["accountId"] = id
		} else if r.Account != "" {
			notes = append(notes, "Its Git account "+r.Account+" was not imported; choose an account if the repository is private.")
		}
		if err := a.call("POST", "/api/git/repositories", body, &created); err != nil {
			return "", nil, err
		}
		return created.ID, append(notes, a.details("repository", created.ID, r.Meta)...), nil

	case "checkout":
		r, ok := a.repo(source)
		if !ok {
			break
		}
		repoID := a.id("git_repositories", a.plan.targets["repository:"+r.Name].name)
		if repoID == "" {
			return "", nil, errors.New("its repository " + r.Name + " was not imported")
		}
		if err := a.call("POST", "/api/checkouts", map[string]any{"name": t.name, "repositoryId": repoID, "environmentId": t.env, "onClone": r.OnClone, "onPull": r.OnPull, "command": "", "env": map[string]string{}}, &created); err != nil {
			return "", nil, err
		}
		return created.ID, a.details("checkout", created.ID, migrate.Meta{Tags: r.Tags}), nil

	case "network":
		for _, n := range inv.Networks {
			if n.Server+"/"+n.Name != source {
				continue
			}
			subnets := []map[string]string{}
			if n.Subnet != "" {
				subnets = append(subnets, map[string]string{"subnet": n.Subnet, "gateway": n.Gateway})
			}
			driver := n.Driver
			if driver == "" {
				driver = "bridge"
			}
			return n.Name, nil, a.call("POST", "/api/environments/"+t.env+"/networks", map[string]any{"name": n.Name, "driver": driver, "internal": n.Internal, "attachable": n.Attachable, "ipv6": n.IPv6, "subnets": subnets, "options": orEmpty(n.Options), "labels": orEmpty(n.Labels)}, nil)
		}

	case "volume":
		for _, v := range inv.Volumes {
			if v.Server+"/"+v.Name != source {
				continue
			}
			driver := v.Driver
			if driver == "" {
				driver = "local"
			}
			return v.Name, []string{"Copy its data from the old host if it held any."}, a.call("POST", "/api/environments/"+t.env+"/volumes", map[string]any{"name": v.Name, "driver": driver, "options": orEmpty(v.Options), "labels": orEmpty(v.Labels)}, nil)
		}

	case "stack":
		for _, st := range inv.Stacks {
			if st.Server+"/"+st.Name != source {
				continue
			}
			return a.stack(st, t)
		}

	case "build":
		for _, b := range inv.Builds {
			if b.Name != source {
				continue
			}
			body := map[string]any{"name": t.name, "environmentId": t.env, "context": b.Context, "dockerfile": b.Dockerfile, "image": strings.ToLower(b.Image), "tags": b.Tags,
				"push": b.Push, "args": orEmpty(b.Args), "labels": orEmpty(b.Labels), "preBuild": b.PreBuild, "builder": map[bool]string{true: "buildx", false: "docker"}[b.Buildx], "flags": []string{}, "secrets": map[string]string{}}
			switch {
			case b.Repo != "":
				r, _ := a.repo(b.Repo)
				id := a.id("git_repositories", a.plan.targets["repository:"+b.Repo].name)
				if id == "" {
					return "", nil, errors.New("its repository " + b.Repo + " was not imported")
				}
				body["source"], body["repositoryId"], body["branch"], body["commit"] = "git", id, r.Branch, r.Commit
			case b.DockerfileContent != "":
				body["source"], body["dockerfileContent"] = "inline", b.DockerfileContent
			default:
				body["source"] = "host"
			}
			if err := a.call("POST", "/api/builds", body, &created); err != nil {
				return "", nil, err
			}
			notes := a.details("build", created.ID, b.Meta)
			if b.Push {
				notes = append(notes, "It pushes to "+b.Image+"; make sure a registry with its credentials exists.")
			}
			return created.ID, notes, nil
		}

	case "container":
		for _, c := range inv.Containers {
			if c.Server+"/"+c.Name != source {
				continue
			}
			in := containers.CreateInput{Name: t.name, Image: c.Image, Restart: c.Restart, Network: c.Network, Env: c.Env, Command: c.Command, Labels: c.Labels, Args: c.Args, Start: a.deploy && c.Running}
			if in.Restart == "" {
				in.Restart = "no"
			}
			for _, p := range c.Ports {
				in.Ports = append(in.Ports, containers.Port(p))
			}
			for _, mnt := range c.Mounts {
				in.Mounts = append(in.Mounts, containers.Mount(mnt))
			}
			if c.Build != "" {
				id := a.id("builds", a.plan.targets["build:"+c.Build].name)
				if id == "" {
					return "", nil, errors.New("its image comes from the build " + c.Build + ", which was not imported")
				}
				in.Build = id
			} else {
				in.Pull = true
			}
			id, err := a.m.CreateContainer(a.ctx, t.env, in, a.out)
			if err != nil {
				return id, nil, err
			}
			if in.Start {
				return id, []string{"Started."}, nil
			}
			return id, nil, nil
		}

	case "action":
		for _, act := range inv.Actions {
			if act.Name != source {
				continue
			}
			args := act.Arguments
			if args == nil {
				args = map[string]any{}
			}
			if err := a.call("POST", "/api/actions", map[string]any{"name": t.name, "script": act.Script, "description": act.Description, "arguments": args}, &created); err != nil {
				return "", nil, err
			}
			return created.ID, append([]string{"Review its script before running it."}, a.details("action", created.ID, migrate.Meta{Tags: act.Tags})...), nil
		}

	case "procedure":
		for _, pr := range inv.Procedures {
			if pr.Name == source {
				return a.procedure(pr, t)
			}
		}

	case "alerter":
		for _, al := range inv.Alerters {
			if al.Name == source {
				return a.alerter(al, t)
			}
		}

	case "user":
		if a.m.CreateUser == nil {
			return "", nil, errors.New("accounts cannot be imported here")
		}
		id, err := a.m.CreateUser(a.ctx, a.user, source, t.name)
		return id, []string{"Set a password or link single sign-on, then enable it."}, err
	}
	return "", nil, errors.New("not found in the import")
}

func (a *applying) stack(st migrate.InvStack, t target) (string, []string, error) {
	running := a.plan.projects[t.env][t.name]
	var notes []string
	config := map[string]any{"source": "editor", "files": []any{}, "hostFiles": []string{}, "envFile": st.EnvFile, "bindings": map[string]string{}, "arguments": map[string][]string{}, "ignoredServices": []string{}}
	definition := st.Compose
	switch {
	case st.Repo != "" && !a.projectDirectories(t.env):
		return a.repositoryDeployment(st, t, running)
	case st.Repo != "":
		r, ok := a.repo(st.Repo)
		if !ok {
			return "", nil, errors.New("its repository is missing from the import")
		}
		repoID, branch, commit, repoNotes, err := a.sourceRepository(r)
		if err != nil {
			return "", nil, err
		}
		notes = append(notes, repoNotes...)
		files := st.Files
		if len(files) == 0 {
			files = []string{path.Base(st.File)}
			st.RunDirectory = strings.Trim(path.Dir(st.File), ".")
		}
		envFiles := []map[string]any{}
		for _, f := range st.AdditionalEnvFiles {
			envFiles = append(envFiles, map[string]any{"path": f.Path, "track": f.Track})
		}
		config["source"], definition = "git", ""
		config["git"] = map[string]any{"repositoryId": repoID, "branch": branch, "commit": commit, "runDirectory": st.RunDirectory, "filePaths": files, "reclone": st.Reclone}
		config["envFilePath"], config["additionalEnvFiles"] = st.EnvFilePath, envFiles
		config["webhook"] = map[string]any{"enabled": st.Webhook, "auth": "", "forceDeploy": st.ForceDeploy}
		notes = append(notes, "Created as a Git Stack of "+strings.Join(files, ", ")+" in "+orRoot(st.RunDirectory)+".")
	case len(st.HostFiles) > 0:
		config["source"], config["hostFiles"] = "host", st.HostFiles
	}
	build := config["source"] != "editor"
	args := []string{}
	for _, arg := range st.ExtraArgs {
		if stacks.AllowedArgument("deploy", arg, build) {
			args = append(args, arg)
		} else {
			notes = append(notes, "Its Compose argument "+arg+" is not supported and was not imported.")
		}
	}
	if len(args) > 0 {
		config["arguments"] = map[string][]string{"deploy": args}
	}
	if len(st.IgnoredServices) > 0 {
		config["ignoredServices"] = st.IgnoredServices
	}
	links := []map[string]string{}
	for _, l := range st.Links {
		if u, err := url.Parse(l); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			links = append(links, map[string]string{"label": "", "url": l})
		} else {
			notes = append(notes, "Its link "+l+" is not an http or https address and was not imported.")
		}
	}
	config["links"] = links
	config["prePull"], config["destroyBeforeDeploy"] = st.PrePull, st.Destroy
	config["preBuild"] = st.PreBuild && build
	var created struct {
		ID string `json:"id"`
	}
	if err := a.call("POST", "/api/stacks", map[string]any{"name": t.name, "environmentId": t.env, "definition": definition, "configuration": config, "import": running, "version": 0}, &created); err != nil {
		return "", nil, err
	}
	if running {
		notes = append(notes, "Adopted the running Compose project.")
	}
	if st.AutoUpdate {
		policy := map[string]any{"kind": "stack", "target": created.ID, "excluded": st.SkipServices, "fullStack": st.FullStack}
		if err := a.call("PUT", "/api/image-updates/policies", policy, nil); err != nil {
			notes = append(notes, "Automatic image updates were not turned on: "+err.Error()+".")
		} else {
			notes = append(notes, "Automatic image updates turned on.")
		}
	}
	notes = append(notes, a.details("stack", created.ID, st.Meta)...)
	if a.deploy && st.Running && !running {
		if err := a.call("POST", "/api/stacks/"+created.ID+"/deploy", map[string]any{}, nil); err != nil {
			notes = append(notes, "Deploying did not start: "+err.Error()+".")
		} else {
			notes = append(notes, "Deploy queued.")
		}
	}
	return created.ID, notes, nil
}

// projectDirectories reports whether a Server can hold Git Stacks' project
// directories: an agent, or Core's local engine.
func (a *applying) projectDirectories(env string) bool {
	var endpoint string
	_ = a.m.DB.QueryRow(a.ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, env).Scan(&endpoint)
	return strings.HasPrefix(endpoint, "agent://") || strings.HasPrefix(endpoint, "unix://")
}

// repositoryDeployment imports a repository stack on a Server reached over
// a Docker connection, which cannot hold a Git Stack, as a Git repository
// deploying its first Compose file.
func (a *applying) repositoryDeployment(st migrate.InvStack, t target, running bool) (string, []string, error) {
	r, ok := a.repo(st.Repo)
	if !ok {
		return "", nil, errors.New("its repository is missing from the import")
	}
	body := map[string]any{"name": t.name, "url": r.URL, "provider": r.Provider, "branch": r.Branch, "commit": r.Commit, "composePath": st.File, "environmentId": t.env, "project": t.name}
	if id := a.accountID(r.Account); id != "" {
		body["accountId"] = id
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := a.call("POST", "/api/git/repositories", body, &created); err != nil {
		return "", nil, err
	}
	notes := []string{"Created as a Git deployment of " + st.File + ": Git Stacks need a Server running the agent. Connect the Server with the agent, then convert the repository to a Git Stack for its other settings."}
	if len(st.Files) > 1 {
		notes = append(notes, "Only its first Compose file, "+st.File+", is deployed.")
	}
	if st.EnvFile != "" {
		notes = append(notes, "Its environment variables were not imported: Git deployments read .env from the repository, or use shared values.")
	}
	notes = append(notes, a.details("repository", created.ID, st.Meta)...)
	if a.deploy && st.Running && !running {
		if err := a.call("POST", "/api/git/repositories/"+created.ID+"/deploy", map[string]any{}, nil); err != nil {
			notes = append(notes, "Deploying did not start: "+err.Error()+".")
		} else {
			notes = append(notes, "Deploy queued.")
		}
	}
	return created.ID, notes, nil
}

func orRoot(dir string) string {
	if dir == "" {
		return "the repository's root"
	}
	return dir
}

// sourceRepository finds or creates the saved repository a Git Stack
// deploys from, and the branch and pin the Stack sets itself ("" for the
// repository's own). One already saved with the same address, branch and
// pin is reused as it is; one with the same remote (written another way,
// or on another branch) is reused with the Stack following its own branch
// and pin, rather than saving a copy.
func (a *applying) sourceRepository(r migrate.Repo) (string, string, string, []string, error) {
	var id string
	if a.m.DB.QueryRow(a.ctx, `SELECT id::text FROM git_repositories WHERE url=$1 AND branch=$2 AND commit_pin=$3 AND environment_id IS NULL ORDER BY name LIMIT 1`, r.URL, r.Branch, r.Commit).Scan(&id) == nil {
		return id, "", "", nil, nil
	}
	if same, ok := sameRemote(a.m.savedRepositories(a.ctx), r.URL); ok {
		branch := r.Branch
		if branch == same.branch {
			branch = ""
		}
		return same.id, branch, r.Commit, []string{"Uses repository " + same.name + ", which has the same remote, instead of saving a copy."}, nil
	}
	body := map[string]any{"name": short(r.Name), "url": r.URL, "provider": r.Provider, "branch": r.Branch, "commit": r.Commit}
	var notes []string
	if account := a.accountID(r.Account); account != "" {
		body["accountId"] = account
	} else if r.Account != "" {
		notes = append(notes, "Its Git account "+r.Account+" was not imported; choose an account for repository "+short(r.Name)+" if it is private.")
	}
	var created struct {
		ID string `json:"id"`
	}
	err := a.call("POST", "/api/git/repositories", body, &created)
	for i := 2; err != nil && i <= 5; i++ {
		body["name"] = short(r.Name) + "-" + strconv.Itoa(i)
		err = a.call("POST", "/api/git/repositories", body, &created)
	}
	if err != nil {
		return "", "", "", nil, err
	}
	return created.ID, "", "", append(notes, "Its repository was saved as "+body["name"].(string)+"."), nil
}

// stepTarget resolves a source resource named in a Procedure step.
func (a *applying) stepTarget(action, name string) (string, string, error) {
	switch {
	case strings.HasPrefix(action, "compose."):
		st, ok := a.stackFor(name)
		if !ok {
			return "", "", errors.New("stack " + name + " is not in the import")
		}
		t := a.plan.targets["stack:"+st.Server+"/"+st.Name]
		id := a.stackID(t.env, t.name)
		// A repository stack on a Docker connection is a Git deployment.
		if id == "" && st.Repo != "" {
			if action != "compose.deploy" {
				return "", "", errors.New("stack " + name + " deploys from Git, which has no " + action)
			}
			if id = a.id("git_repositories", t.name); id != "" {
				return "git.deploy", id, nil
			}
		}
		if id == "" {
			return "", "", errors.New("stack " + name + " was not imported")
		}
		return action, id, nil
	case action == "build.run":
		id := a.id("builds", a.plan.targets["build:"+name].name)
		if id == "" {
			return "", "", errors.New("build " + name + " was not imported")
		}
		return action, id, nil
	case action == "checkout.pull":
		id := a.id("checkouts", a.plan.targets["checkout:"+name].name)
		if id == "" {
			return "", "", errors.New("repo " + name + " has no imported checkout")
		}
		return action, id, nil
	}
	return "", "", errors.New("unsupported step " + action)
}

func (a *applying) procedure(pr migrate.Procedure, t target) (string, []string, error) {
	notes := []string{}
	stages := []map[string]any{}
	for _, st := range pr.Stages {
		steps := []map[string]any{}
		for _, step := range st.Steps {
			if step.Action == "database.backup" {
				steps = append(steps, map[string]any{"action": step.Action, "targets": []string{backups.TargetID}, "tags": []string{}})
				continue
			}
			// Steps on the same action and kind merge their targets.
			for _, name := range step.Targets {
				action, id, err := a.stepTarget(step.Action, name)
				if err != nil {
					notes = append(notes, st.Name+": "+err.Error()+"; the step was left out.")
					continue
				}
				merged := false
				for _, s := range steps {
					if s["action"] == action {
						s["targets"] = append(s["targets"].([]string), id)
						merged = true
					}
				}
				if !merged {
					steps = append(steps, map[string]any{"action": action, "targets": []string{id}, "tags": []string{}})
				}
			}
		}
		if len(steps) > 0 {
			stages = append(stages, map[string]any{"name": st.Name, "steps": steps})
		}
	}
	if len(stages) == 0 {
		return "", notes, errors.New("none of its steps' targets were imported: " + strings.Join(notes, " "))
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := a.call("POST", "/api/procedures", map[string]any{"name": t.name, "description": pr.Description, "stages": stages, "webhook": false}, &created); err != nil {
		return "", notes, err
	}
	notes = append(notes, pr.Notes...)
	if pr.Schedule != nil {
		name := t.name
		if a.id("schedules", name) != "" {
			name = short(name + " (imported)")
		}
		err := a.call("POST", "/api/schedules", map[string]any{"name": name, "procedureId": created.ID, "expression": pr.Schedule.Expression, "timezone": pr.Schedule.Timezone, "missedPolicy": "skip", "enabled": pr.Schedule.Enabled}, nil)
		if err != nil {
			notes = append(notes, "Its schedule was not created: "+err.Error()+".")
		} else {
			notes = append(notes, "Scheduled "+pr.Schedule.Expression+" ("+pr.Schedule.Timezone+").")
		}
	}
	notes = append(notes, a.details("procedure", created.ID, pr.Meta)...)
	return created.ID, notes, nil
}

func (a *applying) alerter(al migrate.Alerter, t target) (string, []string, error) {
	notes := []string{}
	refs := func(list []migrate.Ref) []map[string]string {
		out := []map[string]string{}
		for _, r := range list {
			switch r.Kind {
			case "server":
				if env := a.plan.envs[r.Name]; env != "" {
					out = append(out, map[string]string{"kind": "environment", "id": env, "name": r.Name})
					continue
				}
			case "stack":
				if st, ok := a.stackFor(r.Name); ok && st.Repo == "" {
					tg := a.plan.targets["stack:"+st.Server+"/"+st.Name]
					if id := a.stackID(tg.env, tg.name); id != "" {
						out = append(out, map[string]string{"kind": "stack", "id": id, "name": r.Name})
						continue
					}
				}
			case "container":
				for _, c := range a.inv.Containers {
					if c.Name == r.Name {
						if env := a.plan.envs[c.Server]; env != "" {
							out = append(out, map[string]string{"kind": "container", "id": env + "/" + a.plan.targets["container:"+c.Server+"/"+c.Name].name, "name": r.Name})
						}
					}
				}
				if len(out) > 0 && out[len(out)-1]["name"] == r.Name {
					continue
				}
			}
			notes = append(notes, r.Kind+" "+r.Name+" could not be matched and was left out of its rules.")
		}
		return out
	}
	body := map[string]any{"name": t.name, "kind": al.Kind, "enabled": al.Enabled, "destination": map[string]any{"url": al.URL}, "types": al.Types,
		"minLevel": "info", "allow": refs(al.Allow), "block": refs(al.Block), "sendResolved": true}
	var created struct {
		ID string `json:"id"`
	}
	if err := a.call("POST", "/api/alerters", body, &created); err != nil {
		return "", notes, err
	}
	return created.ID, append(notes, "Send a test from Alerts to check it."), nil
}

func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
