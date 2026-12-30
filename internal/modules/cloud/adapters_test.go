package cloud

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func adapter(t *testing.T, f *fakeCloud, kind string) Provider {
	t.Helper()
	opts := Options{}
	if kind == OVH {
		opts = Options{Project: strings.Repeat("a", 32), User: "user-Ab1", Regions: []string{"GRA11"}}
		ovhSessions.Lock()
		ovhSessions.m = map[[32]byte]*ovhSession{}
		ovhSessions.Unlock()
	}
	p, err := newProvider(kind, testToken, opts, f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestAdapters runs every operation of the provider interface against each
// provider's fake API: a server's whole life, its actions, and each kind
// of resource created, listed and deleted.
func TestAdapters(t *testing.T) {
	cases := []struct {
		kind, typ, bigger, location, image string
		monthly, snapshotGB                int64
		kinds                              []string
	}{
		{Hetzner, "cx22", "cx32", "nbg1", "ubuntu-24.04", 3_790_000, 11_000, []string{"ssh-key", "firewall", "network", "volume"}},
		{DigitalOcean, "s-1vcpu-1gb", "s-2vcpu-4gb", "fra1", "ubuntu-24-04-x64", 6_000_000, 60_000, []string{"ssh-key", "firewall", "network", "volume"}},
		{OVH, "b3-8", "b3-16", "GRA11", "Ubuntu 24.04", 36_500_000, 11_023, []string{"ssh-key", "firewall", "network", "volume"}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := context.Background()
			f := newFake(t)
			p := adapter(t, f, tc.kind)
			if err := p.Test(ctx); err != nil {
				t.Fatal(err)
			}
			c, err := p.Catalog(ctx)
			if err != nil {
				t.Fatal(err)
			}
			price := int64(0)
			for _, x := range c.Types {
				if x.ID == tc.typ {
					price = x.MonthlyAt(tc.location)
				}
				if strings.Contains(x.ID, "win") {
					t.Error("a Windows size is offered")
				}
			}
			if price != tc.monthly || c.Prices[priceSnapshotGB] != tc.snapshotGB || c.Prices[priceVolumeGB] <= 0 {
				t.Errorf("prices: type %d, others %v", price, c.Prices)
			}
			tags := map[string]string{tagInstall: "me", tagServer: "s1", tagOp: "0b7c1c52-0d5b-4c5a-9f0e-3f1f4f1f7a10"}
			made, err := p.Create(ctx, CreateRequest{Name: "web-1", Type: tc.typ, Location: tc.location, Image: tc.image, Tags: tags, UserData: "#cloud-config\n"})
			if err != nil || made.ID == "" {
				t.Fatal(made, err)
			}
			got, found, err := p.Get(ctx, made.ID)
			if err != nil || !found || got.Name != "web-1" || got.Location != tc.location || got.Tags[tagServer] != "s1" || got.IPv4 == "" || got.Created == nil {
				t.Fatalf("read back: %+v %v %v", got, found, err)
			}
			if list, err := p.List(ctx, tagServer, "s1"); err != nil || len(list) != 1 {
				t.Fatal("by tag:", list, err)
			}
			if list, err := p.List(ctx, tagServer, "other"); err != nil || len(list) != 0 {
				t.Fatal("another tag matched:", list, err)
			}
			if err := p.Power(ctx, made.ID, "stop"); err != nil {
				t.Fatal(err)
			}
			if got, _, _ = p.Get(ctx, made.ID); got.Status != "off" {
				t.Fatal("after a stop:", got.Status)
			}
			if err := p.Resize(ctx, made.ID, tc.bigger); err != nil {
				t.Fatal(err)
			}
			if got, _, _ = p.Get(ctx, made.ID); got.Confirm {
				if err := p.(confirmer).Confirm(ctx, made.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.Power(ctx, made.ID, "start"); err != nil {
				t.Fatal(err)
			}
			if got, _, _ = p.Get(ctx, made.ID); got.Type != tc.bigger || got.Status != "running" || got.Confirm {
				t.Fatalf("after the resize: %+v", got)
			}
			info, _ := providerInfo(tc.kind)
			for _, action := range []string{"reboot", "rescue", "unrescue", "rebuild", "snapshot"} {
				err := p.Act(ctx, made.ID, action, ActInput{Image: tc.image, Name: snapshotName("Before", tags[tagOp]), Tags: tags, SSHKeys: []string{"5"}})
				has := slicesContains(info.Abilities, strings.Replace(action, "unrescue", "rescue", 1))
				var pe *ProviderError
				if has && err != nil || !has && !(errors.As(err, &pe) && pe.Definite) {
					t.Fatalf("%s (has it: %v): %v", action, has, err)
				}
			}
			for _, kind := range tc.kinds {
				in := ResourceRequest{Kind: kind, Name: "lan-1", Location: tc.location, Range: "10.1.0.0/16", PublicKey: "ssh-ed25519 AAAA", SizeGB: 20, Tags: tags,
					Rules: []FirewallRule{{Protocol: "tcp", Ports: "443"}, {Protocol: "udp", Ports: "27000-27100", Sources: []string{"203.0.113.0/24"}}, {Protocol: "icmp"}}}
				if kind == "volume" {
					in.Server = made.ID
				}
				x, err := p.CreateResource(ctx, in)
				if err != nil || x.ID == "" || x.Kind != kind {
					t.Fatal(kind, x, err)
				}
				if kind == "volume" && (x.Attached != made.ID || !x.InUse) {
					t.Fatalf("the volume is not attached: %+v", x)
				}
			}
			list, err := p.Resources(ctx)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]Resource{}
			for _, x := range list {
				if !x.Protected {
					seen[x.Kind] = x
				}
			}
			snap := seen["snapshot"]
			if snap.Tags[tagOp] != tags[tagOp] || snap.Attached != made.ID || snap.SizeGB <= 0 || snap.Created == nil || snap.Status != "available" {
				t.Fatalf("the snapshot does not name its operation and server: %+v", snap)
			}
			for _, kind := range append([]string{"snapshot"}, tc.kinds...) {
				if seen[kind].ID == "" {
					t.Fatal("not listed:", kind)
				}
				for i := 0; i < 2; i++ {
					// The second finds it gone, which is no error.
					if err := p.DeleteResource(ctx, kind, seen[kind].ID); err != nil {
						t.Fatal("delete", kind, err)
					}
				}
			}
			list, _ = p.Resources(ctx)
			for _, x := range list {
				if !x.Protected {
					t.Fatalf("left behind: %+v", x)
				}
			}
			q, err := p.Quotas(ctx)
			if err != nil || info.Quotas != (len(q) > 0) {
				t.Fatal("quotas:", q, err)
			}
			for i := 0; i < 2; i++ {
				if err := p.Delete(ctx, made.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, found, err := p.Get(ctx, made.ID); found || err != nil {
				t.Fatal("still there:", err)
			}
		})
	}
}

// TestOVHSignIn: the password goes only to the sign-in, the token only to
// OVHcloud's own addresses; a refused token is asked for once more; and a
// region that is not listed is an error, never an empty account.
func TestOVHSignIn(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	p := adapter(t, f, OVH).(*ovh)
	for raw, ok := range map[string]bool{"https://compute.gra11.cloud.ovh.net/v2.1": true, "https://compute.gra11.cloud.ovh.net.evil.example/": false, "http://compute.gra11.cloud.ovh.net/": false,
		"https://u:p@compute.gra11.cloud.ovh.net/": false, "https://evil.example/": false, "https://compute.gra11.cloud.ovh.net:8443/": false} {
		if p.trusted(raw) != ok {
			t.Errorf("%s trusted: %v", raw, !ok)
		}
	}
	if _, err := p.List(ctx, "", ""); err != nil {
		t.Fatal(err)
	}
	if f.ovh.signIns != 1 {
		t.Fatal("signed in", f.ovh.signIns, "times")
	}
	f.mu.Lock()
	f.ovh.expire = true
	f.mu.Unlock()
	if _, err := p.List(ctx, "", ""); err != nil || f.ovh.signIns != 2 {
		t.Fatal("a refused token was not renewed once:", err, f.ovh.signIns)
	}
	for i, b := range f.bodies {
		if strings.Contains(b, testToken) && !strings.HasPrefix(f.calls[i], "POST /ovh/v3/auth/tokens") {
			t.Fatal("the password went to", f.calls[i])
		}
	}
	for _, r := range []string{"EVIL1", "SBG5"} {
		q := newOVH(p.api, Options{Project: p.opts.Project, User: p.opts.User, Regions: []string{r}})
		if _, err := q.List(ctx, "", ""); err == nil {
			t.Fatal("a region that is not listed read as empty:", r)
		}
	}
	bad := newOVH(&api{base: p.base, token: "wrong-password-000000", client: p.client}, p.opts)
	if err := bad.Test(ctx); err == nil || strings.Contains(err.Error(), "wrong-password") {
		t.Fatal("a wrong password:", err)
	}
}

// TestWindowsAndHours: a pool's hours and scheduled capacity keep their
// local time over daylight saving, nights belong to the day they began on,
// and windows repeat without overlapping themselves.
func TestWindowsAndHours(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	night := PoolPolicy{FromHour: 20, ToHour: 4, Days: []int{5, 6}, Timezone: "Europe/Berlin"}
	for s, want := range map[string]bool{"2026-12-04 19:59": false, "2026-12-04 20:00": true, "2026-12-05 03:59": true, "2026-12-05 04:00": false, "2026-12-06 02:00": true, "2026-12-06 21:00": false, "2026-12-04 02:00": false} {
		if night.open(at(s)) != want {
			t.Errorf("%s open: %v", s, !want)
		}
	}
	if !(PoolPolicy{Timezone: "UTC"}).open(at("2026-12-04 02:00")) {
		t.Error("equal hours are not the whole day")
	}
	// Every Friday from 20:00 for six hours, begun in winter.
	w := Window{StartsAt: at("2026-01-02 20:00"), EndsAt: at("2026-01-03 02:00"), Repeats: "weekly", Timezone: "Europe/Berlin"}
	for s, want := range map[string]bool{"2026-01-02 19:59": false, "2026-01-02 20:00": true, "2026-01-03 01:59": true, "2026-01-03 02:00": false, "2026-01-08 21:00": false, "2026-07-03 19:30": false, "2026-07-03 20:30": true, "2026-07-04 01:30": true, "2025-12-26 21:00": false} {
		if w.active(at(s)) != want {
			t.Errorf("weekly %s active: %v", s, !want)
		}
	}
	w.Repeats = "daily"
	if !w.active(at("2026-02-10 23:00")) || w.active(at("2026-02-10 12:00")) || w.active(at("2026-01-02 01:00")) {
		t.Error("daily")
	}
	w.Repeats = "none"
	if w.active(at("2026-01-09 21:00")) || !w.active(at("2026-01-02 22:00")) {
		t.Error("once")
	}
}

// TestBillAmount reads amounts as bills write them.
func TestBillAmount(t *testing.T) {
	for s, want := range map[string]string{"12.34": "12.34", "$1,234.56": "1234.56", "1.234,56 €": "1234.56", "-5,00 EUR": "-5.00", "€ 7": "7.00", "1,234": "1234.00", "0,5": "0.50", "1 234,5": "1234.50", "-$2.50": "-2.50"} {
		v, err := billAmount(s)
		if err != nil || formatMicros(v) != want {
			t.Errorf("%q: %s %v", s, formatMicros(v), err)
		}
	}
	for _, s := range []string{"", "free", "12abc34", "1.2.3,4,5x9"} {
		if v, err := billAmount(s); err == nil {
			t.Errorf("%q read as %s", s, formatMicros(v))
		}
	}
}

// TestBaseline: the hardening follows the agent's install, and lets in SSH
// and what the template does, nothing else; no value can leave its place.
func TestBaseline(t *testing.T) {
	in := MachineInstall{Token: "abcdefghijklmnopqrstuvwxyz012345", Core: "https://core.example.org"}
	b := &Baseline{Rules: []FirewallRule{{Protocol: "tcp", Ports: "443"}, {Protocol: "udp", Ports: "27000-27100", Sources: []string{"203.0.113.0/24"}}, {Protocol: "tcp; reboot", Ports: "1"}}}
	ud, err := userData(in, "web-1", b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ssh_pwauth: false", "ntp:\n  enabled: true", "ufw default deny incoming", "ufw limit 22/tcp", "from 0.0.0.0/0 to any port 443", "from ::/0 to any port 443", "proto udp from 203.0.113.0/24 to any port 27000:27100", `port port="27000-27100" protocol="udp"`} {
		if !strings.Contains(ud, want) {
			t.Errorf("missing %q in:\n%s", want, ud)
		}
	}
	if strings.Contains(ud, "reboot") || strings.Index(ud, "ufw") < strings.Index(ud, in.Core) {
		t.Fatal("a bad rule got in, or the hardening comes before the agent")
	}
	b.Rules = []FirewallRule{{Protocol: "tcp", Ports: "1", Sources: []string{"0.0.0.0/0; reboot"}}}
	if _, err := userData(in, "web-1", b); err == nil {
		t.Fatal("a source that is not a network was accepted")
	}
}
