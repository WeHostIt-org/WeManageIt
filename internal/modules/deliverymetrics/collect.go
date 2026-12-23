package deliverymetrics

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// change is a finished change of the ledger (internal/modules/changes).
type change struct {
	id, kind, label, resource, state string
	servers, stacks                  []string
	started, at                      time.Time
	job                              *string
}

// batch is how many changes one round takes over.
const batch = 1000

// collect copies finished deployments from the change ledger: one for each
// stack a change deployed. The ledger settles an execution shortly after it
// ends, so each round looks two days back again; a change is copied once.
func (m *Module) collect(ctx context.Context, s Settings) error {
	now := m.now()
	from := s.oldest(now)
	if s.collectedTo != nil && s.collectedTo.Add(-48*time.Hour).After(from) {
		from = s.collectedTo.Add(-48 * time.Hour)
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.kind,e.label,e.resource,e.state,e.servers::text[],e.stacks::text[],e.at,COALESCE(e.finished_at,e.at),e.job_id::text FROM change_events e
 WHERE e.class IN ('deploys','updates') AND e.state IN ('succeeded','failed') AND e.decision IN ('allowed','warned','approved','overridden') AND COALESCE(e.finished_at,e.at)>=$1
 AND NOT EXISTS(SELECT 1 FROM delivery_metric_deployments d WHERE d.key LIKE 'core:'||e.id::text||':%') ORDER BY COALESCE(e.finished_at,e.at),e.id LIMIT $2`, from, batch)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (change, error) {
		var c change
		err := row.Scan(&c.id, &c.kind, &c.label, &c.resource, &c.state, &c.servers, &c.stacks, &c.started, &c.at, &c.job)
		return c, err
	})
	if err != nil {
		return err
	}
	for _, c := range list {
		if err := m.copyChange(ctx, c); err != nil {
			return err
		}
	}
	if len(list) == batch {
		return nil // more next round
	}
	_, err = m.DB.Exec(ctx, `UPDATE delivery_metric_settings SET collected_to=$1`, now)
	return err
}

func (m *Module) copyChange(ctx context.Context, c change) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	name, _, _ := strings.Cut(c.label, " · ")
	name = clip(name, 120)
	server := ""
	if len(c.servers) > 0 {
		server = c.servers[0]
	}
	add := func(ref, name, stack, server, commit string) error {
		id, err := service(ctx, tx, ref, name, stack, server)
		if err != nil {
			return err
		}
		var tags []string
		if server != "" {
			if err = tx.QueryRow(ctx, `SELECT tags FROM environments WHERE id=$1`, server).Scan(&tags); err != nil && err != pgx.ErrNoRows {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO delivery_metric_deployments(id,service_id,key,environment,kind,label,at,state,job_id,commit) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(key) DO NOTHING`,
			platform.ID(), id, "core:"+c.id+":"+ref, environmentOf(tags), c.kind, clip(c.label, 300), c.at, c.state, c.job, commit)
		return err
	}
	for _, stack := range c.stacks {
		var on, stackName, commit string
		err := tx.QueryRow(ctx, `SELECT name,COALESCE(environment_id::text,'') FROM stacks WHERE id=$1`, stack).Scan(&stackName, &on)
		if err == pgx.ErrNoRows {
			// Deleted since: the change still says where it was.
			stackName, on = name, server
		} else if err != nil {
			return err
		}
		if c.state == "succeeded" {
			if err := tx.QueryRow(ctx, `SELECT commit FROM stack_deployments WHERE stack_id=$1 AND deployed_at BETWEEN $2 AND $3 ORDER BY id DESC LIMIT 1`,
				stack, c.started, c.at.Add(2*time.Minute)).Scan(&commit); err != nil && err != pgx.ErrNoRows {
				return err
			}
		}
		if err := add("stack:"+stack, stackName, stack, on, commit); err != nil {
			return err
		}
	}
	if len(c.stacks) == 0 {
		// A GitOps sync is its own service; anything else is named by its
		// title on its server.
		ref := "on:" + server + ":" + name
		if strings.HasPrefix(c.resource, "gitops:") {
			ref = c.resource
		}
		if err := add(clip(ref, 200), name, "", server, ""); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// service finds or adds the service of a ref. A renamed stack renames its
// service, unless someone named it here.
func service(ctx context.Context, tx pgx.Tx, ref, name, stack, server string) (string, error) {
	var id string
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if name == "" {
		name = "Unnamed"
	}
	err := tx.QueryRow(ctx, `INSERT INTO delivery_metric_services AS s(id,ref,name,stack_id,server_id) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(ref) DO UPDATE SET name=CASE WHEN s.named THEN s.name ELSE EXCLUDED.name END,server_id=EXCLUDED.server_id RETURNING id::text`, platform.ID(), ref, name, null(stack), null(server)).Scan(&id)
	return id, err
}

// environmentOf reads a server's env:<name> or stage:<name> tag.
func environmentOf(tags []string) string {
	for _, t := range tags {
		if k, v, ok := strings.Cut(strings.ToLower(t), ":"); ok && (k == "env" || k == "stage") && v != "" {
			return clip(v, 60)
		}
	}
	return ""
}

// findCommits reads when a few commits were made, from the stacks' own
// repositories. One that cannot be read after three tries has no lead time.
func (m *Module) findCommits(ctx context.Context) {
	if m.CommitTime == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (d.commit) d.commit,s.stack_id::text FROM delivery_metric_deployments d JOIN delivery_metric_services s ON s.id=d.service_id
 WHERE d.committed_at IS NULL AND d.commit<>'' AND d.tries<3 AND d.source_id IS NULL AND s.stack_id IS NOT NULL ORDER BY d.commit,d.at DESC LIMIT 5`)
	if err != nil {
		return
	}
	type want struct{ sha, stack string }
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (want, error) {
		var x want
		err := row.Scan(&x.sha, &x.stack)
		return x, err
	})
	if err != nil {
		return
	}
	for _, x := range list {
		at, url, err := m.CommitTime(ctx, x.stack, x.sha)
		if ctx.Err() != nil {
			return
		}
		if err != nil || at.IsZero() {
			_, err = m.DB.Exec(ctx, `UPDATE delivery_metric_deployments SET tries=tries+1 WHERE commit=$1 AND source_id IS NULL AND committed_at IS NULL`, x.sha)
		} else {
			_, err = m.DB.Exec(ctx, `UPDATE delivery_metric_deployments SET committed_at=$2,url=$3 WHERE commit=$1 AND source_id IS NULL AND committed_at IS NULL`, x.sha, at, link(url))
		}
		if err != nil {
			slog.WarnContext(ctx, "Delivery Metrics: could not keep a commit's time", "error", err)
		}
	}
}
