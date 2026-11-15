package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/treesync"
)

// projectManifest records a project directory's commit and files.
const projectManifest = ".wmi-project.json"

var composeFile = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_./-]{0,511}$`)

// ExecuteTree runs a Compose action for a commit deployed with its files.
// archive is a local tar of the commit; file is the Compose file inside it.
// On Core's local engine the files go to ProjectsDir; on an agent, to the
// agent's -projects directory.
func (m *Module) ExecuteTree(ctx context.Context, action, name, definition, file, commit, archive string, environment environments.Environment, tls *environments.TLSCredentials, out io.Writer) error {
	raw, err := json.Marshal(execution{Action: action, Name: name, Definition: definition, Environment: environment, TLS: tls, Archive: archive, File: file, Commit: commit})
	if err != nil {
		return err
	}
	return m.execute(ctx, raw, out)
}

// ExecuteAgentTree runs a repository-files task on an agent: registry
// credentials come with the task because the agent cannot resolve them.
func (m *Module) ExecuteAgentTree(ctx context.Context, action, name, file, commit, archive string, dockerConfig []byte, environment environments.Environment, out io.Writer) error {
	raw, err := json.Marshal(execution{Action: action, Name: name, Environment: environment, Archive: archive, File: file, Commit: commit, RegistryConfig: dockerConfig})
	if err != nil {
		return err
	}
	return m.execute(ctx, raw, out)
}

// materialize brings the project directory to the execution's commit and
// returns the Compose file's absolute path. Files are rewritten in place,
// so containers that bind-mount them see the new content; files deleted
// upstream are removed; files the containers created are kept.
func (m *Module) materialize(in execution, out io.Writer) (string, error) {
	if workingDirectory(in) != "" {
		return m.materializeInPlace(in, out)
	}
	if m.ProjectsDir == "" {
		return "", errors.New(NoProjects)
	}
	clean := path.Clean(in.File)
	if !composeFile.MatchString(in.File) || clean != in.File || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", errors.New("Invalid Compose file path")
	}
	base, err := filepath.Abs(m.ProjectsDir)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(base, 0750); err != nil {
		return "", fmt.Errorf("Could not create the projects directory: %w", err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir := projectSubdir(in)
	if in.Options != nil && in.Options.Configuration.Git != nil && in.Options.Configuration.Git.Reclone {
		if err = root.RemoveAll(dir); err != nil {
			return "", fmt.Errorf("Could not remove the project directory to clone again: %w", err)
		}
		fmt.Fprintln(out, "Removed the project directory to clone the repository again.")
	}
	f, err := os.Open(in.Archive)
	if err != nil {
		return "", err
	}
	r, err := treesync.Sync(root, dir, projectManifest, in.Commit, f)
	f.Close()
	if err != nil {
		return "", err
	}
	full := filepath.Join(base, filepath.FromSlash(dir))
	switch {
	case r.Created:
		fmt.Fprintf(out, "Project files written to %s (%d files).\n", full, r.Files)
	case r.OldCommit == in.Commit:
		fmt.Fprintf(out, "Project files in %s are at %s (%d files, %d removed).\n", full, short(in.Commit), r.Files, r.Removed)
	default:
		fmt.Fprintf(out, "Project files in %s updated from %s to %s (%d files, %d removed).\n", full, short(r.OldCommit), short(in.Commit), r.Files, r.Removed)
	}
	info, err := root.Lstat(dir + "/" + clean)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file in the repository", in.File)
	}
	// Restrictions are checked again with the project's .env, which Compose
	// reads for interpolation.
	if in.Environment.Security.Any() {
		values := map[string]string{}
		if b, err := root.ReadFile(path.Join(dir, path.Dir(clean), ".env")); err == nil {
			values = parseEnv(string(b))
		}
		if err := in.Environment.Security.CheckComposeProject(in.Environment.Name, in.Name, []string{in.Definition}, values); err != nil {
			return "", err
		}
	}
	return filepath.Join(full, filepath.FromSlash(clean)), nil
}

// projectSubdir is the project's directory in ProjectsDir: Core keeps one
// per environment and project; an agent's belongs to its own server.
func projectSubdir(in execution) string {
	if in.Environment.ID != "" {
		return in.Environment.ID + "/" + in.Name
	}
	return in.Name
}

// projectDir is the absolute project directory materialize wrote.
func (m *Module) projectDir(in execution) string {
	if workingDirectory(in) != "" {
		real, _ := allowedDirectory(repositoryRoot(in.Options.Configuration), m.StackDirs)
		return real
	}
	base, _ := filepath.Abs(m.ProjectsDir)
	return filepath.Join(base, filepath.FromSlash(projectSubdir(in)))
}

func short(commit string) string {
	if commit == "" {
		return "an unknown commit"
	}
	return commit[:min(12, len(commit))]
}

// parseEnv reads KEY=value lines as Compose's .env does.
func parseEnv(text string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
			values[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return values
}
