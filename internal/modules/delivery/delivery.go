// Package delivery moves workspace definitions — Actions, Flows, Apps,
// HTTP routes, Schedules, event Triggers and shared variables — through
// versions, Git, forks and promotion, under each workspace's protection
// rules and CI checks.
package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE item_versions(id uuid PRIMARY KEY,workspace_id uuid,kind text NOT NULL,item_id text NOT NULL,name text NOT NULL,number integer NOT NULL,
 message text NOT NULL DEFAULT '',spec text NOT NULL,hash text NOT NULL,author text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(kind,item_id,number));
CREATE INDEX item_versions_workspace ON item_versions(workspace_id,created_at DESC);
CREATE TABLE delivery_settings(workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 promotes_to uuid REFERENCES workspaces(id) ON DELETE SET NULL,protected boolean NOT NULL DEFAULT false,require_approvals integer NOT NULL DEFAULT 0,
 require_ci boolean NOT NULL DEFAULT false,restrict_forks boolean NOT NULL DEFAULT false,restrict_public_apps boolean NOT NULL DEFAULT false,
 restrict_public_links boolean NOT NULL DEFAULT false,bypass_users text[] NOT NULL DEFAULT '{}',bypass_groups text[] NOT NULL DEFAULT '{}',
 git_repository_id uuid REFERENCES git_repositories(id) ON DELETE SET NULL,git_path text NOT NULL DEFAULT '',git_push boolean NOT NULL DEFAULT false,
 git_pull boolean NOT NULL DEFAULT false,git_prune boolean NOT NULL DEFAULT false,git_interval integer NOT NULL DEFAULT 60,git_secret text NOT NULL DEFAULT '',
 git_commit text NOT NULL DEFAULT '',git_status text NOT NULL DEFAULT '',git_error text NOT NULL DEFAULT '',git_synced_at timestamptz,
 path_prefix text NOT NULL DEFAULT '',owner_id uuid REFERENCES users(id),version integer NOT NULL DEFAULT 1);
CREATE TABLE workspace_forks(fork_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,parent_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 base text NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE remote_instances(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,token text NOT NULL,ca text NOT NULL DEFAULT '',
 require_approvals integer NOT NULL DEFAULT 0,require_ci boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE promotions(id uuid PRIMARY KEY,source_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,target_id uuid REFERENCES workspaces(id) ON DELETE CASCADE,
 remote_id uuid REFERENCES remote_instances(id) ON DELETE CASCADE,remote_workspace text NOT NULL DEFAULT '',items jsonb NOT NULL,bundle text NOT NULL,
 baseline jsonb NOT NULL,message text NOT NULL DEFAULT '',run_as uuid REFERENCES users(id),status text NOT NULL DEFAULT 'open',reviews jsonb NOT NULL DEFAULT '[]',
 result jsonb,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),applied_at timestamptz,version integer NOT NULL DEFAULT 1);
CREATE INDEX promotions_target ON promotions(target_id,created_at DESC);
CREATE TABLE ci_tests(workspace_id uuid NOT NULL,kind text NOT NULL,name text NOT NULL,action_id uuid NOT NULL REFERENCES actions(id) ON DELETE CASCADE,
 PRIMARY KEY(workspace_id,kind,name,action_id));
CREATE TABLE ci_runs(id uuid PRIMARY KEY,workspace_id uuid NOT NULL,kind text NOT NULL,name text NOT NULL,hash text NOT NULL,number integer NOT NULL,
 action_id uuid NOT NULL,job_id uuid NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ci_runs_item ON ci_runs(workspace_id,kind,name,created_at DESC);
CREATE TABLE run_links(digest text PRIMARY KEY,job_id uuid NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL);
INSERT INTO module_migrations VALUES('delivery',1);`

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Git   *git.Module
	// Compliance lists what compliance policies hold against a promotion
	// (more gates).
	Compliance func(ctx context.Context, p Promotion) []string
	// API is Core's private API, for applying definitions through the same
	// checks as people.
	API http.Handler
	// PrepareAction starts CI test runs.
	PrepareAction func(ctx context.Context, id string, args map[string]any, loose bool) (actions.Starter, int, error)
	// Base is Core's public address.
	Base func(ctx context.Context) string
	// Interval is how often Git is polled at most (each workspace sets its
	// own interval).
	Interval time.Duration
	mu       sync.Mutex
	pushes   map[string]*time.Timer
	// PushDelay batches deployments into one commit (2 seconds).
	PushDelay time.Duration
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.delivery.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='delivery' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	// Version 2: a variable's version keeps no hash, which would tell a
	// guessed value.
	if _, err = tx.Exec(ctx, `WITH first AS (INSERT INTO module_migrations VALUES('delivery',2) ON CONFLICT DO NOTHING RETURNING 1) UPDATE item_versions SET hash='' WHERE kind='variable' AND EXISTS(SELECT 1 FROM first)`); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Interval: 10 * time.Second, pushes: map[string]*time.Timer{}, PushDelay: 2 * time.Second}, tx.Commit(ctx)
}

func (m *Module) Register(private, public *http.ServeMux) {
	m.registerVersions(private)
	m.registerSync(private, public)
	m.registerRules(private)
	m.registerForks(private)
	m.registerPromotions(private)
	m.registerCI(private)
	m.registerLinks(private, public)
}

type trustedKey struct{}
type messageKey struct{}

// trusted marks in-process calls made by delivery itself (promotions, Git
// pulls, forks): they pass production protection, which they enforce.
func trusted(ctx context.Context) context.Context {
	return context.WithValue(ctx, trustedKey{}, true)
}

func isTrusted(ctx context.Context) bool {
	v, _ := ctx.Value(trustedKey{}).(bool)
	return v
}

// withMessage gives the versions created by in-process calls a message.
func withMessage(ctx context.Context, message string) context.Context {
	return context.WithValue(ctx, messageKey{}, message)
}

// call runs a request against Core's API as user, in-process.
func (m *Module) call(ctx context.Context, user platform.User, method, path string, body, out any) error {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(platform.WithUser(ctx, user), method, "http://core"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		return errors.New(e.Error)
	}
	if out != nil && rec.Body.Len() > 0 {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}

// owner is an active administrator to act as.
func (m *Module) user(ctx context.Context, id string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND role='admin'`, id).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("whoever configured this is no longer an active administrator")
	}
	return u, nil
}
