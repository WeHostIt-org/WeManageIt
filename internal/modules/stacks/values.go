package stacks

import (
	"net/http"
	"strings"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
)

// ownAdmin requires an administrator of the platform acting as themselves,
// as Secrets does: not a role somebody was raised to, a tenant's
// administrator or an AI client.
func ownAdmin(w http.ResponseWriter, r *http.Request) bool {
	ctx := r.Context()
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not manage shared values")
		return false
	}
	if tenant.Of(ctx) != tenant.Platform {
		platform.Error(w, 403, "This belongs to the platform")
		return false
	}
	if d, ok := platform.DelegationFrom(ctx); ok && d.Role != "admin" || platform.RaisedWithoutGrant(ctx) {
		platform.Error(w, 403, "This needs an administrator")
		return false
	}
	return platform.RequireRole(w, r, "admin")
}

func (m *Module) listValues(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT name,value,secret,reference,version FROM stack_values ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load shared values")
		return
	}
	defer rows.Close()
	type value struct {
		Name   string `json:"name"`
		Value  string `json:"value,omitempty"`
		Secret bool   `json:"secret"`
		// Reference values are bao:// references, shown: the reference is
		// not the secret.
		Reference bool `json:"reference"`
		Version   int  `json:"version"`
	}
	out := []value{}
	for rows.Next() {
		var v value
		var sealed string
		if rows.Scan(&v.Name, &sealed, &v.Secret, &v.Reference, &v.Version) != nil {
			platform.Error(w, 500, "Could not read values")
			return
		}
		if !v.Secret || v.Reference {
			v.Value, err = m.Vault.Open(sealed)
			if err != nil {
				platform.Error(w, 500, "Could not decrypt value")
				return
			}
		}
		out = append(out, v)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load values")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) saveValue(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in struct {
		Value  *string `json:"value"`
		Secret bool    `json:"secret"`
		// Reference stores a bao:// reference, read from OpenBao whenever
		// the value is used; it is always hidden like a secret.
		Reference bool `json:"reference"`
		Version   int  `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	if in.Reference {
		in.Secret = true
		if in.Value == nil {
			platform.Error(w, 400, "Give a reference that starts with bao://, azurekv:// or awssm://")
			return
		}
		ref, err := secretref.Parse(*in.Value)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		canonical := ref.String()
		in.Value = &canonical
	}
	if !variableName.MatchString(name) || (in.Value != nil && (len(*in.Value) > 16384 || strings.ContainsRune(*in.Value, 0))) {
		platform.Error(w, 400, "Use a valid variable name and value up to 16 KiB without NUL characters")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Value storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var version int
	if in.Version == 0 {
		if in.Value == nil {
			platform.Error(w, 400, "A value is required")
			return
		}
		err = tx.QueryRow(r.Context(), `INSERT INTO stack_values(name,value,secret,reference) VALUES($1,$2,$3,$4) RETURNING version`, name, m.Vault.Seal(*in.Value), in.Secret, in.Reference).Scan(&version)
	} else {
		var sealed string
		var secret, reference bool
		err = tx.QueryRow(r.Context(), `SELECT value,secret,reference FROM stack_values WHERE name=$1 AND version=$2 FOR UPDATE`, name, in.Version).Scan(&sealed, &secret, &reference)
		if err == nil {
			if (secret || reference != in.Reference) && !in.Secret && in.Value == nil {
				platform.Error(w, 400, "Provide a new value to convert a secret into a visible variable")
				return
			}
			if in.Value != nil {
				sealed = m.Vault.Seal(*in.Value)
			}
			err = tx.QueryRow(r.Context(), `UPDATE stack_values SET value=$2,secret=$3,reference=$4,version=version+1 WHERE name=$1 RETURNING version`, name, sealed, in.Secret, in.Reference).Scan(&version)
		}
	}
	if err != nil {
		platform.Error(w, 409, "Value changed or name already exists; reload first")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack-value.save',$2,'success')`, platform.CurrentUser(r).Username, name); err != nil {
		platform.Error(w, 500, "Could not audit value")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save value")
		return
	}
	platform.JSON(w, 200, map[string]int{"version": version})
}
func (m *Module) deleteValue(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.ValueInUse != nil {
		if err := m.ValueInUse(r.Context(), r.PathValue("name")); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Value storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `DELETE FROM stack_values WHERE name=$1 AND version=$2`, r.PathValue("name"), in.Version)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 409, "Value changed or was deleted; reload first")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack-value.delete',$2,'success')`, platform.CurrentUser(r).Username, r.PathValue("name")); err != nil {
		platform.Error(w, 500, "Could not audit value")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete value")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
