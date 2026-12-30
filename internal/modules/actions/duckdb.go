package actions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/modules/jobs"
)

// DuckDBRequest is a DuckDB run's script and who runs it.
type DuckDBRequest struct {
	Workspace string
	UserID    string
	Job       string
	// Token is the run's API token, and API where Core is reached.
	Token, API string
	// Dir is the run's folder: /work in a container, and a placeholder a
	// worker fills in.
	Dir       string
	Script    string
	Arguments map[string]any
}

// DuckDBPrepared is a script with what connects it to its workspace in
// front. Extensions says that it installs DuckDB extensions, which a
// container keeps in the volume at DuckDBExtensions.
type DuckDBPrepared struct {
	Script     string
	Extensions bool
}

const (
	// DuckDBExtensions is where a container keeps DuckDB's extensions. An
	// image may bring them there: they fill the volume when it is new.
	DuckDBExtensions = "/wmi-duckdb"
	duckdbVolume     = "wemanageit-duckdb-extensions"
)

// duckdb connects a DuckDB script to its workspace.
func (m *Module) duckdb(ctx context.Context, p *payload, token, dir string) error {
	if p.Runtime != "duckdb" || m.DuckDB == nil {
		return nil
	}
	out, err := m.DuckDB(ctx, DuckDBRequest{Workspace: p.Workspace, UserID: p.UserID, Job: p.Job, Token: token, API: m.PublicURL(ctx), Dir: dir, Script: p.Script, Arguments: p.Arguments})
	if err != nil {
		return err
	}
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, p.Job, token)
	}
	// A worker keeps the run's files elsewhere than a container.
	p.Script, p.extensions = strings.ReplaceAll(out.Script, "'/work/", "'"+dir+"/"), out.Extensions
	return nil
}

// RunDuckDB runs a script as part of the current execution, with the
// settings of a DuckDB Action (its server, image and isolation), and
// returns its result.
func (m *Module) RunDuckDB(ctx context.Context, actionID, script string, out io.Writer) (json.RawMessage, error) {
	job := jobs.Current(ctx)
	p := payload{ActionID: actionID, Script: script, Arguments: map[string]any{}}
	if m.DB.QueryRow(ctx, `SELECT name,runtime,settings,version FROM actions WHERE id::text=$1`, actionID).Scan(&p.Name, &p.Runtime, &p.Settings, &p.Version) != nil || p.Runtime != "duckdb" {
		return nil, errors.New("The DuckDB script was deleted or changed its language")
	}
	if p.Settings.Tag != "" {
		return nil, errors.New("A model's DuckDB runs on a Docker server; remove the worker tag from the script's settings")
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM action_results WHERE job_id::text=$1`, job); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	err = m.execute(ctx, raw, out)
	result, _ := m.Result(context.WithoutCancel(ctx), job)
	return result, err
}
