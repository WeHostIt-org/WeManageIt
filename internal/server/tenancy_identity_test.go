package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
)

// tenancyFixture drives Core with tenancy on (docs/TENANCY.md, phase TN2).
type tenancyFixture struct {
	*infraFixture
}

func (f tenancyFixture) do(c *http.Client, method, path string, body any, header map[string]string) (int, []byte) {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	// Every request comes from its own address, so the per-address limits
	// on sign-in and invitations do not trip over this test's volume.
	n := addressSeq.Add(1)
	req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.%d.%d.%d", n/62500%250+1, n/250%250, n%250+1))
	for k, v := range header {
		// A "Host" entry is the request's Host, as a reverse proxy passes a
		// tenant's domain (TN6).
		// The client's jar files cookies under the Host, so the session's
		// cookies are added here, as a browser on that domain sends its own.
		if k == "Host" {
			req.Host = v
			if c.Jar != nil {
				for _, ck := range c.Jar.Cookies(req.URL) {
					req.AddCookie(ck)
				}
			}
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

// expect asserts a status and, when message is set, the error message.
func (f tenancyFixture) expect(c *http.Client, method, path string, body any, header map[string]string, status int, message string) []byte {
	f.t.Helper()
	got, data := f.do(c, method, path, body, header)
	if got != status {
		f.t.Fatalf("%s %s %v: %d %s, want %d", method, path, header, got, data, status)
	}
	if message != "" {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e)
		if e.Error != message {
			f.t.Fatalf("%s %s: message %q, want %q", method, path, e.Error, message)
		}
	}
	return data
}

var addressSeq atomic.Int64

// listen opens c's live update stream (GET /api/events) and returns a
// function that closes the stream and returns the IDs of the changes it
// heard, in order, without repeats. Changes are gathered for a quarter of
// a second before they are sent: wait a moment before closing.
func (f tenancyFixture) listen(c *http.Client) func() []string {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.ctx)
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/api/events", nil)
	req.Header.Set("X-WMI-Request", "1")
	n := addressSeq.Add(1)
	req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.%d.%d.%d", n/62500%250+1, n/250%250, n%250+1))
	res, err := c.Do(req)
	if err != nil {
		cancel()
		f.t.Fatal(err)
	}
	if res.StatusCode != 200 {
		data, _ := io.ReadAll(res.Body)
		cancel()
		f.t.Fatalf("GET /api/events: %d %s", res.StatusCode, data)
	}
	var mu sync.Mutex
	heard := []string{}
	opened, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(res.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				if event = strings.TrimPrefix(line, "event: "); event == "open" {
					close(opened)
				}
			case strings.HasPrefix(line, "data: ") && event == "change":
				var batch []struct{ ID string }
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &batch)
				mu.Lock()
				for _, e := range batch {
					if !slices.Contains(heard, e.ID) {
						heard = append(heard, e.ID)
					}
				}
				mu.Unlock()
			}
		}
	}()
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		cancel()
		f.t.Fatal("the live stream did not open")
	}
	return func() []string {
		cancel()
		res.Body.Close()
		<-done
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(heard)
	}
}

func anonymous() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func (f tenancyFixture) login(name, tenantSlug string, status int) *http.Client {
	f.t.Helper()
	c := anonymous()
	body := map[string]string{"username": name, "password": name + "-long-password"}
	if tenantSlug != "" {
		body["tenant"] = tenantSlug
	}
	f.expect(c, "POST", "/api/auth/login", body, nil, status, "")
	return c
}

type createdTenant struct {
	Tenant struct {
		ID      int64
		Slug    string
		Version int
	}
	Invitation struct{ Token, Path string }
}

func (f tenancyFixture) createTenant(slug string) createdTenant {
	f.t.Helper()
	var out createdTenant
	f.decode(f.expect(f.admin, "POST", "/api/tenants", map[string]any{"slug": slug, "name": strings.ToUpper(slug[:1]) + slug[1:] + " Ltd", "ownerInvitation": true}, nil, 201, ""), &out)
	if out.Invitation.Token == "" || !strings.Contains(out.Invitation.Path, out.Invitation.Token) {
		f.t.Fatalf("no owner invitation: %+v", out)
	}
	return out
}

// accept takes an invitation with a new account named name.
func (f tenancyFixture) accept(token, name string) {
	f.t.Helper()
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": token, "username": name, "password": name + "-long-password"}, nil, 201, "")
}

type tenancyMe struct {
	Current *struct {
		ID   int64
		Slug string
		Role string
	}
	Choosing bool
	Staff    bool
	Tenants  []struct{ Slug string }
}

func (f tenancyFixture) me(c *http.Client) tenancyMe {
	f.t.Helper()
	var me tenancyMe
	f.decode(f.expect(c, "GET", "/api/tenancy/me", nil, nil, 200, ""), &me)
	return me
}

func (f tenancyFixture) memberID(tenantID int64, username string) string {
	f.t.Helper()
	var members []struct{ UserID, Username string }
	f.decode(f.expect(f.admin, "GET", fmt.Sprintf("/api/tenants/%d/members", tenantID), nil, nil, 200, ""), &members)
	for _, m := range members {
		if m.Username == username {
			return m.UserID
		}
	}
	f.t.Fatalf("%s is not a member of %d: %+v", username, tenantID, members)
	return ""
}

const (
	noTenantAccess = "You do not have access to that tenant"
	badSignIn      = "Invalid username or password"
	closedLink     = "This invitation is invalid, used, revoked or expired"
)

// TestTenancyIdentity tries to break tenant isolation in identity and
// lifecycle: every way a person, session, token or invitation of one tenant
// could act in another, or learn that another exists.
func TestTenancyIdentity(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenancyid", nil)}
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

	// Tenancy is off until platform staff turn it on.
	f.expect(f.admin, "POST", "/api/tenants", map[string]any{"slug": "early", "name": "Early"}, nil, 409, "Turn tenancy on before creating tenants")
	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")

	// Slugs: shape, reserved names, case-insensitive uniqueness.
	for _, bad := range []string{"ad", "admin", "API", "www", "static", "platform", "t", "-acme", "acme-", "ac--me", "acme_ltd", "ácme", strings.Repeat("a", 41), "healthz", "worker-api"} {
		f.expect(f.admin, "POST", "/api/tenants", map[string]any{"slug": bad, "name": "Bad"}, nil, 400, "")
	}
	acme := f.createTenant("acme")
	globex := f.createTenant("globex")
	initech := f.createTenant("initech")
	f.expect(f.admin, "POST", "/api/tenants", map[string]any{"slug": "ACME", "name": "Copy"}, nil, 409, "That slug is taken; choose another")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d", acme.Tenant.ID), map[string]any{"slug": "acme2", "name": "Acme Ltd", "version": acme.Tenant.Version}, nil, 400, "A tenant's slug never changes")
	f.expect(f.admin, "GET", "/api/tenants/1", nil, nil, 404, "")

	// Invitations: the offer names the tenant, the link works once, and
	// every unusable link reads the same.
	public := anonymous()
	var offer struct{ Tenant, Slug, Role string }
	f.decode(f.expect(public, "POST", "/api/tenancy/invitations/offer", map[string]string{"token": acme.Invitation.Token}, nil, 200, ""), &offer)
	if offer.Slug != "acme" || offer.Role != "owner" {
		t.Fatalf("offer %+v", offer)
	}
	f.accept(acme.Invitation.Token, "alice")
	f.expect(public, "POST", "/api/tenancy/invitations/accept", map[string]string{"token": acme.Invitation.Token, "username": "mallory", "password": "mallory-long-password"}, nil, 404, closedLink)
	f.expect(public, "POST", "/api/tenancy/invitations/offer", map[string]string{"token": acme.Invitation.Token}, nil, 404, closedLink)
	f.expect(public, "POST", "/api/tenancy/invitations/offer", map[string]string{"token": "wmiti_" + strings.Repeat("A", 43)}, nil, 404, closedLink)
	f.expect(public, "POST", "/api/tenancy/invitations/offer", map[string]string{"token": "nonsense"}, nil, 404, closedLink)
	f.accept(globex.Invitation.Token, "bob")
	f.accept(initech.Invitation.Token, "carol")

	// Two people racing for one link: exactly one account is made.
	var race struct{ Token string }
	f.decode(f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/invitations", initech.Tenant.ID), map[string]any{"role": "viewer"}, nil, 201, ""), &race)
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("racer%d", i)
			codes[i], _ = f.do(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": race.Token, "username": name, "password": name + "-long-password"}, nil)
		}(i)
	}
	wg.Wait()
	sort.Ints(codes)
	if codes[0] != 201 || codes[1] != 404 || codes[len(codes)-1] != 404 {
		t.Fatalf("racing accepts: %v, want one 201 and the rest 404", codes)
	}

	// Shared sign-in: the only tenant is derived; nothing of another tenant
	// or of the platform is named or reachable.
	alice := f.login("alice", "", 200)
	me := f.me(alice)
	if me.Staff || me.Current == nil || me.Current.Slug != "acme" || me.Current.Role != "owner" || len(me.Tenants) != 1 {
		t.Fatalf("alice %+v", me)
	}
	for _, path := range []string{"/api/tenants", "/api/users", "/api/tenancy/settings", fmt.Sprintf("/api/tenants/%d", globex.Tenant.ID), "/api/audit"} {
		f.expect(alice, "GET", path, nil, nil, 404, "")
	}
	// Guessed tenants in the header, as IDs, slugs or the platform, and in
	// the switch: one answer whether the tenant exists or not.
	for i, guess := range []string{"globex", fmt.Sprint(globex.Tenant.ID), "platform", "nosuch", "99999", "../globex", "GLOBEX", "1", "globex%2f..", " globex"} {
		f.expect(alice, "GET", "/api/tenant", nil, map[string]string{"X-WMI-Tenant": guess}, 403, noTenantAccess)
		if i < 6 { // the switch allows ten attempts a minute
			f.expect(alice, "POST", "/api/tenancy/switch", map[string]string{"tenant": guess}, nil, 403, noTenantAccess)
		}
	}
	// Guessed tenants in the query, path and cookies change nothing.
	var own struct{ Tenant struct{ Slug string } }
	f.decode(f.expect(alice, "GET", "/api/tenant?tenant=globex&tenant_id="+fmt.Sprint(globex.Tenant.ID), nil, map[string]string{"Cookie": "wmi_tenant=globex"}, 200, ""), &own)
	if own.Tenant.Slug != "acme" {
		t.Fatalf("query or cookie moved alice to %q", own.Tenant.Slug)
	}
	f.expect(alice, "GET", fmt.Sprintf("/api/tenants/%d/members", globex.Tenant.ID), nil, nil, 404, "")
	f.expect(alice, "GET", "/api/tenant/members%2F..%2F..%2Ftenants", nil, nil, 404, "")
	// Update proposals and the supply chain work with the platform's
	// accounts and engines: a tenant's owner reaches none of their routes.
	for _, op := range api.Operations() {
		if strings.HasPrefix(op.Path, "/api/update-bot") || strings.HasPrefix(op.Path, "/api/supply-chain") {
			f.expect(alice, op.Method, strings.ReplaceAll(op.Path, "{id}", "00000000-0000-0000-0000-000000000001"), map[string]any{}, nil, 404, "")
		}
	}
	// Only acme's members are listed; bob of globex cannot be touched.
	var members []struct{ Username string }
	f.decode(f.expect(alice, "GET", "/api/tenant/members", nil, nil, 200, ""), &members)
	if len(members) != 1 || members[0].Username != "alice" {
		t.Fatalf("acme members %+v", members)
	}
	bobID := f.memberID(globex.Tenant.ID, "bob")
	f.expect(alice, "PUT", "/api/tenant/members/"+bobID, map[string]string{"role": "viewer"}, nil, 404, "Member not found")
	f.expect(alice, "DELETE", "/api/tenant/members/"+bobID, nil, nil, 404, "Member not found")
	// A forged session binding to another tenant is ignored.
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_sessions(session_id,tenant_id) SELECT id,$1 FROM sessions WHERE user_id=(SELECT id FROM users WHERE username='alice')`, globex.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	if me := f.me(alice); me.Current == nil || me.Current.Slug != "acme" {
		t.Fatalf("forged binding moved alice: %+v", me)
	}

	// The tenant's sign-in address: a non-member, an unknown tenant, a
	// wrong password and an unknown person read the same, and take about
	// as long.
	f.login("alice", "acme", 200)
	// The kinds take turns, round by round, and each is judged by its
	// median, so a busy moment on a shared machine slows every kind alike
	// and one slow try does not decide. Under the race detector the times
	// are only logged.
	kinds := []struct{ name, user, password, tenant string }{
		{"non-member", "alice", "alice-long-password", "globex"},
		{"unknown tenant", "alice", "alice-long-password", "nosuch"},
		{"wrong password", "alice", "wrong-long-password", "acme"},
		{"unknown person", "nobody", "nobody-long-password", "acme"},
		{"platform as member", "alice", "alice-long-password", "platform"},
	}
	const rounds = 7
	tries := map[string][]time.Duration{}
	for round := 0; round < rounds; round++ {
		for k, c := range kinds {
			start := time.Now()
			f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": c.user, "password": c.password, "tenant": c.tenant}, map[string]string{"X-Forwarded-For": fmt.Sprintf("198.51.%d.%d", 100+k, round+1)}, 401, badSignIn)
			tries[c.name] = append(tries[c.name], time.Since(start))
		}
	}
	timings := map[string]time.Duration{}
	low, high := time.Hour, time.Duration(0)
	for name, ds := range tries {
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		timings[name] = ds[len(ds)/2]
		low, high = min(low, timings[name]), max(high, timings[name])
	}
	t.Logf("sign-in refusal timings (median of %d): %v", rounds, timings)
	if !raceEnabled && high > 3*low+50*time.Millisecond {
		t.Errorf("sign-in refusals differ in time: %v", timings)
	}
	// Platform staff sign in at the platform's address; tenant members
	// cannot.
	f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password", "tenant": "platform"}, nil, 200, "")

	// API keys and other tokens act in the platform tenant only.
	var key struct{ Key string }
	f.decode(f.expect(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "tenancy", "role": "admin", "days": 1}, nil, 201, ""), &key)
	bearer := map[string]string{"Authorization": "Bearer " + key.Key}
	f.expect(anonymous(), "GET", "/api/tenants", nil, bearer, 200, "")
	bearer["X-WMI-Tenant"] = "acme"
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer, 403, noTenantAccess)
	if code, _ := f.do(anonymous(), "POST", "/api/tenancy/switch", map[string]string{"tenant": "platform"}, bearer); code == 200 {
		t.Fatal("an API key chose a tenant for later requests")
	}

	// Platform operators are not tenant admins and the reverse: an
	// operator without tenants.manage cannot manage tenants.
	operator := f.user("ops", "operator")
	f.expect(operator, "GET", "/api/tenants", nil, nil, 403, "")

	// Joining with an existing account: bob gets acme too and then must
	// choose; his invitation cannot be used again.
	var invite struct{ Token string }
	f.decode(f.expect(alice, "POST", "/api/tenant/invitations", map[string]any{"role": "operator"}, nil, 201, ""), &invite)
	bob := f.login("bob", "", 200)
	f.expect(bob, "POST", "/api/tenancy/invitations/join", map[string]string{"token": invite.Token}, nil, 200, "")
	f.expect(bob, "POST", "/api/tenancy/invitations/join", map[string]string{"token": invite.Token}, nil, 404, closedLink)
	carol := f.login("carol", "", 200)
	f.expect(carol, "POST", "/api/tenancy/invitations/join", map[string]string{"token": invite.Token}, nil, 404, closedLink)
	// bob's open session now has two tenants and must choose one.
	if me := f.me(bob); !me.Choosing || me.Current != nil || len(me.Tenants) != 2 {
		t.Fatalf("bob with two tenants %+v", me)
	}
	bob2 := f.login("bob", "", 200)
	f.expect(bob2, "GET", "/api/tenant", nil, nil, 409, "Choose a tenant to continue")
	f.expect(bob2, "POST", "/api/tenancy/switch", map[string]string{"tenant": "acme"}, nil, 200, "")
	f.decode(f.expect(bob2, "GET", "/api/tenant", nil, nil, 200, ""), &own)
	if own.Tenant.Slug != "acme" {
		t.Fatalf("bob switched to %q", own.Tenant.Slug)
	}
	// An operator in acme cannot manage it; an admin cannot make owners.
	f.expect(bob2, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 403, "")
	f.expect(alice, "PUT", "/api/tenant/members/"+f.memberID(acme.Tenant.ID, "bob"), map[string]string{"role": "admin"}, nil, 200, "")
	f.expect(bob2, "POST", "/api/tenant/invitations", map[string]any{"role": "owner"}, nil, 403, "Only a Tenant Owner can invite owners")
	f.expect(bob2, "DELETE", "/api/tenant/members/"+f.memberID(acme.Tenant.ID, "alice"), nil, nil, 403, "")
	// The last owner stays.
	f.expect(alice, "PUT", "/api/tenant/members/"+f.memberID(acme.Tenant.ID, "alice"), map[string]string{"role": "admin"}, nil, 409, "")

	// Suspension: open sessions see it on their next request; writes are
	// refused, reads continue. Writes racing the suspension either finish
	// before it or are refused after it.
	stop := make(chan struct{})
	var after []int
	var mu sync.Mutex
	suspended := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			code, _ := f.do(alice, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil)
			select {
			case <-suspended:
				mu.Lock()
				after = append(after, code)
				mu.Unlock()
			default:
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", acme.Tenant.ID), map[string]string{"reason": "Invoice overdue"}, nil, 200, "")
	close(suspended)
	time.Sleep(150 * time.Millisecond)
	close(stop)
	mu.Lock()
	// The first write may have started before the suspension landed.
	for i, code := range after {
		if i > 0 && code != 403 {
			t.Fatalf("write %d after suspension: %d", i, code)
		}
	}
	mu.Unlock()
	var view struct {
		Tenant       struct{ Status string }
		StatusReason string
	}
	f.decode(f.expect(alice, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if view.Tenant.Status != "suspended" || view.StatusReason != "Invoice overdue" {
		t.Fatalf("suspended view %+v", view)
	}
	body := f.expect(alice, "PUT", "/api/tenant/policy", map[string]any{"mfaRequired": true, "version": 0}, nil, 403, "")
	if !strings.Contains(string(body), `"suspended":true`) {
		t.Fatalf("suspension refusal %s", body)
	}
	f.expect(alice, "GET", "/api/tenant/members", nil, nil, 200, "")
	f.expect(public, "POST", "/api/tenancy/invitations/offer", map[string]string{"token": invite.Token}, nil, 404, closedLink)
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", acme.Tenant.ID), nil, nil, 200, "")
	f.expect(alice, "PUT", "/api/tenant/policy", map[string]any{"sessionHours": 12, "version": 0}, nil, 200, "")
	// The IP allow-list holds back everything of the tenant from another
	// address, but the person can still read their tenants and switch away.
	f.expect(alice, "PUT", "/api/tenant/policy", map[string]any{"sessionHours": 12, "ipAllow": []string{"10.0.0.0/8"}, "version": 1}, nil, 200, "")
	outside := map[string]string{"X-Forwarded-For": "192.0.2.10"}
	f.expect(alice, "GET", "/api/tenant", nil, outside, 403, "Your network address is not allowed by this tenant's security policy")
	f.expect(alice, "GET", "/api/tenant/members", nil, outside, 403, "")
	f.expect(alice, "GET", "/api/tenancy/me", nil, outside, 200, "")
	f.expect(alice, "POST", "/api/tenancy/switch", map[string]string{"tenant": "acme"}, outside, 200, "")
	f.expect(alice, "PUT", "/api/tenant/policy", map[string]any{"sessionHours": 12, "version": 2}, nil, 200, "")

	// Support access: needs a reason, is visible to the tenant, and ends.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", acme.Tenant.ID), map[string]any{"role": "viewer", "reason": "no"}, nil, 400, "")
	var grant struct{ ID string }
	f.decode(f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", acme.Tenant.ID), map[string]any{"role": "viewer", "reason": "Ticket 4411: members list", "minutes": 15}, nil, 201, ""), &grant)
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "acme"}, nil, 200, "")
	f.expect(f.admin, "GET", "/api/tenant/members", nil, nil, 200, "")
	f.expect(f.admin, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 403, "")
	f.expect(f.admin, "GET", "/api/tenants", nil, nil, 404, "")
	var activity []struct{ Action, Actor string }
	f.decode(f.expect(alice, "GET", "/api/tenant/activity", nil, nil, 200, ""), &activity)
	seen := map[string]bool{}
	for _, e := range activity {
		seen[e.Action] = true
	}
	for _, want := range []string{"tenancy.support.start", "tenancy.support.enter", "tenancy.tenant.suspend", "tenancy.tenant.resume", "tenancy.policy.update"} {
		if !seen[want] {
			t.Errorf("acme's activity lacks %s: %v", want, seen)
		}
	}
	var platformRows int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE tenant_id=1 AND action IN ('tenancy.support.start','tenancy.tenant.suspend')`).Scan(&platformRows); err != nil || platformRows != 2 {
		t.Fatalf("platform trail: %d %v", platformRows, err)
	}
	// Nothing about another tenant leaks into acme's activity.
	var leaks int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE tenant_id=$1 AND (details::text ILIKE '%globex%' OR details::text ILIKE '%initech%')`, acme.Tenant.ID).Scan(&leaks); err != nil || leaks != 0 {
		t.Fatalf("acme's trail names other tenants: %d %v", leaks, err)
	}
	f.expect(f.admin, "POST", "/api/tenancy/support/"+grant.ID+"/end", nil, nil, 200, "")
	f.expect(f.admin, "GET", "/api/tenants", nil, nil, 200, "")
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "acme"}, nil, 403, noTenantAccess)
	// Support access sees what a viewer sees (TN3): it is never granted as
	// an admin, a grant made as an admin before acts as a viewer, and it is
	// used only after entering with the switch, which the tenant's trail
	// records.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", acme.Tenant.ID), map[string]any{"role": "admin", "reason": "Ticket 4412: invitations", "minutes": 15}, nil, 400, "Support access is as a viewer")
	f.decode(f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", acme.Tenant.ID), map[string]any{"reason": "Ticket 4412: invitations", "minutes": 15}, nil, 201, ""), &grant)
	if _, err := db.Exec(f.ctx, `UPDATE tenant_support_access SET role='admin' WHERE id=$1::uuid`, grant.ID); err != nil {
		t.Fatal(err)
	}
	f.expect(f.admin, "GET", "/api/tenant/members", nil, map[string]string{"X-WMI-Tenant": "acme"}, 403, "Enter the tenant with the switch to use support access")
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "acme"}, nil, 200, "")
	var supportView struct{ Tenant struct{ Role string } }
	f.decode(f.expect(f.admin, "GET", "/api/tenant", nil, nil, 200, ""), &supportView)
	if supportView.Tenant.Role != "viewer" {
		t.Fatalf("an admin support grant acts as %q", supportView.Tenant.Role)
	}
	f.expect(f.admin, "GET", "/api/tenant/invitations", nil, nil, 403, "")
	f.expect(f.admin, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 403, "")
	f.expect(f.admin, "GET", "/api/tenant/members", nil, map[string]string{"X-WMI-Tenant": "acme"}, 200, "")
	f.expect(f.admin, "POST", "/api/tenancy/support/"+grant.ID+"/end", nil, nil, 200, "")

	// Removal takes effect on the next request; a person removed from
	// their only tenant is signed out and never becomes platform staff.
	f.expect(f.admin, "DELETE", fmt.Sprintf("/api/tenants/%d/members/%s", initech.Tenant.ID, f.memberID(initech.Tenant.ID, "carol")), nil, nil, 409, "")
	// Adding the last owner again with another role would bypass the owner
	// rules; a member's role changes only through the member.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/members", initech.Tenant.ID), map[string]string{"username": "carol", "role": "viewer"}, nil, 409, "That person is already a member; change their role instead")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/members", initech.Tenant.ID), map[string]string{"username": "bob", "role": "owner"}, nil, 201, "")
	f.expect(f.admin, "DELETE", fmt.Sprintf("/api/tenants/%d/members/%s", initech.Tenant.ID, f.memberID(initech.Tenant.ID, "carol")), nil, nil, 200, "")
	f.expect(carol, "GET", "/api/tenant", nil, nil, 401, "")
	carol = f.login("carol", "", 200)
	if me := f.me(carol); me.Staff || !me.Choosing || len(me.Tenants) != 0 {
		t.Fatalf("removed carol %+v", me)
	}
	f.expect(carol, "GET", "/api/users", nil, nil, 409, "")
	f.expect(carol, "GET", "/api/me", nil, nil, 200, "")

	// Platform staff added to a tenant stay platform staff.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/members", globex.Tenant.ID), map[string]string{"username": "infra-admin", "role": "viewer"}, nil, 201, "")
	if me := f.me(f.admin); !me.Staff || me.Current == nil || me.Current.Slug != "platform" {
		t.Fatalf("admin after joining globex %+v", me)
	}
	f.expect(f.admin, "GET", "/api/users", nil, nil, 200, "")

	// Archive: a fresh sign-in and the typed slug; nobody enters again,
	// nothing is deleted and the slug is never given out again.
	if _, err := db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()-interval '10 minutes',step_up_at=NULL WHERE user_id=(SELECT id FROM users WHERE username='infra-admin')`); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.do(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/archive", globex.Tenant.ID), map[string]any{"confirm": "globex"}, nil); code == 200 {
		t.Fatal("archive without a fresh sign-in")
	}
	admin := anonymous()
	f.expect(admin, "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, nil, 200, "")
	f.admin = admin
	f.expect(admin, "POST", fmt.Sprintf("/api/tenants/%d/archive", globex.Tenant.ID), map[string]any{"confirm": "Globex"}, nil, 400, "Type the tenant's slug to confirm")
	f.expect(admin, "POST", fmt.Sprintf("/api/tenants/%d/archive", globex.Tenant.ID), map[string]any{"confirm": "globex", "retentionDays": 10}, nil, 400, "")
	f.expect(admin, "POST", fmt.Sprintf("/api/tenants/%d/archive", globex.Tenant.ID), map[string]any{"confirm": "globex", "retentionDays": 30, "reason": "Contract ended"}, nil, 200, "")
	f.expect(bob, "GET", "/api/tenant", nil, nil, 409, "Choose a tenant to continue")
	if me := f.me(bob); !me.Choosing || len(me.Tenants) != 2 || me.Tenants[0].Slug == "globex" || me.Tenants[1].Slug == "globex" {
		t.Fatalf("bob after globex was archived %+v", me)
	}
	f.expect(bob, "POST", "/api/tenancy/switch", map[string]string{"tenant": "globex"}, nil, 403, noTenantAccess)
	f.expect(admin, "POST", "/api/tenants", map[string]any{"slug": "globex", "name": "New Globex"}, nil, 409, "That slug is taken; choose another")
	var kept int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM tenant_members WHERE tenant_id=$1`, globex.Tenant.ID).Scan(&kept); err != nil || kept == 0 {
		t.Fatalf("archive removed members: %d %v", kept, err)
	}
	f.expect(admin, "GET", fmt.Sprintf("/api/tenants/%d/export", globex.Tenant.ID), nil, nil, 200, "")

	// The gate's cost: one batched round trip per request.
	start := time.Now()
	const n = 100
	for i := 0; i < n; i++ {
		f.expect(alice, "GET", "/api/tenant", nil, nil, 200, "")
	}
	per := time.Since(start) / n
	t.Logf("GET /api/tenant inside a tenant: %v a request over %d requests", per, n)
	budget := 100 * time.Millisecond
	if raceEnabled {
		budget *= 5
	}
	if per > budget {
		t.Errorf("tenant requests take %v, budget %v", per, budget)
	}
}
