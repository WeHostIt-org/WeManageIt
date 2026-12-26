package git

import (
	"context"
	"crypto/x509"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Environments *environments.Module
	Stacks       *stacks.Module
	fetch        func(context.Context, Repo, Credential) (string, string, error)
	deploy       func(context.Context, string, string, environments.Environment, *environments.TLSCredentials, io.Writer) error
	head         func(context.Context, Repo, Credential) (string, error)
	// listHeads lists a repository's branches (tests replace it).
	listHeads func(context.Context, Repo, Credential) (map[string]bool, error)
	// Probe reads a Git Stack's directory on its Server, read-only, for
	// config drift (the agent, or Core's own engine); set by Core.
	Probe func(ctx context.Context, environmentID string, in agentprotocol.StackDriftRequest) (agentprotocol.StackDriftResult, error)
	// Guard refuses manual changes to repositories managed only from Git.
	Guard platform.Guard
	// Pushed hears of a verified push to a repository's branch.
	Pushed func(ctx context.Context, repositoryID string)
}
type Account struct {
	// Kind is "" (a token), github-app or gitlab-project.
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Address  string `json:"address"`
	Username string `json:"username"`
	HasToken bool   `json:"hasToken"`
	HasCA    bool   `json:"hasCA"`
}
type Credential struct {
	Username string
	Token    string
	CA       string
	// Kind selects how tokens are obtained (see providers.go).
	Kind string `json:",omitempty"`
	// API overrides the provider's API address.
	API string `json:",omitempty"`
	// AppID, InstallationID and PrivateKey are a GitHub App's.
	AppID          string `json:",omitempty"`
	InstallationID string `json:",omitempty"`
	PrivateKey     string `json:",omitempty"`
	// ProjectID and AdminToken let WeManageIt manage a GitLab project's
	// access token (Token, TokenID, ExpiresAt).
	ProjectID  string `json:",omitempty"`
	AdminToken string `json:",omitempty"`
	TokenID    string `json:",omitempty"`
	ExpiresAt  string `json:",omitempty"`
	// Flow nodes' transport, never stored: Bearer sends Token as a bearer
	// token instead of Basic; Proxy sends HTTPS through Core's guarded
	// egress proxy; SSHProgram, with SSHEnv, is the program git runs as
	// ssh for ssh:// addresses (the Git node's bridge to Core's own SSH
	// connection).
	Bearer     bool     `json:"-"`
	Proxy      string   `json:"-"`
	SSHProgram string   `json:"-"`
	SSHEnv     []string `json:"-"`
}
type Repo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Provider      string `json:"provider"`
	AccountID     string `json:"accountId"`
	Branch        string `json:"branch"`
	Commit        string `json:"commit"`
	ComposePath   string `json:"composePath"`
	EnvironmentID string `json:"environmentId"`
	Project       string `json:"project"`
	Webhook       bool   `json:"webhook"`
	AutoDeploy    bool   `json:"autoDeploy"`
	// RepositoryFiles deploys with the commit's files in a project
	// directory on the server, so relative paths resolve.
	RepositoryFiles bool `json:"repositoryFiles"`
	// Remote is the address reduced to host/path (NormalizeRemote), the
	// same for records of the same remote; set on the list.
	Remote     string `json:"remote,omitempty"`
	Version    int    `json:"version"`
	LastCommit string `json:"lastCommit"`
	SyncedAt   string `json:"syncedAt"`
}

const repoColumns = `id,name,url,provider,COALESCE(account_id::text,''),branch,commit_pin,compose_path,COALESCE(environment_id::text,''),project,webhook,auto_deploy,version,last_commit,COALESCE(synced_at::text,''),repository_files`
const schema = `CREATE TABLE git_accounts(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,address text NOT NULL,username text NOT NULL,secret text NOT NULL);
CREATE TABLE git_repositories(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,provider text NOT NULL,account_id uuid REFERENCES git_accounts(id),branch text NOT NULL,commit_pin text NOT NULL,compose_path text NOT NULL,environment_id uuid REFERENCES environments(id),project text NOT NULL,webhook boolean NOT NULL DEFAULT false,auto_deploy boolean NOT NULL DEFAULT false,webhook_secret text NOT NULL DEFAULT '',owner_id uuid NOT NULL REFERENCES users(id),version int NOT NULL DEFAULT 1,last_commit text NOT NULL DEFAULT '',snapshot text NOT NULL DEFAULT '',synced_at timestamptz);
CREATE TABLE git_deliveries(repository_id uuid REFERENCES git_repositories(id) ON DELETE CASCADE,digest text NOT NULL,job_id uuid NOT NULL REFERENCES jobs(id),received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(repository_id,digest));`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, q *jobs.Module, e *environments.Module, s *stacks.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.git.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='git' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('git',1)`); err != nil {
			return nil, err
		}
	}
	// Version 2: deployments with the repository's files.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='git' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE git_repositories ADD COLUMN repository_files boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('git',2);`); err != nil {
			return nil, err
		}
	}
	// Version 3: Git Stacks. A repository a Stack deploys from cannot be
	// deleted; Stack webhook deliveries are deduplicated.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='git' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `UPDATE stacks SET repository_id=NULL WHERE repository_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM git_repositories g WHERE g.id=stacks.repository_id);
ALTER TABLE stacks ADD CONSTRAINT stacks_repository_fk FOREIGN KEY(repository_id) REFERENCES git_repositories(id) ON DELETE RESTRICT;
CREATE INDEX stacks_repository ON stacks(repository_id) WHERE repository_id IS NOT NULL;
CREATE TABLE git_stack_deliveries(stack_id uuid NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,digest text NOT NULL,job_id uuid NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(stack_id,digest));
INSERT INTO module_migrations VALUES('git',3);`); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: q, Environments: e, Stacks: s}
	if s != nil {
		s.GitFetch, s.GitRepository, s.GitPlace = m.FetchStack, m.StackRepository, m.StackPlace
	}
	return m, nil
}
func httpsAddress(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(raw, "\r\n\t\\ ") || strings.Contains(u.Path, "..") || u.RawPath != "" {
		return nil, errors.New("Use a direct HTTPS address without credentials, query, fragment or encoded path")
	}
	u.Host = strings.ToLower(u.Host)
	return u, nil
}
func validateRepo(r Repo) error {
	if strings.TrimSpace(r.Name) == "" || len(r.Name) > 80 {
		return errors.New("Repository name must contain 1–80 characters")
	}
	u, err := httpsAddress(r.URL)
	if err != nil {
		return err
	}
	if u.Path == "" || u.Path == "/" {
		return errors.New("Include the repository path in the URL")
	}
	switch r.Provider {
	case "github", "gitlab", "gitea", "forgejo", "bitbucket", "generic":
	default:
		return errors.New("Choose a supported provider")
	}
	if !ValidBranch(r.Branch) {
		return errors.New("Use a valid branch name, without refs/heads/ prefix")
	}
	if strings.HasPrefix(r.Branch, "refs/") {
		return errors.New("Use the short branch name")
	}
	if r.Commit != "" && !regexp.MustCompile(`^[a-fA-F0-9]{40}$`).MatchString(r.Commit) {
		return errors.New("Pin a full 40-character commit SHA or leave it blank")
	}
	if r.ComposePath != "" && !ValidPath(r.ComposePath) {
		return errors.New("Use a repository-relative Compose file path without traversal")
	}
	if (r.EnvironmentID == "") != (r.Project == "") {
		return errors.New("Select both a deployment environment and project name")
	}
	if r.Project != "" && (!regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`).MatchString(r.Project) || r.ComposePath == "") {
		return errors.New("Deployment requires a Compose path and lowercase project name")
	}
	if r.RepositoryFiles && r.Project == "" {
		return errors.New("Deploying with the repository's files needs a Compose path, environment and project")
	}
	if r.AutoDeploy && (!r.Webhook || r.EnvironmentID == "") {
		return errors.New("Automatic deployment requires a webhook and deployment target")
	}
	if r.Webhook && (r.Provider == "bitbucket" || r.Provider == "generic") {
		return errors.New("Webhooks currently support GitHub, GitLab, Gitea and Forgejo")
	}
	return nil
}

// ValidBranch accepts short branch names that cannot be read as Git
// options or refer to other refs.
func ValidBranch(b string) bool {
	return regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./-]{0,199}$`).MatchString(b) && !strings.Contains(b, "..") && !strings.Contains(b, "//") && !strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".") && !strings.Contains(b, ".lock")
}

// ValidPath accepts clean repository-relative paths that cannot be read as Git options.
func ValidPath(p string) bool {
	return len(p) <= 240 && regexp.MustCompile(`^[A-Za-z0-9_./-]+$`).MatchString(p) && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "-") && !strings.Contains(p, "..") && path.Clean(p) == p
}
func validateCredential(c Credential) error {
	if len(c.CA) > 256*1024 || strings.ContainsRune(c.Username+c.Token, 0) || len(c.Token) > 8192 || len(c.Username) > 200 || strings.ContainsAny(c.Username, "\r\n:") || strings.ContainsAny(c.Token, "\r\n") {
		return errors.New("Invalid username or access token")
	}
	switch c.Kind {
	case KindToken:
		if c.Token != "" && c.Username == "" {
			return errors.New("A username is required with a token")
		}
	case KindGitHubApp:
		if c.AppID == "" || c.InstallationID == "" || c.PrivateKey == "" {
			return errors.New("A GitHub App needs its app ID, installation ID and private key")
		}
		if _, err := appJWT(c.AppID, c.PrivateKey, time.Now()); err != nil {
			return err
		}
	case KindGitLab:
		if c.ProjectID == "" || c.AdminToken == "" {
			return errors.New("A managed GitLab token needs the project ID and a token allowed to manage its access tokens")
		}
	default:
		return errors.New("Unknown kind of account")
	}
	if c.API != "" {
		if _, err := httpsAddress(c.API); err != nil {
			return errors.New("Use an HTTPS API address")
		}
	}
	if c.CA != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.CA)) {
			return errors.New("Provide a PEM CA certificate")
		}
	}
	return nil
}
