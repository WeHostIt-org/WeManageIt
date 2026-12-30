package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

type execution struct {
	Action      string
	Name        string
	Definition  string
	Environment environments.Environment
	TLS         *environments.TLSCredentials
	Options     *ExecutionOptions
	// Archive, when set, is a local tar of the commit's files; Compose runs
	// File (relative to the archive) in a project directory holding them.
	Archive string `json:",omitempty"`
	File    string `json:",omitempty"`
	Commit  string `json:",omitempty"`
	// RegistryConfig is the Docker config.json an agent receives with a
	// repository-files task.
	RegistryConfig []byte `json:",omitempty"`
	// gitFiles are a Git Stack's Compose files fetched for this run.
	gitFiles []string
	// StackID is the saved stack run, for a Git Stack's deployed commit.
	StackID string `json:",omitempty"`
}

type ExecutionOptions struct {
	Configuration Configuration     `json:"configuration"`
	Variables     map[string]string `json:"variables"`
	Services      []string          `json:"services"`
	// Pull pulls every image again before a deploy (automatic image
	// updates). Agents predating it deploy without pulling.
	Pull bool `json:"pull,omitempty"`
	// DockerConfig carries registry credentials to an agent for one run. Core
	// resolves it at execution time; it is never part of a saved job.
	DockerConfig json.RawMessage `json:"dockerConfig,omitempty"`
	// SkipUnchanged deploys a Git Stack only when the fetched commit is not
	// the one deployed (pushes without Force Deploy). Core reads it.
	SkipUnchanged bool `json:"skipUnchanged,omitempty"`
	// Local deploys from the images on the server, as rollbacks to a
	// previous image do: no pre-pull or pre-build, and Compose never pulls.
	// Agents predating it deploy as usual.
	Local bool `json:"local,omitempty"`
	// Security carries the environment's restrictions to an agent, which
	// checks the configuration Compose resolves on the server before it
	// runs anything. It can only add restrictions, never lift them.
	Security *environments.Security `json:"security,omitempty"`
	// Run names the Stack command (Configuration.Commands) Core chose for
	// this execution when it was queued: deploy, update, pull, stop or
	// down. Agents receive such executions only as compose-v3 tasks, which
	// older agents refuse instead of running Compose.
	Run string `json:"run,omitempty"`
	// CommandEnv is that command's environment, its bao:// references
	// resolved by Core.
	CommandEnv map[string]string `json:"commandEnv,omitempty"`
	// RelocatedFrom is the directory Relocate Stack copied this Stack out
	// of: its containers still run from there, and this run creates all of
	// them again from the copy.
	RelocatedFrom string `json:"relocatedFrom,omitempty"`
	// Consumer is the Stack as what gets the files with secrets. Core reads
	// it.
	Consumer *sharedvalues.Consumer `json:"consumer,omitempty"`
}

var (
	errUnsupported = errors.New("Unsupported stack operation")
	// errRestartAgent is an agent from before Restart, which refuses it.
	errRestartAgent = errors.New("This Server's agent is too old to restart Stacks. Update the agent, then try again")
)

func composeArgs(action string) ([]string, error) {
	switch action {
	case "validate":
		return []string{"config", "--quiet"}, nil
	case "deploy":
		return []string{"up", "-d", "--remove-orphans"}, nil
	case "create":
		// Containers, networks and volumes without starting anything, so data
		// can be copied in first (moves).
		return []string{"up", "--no-start"}, nil
	case "start", "stop", "restart":
		return []string{action}, nil
	case "pull":
		// Images not on the engine yet, for the vulnerability gate.
		return []string{"pull", "--ignore-buildable", "--policy", "missing"}, nil
	case "images":
		return []string{"config", "--images"}, nil
	case "down":
		return []string{"down"}, nil
	}
	return nil, errUnsupported
}
func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	action := r.PathValue("action")
	if _, err := composeArgs(action); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var input struct {
		Services []string `json:"services"`
		Version  int      `json:"version"`
		// Pull pulls every image again before a deploy, as Pull and
		// Redeploy does; Local deploys from the images on the Server
		// (Recreate after Pull Images). Compose otherwise pulls only
		// missing images, so a moved tag such as latest keeps its old image.
		Pull  bool `json:"pull"`
		Local bool `json:"local"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &input) {
		return
	}
	if (input.Pull || input.Local) && action != "deploy" {
		platform.Error(w, 400, "pull and local apply only to deploy")
		return
	}
	if input.Pull && input.Local {
		platform.Error(w, 400, "Choose pull or local, not both")
		return
	}
	// Validation changes nothing; every other operation is a manual change.
	if action != "validate" && m.stackLocked(w, r, r.PathValue("id")) {
		return
	}
	var prepared jobs.Prepared
	var err error
	switch {
	case action == "pull":
		// Pull Images pulls every image again, not only missing ones.
		prepared, err = m.prepareWith(r.Context(), r.PathValue("id"), action, input.Services, input.Version, true)
	case input.Local:
		prepared, err = m.prepareStack(r.Context(), r.PathValue("id"), action, input.Services, input.Version, false, func(o *ExecutionOptions) error {
			o.Local = true
			return nil
		})
	default:
		prepared, err = m.prepareWith(r.Context(), r.PathValue("id"), action, input.Services, input.Version, input.Pull)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Lock by endpoint/project so recreating a saved stack cannot bypass the lock.
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	if err == nil && (action == "pull" || input.Pull || input.Local) {
		what := map[string]any{"job": j.ID, "services": input.Services, "pull": input.Pull || action == "pull", "local": input.Local}
		audit := map[string]string{"pull": "stack.pull", "deploy": "stack.redeploy"}[action]
		_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, audit, r.PathValue("id"), "success", what))
	}
	if err == nil {
		j = m.withoutHiddenServer(r, r.PathValue("id"), j)
	}
	jobs.Accepted(w, j, err)
}

// deploy runs a deploy, then brings image updates up to date with what the
// Server now runs, so a service recreated on a pulled image no longer shows
// an update.
func (m *Module) deploy(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	m.freshen(ctx, raw, out)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	err := m.execute(ctx, raw, out)
	if err != nil || m.RefreshUpdates == nil {
		return err
	}
	var in struct{ Environment environments.Environment }
	if json.Unmarshal(raw, &in) == nil && in.Environment.ID != "" {
		refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		// After a Stack's own update script, ask the registries again: the
		// script may have changed which images the Stack names.
		var run struct{ Options *ExecutionOptions }
		online := json.Unmarshal(raw, &run) == nil && run.Options != nil && run.Options.Run == "update"
		if err := m.RefreshUpdates(refresh, in.Environment.ID, online); err != nil {
			fmt.Fprintf(out, "Could not refresh image updates: %v\n", err)
		}
	}
	return nil
}

// withoutHiddenServer removes the server from an accepted stack execution
// (the label names it, the resource holds its endpoint) for someone who may
// run the stack but not read its server.
func (m *Module) withoutHiddenServer(r *http.Request, stack string, j jobs.Job) jobs.Job {
	var env string
	if m.DB.QueryRow(r.Context(), `SELECT environment_id::text FROM stacks WHERE id::text=$1`, stack).Scan(&env) == nil && platform.Reaching(r, "read")("server", env) {
		return j
	}
	j.Label, _, _ = strings.Cut(j.Label, " · ")
	j.Resource = ""
	return j
}
func (m *Module) execute(ctx context.Context, raw json.RawMessage, output io.Writer) (result error) {
	var in execution
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("Invalid saved Compose execution")
	}
	values := []string{}
	if in.Options != nil {
		values = append(values, unmasked(in.Options.Variables)...)
		if sc, ok := in.Options.Configuration.script(in.Options.Run); ok {
			values = append(values, scriptSecrets(sc, in.Options.CommandEnv)...)
		}
	}
	redactor := sharedvalues.NewRedactor(output, values)
	output = redactor
	defer redactor.Finish(&result)
	args, err := composeArgs(in.Action)
	if err != nil {
		return err
	}
	if !projectName.MatchString(in.Name) {
		return errors.New("Invalid Compose project name")
	}
	if in.Options != nil && in.Options.Security != nil {
		in.Environment.Security = in.Environment.Security.Union(*in.Options.Security)
	}
	if in.Options != nil {
		if err := validateConfiguration(in.Options.Configuration, in.Definition); err != nil {
			return err
		}
		if err := validateServices(in.Action, in.Options.Services); err != nil {
			return err
		}
		if len(in.Options.Variables) > 64 {
			return errors.New("Too many bound variables")
		}
		for key, value := range in.Options.Variables {
			if !validVariable(key) || len(value) > 16384 || strings.ContainsRune(value, 0) {
				return errors.New("Invalid bound variable")
			}
		}
	}
	// A Stack command Core chose for this run replaces Compose for it.
	script, isScript := scriptFor(in)
	if in.Options != nil && in.Options.Run != "" && !isScript && commandKey(in.Action, in.Options) == in.Options.Run {
		return fmt.Errorf("The Stack's %s command is not a script in this run's settings; run it again", in.Options.Run)
	}
	// Refuse a command on a restricted Server before anything else reads
	// the Stack's files, so the reason given is the restriction.
	if isScript && in.Environment.Security.Any() {
		return errCommandRestricted
	}
	// Core fetches a Git Stack's commit; the agent receives its files.
	if in.Options != nil && in.Options.Configuration.Source == "git" && in.Archive == "" && in.Action != "restart" {
		checkout, skip, err := m.fetchGit(ctx, in, output)
		if err != nil || skip {
			return err
		}
		defer checkout.Close()
		in.Archive, in.Commit, in.File = checkout.Archive, checkout.Commit, in.Options.Configuration.Git.Files()[0]
		in.Definition, in.gitFiles = checkout.Files[0], checkout.Files
		// The Server hands back the configuration it rendered for the
		// deploy on a marker line, kept with the deploy's record.
		capture := &configCapture{w: output}
		output = capture
		defer capture.flush()
		if in.Action == "deploy" && in.StackID != "" {
			defer func() {
				if result == nil {
					m.recordGit(ctx, in.StackID, checkout.Commit, checkout.Files[0], true)
					m.recordDeployment(ctx, in, checkout, capture)
				}
			}()
		}
	}
	placed, err := m.placeSecrets(ctx, &in)
	if err != nil {
		return err
	}
	if in.Action == "deploy" && len(in.Options.selected()) == 0 {
		defer func() {
			if result == nil {
				placed(ctx)
			}
		}()
	}
	if in.Action == "deploy" || in.Action == "create" {
		if err := checkRestrictions(in); err != nil {
			return err
		}
	}
	// Start counts too: containers may have been created before the rule.
	// So does a restart, which also starts containers that do not run.
	if m.Ready != nil && (in.Action == "deploy" || in.Action == "create" || in.Action == "start" || in.Action == "restart") {
		if err := m.Ready(ctx, in.Environment, in.Name); err != nil {
			return err
		}
	}
	// Governance policies check the definition and its inline override
	// files (a Git Stack's Compose files); host files are read on the
	// server and cannot be checked here.
	if in.Action == "deploy" && m.Policy != nil {
		files := []string{in.Definition}
		if in.Options != nil {
			for _, f := range in.Options.Configuration.Files {
				files = append(files, f.Content)
			}
		}
		if len(in.gitFiles) > 0 {
			files = in.gitFiles
		}
		if err := m.Policy(ctx, in.Environment, in.Name, files, output); err != nil {
			return err
		}
	}
	if (in.Action == "deploy" || in.Action == "create") && m.Rules != nil {
		if err := m.Rules(ctx, in.Environment, deploymentOf(in, isScript), output); err != nil {
			return err
		}
	}
	// The vulnerability gate checks a deployment's images first, running
	// Compose pull and images actions of this same deployment.
	compose := func(action string, out io.Writer) error {
		step := in
		step.Action = action
		raw, err := json.Marshal(step)
		if err != nil {
			return err
		}
		return m.execute(ctx, raw, out)
	}
	if in.Action == "deploy" && m.Gate != nil {
		if err := m.Gate(ctx, in.Environment, in.Name, compose, output); err != nil {
			return err
		}
	}
	// The supply chain rules also hold for a Stack that is created stopped
	// and started later (moves, relocations, Start).
	if (in.Action == "deploy" || in.Action == "create" || in.Action == "start") && m.Admit != nil {
		after, err := m.Admit(ctx, in.Environment, in.Name, in.Action, compose, output)
		if err != nil {
			return err
		}
		if after != nil {
			if in.Options != nil && in.Options.Pull && !isScript {
				// Pulled just now, for the check: pulling again could bring
				// something else.
				opts := *in.Options
				opts.Pull = false
				in.Options = &opts
			}
			defer func() {
				if checked := after(context.WithoutCancel(ctx), output); checked != nil {
					if result != nil {
						checked = fmt.Errorf("%w. %w", checked, result)
					}
					result = checked
				}
			}()
		}
	}
	dockerConfig, err := m.dockerConfig(ctx, in)
	if err != nil {
		return err
	}
	if in.Archive != "" {
		switch {
		case strings.HasPrefix(in.Environment.Endpoint, "agent://") && in.Options != nil:
			// Git Stacks: the task carries the Stack's settings.
			if m.Environments == nil || m.Environments.AgentComposeTreeV2 == nil {
				return errors.New("Agent transport unavailable")
			}
			opts := *in.Options
			opts.DockerConfig, opts.SkipUnchanged = dockerConfig, false
			opts.Security = restrictionsFor(in.Environment.Security)
			options, err := json.Marshal(opts)
			if err != nil {
				return err
			}
			return m.Environments.AgentComposeTreeV2(ctx, strings.TrimPrefix(in.Environment.Endpoint, "agent://"), in.Action, in.Name, in.File, in.Commit, in.Archive, options, output)
		case strings.HasPrefix(in.Environment.Endpoint, "agent://"):
			if m.Environments == nil || m.Environments.AgentComposeTree == nil {
				return errors.New("Agent transport unavailable")
			}
			var security []byte
			if s := restrictionsFor(in.Environment.Security); s != nil {
				security, _ = json.Marshal(s)
			}
			return m.Environments.AgentComposeTree(ctx, strings.TrimPrefix(in.Environment.Endpoint, "agent://"), in.Action, in.Name, in.File, in.Commit, in.Archive, dockerConfig, security, output)
		case !strings.HasPrefix(in.Environment.Endpoint, "unix://"):
			return errors.New("Repository files and Git Stacks need a server running the agent, or Core's local engine socket")
		}
	}
	if strings.HasPrefix(in.Environment.Endpoint, "agent://") {
		// Credentials and restrictions need the versioned task; older
		// definitions upgrade to it only when used.
		if in.Options != nil || len(dockerConfig) > 0 || in.Environment.Security.Any() {
			opts := ExecutionOptions{}
			if in.Options != nil {
				opts = *in.Options
			}
			opts.DockerConfig = dockerConfig
			opts.Security = restrictionsFor(in.Environment.Security)
			in.Options = &opts
			options, _ := json.Marshal(in.Options)
			// Only agents that run Stack commands know compose-v3; older
			// ones refuse it rather than run Compose in its place.
			if isScript {
				if m.Environments == nil || m.Environments.AgentComposeV3 == nil {
					return errors.New("Stack commands are unavailable on this Core")
				}
				return m.Environments.AgentComposeV3(ctx, strings.TrimPrefix(in.Environment.Endpoint, "agent://"), in.Action, in.Name, in.Definition, options, output)
			}
			if m.Environments == nil || m.Environments.AgentComposeV2 == nil {
				return errors.New("Upgraded agent Compose transport unavailable")
			}
			err := m.Environments.AgentComposeV2(ctx, strings.TrimPrefix(in.Environment.Endpoint, "agent://"), in.Action, in.Name, in.Definition, options, output)
			if in.Action == "restart" && err != nil && strings.Contains(err.Error(), errUnsupported.Error()) {
				return errRestartAgent
			}
			return err
		}
		if m.Environments == nil || m.Environments.AgentCompose == nil {
			return errors.New("Agent transport unavailable")
		}
		return m.Environments.AgentCompose(ctx, strings.TrimPrefix(in.Environment.Endpoint, "agent://"), in.Action, in.Name, in.Definition, output)
	}
	dir, err := os.MkdirTemp("", "wmi-compose-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "compose.yaml")
	if err = os.WriteFile(file, []byte(in.Definition), 0600); err != nil {
		return err
	}
	if len(dockerConfig) > 0 {
		if err = os.WriteFile(filepath.Join(dir, "config.json"), dockerConfig, 0600); err != nil {
			return err
		}
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DOCKER_CONFIG=" + dir, "DOCKER_HOST=" + in.Environment.Endpoint, "COMPOSE_DISABLE_ENV_FILE=1"}
	if runtime.GOOS == "windows" {
		for _, key := range []string{"SystemRoot", "ProgramData", "ProgramFiles", "ProgramFiles(x86)"} {
			if value := os.Getenv(key); value != "" {
				env = append(env, key+"="+value)
			}
		}
	}
	if strings.HasPrefix(in.Environment.Endpoint, "https://") {
		env[3] = "DOCKER_HOST=tcp://" + strings.TrimPrefix(in.Environment.Endpoint, "https://")
	}
	if in.TLS != nil {
		for name, value := range map[string]string{"ca.pem": in.TLS.CA, "cert.pem": in.TLS.Certificate, "key.pem": in.TLS.Key} {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
				return err
			}
		}
		env = append(env, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+dir)
	}
	base := []string{"compose", "--ansi", "never", "--project-name", in.Name, "--file", file}
	workingDir := dir
	if in.Archive != "" {
		project, err := m.materialize(in, output)
		if err != nil {
			return err
		}
		base = []string{"compose", "--ansi", "never", "--project-name", in.Name, "--file", project}
		workingDir = filepath.Dir(project)
		if in.Options != nil && in.Options.Configuration.Source == "git" {
			files, run, err := gitCompose(in.Options.Configuration, m.projectDir(in), output)
			if err != nil {
				return err
			}
			base = append([]string{"compose", "--ansi", "never", "--project-name", in.Name}, files...)
			workingDir = run
			// Recreating containers from another directory would move their
			// relative bind mounts.
			if in.Action == "deploy" || in.Action == "create" {
				if err := m.checkMovedMounts(ctx, env, in.Name, run, in.Options.RelocatedFrom); err != nil {
					return err
				}
			}
		}
	}
	if in.Action == "restart" {
		// By project name alone: no file is read (restart.go).
		base = []string{"compose", "--ansi", "never", "--project-name", in.Name}
		if in.Options != nil {
			args = append(args, in.Options.Services...)
		}
	} else if in.Options != nil {
		c := in.Options.Configuration
		if c.Source == "git" {
			// Prepared in the project directory above.
		} else if c.Source == "host" {
			if !strings.HasPrefix(in.Environment.Endpoint, "unix://") {
				return errors.New("Host files require execution on the Docker host")
			}
			if isScript {
				return m.runScript(ctx, in, script, dockerConfig, output)
			}
			base = []string{"compose", "--ansi", "never", "--project-name", in.Name}
			for _, hostFile := range c.HostFiles {
				info, err := os.Stat(hostFile)
				if err != nil || !info.Mode().IsRegular() || info.Size() > 256*1024 {
					return errors.New("Host Compose file is missing, not a regular file, or exceeds 256 KiB")
				}
				base = append(base, "--file", hostFile)
			}
			workingDir = filepath.Dir(c.HostFiles[0])
			// A project taken over in place runs from the directory its
			// containers ran from, which the Server must allow.
			if c.WorkingDirectory != "" {
				dir, err := allowedHostDirectory(c.WorkingDirectory, m.RunDirs(c.WorkingDirectory))
				if err != nil {
					return err
				}
				base = append(base, "--project-directory", dir)
				workingDir = dir
			}
			for _, envFile := range c.HostEnvFiles {
				if info, err := os.Stat(envFile); err != nil || !info.Mode().IsRegular() {
					fmt.Fprintf(output, "Env file %s is not there; skipped.\n", envFile)
					continue
				}
				base = append(base, "--env-file", envFile)
			}
		} else {
			for _, f := range c.Files {
				p := filepath.Join(dir, f.Name)
				if err = os.WriteFile(p, []byte(f.Content), 0600); err != nil {
					return err
				}
				base = append(base, "--file", p)
			}
		}
		if c.Source != "git" {
			p := filepath.Join(dir, "stack.env")
			if err = os.WriteFile(p, []byte(c.EnvFile), 0600); err != nil {
				return err
			}
			base = append(base, "--env-file", p)
		}
		base = append(base, c.Arguments["global"]...)
		args = append(args, c.Arguments[in.Action]...)
		if len(in.Options.Services) > 0 {
			if in.Action == "deploy" {
				args = []string{"up", "-d", "--no-deps"}
				args = append(args, c.Arguments[in.Action]...)
			}
			args = append(args, in.Options.Services...)
		}
		if in.Options.RelocatedFrom != "" && (in.Action == "deploy" || in.Action == "create") {
			args = slices.DeleteFunc(args, func(a string) bool { return a == "--no-recreate" || a == "--force-recreate" })
			args = slices.Insert(args, 1, "--force-recreate")
		}
		if in.Options.Pull && in.Action == "deploy" {
			args = append([]string{args[0], "--pull", "always"}, args[1:]...)
		}
		if in.Options.Local && !in.Options.Pull && in.Action == "deploy" {
			args = append([]string{args[0], "--pull", "never"}, args[1:]...)
		}
		if in.Options.Pull && in.Action == "pull" {
			// No --ignore-buildable: it skips a service with both image and
			// build, whose pushed image would then never arrive. Compose skips
			// services without an image itself, and a buildable service whose
			// image cannot be pulled is only a warning.
			args = []string{"pull"}
			args = append(args, in.Options.Services...)
		}
		keys := []string{}
		for key := range in.Options.Variables {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			env = append(env, key+"="+in.Options.Variables[key])
		}
	}
	steps := [][]string{}
	if in.Action == "deploy" && in.Options != nil {
		steps = deploySteps(in.Options.Configuration, in.Options.Services, in.Options.Local)
	}
	steps = append(steps, args)
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	// An agent with -docker-restricted first checks that every file Compose
	// would read for a project from its repository stays inside it.
	if m.ConfineFiles && in.Archive != "" {
		if err := confineProjectFiles(m.projectDir(in), base); err != nil {
			return err
		}
	}
	if base, err = withSecrets(in, dir, base); err != nil {
		return err
	}
	// With restrictions, the configuration Compose resolves (every file,
	// include and env file, every variable expanded as Compose expands it)
	// is checked before anything runs.
	if (in.Action == "deploy" || in.Action == "create") && in.Environment.Security.Any() {
		if err := m.checkResolved(ctx, in, base, workingDir, env); err != nil {
			return err
		}
	}
	for _, step := range steps {
		// A Git Stack keeps the configuration Compose is about to apply.
		if step[0] == "up" && in.Action == "deploy" && in.Options != nil && in.Options.Configuration.Source == "git" {
			values := unmasked(in.Options.Variables)
			for _, v := range parseEnv(in.Options.Configuration.EnvFile) {
				values = append(values, v)
			}
			m.renderConfig(ctx, base, workingDir, env, values, output)
		}
		fmt.Fprintf(output, "Running Compose %s for %s.\n", step[0], in.Name)
		cmd := command(ctx, "docker", append(append([]string{}, base...), step...)...)
		platform.IsolateCommand(cmd)
		cmd.Dir = workingDir
		cmd.Env = env
		cmd.Stdout = output
		cmd.Stderr = output
		cmd.WaitDelay = 5 * time.Second
		if err = cmd.Run(); err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("Compose %s did not finish in time, for example while it waited for health checks, and was stopped. Remote engine operations may still complete; verify the project before retrying", step[0])
			}
			if ctx.Err() != nil {
				return errors.New("Compose was stopped. Remote engine operations may still complete; verify the project before retrying")
			}
			return fmt.Errorf("Compose %s failed: %w", step[0], err)
		}
	}
	return nil
}

// Deployment is what Compose is about to be given: its files, the values
// of its variables and what of it Core cannot see.
type Deployment struct {
	Project   string
	Files     []string
	Variables map[string]string
	// Partial says env files on the server may set more variables.
	Partial  bool
	Services []string
	Missing  []string
}

func deploymentOf(in execution, script bool) Deployment {
	d := Deployment{Project: in.Name, Variables: map[string]string{}}
	if in.Definition != "" {
		d.Files = append(d.Files, in.Definition)
	}
	if in.Options == nil {
		return d
	}
	c := in.Options.Configuration
	d.Services = in.Options.Services
	for _, f := range c.Files {
		d.Files = append(d.Files, f.Content)
	}
	if len(in.gitFiles) > 0 {
		d.Files = in.gitFiles
	}
	for k, v := range parseEnv(c.EnvFile) {
		d.Variables[k] = v
	}
	for k, v := range in.Options.Variables {
		d.Variables[k] = v
	}
	d.Partial = c.Source == "git" || len(c.HostEnvFiles) > 0 || len(c.AdditionalEnvFiles) > 0
	if c.Source == "host" {
		d.Partial = true
		d.Missing = append(d.Missing, "its Compose files are kept on the server")
	}
	if script {
		d.Missing = append(d.Missing, "it deploys with a command of its own")
	}
	return d
}

// PlannedDeployment is what deploying a stack with these files would be,
// for checks before anything changes.
func PlannedDeployment(name string, c Configuration, files []string) Deployment {
	d := deploymentOf(execution{Name: name, Options: &ExecutionOptions{Configuration: c}}, false)
	d.Files = files
	return d
}

// dockerConfig returns registry credentials for this run: resolved on Core,
// or as received from Core when running on an agent.
func (m *Module) dockerConfig(ctx context.Context, in execution) ([]byte, error) {
	if m.RegistryConfig != nil {
		return m.RegistryConfig(ctx, in.Environment.ID)
	}
	if len(in.RegistryConfig) > 0 {
		if len(in.RegistryConfig) > 256<<10 || !json.Valid(in.RegistryConfig) {
			return nil, errors.New("Invalid registry credentials")
		}
		return in.RegistryConfig, nil
	}
	if in.Options == nil || len(in.Options.DockerConfig) == 0 {
		return nil, nil
	}
	if len(in.Options.DockerConfig) > 256<<10 || !json.Valid(in.Options.DockerConfig) {
		return nil, errors.New("Invalid registry credentials")
	}
	return in.Options.DockerConfig, nil
}

// ExecuteDefinition runs an already-authorized, job-locked immutable Git snapshot.
func (m *Module) ExecuteDefinition(ctx context.Context, action, name, definition string, environment environments.Environment, tls *environments.TLSCredentials, out io.Writer) error {
	raw, err := json.Marshal(execution{Action: action, Name: name, Definition: definition, Environment: environment, TLS: tls})
	if err != nil {
		return err
	}
	return m.execute(ctx, raw, out)
}

func (m *Module) ExecuteBundle(ctx context.Context, action, name, definition string, options []byte, environment environments.Environment, tls *environments.TLSCredentials, out io.Writer) error {
	if len(options)+len(definition) > 2<<20 {
		return errors.New("Compose bundle exceeds 2 MiB")
	}
	var opts ExecutionOptions
	if json.Unmarshal(options, &opts) != nil {
		return errors.New("Invalid Compose options")
	}
	raw, err := json.Marshal(execution{Action: action, Name: name, Definition: definition, Environment: environment, TLS: tls, Options: &opts})
	if err != nil {
		return err
	}
	return m.execute(ctx, raw, out)
}
func validateServices(action string, services []string) error {
	if len(services) > 64 {
		return errors.New("Select at most 64 services")
	}
	if len(services) > 0 && action != "deploy" && action != "start" && action != "stop" && action != "restart" && action != "pull" && action != "images" {
		return errors.New("Service selection is supported only for deploy, start, stop and restart")
	}
	seen := map[string]bool{}
	for _, s := range services {
		if !serviceName.MatchString(s) || seen[s] {
			return errors.New("Use unique valid service names")
		}
		seen[s] = true
	}
	return nil
}
