package agents

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Servers that belong to a tenant (docs/TENANCY.md, "Servers a tenant
// enrols"). A key made for a tenant dedicates the server it enrols to it,
// and the server's identity names the tenant from then on: certificates of
// another tenant's are not accepted for it, and work for another tenant is
// refused even if an offer said otherwise.

// TenantRefused is a reason a tenant's server may not enrol now.
type TenantRefused struct{ Reason string }

func (e *TenantRefused) Error() string { return e.Reason }

// keyTenant checks the tenant a key is made for; 0 is the platform.
func (m *Module) keyTenant(ctx context.Context, t int64) error {
	if t == 0 {
		return nil
	}
	var ok bool
	if t == 1 || m.DB.QueryRow(asPlatform(ctx), `SELECT status<>'archived' FROM tenants WHERE id=$1`, t).Scan(&ok) != nil || !ok {
		return errors.New("Choose a tenant that is not archived")
	}
	return nil
}

// freeName gives a tenant's server a name nobody has yet. Names are shared
// by the whole installation, and saying that one is taken would tell a
// tenant what others call their servers.
func (m *Module) freeName(ctx context.Context, tx pgx.Tx, name *string, owner int64) error {
	if owner == 0 {
		return nil
	}
	base := []rune(*name)
	if len(base) > 60 {
		base = base[:60]
	}
	for n := 1; ; n++ {
		var taken bool
		if err := tx.QueryRow(asPlatform(ctx), `SELECT EXISTS(SELECT 1 FROM environments WHERE name=$1)`, *name).Scan(&taken); err != nil || !taken {
			return err
		}
		if n == 1 {
			var slug string
			if err := tx.QueryRow(asPlatform(ctx), `SELECT slug FROM tenants WHERE id=$1`, owner).Scan(&slug); err != nil {
				return err
			}
			if len(slug) > 14 {
				slug = slug[:14]
			}
			base = append(base, []rune(" "+slug)...)
			*name = string(base)
			continue
		}
		*name = string(base) + " " + strconv.Itoa(n)
	}
}

// TenantKey is an install command a tenant made that no server used yet.
type TenantKey struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// TenantKeys lists a tenant's unused install commands.
func (m *Module) TenantKeys(ctx context.Context, t int64) ([]TenantKey, error) {
	rows, err := m.DB.Query(asPlatform(ctx), `SELECT id::text,server_name,expires_at FROM agent_keys WHERE for_tenant=$1 AND NOT revoked AND expires_at>now() AND (max_uses=0 OR uses<max_uses) ORDER BY expires_at`, t)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]TenantKey{}, rows, pgx.RowToStructByPos[TenantKey])
}

// RevokeTenantKey revokes a tenant's own unused install command.
func (m *Module) RevokeTenantKey(ctx context.Context, t int64, id string) error {
	tag, err := m.DB.Exec(asPlatform(ctx), `UPDATE agent_keys SET revoked=true WHERE id::text=$1 AND for_tenant=$2 AND NOT revoked`, id, t)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	return err
}
