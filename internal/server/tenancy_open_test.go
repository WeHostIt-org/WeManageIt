package server

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// TestTenancyOpenModules is the isolation suite for the modules opened
// inside tenants (phase TN3, docs/TENANCY.md "Open and closed modules").
// Two tenants, alpha and bravo, each get members and data; then members of
// alpha (an owner, an operator, a viewer, someone who belongs to both, an
// API key, platform staff on support access) try every opened route to
// reach bravo's data or the platform's: lists, gets and changes by guessed
// IDs, the timing of those answers, the sections of the tenant view,
// suspension, and what the database lets confined work read.
//
// Every route on the allow-list must be named by a cover call below: a
// route added to internal/tenancy/open.go without an isolation check here
// fails this test.
func TestTenancyOpenModules(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenancyopen", nil)}
	db := f.app.Auth.DB
	if _, err := db.Exec(f.ctx, `UPDATE auth_settings SET trusted_proxies='{127.0.0.1/32}'`); err != nil {
		t.Fatal(err)
	}
	nets, err := platform.ParseTrustedProxies([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	platform.SetTrustedProxies(nets)
	t.Cleanup(func() { platform.SetTrustedProxies(nil) })

	covered := map[string]bool{}
	cover := func(patterns ...string) {
		for _, p := range patterns {
			covered[p] = true
		}
	}

	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")
	alpha := f.createTenant("alpha")
	bravo := f.createTenant("bravo")
	f.accept(alpha.Invitation.Token, "ann")
	f.accept(bravo.Invitation.Token, "ben")
	ann := f.login("ann", "", 200)
	ben := f.login("ben", "", 200)
	invite := func(c *http.Client, role string) string {
		var out struct{ Token string }
		f.decode(f.expect(c, "POST", "/api/tenant/invitations", map[string]any{"role": role}, nil, 201, ""), &out)
		return out.Token
	}
	f.accept(invite(ann, "operator"), "otto")
	f.accept(invite(ann, "viewer"), "vera")
	f.accept(invite(ben, "viewer"), "bill")
	f.accept(invite(ann, "viewer"), "duo")
	otto := f.login("otto", "", 200)
	vera := f.login("vera", "", 200)
	bill := f.login("bill", "", 200)
	duo := f.login("duo", "", 200)
	f.expect(duo, "POST", "/api/tenancy/invitations/join", map[string]string{"token": invite(ben, "operator")}, nil, 200, "")
	userID := func(name string) string {
		var id string
		if err := db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// Data in both tenants and on the platform. Every value of bravo's and
	// the platform's carries a marker that must never reach alpha.
	note := func(user string, tenantID int64, title string) int64 {
		var id int64
		if err := db.QueryRow(f.ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,severity,tenant_id) VALUES($1::uuid,0,'event',$2,$2,'warning',$3) RETURNING id`,
			userID(user), title, tenantID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	annNote := note("ann", alpha.Tenant.ID, "alpha disk almost full")
	bravoNote := note("ben", bravo.Tenant.ID, "bravo-secret backup failed")
	note("bill", bravo.Tenant.ID, "bravo-secret for bill")
	duoBravoNote := note("duo", bravo.Tenant.ID, "bravo-secret for duo")
	duoAlphaNote := note("duo", alpha.Tenant.ID, "alpha note for duo")
	note("ann", 1, "platform-secret note") // a platform row about a tenant member
	staffPlatformNote := note("infra-admin", 1, "platform note for staff")
	staffBravoNote := note("infra-admin", bravo.Tenant.ID, "bravo-secret for staff")

	newKey := func(c *http.Client, name, role string) (string, string) {
		var out struct{ ID, Key string }
		f.decode(f.expect(c, "POST", "/api/me/api-keys", map[string]any{"name": name, "role": role, "days": 1}, nil, 201, ""), &out)
		return out.ID, out.Key
	}
	cover("POST /api/me/api-keys")
	bravoKeyID, bravoKey := newKey(ben, "bravo-secret key", "operator")
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "bravo"}, nil, 200, "")
	duoBravoKeyID, duoBravoKey := newKey(duo, "bravo-secret duo key", "viewer")
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	annKeyID, annKey := newKey(ann, "alpha automation", "operator")
	staffPlatformKeyID, _ := newKey(f.admin, "platform-secret key", "admin")
	for _, k := range []struct {
		id     string
		tenant int64
	}{{bravoKeyID, bravo.Tenant.ID}, {duoBravoKeyID, bravo.Tenant.ID}, {annKeyID, alpha.Tenant.ID}, {staffPlatformKeyID, 1}} {
		var got int64
		if err := db.QueryRow(f.ctx, `SELECT tenant_id FROM auth_api_keys WHERE id::text=$1`, k.id).Scan(&got); err != nil || got != k.tenant {
			t.Fatalf("key %s belongs to tenant %d, want %d (%v)", k.id, got, k.tenant, err)
		}
	}
	// A key may not be above its maker's role in the tenant.
	f.expect(vera, "POST", "/api/me/api-keys", map[string]any{"name": "too much", "role": "operator", "days": 1}, nil, 400, "")
	f.expect(ann, "POST", "/api/me/api-keys", map[string]any{"name": "too much", "role": "admin", "days": 1}, nil, 400, "")

	markers := []string{"bravo", "platform-secret", userID("ben"), userID("bill"), bravoKeyID, duoBravoKeyID, staffPlatformKeyID}
	clean := func(who, what string, body []byte) {
		t.Helper()
		low := strings.ToLower(string(body))
		for _, m := range markers {
			if strings.Contains(low, strings.ToLower(m)) {
				t.Errorf("%s: %s shows %q: %s", who, what, m, body)
			}
		}
	}
	bearer := func(key string, extra ...string) map[string]string {
		h := map[string]string{"Authorization": "Bearer " + key}
		for i := 0; i+1 < len(extra); i += 2 {
			h[extra[i]] = extra[i+1]
		}
		return h
	}

	// Lists: alpha's members see alpha's rows only, whoever asks and
	// however (session or alpha's API key).
	type inbox struct {
		Unread int
		Items  []struct {
			ID    int64
			Title string
		}
	}
	titles := func(c *http.Client, h map[string]string) []string {
		var in inbox
		body := f.expect(c, "GET", "/api/notifications", nil, h, 200, "")
		clean("alpha", "GET /api/notifications", body)
		f.decode(body, &in)
		out := []string{}
		for _, i := range in.Items {
			out = append(out, i.Title)
		}
		sort.Strings(out)
		return out
	}
	cover("GET /api/notifications")
	if got := titles(ann, nil); len(got) != 1 || got[0] != "alpha disk almost full" {
		t.Fatalf("ann's inbox %v", got)
	}
	if got := titles(duo, nil); len(got) != 1 || got[0] != "alpha note for duo" {
		t.Fatalf("duo's inbox in alpha %v", got)
	}
	if got := titles(anonymous(), bearer(annKey)); len(got) != 1 {
		t.Fatalf("ann's key's inbox %v", got)
	}
	var keys []struct{ ID, Name string }
	cover("GET /api/me/api-keys")
	for _, c := range []*http.Client{ann, otto, vera, duo} {
		body := f.expect(c, "GET", "/api/me/api-keys", nil, nil, 200, "")
		clean("alpha", "GET /api/me/api-keys", body)
		f.decode(body, &keys)
		if c == duo && len(keys) != 0 {
			t.Fatalf("duo in alpha lists keys %+v", keys)
		}
	}
	if strings.TrimSpace(string(f.expect(vera, "GET", "/api/me/api-keys", nil, nil, 200, ""))) != "[]" {
		t.Fatal("an empty key list is not []")
	}
	// The same person sees each tenant's notifications and keys only there;
	// platform staff see the platform's on the platform.
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "bravo"}, nil, 200, "")
	body := f.expect(duo, "GET", "/api/me/api-keys", nil, nil, 200, "")
	if !strings.Contains(string(body), duoBravoKeyID) || strings.Contains(string(body), annKeyID) {
		t.Fatalf("duo's keys in bravo: %s", body)
	}
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/members", bravo.Tenant.ID), map[string]string{"username": "infra-admin", "role": "viewer"}, nil, 201, "")
	var staffInbox inbox
	f.decode(f.expect(f.admin, "GET", "/api/notifications", nil, nil, 200, ""), &staffInbox)
	if len(staffInbox.Items) != 1 || staffInbox.Items[0].ID != staffPlatformNote {
		t.Fatalf("staff's platform inbox %+v", staffInbox)
	}
	body = f.expect(f.admin, "GET", "/api/me/api-keys", nil, nil, 200, "")
	if !strings.Contains(string(body), staffPlatformKeyID) || strings.Contains(string(body), bravoKeyID) {
		t.Fatalf("staff's platform keys: %s", body)
	}

	// Changes by guessed IDs: bravo's rows answer exactly as rows that do
	// not exist, change nothing, and take as long.
	actions := []string{"read", "unread", "archive", "unarchive", "snooze"}
	for _, a := range actions {
		cover("POST /api/notifications/{id}/" + a)
	}
	for _, a := range actions {
		var body any
		if a == "snooze" {
			body = map[string]int{"minutes": 5}
		}
		for _, id := range []int64{bravoNote, duoBravoNote, staffBravoNote, 999999999} {
			got := f.expect(ann, "POST", fmt.Sprintf("/api/notifications/%d/%s", id, a), body, nil, 404, "Notification not found")
			clean("alpha", "a guessed notification", got)
		}
		f.expect(ann, "POST", fmt.Sprintf("/api/notifications/%d/%s", annNote, a), body, nil, 200, "")
		// duo's own bravo notification is not reachable from alpha either.
		f.expect(duo, "POST", fmt.Sprintf("/api/notifications/%d/%s", duoBravoNote, a), body, nil, 404, "Notification not found")
		f.expect(duo, "POST", fmt.Sprintf("/api/notifications/%d/%s", duoAlphaNote, a), body, nil, 200, "")
	}
	cover("POST /api/notifications/read")
	f.expect(duo, "POST", "/api/notifications/read", nil, nil, 200, "")
	var unreadBravo int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM user_notifications WHERE tenant_id=$1 AND read_at IS NULL AND archived_at IS NULL`, bravo.Tenant.ID).Scan(&unreadBravo); err != nil || unreadBravo != 4 {
		t.Fatalf("alpha's read-all touched bravo's inbox: %d unread left of 4 (%v)", unreadBravo, err)
	}
	cover("DELETE /api/me/api-keys/{id}")
	for _, id := range []string{bravoKeyID, duoBravoKeyID, staffPlatformKeyID, "00000000-0000-0000-0000-000000000000"} {
		f.expect(duo, "DELETE", "/api/me/api-keys/"+id, nil, nil, 404, "API key not found")
		f.expect(ann, "DELETE", "/api/me/api-keys/"+id, nil, nil, 404, "API key not found")
	}
	var left int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM auth_api_keys WHERE id::text=ANY($1)`, []string{bravoKeyID, duoBravoKeyID, staffPlatformKeyID}).Scan(&left); err != nil || left != 3 {
		t.Fatalf("keys deleted across tenants: %d of 3 left (%v)", left, err)
	}
	// Push devices belong to the tenant they were turned on in: one person
	// has other devices in each, and nobody reaches another's.
	cover("GET /api/me/push", "POST /api/me/push/devices", "PATCH /api/me/push/devices/{id}", "DELETE /api/me/push/devices/{id}", "POST /api/me/push/devices/{id}/test")

	// The ads that ran for a tenant, and their pictures, are its own.
	for _, x := range []struct {
		tenant int64
		name   string
	}{{alpha.Tenant.ID, "Alpha Ads"}, {bravo.Tenant.ID, "Bravo Ads"}} {
		if _, err := f.app.Audit.DB.Exec(tenant.AsPlatform(f.ctx), `WITH r AS (INSERT INTO advertising_client_reports(account_id,data,at,tenant_id) VALUES(gen_random_uuid(),jsonb_build_object('account',$2::text),now(),$1) RETURNING account_id)
 INSERT INTO advertising_client_pictures(id,account_id,mime,data,tenant_id) SELECT gen_random_uuid(),account_id,'image/png','\x89504e47',$1 FROM r`, x.tenant, x.name); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		who         *http.Client
		own, theirs string
		id, not     int64
	}{{ann, "Alpha Ads", "Bravo Ads", alpha.Tenant.ID, bravo.Tenant.ID}, {ben, "Bravo Ads", "Alpha Ads", bravo.Tenant.ID, alpha.Tenant.ID}} {
		if got := string(f.expect(x.who, "GET", "/api/advertising/client", nil, nil, 200, "")); !strings.Contains(got, x.own) || strings.Contains(got, x.theirs) {
			t.Errorf("a tenant's ads: %s", got)
		}
		for id, status := range map[int64]int{x.id: 200, x.not: 404} {
			var picture string
			if err := f.app.Audit.DB.QueryRow(tenant.AsPlatform(f.ctx), `SELECT id::text FROM advertising_client_pictures WHERE tenant_id=$1`, id).Scan(&picture); err != nil {
				t.Fatal(err)
			}
			f.expect(x.who, "GET", "/api/advertising/client/pictures/"+picture, nil, nil, status, "")
		}
	}
	cover("GET /api/advertising/client", "GET /api/advertising/client/pictures/{id}")
	// The administrator allows the test's private push service.
	var paging map[string]any
	f.decode(f.expect(f.admin, "GET", "/api/incidents/settings", nil, nil, 200, ""), &paging)
	paging["privateHosts"] = []string{"127.0.0.1"}
	f.expect(f.admin, "PUT", "/api/incidents/settings", paging, nil, 200, "")
	// The key and secret are the example subscription of RFC 8291.
	device := func(c *http.Client, name string) string {
		t.Helper()
		var d struct{ ID, ContactMethodID string }
		f.decode(f.expect(c, "POST", "/api/me/push/devices", map[string]any{"endpoint": "https://127.0.0.1:1/" + name, "name": name,
			"keys": map[string]string{"p256dh": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "auth": "BTBZMqHH6r4Tts7J_aSIgg"}}, nil, 201, ""), &d)
		if d.ContactMethodID != "" {
			t.Fatalf("a tenant's device became a contact method of the platform: %+v", d)
		}
		return d.ID
	}
	bravoDevice := device(ben, "bravo-secret phone")
	annDevice := device(ann, "alpha phone")
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "bravo"}, nil, 200, "")
	duoBravoDevice := device(duo, "bravo-secret duo phone")
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	for _, c := range []*http.Client{ann, duo, vera} {
		clean("alpha", "GET /api/me/push", f.expect(c, "GET", "/api/me/push", nil, nil, 200, ""))
		for _, id := range []string{bravoDevice, duoBravoDevice, "00000000-0000-0000-0000-000000000000"} {
			f.expect(c, "PATCH", "/api/me/push/devices/"+id, map[string]any{"name": "taken"}, nil, 404, "Device not found")
			f.expect(c, "POST", "/api/me/push/devices/"+id+"/test", nil, nil, 404, "Device not found")
			f.expect(c, "DELETE", "/api/me/push/devices/"+id, nil, nil, 404, "Device not found")
		}
	}
	f.expect(ann, "PATCH", "/api/me/push/devices/"+annDevice, map[string]any{"name": "My phone"}, nil, 200, "")
	clean("alpha", "a push test", f.expect(ann, "POST", "/api/me/push/devices/"+annDevice+"/test", nil, nil, 200, ""))
	f.expect(ann, "DELETE", "/api/me/push/devices/"+annDevice, nil, nil, 200, "")
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM push_devices WHERE tenant_id=$1`, bravo.Tenant.ID).Scan(&left); err != nil || left != 2 {
		t.Fatalf("bravo's devices: %d of 2 left (%v)", left, err)
	}
	f.expect(ann, "GET", "/api/web-push/settings", nil, nil, 404, "")
	// The change timeline ranks by the platform's service map: closed.
	for _, path := range []string{"/api/changes/timeline", "/api/changes/related?object=server:" + platform.ID(), "/api/changes/timeline/settings"} {
		f.expect(ann, "GET", path, nil, nil, 404, "")
	}
	// Readiness judges the platform's service catalog: closed.
	ready := "/api/readiness/"
	for _, path := range []string{"overview", "services", "services/" + platform.ID(), "export", "checks", "exemptions", "rules", "settings"} {
		f.expect(ann, "GET", ready+path, nil, nil, 404, "")
	}
	for _, path := range []string{"evaluate", "checks", "checks/preview", "exemptions", "rules"} {
		f.expect(ann, "POST", ready+path, map[string]any{"name": "x"}, nil, 404, "")
	}
	f.expect(ann, "PUT", ready+"settings", map[string]any{}, nil, 404, "")
	f.expect(ann, "DELETE", ready+"exemptions/"+platform.ID(), nil, nil, 404, "")
	// Deploy policies are the operator's, tenants' work included: closed.
	rules := "/api/deploy-policies"
	for _, path := range []string{"", "/rules", "/violations", "/decisions", "/exceptions", "/" + platform.ID()} {
		f.expect(ann, "GET", rules+path, nil, nil, 404, "")
	}
	for _, path := range []string{"", "/check", "/run", "/exceptions", "/decisions/" + platform.ID() + "/override"} {
		f.expect(ann, "POST", rules+path, map[string]any{"name": "x"}, nil, 404, "")
	}
	f.expect(ann, "PUT", rules+"/"+platform.ID(), map[string]any{"name": "x"}, nil, 404, "")
	f.expect(ann, "DELETE", rules+"/exceptions/"+platform.ID(), nil, nil, 404, "")
	// Journeys run from the platform's network, like every monitor: closed.
	for _, path := range []string{"", "/" + platform.ID(), "/" + platform.ID() + "/screenshot"} {
		f.expect(ann, "GET", "/api/uptime/monitors/"+platform.ID()+"/journey-runs"+path, nil, nil, 404, "")
	}
	f.expect(ann, "POST", "/api/uptime/journeys/test", map[string]any{"type": "journey", "spec": map[string]any{}}, nil, 404, "")
	// SLOs measure the platform's telemetry, monitors, Flows and backups:
	// closed.
	slo := "/api/observe/slos/" + platform.ID()
	for _, path := range []string{"/api/observe/slos", slo, slo + "/report", slo + "/exclusions", "/api/observe/slo-breaches", "/api/observe/slo-reports", "/api/observe/slo-reports?format=csv"} {
		f.expect(ann, "GET", path, nil, nil, 404, "")
	}
	f.expect(ann, "POST", "/api/observe/slos", map[string]any{"name": "x"}, nil, 404, "")
	f.expect(ann, "POST", slo+"/exclusions", map[string]any{"reason": "x"}, nil, 404, "")
	f.expect(ann, "DELETE", slo, nil, nil, 404, "")
	timing := func(name string, fn func(int) time.Duration) {
		t.Helper()
		const rounds = 9
		ds := make([]time.Duration, rounds)
		for i := range ds {
			ds[i] = fn(i)
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		t.Logf("%s: median %v", name, ds[rounds/2])
	}
	var existing, missing time.Duration
	timing("guessing bravo's notification", func(int) time.Duration {
		start := time.Now()
		f.expect(ann, "POST", fmt.Sprintf("/api/notifications/%d/read", bravoNote), nil, nil, 404, "")
		d := time.Since(start)
		existing += d
		start = time.Now()
		f.expect(ann, "POST", "/api/notifications/999999998/read", nil, nil, 404, "")
		missing += time.Since(start)
		return d
	})
	t.Logf("guessed IDs: bravo's %v, none %v over 9 each", existing, missing)
	if !raceEnabled && (existing > 3*missing+100*time.Millisecond || missing > 3*existing+100*time.Millisecond) {
		t.Errorf("a guessed ID of bravo's answers in %v, one that does not exist in %v", existing, missing)
	}

	// API keys act only in their own tenant.
	var view struct {
		Tenant   struct{ Slug, Role string }
		Sections []string
	}
	f.decode(f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(annKey), 200, ""), &view)
	if view.Tenant.Slug != "alpha" {
		t.Fatalf("ann's key acts in %q", view.Tenant.Slug)
	}
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(annKey, "X-WMI-Tenant", "bravo"), 403, noTenantAccess)
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(annKey, "X-WMI-Tenant", "platform"), 403, noTenantAccess)
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(duoBravoKey, "X-WMI-Tenant", "alpha"), 403, noTenantAccess)
	f.decode(f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(duoBravoKey), 200, ""), &view)
	if view.Tenant.Slug != "bravo" {
		t.Fatalf("duo's bravo key acts in %q", view.Tenant.Slug)
	}
	// A key acts with no more than its own role, in the tenant as well as
	// on the instance: ann owns alpha, but neither her viewer key nor her
	// operator key manages it.
	annViewerKeyID, annViewerKey := newKey(ann, "alpha viewer key", "viewer")
	f.decode(f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(annViewerKey), 200, ""), &view)
	if view.Tenant.Role != "viewer" || contains(view.Sections, "tenant/sections") {
		t.Fatalf("ann's viewer key acts as %q with sections %v", view.Tenant.Role, view.Sections)
	}
	f.decode(f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(annKey), 200, ""), &view)
	if view.Tenant.Role != "operator" {
		t.Fatalf("ann's operator key acts as %q", view.Tenant.Role)
	}
	for _, k := range []string{annViewerKey, annKey} {
		f.expect(anonymous(), "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"viewer": {}}}, bearer(k), 403, "")
		f.expect(anonymous(), "POST", "/api/tenant/invitations", map[string]any{"role": "owner"}, bearer(k), 403, "")
		f.expect(anonymous(), "PUT", "/api/tenant/policy", map[string]any{"sessionHours": 1, "version": 0}, bearer(k), 403, "")
		f.expect(anonymous(), "DELETE", "/api/tenant/members/"+userID("vera"), nil, bearer(k), 403, "")
		var sec struct{ Roles map[string][]string }
		f.decode(f.expect(anonymous(), "GET", "/api/tenant/sections", nil, bearer(k), 200, ""), &sec)
		if len(sec.Roles) != 0 {
			t.Fatalf("a key of ann's reads the role settings %v", sec.Roles)
		}
	}
	// A member's key loses power with its maker: lowered at once, refused
	// once the maker is removed.
	f.accept(invite(ann, "operator"), "olga")
	olga := f.login("olga", "", 200)
	_, olgaKey := newKey(olga, "olga automation", "operator")
	f.expect(ann, "PUT", "/api/tenant/members/"+userID("olga"), map[string]string{"role": "viewer"}, nil, 200, "")
	f.decode(f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(olgaKey), 200, ""), &view)
	if view.Tenant.Role != "viewer" {
		t.Fatalf("olga's key acts as %q after she became a viewer", view.Tenant.Role)
	}
	var olgaMe struct{ Role string }
	f.decode(f.expect(anonymous(), "GET", "/api/me", nil, bearer(olgaKey), 200, ""), &olgaMe)
	if olgaMe.Role != "viewer" {
		t.Fatalf("olga's operator key acts as %q on the instance after she became a viewer", olgaMe.Role)
	}
	// Progress with getting started here goes with the member, and only theirs.
	f.expect(olga, "PUT", "/api/tenant/my-onboarding", map[string]any{"welcomeSeen": true}, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/my-onboarding", map[string]any{"hints": true}, nil, 200, "")
	progress := func(name string) (n int) {
		t.Helper()
		if err := f.app.Audit.DB.QueryRow(tenant.AsPlatform(f.ctx), `SELECT count(*) FROM onboarding_state WHERE tenant_id=$1 AND user_id::text=$2`, alpha.Tenant.ID, userID(name)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if progress("olga") != 1 || progress("ann") != 1 {
		t.Fatal("no onboarding state before the removal")
	}
	f.expect(ann, "DELETE", "/api/tenant/members/"+userID("olga"), nil, nil, 200, "")
	if progress("olga") != 0 || progress("ann") != 1 {
		t.Fatal("a removed member's onboarding state is kept, or another's is gone")
	}
	f.expect(ann, "DELETE", "/api/tenant/my-onboarding", nil, nil, 200, "")
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(olgaKey), 403, "")
	f.expect(anonymous(), "GET", "/api/me/api-keys", nil, bearer(olgaKey), 403, "")
	// One's own key is revoked, inside a tenant and on the platform, and
	// stops working at once.
	f.expect(ann, "DELETE", "/api/me/api-keys/"+annViewerKeyID, nil, nil, 200, "")
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer(annViewerKey), 401, "")
	staffKeyID, staffKey := newKey(f.admin, "short-lived platform key", "viewer")
	f.expect(f.admin, "DELETE", "/api/me/api-keys/"+staffKeyID, nil, nil, 200, "")
	f.expect(anonymous(), "GET", "/api/me", nil, bearer(staffKey), 401, "")

	// Closed modules answer 404 to a tenant's key; routes no key may use
	// at all (account security) refuse earlier, with the same answer for
	// every key.
	for _, path := range []string{"/api/tenants", "/api/users", "/api/environments", "/api/audit", "/api/search?q=bravo"} {
		if code, data := f.do(anonymous(), "GET", path, nil, bearer(annKey)); code != 404 && code != 403 {
			t.Errorf("GET %s with alpha's key: %d", path, code)
		} else {
			clean("alpha's key", path, data)
		}
	}
	f.expect(anonymous(), "GET", "/api/tenants", nil, bearer(bravoKey), 404, "")

	// Every other module stays closed inside tenants, websockets and
	// event streams included.
	for _, path := range []string{"/api/notifications/settings", "/api/ws", "/api/search?q=bravo", "/api/search/saved", "/api/me/quick-access", "/api/me/sections", "/api/users", "/api/environments", "/api/stacks", "/api/actions", "/api/audit", "/api/mcp"} {
		f.expect(ann, "GET", path, nil, nil, 404, "")
	}

	// Usage (TN4): a tenant reads its own plan, limits and counts only, never
	// another tenant's or the platform's; viewers and operators not at all;
	// the platform's usage routes stay closed.
	cover("GET /api/tenant/usage")
	var bravoPlan struct{ ID int64 }
	f.decode(f.expect(f.admin, "POST", "/api/tenancy/plans", map[string]any{"name": "bravo-secret plan", "limits": map[string]any{"members": map[string]any{"soft": 1, "hard": 50}}}, nil, 201, ""), &bravoPlan)
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/quota", bravo.Tenant.ID), map[string]any{"planId": bravoPlan.ID, "version": 0}, nil, 200, "")
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) VALUES($1,current_date,'servers',987654)`, bravo.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	markers = append(markers, "987654")
	var usage struct {
		Plan  string
		Usage []struct {
			Kind string
			Used int64
			Hard *int64
		}
	}
	body = f.expect(ann, "GET", "/api/tenant/usage", nil, nil, 200, "")
	clean("alpha", "GET /api/tenant/usage", body)
	f.decode(body, &usage)
	for _, u := range usage.Usage {
		if u.Kind == "members" && (u.Used < 1 || u.Hard != nil) {
			t.Fatalf("alpha's members %+v", u)
		}
	}
	// A key acts as an Operator at most, so it never reads usage.
	f.expect(anonymous(), "GET", "/api/tenant/usage", nil, bearer(annKey), 403, "")
	f.expect(vera, "GET", "/api/tenant/usage", nil, nil, 403, "")
	f.expect(otto, "GET", "/api/tenant/usage", nil, nil, 403, "")
	f.decode(f.expect(ben, "GET", "/api/tenant/usage", nil, nil, 200, ""), &usage)
	if usage.Plan != "bravo-secret plan" {
		t.Fatalf("bravo's plan %q", usage.Plan)
	}
	for _, path := range []string{"/api/tenancy/plans", "/api/tenancy/usage", "/api/tenancy/usage/daily", fmt.Sprintf("/api/tenants/%d/quota", alpha.Tenant.ID)} {
		f.expect(ann, "GET", path, nil, nil, 404, "")
	}

	f.tenantSupport(cover, clean, bravo.Tenant.ID, ann, otto, vera, ben)
	f.tenantSignIn(cover, clean, ann, vera, ben)
	f.tenantRoles(cover, clean, ann, vera, ben)
	// Email settings are each tenant's own, for its Owners and Admins
	// (TestTenantMail has the rest).
	cover("GET /api/tenant/email", "PUT /api/tenant/email", "POST /api/tenant/email/test", "POST /api/tenant/email/signing-key")
	f.expect(ben, "PUT", "/api/tenant/email", map[string]any{"senderName": "bravo-secret sender", "replyTo": "", "ownServer": false, "server": map[string]any{}, "wording": map[string]any{}, "version": 0}, nil, 200, "")
	clean("ann", "email settings", f.expect(ann, "GET", "/api/tenant/email", nil, nil, 200, ""))
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "GET", "/api/tenant/email", nil, nil, 403, "")
		f.expect(c, "PUT", "/api/tenant/email", map[string]any{"version": 0}, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/email/test", map[string]any{"kind": "page"}, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/email/signing-key", nil, nil, 403, "")
	}
	f.tenantNetwork(cover, clean, ann, otto, vera, ben)
	f.tenantServersAndTelemetry(cover, clean, &markers, alpha.Tenant.ID, bravo.Tenant.ID, ann, vera, ben, annKey)
	f.tenantWorkloads(cover, clean, alpha.Tenant.ID, bravo.Tenant.ID, ann, otto, vera, ben, annKey)
	f.ownServersCovered(cover, otto, vera)
	f.resellersCovered(cover, ann, otto, vera)
	f.dataCovered(cover, otto, vera)
	f.tenantWebAnalytics(cover, clean, bravo.Tenant.ID, ann, otto, vera, ben)
	f.tenantErrors(cover, clean, bravo.Tenant.ID, ann, otto, vera, ben)

	// Sections: what the platform withholds closes the module's routes in
	// that tenant only; what an owner hides from a role is a view
	// preference. Viewers cannot change sections.
	cover("GET /api/tenant/sections", "PUT /api/tenant/sections", "GET /api/tenant")
	f.decode(f.expect(vera, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if !contains(view.Sections, "tenant/api-keys") || contains(view.Sections, "tenant/sections") {
		t.Fatalf("vera's sections %v", view.Sections)
	}
	f.expect(vera, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"viewer": {}}}, nil, 403, "Your role in this tenant does not allow this")
	f.expect(otto, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"viewer": {}}}, nil, 403, "")
	f.expect(ann, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"viewer": {"tenant/sections"}}}, nil, 400, "")
	f.expect(ann, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"admin": {"tenant/api-keys"}}}, nil, 400, "")
	body = f.expect(ann, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"viewer": {"tenant/api-keys", "tenant/members"}}}, nil, 200, "")
	clean("alpha", "PUT /api/tenant/sections", body)
	f.decode(f.expect(vera, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if contains(view.Sections, "tenant/api-keys") || contains(view.Sections, "tenant/members") || !contains(view.Sections, "tenant/notifications") {
		t.Fatalf("vera's sections after ann hid two %v", view.Sections)
	}
	f.expect(vera, "GET", "/api/me/api-keys", nil, nil, 200, "") // a preference, not a permission
	f.decode(f.expect(bill, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if !contains(view.Sections, "tenant/api-keys") {
		t.Fatalf("alpha's choice reached bravo's viewer: %v", view.Sections)
	}
	var sec struct{ Roles map[string][]string }
	f.decode(f.expect(otto, "GET", "/api/tenant/sections", nil, nil, 200, ""), &sec)
	if len(sec.Roles) != 0 {
		t.Fatalf("an operator reads the role settings %v", sec.Roles)
	}
	body = f.expect(ben, "GET", "/api/tenant/sections", nil, nil, 200, "")
	if strings.Contains(string(body), "tenant/members\"],\"viewer") || strings.Contains(string(body), "api-keys\",\"tenant/members") {
		t.Fatalf("bravo reads alpha's settings: %s", body)
	}
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha.Tenant.ID), map[string]any{"withheld": []string{"tenant/overview"}}, nil, 400, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha.Tenant.ID), map[string]any{"withheld": []string{"tenant/api-keys", "tenant/notifications"}}, nil, 200, "")
	f.expect(ann, "GET", "/api/me/api-keys", nil, nil, 404, "")
	f.expect(ann, "GET", "/api/notifications", nil, nil, 404, "")
	f.expect(anonymous(), "GET", "/api/notifications", nil, bearer(annKey), 404, "")
	f.decode(f.expect(ann, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if contains(view.Sections, "tenant/api-keys") || contains(view.Sections, "tenant/notifications") {
		t.Fatalf("withheld sections still show to ann: %v", view.Sections)
	}
	f.expect(ben, "GET", "/api/me/api-keys", nil, nil, 200, "")
	f.expect(ben, "GET", "/api/notifications", nil, nil, 200, "")
	var withheld struct{ Withheld []string }
	f.decode(f.expect(f.admin, "GET", fmt.Sprintf("/api/tenants/%d/sections", alpha.Tenant.ID), nil, nil, 200, ""), &withheld)
	if len(withheld.Withheld) != 2 {
		t.Fatalf("withheld %v", withheld.Withheld)
	}
	f.expect(ann, "GET", fmt.Sprintf("/api/tenants/%d/sections", alpha.Tenant.ID), nil, nil, 404, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha.Tenant.ID), map[string]any{"withheld": []string{}}, nil, 200, "")
	f.expect(ann, "GET", "/api/me/api-keys", nil, nil, 200, "")

	// Plugins: none is on for alpha, so every route says so, whatever is
	// installed; TestTenantPlugins runs them.
	// A console's socket needs a ticket of its own tenant; TestTenantConsoles
	// opens them.
	cover("GET /api/tenant/plugins", "GET /api/tenant/plugins/{id}/consoles/{console}/socket/{ticket}")
	for _, p := range []string{"GET /api/tenant/plugins/{id}", "GET /api/tenant/plugins/{id}/icons/{path...}", "GET /api/tenant/plugins/{id}/connections",
		"POST /api/tenant/plugins/{id}/connections", "PUT /api/tenant/plugins/{id}/connections/{conn}", "DELETE /api/tenant/plugins/{id}/connections/{conn}",
		"POST /api/tenant/plugins/{id}/connections/{conn}/test", "POST /api/tenant/plugins/{id}/call/{handler}", "POST /api/tenant/plugins/{id}/consoles/{console}/tickets"} {
		cover(p)
		method, path, _ := strings.Cut(strings.NewReplacer("{id}", "x.y", "{path...}", "a.svg", "{conn}", "c", "{handler}", "h", "{console}", "c").Replace(p), " ")
		f.expect(ann, method, path, map[string]any{}, nil, 404, "Your tenant has no such plugin")
	}

	// The tenancy module's own pages (TN2), from alpha: nothing of bravo.
	cover("GET /api/tenant/members", "PUT /api/tenant/members/{user}", "DELETE /api/tenant/members/{user}",
		"GET /api/tenant/invitations", "POST /api/tenant/invitations", "DELETE /api/tenant/invitations/{invitation}",
		"GET /api/tenant/activity", "GET /api/tenant/policy", "PUT /api/tenant/policy")
	for _, path := range []string{"/api/tenant/members", "/api/tenant/invitations", "/api/tenant/activity", "/api/tenant/policy", "/api/tenant/sections", "/api/tenancy/me", "/api/me"} {
		clean("alpha", path, f.expect(ann, "GET", path, nil, nil, 200, ""))
	}
	f.expect(ann, "PUT", "/api/tenant/members/"+userID("ben"), map[string]string{"role": "viewer"}, nil, 404, "Member not found")
	f.expect(ann, "DELETE", "/api/tenant/members/"+userID("bill"), nil, nil, 404, "Member not found")
	var bravoInvitation struct{ ID string }
	f.decode(f.expect(ben, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, ""), &bravoInvitation)
	f.expect(ann, "DELETE", "/api/tenant/invitations/"+bravoInvitation.ID, nil, nil, 404, "")
	// Live updates (TN5): streams in alpha, in bravo and on the platform
	// hear writes in each. A tenant's stream hears its own tenant's changes
	// only; the platform's hears all of them.
	cover("GET /api/events")
	// What was written above is announced first, so nobody hears it late.
	time.Sleep(2 * time.Second)
	annHears, veraHears, benHears, staffHears := f.listen(ann), f.listen(vera), f.listen(ben), f.listen(f.admin)
	f.expect(ann, "PUT", "/api/tenant/policy", map[string]any{"sessionHours": 8, "version": 0}, nil, 200, "")
	var bravoPolicy struct{ SessionHours int }
	f.decode(f.expect(ben, "GET", "/api/tenant/policy", nil, nil, 200, ""), &bravoPolicy)
	if bravoPolicy.SessionHours != 0 {
		t.Fatalf("alpha's policy reached bravo: %+v", bravoPolicy)
	}
	f.expect(ben, "POST", "/api/notifications/read", nil, nil, 200, "")
	f.expect(f.admin, "POST", "/api/notifications/read", nil, nil, 200, "")
	time.Sleep(time.Second)
	heard := map[string][]string{"ann": annHears(), "vera": veraHears(), "ben": benHears(), "staff": staffHears()}
	for who, want := range map[string][]string{"ann": {"/tenant/policy"}, "vera": {"/tenant/policy"}, "ben": {"/notifications/read"}, "staff": {"/tenant/policy", "/notifications/read"}} {
		for _, w := range want {
			if !contains(heard[who], w) {
				t.Errorf("%s did not hear %s: %v", who, w, heard[who])
			}
		}
	}
	// Alpha hears its own writes (the sections ann changed just before may
	// arrive too), never bravo's or the platform's.
	for _, who := range []string{"ann", "vera"} {
		for _, p := range heard[who] {
			if p != "/tenant/policy" && p != "/tenant/sections" {
				t.Errorf("%s in alpha heard %s: %v", who, p, heard[who])
			}
		}
	}
	// Bravo hears its own writes (its invitation above), never alpha's.
	if contains(heard["ben"], "/tenant/policy") {
		t.Errorf("ben in bravo heard alpha's change: %v", heard["ben"])
	}
	// Every allow-listed read, by every alpha role: nothing of bravo's.
	for _, c := range []*http.Client{ann, otto, vera, duo} {
		for _, p := range tenancy.OpenRoutes() {
			method, path, _ := strings.Cut(p, " ")
			// The live stream never ends; it is checked with listen above.
			if method != "GET" || strings.Contains(path, "{") || path == "/api/events" {
				continue
			}
			code, data := f.do(c, method, path, nil, nil)
			// Metrics and search need a query, an export a signal and who is on
			// call a schedule or policy; without, 400.
			// Only a reseller has customers (TestTenantResellers).
			if code == 404 && path == "/api/tenant/customers" {
				continue
			}
			if code != 200 && code != 403 && !(code == 400 && (path == "/api/tenant/metrics" || path == "/api/tenant/telemetry/export" || path == "/api/docs/search" || path == "/api/tenant/search" || path == "/api/tenant/knowledge/search" || path == "/api/oncall/now")) {
				t.Errorf("%s as an alpha member: %d %s", p, code, data)
			}
			clean("alpha", p, data)
		}
	}

	// The database: the opened modules' tables are enforced, and the
	// application role with no tenant set reads and writes nothing there.
	for _, table := range tenancy.OpenTables() {
		var mode string
		if err := db.QueryRow(f.ctx, `SELECT mode FROM tenancy_tables WHERE name=$1`, table).Scan(&mode); err != nil || mode != "enforce" {
			t.Fatalf("%s is in mode %q (%v)", table, mode, err)
		}
		err := pgx.BeginFunc(f.ctx, db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(f.ctx, `SET LOCAL ROLE `+pgx.Identifier{tenancy.AppRoleName()}.Sanitize()+`;SELECT set_config('app.tenant_id','',true)`); err != nil {
				return err
			}
			var n int
			if err := tx.QueryRow(f.ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Errorf("the application role with no tenant reads %d rows of %s", n, table)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The application role reaches nothing else of Core: no closed module's
	// table, no platform table it does not need, no secret column.
	for _, sql := range []string{
		`SELECT has_table_privilege($1,'stacks','SELECT')`, `SELECT has_table_privilege($1,'audit','UPDATE')`,
		`SELECT has_table_privilege($1,'tenant_members','SELECT')`, `SELECT has_table_privilege($1,'tenants','UPDATE')`,
		`SELECT has_table_privilege($1,'search_docs','SELECT')`, `SELECT has_column_privilege($1,'users','password_hash','SELECT')`,
		`SELECT has_table_privilege($1,'auth_api_keys','TRUNCATE')`,
	} {
		var granted bool
		if err := db.QueryRow(f.ctx, sql, tenancy.AppRoleName()).Scan(&granted); err != nil || granted {
			t.Errorf("%s: %v (%v)", sql, granted, err)
		}
	}
	var refused bool
	_ = pgx.BeginFunc(f.ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `SET LOCAL ROLE `+pgx.Identifier{tenancy.AppRoleName()}.Sanitize()+`;SELECT set_config('app.tenant_id','',true);
INSERT INTO user_notifications(user_id,event_id,event,title) VALUES('`+userID("ann")+`'::uuid,0,'event','x')`)
		refused = err != nil
		return nil
	})
	if !refused {
		t.Fatal("the application role with no tenant wrote a notification")
	}

	// Suspension: reads work, every opened module's writes are refused with
	// the notice, and bravo is untouched.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", alpha.Tenant.ID), map[string]string{"reason": "Invoice overdue"}, nil, 200, "")
	f.expect(ann, "GET", "/api/notifications", nil, nil, 200, "")
	f.expect(ann, "GET", "/api/me/api-keys", nil, nil, 200, "")
	f.expect(anonymous(), "GET", "/api/notifications", nil, bearer(annKey), 200, "")
	for _, w := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/notifications/read", nil},
		{"POST", fmt.Sprintf("/api/notifications/%d/archive", annNote), nil},
		{"POST", "/api/me/api-keys", map[string]any{"name": "late", "role": "viewer", "days": 1}},
		{"DELETE", "/api/me/api-keys/" + annKeyID, nil},
		{"PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{}}},
	} {
		body := f.expect(ann, w.method, w.path, w.body, nil, 403, "This tenant is suspended, so it is read-only. Its servers keep running. Contact your provider to restore it.")
		if !strings.Contains(string(body), `"suspended":true`) {
			t.Fatalf("%s %s: %s", w.method, w.path, body)
		}
	}
	f.expect(ben, "POST", "/api/notifications/read", nil, nil, 200, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", alpha.Tenant.ID), nil, nil, 200, "")

	// Support access sees what a viewer sees and changes nothing.
	var grant struct{ ID string }
	f.decode(f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", alpha.Tenant.ID), map[string]any{"reason": "Ticket 77: notifications", "minutes": 15}, nil, 201, ""), &grant)
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	f.decode(f.expect(f.admin, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if view.Tenant.Role != "viewer" || contains(view.Sections, "tenant/sections") {
		t.Fatalf("support access sees %+v", view)
	}
	clean("support in alpha", "GET /api/notifications", f.expect(f.admin, "GET", "/api/notifications", nil, nil, 200, ""))
	f.expect(f.admin, "GET", "/api/me/api-keys", nil, nil, 200, "")
	f.expect(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "support", "role": "viewer", "days": 1}, nil, 403, "Support access is read-only")
	f.expect(f.admin, "POST", "/api/notifications/read", nil, nil, 403, "Support access is read-only")
	f.expect(f.admin, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{}}, nil, 403, "")
	// Secrets Management is not there, and the tenant's own secrets are
	// names only: nothing to reveal, change or answer, no requests.
	none := "/00000000-0000-4000-8000-000000000000"
	for _, q := range []string{"GET /api/secrets", "GET /api/secrets/settings", "GET /api/secrets/usages", "POST /api/secrets/scan", "GET /api/secrets" + none, "GET /api/secrets" + none + "/impact", "POST /api/secrets" + none + "/reveal", "GET /api/secret-rotations", "POST /api/secret-rotations/incident"} {
		method, path, _ := strings.Cut(q, " ")
		f.expect(f.admin, method, path, nil, nil, 404, "")
	}
	f.expect(f.admin, "GET", "/api/tenant/secrets", nil, nil, 200, "")
	for _, q := range []string{"POST /api/tenant/secrets", "POST /api/tenant/secrets" + none + "/reveal", "PUT /api/tenant/secret-settings", "POST /api/tenant/secret-requests" + none + "/approve"} {
		method, path, _ := strings.Cut(q, " ")
		f.expect(f.admin, method, path, map[string]any{}, nil, 403, "")
	}
	f.expect(f.admin, "POST", "/api/tenancy/support/"+grant.ID+"/end", nil, nil, 200, "")

	// Platform staff who are members of a tenant act there as their tenant
	// role, never as administrators.
	staff := anonymous()
	f.expect(staff, "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, nil, 200, "")
	f.expect(staff, "POST", "/api/tenancy/switch", map[string]string{"tenant": "bravo"}, nil, 200, "")
	var me struct{ Role string }
	f.decode(f.expect(staff, "GET", "/api/me", nil, nil, 200, ""), &me)
	if me.Role != "viewer" {
		t.Fatalf("platform staff act in bravo as %q", me.Role)
	}
	var bravoStaff inbox
	f.decode(f.expect(staff, "GET", "/api/notifications", nil, nil, 200, ""), &bravoStaff)
	if len(bravoStaff.Items) != 1 || bravoStaff.Items[0].ID != staffBravoNote {
		t.Fatalf("staff's inbox in bravo %+v", bravoStaff)
	}
	f.expect(staff, "GET", "/api/users", nil, nil, 404, "")

	// The welcome page and tours, each member's own.
	f.tenantOwnOnboarding(cover, clean, ann, vera, ben)

	// TN6: branding, the tenant's own domains and getting started.
	f.tenantBrandDomains(cover, clean, alpha.Tenant.ID, bravo.Tenant.ID, ann, otto, vera, ben, duo, annKey, bravoKey)

	// TN7: the tenant's own billing status.
	f.tenantBilling(cover, clean, alpha.Tenant.ID, bravo.Tenant.ID, ann, otto, vera, ben, annKey, bravoKey)

	// ChatOps: the tenant's own chat connections and links.
	f.tenantChatOps(cover, clean, ann, otto, vera, ben)

	// Docs: the tenant's own spaces.
	f.tenantDocs(cover, clean, ann, ben)

	// Runbooks: the tenant's own guides.
	f.tenantRunbooks(cover, clean, ann, otto, vera, ben)
	f.tenantFlows(cover, clean, ann, otto, vera, ben)

	// Incidents and on-call: the tenant's own schedules, policies and pages.
	f.tenantOnCall(cover, clean, ann, otto, vera, ben)
	// The status page: the tenant's own services, updates and domains.
	f.tenantStatus(cover, clean, ann, otto, vera, ben)
	f.tenantKnowledge(cover, clean, ann, otto, vera, ben)
	// The search and Quick Access, once everything above exists.
	f.tenantSearch(cover, clean, ann, vera, ben)

	// The gate's and the database guard's cost: the same confined read
	// inside a tenant and unconfined on the platform.
	median := func(c *http.Client) time.Duration {
		ds := make([]time.Duration, 41)
		for i := range ds {
			start := time.Now()
			f.expect(c, "GET", "/api/me/api-keys", nil, nil, 200, "")
			ds[i] = time.Since(start)
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		return ds[len(ds)/2]
	}
	platformCost, tenantCost := median(f.admin), median(ann)
	t.Logf("GET /api/me/api-keys: platform %v, inside a tenant (gate, confined) %v; median of 41", platformCost, tenantCost)
	if budget := 100 * time.Millisecond; !raceEnabled && tenantCost > budget {
		t.Errorf("confined requests take %v, budget %v", tenantCost, budget)
	}

	// Every route on the allow-list was tried above.
	for _, p := range tenancy.OpenRoutes() {
		if !covered[p] {
			t.Errorf("%s is open inside tenants but no isolation check covers it: add one to TestTenancyOpenModules", p)
		}
	}
	for p := range covered {
		if !contains(tenancy.OpenRoutes(), p) {
			t.Errorf("TestTenancyOpenModules covers %s, which is not open", p)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
