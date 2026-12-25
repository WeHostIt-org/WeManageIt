package containers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
	"wemanageit/internal/tenancy/workload"
)

// Which Shared Configuration values a container gets is kept here, by its
// Server and the ID its engine gave it. The label on the container is for
// people only: an image can carry it, and so can a container somebody made
// on the Server, and Core would then put any secret they name into it.

// recordBindings notes the values Core creates a container with. One
// without any needs no record.
func (m *Module) recordBindings(ctx context.Context, server, id, name string, bindings map[string]string) error {
	if len(bindings) == 0 {
		return nil
	}
	if m.DB == nil || server == "" {
		return errors.New("Shared value storage unavailable")
	}
	raw, _ := json.Marshal(bindings)
	_, err := m.DB.Exec(tenant.AsPlatform(ctx), `INSERT INTO container_bindings(environment_id,container_id,name,bindings) VALUES($1::uuid,$2,$3,$4)
 ON CONFLICT(environment_id,container_id) DO UPDATE SET name=EXCLUDED.name,bindings=EXCLUDED.bindings`, server, id, name, raw)
	if err != nil {
		return errors.New("Which shared values the container uses could not be recorded")
	}
	return nil
}

// RecordBindings is recordBindings for a container another module created,
// after whoever asked for it was checked (workspaces.NewBindings).
func (m *Module) RecordBindings(ctx context.Context, server, id, name string, bindings map[string]string) error {
	return m.recordBindings(ctx, server, id, name, bindings)
}

// recorder is what runContainer calls with the container it created.
func (m *Module) recorder(server string, in CreateInput) func(ctx context.Context, id string) error {
	return func(ctx context.Context, id string) error {
		return m.recordBindings(ctx, server, id, in.Name, in.Bindings)
	}
}

// create creates the container, checks that it runs the image the rules
// accepted (verify), and records its bindings. One that could not
// be recorded is removed again: a later update would lose its values.
func (in containerExecution) create(ctx context.Context, e *Engine, name string) (string, error) {
	id, err := createVerified(ctx, e, name, in.Config, in.content)
	if err != nil || in.record == nil {
		return id, err
	}
	if err = in.record(ctx, id); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = e.Call(undo, "DELETE", "/containers/"+id+"?force=false&v=false", nil)
		return "", err
	}
	return id, nil
}

// recorded are the bindings Core recorded on a Server, by container.
func (m *Module) recorded(ctx context.Context, server string) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	if m.DB == nil {
		return out, nil
	}
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT container_id,bindings FROM container_bindings WHERE environment_id::text=$1`, server)
	if err != nil {
		return nil, errors.New("Could not read which shared values containers use")
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var b map[string]string
		if err = rows.Scan(&id, &b); err != nil {
			return nil, errors.New("Could not read which shared values containers use")
		}
		out[id] = b
	}
	return out, rows.Err()
}

// inspectBound inspects a container and adds what Core recorded for it.
func (m *Module) inspectBound(ctx context.Context, e *Engine, server, id string) (*inspection, error) {
	in, err := inspectContainer(ctx, e, id)
	if err != nil {
		return nil, err
	}
	if m.DB == nil {
		return in, nil
	}
	err = m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT bindings FROM container_bindings WHERE environment_id::text=$1 AND container_id=$2`, server, in.ID).Scan(&in.bound)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, errors.New("Could not read which shared values the container uses")
	}
	return in, nil
}

// labelled are the bindings a container's label names, when it is valid.
func labelled(raw string) map[string]string {
	var out map[string]string
	if raw == "" || len(raw) > 32768 || json.Unmarshal([]byte(raw), &out) != nil || sharedvalues.Validate(out) != nil {
		return nil
	}
	return out
}

// unconfirmed are the bindings a container's label names and Core has no
// record of: made before Core kept one, or by somebody else. Core shows
// them to a person and gives the container no value until one saves them.
func (in *inspection) unconfirmed() map[string]string {
	if in.bound != nil || untrustedLabels(in) {
		return nil
	}
	return labelled(stringValue(object(in.Config["Labels"])[bindingsLabel]))
}

// ErrUnconfirmed refuses to make a container again whose shared values nobody
// confirmed.
var ErrUnconfirmed = errors.New("This container's label names Shared Configuration values, and WeManageIt has no record that it put them there. Open Edit, check them under Shared Values and save to confirm them; one deployed from Git needs a change of its declaration")

// readBindings fills in what Core recorded. The variables of a label nobody
// confirmed are left out too: their values are secrets.
func readBindings(in *inspection, out *CreateInput) {
	delete(out.Labels, bindingsLabel)
	out.Bindings = maps.Clone(in.bound)
	hidden := maps.Clone(in.unconfirmed())
	if hidden == nil {
		hidden = map[string]string{}
	}
	maps.Copy(hidden, in.bound)
	if len(hidden) == 0 {
		return
	}
	env := []string{}
	for _, entry := range out.Env {
		key, _, _ := strings.Cut(entry, "=")
		if _, bound := hidden[key]; !bound {
			env = append(env, entry)
		}
	}
	out.Env = env
}

// Bound is a container and the Shared Configuration values and references
// it gets, by variable.
type Bound struct {
	Name     string
	Bindings map[string]string
	// Unconfirmed: only its label says so.
	Unconfirmed bool
}

// SharedBindings lists the containers of a Server that get shared values,
// for Secrets Management's usage map. What Core recorded counts whatever
// the container's name and labels are; a label alone does not for one that
// looks like a tenant's.
func (m *Module) SharedBindings(ctx context.Context, environmentID string) ([]Bound, error) {
	rows, err := m.List(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	known, err := m.recorded(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	m.forgetBindings(ctx, environmentID, rows, known, m.ListLive)
	return sharedBindings(rows, known), nil
}

func sharedBindings(rows []map[string]any, known map[string]map[string]string) []Bound {
	out := []Bound{}
	for _, row := range rows {
		labels := map[string]string{}
		for k, v := range object(row["Labels"]) {
			labels[k] = stringValue(v)
		}
		names, _ := row["Names"].([]any)
		if len(names) == 0 {
			continue
		}
		b := Bound{Name: strings.TrimPrefix(stringValue(names[0]), "/")}
		if b.Bindings = known[stringValue(row["Id"])]; b.Bindings == nil {
			if workload.LabelsUntrusted(labels, b.Name) {
				continue
			}
			b.Bindings, b.Unconfirmed = labelled(labels[bindingsLabel]), true
		}
		if len(b.Bindings) > 0 {
			out = append(out, b)
		}
	}
	return out
}

var (
	createdLine  = regexp.MustCompile(`(?m)^Created container ([0-9a-f]{64})\.$`)
	replacedLine = regexp.MustCompile(`(?m)^Replacement container: ([0-9a-f]{64})\.$`)
)

// deployed is a container an execution made: what it was made with, and
// what the container it replaced said about itself.
type deployed struct {
	server, name, original string
	bindings, before       map[string]string
}

// confirmed says whether people named every binding of a container: in the
// request that made it, or in that of the container it replaced. What an
// update copied from a label counts only when that container is confirmed.
func confirmed(all map[string]deployed, id string, bindings map[string]string, depth int) bool {
	d, ok := all[id]
	if !ok || depth > 1000 {
		return false
	}
	copied := map[string]string{}
	for k, name := range bindings {
		if d.bindings[k] != name {
			return false
		}
		if d.original != "" && d.before[k] == name {
			copied[k] = name
		}
	}
	return len(copied) == 0 || confirmed(all, d.original, copied, depth+1)
}

// RecordDeployed records, once, the bindings of containers made before Core
// kept a record, as far as its own executions show that people asked for
// them. The rest wait for a person (unconfirmed).
func (m *Module) RecordDeployed(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.containers.schema'))`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO module_migrations VALUES('containers',1) ON CONFLICT DO NOTHING`)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT payload,output FROM jobs WHERE kind IN ('container.create','container.replace') AND state='succeeded' AND NOT scrubbed AND tenant_id=1`)
		if err != nil {
			return err
		}
		defer rows.Close()
		all := map[string]deployed{}
		for rows.Next() {
			var sealed, output string
			if err = rows.Scan(&sealed, &output); err != nil {
				return err
			}
			raw, err := m.Jobs.Vault.Open(sealed)
			var in containerExecution
			if err != nil || json.Unmarshal([]byte(raw), &in) != nil {
				continue // Under a key that is gone: a person confirms it.
			}
			d, line := deployed{server: in.Environment.ID, name: in.Input.Name, bindings: in.Input.Bindings}, createdLine
			if in.Original != nil {
				d.original, d.before, line = in.Original.ID, labelled(stringValue(object(in.Original.Config["Labels"])[bindingsLabel])), replacedLine
			}
			if found := line.FindAllStringSubmatch(output, -1); len(found) == 1 {
				all[found[0][1]] = d
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for id, d := range all {
			if len(d.bindings) == 0 || !confirmed(all, id, d.bindings, 0) {
				continue
			}
			names, _ := json.Marshal(d.bindings)
			if _, err = tx.Exec(ctx, `INSERT INTO container_bindings(environment_id,container_id,name,bindings) SELECT id,$2,$3,$4 FROM environments WHERE id::text=$1 ON CONFLICT DO NOTHING`, d.server, id, d.name, names); err != nil {
				return err
			}
		}
		return nil
	})
}

// forgetBindings removes the records of containers a Server no longer has.
// rows can be old: only when a container is missing there, live is asked,
// and only what it does not list goes.
func (m *Module) forgetBindings(ctx context.Context, server string, rows []map[string]any, known map[string]map[string]string, live func(context.Context, string) ([]map[string]any, error)) {
	ids := func(rows []map[string]any) []string {
		out := make([]string, len(rows))
		for i, row := range rows {
			out[i] = stringValue(row["Id"])
		}
		return out
	}
	listed := ids(rows)
	if m.DB == nil || !slices.ContainsFunc(slices.Collect(maps.Keys(known)), func(id string) bool { return !slices.Contains(listed, id) }) {
		return
	}
	now, err := live(ctx, server)
	if err != nil || len(now) == 0 {
		return
	}
	_, _ = m.DB.Exec(tenant.AsPlatform(ctx), `DELETE FROM container_bindings WHERE environment_id::text=$1 AND created_at<now()-interval '1 day' AND NOT (container_id=ANY($2))`, server, ids(now))
}
