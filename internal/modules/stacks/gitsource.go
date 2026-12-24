package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"wemanageit/internal/modules/environments"
)

// GitSource is a Git Stack's repository: a saved Git repository, a branch
// (the repository's when empty) or a pinned commit, the directory Compose
// runs in, and its Compose files relative to that directory.
type GitSource struct {
	RepositoryID string   `json:"repositoryId"`
	Branch       string   `json:"branch"`
	Commit       string   `json:"commit"`
	RunDirectory string   `json:"runDirectory"`
	FilePaths    []string `json:"filePaths"`
	// Reclone removes the project directory before writing the commit's
	// files, instead of updating them in place.
	Reclone bool `json:"reclone"`
}

// Files returns the Compose files' paths in the repository.
func (g GitSource) Files() []string {
	out := make([]string, len(g.FilePaths))
	for i, f := range g.FilePaths {
		out[i] = path.Join(g.RunDirectory, f)
	}
	return out
}

type EnvFileRef struct {
	Path  string `json:"path"`
	Track bool   `json:"track"`
}

type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// Webhook settings: Auth is "" (the repository's provider), "github" or
// "gitlab"; ForceDeploy deploys even when the pushed commit is the one
// deployed.
type Webhook struct {
	Enabled     bool   `json:"enabled"`
	Auth        string `json:"auth"`
	ForceDeploy bool   `json:"forceDeploy"`
}

// GitCheckout is a commit of a Git Stack's repository that Core fetched:
// a local tar of its files and the contents of its Compose files.
type GitCheckout struct {
	Commit  string
	Branch  string
	Archive string
	Files   []string
	// EnvFiles are the env files asked for that the commit has, masked.
	EnvFiles []RecordFile
	Close    func()
}

// GitFetch fetches a Git Stack's commit; Core sets it (the git module).
type GitFetch func(ctx context.Context, g GitSource, envFiles []string, out io.Writer) (*GitCheckout, error)

var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	branchName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./-]{0,199}$`)
	commitSHA    = regexp.MustCompile(`^[a-fA-F0-9]{40}$`)
	relativePath = regexp.MustCompile(`^[A-Za-z0-9_.@+][A-Za-z0-9_./@+-]{0,239}$`)
)

// cleanRelative accepts a clean relative path that stays inside its
// directory.
func cleanRelative(p string) bool {
	return relativePath.MatchString(p) && path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../")
}

// validBranch matches the git module's branch rules.
func validBranch(b string) bool {
	return branchName.MatchString(b) && !strings.Contains(b, "..") && !strings.Contains(b, "//") && !strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".") && !strings.Contains(b, ".lock")
}

func validateGit(c Configuration) error {
	g := c.Git
	if g == nil {
		return errors.New("Choose the Git repository a Git Stack deploys from")
	}
	if len(c.Files) > 0 || len(c.HostFiles) > 0 {
		return errors.New("Git Stacks take their Compose files from the repository")
	}
	if !uuidPattern.MatchString(g.RepositoryID) {
		return errors.New("Choose a saved Git repository")
	}
	if g.Branch != "" && !validBranch(g.Branch) {
		return errors.New("Use a valid branch name, without refs/heads/")
	}
	if g.Commit != "" && !commitSHA.MatchString(g.Commit) {
		return errors.New("Pin a full 40-character commit SHA or leave it blank")
	}
	if g.RunDirectory != "" && !cleanRelative(g.RunDirectory) {
		return errors.New("The run directory is a clean path inside the repository, such as deploy or apps/site")
	}
	if len(g.FilePaths) < 1 || len(g.FilePaths) > 8 {
		return errors.New("Git Stacks use 1–8 Compose files")
	}
	seen := map[string]bool{}
	for _, f := range g.FilePaths {
		if !cleanRelative(f) || !composeFile.MatchString(path.Join(g.RunDirectory, f)) || seen[f] {
			return errors.New("Compose file paths are unique clean paths inside the run directory, such as compose.yaml")
		}
		seen[f] = true
	}
	if err := validateWorkingDirectory(c); err != nil {
		return err
	}
	if c.EnvFilePath != "" && !cleanRelative(c.EnvFilePath) {
		return errors.New("The env file path is a clean path inside the run directory, such as .env")
	}
	if len(c.AdditionalEnvFiles) > 8 {
		return errors.New("Use at most 8 additional env files")
	}
	for _, f := range c.AdditionalEnvFiles {
		if !cleanRelative(f.Path) || f.Path == c.envFilePath() || seen[f.Path] {
			return errors.New("Additional env files are clean paths inside the run directory, other than the env file path and Compose files")
		}
		seen[f.Path] = true
	}
	return nil
}

// envFilePath is where a Git Stack's environment is written.
func (c Configuration) envFilePath() string {
	if c.EnvFilePath == "" {
		return ".env"
	}
	return c.EnvFilePath
}

// validateCommon checks the settings every source shares.
func validateCommon(c Configuration) error {
	if len(c.Links) > 16 {
		return errors.New("Use at most 16 links")
	}
	for _, l := range c.Links {
		u, err := url.Parse(l.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(l.URL) > 2048 || len(l.Label) > 80 || strings.ContainsAny(l.Label+l.URL, "\x00\r\n") {
			return errors.New("Links are http or https addresses, with labels up to 80 characters")
		}
	}
	if c.Webhook != nil {
		if c.Source != "git" && (c.Webhook.Enabled || c.Webhook.ForceDeploy) {
			return errors.New("Webhooks deploy Git Stacks")
		}
		if c.Webhook.Auth != "" && c.Webhook.Auth != "github" && c.Webhook.Auth != "gitlab" {
			return errors.New("Authenticate webhooks as the repository's provider, GitHub or GitLab")
		}
	}
	if c.Source != "git" && (c.Git != nil || c.EnvFilePath != "" || len(c.AdditionalEnvFiles) > 0) {
		return errors.New("Repositories, env file paths and additional env files are for Git Stacks")
	}
	if c.Source != "git" && c.Source != "host" && c.WorkingDirectory != "" {
		return errors.New("A working directory is for Git Stacks and Stacks of host files")
	}
	if c.Source != "host" && len(c.HostEnvFiles) > 0 {
		return errors.New("Host env files are for Stacks of host files")
	}
	if c.PreBuild && c.Source != "git" && c.Source != "host" {
		return errors.New("Building images needs build contexts: use Git or host files")
	}
	return nil
}

// gitCompose prepares Compose for a Git Stack in its project directory:
// the Compose files' --file arguments, the environment written to its env
// file, and the env files. It returns the arguments and the run directory.
func gitCompose(c Configuration, project string, out io.Writer) ([]string, string, error) {
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	g := c.Git
	dir := g.RunDirectory
	if dir == "" {
		dir = "."
	}
	if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
		return nil, "", fmt.Errorf("The run directory %s is not a directory in the repository", g.RunDirectory)
	}
	regular := func(name string) bool {
		info, err := root.Lstat(path.Join(dir, name))
		return err == nil && info.Mode().IsRegular()
	}
	run := filepath.Join(project, filepath.FromSlash(dir))
	args := []string{}
	for _, f := range g.FilePaths {
		if !regular(f) {
			return nil, "", fmt.Errorf("%s is not a regular file in the repository", path.Join(g.RunDirectory, f))
		}
		args = append(args, "--file", filepath.Join(run, filepath.FromSlash(f)))
	}
	for _, f := range c.AdditionalEnvFiles {
		if !regular(f.Path) {
			return nil, "", fmt.Errorf("The additional env file %s is not a regular file in the repository", path.Join(g.RunDirectory, f.Path))
		}
		args = append(args, "--env-file", filepath.Join(run, filepath.FromSlash(f.Path)))
	}
	envPath := path.Join(dir, c.envFilePath())
	if c.EnvFile != "" {
		if err := root.MkdirAll(path.Dir(envPath), 0750); err != nil {
			return nil, "", err
		}
		if info, err := root.Lstat(envPath); err == nil && !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("%s is not a regular file", c.envFilePath())
		}
		f, err := root.OpenFile(envPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
		if err != nil {
			return nil, "", err
		}
		_, err = io.WriteString(f, c.EnvFile)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, "", err
		}
		_ = root.Chmod(envPath, 0600)
		fmt.Fprintf(out, "Environment written to %s.\n", c.envFilePath())
	}
	if info, err := root.Lstat(envPath); err == nil && info.Mode().IsRegular() {
		args = append(args, "--env-file", filepath.Join(project, filepath.FromSlash(envPath)))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	return args, run, nil
}

// deploySteps are the Compose commands a deploy runs before up: pull and
// build when asked, and down when the project is destroyed first.
// local deploys skip pre-pull and pre-build: the images on the server are
// the ones wanted.
func deploySteps(c Configuration, services []string, local bool) [][]string {
	steps := [][]string{}
	if c.PrePull && !local {
		steps = append(steps, append([]string{"pull"}, services...))
	}
	if c.PreBuild && !local {
		steps = append(steps, append([]string{"build"}, services...))
	}
	// Only a whole-stack deploy takes the project down first.
	if c.DestroyBeforeDeploy && len(services) == 0 {
		steps = append(steps, append([]string{"down"}, c.Arguments["down"]...))
	}
	return steps
}

// fetchGit fetches a Git Stack's commit for an execution on Core. skip
// reports a push of the deployed commit, which deploys nothing.
func (m *Module) fetchGit(ctx context.Context, in execution, out io.Writer) (*GitCheckout, bool, error) {
	if inAgent || m.GitFetch == nil {
		return nil, false, errors.New("Git Stacks are fetched by Core; this task has no repository files")
	}
	checkout, err := m.GitFetch(ctx, *in.Options.Configuration.Git, in.Options.Configuration.repositoryEnvFiles(), out)
	if err != nil {
		return nil, false, err
	}
	if len(checkout.Files) == 0 {
		checkout.Close()
		return nil, false, errors.New("The repository has none of the Stack's Compose files")
	}
	if in.Options.SkipUnchanged && in.StackID != "" && in.Action == "deploy" && m.DB != nil {
		var deployed string
		_ = m.DB.QueryRow(ctx, `SELECT git_commit FROM stacks WHERE id::text=$1`, in.StackID).Scan(&deployed)
		if deployed == checkout.Commit {
			checkout.Close()
			fmt.Fprintf(out, "Commit %s is already deployed, so nothing was deployed. Turn on Force Deploy to deploy pushes of the deployed commit.\n", short(checkout.Commit))
			return nil, true, nil
		}
	}
	return checkout, false, nil
}

// recordGit saves the commit a Git Stack was deployed at, with its first
// Compose file as the stack's definition, or the latest commit fetched.
func (m *Module) recordGit(ctx context.Context, id, commit, definition string, deployed bool) {
	if inAgent || m.DB == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if deployed {
		_, _ = m.DB.Exec(ctx, `UPDATE stacks SET definition=$2,git_commit=$3,git_latest=$3 WHERE id::text=$1`, id, m.Vault.Seal(definition), commit)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE stacks SET git_latest=$2 WHERE id::text=$1`, id, commit)
}

// RefreshGit fetches a Git Stack's branch and records its latest commit
// without deploying.
func (m *Module) RefreshGit(ctx context.Context, id, commit string, out io.Writer) error {
	s, err := m.load(ctx, id)
	if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil {
		return errors.New("Git Stack not found")
	}
	if m.GitFetch == nil {
		return errors.New("Git Stacks are fetched by Core")
	}
	g := *s.Configuration.Git
	if g.Commit == "" {
		g.Commit = commit
	}
	checkout, err := m.GitFetch(ctx, g, nil, out)
	if err != nil {
		return err
	}
	defer checkout.Close()
	m.recordGit(ctx, id, checkout.Commit, "", false)
	fmt.Fprintf(out, "Latest commit %s recorded. Nothing was deployed.\n", short(checkout.Commit))
	return nil
}

// GitStacks lists the Git Stacks deploying from a repository, for push
// fan-out and polling.
func (m *Module) GitStacks(ctx context.Context, repositoryID string) ([]Stack, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM stacks WHERE repository_id::text=$1 ORDER BY name`, repositoryID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []Stack{}
	for _, id := range ids {
		s, err := m.load(ctx, id)
		if err != nil {
			return nil, err
		}
		if s.Configuration.Source == "git" && s.Configuration.Git != nil {
			out = append(out, s)
		}
	}
	return out, nil
}

// GitCommits returns the commit a Git Stack was deployed at and the latest
// one fetched.
func (m *Module) GitCommits(ctx context.Context, id string) (deployed, latest string, err error) {
	err = m.DB.QueryRow(ctx, `SELECT git_commit,git_latest FROM stacks WHERE id::text=$1`, id).Scan(&deployed, &latest)
	return deployed, latest, err
}

// ExecuteAgentGit runs a Git Stack's task on an agent: archive holds the
// commit's files, options the Stack's settings with registry credentials.
func (m *Module) ExecuteAgentGit(ctx context.Context, action, name, file, commit, archive string, options []byte, environment environments.Environment, out io.Writer) error {
	var opts ExecutionOptions
	if json.Unmarshal(options, &opts) != nil || opts.Configuration.Source != "git" {
		return errors.New("Invalid Git Stack options")
	}
	raw, err := json.Marshal(execution{Action: action, Name: name, Environment: environment, Archive: archive, File: file, Commit: commit, Options: &opts})
	if err != nil {
		return err
	}
	return m.execute(ctx, raw, out)
}

// AllowedArgument reports whether a Stack accepts arg for a Compose action
// (build: the Stack has build contexts), for importers.
func AllowedArgument(action, arg string, build bool) bool {
	return validateArguments(action, []string{arg}, build) == nil
}

// RecordLatest records the latest commit a Git Stack's branch was seen at.
func (m *Module) RecordLatest(ctx context.Context, id, commit string) {
	m.recordGit(ctx, id, commit, "", false)
}

// repositoryEnvFiles are the env files a Git Stack reads from its
// repository, as repository paths.
func (c Configuration) repositoryEnvFiles() []string {
	if c.Git == nil {
		return nil
	}
	out := []string{}
	for _, f := range c.AdditionalEnvFiles {
		out = append(out, path.Join(c.Git.RunDirectory, f.Path))
	}
	return append(out, path.Join(c.Git.RunDirectory, c.envFilePath()))
}
