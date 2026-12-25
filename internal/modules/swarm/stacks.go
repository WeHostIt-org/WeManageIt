package swarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const stackSchema = `
CREATE TABLE IF NOT EXISTS swarm_stacks(swarm_id uuid NOT NULL REFERENCES swarms(id) ON DELETE CASCADE,name text NOT NULL,compose text NOT NULL,
 variables text NOT NULL DEFAULT '',prune boolean NOT NULL DEFAULT false,resolve_image text NOT NULL DEFAULT 'always',last_job text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(swarm_id,name));
`

func (m *Module) registerStacks(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/swarms/{id}/stacks", m.listStacks)
	mux.HandleFunc("POST /api/swarms/{id}/stacks", m.deployStack)
	mux.HandleFunc("GET /api/swarms/{id}/stacks/{stack}", m.stack)
	mux.HandleFunc("DELETE /api/swarms/{id}/stacks/{stack}", m.removeStack)
	mux.HandleFunc("POST /api/swarms/{id}/services/from-container", m.fromContainer)
	if m.Jobs != nil {
		m.Jobs.Handle("swarm.stack.deploy", m.executeStack)
	}
}

var stackName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)

// Stack is a group of services, networks, configs and secrets deployed
// together with docker stack deploy (or WeManageIt's stack deployment).
type Stack struct {
	Name     string `json:"name"`
	Services int    `json:"services"`
	Running  int    `json:"running"`
	Desired  int    `json:"desired"`
	Networks int    `json:"networks"`
	Configs  int    `json:"configs"`
	Secrets  int    `json:"secrets"`
	// Saved is whether WeManageIt keeps the stack's Compose definition, so
	// it can be redeployed from here.
	Saved     bool       `json:"saved"`
	UpdatedBy string     `json:"updatedBy,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	LastJob   string     `json:"lastJob,omitempty"`
}

// StackObject is a network, config or secret of a stack.
type StackObject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

// StackDefinition is a saved stack's Compose definition. Variable values
// are masked.
type StackDefinition struct {
	Compose      string            `json:"compose"`
	Variables    map[string]string `json:"variables"`
	Prune        bool              `json:"prune"`
	ResolveImage string            `json:"resolveImage"`
}

// StackDetail is one stack with what belongs to it.
type StackDetail struct {
	Stack
	ServiceList []Service        `json:"serviceList"`
	Tasks       []Task           `json:"tasks"`
	NetworkList []StackObject    `json:"networkList"`
	ConfigList  []StackObject    `json:"configList"`
	SecretList  []StackObject    `json:"secretList"`
	Definition  *StackDefinition `json:"definition,omitempty"`
}

type savedStack struct {
	name, compose, variables, resolve, by, job string
	prune                                      bool
	at                                         time.Time
}

func (m *Module) savedStacks(ctx context.Context, swarm string) (map[string]savedStack, error) {
	rows, err := m.DB.Query(ctx, `SELECT name,compose,variables,prune,resolve_image,updated_by,updated_at,last_job FROM swarm_stacks WHERE swarm_id=$1`, swarm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]savedStack{}
	for rows.Next() {
		var s savedStack
		if err = rows.Scan(&s.name, &s.compose, &s.variables, &s.prune, &s.resolve, &s.by, &s.at, &s.job); err != nil {
			return nil, err
		}
		out[s.name] = s
	}
	return out, rows.Err()
}

type labelled struct {
	ID     string
	Name   string
	Driver string
	Scope  string
	Labels map[string]string
	Spec   struct {
		Name   string
		Labels map[string]string
	}
}

func (l labelled) stack() string {
	if s := l.Labels[StackLabel]; s != "" {
		return s
	}
	return l.Spec.Labels[StackLabel]
}

func (l labelled) name() string {
	if l.Name != "" {
		return l.Name
	}
	return l.Spec.Name
}

// inventory reads the services, networks, configs and secrets of every
// stack.
func (m *Module) inventory(ctx context.Context, c *Conn) ([]rawService, map[string][]labelled, error) {
	services, err := m.services(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	objects := map[string][]labelled{}
	for _, kind := range []string{"networks", "configs", "secrets"} {
		var list []labelled
		if err := call(ctx, c.Engine, "GET", "/"+kind, nil, &list); err != nil {
			return nil, nil, err
		}
		objects[kind] = list
	}
	return services, objects, nil
}

func (m *Module) listStacks(w http.ResponseWriter, r *http.Request) {
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	services, objects, err := m.inventory(r.Context(), c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	saved, err := m.savedStacks(r.Context(), c.Swarm.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read saved stacks")
		return
	}
	stacks := map[string]*Stack{}
	get := func(name string) *Stack {
		if stacks[name] == nil {
			stacks[name] = &Stack{Name: name}
		}
		return stacks[name]
	}
	for _, s := range services {
		row := s.row()
		if row.Stack == "" {
			continue
		}
		st := get(row.Stack)
		st.Services++
		st.Running += row.Running
		st.Desired += row.Desired
	}
	for kind, list := range objects {
		for _, o := range list {
			if o.stack() == "" {
				continue
			}
			st := get(o.stack())
			switch kind {
			case "networks":
				st.Networks++
			case "configs":
				st.Configs++
			case "secrets":
				st.Secrets++
			}
		}
	}
	for name, s := range saved {
		st := get(name)
		at := s.at
		st.Saved, st.UpdatedBy, st.UpdatedAt, st.LastJob = true, s.by, &at, s.job
	}
	out := []Stack{}
	for _, s := range stacks {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	platform.JSON(w, 200, out)
}

func (m *Module) stack(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("stack")
	if !stackName.MatchString(name) {
		platform.Error(w, 400, "Invalid stack")
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	services, objects, err := m.inventory(r.Context(), c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	saved, err := m.savedStacks(r.Context(), c.Swarm.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read saved stacks")
		return
	}
	d := StackDetail{Stack: Stack{Name: name}, ServiceList: []Service{}, Tasks: []Task{}, NetworkList: []StackObject{}, ConfigList: []StackObject{}, SecretList: []StackObject{}}
	ids := map[string]bool{}
	for _, s := range services {
		row := s.row()
		if row.Stack != name {
			continue
		}
		ids[s.ID] = true
		d.ServiceList = append(d.ServiceList, row)
		d.Services++
		d.Running += row.Running
		d.Desired += row.Desired
	}
	for kind, list := range objects {
		for _, o := range list {
			if o.stack() != name {
				continue
			}
			obj := StackObject{ID: o.ID, Name: o.name()}
			switch kind {
			case "networks":
				obj.Detail = strings.TrimSpace(o.Driver + " · " + o.Scope)
				d.NetworkList, d.Networks = append(d.NetworkList, obj), d.Networks+1
			case "configs":
				d.ConfigList, d.Configs = append(d.ConfigList, obj), d.Configs+1
			case "secrets":
				d.SecretList, d.Secrets = append(d.SecretList, obj), d.Secrets+1
			}
		}
	}
	s, ok := saved[name]
	if !ok && d.Services+d.Networks+d.Configs+d.Secrets == 0 {
		platform.Error(w, 404, "There is no stack named "+name+" in this Swarm")
		return
	}
	if len(ids) > 0 {
		all, err := m.tasks(r.Context(), c, "")
		if err != nil {
			platform.Error(w, engineStatus(err), err.Error())
			return
		}
		for _, t := range all {
			if ids[t.ServiceID] {
				d.Tasks = append(d.Tasks, t)
			}
		}
	}
	if ok {
		at := s.at
		d.Saved, d.UpdatedBy, d.UpdatedAt, d.LastJob = true, s.by, &at, s.job
		if platform.CurrentUser(r).Role == "admin" {
			def := StackDefinition{Compose: s.compose, Variables: map[string]string{}, Prune: s.prune, ResolveImage: s.resolve}
			for k := range m.openVariables(s.variables) {
				def.Variables[k] = containers.Masked
			}
			d.Definition = &def
		}
	}
	platform.JSON(w, 200, d)
}

func (m *Module) openVariables(sealed string) map[string]string {
	out := map[string]string{}
	if sealed == "" || m.Vault == nil {
		return out
	}
	plain, err := m.Vault.Open(sealed)
	if err == nil {
		_ = json.Unmarshal([]byte(plain), &out)
	}
	return out
}

// StackInput deploys a stack from a Compose file with docker stack deploy.
type StackInput struct {
	Name    string `json:"name"`
	Compose string `json:"compose"`
	// Variables are interpolated into the Compose file; masked values keep
	// the saved ones.
	Variables map[string]string `json:"variables"`
	// Prune removes services no longer in the file.
	Prune bool `json:"prune"`
	// ResolveImage is always, changed or never.
	ResolveImage string `json:"resolveImage"`
}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func (in *StackInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if !stackName.MatchString(in.Name) {
		return errors.New("Use a stack name of letters, digits, _ and - (up to 63)")
	}
	if strings.TrimSpace(in.Compose) == "" || len(in.Compose) > 256<<10 {
		return errors.New("Paste a Compose file of up to 256 KiB")
	}
	var doc struct {
		Services map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(in.Compose), &doc); err != nil {
		return fmt.Errorf("The Compose file is not valid YAML: %w", err)
	}
	if len(doc.Services) == 0 {
		return errors.New("The Compose file defines no services")
	}
	switch in.ResolveImage {
	case "":
		in.ResolveImage = "always"
	case "always", "changed", "never":
	default:
		return errors.New("Resolve images is always, changed or never")
	}
	if len(in.Variables) > 200 {
		return errors.New("Use at most 200 variables")
	}
	for k, v := range in.Variables {
		if !variableName.MatchString(k) || len(v) > 32<<10 || strings.ContainsRune(v, 0) {
			return fmt.Errorf("Variable %q is not valid", k)
		}
	}
	return nil
}

type stackExecution struct {
	Swarm string
	StackInput
}

func stackResource(swarm, name string) string { return "swarm:" + swarm + ":stack:" + name }

// deployStack saves the definition and queues docker stack deploy.
func (m *Module) deployStack(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in StackInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	s, err := m.Get(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Swarm not found")
		return
	}
	saved, err := m.savedStacks(ctx, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read saved stacks")
		return
	}
	old := m.openVariables(saved[in.Name].variables)
	for k, v := range in.Variables {
		if v == containers.Masked {
			in.Variables[k] = old[k]
		}
	}
	// Restrictions are checked now, and again when the deployment runs.
	if err = m.restrictions(ctx, s).CheckComposeProject(s.Name, in.Name, []string{in.Compose}, in.Variables); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if in.Variables == nil {
		in.Variables = map[string]string{}
	}
	vars, _ := json.Marshal(in.Variables)
	sealed := ""
	if m.Vault != nil {
		sealed = m.Vault.Seal(string(vars))
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not queue the deployment")
		return
	}
	defer tx.Rollback(ctx)
	j, err := m.Jobs.EnqueueTx(ctx, tx, platform.CurrentUser(r), "swarm.stack.deploy", stackResource(s.ID, in.Name), "Deploy stack "+in.Name+" to "+s.Name, stackExecution{Swarm: s.ID, StackInput: in})
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO swarm_stacks(swarm_id,name,compose,variables,prune,resolve_image,last_job,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now())
 ON CONFLICT(swarm_id,name) DO UPDATE SET compose=EXCLUDED.compose,variables=EXCLUDED.variables,prune=EXCLUDED.prune,resolve_image=EXCLUDED.resolve_image,last_job=EXCLUDED.last_job,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			s.ID, in.Name, in.Compose, sealed, in.Prune, in.ResolveImage, j.ID, platform.CurrentUser(r).Username)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err == nil {
		platform.Audit(m.DB, r, "swarm.stack.deploy", s.ID+"/stack/"+in.Name, "success")
	}
	jobs.Accepted(w, j, err)
}

// executeStack runs docker stack deploy against the Swarm's manager.
func (m *Module) executeStack(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in stackExecution
	if json.Unmarshal(raw, &in) != nil || in.Name == "" {
		return errors.New("Invalid stack deployment")
	}
	c, err := m.Connect(ctx, in.Swarm)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.Security.CheckComposeProject(c.Swarm.Name, in.Name, []string{in.Compose}, in.Variables); err != nil {
		return err
	}
	if err = m.admitStack(ctx, c, in.StackInput, out); err != nil {
		return err
	}
	env, creds, err := m.Environments.Get(ctx, c.Manager.EnvironmentID)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Deploying stack %s to %s through %s.\n", in.Name, c.Swarm.Name, c.Manager.Name)
	dir, err := os.MkdirTemp("", "wmi-stack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "compose.yaml")
	if err = os.WriteFile(file, []byte(in.Compose), 0o600); err != nil {
		return err
	}
	vars := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DOCKER_CONFIG=" + dir, "DOCKER_CLI_HINTS=false"}
	if runtime.GOOS == "windows" {
		for _, key := range []string{"SystemRoot", "ProgramData", "ProgramFiles", "ProgramFiles(x86)"} {
			if value := os.Getenv(key); value != "" {
				vars = append(vars, key+"="+value)
			}
		}
	}
	if m.RegistryConfig != nil {
		config, err := m.RegistryConfig(ctx, env.ID)
		if err != nil {
			return err
		}
		if len(config) > 0 {
			if err = os.WriteFile(filepath.Join(dir, "config.json"), config, 0o600); err != nil {
				return err
			}
			fmt.Fprintln(out, "Using the registry credentials that apply to the manager server.")
		}
	}
	switch {
	case strings.HasPrefix(env.Endpoint, "unix://"):
		vars = append(vars, "DOCKER_HOST="+env.Endpoint)
	case strings.HasPrefix(env.Endpoint, "https://"):
		vars = append(vars, "DOCKER_HOST=tcp://"+strings.TrimPrefix(strings.TrimRight(env.Endpoint, "/"), "https://"))
		if creds != nil {
			for name, value := range map[string]string{"ca.pem": creds.CA, "cert.pem": creds.Certificate, "key.pem": creds.Key} {
				if err = os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
					return err
				}
			}
			vars = append(vars, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+dir)
		}
	case strings.HasPrefix(env.Endpoint, "agent://"):
		if m.Environments.AgentTransport == nil {
			return errors.New("Agent transport unavailable")
		}
		host, stop, err := engineProxy(ctx, m.Environments.AgentTransport, strings.TrimPrefix(env.Endpoint, "agent://"))
		if err != nil {
			return err
		}
		defer stop()
		vars = append(vars, "DOCKER_HOST="+host)
	default:
		return errors.New("Unsupported manager endpoint")
	}
	keys := []string{}
	for k := range in.Variables {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		vars = append(vars, k+"="+in.Variables[k])
	}
	if file, err = m.admitStackImages(ctx, c, in.Name, file, dir, vars, out); err != nil {
		return err
	}
	args := []string{"stack", "deploy", "--compose-file", file, "--with-registry-auth", "--resolve-image", in.ResolveImage}
	if in.Prune {
		args = append(args, "--prune")
	}
	args = append(args, in.Name)
	command := m.Command
	if command == nil {
		command = exec.CommandContext
	}
	cmd := command(ctx, "docker", args...)
	platform.IsolateCommand(cmd)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, vars, out, out
	cmd.WaitDelay = 5 * time.Second
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("The deployment was stopped. Docker may still be updating services; check the stack before retrying")
		}
		return fmt.Errorf("docker stack deploy failed: %w", err)
	}
	if services, err := m.services(ctx, c); err == nil {
		fmt.Fprintln(out, "Services in the stack now:")
		for _, s := range services {
			if row := s.row(); row.Stack == in.Name {
				fmt.Fprintf(out, "  %s  %s  %d/%d running\n", row.Name, row.Image, row.Running, row.Desired)
			}
		}
	}
	return nil
}

// removeStack removes a stack's services, then its networks, configs and
// secrets, as docker stack rm does, and forgets its saved definition.
// Networks still in use while tasks stop are reported, not retried.
func (m *Module) removeStack(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	name := r.PathValue("stack")
	if !stackName.MatchString(name) {
		platform.Error(w, 400, "Invalid stack")
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	ctx := r.Context()
	services, objects, err := m.inventory(ctx, c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	removed, failed := []string{}, []string{}
	remove := func(kind, id, label string) {
		if err := call(ctx, c.Engine, "DELETE", "/"+kind+"/"+url.PathEscape(id), nil, nil); err != nil {
			failed = append(failed, label+": "+err.Error())
			return
		}
		removed = append(removed, label)
	}
	for _, s := range services {
		if row := s.row(); row.Stack == name {
			remove("services", s.ID, "service "+row.Name)
		}
	}
	for _, kind := range []string{"networks", "configs", "secrets"} {
		for _, o := range objects[kind] {
			if o.stack() == name {
				remove(kind, o.ID, strings.TrimSuffix(kind, "s")+" "+o.name())
			}
		}
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM swarm_stacks WHERE swarm_id=$1 AND name=$2`, c.Swarm.ID, name)
	if err == nil && tag.RowsAffected() == 0 && len(removed)+len(failed) == 0 {
		platform.Error(w, 404, "There is no stack named "+name+" in this Swarm")
		return
	}
	outcome := "success"
	if len(failed) > 0 {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "swarm.stack.remove", c.Swarm.ID+"/stack/"+name, outcome)
	platform.JSON(w, 200, map[string][]string{"removed": removed, "failed": failed})
}
