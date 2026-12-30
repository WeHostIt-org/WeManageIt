package tenancy

import (
	"net/http"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Me is the signed-in person's tenancy: the tenant this request acts in
// (none while they must choose), whether they are platform staff, and the
// tenants they may switch to. It names only tenants the person belongs to
// or holds support access to.
type Me struct {
	Current  *Access  `json:"current"`
	Choosing bool     `json:"choosing"`
	Staff    bool     `json:"staff"`
	Tenants  []Access `json:"tenants"`
	// Enabled is the capability switch, for platform staff; always false
	// for others.
	Enabled bool `json:"enabled"`
	// Domain is set on a tenant's verified domain (TN6): the request acts
	// in that tenant only, and Tenants lists only it.
	Domain bool `json:"domain"`
	// SignIn is the current tenant's own identity provider, for its members:
	// null without one.
	SignIn *MySignIn `json:"signIn"`
}

// MySignIn is how the person stands to their tenant's identity provider.
type MySignIn struct {
	Name string `json:"name"`
	// Connected is set once their account signs in with it.
	Connected bool `json:"connected"`
	// CanConnect is false for someone who is in other tenants too.
	CanConnect bool `json:"canConnect"`
	// Required is set when the tenant lets only it in.
	Required bool `json:"required"`
}

func (m *Module) GetMe(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	session := ""
	if m.SessionID != nil && r.Header.Get("Authorization") == "" {
		session = m.SessionID(r.Context())
	}
	st, err := m.load(r.Context(), u.ID, session, m.domainHost(r))
	if err != nil {
		platform.Error(w, 503, "Could not load your tenants")
		return
	}
	if st.pinned.Valid() {
		// On a tenant's domain only that tenant is offered.
		var only []Access
		for _, a := range st.options {
			if a.Tenant == st.pinned {
				only = append(only, a)
			}
		}
		st.options, st.staff = only, false
	}
	out := Me{Domain: st.pinned.Valid(), Staff: st.staff, Tenants: []Access{}, Choosing: Choosing(r.Context())}
	if a, ok := AccessOf(r.Context()); ok && !out.Choosing {
		out.Current = &a
		if a.Tenant != tenant.Platform && a.Support == nil {
			if out.SignIn, err = m.mySignIn(tenant.AsPlatform(r.Context()), a, u.ID); err != nil {
				platform.Error(w, 503, "Could not load your tenants")
				return
			}
		}
	}
	if st.staff {
		out.Tenants = append(out.Tenants, platformAccess())
		out.Enabled = m.Enabled(r.Context())
	}
	out.Tenants = append(out.Tenants, st.options...)
	platform.JSON(w, 200, out)
}

// switchTenant chooses the tenant a browser session acts in from its next
// request on. A tenant the person may not enter gets one answer whether
// it exists or not; attempts are limited per person.
func (m *Module) SwitchTenant(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 400, "API keys choose a tenant per request with the "+Header+" header")
		return
	}
	u := platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("tenant-switch:"+u.ID) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var in struct {
		Tenant string `json:"tenant"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	session := ""
	if m.SessionID != nil {
		session = m.SessionID(r.Context())
	}
	if !uuidShape.MatchString(session) {
		platform.Error(w, 400, "Sign in again to choose a tenant")
		return
	}
	st, err := m.load(r.Context(), u.ID, session, m.domainHost(r))
	if err != nil {
		platform.Error(w, 503, "Could not load your tenants")
		return
	}
	a, ok := st.pick(in.Tenant)
	// On a tenant's domain a session may choose only that tenant (TN6).
	if !ok || st.pinned.Valid() && a.Tenant != st.pinned {
		platform.Error(w, 403, noAccess)
		return
	}
	if a.Tenant == tenant.Platform {
		_, err = m.DB.Exec(r.Context(), `DELETE FROM tenant_sessions WHERE session_id=$1::uuid`, session)
	} else {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO tenant_sessions(session_id,tenant_id) VALUES($1::uuid,$2) ON CONFLICT(session_id) DO UPDATE SET tenant_id=EXCLUDED.tenant_id,chosen_at=now()`, session, int64(a.Tenant))
	}
	if err != nil {
		platform.Error(w, 500, "Could not switch tenant")
		return
	}
	// Platform staff entering through support access is recorded where the
	// tenant sees it.
	if a.Support != nil {
		_ = entry(r.Context(), m.DB, a.Tenant, platform.Entry(r, "tenancy.support.enter", a.Support.ID, "success", map[string]any{"reason": a.Support.Reason}))
	}
	platform.JSON(w, 200, a)
}
