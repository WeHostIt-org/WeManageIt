// Package actions stores TypeScript automation and runs it with Deno through
// Jobs & Executions, using credentials that exist only for the run.
package actions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

const (
	maxScript    = 256 << 10
	maxArguments = 16 << 10
)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Client returns editor declarations and the Deno runtime for the API client.
	Client func() (declarations, runtime string)
	// Deno is the Deno executable; APIBase is the Core URL Actions call back to.
	Deno    string
	APIBase string
	// DenoDir caches remote modules between runs.
	DenoDir string
	// Saved and Deleted tell people co-editing an Action about a new
	// version or its deletion.
	Saved   func(id string, version int, by string)
	Deleted func(id, by string)
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
	// Engine connects to a Docker server and Pull pulls an image onto it
	// with matching registry credentials, for container runtimes.
	Engine func(ctx context.Context, environmentID string) (*containers.Engine, error)
	Pull   func(ctx context.Context, environmentID, image string, out io.Writer) error

	versionOnce sync.Once
	version     string
}

type Run struct {
	ID              string     `json:"id"`
	State           string     `json:"state"`
	Actor           string     `json:"actor"`
	CancelRequested bool       `json:"cancelRequested"`
	CreatedAt       time.Time  `json:"createdAt"`
	StartedAt       *time.Time `json:"startedAt"`
	FinishedAt      *time.Time `json:"finishedAt"`
}
type Summary struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	FolderID    *string   `json:"folderId"`
	Runtime     string    `json:"runtime"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UpdatedBy   string    `json:"updatedBy"`
	LastRun     *Run      `json:"lastRun"`
}
type Action struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId"`
	FolderID    *string        `json:"folderId"`
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Version     int            `json:"version"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	UpdatedBy   string         `json:"updatedBy"`
	Script      string         `json:"script"`
	Arguments   map[string]any `json:"arguments"`
}
type Input struct {
	// WorkspaceID places a new Action; the default workspace when empty.
	// Moving an existing one goes through the workspace API.
	WorkspaceID string `json:"workspaceId"`
	// Runtime is deno (the default), sql, or a container runtime.
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Script      string         `json:"script"`
	Arguments   map[string]any `json:"arguments"`
	Version     int            `json:"version"`
}
type RunInput struct {
	Version   int            `json:"version"`
	Arguments map[string]any `json:"arguments"`
}

// RuntimeInfo is what the editor needs: the Deno declarations and version,
// and the runtimes and SQL databases Actions can use.
type RuntimeInfo struct {
	Declarations string    `json:"declarations"`
	DenoVersion  string    `json:"denoVersion"`
	Runtimes     []Runtime `json:"runtimes"`
	Dialects     []string  `json:"dialects"`
}
type payload struct {
	ActionID  string         `json:"actionId"`
	Name      string         `json:"name"`
	Runtime   string         `json:"runtime,omitempty"`
	Settings  Settings       `json:"settings"`
	Script    string         `json:"script"`
	Arguments map[string]any `json:"arguments"`
	UserID    string         `json:"userId"`
	// Job is set when the run starts.
	Job string `json:"-"`
}

const schema = `
CREATE TABLE IF NOT EXISTS actions (
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 script text NOT NULL, arguments jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT ''
);
ALTER TABLE actions ADD COLUMN IF NOT EXISTS workspace_id uuid NOT NULL DEFAULT '` + workspaces.DefaultID + `',
 ADD COLUMN IF NOT EXISTS folder_id uuid;
ALTER TABLE actions ADD COLUMN IF NOT EXISTS runtime text NOT NULL DEFAULT 'deno',
 ADD COLUMN IF NOT EXISTS settings jsonb NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS action_tokens (
 job_id uuid PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE, digest text NOT NULL UNIQUE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at timestamptz NOT NULL
);
`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, client func() (string, string)) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.actions.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Client: client, Deno: "deno", DenoDir: filepath.Join(os.TempDir(), "wemanageit-deno")}
	queue.Handle("action.run", m.execute)
	return m, nil
}

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// VerifyToken authenticates a running Action. The token is valid only while its
// job runs without a cancellation request and its user remains an active admin.
func (m *Module) VerifyToken(ctx context.Context, token string) (platform.User, bool) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id,u.username,u.role FROM action_tokens t JOIN jobs j ON j.id=t.job_id JOIN users u ON u.id=t.user_id
WHERE t.digest=$1 AND t.expires_at>now() AND j.state='running' AND NOT j.cancel_requested AND u.status='active' AND u.role='admin'`, digest(token)).Scan(&u.ID, &u.Username, &u.Role)
	return u, err == nil
}

// credentials issues the run's API token, valid only while the run lasts;
// done revokes it.
func (m *Module) credentials(ctx context.Context, p payload) (string, func(), error) {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return "", nil, err
	}
	secret := "wmia_" + hex.EncodeToString(token)
	expires := time.Now().Add(2 * time.Hour)
	if d, ok := ctx.Deadline(); ok {
		expires = d
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO action_tokens VALUES($1,$2,$3,$4)`, p.Job, digest(secret), p.UserID, expires); err != nil {
		return "", nil, errors.New("Could not issue Action credentials")
	}
	return secret, func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(cleanup, `DELETE FROM action_tokens WHERE job_id=$1`, p.Job)
	}, nil
}

// publicURL is the address containers call the API at: the public URL from
// the authentication settings, or Core's own address.
func (m *Module) publicURL(ctx context.Context) string {
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	if public = strings.TrimRight(strings.TrimSpace(public), "/"); public != "" {
		return public
	}
	return strings.TrimRight(m.APIBase, "/")
}

// DenoVersion reports the configured Deno, or "" when it cannot be started.
func (m *Module) DenoVersion() string {
	m.versionOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, m.Deno, "--version").Output()
		if err == nil {
			m.version = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		}
	})
	return m.version
}

// execute runs one Action. Cancellation or timeout kills Deno's process group,
// including commands started with wmi.run().
func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return errors.New("Invalid Action payload")
	}
	p.Job = jobs.Current(ctx)
	rt, ok := RuntimeByID(p.Runtime)
	if p.Runtime == "" {
		rt, ok = Runtimes[0], true
	}
	if !ok {
		return errors.New("Unknown Action runtime " + p.Runtime)
	}
	switch rt.Kind {
	case "sql":
		return m.runSQL(ctx, p, out)
	case "container":
		token, done, err := m.credentials(ctx, p)
		if err != nil {
			return err
		}
		defer done()
		env, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, p.Settings.Env)
		if err != nil {
			return err
		}
		args, _ := json.Marshal(p.Arguments)
		vars := []string{"WMI_API_URL=" + m.publicURL(ctx), "WMI_TOKEN=" + token, "WMI_ARGS=" + string(args)}
		for k, v := range env {
			vars = append(vars, k+"="+v)
		}
		fmt.Fprintf(out, "Running Action %q with %s\n", p.Name, rt.Label)
		return m.runContainer(ctx, rt, p, vars, out)
	}
	deno, err := exec.LookPath(m.Deno)
	if err != nil {
		return errors.New("Deno is not installed on Core. Install Deno 2 or set DENO_BIN.")
	}
	dir, err := os.MkdirTemp("", "wmi-action-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	_, runtime := m.Client()
	files := map[string]string{"wmi.js": runtime, "action.ts": p.Script, "main.ts": "import \"./wmi.js\";\nawait import(\"./action.ts\");\n"}
	for name, content := range files {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			return err
		}
	}
	secret, done, err := m.credentials(ctx, p)
	if err != nil {
		return err
	}
	defer done()
	args, _ := json.Marshal(p.Arguments)
	if err = os.MkdirAll(m.DenoDir, 0700); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, deno, "run", "--quiet", "--no-prompt", "--no-config", "--no-lock",
		"--allow-net", "--allow-run", "--allow-env=WMI_API_URL,WMI_TOKEN,WMI_ARGS",
		"--allow-read="+dir, "--allow-write="+dir, "main.ts")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DENO_DIR=" + m.DenoDir, "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1",
		"WMI_API_URL=" + strings.TrimRight(m.APIBase, "/"), "WMI_TOKEN=" + secret, "WMI_ARGS=" + string(args)}
	for _, name := range []string{"SystemRoot", "PATHEXT", "ComSpec", "windir", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA"} {
		if v := os.Getenv(name); v != "" { // Required by Deno on Windows development hosts.
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 5 * time.Second
	platform.IsolateCommand(cmd)
	fmt.Fprintf(out, "Running Action %q with %s\n", p.Name, m.DenoVersion())
	err = cmd.Run()
	if ctx.Err() != nil {
		return errors.New("Action stopped")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("Action exited with status %d", exit.ExitCode())
	}
	return err
}
