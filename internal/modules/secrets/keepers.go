package secrets

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
)

// fieldSchema is migration 15: which field of a Credential a policy
// rotates. It is empty for secrets that are one value.
const fieldSchema = `
ALTER TABLE secret_rotation_policies ADD COLUMN field text NOT NULL DEFAULT '';
ALTER TABLE secret_rotation_runs ADD COLUMN field text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('secrets',15);`

// CredentialFields reads and replaces single fields of Credentials, which
// are sealed with their workspace's key.
type CredentialFields interface {
	SealedFields(ctx context.Context, id string) ([]string, error)
	Field(ctx context.Context, id, field string) (string, error)
	// SetField replaces the field if it still holds was.
	SetField(ctx context.Context, id, field, value, was, by string) error
}

// column is a table's column that keeps one secret, sealed with the master
// key, for a purpose when the table binds it to its row.
type column struct{ table, key, value, where, purpose, also string }

// columns are where the sources a rotation can write to keep the value.
var columns = map[string]column{
	SourceShared:        {table: "stack_values", key: "name", value: "value", where: "secret AND NOT reference", also: ",version=version+1"},
	"git_webhook":       {table: "git_repositories", key: "id::text", value: "webhook_secret", where: "webhook_secret<>''"},
	"webhook":           {table: "webhook_triggers", key: "id::text", value: "secret", where: "secret<>''", also: ",version=version+1"},
	"procedure_webhook": {table: "procedures", key: "id::text", value: "webhook_secret", where: "webhook_secret<>''"},
	"http_route":        {table: "http_routes", key: "id::text", value: "secret", where: "secret<>''", also: ",updated_at=now()"},
	"iac_webhook":       {table: "iac_projects", key: "id::text", value: "webhook_secret", where: "webhook_secret<>''", purpose: "iac.webhook", also: ",updated_at=now()"},
}

// canRotate says whether Core keeps a secret where a rotation can replace
// it.
func canRotate(x Secret) bool {
	if x.Gone || x.Reference {
		return false
	}
	_, ok := columns[x.Source]
	return ok || x.Source == SourceCredential
}

// rotationFields are the fields a policy chooses from; nil for a secret
// that is one value.
func (m *Module) rotationFields(ctx context.Context, x Secret) ([]string, error) {
	if x.Source != SourceCredential || m.Fields == nil {
		return nil, nil
	}
	return m.Fields.SealedFields(ctx, x.Ref)
}

// checkField checks what a policy rotates, and that its rotator fits it.
func (m *Module) checkField(ctx context.Context, x Secret, field string, how Rotator) error {
	if how.Info().SharedOnly && x.Source != SourceShared {
		return errors.New("Nobody would learn a generated value here. Choose a way that sets it at the other end too")
	}
	fields, err := m.rotationFields(ctx, x)
	switch {
	case err != nil:
		return errors.New("The Credential could not be read")
	case x.Source == SourceCredential && !slices.Contains(fields, field):
		return errors.New("Choose a field of the Credential that keeps a secret")
	case x.Source != SourceCredential && field != "":
		return errors.New("This secret has no fields")
	}
	return nil
}

// home names where a run's value is kept, for its steps.
func (r Run) home() string { return sourceLabel(r.Source) }

func (r Run) place() string {
	if r.Field != "" {
		return r.SecretName + ": " + r.Field
	}
	return r.SecretName
}

var errHomeGone = errors.New("the secret is no longer kept in Core")

// stored reads the value.
func (x *rotation) stored(ctx context.Context) (string, error) {
	if x.r.Source == SourceCredential {
		if x.Fields == nil {
			return "", errHomeGone
		}
		return x.Fields.Field(ctx, x.r.ref, x.r.Field)
	}
	c, ok := columns[x.r.Source]
	if !ok {
		return "", errHomeGone
	}
	return x.read(ctx, x.DB, c, "")
}

func (x *rotation) read(ctx context.Context, q querier, c column, lock string) (string, error) {
	var sealed string
	if err := q.QueryRow(ctx, `SELECT `+c.value+` FROM `+c.table+` WHERE `+c.key+`=$1 AND `+c.where+lock, x.r.ref).Scan(&sealed); err != nil {
		return "", errHomeGone
	}
	if c.purpose != "" {
		v, _, err := x.Vault.OpenFor(c.purpose, x.r.ref, sealed)
		return v, err
	}
	return x.Vault.Open(sealed)
}

// save replaces the value if it still is was.
func (x *rotation) save(ctx context.Context, value, was string) error {
	by := x.r.RequestedBy
	if by == "" {
		by = "system"
	}
	var err error
	if x.r.Source == SourceCredential {
		if x.Fields == nil {
			return errHomeGone
		}
		err = x.Fields.SetField(ctx, x.r.ref, x.r.Field, value, was, by)
	} else {
		c, ok := columns[x.r.Source]
		if !ok {
			return errHomeGone
		}
		err = pgx.BeginFunc(ctx, x.DB, func(tx pgx.Tx) error {
			now, err := x.read(ctx, tx, c, " FOR UPDATE")
			if err != nil {
				return err
			}
			if now != was {
				return errChanged
			}
			sealed := ""
			if c.purpose != "" {
				sealed = x.Vault.SealFor(c.purpose, x.r.ref, value)
			} else {
				sealed = x.Vault.Seal(value)
			}
			if _, err = tx.Exec(ctx, `UPDATE `+c.table+` SET `+c.value+`=$2`+c.also+` WHERE `+c.key+`=$1`, x.r.ref, sealed); err != nil {
				return errors.New("the new value could not be saved")
			}
			return nil
		})
	}
	if err == nil {
		_, _ = x.DB.Exec(ctx, `UPDATE secret_inventory SET changed_at=now() WHERE id::text=$1`, x.r.SecretID)
	}
	return err
}
