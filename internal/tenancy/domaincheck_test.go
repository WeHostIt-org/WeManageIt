package tenancy

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestApprovalNeeded (stage 8): internationalised names and names that
// look like Core's own need the platform's approval; ordinary names, and
// Core's own registrable name (refused elsewhere), do not.
func TestApprovalNeeded(t *testing.T) {
	m := &Module{CoreNames: func() []string { return []string{"panel.wemanageit.com", "*.hosting.example.net"} }}
	for d, want := range map[string]bool{
		"xn--pnel-5qa.acme.org":  true,
		"panel.xn--acm-qla.org":  true,
		"wemanage1t.com":         true,
		"login.wernanageit.org":  true,
		"we-manage-it.net":       true,
		"panel.wemanageit.co.uk": true,
		"h0sting.example.org":    true,
		// Core's name inside any label (stage 8 security review).
		"wemanageit-login.acme.org":   true,
		"secure.wemanage1t.acme.io":   true,
		"login.wemanageitsupport.com": true,
		"wernanage-it-panel.acme.org": true,
		"shop-example.org":            true,
		"panel.acme.org":              false,
		"wemanage-login.acme.org":     false,
		// The public suffix is nobody's: Core's "example" there is not a look-alike.
		"panel.acme.example":   false,
		"wemanage.com":         false,
		"panel.wemanageit.com": false,
	} {
		if got := m.approvalNeeded(d) != ""; got != want {
			t.Errorf("%s: needs approval %v, want %v", d, got, want)
		}
	}
	if (&Module{}).approvalNeeded("wemanage1t.com") != "" {
		t.Error("a look-alike of no name")
	}
}

// TestRecheckDomains (stage 8): a verified domain's record is checked once
// a day; the first failure is recorded, a record back clears it, and a
// domain failing for 7 days goes back to pending and stops mapping.
func TestRecheckDomains(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	if _, err := New(ctx, db); err != nil {
		t.Fatal(err)
	}
	const good, gone = "00000000-0000-4000-8000-0000000000b1", "00000000-0000-4000-8000-0000000000b2"
	if _, err := db.Exec(ctx, `INSERT INTO tenant_domains(id,tenant_id,domain,token,status,verified_at) VALUES($1,2,'panel.acme.org','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','verified',now()),($2,3,'panel.globex.org','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','verified',now())`, good, gone); err != nil {
		t.Fatal(err)
	}
	records := map[string][]string{"_wemanageit-tenant.panel.acme.org": {"wmi-tenant=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}
	asked := 0
	m.LookupTXT = func(ctx context.Context, name string) ([]string, error) {
		asked++
		if v, ok := records[name]; ok {
			return v, nil
		}
		return nil, errors.New("no such host")
	}
	state := func(id string) (status string, failing *time.Time, checkErr string) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT status,recheck_failed_since,check_error FROM tenant_domains WHERE id=$1`, id).Scan(&status, &failing, &checkErr); err != nil {
			t.Fatal(err)
		}
		return
	}
	day0 := time.Now()
	if err := m.RecheckDomains(ctx, day0); err != nil || asked != 2 {
		t.Fatalf("first round: %v, %d asked", err, asked)
	}
	if s, f, _ := state(good); s != "verified" || f != nil {
		t.Fatalf("a good record: %s %v", s, f)
	}
	if s, f, e := state(gone); s != "verified" || f == nil || e == "" {
		t.Fatalf("a missing record: %s %v %q", s, f, e)
	}
	// Checked a moment ago: not asked again the same day.
	if err := m.RecheckDomains(ctx, day0.Add(time.Hour)); err != nil || asked != 2 {
		t.Fatalf("same day: %v, %d asked", err, asked)
	}
	// Still failing after six days: kept.
	if err := m.RecheckDomains(ctx, day0.Add(6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if s, _, _ := state(gone); s != "verified" {
		t.Fatalf("unpinned after six days: %s", s)
	}
	// A record put back clears the failure.
	records["_wemanageit-tenant.panel.globex.org"] = []string{"wmi-tenant=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	if err := m.RecheckDomains(ctx, day0.Add(7*24*time.Hour+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if s, f, e := state(gone); s != "verified" || f != nil || e != "" {
		t.Fatalf("a record put back: %s %v %q", s, f, e)
	}
	// Gone again for seven days: unpinned, recorded, the token kept.
	delete(records, "_wemanageit-tenant.panel.globex.org")
	start := day0.Add(9 * 24 * time.Hour)
	for _, at := range []time.Time{start, start.Add(3 * 24 * time.Hour), start.Add(7*24*time.Hour + time.Minute)} {
		if err := m.RecheckDomains(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	if s, f, e := state(gone); s != "pending" || f != nil || e == "" {
		t.Fatalf("after seven days of failures: %s %v %q", s, f, e)
	}
	var audits int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='tenancy.domain.unpin' AND tenant_id=3`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("unpin recorded %d times: %v", audits, err)
	}
	if s, _, _ := state(good); s != "verified" {
		t.Fatalf("acme's domain: %s", s)
	}
}
