package tenancy

import (
	"net/http"
	"net/netip"
	"strings"

	"wemanageit/internal/platform"
)

// A tenant's security policy, set by its Owners and Admins: a second factor
// for every member, a shorter session lifetime (1 to 720 hours, 0 keeps the
// platform's), and an IP allow-list of up to 50 addresses or networks. The
// gate applies it to members on every request inside the tenant; support
// access by platform staff is not held to it (it is audited instead).
// A longer password (passwords.go) and a shorter API key lifetime than the
// platform's can be asked for, and support access can be made to wait for
// the tenant's approval (support.go).

func (m *Module) GetPolicy(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	p := Policy{IPAllow: []string{}}
	var ips []string
	err := m.DB.QueryRow(r.Context(), `SELECT mfa_required,session_hours,ip_allow::text[],password_min,key_days,support_approval,version FROM tenant_policies WHERE tenant_id=$1`, int64(a.Tenant)).Scan(&p.MFARequired, &p.SessionHours, &ips, &p.PasswordMin, &p.KeyDays, &p.SupportApproval, &p.Version)
	if err == nil && ips != nil {
		p.IPAllow = ips
	}
	platform.JSON(w, 200, p)
}

func (m *Module) PutPolicy(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in Policy
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.SessionHours < 0 || in.SessionHours > 720 {
		platform.Error(w, 400, "Use a session lifetime of 0 to 720 hours")
		return
	}
	if in.PasswordMin != 0 && (in.PasswordMin < 12 || in.PasswordMin > 64) {
		platform.Error(w, 400, "Use a shortest password of 12 to 64 characters, or 0 for the platform's")
		return
	}
	if in.KeyDays < 0 || in.KeyDays > 365 {
		platform.Error(w, 400, "Use an API key lifetime of 0 to 365 days")
		return
	}
	if len(in.IPAllow) > 50 {
		platform.Error(w, 400, "Use at most 50 addresses or networks")
		return
	}
	clean := []string{}
	for _, raw := range in.IPAllow {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(s)
		if err != nil {
			addr, aerr := netip.ParseAddr(s)
			if aerr != nil {
				platform.Error(w, 400, "Use addresses or networks such as 203.0.113.0/24: "+truncate(s, 60)+" is neither")
				return
			}
			prefix = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen())
		}
		clean = append(clean, prefix.Masked().String())
	}
	next := Policy{MFARequired: in.MFARequired, SessionHours: in.SessionHours, IPAllow: clean, PasswordMin: in.PasswordMin, KeyDays: in.KeyDays, SupportApproval: in.SupportApproval}
	// Nobody locks themselves out: the address saving the list must be on it.
	if a.Support == nil && !next.allows(platform.ClientIP(r)) {
		platform.Error(w, 400, "Your own address ("+platform.ClientIP(r)+") is not on the list; add it so you are not locked out")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	by := platform.CurrentUser(r).Username
	// Version 0 is a tenant without a saved policy; any other version must
	// be the saved one. (One upsert guarded by "$6=0" could only ever save
	// the first policy: every later save matched nothing.)
	sql := `UPDATE tenant_policies SET mfa_required=$2,session_hours=$3,ip_allow=$4::cidr[],password_min=$7,key_days=$8,support_approval=$9,updated_by=$5,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND version=$6`
	if in.Version == 0 {
		sql = `INSERT INTO tenant_policies(tenant_id,mfa_required,session_hours,ip_allow,updated_by,password_min,key_days,support_approval) SELECT $1,$2,$3,$4::cidr[],$5,$7,$8,$9 WHERE $6=0 ON CONFLICT(tenant_id) DO NOTHING`
	}
	tag, err := tx.Exec(r.Context(), sql, int64(a.Tenant), next.MFARequired, next.SessionHours, clean, by, in.Version, next.PasswordMin, next.KeyDays, next.SupportApproval)
	if err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "The policy changed since you opened it; reload and try again")
		return
	}
	// People whose password was too short for the old rule are checked
	// again against the new one.
	if _, err := tx.Exec(r.Context(), `DELETE FROM tenant_password_checks WHERE tenant_id=$1 AND meets<0`, int64(a.Tenant)); err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	if err := entry(r.Context(), tx, a.Tenant, platform.Entry(r, "tenancy.policy.update", a.Slug, "success", next)); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	m.GetPolicy(w, r)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
