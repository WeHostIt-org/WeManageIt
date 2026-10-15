// Package procedures coordinates existing operations without bypassing their job locks.
package procedures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Step struct {
	Action  string   `json:"action"`
	Targets []string `json:"targets"`
	Tags    []string `json:"tags"`
	Image   string   `json:"image,omitempty"`
	// Arguments are an action.run step's inputs for its Actions.
	Arguments map[string]any `json:"arguments,omitempty"`
}
type Stage struct {
	Name  string `json:"name"`
	Steps []Step `json:"steps"`
}
type Procedure struct {
	ID string `json:"id"`
	// WorkspaceID places a new Procedure (the default workspace when empty);
	// moving one goes through the workspace API.
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Version     int     `json:"version"`
	Stages      []Stage `json:"stages"`
	Webhook     bool    `json:"webhook"`
	HasSecret   bool    `json:"hasSecret"`
}
type Target struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Tags []string `json:"tags"`
}
type Preparer func(context.Context, string, string, string) (jobs.Prepared, error)
type Module struct {
	DB      *pgxpool.Pool
	Vault   *platform.Vault
	Jobs    *jobs.Module
	Prepare Preparer
	// Targets adds targets owned by other modules, such as checkouts.
	Targets func(context.Context) ([]Target, error)
	// PrepareAction prepares an action.run step: the Action's deployed
	// version with the step's arguments.
	PrepareAction func(ctx context.Context, id string, arguments map[string]any) (jobs.Prepared, error)
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// pluginTarget is a plugin step's target: its connection (empty for a
// plugin with one) and the plugin's own ID for it.
var pluginTarget = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})?\|[^|\s]{1,200}$`)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, prepare Preparer) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.procedures.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='procedures' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `CREATE TABLE procedures(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL,version integer NOT NULL DEFAULT 1,definition jsonb NOT NULL,webhook boolean NOT NULL DEFAULT false,webhook_secret text NOT NULL DEFAULT '',owner_id uuid NOT NULL REFERENCES users(id));
 CREATE TABLE procedure_deliveries(procedure_id uuid REFERENCES procedures(id) ON DELETE CASCADE,delivery text NOT NULL,digest text NOT NULL,job_id uuid NOT NULL REFERENCES jobs(id),PRIMARY KEY(procedure_id,delivery));
 INSERT INTO module_migrations VALUES('procedures',1);`); err != nil {
			return nil, err
		}
	}
	// Version 2: workspaces. The workspaces module adds their constraints.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='procedures' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE procedures ADD COLUMN workspace_id uuid NOT NULL DEFAULT '`+workspaces.DefaultID+`',
 ADD COLUMN folder_id uuid,ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
 INSERT INTO module_migrations VALUES('procedures',2);`); err != nil {
			return nil, err
		}
	}
	// Version 3: Pangolin moved into a plugin; its steps became the
	// plugin's, targeting "<connection>|<change or recovery>".
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='procedures' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if err = pluginSteps(ctx, tx); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('procedures',3)`); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, Prepare: prepare}, nil
}

// pluginSteps renames the steps Core ran for Pangolin to the Pangolin
// plugin's. A target whose change or recovery no longer exists is dropped.
func pluginSteps(ctx context.Context, tx pgx.Tx) error {
	tables := map[string]string{"pangolin.change": "pangolin_changes", "pangolin.recovery": "pangolin_recoveries"}
	steps := map[string]string{"pangolin.change": "plugin:wemanageit.pangolin:change", "pangolin.recovery": "plugin:wemanageit.pangolin:recovery"}
	for action, table := range tables {
		var present bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&present); err != nil {
			return err
		}
		if !present {
			tables[action] = ""
		}
	}
	rows, err := tx.Query(ctx, `SELECT id::text,definition FROM procedures WHERE definition::text LIKE '%"pangolin.%'`)
	if err != nil {
		return err
	}
	definitions := map[string][]Stage{}
	for rows.Next() {
		var id string
		var stages []Stage
		if err = rows.Scan(&id, &stages); err != nil {
			rows.Close()
			return err
		}
		definitions[id] = stages
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for id, stages := range definitions {
		for i := range stages {
			for j := range stages[i].Steps {
				s := &stages[i].Steps[j]
				table, ok := tables[s.Action]
				if !ok {
					continue
				}
				targets := []string{}
				for _, t := range s.Targets {
					if table == "" || !uuidPattern.MatchString(t) {
						continue
					}
					var conn string
					err := tx.QueryRow(ctx, `SELECT connection_id::text FROM `+table+` WHERE id=$1::uuid`, t).Scan(&conn)
					if err == nil {
						targets = append(targets, conn+"|"+t)
					} else if !errors.Is(err, pgx.ErrNoRows) {
						return err
					}
				}
				s.Action, s.Targets = steps[s.Action], targets
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE procedures SET definition=$2 WHERE id::text=$1`, id, stages); err != nil {
			return err
		}
	}
	return nil
}

func actionKind(action string) string {
	// A plugin's step (plugin:<plugin>:<step>) runs on that step's targets.
	if strings.HasPrefix(action, "plugin:") && strings.Count(action, ":") == 2 {
		return action
	}
	switch action {
	case "git.sync", "git.deploy":
		return "git"
	case "compose.validate", "compose.deploy", "compose.start", "compose.stop", "compose.down":
		return "stack"
	case "image.pull", "image.updates", "vulnerability.scan":
		return "environment"
	case "checkout.pull", "checkout.run":
		return "checkout"
	case "build.run":
		return "build"
	case "database.backup":
		return "database"
	case "backup.run", "backup.restoretest":
		return "backup-policy"
	case "backup.verify", "backup.replicate":
		return "backup-repository"
	case "action.run":
		return "action"
	}
	return ""
}
func validate(p Procedure) error {
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 80 || len(p.Description) > 1000 {
		return errors.New("Use a name up to 80 characters and a description up to 1000 characters")
	}
	if len(p.Stages) < 1 || len(p.Stages) > 16 {
		return errors.New("A procedure needs 1–16 stages")
	}
	total := 0
	for _, s := range p.Stages {
		if strings.TrimSpace(s.Name) == "" || len(s.Name) > 80 || len(s.Steps) < 1 || len(s.Steps) > 16 {
			return errors.New("Each stage needs a name and 1–16 actions")
		}
		for _, a := range s.Steps {
			total++
			if actionKind(a.Action) == "" {
				return errors.New("Unsupported procedure action")
			}
			if (len(a.Targets) == 0) == (len(a.Tags) == 0) || len(a.Targets) > 64 || len(a.Tags) > 16 {
				return errors.New("Choose explicit targets or an environment tag filter, not both")
			}
			seen := map[string]bool{}
			for _, id := range a.Targets {
				valid := uuidPattern.MatchString(id)
				if strings.HasPrefix(a.Action, "plugin:") {
					valid = pluginTarget.MatchString(id)
				}
				if !valid || seen[strings.ToLower(id)] {
					return errors.New("Target IDs must be unique UUIDs")
				}
				seen[strings.ToLower(id)] = true
			}
			for _, tag := range a.Tags {
				if strings.TrimSpace(tag) == "" || len(tag) > 80 {
					return errors.New("Tags must contain 1–80 characters")
				}
			}
			if a.Action == "image.pull" {
				if a.Image == "" || len(a.Image) > 512 || strings.ContainsAny(a.Image, " \r\n\t") {
					return errors.New("Image pull requires a valid public image reference")
				}
			} else if a.Image != "" {
				return errors.New("Only image pulls accept an image reference")
			}
			if a.Action != "action.run" && len(a.Arguments) > 0 {
				return errors.New("Only Action steps accept arguments")
			}
			if b, _ := json.Marshal(a.Arguments); len(b) > 16<<10 {
				return errors.New("Action step arguments must be 16 KiB or less")
			}
		}
	}
	if total > 64 {
		return errors.New("A procedure supports at most 64 actions")
	}
	return nil
}

func (m *Module) targets(ctx context.Context) ([]Target, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,name,'environment',tags FROM environments
 UNION ALL SELECT s.id,s.name || ' · ' || e.name,'stack',e.tags FROM stacks s JOIN environments e ON e.id=s.environment_id
 UNION ALL SELECT r.id,r.name,'git',COALESCE(e.tags,'{}'::text[]) FROM git_repositories r LEFT JOIN environments e ON e.id=r.environment_id ORDER BY 3,2,1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		var t Target
		if err = rows.Scan(&t.ID, &t.Name, &t.Kind, &t.Tags); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err = rows.Err(); err != nil || m.Targets == nil {
		return out, err
	}
	extra, err := m.Targets(ctx)
	return append(out, extra...), err
}

type plannedStage struct {
	Name    string          `json:"name"`
	Actions []jobs.Prepared `json:"actions"`
}
type plan struct {
	ProcedureID string         `json:"procedureId"`
	Version     int            `json:"version"`
	Stages      []plannedStage `json:"stages"`
}

func (m *Module) buildPlan(ctx context.Context, p Procedure) (plan, error) {
	out := plan{ProcedureID: p.ID, Version: p.Version, Stages: []plannedStage{}}
	if err := validate(p); err != nil {
		return out, err
	}
	targets, err := m.targets(ctx)
	if err != nil {
		return out, err
	}
	total := 0
	for _, s := range p.Stages {
		stage := plannedStage{Name: s.Name, Actions: []jobs.Prepared{}}
		resources := map[string]bool{}
		for _, step := range s.Steps {
			ids := []string{}
			for _, t := range targets {
				if t.Kind != actionKind(step.Action) {
					continue
				}
				match := false
				for _, id := range step.Targets {
					if strings.EqualFold(id, t.ID) {
						match = true
					}
				}
				if len(step.Tags) > 0 {
					match = true
					for _, tag := range step.Tags {
						found := false
						for _, actual := range t.Tags {
							if tag == actual {
								found = true
							}
						}
						if !found {
							match = false
						}
					}
				}
				if match {
					ids = append(ids, t.ID)
				}
			}
			if len(ids) == 0 || (len(step.Targets) > 0 && len(ids) != len(step.Targets)) {
				return out, fmt.Errorf("Stage %s: targets are missing or the tag filter matches nothing", s.Name)
			}
			for _, id := range ids {
				total++
				if total > 64 {
					return out, errors.New("Expanded procedure exceeds 64 operations; narrow the tag filters")
				}
				var prepared jobs.Prepared
				var err error
				if step.Action == "action.run" {
					if m.PrepareAction == nil {
						return out, errors.New("Action steps are unavailable")
					}
					prepared, err = m.PrepareAction(ctx, id, step.Arguments)
				} else {
					prepared, err = m.Prepare(ctx, step.Action, id, step.Image)
				}
				if err != nil {
					return out, fmt.Errorf("Stage %s: %w", s.Name, err)
				}
				if resources[prepared.Resource] {
					return out, fmt.Errorf("Stage %s targets the same execution resource more than once; put dependent operations in separate stages", s.Name)
				}
				resources[prepared.Resource] = true
				stage.Actions = append(stage.Actions, prepared)
			}
		}
		out.Stages = append(out.Stages, stage)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if len(raw) > 8*1024*1024 {
		return out, errors.New("Procedure snapshots exceed 8 MiB; split this workflow")
	}
	return out, nil
}
