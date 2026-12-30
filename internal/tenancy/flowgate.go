package tenancy

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// Flows inside tenants (docs/FLOWS.md, "Inside a Tenant"): a run acts long
// after the request that saved it, so what the member may do is read again
// whenever it starts, goes on or calls Core.

type runKey struct{}

// AsRun marks ctx as a Flow run's own call into Core for the member it runs
// as. The gate then asks for no session, address or second factor: a run
// has none, and the member had them when they saved the Flow. Membership,
// role, sections, a suspended tenant and the API rate hold as for any call.
// Only code in Core can make such a context.
func AsRun(ctx context.Context) context.Context { return context.WithValue(ctx, runKey{}, true) }

func isRun(ctx context.Context) bool { return ctx.Value(runKey{}) == true }

// Operates reports whether a person may change what a section holds in
// tenant id now, as a member; support access never does.
func (m *Module) Operates(ctx context.Context, id tenant.ID, userID, section string) bool {
	st, err := m.load(tenant.AsPlatform(ctx), userID, "", "")
	if err != nil {
		return false
	}
	a, ok := st.pick(id.String())
	if !ok || a.Tenant != id || a.Support != nil || containsString(a.withheld, section) {
		return false
	}
	_, _, ok = a.decide(section, "operator")
	return ok
}

// Slug is tenant id's short name, which never changes.
func (m *Module) Slug(ctx context.Context, id tenant.ID) (string, error) {
	var slug string
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT slug FROM tenants WHERE id=$1`, int64(id)).Scan(&slug)
	return slug, err
}

// Named is tenant id's short name, name and status.
func (m *Module) Named(ctx context.Context, id tenant.ID) (slug, name, status string, err error) {
	err = m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT slug,name,status FROM tenants WHERE id=$1`, int64(id)).Scan(&slug, &name, &status)
	return slug, name, status, err
}

// UseSecret opens the Secret called name of tenant id for its own work.
func (m *Module) UseSecret(ctx context.Context, id tenant.ID, name string) (string, error) {
	ctx = tenant.AsPlatform(ctx)
	var row, sealed string
	err := m.DB.QueryRow(ctx, `SELECT id::text,value FROM tenant_secrets WHERE tenant_id=$1 AND name=$2`, int64(id), name).Scan(&row, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &secretMissing{name}
	}
	if err == nil {
		sealed, err = m.openSecret(ctx, id, row, sealed)
	}
	if err != nil {
		return "", errors.New("The secret " + name + " could not be read")
	}
	_, _ = m.DB.Exec(ctx, `UPDATE tenant_secrets SET used_at=now() WHERE id::text=$1`, row)
	return sealed, nil
}

// flowColumns: the Flows of a tenant, with their Schedules and routes, are
// in no workspace (flows.tenantWorkspace stands for one), so only the
// platform's rows are held to an existing workspace. The generated column
// carries the key that workspace_id had.
const flowColumns = `DO $$
DECLARE t text; c record;
BEGIN
 FOREACH t IN ARRAY ARRAY['flows','schedules','http_routes'] LOOP
  IF to_regclass(t) IS NULL OR to_regclass('workspaces') IS NULL
   OR NOT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass(t) AND attname='tenant_id' AND NOT attisdropped)
   OR EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass(t) AND attname='platform_workspace' AND NOT attisdropped) THEN CONTINUE; END IF;
  EXECUTE format('ALTER TABLE %I ADD COLUMN platform_workspace uuid GENERATED ALWAYS AS (CASE WHEN tenant_id=1 THEN workspace_id END) STORED REFERENCES workspaces(id)', t);
  FOR c IN SELECT k.conname FROM pg_constraint k JOIN pg_attribute a ON a.attrelid=k.conrelid AND k.conkey=ARRAY[a.attnum]
   WHERE k.conrelid=to_regclass(t) AND k.contype='f' AND a.attname='workspace_id' LOOP
   EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', t, c.conname);
  END LOOP;
 END LOOP;
END $$;`
