package connresources

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Workspace encryption keys: each workspace seals its resources' secret
// fields with its own data key, itself sealed with Core's master key.
// Workspace admins rotate it; instance administrators may also import a
// key to match another installation. Rotation re-encrypts every sealed
// value of the workspace, in its resources and in its trash, in one
// transaction, and discards the old key.

// KeyStatus describes a workspace's key without revealing it.
type KeyStatus struct {
	Fingerprint string     `json:"fingerprint"`
	CreatedAt   time.Time  `json:"createdAt"`
	RotatedAt   *time.Time `json:"rotatedAt"`
	RotatedBy   string     `json:"rotatedBy"`
	// Values counts the sealed fields the key protects; Resources the
	// resources that hold them.
	Values    int `json:"values"`
	Resources int `json:"resources"`
	// CanRotate is for workspace admins; CanImport for administrators
	// acting as themselves.
	CanRotate bool `json:"canRotate"`
	CanImport bool `json:"canImport"`
}

// RotateInput replaces the key. Fingerprint is the key the caller saw, so
// a rotation someone else just made is not repeated by accident; Key, for
// administrators, imports 64 hexadecimal characters instead of generating
// a new key.
type RotateInput struct {
	Fingerprint string `json:"fingerprint"`
	Key         string `json:"key,omitempty"`
}

// RotateResult is the new key's status and how many values were
// re-encrypted.
type RotateResult struct {
	KeyStatus
	Reencrypted int `json:"reencrypted"`
}

var hexKey = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func (m *Module) status(ctx context.Context, workspace, role string) (KeyStatus, error) {
	if _, _, err := m.key(ctx, workspace); err != nil {
		return KeyStatus{}, err
	}
	var s KeyStatus
	err := m.DB.QueryRow(ctx, `SELECT fingerprint,created_at,rotated_at,rotated_by FROM workspace_keys WHERE workspace_id::text=$1`, workspace).
		Scan(&s.Fingerprint, &s.CreatedAt, &s.RotatedAt, &s.RotatedBy)
	if err != nil {
		return s, err
	}
	rows, err := m.DB.Query(ctx, `SELECT value FROM connection_resources WHERE workspace_id::text=$1`, workspace)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var value map[string]any
		if rows.Scan(&raw) != nil || json.Unmarshal(raw, &value) != nil {
			continue
		}
		n := 0
		for _, v := range value {
			if _, ok := sealedValue(v); ok {
				n++
			}
		}
		s.Values += n
		if n > 0 {
			s.Resources++
		}
	}
	s.CanRotate = role == "owner" || role == "admin"
	s.CanImport = workspaces.Caller(ctx).Role == "admin" && !workspaces.Delegated(ctx)
	return s, rows.Err()
}

func (m *Module) keyStatus(w http.ResponseWriter, r *http.Request) {
	role, ok := m.member(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	s, err := m.status(r.Context(), r.PathValue("id"), role)
	if err != nil {
		platform.Error(w, 500, "Could not read the workspace key")
		return
	}
	platform.JSON(w, 200, s)
}

// EachSecret opens every Credential's sealed fields one at a time, for
// Secrets Management's keyed fingerprints. The caller must not keep, log
// or return a value. References into other stores are not opened, and a
// field that cannot be decrypted is left out.
func (m *Module) EachSecret(ctx context.Context, visit func(id, field, value string)) error {
	rows, err := m.DB.Query(ctx, `SELECT id::text,workspace_id::text,value FROM connection_resources ORDER BY workspace_id`)
	if err != nil {
		return err
	}
	type item struct {
		id, workspace string
		value         map[string]any
	}
	list := []item{}
	for rows.Next() {
		var i item
		if err = rows.Scan(&i.id, &i.workspace, &i.value); err != nil {
			rows.Close()
			return err
		}
		list = append(list, i)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	keys := map[string]*platform.Vault{}
	for _, i := range list {
		for field, v := range i.value {
			sealed, ok := sealedValue(v)
			if !ok {
				continue
			}
			key, known := keys[i.workspace]
			if !known {
				if key, _, err = m.key(ctx, i.workspace); err != nil {
					key = nil
				}
				keys[i.workspace] = key
			}
			if key == nil {
				continue
			}
			if text, err := key.Open(sealed); err == nil {
				visit(i.id, field, text)
			}
		}
	}
	return nil
}

// reseal re-encrypts the sealed fields of a stored value; n counts them.
func reseal(value map[string]any, from, to *platform.Vault) (n int, err error) {
	for k, v := range value {
		sealed, ok := sealedValue(v)
		if !ok {
			continue
		}
		text, err := from.Open(sealed)
		if err != nil {
			return n, errors.New("A stored value could not be decrypted with the current key; nothing was changed")
		}
		value[k] = map[string]any{"$sealed": to.Seal(text)}
		n++
	}
	return n, nil
}

// resealTokens re-encrypts the workspace's OAuth2 tokens.
func resealTokens(ctx context.Context, tx pgx.Tx, workspace string, from, to *platform.Vault) (int, error) {
	rows, err := tx.Query(ctx, `SELECT s.resource_id::text,s.access,s.refresh FROM credential_state s JOIN connection_resources r ON r.id=s.resource_id
 WHERE r.workspace_id::text=$1 AND (s.access<>'' OR s.refresh<>'') FOR UPDATE OF s`, workspace)
	if err != nil {
		return 0, err
	}
	type row struct{ id, access, refresh string }
	var list []row
	for rows.Next() {
		var x row
		if err = rows.Scan(&x.id, &x.access, &x.refresh); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, x)
	}
	rows.Close()
	n := 0
	for _, x := range list {
		sealed := []string{x.access, x.refresh}
		for i, s := range sealed {
			if s == "" {
				continue
			}
			text, err := from.Open(s)
			if err != nil {
				return n, errors.New("A stored token could not be decrypted with the current key; nothing was changed")
			}
			sealed[i] = to.Seal(text)
			n++
		}
		if _, err = tx.Exec(ctx, `UPDATE credential_state SET access=$2,refresh=$3 WHERE resource_id::text=$1`, x.id, sealed[0], sealed[1]); err != nil {
			return n, err
		}
	}
	return n, nil
}

func (m *Module) rotate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	workspace := r.PathValue("id")
	role, ok := m.member(w, r, workspace)
	if !ok {
		return
	}
	if role != "owner" && role != "admin" {
		platform.Error(w, 403, "Workspace admins rotate the workspace key")
		return
	}
	var in RotateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	raw := make([]byte, 32)
	imported := strings.TrimSpace(in.Key) != ""
	if imported {
		if workspaces.Caller(ctx).Role != "admin" || workspaces.Delegated(ctx) {
			platform.Error(w, 403, "Only administrators import a workspace key")
			return
		}
		if !hexKey.MatchString(strings.TrimSpace(in.Key)) {
			platform.Error(w, 400, "A key is 64 hexadecimal characters")
			return
		}
		raw, _ = hex.DecodeString(strings.TrimSpace(in.Key))
	} else if _, err := rand.Read(raw); err != nil {
		platform.Error(w, 500, "Could not generate a key")
		return
	}
	next, err := platform.NewVault(raw)
	if err != nil {
		platform.Error(w, 500, "Could not use the key")
		return
	}
	if _, _, err = m.key(ctx, workspace); err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Resource storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	// The key row's lock waits for saves in progress, which hold it shared.
	var sealed, before string
	if err = tx.QueryRow(ctx, `SELECT key,fingerprint FROM workspace_keys WHERE workspace_id::text=$1 FOR UPDATE`, workspace).Scan(&sealed, &before); err != nil {
		platform.Error(w, 500, "Could not lock the workspace key")
		return
	}
	if in.Fingerprint != "" && in.Fingerprint != before {
		platform.Error(w, 409, "The key was rotated since you opened this page; reload it")
		return
	}
	if fingerprint(raw) == before {
		platform.Error(w, 400, "That is already the workspace key")
		return
	}
	current, err := m.open(ctx, sealed)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	total := 0
	resealRows := func(query, update string, trashed bool) error {
		rows, err := tx.Query(ctx, query, workspace)
		if err != nil {
			return err
		}
		type row struct {
			id  string
			raw []byte
		}
		var list []row
		for rows.Next() {
			var x row
			if err = rows.Scan(&x.id, &x.raw); err != nil {
				rows.Close()
				return err
			}
			list = append(list, x)
		}
		rows.Close()
		for _, x := range list {
			var doc map[string]any
			if err = json.Unmarshal(x.raw, &doc); err != nil {
				return err
			}
			// Trash entries keep the whole row; its value is under "value".
			target := doc
			if nested, ok := doc["value"].(map[string]any); ok && trashed {
				target = nested
			}
			n, err := reseal(target, current, next)
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			total += n
			encoded, _ := json.Marshal(doc)
			if _, err = tx.Exec(ctx, update, x.id, encoded); err != nil {
				return err
			}
		}
		return nil
	}
	if err = resealRows(`SELECT id::text,value FROM connection_resources WHERE workspace_id::text=$1 FOR UPDATE`,
		`UPDATE connection_resources SET value=$2 WHERE id::text=$1`, false); err == nil {
		err = resealRows(`SELECT id::text,data FROM workspace_trash WHERE workspace_id::text=$1 AND kind='resource' FOR UPDATE`,
			`UPDATE workspace_trash SET data=$2 WHERE id::text=$1`, true)
	}
	if err == nil {
		var n int
		n, err = resealTokens(ctx, tx, workspace, current, next)
		total += n
	}
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	after := fingerprint(raw)
	stored, err := m.wrap(ctx, m.Vault.Seal(hex.EncodeToString(raw)))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	u := workspaces.Caller(ctx)
	if _, err = tx.Exec(ctx, `UPDATE workspace_keys SET key=$2,fingerprint=$3,rotated_at=now(),rotated_by=$4 WHERE workspace_id::text=$1`,
		workspace, stored, after, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the new key")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "workspace.key.rotate", workspace, "success",
		map[string]string{"fingerprint": before}, map[string]any{"fingerprint": after, "reencrypted": total, "imported": imported}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not rotate the key")
		return
	}
	s, err := m.status(ctx, workspace, role)
	if err != nil {
		platform.Error(w, 500, "Could not read the workspace key")
		return
	}
	platform.JSON(w, 200, RotateResult{KeyStatus: s, Reencrypted: total})
}
