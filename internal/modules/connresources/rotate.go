package connresources

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// What Secrets Management needs to rotate one field of a Credential. The
// callers check who asks; a value is only for the rotation.

// ErrFieldChanged: the field no longer holds what the caller read.
var ErrFieldChanged = errors.New("someone else changed the Credential in the meantime")

var errFieldGone = errors.New("the Credential no longer keeps a value in this field")

// SealedFields names a Credential's fields that hold a value of their own,
// not a reference to one kept elsewhere.
func (m *Module) SealedFields(ctx context.Context, id string) ([]string, error) {
	s, err := scanResource(m.DB.QueryRow(ctx, `SELECT `+resourceColumns+resourceFrom+`WHERE r.id::text=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, nil
	}
	return s.Secrets, err
}

// Field opens one sealed field.
func (m *Module) Field(ctx context.Context, id, field string) (string, error) {
	s, err := scanResource(m.DB.QueryRow(ctx, `SELECT `+resourceColumns+resourceFrom+`WHERE r.id::text=$1`, id))
	if err != nil {
		return "", errFieldGone
	}
	sealed, ok := sealedValue(s.raw[field])
	if !ok {
		return "", errFieldGone
	}
	key, _, err := m.key(ctx, s.WorkspaceID)
	if err != nil {
		return "", err
	}
	text, err := key.Open(sealed)
	if err != nil {
		return "", errors.New("the Credential could not be decrypted")
	}
	return text, nil
}

// SetField replaces one sealed field if it still holds was. The Credential
// keeps everything else, and who may reach private networks with it.
func (m *Module) SetField(ctx context.Context, id, field, value, was, by string) error {
	var workspace string
	if m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM connection_resources WHERE id::text=$1`, id).Scan(&workspace) != nil {
		return errFieldGone
	}
	key, print, err := m.key(ctx, workspace)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The same order of locks as save and the rotation of the key.
		var current string
		if err := tx.QueryRow(ctx, `SELECT fingerprint FROM workspace_keys WHERE workspace_id::text=$1 FOR SHARE`, workspace).Scan(&current); err != nil || current != print {
			return errors.New("the workspace key was rotated at the same time")
		}
		var raw []byte
		var kind string
		if err := tx.QueryRow(ctx, `SELECT type,value FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2 FOR UPDATE`, id, workspace).Scan(&kind, &raw); err != nil {
			return errFieldGone
		}
		values := map[string]any{}
		if json.Unmarshal(raw, &values) != nil {
			return errFieldGone
		}
		sealed, ok := sealedValue(values[field])
		if !ok {
			return errFieldGone
		}
		if text, err := key.Open(sealed); err != nil || text != was {
			return ErrFieldChanged
		}
		values[field] = map[string]any{"$sealed": key.Seal(value)}
		if IsCredentialType(kind) {
			if checkCredential(credentialKind(kind), values, map[string]any{field: value}, true) != nil {
				return errors.New("the new value does not fit this kind of Credential")
			}
		}
		raw, _ = json.Marshal(values)
		if len(raw) > maxValue {
			return errors.New("the Credential would be over 64 KiB")
		}
		if _, err := tx.Exec(ctx, `UPDATE connection_resources SET value=$2,version=version+1,updated_at=now(),updated_by=$3 WHERE id::text=$1`, id, raw, by); err != nil {
			return errors.New("the Credential could not be saved")
		}
		// Tokens obtained with the old client secret are asked for again.
		if IsCredentialType(kind) && (credentialKind(kind) == "oauth2" && slices.Contains(oauthFields, field) || exchanges(kind)) {
			if _, err := tx.Exec(ctx, `UPDATE credential_state SET access='',refresh='',token_type='',expires_at=NULL,scope='',config='',status='',error='' WHERE resource_id::text=$1`, id); err != nil {
				return errors.New("the Credential could not be saved")
			}
		}
		if err := platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: by, Action: "resource.save", Resource: id, Outcome: "success", Category: "change",
			Details: map[string]any{"type": kind, "fields": []string{field}, "by": "rotation"}}); err != nil {
			return errors.New("the change could not be audited")
		}
		return nil
	})
}

// HTTPSignIn is the address and the Authorization header of an HTTP API
// Credential, for the user, hidden in the execution's output.
func (m *Module) HTTPSignIn(ctx context.Context, workspace, userID, job, name string) (base, authorization string, err error) {
	u, err := m.user(ctx, userID)
	if err != nil {
		return "", "", err
	}
	value, kind, err := m.Resolve(ctx, workspace, u, job, name)
	if err != nil {
		return "", "", err
	}
	if kind != "http" {
		return "", "", errors.New("Resource " + name + " is no HTTP API")
	}
	authorization = text(value, "authorization")
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, job, platform.SecretForms(authorization)...)
	}
	return text(value, "baseUrl"), authorization, nil
}
