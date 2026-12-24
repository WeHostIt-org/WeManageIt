package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

type ComposeFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}
type Configuration struct {
	// Source is "editor" (or empty), "host" or "git".
	Source    string            `json:"source"`
	Files     []ComposeFile     `json:"files"`
	HostFiles []string          `json:"hostFiles"`
	EnvFile   string            `json:"envFile"`
	Bindings  map[string]string `json:"bindings"`
	// Deliveries are the bindings a container reads from a file, by their
	// variable: "file" or "memory" (deliveries.go). SecretOwner is the
	// user and group ID that own the files in memory.
	Deliveries      map[string]string   `json:"deliveries,omitempty"`
	SecretOwner     string              `json:"secretOwner,omitempty"`
	Arguments       map[string][]string `json:"arguments"`
	IgnoredServices []string            `json:"ignoredServices"`
	// Git is the repository a Git Stack deploys from (gitsource.go).
	Git *GitSource `json:"git,omitempty"`
	// EnvFilePath is where a Git Stack's environment is written, relative
	// to its run directory (.env when empty).
	EnvFilePath string `json:"envFilePath,omitempty"`
	// AdditionalEnvFiles are repository files passed with --env-file before
	// the environment.
	AdditionalEnvFiles []EnvFileRef `json:"additionalEnvFiles,omitempty"`
	// Links are shown on the Stack's page.
	Links []Link `json:"links,omitempty"`
	// PrePull and PreBuild pull and build images before a deploy;
	// DestroyBeforeDeploy takes the project down first.
	PrePull             bool `json:"prePull,omitempty"`
	PreBuild            bool `json:"preBuild,omitempty"`
	DestroyBeforeDeploy bool `json:"destroyBeforeDeploy,omitempty"`
	// Webhook lets the Git provider deploy a Git Stack on a push.
	Webhook *Webhook `json:"webhook,omitempty"`
	// WorkingDirectory is an existing directory on the Server a Git Stack
	// runs Compose in, instead of the projects directory: the one its
	// containers already ran from when it was adopted (their
	// com.docker.compose.project.working_dir), so relative bind mounts keep
	// their data. It ends with the run directory; the commit's tracked
	// files are written into the repository root above it.
	//
	// A Stack of host files adopted in place (Take Over) has one too: the
	// directory its containers ran from, passed as Compose's project
	// directory, which the Server allows with WMI_STACK_DIRS.
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	// HostEnvFiles are env files on the Server a Stack of host files passes
	// with --env-file before its own environment, such as the .env of a
	// project taken over in place. A missing one is skipped.
	HostEnvFiles []string `json:"hostEnvFiles,omitempty"`
	// Commands choose, per action (deploy, update, pull, stop, down),
	// between WeManageIt's Compose behaviour and a command run in
	// WorkingDirectory, such as mailcow's ./update.sh --force
	// (commands.go). Setting them needs more than editing the Stack.
	Commands map[string]StackCommand `json:"commands,omitempty"`
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func validVariable(name string) bool {
	upper := strings.ToUpper(name)
	if !variableName.MatchString(name) {
		return false
	}
	for _, prefix := range []string{"DOCKER_", "COMPOSE_", "LD_", "DYLD_", "BASH_", "GIT_"} {
		if strings.HasPrefix(upper, prefix) {
			return false
		}
	}
	switch upper {
	case "PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "WINDIR", "PROGRAMDATA", "PROGRAMFILES", "PATHEXT", "ENV", "BASH_ENV", "SHELLOPTS", "IFS", "SSL_CERT_FILE", "SSL_CERT_DIR":
		return false
	}
	return true
}
func validateConfiguration(c Configuration, definition string) error {
	total := len(definition) + len(c.EnvFile)
	for _, f := range c.Files {
		total += len(f.Content)
	}
	if total > 1024*1024 {
		return errors.New("Combined Compose and environment contents must fit within 1 MiB")
	}
	if c.Source != "" && c.Source != "editor" && c.Source != "host" && c.Source != "git" {
		return errors.New("Choose editor files, host files or Git")
	}
	if err := validateCommon(c); err != nil {
		return err
	}
	if c.Source == "git" {
		// The definition is the first Compose file at the deployed commit,
		// empty before the first deploy.
		if len(definition) > 256*1024 {
			return errors.New("The Compose snapshot exceeds 256 KiB")
		}
		if err := validateGit(c); err != nil {
			return err
		}
	} else if c.Source == "host" {
		if len(c.HostFiles) < 1 || len(c.HostFiles) > 8 || len(c.Files) > 0 || definition != "" {
			return errors.New("Host stacks need 1–8 absolute host paths and no uploaded definitions")
		}
		for _, f := range c.HostFiles {
			if !strings.HasPrefix(f, "/") || path.Clean(f) != f || len(f) > 1024 || strings.ContainsAny(f, "\x00\r\n\\") {
				return errors.New("Host Compose files must use clean absolute Linux paths")
			}
		}
		if len(c.HostEnvFiles) > 8 {
			return errors.New("Use at most eight host env files")
		}
		for _, f := range c.HostEnvFiles {
			if !strings.HasPrefix(f, "/") || path.Clean(f) != f || len(f) > 1024 || strings.ContainsAny(f, "\x00\r\n\\") {
				return errors.New("Host env files must use clean absolute Linux paths")
			}
		}
		if err := validateWorkingDirectory(c); err != nil {
			return err
		}
	} else {
		if definition == "" || len(definition) > 256*1024 || len(c.Files) > 7 || len(c.HostFiles) > 0 {
			return errors.New("Use a Compose definition up to 256 KiB and at most seven override files")
		}
		seen := map[string]bool{"compose.yaml": true}
		for _, f := range c.Files {
			if !serviceName.MatchString(f.Name) || !(strings.HasSuffix(f.Name, ".yaml") || strings.HasSuffix(f.Name, ".yml")) || seen[strings.ToLower(f.Name)] || len(f.Content) == 0 || len(f.Content) > 256*1024 {
				return errors.New("Override files need unique .yaml/.yml filenames and 1–256 KiB of content")
			}
			seen[strings.ToLower(f.Name)] = true
		}
	}
	if len(c.EnvFile) > 64*1024 || len(c.Bindings) > 64 || len(c.IgnoredServices) > 128 {
		return errors.New("Stack settings exceed their size limits")
	}
	for _, line := range strings.Split(c.EnvFile, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !validVariable(strings.TrimSpace(key)) || strings.ContainsAny(value, "\x00\r") {
			return errors.New("Environment contents must use one KEY=value per line; Compose/Docker/process control variables are reserved")
		}
		if ref := envReference(value); secretref.Is(ref) {
			if _, err := secretref.Parse(ref); err != nil {
				return fmt.Errorf("%s: %v", strings.TrimSpace(key), err)
			}
		}
		if len(value) > 0 && (value[0] == '\'' || value[0] == '"') {
			quote := value[0]
			last := strings.LastIndexByte(value, quote)
			if last == 0 || (strings.TrimSpace(value[last+1:]) != "" && !strings.HasPrefix(strings.TrimSpace(value[last+1:]), "#")) {
				return errors.New("Quoted environment values must end on the same line")
			}
		}
	}
	for key, name := range c.Bindings {
		if !validVariable(key) || !variableName.MatchString(name) {
			return errors.New("Shared value bindings require valid, non-reserved variable names")
		}
	}
	if err := validateDeliveries(c); err != nil {
		return err
	}
	for _, name := range c.IgnoredServices {
		if !serviceName.MatchString(name) {
			return errors.New("Invalid ignored service name")
		}
	}
	for action, args := range c.Arguments {
		if err := validateArguments(action, args, c.Source == "host" || c.Source == "git"); err != nil {
			return err
		}
	}
	return validateCommands(c)
}
func validateArguments(action string, args []string, host bool) error {
	if action != "global" && action != "deploy" && action != "start" && action != "stop" && action != "down" && action != "validate" {
		return errors.New("Unknown Compose argument group")
	}
	if len(args) > 24 {
		return errors.New("Too many Compose arguments")
	}
	for _, arg := range args {
		flag, value, hasValue := strings.Cut(arg, "=")
		allowed := false
		if action == "global" {
			switch flag {
			case "--compatibility":
				allowed = !hasValue
			case "--profile":
				allowed = hasValue && serviceName.MatchString(value)
			case "--parallel":
				n, e := strconv.Atoi(value)
				allowed = hasValue && e == nil && n >= 1 && n <= 32
			}
		} else {
			switch flag {
			case "--no-deps", "--force-recreate", "--no-recreate", "--wait", "--no-build", "--quiet-pull", "--always-recreate-deps", "--renew-anon-volumes":
				allowed = action == "deploy" && !hasValue
			case "--remove-orphans":
				allowed = action == "down" && !hasValue
			case "--build":
				allowed = action == "deploy" && host && !hasValue
			case "--pull":
				allowed = action == "deploy" && hasValue && (value == "always" || value == "missing" || value == "never")
			case "--timeout":
				n, e := strconv.Atoi(value)
				allowed = (action == "deploy" || action == "stop" || action == "down") && hasValue && e == nil && n >= 0 && n <= 600
			case "--wait-timeout":
				n, e := strconv.Atoi(value)
				allowed = action == "deploy" && hasValue && e == nil && n >= 1 && n <= 3600
			}
		}
		if !allowed {
			return fmt.Errorf("Unsupported %s argument %q; use the documented flag=value options", action, arg)
		}
	}
	return nil
}
func (m *Module) load(ctx context.Context, id string) (Stack, error) {
	var s Stack
	var config string
	var relocation []byte
	err := m.DB.QueryRow(ctx, `SELECT id,environment_id,name,definition,updated_at::text,configuration,version,git_commit,git_latest,webhook_secret<>'',relocation FROM stacks WHERE id=$1`, id).Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition, &s.Updated, &config, &s.Version, &s.GitCommit, &s.GitLatest, &s.WebhookSecret, &relocation)
	if err != nil {
		return s, err
	}
	s.Definition, err = m.Vault.Open(s.Definition)
	if err != nil {
		return s, err
	}
	if config != "" {
		var raw string
		raw, err = m.Vault.Open(config)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &s.Configuration)
		}
	}
	s.setRelocation(relocation)
	return s, err
}

// resolve reads the values a deploy needs: Shared Value bindings, and the
// env lines whose value is a bao:// reference. Compose takes the process
// environment over the env file, so a resolved reference is passed like a
// binding and the env file keeps the reference, never the value. A
// binding of the same name wins.
func (m *Module) resolve(ctx context.Context, c Configuration) (map[string]string, error) {
	// Whoever named them was asked then (workspaces.NewBindings).
	ctx = sharedvalues.Settled(ctx)
	values, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, c.Bindings)
	if err != nil {
		return nil, err
	}
	refs := envReferences(c.EnvFile)
	if len(refs) == 0 {
		c.deliver(values)
		return values, nil
	}
	list := []string{}
	for _, r := range refs {
		list = append(list, r)
	}
	if err = sharedvalues.Handover(ctx, list...); err != nil {
		return nil, err
	}
	resolved, err := secretref.Resolve(ctx, m.DB, m.Vault, list)
	if err != nil {
		return nil, err
	}
	for key, r := range refs {
		if _, bound := values[key]; !bound {
			values[key] = resolved[r]
		}
	}
	c.deliver(values)
	return values, nil
}

// check is what saving needs of the values: bound Shared Values exist and
// references are well formed. Nothing is read from OpenBao, so a Stack can
// be saved while it is sealed.
func (m *Module) check(ctx context.Context, c Configuration) error {
	return sharedvalues.Check(ctx, m.DB, c.Bindings)
}

// References are every Shared Value and bao:// reference the configuration
// names: its bindings, and what its env file and commands refer to.
func (c Configuration) References() map[string]string {
	out := map[string]string{}
	for k, v := range c.Bindings {
		out[k] = v
	}
	for k, v := range envReferences(c.EnvFile) {
		out["env "+k] = v
	}
	for name, command := range c.Commands {
		for k, v := range command.Env {
			if secretref.Is(v) {
				out["command "+name+" "+k] = strings.TrimSpace(v)
			}
		}
	}
	return out
}

// envReference is an env value without its quotes.
func envReference(value string) string {
	return strings.Trim(strings.TrimSpace(value), `"'`)
}

// envReferences are the env file's keys whose value is a bao:// reference.
func envReferences(env string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(env, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ref := envReference(value); ok && secretref.Is(ref) {
			out[strings.TrimSpace(strings.TrimPrefix(key, "export "))] = ref
		}
	}
	return out
}
