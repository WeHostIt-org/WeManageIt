package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"wemanageit/internal/platform"
)

// Core-managed connections (API 6, item 33; storage OS5). A Core feature,
// such as the Garage add-on, creates or updates a plugin connection with
// values the browser never sees, marked as managed by it, with metadata
// handlers read as ctx.connectionMeta (such as the bucket and key names to
// protect). People cannot change or remove it; the feature does, through
// these functions, after its own stepped-up confirmation. An add-on's
// loopback admin port is reached through its server's agent, with the
// manifest's "{admin} via {server}" egress and the agent field set here.

const managedSchema = `ALTER TABLE plugin_connections ADD COLUMN IF NOT EXISTS managed_by text NOT NULL DEFAULT '',ADD COLUMN IF NOT EXISTS meta jsonb NOT NULL DEFAULT '{}';`

// ManagedConnection is a connection a Core feature keeps.
type ManagedConnection struct {
	Plugin string
	Name   string
	Values map[string]string
	// Meta is what handlers read as ctx.connectionMeta.
	Meta map[string]string
	// ManagedBy names the feature, such as addon:garage:<installation>.
	ManagedBy string
}

// EnsureManagedConnection creates or updates the connection a feature
// manages for a plugin, audited as plugin.connection.create or
// plugin.connection by the feature for actor. It returns its ID.
func (m *Module) EnsureManagedConnection(ctx context.Context, actor platform.User, in ManagedConnection) (string, error) {
	if in.ManagedBy == "" || len(in.ManagedBy) > 200 || len(in.Meta) > 20 {
		return "", errors.New("A managed connection names the feature managing it, with up to 20 metadata values")
	}
	p, _, err := m.Plugin(ctx, in.Plugin)
	if err != nil {
		return "", err
	}
	if !p.Manifest.Connection.Multiple || p.Manifest.API < 6 {
		return "", errors.New(p.Manifest.Name + " cannot have connections managed by WeManageIt: that needs plugin API 6 and several connections")
	}
	var id string
	_ = m.DB.QueryRow(ctx, `SELECT id::text FROM plugin_connections WHERE plugin=$1 AND managed_by=$2`, p.ID, in.ManagedBy).Scan(&id)
	old := map[string]string{}
	if id != "" {
		old, _, _ = m.connectionValues(ctx, &p, id)
	}
	values, err := checkValues(p.Manifest.Connection.Fields, in.Values, old)
	if err == nil {
		err = checkRoutes(&p.Manifest, values)
	}
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(values)
	meta, _ := json.Marshal(in.Meta)
	name := strings.TrimSpace(in.Name)
	action := "plugin.connection"
	if id == "" {
		id, action = platform.ID(), "plugin.connection.create"
		_, err = m.DB.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,connection,managed_by,meta) VALUES($1,$2,$3,$4,$5,$6)`, id, p.ID, name, m.Vault.Seal(string(raw)), in.ManagedBy, meta)
	} else {
		_, err = m.DB.Exec(ctx, `UPDATE plugin_connections SET name=$3,connection=$4,meta=$5,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error='' WHERE plugin=$1 AND id::text=$2`,
			p.ID, id, name, m.Vault.Seal(string(raw)), meta)
		m.dropSessions(ctx, p.ID, id)
	}
	if err != nil {
		return "", errors.New("Could not save the managed connection: " + err.Error())
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: action, Resource: p.ID + "/" + id, Outcome: "success; managed by " + in.ManagedBy})
	return id, nil
}

// RemoveManagedConnection removes the connection a feature manages.
func (m *Module) RemoveManagedConnection(ctx context.Context, actor platform.User, plugin, managedBy string) error {
	var id string
	if err := m.DB.QueryRow(ctx, `DELETE FROM plugin_connections WHERE plugin=$1 AND managed_by=$2 AND managed_by<>'' RETURNING id::text`, plugin, managedBy).Scan(&id); err != nil {
		return errors.New("There is no such managed connection")
	}
	for _, q := range []string{`DELETE FROM plugin_event_sources WHERE plugin=$1 AND connection=$2`, `DELETE FROM plugin_scopes WHERE plugin=$1 AND connection=$2`,
		`DELETE FROM plugin_sessions WHERE plugin=$1 AND connection=$2`, `DELETE FROM plugin_connection_links WHERE plugin=$1 AND connection=$2`, `DELETE FROM plugin_reads WHERE plugin=$1 AND connection=$2`} {
		_, _ = m.DB.Exec(ctx, q, plugin, id)
	}
	m.unregisterAssets(ctx, plugin, id)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "plugin.connection.delete", Resource: plugin + "/" + id, Outcome: "success; managed by " + managedBy})
	return nil
}

// managedBy is the feature managing a connection, or "".
func (m *Module) managedBy(ctx context.Context, plugin, conn string) string {
	var by string
	_ = m.DB.QueryRow(ctx, `SELECT managed_by FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, plugin, conn).Scan(&by)
	return by
}

// connectionMeta is a managed connection's metadata.
func (m *Module) connectionMeta(ctx context.Context, plugin, conn string) map[string]string {
	out := map[string]string{}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT meta FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, plugin, conn).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}
