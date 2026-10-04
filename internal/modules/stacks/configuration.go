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
)

type ComposeFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}
type Configuration struct {
	Source          string              `json:"source"`
	Files           []ComposeFile       `json:"files"`
	HostFiles       []string            `json:"hostFiles"`
	EnvFile         string              `json:"envFile"`
	Bindings        map[string]string   `json:"bindings"`
	Arguments       map[string][]string `json:"arguments"`
	IgnoredServices []string            `json:"ignoredServices"`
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
	if c.Source != "" && c.Source != "editor" && c.Source != "host" {
		return errors.New("Choose editor files or host files")
	}
	if c.Source == "host" {
		if len(c.HostFiles) < 1 || len(c.HostFiles) > 8 || len(c.Files) > 0 || definition != "" {
			return errors.New("Host stacks need 1–8 absolute host paths and no uploaded definitions")
		}
		for _, f := range c.HostFiles {
			if !strings.HasPrefix(f, "/") || path.Clean(f) != f || len(f) > 1024 || strings.ContainsAny(f, "\x00\r\n\\") {
				return errors.New("Host Compose files must use clean absolute Linux paths")
			}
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
	for _, name := range c.IgnoredServices {
		if !serviceName.MatchString(name) {
			return errors.New("Invalid ignored service name")
		}
	}
	for action, args := range c.Arguments {
		if err := validateArguments(action, args, c.Source == "host"); err != nil {
			return err
		}
	}
	return nil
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
			case "--no-deps", "--force-recreate", "--no-recreate", "--wait", "--no-build":
				allowed = action == "deploy" && !hasValue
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
	err := m.DB.QueryRow(ctx, `SELECT id,environment_id,name,definition,updated_at::text,configuration,version FROM stacks WHERE id=$1`, id).Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition, &s.Updated, &config, &s.Version)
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
	return s, err
}
func (m *Module) resolve(ctx context.Context, c Configuration) (map[string]string, error) {
	result := map[string]string{}
	if len(c.Bindings) == 0 {
		return result, nil
	}
	names := []string{}
	for _, name := range c.Bindings {
		names = append(names, name)
	}
	rows, err := m.DB.Query(ctx, `SELECT name,value FROM stack_values WHERE name=ANY($1)`, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var name, sealed string
		if err = rows.Scan(&name, &sealed); err != nil {
			return nil, err
		}
		v, err := m.Vault.Open(sealed)
		if err != nil {
			return nil, err
		}
		values[name] = v
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for key, name := range c.Bindings {
		v, ok := values[name]
		if !ok {
			return nil, fmt.Errorf("Shared value %s is missing", name)
		}
		result[key] = v
	}
	return result, nil
}
