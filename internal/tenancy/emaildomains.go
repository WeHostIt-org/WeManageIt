package tenancy

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The email domains a tenant proves it owns, with a TXT record as for its
// own domain (domains.go). An address in one leads from the main sign-in
// page to the tenant's identity provider, and the provider is believed about
// addresses in it. One tenant at a time holds a domain. The record is
// checked every hour until it is found and every day after that; seven days
// without it and the domain stops counting. Nobody is signed out.

// EmailDomainRecord is the TXT record's name prefix.
const EmailDomainRecord = "_wemanageit-email."

const maxEmailDomains = 20

// EmailDomain is one of a tenant's email domains.
type EmailDomain struct {
	ID           string     `json:"id"`
	Domain       string     `json:"domain"`
	RecordName   string     `json:"recordName"`
	RecordValue  string     `json:"recordValue"`
	CreatedAt    time.Time  `json:"createdAt"`
	CheckedAt    *time.Time `json:"checkedAt,omitempty"`
	CheckError   string     `json:"checkError"`
	VerifiedAt   *time.Time `json:"verifiedAt,omitempty"`
	FailingSince *time.Time `json:"failingSince,omitempty"`
}

func (m *Module) emailDomains(ctx context.Context, id tenant.ID) ([]EmailDomain, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,domain,token,created_at,checked_at,check_error,verified_at,failing_since FROM tenant_email_domains WHERE tenant_id=$1 ORDER BY domain`, int64(id))
	if err != nil {
		return nil, err
	}
	out := []EmailDomain{}
	defer rows.Close()
	for rows.Next() {
		var d EmailDomain
		var token string
		if err := rows.Scan(&d.ID, &d.Domain, &token, &d.CreatedAt, &d.CheckedAt, &d.CheckError, &d.VerifiedAt, &d.FailingSince); err != nil {
			return nil, err
		}
		d.RecordName, d.RecordValue = EmailDomainRecord+d.Domain, recordValue(token)
		out = append(out, d)
	}
	return out, rows.Err()
}

// AddEmailDomain adds a domain, waiting for its record.
func (m *Module) AddEmailDomain(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	var in DomainInput
	if !platform.Decode(w, r, &in) {
		return
	}
	d, err := NormalizeDomain(in.Domain)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, id := r.Context(), platform.ID()
	m.signInChange(w, r, a, "tenancy.sign-in.domain.add", id, map[string]any{"domain": d}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(a.Tenant)); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_email_domains WHERE tenant_id=$1`, int64(a.Tenant)).Scan(&n); err != nil {
			return err
		}
		if n >= maxEmailDomains {
			return refusal{409, "A tenant has at most 20 email domains; remove one first"}
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenant_email_domains(id,tenant_id,domain,token,created_by) VALUES($1::uuid,$2,$3,$4,$5)`, id, int64(a.Tenant), d, domainToken(), platform.CurrentUser(r).Username)
		if uniqueViolation(err) {
			return refusal{409, "This domain is already on the list"}
		}
		return err
	})
}

// RemoveEmailDomain forgets a domain at once.
func (m *Module) RemoveEmailDomain(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !uuidShape.MatchString(id) {
		platform.Error(w, 404, "Domain not found")
		return
	}
	m.signInChange(w, r, a, "tenancy.sign-in.domain.remove", id, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM tenant_email_domains WHERE id=$1::uuid AND tenant_id=$2`, id, int64(a.Tenant))
		if err == nil && tag.RowsAffected() == 0 {
			return refusal{404, "Domain not found"}
		}
		return err
	})
}

// CheckEmailDomain looks the record up now. The page shows what was found.
func (m *Module) CheckEmailDomain(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	if m.Limited != nil && m.Limited("tenant-domain:"+a.Tenant.String()) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	id, ctx := r.PathValue("id"), r.Context()
	var domain, token string
	if !uuidShape.MatchString(id) || m.DB.QueryRow(ctx, `SELECT domain,token FROM tenant_email_domains WHERE id=$1::uuid AND tenant_id=$2`, id, int64(a.Tenant)).Scan(&domain, &token) != nil {
		platform.Error(w, 404, "Domain not found")
		return
	}
	if err := m.checkEmailDomain(ctx, id, domain, token, time.Now()); err != nil {
		platform.Error(w, 500, "Could not check the domain")
		return
	}
	m.GetSignIn(w, r)
}

func (m *Module) checkEmailDomain(ctx context.Context, id, domain, token string, now time.Time) error {
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	values, lerr := m.lookupTXT(lctx, EmailDomainRecord+domain)
	cancel()
	for _, v := range values {
		if strings.TrimSpace(v) != recordValue(token) {
			continue
		}
		_, err := m.DB.Exec(ctx, `UPDATE tenant_email_domains SET checked_at=$2,check_error='',failing_since=NULL,verified_at=COALESCE(verified_at,$2) WHERE id=$1::uuid`, id, now)
		if uniqueViolation(err) {
			_, err = m.DB.Exec(ctx, `UPDATE tenant_email_domains SET checked_at=$2,check_error=$3 WHERE id=$1::uuid`, id, now, domainRefused)
		}
		return err
	}
	problem := "The TXT record " + EmailDomainRecord + domain + " does not hold this domain's value."
	if lerr != nil || len(values) == 0 {
		problem = "No TXT record " + EmailDomainRecord + domain + " was found. DNS changes can take a while to appear."
	}
	_, err := m.DB.Exec(ctx, `UPDATE tenant_email_domains SET checked_at=$2,check_error=$3,
 verified_at=CASE WHEN failing_since<=$4 THEN NULL ELSE verified_at END,
 failing_since=CASE WHEN verified_at IS NULL OR failing_since<=$4 THEN NULL ELSE COALESCE(failing_since,$2) END WHERE id=$1::uuid`, id, now, problem, now.Add(-DomainUnpinAfter))
	return err
}

// RecheckEmailDomains checks the records that are due: unproved ones every
// hour for their first 30 days, proved ones every day.
func (m *Module) RecheckEmailDomains(ctx context.Context, now time.Time) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT d.id::text,d.domain,d.token FROM tenant_email_domains d JOIN tenants t ON t.id=d.tenant_id WHERE t.status IN ('active','suspended') AND (d.checked_at IS NULL
 OR d.verified_at IS NOT NULL AND d.checked_at<$1 OR d.verified_at IS NULL AND d.checked_at<$2 AND d.created_at>$3) ORDER BY d.checked_at NULLS FIRST LIMIT $4`,
		now.Add(-DomainRecheckEvery), now.Add(-time.Hour), now.Add(-30*24*time.Hour), maxRecheck)
	if err != nil {
		return err
	}
	type due struct{ ID, Domain, Token string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	for _, d := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := m.checkEmailDomain(ctx, d.ID, d.Domain, d.Token, now); err != nil {
			return err
		}
	}
	return nil
}
