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
	"path"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/treesync"
)

// A Git Stack adopted from another tool (Komodo, Portainer) keeps running
// Compose in the directory its containers ran from: relative bind mounts
// such as ./data resolve there, and deploying from the projects directory
// instead would start them empty. The Server allows such directories with
// WMI_STACK_DIRS (agents) or Core's WMI_STACK_DIRS (its local engine).

// validateWorkingDirectory checks a Git Stack's working directory: a clean
// absolute Linux path ending with the run directory.
func validateWorkingDirectory(c Configuration) error {
	w := c.WorkingDirectory
	if w == "" {
		return nil
	}
	if !strings.HasPrefix(w, "/") || path.Clean(w) != w || w == "/" || len(w) > 1024 || strings.ContainsAny(w, "\x00\r\n\\") {
		return errors.New("The working directory is a clean absolute path on the Server, such as /etc/komodo/stacks/blog")
	}
	if c.Git != nil && c.Git.RunDirectory != "" && !strings.HasSuffix(w, "/"+c.Git.RunDirectory) {
		return fmt.Errorf("The working directory is where Compose runs, so it ends with the run directory %s", c.Git.RunDirectory)
	}
	if c.Git != nil && c.Git.Reclone {
		return errors.New("Reclone removes the directory, so it cannot be used with a working directory that holds the Stack's data")
	}
	return nil
}

// repositoryRoot is where a Git Stack with a working directory gets the
// commit's files: the working directory less the run directory.
func repositoryRoot(c Configuration) string {
	if c.Git == nil || c.Git.RunDirectory == "" {
		return c.WorkingDirectory
	}
	return strings.TrimSuffix(c.WorkingDirectory, "/"+c.Git.RunDirectory)
}

// allowedDirectory resolves dir (following symbolic links) and checks that
// it exists below one of the allowed directories.
func allowedDirectory(dir string, allowed []string) (string, error) {
	if len(allowed) == 0 {
		return "", errors.New("Writing a Git Stack's files into its working directory is not allowed on this server. Allow the directories adopted Stacks run in with WMI_STACK_DIRS (for example WMI_STACK_DIRS=/etc/komodo/stacks) and ReadWritePaths= for them in a systemd drop-in for the agent, such as deploy/wemanageit-agent-stack-dirs.conf, then restart it")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("The working directory %s does not exist on this server", dir)
	}
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "" || !filepath.IsAbs(a) {
			continue
		}
		base, err := filepath.EvalSymlinks(a)
		if err != nil || base == string(filepath.Separator) || base == "" {
			continue
		}
		if rel, err := filepath.Rel(base, real); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", fmt.Errorf("The working directory %s is not below a directory this server allows with WMI_STACK_DIRS (%s)", dir, strings.Join(allowed, ", "))
}

// allowedHostDirectory checks the working directory of a Stack of host
// files taken over in place, as allowedDirectory does for Git Stacks, and
// says what to allow when the Server does not allow it.
func allowedHostDirectory(dir string, allowed []string) (string, error) {
	if len(allowed) == 0 {
		return "", fmt.Errorf("This Server does not allow Stacks to run in %s. Allow it with WMI_STACK_DIRS=%s (install.sh --update-options --stack-dirs %s, or ReadWritePaths= in a systemd drop-in such as deploy/wemanageit-agent-stack-dirs.conf), then restart the agent", dir, dir, dir)
	}
	return allowedDirectory(dir, allowed)
}

// movedMount is a bind mount an existing container of the project has
// inside the directory it ran from.
type movedMount struct {
	Container, Source, Directory string
}

// checkMovedMounts refuses to run Compose for a project in dir while its
// existing containers ran from another directory and bind-mount paths
// inside it: recreating them from dir would mount empty paths instead.
// Paths inside relocated were copied to dir by Relocate Stack.
func (m *Module) checkMovedMounts(ctx context.Context, env []string, name, dir, relocated string) error {
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	run := func(args ...string) ([]byte, error) {
		cmd := command(ctx, "docker", args...)
		platform.IsolateCommand(cmd)
		cmd.Env = env
		cmd.Stderr = io.Discard
		return cmd.Output()
	}
	ids, err := run("ps", "--all", "--quiet", "--no-trunc", "--filter", "label=com.docker.compose.project="+name)
	if err != nil {
		return fmt.Errorf("Could not list the project's containers to check their directory: %w", err)
	}
	list := strings.Fields(string(ids))
	if len(list) == 0 {
		return nil
	}
	raw, err := run(append([]string{"inspect"}, list...)...)
	if err != nil {
		return fmt.Errorf("Could not inspect the project's containers to check their directory: %w", err)
	}
	var containers []struct {
		Name   string
		Config struct{ Labels map[string]string }
		Mounts []struct{ Type, Source string }
	}
	if err = json.Unmarshal(raw, &containers); err != nil {
		return fmt.Errorf("Could not read the project's containers: %w", err)
	}
	copied := func(old string) bool {
		if relocated == "" {
			return false
		}
		real, err := filepath.EvalSymlinks(relocated)
		return old == relocated || err == nil && old == real
	}
	var moved []movedMount
	for _, c := range containers {
		old := path.Clean(c.Config.Labels["com.docker.compose.project.working_dir"])
		if old == "." || old == "/" || filepath.ToSlash(filepath.Clean(dir)) == old || copied(old) {
			continue
		}
		for _, mount := range c.Mounts {
			if mount.Type == "bind" && (mount.Source == old || strings.HasPrefix(mount.Source, old+"/")) {
				moved = append(moved, movedMount{Container: strings.TrimPrefix(c.Name, "/"), Source: mount.Source, Directory: old})
			}
		}
	}
	if len(moved) == 0 {
		return nil
	}
	sources := []string{}
	for i, mv := range moved {
		if i == 3 {
			sources = append(sources, fmt.Sprintf("and %d more", len(moved)-3))
			break
		}
		sources = append(sources, mv.Source+" ("+mv.Container+")")
	}
	return fmt.Errorf("Not deployed: %s's containers run from %s and bind-mount %s. Deploying from %s would start them with empty paths instead. Set the Stack's working directory to %s (Configuration, Advanced), or move the data and remove the containers first", name, moved[0].Directory, strings.Join(sources, ", "), dir, moved[0].Directory)
}

// NoProjects explains a server without a directory for Git Stacks' files.
const NoProjects = "Git Stacks and repository files need a directory for their files on this server. Set WMI_PROJECTS=/var/lib/wemanageit-agent/projects in /etc/wemanageit/agent.env (or start the agent with -projects), then restart the agent; deploy/wemanageit-agent-projects.conf is a systemd drop-in that does this. A Stack adopted from a directory its containers already run in can keep that directory instead: set its working directory"

// workingDirectory is the working directory of a Git Stack's execution.
func workingDirectory(in execution) string {
	if in.Options == nil || in.Options.Configuration.Source != "git" {
		return ""
	}
	return in.Options.Configuration.WorkingDirectory
}

// materializeInPlace writes a Git Stack's commit into the repository root
// of its working directory, keeping everything the repository does not
// track, and returns the first Compose file's path.
func (m *Module) materializeInPlace(in execution, out io.Writer) (string, error) {
	c := in.Options.Configuration
	clean := path.Clean(in.File)
	if !composeFile.MatchString(in.File) || clean != in.File || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", errors.New("Invalid Compose file path")
	}
	root, err := allowedDirectory(repositoryRoot(c), m.StackDirs)
	if err != nil {
		return "", err
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer tree.Close()
	f, err := os.Open(in.Archive)
	if err != nil {
		return "", err
	}
	r, err := treesync.SyncInPlace(tree, projectManifest, in.Commit, f)
	f.Close()
	if err != nil {
		return "", err
	}
	switch {
	case r.Created:
		fmt.Fprintf(out, "Repository files written into %s (%d files); files it does not track were kept.\n", root, r.Files)
	case r.OldCommit == in.Commit:
		fmt.Fprintf(out, "Repository files in %s are at %s (%d files, %d removed).\n", root, short(in.Commit), r.Files, r.Removed)
	default:
		fmt.Fprintf(out, "Repository files in %s updated from %s to %s (%d files, %d removed); files it does not track were kept.\n", root, short(r.OldCommit), short(in.Commit), r.Files, r.Removed)
	}
	info, err := tree.Lstat(clean)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file in the repository", in.File)
	}
	if in.Environment.Security.Any() {
		values := map[string]string{}
		if b, err := tree.ReadFile(path.Join(path.Dir(clean), ".env")); err == nil {
			values = parseEnv(string(b))
		}
		if err := in.Environment.Security.CheckComposeProject(in.Environment.Name, in.Name, []string{in.Definition}, values); err != nil {
			return "", err
		}
	}
	return filepath.Join(root, filepath.FromSlash(clean)), nil
}

// RunningDirectory is the directory a Compose project's containers ran
// from (com.docker.compose.project.working_dir), or "" without containers.
func (m *Module) RunningDirectory(ctx context.Context, environmentID, project string) (string, error) {
	rows, err := m.inventory(ctx, environmentID, project)
	if err != nil {
		return "", err
	}
	for _, c := range rows {
		if dir := path.Clean(c.Labels["com.docker.compose.project.working_dir"]); dir != "." && path.IsAbs(dir) {
			return dir, nil
		}
	}
	return "", nil
}

// AdoptedDirectory is what adopting running directories did to one Stack.
type AdoptedDirectory struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	// Outcome is set, unchanged (it had one, or its containers run from
	// the projects directory), none (no containers) or failed.
	Outcome string `json:"outcome"`
	Message string `json:"message,omitempty"`
}

// adoptDirectories answers POST /api/stacks/working-directories: for every
// Git Stack without a working directory whose containers run from another
// directory, it shows that directory, and with {"apply":true} records it,
// so later deploys keep their relative bind mounts.
func (m *Module) adoptDirectories(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Apply bool `json:"apply"`
		// IDs limits it to these Stacks (Deploy From Git asks for one).
		IDs []string `json:"ids"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) > 500 {
		platform.Error(w, 400, "Name at most 500 Stacks")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text FROM stacks WHERE repository_id IS NOT NULL AND (cardinality($1::text[])=0 OR id::text=ANY($1)) ORDER BY name`, append([]string{}, in.IDs...))
	if err != nil {
		platform.Error(w, 500, "Could not load stacks")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		platform.Error(w, 500, "Could not load stacks")
		return
	}
	out := []AdoptedDirectory{}
	for _, id := range ids {
		s, err := m.load(r.Context(), id)
		if err != nil || s.Configuration.Source != "git" {
			continue
		}
		a := AdoptedDirectory{ID: s.ID, Name: s.Name, WorkingDirectory: s.Configuration.WorkingDirectory}
		if a.WorkingDirectory != "" {
			a.Outcome = "unchanged"
			out = append(out, a)
			continue
		}
		dir, err := m.RunningDirectory(r.Context(), s.EnvironmentID, s.Name)
		switch {
		case err != nil:
			a.Outcome, a.Message = "failed", "Could not read its containers: "+err.Error()
		case dir == "":
			a.Outcome = "none"
		case strings.Contains(dir, "/wemanageit-agent/projects/") || m.ProjectsDir != "" && strings.HasPrefix(filepath.ToSlash(dir), filepath.ToSlash(m.ProjectsDir)+"/"):
			a.Outcome, a.Message = "unchanged", "Its containers already run from the projects directory"
		default:
			c := s.Configuration
			c.WorkingDirectory = dir
			a.WorkingDirectory = dir
			if err := validateConfiguration(c, s.Definition); err != nil {
				a.Outcome, a.Message = "failed", err.Error()
				break
			}
			a.Outcome = "found"
			if in.Apply {
				raw, _ := json.Marshal(c)
				tag, err := m.DB.Exec(r.Context(), `UPDATE stacks SET configuration=$2,version=version+1,updated_at=now() WHERE id=$1 AND version=$3`, s.ID, m.Vault.Seal(string(raw)), s.Version)
				if err != nil || tag.RowsAffected() != 1 {
					a.Outcome, a.Message = "failed", "The Stack changed while recording its directory; try again"
					break
				}
				platform.Audit(m.DB, r, "stack.working-directory", s.ID, dir)
				a.Outcome = "set"
			}
		}
		out = append(out, a)
	}
	platform.JSON(w, 200, out)
}
