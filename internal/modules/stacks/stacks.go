package stacks

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Environments *environments.Module
	Jobs         *jobs.Module
	// RegistryConfig returns a Docker config.json with registry credentials for an environment.
	RegistryConfig func(ctx context.Context, environmentID string) ([]byte, error)
	// Guard refuses manual changes to stacks deployed only from Git.
	Guard platform.Guard
	// ValueInUse refuses deleting a Shared Configuration value something
	// still uses (Secrets Management); nil allows it.
	ValueInUse func(ctx context.Context, name string) error
	command    func(context.Context, string, ...string) *exec.Cmd
	// SecretFiles puts bound values into a Server's memory for a Stack, and
	// tells whether one changed since its last deployment (Secrets
	// Management).
	SecretFiles func(ctx context.Context, in SecretFiles) (SecretFilesState, error)
	// Gate, when set, checks a deployment's images against the vulnerability
	// policy before deploying; compose runs pull or images for the project.
	Gate func(ctx context.Context, env environments.Environment, project string, compose func(action string, out io.Writer) error, out io.Writer) error
	// Admit, when set, checks the images of a deploy, create or start by the
	// supply chain rules, after Gate. after, when not nil, compares what came
	// up with what was checked.
	Admit func(ctx context.Context, env environments.Environment, project, action string, compose func(action string, out io.Writer) error, out io.Writer) (after func(ctx context.Context, out io.Writer) error, err error)
	// Ready, when set, refuses to deploy, create or start a project whose
	// service is held back (docs/READINESS.md), before anything else runs.
	Ready func(ctx context.Context, env environments.Environment, project string) error
	// Owner reports the Resource Sync or Git repository managing a stack.
	Owner OwnerLookup
	// ProjectsDir holds the files of projects deployed with their
	// repository's files (Core's local engine, or an agent's -projects).
	ProjectsDir string
	// StackDirs are the directories adopted Git Stacks may keep running in
	// (WMI_STACK_DIRS): their working directories must be below one.
	StackDirs []string
	// ConfineFiles refuses a project from its repository's files when a
	// Compose file it reads (given, included or extended, or an env file)
	// is outside the project or cannot be checked; an agent with
	// -docker-restricted sets it (confine.go).
	ConfineFiles bool
	// Policy, when set, checks a deployment's Compose files against the
	// governance policies of the environment's groups before deploying.
	Policy func(ctx context.Context, env environments.Environment, project string, files []string, out io.Writer) error
	// Rules checks everything known about a deployment, with the values its
	// variables will have, before Compose creates anything (deploy policies).
	Rules func(ctx context.Context, env environments.Environment, d Deployment, out io.Writer) error
	// GitFetch fetches Git Stacks' commits on Core; GitRepository checks a
	// Git Stack's repository when it is saved. The git module sets both.
	GitFetch      GitFetch
	GitRepository func(ctx context.Context, id string) error
	// GitPlace is the address and the branch a Git Stack is deployed from.
	GitPlace func(ctx context.Context, g GitSource) (url, branch string, err error)
	// RefreshUpdates checks an environment's image updates again after a
	// pull (online, asking registries) or a deploy (from the digests the
	// last check found).
	RefreshUpdates func(ctx context.Context, environmentID string, online bool) error
	// RemoteDigest returns the digest a registry serves for an image tag;
	// deploys pull the services whose cached image is older.
	RemoteDigest func(ctx context.Context, environmentID, image string) (string, error)
	// snapshot replaces reading the engine's images in tests.
	snapshot func(ctx context.Context, environmentID, project string) (imageSnapshot, error)
}
type Stack struct {
	ID            string        `json:"id"`
	EnvironmentID string        `json:"environmentId"`
	Name          string        `json:"name"`
	Definition    string        `json:"definition"`
	Updated       string        `json:"updated"`
	Configuration Configuration `json:"configuration"`
	Version       int           `json:"version"`
	// Services are the services the definition declares (list only).
	Services []DeclaredService `json:"services,omitempty"`
	// GitCommit is the commit a Git Stack was last deployed at, GitLatest
	// the latest one fetched; WebhookSecret reports a webhook secret set.
	GitCommit     string `json:"gitCommit,omitempty"`
	GitLatest     string `json:"gitLatest,omitempty"`
	WebhookSecret bool   `json:"webhookSecret"`
	// Relocatable is set when the Stack runs in a directory outside its
	// Server's projects directory, so Relocate Stack applies.
	// KeptDirectories are the ones it was moved out of, still there.
	Relocatable     bool            `json:"relocatable,omitempty"`
	KeptDirectories []KeptDirectory `json:"keptDirectories,omitempty"`
	// SavedBy last changed what it runs.
	SavedBy string `json:"-"`
}

func (m *Module) Register(mux *http.ServeMux) {
	for _, action := range []string{"validate", "create", "start", "stop", "restart", "down"} {
		m.Jobs.Handle("compose."+action, m.execute)
	}
	m.Jobs.Handle("compose.deploy", m.deploy)
	m.Jobs.Handle("compose.pull", m.pull)
	m.Jobs.Inspect("compose.pull", nil, m.pullResult)
	m.registerRelocate(mux)
	mux.HandleFunc("GET /api/stacks", m.list)
	mux.HandleFunc("GET /api/stacks/{id}/pull", m.latestPull)
	mux.HandleFunc("GET /api/stacks/status", m.status)
	mux.HandleFunc("POST /api/stacks", m.save)
	mux.HandleFunc("PUT /api/stacks/{id}", m.save)
	mux.HandleFunc("DELETE /api/stacks/{id}", m.remove)
	mux.HandleFunc("POST /api/stacks/{id}/{action}", m.run)
	mux.HandleFunc("GET /api/stacks/{id}/services", m.services)
	mux.HandleFunc("GET /api/stacks/{id}/source", m.source)
	mux.HandleFunc("GET /api/stacks/{id}/commands", m.commandSuggestions)
	mux.HandleFunc("POST /api/stacks/working-directories", m.adoptDirectories)
	mux.HandleFunc("GET /api/stacks/{id}/logs", m.logs)
	mux.HandleFunc("GET /api/environments/{id}/compose-projects", m.projects)
	mux.HandleFunc("GET /api/environments/{id}/compose-projects/{project}/take-over", m.takeOverPreview)
	mux.HandleFunc("POST /api/environments/{id}/compose-projects/{project}/take-over", m.takeOver)
	mux.HandleFunc("GET /api/shared-values", m.listValues)
	mux.HandleFunc("PUT /api/shared-values/{name}", m.saveValue)
	mux.HandleFunc("DELETE /api/shared-values/{name}", m.deleteValue)
	mux.HandleFunc("GET /api/stack-values", m.listValues)
	mux.HandleFunc("PUT /api/stack-values/{name}", m.saveValue)
	mux.HandleFunc("DELETE /api/stack-values/{name}", m.deleteValue)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), "SELECT id,environment_id,name,definition,updated_at::text,configuration,version,git_commit,git_latest,webhook_secret<>'',relocation FROM stacks ORDER BY name")
	if err != nil {
		platform.Error(w, 500, "Could not load stacks")
		return
	}
	defer rows.Close()
	// A permission on a stack does not reveal its server: someone who may
	// read the stack but not the server it runs on gets no server ID.
	servers := platform.Reaching(r, "read")
	out := []Stack{}
	for rows.Next() {
		var s Stack
		var configuration string
		var relocation []byte
		if rows.Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition, &s.Updated, &configuration, &s.Version, &s.GitCommit, &s.GitLatest, &s.WebhookSecret, &relocation) != nil {
			platform.Error(w, 500, "Could not read stack")
			return
		}
		if !servers("server", s.EnvironmentID) {
			s.EnvironmentID = ""
		}
		s.Definition, err = m.Vault.Open(s.Definition)
		if err != nil {
			platform.Error(w, 500, "Could not decrypt stack")
			return
		}
		s.Services = DeclaredServices(s.Definition)
		if configuration != "" {
			raw, err := m.Vault.Open(configuration)
			if err != nil || json.Unmarshal([]byte(raw), &s.Configuration) != nil {
				platform.Error(w, 500, "Could not decrypt stack settings")
				return
			}
		}
		s.setRelocation(relocation)
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load stacks")
		return
	}
	platform.JSON(w, 200, out)
}

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string         `json:"environmentId"`
		Name          string         `json:"name"`
		Definition    string         `json:"definition"`
		Configuration *Configuration `json:"configuration"`
		Version       int            `json:"version"`
		Import        bool           `json:"import"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if !projectName.MatchString(in.Name) {
		platform.Error(w, 400, "Use a lowercase project name and a Compose definition up to 256 KiB")
		return
	}
	if platform.Locked(w, r, m.Guard, [2]string{"stack", in.EnvironmentID + "/" + in.Name}) {
		return
	}
	id := r.PathValue("id")
	c := Configuration{}
	if in.Configuration != nil {
		c = *in.Configuration
	} else if id != "" {
		old, err := m.load(r.Context(), id)
		if err != nil {
			platform.Error(w, 404, "Stack unavailable")
			return
		}
		c = old.Configuration
		if in.Version == 0 {
			in.Version = old.Version
		}
	}
	// A Git Stack's definition is its Compose file at the deployed commit,
	// which only deploys change.
	repository := ""
	if c.Source == "git" {
		in.Definition = ""
		if id != "" {
			if old, err := m.load(r.Context(), id); err == nil && old.Configuration.Source == "git" {
				in.Definition = old.Definition
			}
		}
		if c.Git != nil {
			repository = c.Git.RepositoryID
		}
	}
	if err := validateConfiguration(c, in.Definition); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	e, _, err := m.Environments.Get(r.Context(), in.EnvironmentID)
	if err != nil {
		platform.Error(w, 400, "Environment unavailable")
		return
	}
	if e.Kind == "kubernetes" {
		platform.Error(w, 400, "Compose stacks need a Docker environment; "+e.Name+" is a Kubernetes cluster")
		return
	}
	if c.Source == "host" && !strings.HasPrefix(e.Endpoint, "agent://") && !strings.HasPrefix(e.Endpoint, "unix://") {
		platform.Error(w, 400, "Host files require an agent or the local Docker socket")
		return
	}
	if c.Source == "git" {
		if !strings.HasPrefix(e.Endpoint, "agent://") && !strings.HasPrefix(e.Endpoint, "unix://") {
			platform.Error(w, 400, "Git Stacks need a server running the agent, or Core's local engine socket")
			return
		}
		if m.GitRepository == nil {
			platform.Error(w, 400, "Git Stacks are unavailable")
			return
		}
		if err := m.GitRepository(r.Context(), repository); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if in.Import {
		projects, err := m.projectInventory(r.Context(), in.EnvironmentID)
		if err != nil {
			platform.Error(w, 502, "Could not inspect existing projects")
			return
		}
		found := false
		for _, p := range projects {
			if p.Name == in.Name {
				found = true
			}
		}
		if !found {
			platform.Error(w, 409, "That Compose project is no longer present on the selected engine")
			return
		}
		// An adopted Git Stack keeps running where its containers ran, so
		// relative bind mounts keep their data.
		if c.Source == "git" && c.WorkingDirectory == "" {
			if dir, err := m.RunningDirectory(r.Context(), in.EnvironmentID, in.Name); err == nil && dir != "" {
				c.WorkingDirectory = dir
				if err := validateConfiguration(c, in.Definition); err != nil {
					platform.Error(w, 400, "The project's containers run from "+dir+": "+err.Error())
					return
				}
			}
		}
	}
	if err := m.check(r.Context(), c); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Commands run arbitrary programs on the Server: changing them needs
	// what running scripts on it needs, besides deploying the Stack.
	// Where a script runs (its working directory, the Stack's source and
	// files) decides which program a relative command such as ./update.sh
	// names, so on a Stack with scripts changing those counts too.
	var oldConfig Configuration
	if id != "" {
		if old, err := m.load(r.Context(), id); err == nil {
			if old.Version != in.Version {
				platform.Error(w, 409, "Could not save stack. Reload stale edits and check the environment and unique project name.")
				return
			}
			oldConfig = old.Configuration
		}
	}
	oldCommands := oldConfig.Commands
	commandsChanged := !sameCommands(oldCommands, c.Commands) || ((oldConfig.HasScripts() || c.HasScripts()) && !samePlace(oldConfig, c))
	if commandsChanged {
		if err := mayChangeCommands(r, in.EnvironmentID, id); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
	}
	// Last of the checks: it uses up an approval.
	place, created := sharedvalues.Place{Server: in.EnvironmentID, Stack: in.Name, StackID: id}, id == ""
	saved := id
	if created {
		saved = platform.ID()
	}
	if len(c.References()) > 0 {
		consumer, err := m.Consumer(r.Context(), Stack{ID: saved, EnvironmentID: in.EnvironmentID, Name: in.Name, Definition: in.Definition, Configuration: c})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		place.For = &consumer
	}
	if err := workspaces.NewBindings(r.Context(), m.DB, oldConfig.References(), c.References(), place); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	raw, _ := json.Marshal(c)

	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Stack storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var version int
	if id = saved; created {
		err = tx.QueryRow(r.Context(), "INSERT INTO stacks(id,environment_id,name,definition,configuration,saved_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING version", id, in.EnvironmentID, in.Name, m.Vault.Seal(in.Definition), m.Vault.Seal(string(raw)), platform.CurrentUser(r).Username).Scan(&version)
	} else {
		err = tx.QueryRow(r.Context(), `UPDATE stacks SET definition=$1,configuration=$5,saved_by=$7,updated_at=now(),version=version+1 WHERE id=$2 AND environment_id=$3 AND name=$4 AND version=$6 RETURNING version`, m.Vault.Seal(in.Definition), id, in.EnvironmentID, in.Name, m.Vault.Seal(string(raw)), in.Version, platform.CurrentUser(r).Username).Scan(&version)
	}
	if err != nil {
		platform.Error(w, 409, "Could not save stack. Reload stale edits and check the environment and unique project name.")
		return
	}
	// The repository column keeps a repository in use from being deleted.
	if _, err = tx.Exec(r.Context(), `UPDATE stacks SET repository_id=NULLIF($2,'')::uuid WHERE id=$1`, id, repository); err != nil {
		platform.Error(w, 500, "Could not save the Stack's repository")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack.save',$2,'success')`, platform.CurrentUser(r).Username, id); err != nil {
		platform.Error(w, 500, "Could not audit stack")
		return
	}
	if commandsChanged {
		entry := platform.Entry(r, "stack.commands", id, "success", map[string]any{"old": auditCommandPlace(oldConfig), "new": auditCommandPlace(c)})
		if err = platform.WriteAudit(r.Context(), tx, entry); err != nil {
			platform.Error(w, 500, "Could not audit the Stack's commands")
			return
		}
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save stack")
		return
	}
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

// stackLocked applies the Git-only guard to a saved stack by ID.
func (m *Module) stackLocked(w http.ResponseWriter, r *http.Request, id string) bool {
	var env, name string
	if m.Guard == nil || m.DB.QueryRow(r.Context(), `SELECT environment_id::text,name FROM stacks WHERE id::text=$1`, id).Scan(&env, &name) != nil {
		return false
	}
	return platform.Locked(w, r, m.Guard, [2]string{"stack", env + "/" + name})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if m.stackLocked(w, r, id) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), "DELETE FROM stacks WHERE id=$1", id)
	if err != nil {
		platform.Error(w, 500, "Could not remove saved definition")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Stack not found")
		return
	}
	platform.Audit(m.DB, r, "stack.forget", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
