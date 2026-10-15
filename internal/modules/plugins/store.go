package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Plugin storage (API 3): a key-value store per plugin with versions for
// compare-and-set, and encrypted secrets. Both go when the plugin is
// uninstalled.
const storeSchema = `CREATE TABLE IF NOT EXISTS plugin_store(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,key text NOT NULL,value jsonb NOT NULL,
 version bigint NOT NULL DEFAULT 1,size integer NOT NULL DEFAULT 0,updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,key));
CREATE TABLE IF NOT EXISTS plugin_secrets(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,name text NOT NULL,value text NOT NULL,PRIMARY KEY(plugin,name));`

// Limits of a plugin's storage.
const (
	maxKey        = 200
	maxValue      = 1 << 20
	maxStore      = 64 << 20
	maxListResult = 1000
)

// Item is one stored value with its version.
type Item struct {
	Key     string          `json:"key"`
	Value   json.RawMessage `json:"value"`
	Version int64           `json:"version"`
}

var errStale = errors.New("The stored value changed since it was read")

func checkKey(key string) error {
	if key == "" || len(key) > maxKey || strings.ContainsAny(key, "\x00") {
		return errors.New("Store keys are 1-200 characters")
	}
	return nil
}

// StoreGet reads a value; nil when there is none.
func (m *Module) StoreGet(ctx context.Context, plugin, key string) (*Item, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	it := Item{Key: key}
	err := m.DB.QueryRow(ctx, `SELECT value,version FROM plugin_store WHERE plugin=$1 AND key=$2`, plugin, key).Scan(&it.Value, &it.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &it, err
}

// StorePut writes a value. A nil version writes unconditionally; 0 only
// when the key has no value; otherwise only when the stored version
// matches. It returns the new version.
func (m *Module) StorePut(ctx context.Context, plugin, key string, value json.RawMessage, version *int64) (int64, error) {
	if err := checkKey(key); err != nil {
		return 0, err
	}
	if !json.Valid(value) {
		return 0, errors.New("Store values must be JSON")
	}
	if len(value) > maxValue {
		return 0, errors.New("Store values are up to 1 MiB")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var used int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM plugin_store WHERE plugin=$1 AND key<>$2`, plugin, key).Scan(&used); err != nil {
		return 0, err
	}
	if used+int64(len(value)) > maxStore {
		return 0, errors.New("The plugin's storage is full (64 MiB)")
	}
	var next int64
	switch {
	case version == nil:
		err = tx.QueryRow(ctx, `INSERT INTO plugin_store(plugin,key,value,size) VALUES($1,$2,$3,$4)
 ON CONFLICT(plugin,key) DO UPDATE SET value=$3,size=$4,version=plugin_store.version+1,updated_at=now() RETURNING version`, plugin, key, value, len(value)).Scan(&next)
	case *version == 0:
		err = tx.QueryRow(ctx, `INSERT INTO plugin_store(plugin,key,value,size) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING version`, plugin, key, value, len(value)).Scan(&next)
	default:
		err = tx.QueryRow(ctx, `UPDATE plugin_store SET value=$3,size=$4,version=version+1,updated_at=now() WHERE plugin=$1 AND key=$2 AND version=$5 RETURNING version`,
			plugin, key, value, len(value), *version).Scan(&next)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errStale
	}
	if err != nil {
		return 0, err
	}
	return next, tx.Commit(ctx)
}

// StoreDelete removes a value; with a version, only that version.
func (m *Module) StoreDelete(ctx context.Context, plugin, key string, version *int64) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if version == nil {
		_, err := m.DB.Exec(ctx, `DELETE FROM plugin_store WHERE plugin=$1 AND key=$2`, plugin, key)
		return err
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM plugin_store WHERE plugin=$1 AND key=$2 AND version=$3`, plugin, key, *version)
	if err == nil && tag.RowsAffected() == 0 {
		return errStale
	}
	return err
}

// StoreList lists values whose keys start with prefix, in key order after
// the key after, up to limit (1000 at most).
func (m *Module) StoreList(ctx context.Context, plugin, prefix, after string, limit int) ([]Item, error) {
	if limit <= 0 || limit > maxListResult {
		limit = maxListResult
	}
	pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
	rows, err := m.DB.Query(ctx, `SELECT key,value,version FROM plugin_store WHERE plugin=$1 AND key LIKE $2 AND key>$3 ORDER BY key LIMIT $4`, plugin, pattern, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.Key, &it.Value, &it.Version); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SecretGet reads a plugin secret; "" when there is none.
func (m *Module) SecretGet(ctx context.Context, plugin, name string) (string, error) {
	if err := checkKey(name); err != nil {
		return "", err
	}
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT value FROM plugin_secrets WHERE plugin=$1 AND name=$2`, plugin, name).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return m.Vault.Open(sealed)
}

// SecretPut saves a plugin secret encrypted; an empty value removes it.
func (m *Module) SecretPut(ctx context.Context, plugin, name, value string) error {
	if err := checkKey(name); err != nil {
		return err
	}
	if len(value) > 64<<10 {
		return errors.New("Secrets are up to 64 KiB")
	}
	if value == "" {
		_, err := m.DB.Exec(ctx, `DELETE FROM plugin_secrets WHERE plugin=$1 AND name=$2`, plugin, name)
		return err
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO plugin_secrets(plugin,name,value) VALUES($1,$2,$3) ON CONFLICT(plugin,name) DO UPDATE SET value=$3`, plugin, name, m.Vault.Seal(value))
	return err
}
