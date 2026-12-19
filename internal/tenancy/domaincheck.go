package tenancy

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Tenant domain safeguards (stage 8, docs/TENANTS.md "Your Own Domain"):
//
//   - A verified domain's TXT record is checked again every day. The first
//     failure alerts the tenant's Owners and Admins and platform staff; a
//     domain whose record has failed every check for 7 days is unpinned: it
//     goes back to pending and stops mapping, until the tenant verifies it
//     again. Nothing is deleted.
//   - A name that is internationalised (an xn-- label) or looks like one of
//     Core's own names (wemanage1t.com next to wemanageit.com) needs the
//     platform's approval before it maps, as well as its TXT record.
//   - The gate (access.go) lets only the tenant's members act on its
//     domain: platform staff and support access are refused there, people
//     in several tenants need a second factor, and a person's password and
//     second factors are not changed there.

// domainCheckColumns are the re-check and approval columns, added after
// TN6: made when missing on every start (schema.go).
const domainCheckColumns = `ALTER TABLE tenant_domains ADD COLUMN IF NOT EXISTS recheck_failed_since timestamptz,
 ADD COLUMN IF NOT EXISTS needs_approval text NOT NULL DEFAULT '' CHECK(length(needs_approval)<=200),
 ADD COLUMN IF NOT EXISTS approved_at timestamptz,
 ADD COLUMN IF NOT EXISTS approved_by text NOT NULL DEFAULT ''`

// DomainRecheckEvery is how often a verified domain's record is checked.
const DomainRecheckEvery = 24 * time.Hour

// DomainUnpinAfter is how long a verified domain's record may fail every
// check before the domain is unpinned.
const DomainUnpinAfter = 7 * 24 * time.Hour

// maxRecheck bounds the domains one round checks.
const maxRecheck = 200

// confusable folds characters that read alike to one: the look-alike test
// compares names after folding.
var confusable = strings.NewReplacer("0", "o", "1", "l", "i", "l", "|", "l", "3", "e", "4", "a", "5", "s", "7", "t", "8", "b", "9", "g", "rn", "m", "vv", "w", "cl", "d", "-", "", "_", "")

// skeleton is a domain's own label (example in panel.example.co.uk),
// folded; "" when it has none.
func skeleton(d string) string {
	reg, err := publicsuffix.EffectiveTLDPlusOne(d)
	if err != nil {
		return ""
	}
	own, _, _ := strings.Cut(reg, ".")
	return fold(own)
}

// fold is a label folded for the look-alike test. Folding twice settles
// pairs a first pass makes ("rrn" to "rm").
func fold(label string) string {
	return confusable.Replace(confusable.Replace(label))
}

// lookAlikeMin is the shortest skeleton of Core's that the look-alike test
// also looks for inside every label: shorter ones are part of too many
// ordinary words.
const lookAlikeMin = 4

// approvalNeeded is why a domain needs the platform's approval before it
// maps, "" when it does not: an internationalised name, which can render
// like another, or a name that looks like one of Core's own: its own label
// folds to Core's, or any of its labels holds Core's folded
// (wemanageit-login.example.org, wemanage1t.example.org). Names under and
// above Core's are refused outright, domainInUse.
func (m *Module) approvalNeeded(d string) string {
	for _, l := range strings.Split(d, ".") {
		if strings.HasPrefix(l, "xn--") {
			return "An internationalised name can look like another name, so your provider approves it first."
		}
	}
	if m.CoreNames == nil {
		return ""
	}
	own, _ := publicsuffix.EffectiveTLDPlusOne(d)
	sk := skeleton(d)
	// The labels the name's owner chose: the public suffix (com, co.uk,
	// or an unlisted last label) is nobody's and is left out.
	var labels []string
	suffix, _ := publicsuffix.PublicSuffix(d)
	for _, l := range strings.Split(strings.TrimSuffix(strings.TrimSuffix(d, suffix), "."), ".") {
		labels = append(labels, fold(l))
	}
	for _, n := range m.CoreNames() {
		n = strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(n, "."), "*."))
		reg, err := publicsuffix.EffectiveTLDPlusOne(n)
		if err != nil || reg == own {
			continue
		}
		s := skeleton(n)
		if s == "" {
			continue
		}
		if s == sk {
			return "This name looks like your provider's own address, so your provider approves it first."
		}
		if len(s) >= lookAlikeMin {
			for _, l := range labels {
				if strings.Contains(l, s) {
					return "This name looks like your provider's own address, so your provider approves it first."
				}
			}
		}
	}
	return ""
}

// RecheckDomains checks the TXT record of every verified domain not checked
// for a day, at most maxRecheck a round, oldest check first.
func (m *Module) RecheckDomains(ctx context.Context, now time.Time) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT d.id::text,d.tenant_id,d.domain,d.token,d.recheck_failed_since,t.slug,t.name FROM tenant_domains d JOIN tenants t ON t.id=d.tenant_id
 WHERE d.status='verified' AND t.id<>1 AND (d.checked_at IS NULL OR d.checked_at<$1) ORDER BY d.checked_at NULLS FIRST LIMIT $2`, now.Add(-DomainRecheckEvery), maxRecheck)
	if err != nil {
		return err
	}
	type due struct {
		id, domain, token, slug, name string
		tenant                        tenant.ID
		failing                       *time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.tenant, &d.domain, &d.token, &d.failing, &d.slug, &d.name); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	unpinned := false
	for _, d := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		values, lerr := m.lookupTXT(lctx, DomainRecord+d.domain)
		cancel()
		found := false
		for _, v := range values {
			if strings.TrimSpace(v) == recordValue(d.token) {
				found = true
			}
		}
		if found {
			if _, err := m.DB.Exec(ctx, `UPDATE tenant_domains SET checked_at=$2,check_error='',recheck_failed_since=NULL WHERE id=$1::uuid AND status='verified'`, d.id, now); err != nil {
				return err
			}
			continue
		}
		problem := "The TXT record " + DomainRecord + d.domain + " no longer holds this domain's value."
		if lerr != nil {
			problem = "No TXT record " + DomainRecord + d.domain + " was found."
		}
		switch {
		case d.failing == nil:
			tag, err := m.DB.Exec(ctx, `UPDATE tenant_domains SET checked_at=$2,check_error=$3,recheck_failed_since=$2 WHERE id=$1::uuid AND status='verified' AND recheck_failed_since IS NULL`, d.id, now, problem)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				m.tellDomain(ctx, d.tenant, d.slug, d.name, "warning", "Domain Check Failed: "+d.domain,
					problem+" If it is not back within 7 days, the domain is disconnected from the tenant; put the record back to keep it.")
			}
		case now.Sub(*d.failing) >= DomainUnpinAfter:
			tx, err := m.DB.Begin(ctx)
			if err != nil {
				return err
			}
			msg := "Disconnected: the TXT record failed every daily check for 7 days. Put the record back and verify the domain again."
			tag, err := tx.Exec(ctx, `UPDATE tenant_domains SET status='pending',verified_at=NULL,checked_at=$2,check_error=$3,recheck_failed_since=NULL WHERE id=$1::uuid AND status='verified'`, d.id, now, msg)
			if err == nil && tag.RowsAffected() == 1 {
				err = both(ctx, tx, d.tenant, platform.AuditEntry{Actor: "system", Action: "tenancy.domain.unpin", Resource: d.id, Outcome: "success", Category: "identity",
					Details: map[string]any{"domain": d.domain, "failingSince": d.failing.UTC().Format(time.RFC3339)}})
			}
			if err == nil {
				err = tx.Commit(ctx)
			}
			_ = tx.Rollback(ctx)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				unpinned = true
				m.tellDomain(ctx, d.tenant, d.slug, d.name, "critical", "Domain Disconnected: "+d.domain,
					"The TXT record "+DomainRecord+d.domain+" failed every daily check for 7 days, so the domain no longer opens the tenant. Put the record back and verify the domain again.")
			}
		default:
			if _, err := m.DB.Exec(ctx, `UPDATE tenant_domains SET checked_at=$2,check_error=$3 WHERE id=$1::uuid AND status='verified'`, d.id, now, problem); err != nil {
				return err
			}
		}
	}
	if unpinned {
		m.refreshDomains(ctx)
	}
	return nil
}

// tellDomain tells the tenant's Owners and Admins in their inbox, and
// platform staff as an alert.
func (m *Module) tellDomain(ctx context.Context, t tenant.ID, slug, name, severity, title, body string) {
	_, err := m.DB.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id)
 SELECT x.user_id,0,'event',$2,$3,'/tenant/domains',$4,'Domains',$1 FROM tenant_members x JOIN users u ON u.id=x.user_id
 WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role IN ('owner','admin') AND u.status='active'`, int64(t), title, body, severity)
	if err != nil {
		slog.WarnContext(ctx, "Tenancy: tenant owners were not told about their domain", "tenant", int64(t), "error", err)
	}
	if m.Notify != nil {
		if err := m.Notify(ctx, "tenant-domain:"+t.String()+":"+title, severity, title, "Tenant "+name+" ("+slug+"): "+body, map[string]string{"tenantId": t.String(), "tenant": slug}); err != nil {
			slog.WarnContext(ctx, "Tenancy: platform staff were not told about a tenant's domain", "tenant", int64(t), "error", err)
		}
	}
}

// PlatformApproveDomain approves a domain that needs the platform's
// approval (approvalNeeded): once its TXT record is verified too, it maps.
// Platform staff with tenants.manage and a recent sign-in; audited in both
// trails.
func (m *Module) PlatformApproveDomain(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	did := r.PathValue("domain")
	if !uuidShape.MatchString(did) {
		platform.Error(w, 404, "Domain not found")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var domain string
	err = tx.QueryRow(ctx, `UPDATE tenant_domains SET approved_at=now(),approved_by=$3 WHERE id=$1::uuid AND tenant_id=$2 AND status<>'removed' AND needs_approval<>'' AND approved_at IS NULL RETURNING domain`,
		did, int64(id), platform.CurrentUser(r).Username).Scan(&domain)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_domains WHERE id=$1::uuid AND tenant_id=$2 AND status<>'removed')`, did, int64(id)).Scan(&exists)
		if !exists {
			platform.Error(w, 404, "Domain not found")
			return
		}
		platform.Error(w, 409, "This domain does not wait for approval")
		return
	}
	if err == nil {
		err = both(ctx, tx, id, platform.Entry(r, "tenancy.domain.approve", did, "success", map[string]any{"domain": domain}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not approve the domain")
		return
	}
	m.refreshDomains(ctx)
	d, err := scanDomain(m.DB.QueryRow(ctx, `SELECT `+domainColumns+` FROM tenant_domains WHERE id=$1::uuid`, did))
	if err != nil {
		platform.Error(w, 500, "Could not load the domain")
		return
	}
	platform.JSON(w, 200, d)
}
