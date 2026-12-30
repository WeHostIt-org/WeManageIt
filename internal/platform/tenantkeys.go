package platform

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform/tenant"
)

// Data keys of tenants (docs/TENANCY.md, "Data keys"). What a tenant's
// people entrust to Core is sealed with that tenant's own key first and
// with the installation's (Vault) around it. The tenant's key is stored
// sealed by the Vault, bound to the tenant. So one tenant's value never
// opens as another's, whatever a bug or a changed row says; and once the
// key is deleted, no copy of the database's rows opens again, old backups
// that lack the key included. The outer seal is the Vault's, so replacing
// the master key moves everything as before.

const (
	tenantKeyPurpose = "tenancy.datakey"
	tenantSealed     = "tk1:"
)

// ErrTenantKey is a value of a tenant whose key was deleted, or of another
// tenant.
var ErrTenantKey = errors.New("this value cannot be opened: it belongs to another tenant or its key was deleted")

// TenantKeys seals values with their tenant's own data key.
type TenantKeys struct {
	DB    *pgxpool.Pool
	Vault *Vault
}

// key is t's data key, made at its first use when create is set.
func (k TenantKeys) key(ctx context.Context, t int64, create bool) (vaultKey, error) {
	ctx, id := tenant.AsPlatform(ctx), strconv.FormatInt(t, 10)
	const read = `SELECT wrapped FROM tenant_data_keys WHERE tenant_id=$1`
	var wrapped string
	err := k.DB.QueryRow(ctx, read, t).Scan(&wrapped)
	if errors.Is(err, pgx.ErrNoRows) && create {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return vaultKey{}, err
		}
		// An erased tenant gets no new key.
		if _, err := k.DB.Exec(ctx, `INSERT INTO tenant_data_keys(tenant_id,wrapped) SELECT id,$2 FROM tenants WHERE id=$1 AND status<>'archived' ON CONFLICT DO NOTHING`, t, k.Vault.SealBytesFor(tenantKeyPurpose, id, raw)); err != nil {
			return vaultKey{}, err
		}
		err = k.DB.QueryRow(ctx, read, t).Scan(&wrapped)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return vaultKey{}, ErrTenantKey
	}
	if err != nil {
		return vaultKey{}, err
	}
	raw, err := k.Vault.OpenBytesFor(tenantKeyPurpose, id, wrapped)
	if err != nil {
		return vaultKey{}, err
	}
	return newVaultKey(raw)
}

// Seal seals plain with t's key, and around it for purpose and row ID as
// Vault.SealFor does. The platform's own values get the outer seal alone.
func (k TenantKeys) Seal(ctx context.Context, t int64, purpose, id, plain string) (string, error) {
	if t == int64(tenant.Platform) {
		return k.Vault.SealFor(purpose, id, plain), nil
	}
	key, err := k.key(ctx, t, true)
	if err != nil {
		return "", err
	}
	owner := strconv.FormatInt(t, 10)
	return k.Vault.SealFor(purpose, id, tenantSealed+owner+":"+base64.StdEncoding.EncodeToString(key.seal([]byte(plain), associated(purpose, owner)))), nil
}

// Open opens what Seal sealed for t. A value from before data keys opens
// too, with the outer seal alone.
func (k TenantKeys) Open(ctx context.Context, t int64, purpose, id, sealed string) (string, error) {
	inner, _, err := k.Vault.OpenFor(purpose, id, sealed)
	if err != nil {
		return "", err
	}
	rest, ok := strings.CutPrefix(inner, tenantSealed)
	if !ok || t == int64(tenant.Platform) {
		return inner, nil
	}
	owner, text, _ := strings.Cut(rest, ":")
	b, err := base64.StdEncoding.DecodeString(text)
	if owner != strconv.FormatInt(t, 10) || err != nil {
		return "", ErrTenantKey
	}
	key, err := k.key(ctx, t, false)
	if err != nil {
		return "", err
	}
	n := key.aead.NonceSize()
	if len(b) < n {
		return "", ErrTenantKey
	}
	p, err := key.aead.Open(nil, b[:n], b[n:], associated(purpose, owner))
	if err != nil {
		return "", ErrTenantKey
	}
	return string(p), nil
}
