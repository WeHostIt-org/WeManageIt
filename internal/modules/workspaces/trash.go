package workspaces

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TrashEntry is a deleted item kept for its workspace's retention.
type TrashEntry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	ItemID    string    `json:"itemId"`
	Name      string    `json:"name"`
	Folder    string    `json:"folder"`
	DeletedBy string    `json:"deletedBy"`
	DeletedAt time.Time `json:"deletedAt"`
	// PurgeAt is when the entry is removed for good.
	PurgeAt time.Time `json:"purgeAt"`
}

// Trash snapshots an item into its workspace's trash inside the caller's
// transaction, before the caller deletes it. The snapshot keeps the stored
// row as it is, so encrypted scripts and secrets stay encrypted, and its
// description, tags and links, which resource metadata forgets once the
// item is gone.
func Trash(ctx context.Context, tx pgx.Tx, kind, id, actor string) error {
	info, ok := kinds[kind]
	if !ok {
		return errors.New("unknown item kind")
	}
	_, err := tx.Exec(ctx, `INSERT INTO workspace_trash(id,workspace_id,kind,item_id,name,folder_id,data,metadata,deleted_by)
 SELECT $1,t.workspace_id,$2,t.id,t.name,t.folder_id,to_jsonb(t),(SELECT to_jsonb(md) FROM resource_metadata md WHERE md.kind=$2 AND md.id=t.id::text),$4
 FROM `+info.table+` t WHERE t.id::text=$3`, platform.ID(), kind, id, actor)
	return err
}

// expire removes entries past their workspace's retention.
func (m *Module) expire(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `DELETE FROM workspace_trash t USING workspaces w WHERE w.id=t.workspace_id AND t.deleted_at<$1::timestamptz-make_interval(days=>w.trash_days) RETURNING t.kind,t.item_id::text`, m.now())
	if err != nil {
		return err
	}
	var gone [][2]string
	for rows.Next() {
		var kind, id string
		if rows.Scan(&kind, &id) == nil {
			gone = append(gone, [2]string{kind, id})
		}
	}
	rows.Close()
	for _, g := range gone {
		_, _ = m.DB.Exec(ctx, `DELETE FROM resource_metadata WHERE kind=$1 AND id=$2`, g[0], g[1])
	}
	return rows.Err()
}

func (m *Module) trash(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, viewer); !ok {
		return
	}
	_ = m.expire(r.Context())
	rows, err := m.DB.Query(r.Context(), `SELECT t.id,t.kind,t.item_id::text,t.name,COALESCE(f.name,''),t.deleted_by,t.deleted_at,t.deleted_at+make_interval(days=>w.trash_days)
 FROM workspace_trash t JOIN workspaces w ON w.id=t.workspace_id LEFT JOIN workspace_folders f ON f.id=t.folder_id
 WHERE t.workspace_id::text=$1 ORDER BY t.deleted_at DESC LIMIT 500`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the trash")
		return
	}
	defer rows.Close()
	out := []TrashEntry{}
	for rows.Next() {
		var e TrashEntry
		if err = rows.Scan(&e.ID, &e.Kind, &e.ItemID, &e.Name, &e.Folder, &e.DeletedBy, &e.DeletedAt, &e.PurgeAt); err != nil {
			platform.Error(w, 500, "Could not read the trash")
			return
		}
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}

// restore puts an item back with its ID, so its tags, runs and links
// return with it. A folder that no longer exists is dropped, and Schedules
// come back disabled so a missed run does not start on its own.
func (m *Module) restore(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Items); !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var kind, id, name string
	var data, metadata []byte
	err = tx.QueryRow(ctx, `SELECT kind,item_id::text,name,data,metadata FROM workspace_trash WHERE id::text=$1 AND workspace_id::text=$2 FOR UPDATE`, r.PathValue("entry"), r.PathValue("id")).Scan(&kind, &id, &name, &data, &metadata)
	if err != nil {
		platform.Error(w, 404, "Trash entry not found")
		return
	}
	info, ok := kinds[kind]
	if !ok {
		platform.Error(w, 500, "Unknown item kind in the trash")
		return
	}
	if kind == "schedule" {
		var ready bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE id::text=$1::jsonb->>'procedure_id' AND workspace_id::text=$2)
 OR EXISTS(SELECT 1 FROM flows WHERE id::text=$1::jsonb->>'flow_id' AND workspace_id::text=$2)`, string(data), r.PathValue("id")).Scan(&ready)
		if !ready {
			platform.Error(w, 409, "Restore what the Schedule runs first")
			return
		}
	}
	// The same SQL works for every kind: drop a vanished folder, disable
	// schedules, then rebuild the row from its snapshot. A snapshot taken
	// before the table had tenant_id (docs/TENANCY.md) gets the tenant
	// restoring it; jsonb_populate_record leaves keys a table lacks out.
	// Columns PostgreSQL works out itself (flows.platform_workspace) take no
	// value, so the insert names the others.
	owner := int64(tenant.Of(ctx))
	var columns, values string
	if err = tx.QueryRow(ctx, `SELECT string_agg(quote_ident(attname),',' ORDER BY attnum),string_agg('r.'||quote_ident(attname),',' ORDER BY attnum)
 FROM pg_attribute WHERE attrelid=$1::regclass AND attnum>0 AND NOT attisdropped AND attgenerated=''`, info.table).Scan(&columns, &values); err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	_, err = tx.Exec(ctx, `INSERT INTO `+info.table+`(`+columns+`) SELECT `+values+` FROM
 (SELECT jsonb_build_object('tenant_id',$3::bigint) || CASE WHEN EXISTS(SELECT 1 FROM workspace_folders WHERE id::text=$1::jsonb->>'folder_id') THEN $1::jsonb ELSE jsonb_set($1::jsonb,'{folder_id}','null') END d) x,
 jsonb_populate_record(NULL::`+info.table+`,CASE WHEN $2::text='schedule' THEN jsonb_set(x.d,'{enabled}','false') ELSE x.d END) r`, string(data), kind, owner)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "An item named "+name+" already exists in this workspace; rename or delete it first")
		return
	}
	if err != nil {
		platform.Error(w, 409, "Something this item refers to no longer exists, such as the account that owned it")
		return
	}
	if metadata != nil {
		if _, err = tx.Exec(ctx, `INSERT INTO resource_metadata SELECT * FROM jsonb_populate_record(NULL::resource_metadata,jsonb_build_object('tenant_id',$2::bigint) || $1::jsonb) ON CONFLICT DO NOTHING`, string(metadata), owner); err != nil {
			platform.Error(w, 500, "Could not restore the item's tags")
			return
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM workspace_trash WHERE id::text=$1`, r.PathValue("entry")); err != nil {
		platform.Error(w, 500, "Could not restore the item")
		return
	}
	if tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not restore the item")
		return
	}
	platform.Audit(m.DB, r, "workspace.item.restore", kind+":"+id, "success")
	list, err := m.catalogItems(r, r.PathValue("id"), kind, id)
	if err != nil || len(list) != 1 {
		platform.Error(w, 500, "Could not load the restored item")
		return
	}
	platform.JSON(w, 200, list[0])
}

// purge deletes a trash entry for good, with the item's tags.
func (m *Module) purge(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Items); !ok {
		return
	}
	var kind, id string
	err := m.DB.QueryRow(r.Context(), `DELETE FROM workspace_trash WHERE id::text=$1 AND workspace_id::text=$2 RETURNING kind,item_id::text`, r.PathValue("entry"), r.PathValue("id")).Scan(&kind, &id)
	if err != nil {
		platform.Error(w, 404, "Trash entry not found")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM resource_metadata WHERE kind=$1 AND id=$2`, kind, id)
	platform.Audit(m.DB, r, "workspace.item.purge", kind+":"+id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
