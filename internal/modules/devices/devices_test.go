package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// TestJudge is the policy matrix: compliant only on evidence, a violation
// only on evidence, and otherwise unknown.
func TestJudge(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	fresh, old := now.Add(-time.Hour), now.AddDate(0, 0, -10)
	zero, two := 0, 2
	inv := func(change func(*agentprotocol.DeviceInventoryReport)) *agentprotocol.DeviceInventoryReport {
		x := &agentprotocol.DeviceInventoryReport{Packages: []agentprotocol.DevicePackage{{Name: "openssl", Version: "3.0.2-0ubuntu1.10"}, {Name: "telnetd", Version: "0.17-41"}},
			Security: agentprotocol.DeviceSecurity{DiskEncryption: "on", SecureBoot: "off"}}
		if change != nil {
			change(x)
		}
		return x
	}
	software := func(required, forbidden string) Spec {
		s := Spec{}
		add := func(list *[]Software, v string) {
			if v != "" {
				name, version, _ := strings.Cut(v, " ")
				*list = append(*list, Software{Name: name, Version: version})
			}
		}
		add(&s.Required, required)
		add(&s.Forbidden, forbidden)
		return s
	}
	run := func(status string) facts {
		return facts{device: "d", script: Script{Name: "Fix", Version: 3, Runs: map[string]ScriptRun{"d": {Status: status}}}}
	}
	for _, x := range []struct {
		name, kind string
		spec       Spec
		facts      facts
		want       string
	}{
		{"installed", "software", software("openssl", ""), facts{inventory: inv(nil), inventoryAt: &fresh}, compliant},
		{"new enough", "software", software("openssl 3.0.2-0ubuntu1.9", ""), facts{inventory: inv(nil), inventoryAt: &fresh}, compliant},
		{"too old", "software", software("openssl 3.0.2-0ubuntu1.11", ""), facts{inventory: inv(nil), inventoryAt: &fresh}, violation},
		{"missing", "software", software("fail2ban", ""), facts{inventory: inv(nil), inventoryAt: &fresh}, violation},
		{"forbidden", "software", software("", "telnet*"), facts{inventory: inv(nil), inventoryAt: &fresh}, violation},
		{"forbidden below", "software", software("", "openssl 3.0.2"), facts{inventory: inv(nil), inventoryAt: &fresh}, compliant},
		{"no report", "software", software("openssl", ""), facts{}, unknown},
		{"old report", "software", software("openssl", ""), facts{inventory: inv(nil), inventoryAt: &old}, unknown},
		{"withheld", "software", software("", "telnetd"), facts{inventory: inv(func(x *agentprotocol.DeviceInventoryReport) { x.Withheld = []string{"packages"} }), inventoryAt: &fresh}, unknown},
		{"cut short", "software", software("", "nmap"), facts{inventory: inv(func(x *agentprotocol.DeviceInventoryReport) { x.Truncated = true }), inventoryAt: &fresh}, unknown},
		{"encrypted", "security", Spec{DiskEncryption: true}, facts{inventory: inv(nil), inventoryAt: &fresh}, compliant},
		{"partly encrypted", "security", Spec{DiskEncryption: true}, facts{inventory: inv(func(x *agentprotocol.DeviceInventoryReport) { x.Security.DiskEncryption = "partial" }), inventoryAt: &fresh}, violation},
		{"cannot tell", "security", Spec{DiskEncryption: true}, facts{inventory: inv(func(x *agentprotocol.DeviceInventoryReport) { x.Security.DiskEncryption = "unknown" }), inventoryAt: &fresh}, unknown},
		{"secure boot off", "security", Spec{SecureBoot: true}, facts{inventory: inv(nil), inventoryAt: &fresh}, violation},
		{"no updates", "security", Spec{SecurityUpdates: true}, facts{security: &zero, checkedAt: &fresh}, compliant},
		{"updates", "security", Spec{SecurityUpdates: true}, facts{security: &two, checkedAt: &fresh}, violation},
		{"unchecked", "security", Spec{SecurityUpdates: true}, facts{}, unknown},
		{"checked long ago", "security", Spec{SecurityUpdates: true}, facts{security: &zero, checkedAt: &old}, unknown},
		{"restart", "security", Spec{Restarted: true}, facts{restart: true}, violation},
		{"restart unknown", "security", Spec{Restarted: true}, facts{}, unknown},
		{"violation beats unknown", "security", Spec{Restarted: true, SecurityUpdates: true}, facts{restart: true}, violation},
		{"baseline", "baseline", Spec{}, facts{drift: &Drift{At: fresh}}, compliant},
		{"drifted", "baseline", Spec{}, facts{drift: &Drift{Open: 1, At: fresh}}, violation},
		{"no baseline", "baseline", Spec{}, facts{}, unknown},
		{"never compared", "baseline", Spec{}, facts{drift: &Drift{}}, unknown},
		{"ran", "script", Spec{}, run("succeeded"), compliant},
		{"script failed", "script", Spec{}, run("failed"), violation},
		{"offline", "script", Spec{}, run("offline"), unknown},
		{"not run", "script", Spec{}, facts{device: "other", script: Script{Name: "Fix"}}, unknown},
		{"personal baseline", "baseline", Spec{}, facts{ownership: "personal", drift: &Drift{At: fresh}}, notApplicable},
		{"personal", "script", Spec{}, facts{device: "d", ownership: "personal"}, notApplicable},
	} {
		if got, found := judge(x.kind, x.spec, x.facts, now); got != x.want || got != compliant && len(found) == 0 {
			t.Errorf("%s: %s %+v, not %s", x.name, got, found, x.want)
		}
	}
}

func TestVersions(t *testing.T) {
	order := []string{"1.0~rc1", "1.0-1", "1.0-1ubuntu2", "1.0-1ubuntu10", "1.0a", "1.0.1", "1.9", "1.10", "1:0.1"}
	for i := range order {
		for j := range order {
			got := newer(order[i], order[j])
			if i < j && got >= 0 || i == j && got != 0 || i > j && got <= 0 {
				t.Errorf("%s against %s: %d", order[i], order[j], got)
			}
		}
	}
}

// TestVersionWithoutRevision: "1.0" as a wish is met by any build of 1.0.
func TestVersionWithoutRevision(t *testing.T) {
	if newer("1.0-1ubuntu2", "1.0") != 0 || newer("1.0.1-1", "1.0") <= 0 || newer("0.9-9", "1.0") >= 0 {
		t.Error("a version without a revision")
	}
}

// TestPatchOrder: groups go one after another, a group has to prove the
// updates first, failures stop the run, and nobody waits for a device that
// is away once its group is proved.
func TestPatchOrder(t *testing.T) {
	o := PatchOptions{GroupIDs: []string{"a", "b", "c"}, AtOnce: 2, StopAfter: 2}
	build := func(s string) []PatchTarget {
		out := []PatchTarget{}
		for i, f := range strings.Fields(s) {
			stage, status, _ := strings.Cut(f, ":")
			out = append(out, PatchTarget{DeviceID: fmt.Sprint(i), Stage: int(stage[0] - '0'), Status: status})
		}
		return out
	}
	for _, x := range []struct {
		name, targets string
		away, shut    string
		late          bool
		start, status string
	}{
		{name: "the first group, two at once", targets: "0:pending 0:pending 0:pending 1:pending", start: "0 1"},
		{name: "one runs", targets: "0:running 0:pending 0:pending 1:pending", start: "1"},
		{name: "the group is not done", targets: "0:running 0:succeeded 1:pending", start: ""},
		{name: "the next group", targets: "0:succeeded 0:succeeded 1:pending 2:pending", start: "2"},
		{name: "one failure does not stop it", targets: "0:succeeded 0:failed 1:pending", start: "2"},
		{name: "a group that only failed holds the rest", targets: "0:failed 1:pending", start: ""},
		{name: "too many failures", targets: "0:failed 0:failed 1:pending", status: "stopped"},
		{name: "away, but proved", targets: "0:succeeded 0:pending 1:pending", away: "1", start: "2"},
		{name: "away, not proved", targets: "0:pending 1:pending", away: "0", start: ""},
		{name: "outside the window", targets: "0:pending 1:pending", shut: "0", start: ""},
		{name: "an empty group is passed over", targets: "0:skipped 1:pending", start: "1"},
		{name: "done", targets: "0:succeeded 1:skipped", status: "succeeded"},
		{name: "done with a failure", targets: "0:succeeded 1:failed", status: "failed"},
		{name: "late", targets: "0:succeeded 1:pending", late: true, status: "succeeded"},
		{name: "late, nothing done", targets: "0:pending", late: true, status: "expired"},
		{name: "late, one still runs", targets: "0:running 0:pending", late: true},
	} {
		start, status, _ := next(o, build(x.targets), x.late, func(p PatchTarget) bool { return !strings.Contains(x.shut, p.DeviceID) || x.shut == "" }, func(p PatchTarget) bool { return x.away == "" || !strings.Contains(x.away, p.DeviceID) })
		if strings.Join(start, " ") != x.start || status != x.status {
			t.Errorf("%s: start %v, status %q", x.name, start, status)
		}
	}
}

// TestTidy bounds what a device says about itself.
func TestTidy(t *testing.T) {
	now := time.Now().UTC()
	inv := agentprotocol.DeviceInventoryReport{CollectedAt: now.AddDate(10, 0, 0), System: agentprotocol.DeviceSystem{Name: "a\u202eb\x1b[2J" + strings.Repeat("x", 5000)}, Hardware: agentprotocol.DeviceHardware{Form: "<script>"},
		Security: agentprotocol.DeviceSecurity{DiskEncryption: "sure"}, Packages: make([]agentprotocol.DevicePackage, agentprotocol.MaxDevicePackages+1)}
	tidy(&inv, now)
	if inv.CollectedAt != now || strings.ContainsAny(inv.System.Name, "\u202e\x1b") || len(inv.System.Name) > agentprotocol.MaxDeviceText || inv.Hardware.Form != "" || inv.Security.DiskEncryption != "unknown" || len(inv.Packages) != agentprotocol.MaxDevicePackages || !inv.Truncated || inv.Sessions == nil {
		t.Errorf("%.300s", fmt.Sprintf("%+v", inv.System))
	}
	if warranty("", "2026-05-01", 30) != "unknown" || warranty("2026-04-30", "2026-05-01", 30) != "ended" || warranty("2026-05-31", "2026-05-01", 30) != "ending" || warranty("2026-06-01", "2026-05-01", 30) != "covered" {
		t.Error("warranty")
	}
}

const (
	ana   = "00000000-0000-4000-8000-00000000000a"
	bo    = "00000000-0000-4000-8000-00000000000b"
	one   = "00000000-0000-4000-8000-000000000001"
	two   = "00000000-0000-4000-8000-000000000002"
	three = "00000000-0000-4000-8000-000000000003"
	alpha = "00000000-0000-4000-8000-0000000000a1"
	beta  = "00000000-0000-4000-8000-0000000000a2"
)

type fixture struct {
	*testing.T
	ctx  context.Context
	m    *Module
	mux  *http.ServeMux
	user platform.User
	// reach is what somebody who is not an administrator reaches.
	reach  map[string]string
	mu     sync.Mutex
	now    time.Time
	online map[string]bool
	asked  []string
	reply  func(device, command string, args any) (any, error)
	patch  func(device string) (PatchStarted, error)
	state  map[string]string
	opened []approvals.Request
	closed []string
	keys   []InstallAsk
}

// setup builds the module on a schema with the columns it reads of others.
func setup(t *testing.T) *fixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "devices_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));
CREATE TABLE agents(id uuid PRIMARY KEY REFERENCES environments(id),approved boolean NOT NULL DEFAULT true,revoked boolean NOT NULL DEFAULT false,last_seen timestamptz NOT NULL DEFAULT now(),mode text NOT NULL DEFAULT 'sync',checkin_seconds integer NOT NULL DEFAULT 60,profile text NOT NULL DEFAULT 'server',options text[] NOT NULL DEFAULT '{os-updates}');
CREATE TABLE agent_keys(id uuid PRIMARY KEY,server_name text NOT NULL,profile text NOT NULL DEFAULT 'server',revoked boolean NOT NULL DEFAULT false,uses integer NOT NULL DEFAULT 0,expires_at timestamptz NOT NULL DEFAULT now()+interval '1 day');
CREATE TABLE fleet_groups(id uuid PRIMARY KEY,name text NOT NULL);
CREATE TABLE host_update_checks(environment_id uuid PRIMARY KEY,result jsonb NOT NULL,checked_at timestamptz NOT NULL);
CREATE TABLE host_management(environment_id uuid PRIMARY KEY,enabled boolean NOT NULL);
CREATE TABLE procedures(id uuid PRIMARY KEY);
CREATE TABLE iam_groups(id uuid PRIMARY KEY,name text NOT NULL);
CREATE TABLE resource_metadata(kind text NOT NULL,id text NOT NULL,links jsonb NOT NULL DEFAULT '[]');
CREATE TABLE inventory_assets(id uuid PRIMARY KEY,key text NOT NULL,tenant_id bigint NOT NULL DEFAULT 0);
CREATE TABLE inventory_attributes(asset_id uuid PRIMARY KEY,owner_user uuid,owner_group uuid,lifecycle text,asset_tag text,supplier text,cost_centre text,purchase_date date,cost numeric,currency text,warranty_end date,support_end date,end_of_life date);
INSERT INTO users(id,username,password_hash,role) VALUES('`+ana+`','ana','x','admin'),('`+bo+`','bo','x','operator');
INSERT INTO environments(id,name,endpoint) VALUES('`+one+`','one',''),('`+two+`','two',''),('`+three+`','three','');
INSERT INTO agents(id,profile) VALUES('`+one+`','workstation'),('`+two+`','server'),('`+three+`','server');
INSERT INTO host_management VALUES('`+one+`',true),('`+two+`',true),('`+three+`',true);
INSERT INTO fleet_groups VALUES('`+alpha+`','Alpha'),('`+beta+`','Beta')`); err != nil {
		t.Fatal(err)
	}
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixture{T: t, ctx: ctx, m: m, mux: http.NewServeMux(), now: time.Now().UTC().Truncate(time.Second), user: platform.User{ID: ana, Username: "ana", Role: "admin"},
		reach: map[string]string{}, online: map[string]bool{one: true, two: true, three: true}, state: map[string]string{}}
	m.Clock = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	m.Online = func(_ context.Context, id string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.online[id] }
	m.Groups = func(context.Context) ([]Group, error) {
		return []Group{{ID: alpha, Name: "Alpha", Devices: []string{one, two}}, {ID: beta, Name: "Beta", Devices: []string{three}}}, nil
	}
	m.Ask = func(_ context.Context, device, command string, args, out any) error {
		f.mu.Lock()
		f.asked = append(f.asked, command)
		reply := f.reply
		f.mu.Unlock()
		if reply == nil {
			return errors.New("no answer")
		}
		v, err := reply(device, command, args)
		if err == nil && out != nil {
			b, _ := json.Marshal(v)
			err = json.Unmarshal(b, out)
		}
		return err
	}
	m.May = func(_ context.Context, u platform.User, device string) bool {
		return u.Role == "admin" || f.reach[device] == "write"
	}
	m.Install = func(ctx context.Context, _ platform.User, in InstallAsk) (InstallCommand, error) {
		f.keys = append(f.keys, in)
		id := platform.ID()
		_, err := db.Exec(ctx, `INSERT INTO agent_keys(id,server_name,profile) VALUES($1,$2,$3)`, id, in.Name, in.Profile)
		return InstallCommand{KeyID: id, Command: "install", ExpiresAt: f.now.Add(time.Hour)}, err
	}
	m.Patch = func(_ context.Context, _ platform.User, device string, _ PatchAsk) (PatchStarted, error) {
		return f.patch(device)
	}
	m.PatchState = func(_ context.Context, run string) (string, string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.state[run], "", nil
	}
	m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		f.opened = append(f.opened, q)
		return approvals.Approval{ID: "approval"}, nil
	}
	m.Close = func(_ context.Context, session, reason string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.closed = append(f.closed, session)
	}
	m.Register(f.mux)
	return f
}

func (f *fixture) as(ctx context.Context) context.Context {
	ctx = platform.WithReacher(ctx, func(_ *http.Request, level string) platform.Reach {
		return func(kind, id string) bool {
			return kind == "server" && (f.reach[id] == level || f.reach[id] == "write")
		}
	})
	return platform.WithUser(ctx, f.user)
}

func (f *fixture) call(method, path string, body any, want int, out any) string {
	f.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(f.as(r.Context()))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != want {
		f.Fatalf("%s %s: %d, not %d: %s", method, path, w.Code, want, w.Body)
	}
	if out != nil {
		reflect.ValueOf(out).Elem().SetZero()
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.Fatal(err)
		}
	}
	return w.Body.String()
}

func (f *fixture) audited(action string) (n int) {
	f.Helper()
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil {
		f.Fatal(err)
	}
	return n
}

func (f *fixture) until(what string, done func() bool) {
	f.Helper()
	for end := time.Now().Add(2 * time.Minute); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			f.Fatal("never: " + what)
		}
	}
}

func report(profile string) func(device, command string, args any) (any, error) {
	return func(_, command string, _ any) (any, error) {
		if command == agentprotocol.DeviceCapabilitiesRead {
			return agentprotocol.DeviceCapabilities{Schema: 1, OSFamily: "linux", Profile: profile, Commands: []agentprotocol.DeviceCapability{{Command: agentprotocol.DeviceAssistStart, Version: 1, Enabled: true}}}, nil
		}
		return agentprotocol.DeviceInventoryReport{Schema: 1, OSFamily: "linux", Profile: profile, System: agentprotocol.DeviceSystem{Name: "Debian 13"}, Security: agentprotocol.DeviceSecurity{DiskEncryption: "off"},
			Packages: []agentprotocol.DevicePackage{{Name: "vim", Version: "9"}}, Sessions: []agentprotocol.DeviceSession{{User: "sam", Kind: "graphical"}}, Services: []agentprotocol.DeviceService{{Name: "ssh.service"}},
			Interfaces: []agentprotocol.DeviceInterface{{Name: "eth0", Addresses: []string{"192.0.2.4/24"}}}}, nil
	}
}

// TestInventoryAndPrivacy: a device that is away is read when it comes back,
// a personal one keeps its people, addresses and services to itself, and
// only people who manage a device see who is signed in.
func TestInventoryAndPrivacy(t *testing.T) {
	f := setup(t)
	f.online[one] = false
	var d Detail
	f.call("POST", "/api/devices/"+one+"/refresh", nil, 200, &d)
	if !d.Wanted || d.Inventory != nil || len(f.asked) != 0 {
		t.Fatalf("away: %+v, asked %v", d.Device, f.asked)
	}
	f.reply, f.online[one], f.online[two], f.online[three] = report("workstation"), true, false, false
	if err := f.m.catchUp(f.ctx); err != nil {
		t.Fatal(err)
	}
	// The device is read before its inventory, which may arrive in between: the
	// device is up to date once it is no longer waited for.
	f.until("the inventory arrives", func() bool {
		f.call("GET", "/api/devices/"+one, nil, 200, &d)
		return d.Inventory != nil && !d.Wanted
	})
	if d.Updates != nil || d.Wanted || d.System != "Debian 13" || d.DiskEncryption != "off" || len(d.Inventory.Sessions) != 1 || d.Capabilities == nil {
		t.Fatalf("%+v", d)
	}
	f.user = platform.User{ID: bo, Username: "bo", Role: "operator"}
	f.reach[one] = "read"
	f.call("GET", "/api/devices/"+one, nil, 200, &d)
	if len(d.Inventory.Sessions) != 0 || len(d.Assists) != 0 || d.CanManage {
		t.Fatalf("somebody who only looks sees who is signed in: %+v", d.Inventory.Sessions)
	}
	f.call("PUT", "/api/devices/"+one, DeviceInput{Ownership: "personal"}, 403, nil)
	f.call("GET", "/api/devices/"+two, nil, 404, nil)
	f.call("POST", "/api/devices/"+two+"/refresh", nil, 404, nil)
	var list []Device
	if f.call("GET", "/api/devices", nil, 200, &list); len(list) != 1 || list[0].ID != one || len(list[0].Groups) != 1 {
		t.Fatalf("%+v", list)
	}

	f.reach[one] = "write"
	f.call("PUT", "/api/devices/"+one, DeviceInput{Ownership: "personal", UserID: bo, Version: d.Version}, 200, &d)
	if len(d.Inventory.Sessions)+len(d.Inventory.Services)+len(d.Inventory.Interfaces) != 0 || !slices.Contains(d.Inventory.Withheld, "sessions") || d.User != "bo" {
		t.Fatalf("a personal device: %+v", d.Inventory)
	}
	f.call("POST", "/api/devices/"+one+"/refresh", nil, 200, &d)
	if len(d.Inventory.Sessions)+len(d.Inventory.Services)+len(d.Inventory.Interfaces) != 0 || len(d.Inventory.Packages) != 1 {
		t.Fatalf("read again: %+v", d.Inventory)
	}
	f.call("PUT", "/api/devices/"+one, DeviceInput{Ownership: "company", Version: d.Version}, 403, nil)
	f.call("PUT", "/api/devices/"+one, DeviceInput{Ownership: "personal", Version: d.Version - 1}, 409, nil)
}

// TestCodes: self-service is off until allowed, and then only adds a
// person's own workstation without anything that runs on it.
func TestCodes(t *testing.T) {
	f := setup(t)
	f.user = platform.User{ID: bo, Username: "bo", Role: "operator"}
	ask := CodeInput{Name: "Laptop", Profile: "server", UserID: ana, Scripts: true, Terminal: true, Tags: []string{"prod"}}
	f.call("POST", "/api/devices/codes", ask, 403, nil)
	f.call("PUT", "/api/devices/settings", SettingsInput{}, 403, nil)
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE device_settings SET self_service=true`); err != nil {
		t.Fatal(err)
	}
	var cmd InstallCommand
	f.call("POST", "/api/devices/codes", ask, 201, &cmd)
	if k := f.keys[0]; k.Profile != "workstation" || k.Scripts || k.Terminal || len(k.Tags) != 0 || !slices.Equal(k.Shares, agentprotocol.DefaultShares) {
		t.Fatalf("a self-service code turns on %+v", k)
	}
	tx, err := f.m.DB.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	if err := f.m.Enrolled(f.ctx, tx, three, cmd.KeyID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := f.m.DB.QueryRow(f.ctx, `SELECT user_id::text FROM devices WHERE environment_id=$1`, three).Scan(&owner); err != nil || owner != bo {
		t.Fatal("the device belongs to", owner, err)
	}
	for range mostCodes - 1 {
		f.call("POST", "/api/devices/codes", CodeInput{Name: "Laptop"}, 201, nil)
	}
	f.call("POST", "/api/devices/codes", CodeInput{Name: "Laptop"}, 409, nil)
	f.user = platform.User{ID: ana, Username: "ana", Role: "admin"}
	f.call("POST", "/api/devices/codes", CodeInput{Name: "Server", Profile: "server", Scripts: true}, 201, &cmd)
	f.call("POST", "/api/devices/codes", CodeInput{Name: "Theirs", Ownership: "personal", Scripts: true, Terminal: true}, 201, nil)
	if k := f.keys[len(f.keys)-1]; k.Scripts || k.Terminal {
		t.Fatalf("a personal device's code turns on %+v", k)
	}
	f.call("POST", "/api/devices/codes", CodeInput{Name: "x", Shares: []string{"files"}}, 400, nil)
	f.user = platform.User{ID: bo, Username: "bo", Role: "operator"}
	var codes []Code
	if f.call("GET", "/api/devices/codes", nil, 200, &codes); len(codes) != mostCodes {
		t.Fatalf("bo sees %d codes", len(codes))
	}
	f.call("DELETE", "/api/devices/codes/"+cmd.KeyID, nil, 404, nil)
	f.call("DELETE", "/api/devices/codes/"+codes[0].ID, nil, 200, nil)
}

// TestPolicies: a policy covers its groups, says how each device stands, and
// changes nothing.
func TestPolicies(t *testing.T) {
	f := setup(t)
	f.reply = report("server")
	f.call("POST", "/api/devices/"+one+"/refresh", nil, 200, nil)
	asked := len(f.asked)
	var p PolicyDetail
	f.call("POST", "/api/devices/policies", PolicyInput{Name: "Base", Kind: "security", GroupIDs: []string{alpha}, Spec: Spec{DiskEncryption: true}, Enabled: true}, 200, &p)
	if len(p.Results) != 2 || p.Counts["violation"] != 1 || p.Counts["unknown"] != 1 || len(f.asked) != asked {
		t.Fatalf("%+v", p)
	}
	f.call("POST", "/api/devices/policies", PolicyInput{Name: "Bad", Kind: "software", GroupIDs: []string{alpha}, Spec: Spec{Required: []Software{{Name: "$(id)"}}}}, 400, nil)
	f.call("POST", "/api/devices/policies/"+p.ID+"/run", PolicyRunInput{}, 400, nil)
	in := PolicyInput{Name: "Base", Kind: "security", GroupIDs: []string{beta}, Spec: Spec{DiskEncryption: true}, Enabled: true, Version: p.Version}
	f.call("PUT", "/api/devices/policies/"+p.ID, in, 200, &p)
	if len(p.Results) != 1 || p.Results[0].DeviceID != three {
		t.Fatalf("after moving it to another group: %+v", p.Results)
	}
	f.call("PUT", "/api/devices/policies/"+p.ID, in, 409, nil)
	f.user = platform.User{ID: bo, Username: "bo", Role: "operator"}
	f.reach[one] = "write"
	// It says nothing of devices bo may not see, not even that it exists.
	f.call("GET", "/api/devices/policies/"+p.ID, nil, 404, nil)
	f.call("DELETE", "/api/devices/policies/"+p.ID, nil, 403, nil)
}

// TestPatchRun: a run starts only as it was reviewed and approved, groups go
// in order, and a personal device is never touched.
func TestPatchRun(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	started := []string{}
	f.patch = func(device string) (PatchStarted, error) {
		mu.Lock()
		defer mu.Unlock()
		started = append(started, device)
		return PatchStarted{Run: device, Packages: 3}, nil
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(started) }
	o := PatchOptions{GroupIDs: []string{alpha, beta}, SecurityOnly: true}
	var p PatchPreview
	f.call("POST", "/api/devices/patch-runs/preview", o, 200, &p)
	if len(p.Targets) != 3 || !p.Approval || p.Targets[0].Updates != nil {
		t.Fatalf("%+v", p)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO devices(environment_id,ownership) VALUES($1,'personal')`, two); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/api/devices/patch-runs", PatchRunInput{Name: "May", Options: o, Digest: p.Digest}, 409, nil)
	f.call("POST", "/api/devices/patch-runs/preview", o, 200, &p)
	var run PatchRunDetail
	f.call("POST", "/api/devices/patch-runs", PatchRunInput{Name: "May", Options: o, Digest: p.Digest}, 200, &run)
	if run.Status != "approval" || len(f.opened) != 1 || !f.opened[0].DisallowSelf || run.Counts["skipped"] != 1 {
		t.Fatalf("%+v %+v", run.PatchRun, f.opened)
	}
	step := func() {
		t.Helper()
		if err := f.m.advance(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	step()
	if count() != 0 {
		t.Fatal("it started without an approval")
	}
	f.call("POST", "/api/devices/patch-runs", PatchRunInput{Name: "Again", Options: o, Digest: p.Digest}, 409, nil)
	f.m.ApprovalResolved(f.ctx, approvals.Approval{RunID: run.ID, State: "approved"})
	step()
	f.until("the first group starts", func() bool {
		f.call("GET", "/api/devices/patch-runs/"+run.ID, nil, 200, &run)
		return run.Counts["running"] == 1
	})
	step()
	if count() != 1 || started[0] != one {
		t.Fatalf("started %v", started)
	}
	f.mu.Lock()
	f.state[one] = "succeeded"
	f.mu.Unlock()
	// The second group has a window that is shut.
	next := f.now.Add(48 * time.Hour)
	f.call("PUT", "/api/devices/groups/"+beta, GroupInput{Windows: []maintenance.Window{{Name: "Night", Days: []int{int(next.Weekday())}, Start: "00:00", End: "01:00", Timezone: "UTC"}}}, 200, nil)
	step()
	step()
	if count() != 1 {
		t.Fatal("it did not wait for the window")
	}
	var g GroupView
	f.call("PUT", "/api/devices/groups/"+beta, GroupInput{Windows: []maintenance.Window{}, Version: 1}, 200, &g)
	step()
	f.until("the second group starts", func() bool {
		f.call("GET", "/api/devices/patch-runs/"+run.ID, nil, 200, &run)
		return run.Counts["running"] == 1
	})
	f.mu.Lock()
	f.state[three] = "succeeded"
	f.mu.Unlock()
	step()
	f.call("GET", "/api/devices/patch-runs/"+run.ID, nil, 200, &run)
	if run.Status != "succeeded" || slices.Contains(started, two) || count() != 2 {
		t.Fatalf("%+v, started %v", run.PatchRun, started)
	}
	f.call("POST", "/api/devices/patch-runs/"+run.ID+"/stop", nil, 409, nil)
	f.user = platform.User{ID: bo, Username: "bo", Role: "operator"}
	f.call("GET", "/api/devices/patch-runs", nil, 403, nil)
}

// TestPatchBecomesPersonal: a device that became somebody's own after the
// review is left alone.
func TestPatchBecomesPersonal(t *testing.T) {
	f := setup(t)
	f.patch = func(device string) (PatchStarted, error) {
		t.Error("updated", device)
		return PatchStarted{}, nil
	}
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE device_settings SET approve_patches=false`); err != nil {
		t.Fatal(err)
	}
	o := PatchOptions{GroupIDs: []string{beta}}
	var p PatchPreview
	var run PatchRunDetail
	f.call("POST", "/api/devices/patch-runs/preview", o, 200, &p)
	f.call("POST", "/api/devices/patch-runs", PatchRunInput{Name: "May", Options: o, Digest: p.Digest}, 200, &run)
	told := []string{}
	f.m.Personal = func(_ context.Context, device string) error { told = append(told, device); return nil }
	f.call("PUT", "/api/devices/"+three, DeviceInput{Ownership: "personal"}, 200, nil)
	f.call("PUT", "/api/devices/"+three, DeviceInput{Ownership: "personal", Location: "Home", Version: 1}, 200, nil)
	if len(told) != 1 || told[0] != three {
		t.Fatalf("the other modules were told %v", told)
	}
	f.call("GET", "/api/devices/patch-runs/"+run.ID, nil, 200, &run)
	if run.Counts["skipped"] != 1 {
		t.Fatalf("it still waits to be patched: %+v", run.Counts)
	}
	if err := f.m.advance(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.until("it is left out", func() bool {
		f.call("GET", "/api/devices/patch-runs/"+run.ID, nil, 200, &run)
		return run.Counts["skipped"] == 1
	})
}

// TestAssist: only whoever asked opens the screen, only while the person at
// the device agrees, and never when it is turned off.
func TestAssist(t *testing.T) {
	f := setup(t)
	f.reply = report("workstation")
	f.call("POST", "/api/devices/"+one+"/refresh", nil, 200, nil)
	ask := AssistInput{Reason: "Printer"}
	f.call("POST", "/api/devices/"+one+"/assist", ask, 409, nil)
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE device_settings SET assist=true`); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/api/devices/"+one+"/assist", AssistInput{}, 400, nil)
	f.call("POST", "/api/devices/"+one+"/assist", AssistInput{Reason: "x", Control: true}, 400, nil)
	inventory := f.reply
	var answered agentprotocol.DeviceAssist
	yes := make(chan bool)
	f.mu.Lock()
	f.reply = func(device, command string, args any) (any, error) {
		switch command {
		case agentprotocol.DeviceAssistStart:
			if !<-yes {
				return nil, &Refused{State: agentprotocol.DeviceRefused, Code: "declined", Message: "The person at the computer declined"}
			}
			answered = args.(agentprotocol.DeviceAssist)
			return agentprotocol.DeviceAssistState{ID: answered.ID, Active: true, User: "sam", Port: 5901, Password: "hunter22"}, nil
		case agentprotocol.DeviceAssistRead:
			return agentprotocol.DeviceAssistState{ID: answered.ID, Active: true}, nil
		case agentprotocol.DeviceAssistStop:
			return nil, nil
		}
		return inventory(device, command, args)
	}
	f.mu.Unlock()
	var a Assist
	state := func(id, want string) {
		t.Helper()
		f.until(want, func() bool { f.call("GET", "/api/devices/assist/"+id, nil, 200, &a); return a.Status == want })
	}
	admin, operator := f.user, platform.User{ID: bo, Username: "bo", Role: "operator"}

	f.call("POST", "/api/devices/"+one+"/assist", ask, 202, &a)
	f.call("POST", "/api/devices/"+one+"/assist", ask, 409, nil)
	yes <- false
	state(a.ID, "declined")
	if a.Connection != "" {
		t.Fatal("a declined session opens")
	}

	f.call("POST", "/api/devices/"+one+"/assist", ask, 202, &a)
	if _, err := f.m.View(f.ctx, admin, ConnectionPrefix+a.ID); !Missing(err) {
		t.Fatal("opened before the answer:", err)
	}
	yes <- true
	state(a.ID, "active")
	v, err := f.m.View(f.ctx, admin, a.Connection)
	if err != nil || v.Port != 5901 || v.Password != "hunter22" || v.Control || v.DeviceID != one {
		t.Fatalf("%+v %v", v, err)
	}
	if body := f.call("GET", "/api/devices/"+one, nil, 200, nil); strings.Contains(body, "hunter22") {
		t.Fatal("the password is in the answer")
	}
	var clear int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM device_assist s,audit x WHERE s.secret LIKE '%hunter22%' OR x::text LIKE '%hunter22%'`).Scan(&clear); err != nil || clear != 0 {
		t.Fatal("the password is stored readable:", clear, err)
	}
	f.reach[one] = "write"
	if _, err := f.m.View(f.ctx, operator, a.Connection); !Missing(err) {
		t.Fatal("somebody else opened it:", err)
	}
	f.user = operator
	if f.call("GET", "/api/devices/assist/"+a.ID, nil, 200, &a); a.Connection != "" {
		t.Fatal("somebody else is offered the screen")
	}
	f.call("POST", "/api/devices/assist/"+a.ID+"/end", nil, 403, nil)
	f.user = admin
	// Its time is up.
	f.mu.Lock()
	f.now = f.now.Add(31 * time.Minute)
	f.mu.Unlock()
	if _, err := f.m.View(f.ctx, admin, ConnectionPrefix+a.ID); !Missing(err) {
		t.Fatal("open after its time:", err)
	}
	if err := f.m.expireAssists(f.ctx); err != nil {
		t.Fatal(err)
	}
	state(a.ID, "ended")
	f.until("the viewer closes", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return slices.Contains(f.closed, a.ID) })

	// Turning assistance off ends what is open.
	f.call("POST", "/api/devices/"+one+"/assist", ask, 202, &a)
	yes <- true
	state(a.ID, "active")
	var s Settings
	f.call("GET", "/api/devices/settings", nil, 200, &s)
	in := SettingsInput{CodeHours: s.CodeHours, InventoryHours: s.InventoryHours, AssistRecording: s.AssistRecording, AssistMinutes: s.AssistMinutes, ConsentSeconds: s.ConsentSeconds, ApprovePatches: true, WarrantyDays: s.WarrantyDays, Version: s.Version}
	f.call("PUT", "/api/devices/settings", in, 200, nil)
	state(a.ID, "ended")
	if f.audited("device.assist.request") != 3 || f.audited("device.assist.answer") != 3 {
		t.Fatal("the audit log misses a question or an answer")
	}
}

// TestAssets reads what Inventory records, for the devices one may see.
func TestAssets(t *testing.T) {
	f := setup(t)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO inventory_assets(id,key) VALUES($1,'server:'||$2);`, alpha, one); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO inventory_attributes(asset_id,owner_user,lifecycle,cost_centre,warranty_end) VALUES($1,$2,'in-use','4711',$3)`, alpha, bo, f.now.AddDate(0, 0, 20)); err != nil {
		t.Fatal(err)
	}
	var out Assets
	f.call("GET", "/api/devices/assets", nil, 200, &out)
	i := slices.IndexFunc(out.Items, func(a Asset) bool { return a.DeviceID == one })
	if len(out.Items) != 3 || out.Items[i].Owner != "bo" || out.Items[i].CostCentre != "4711" || out.Items[i].Warranty != "ending" {
		t.Fatalf("%+v", out)
	}
	f.user, f.reach[two] = platform.User{ID: bo, Username: "bo", Role: "operator"}, "read"
	if f.call("GET", "/api/devices/assets", nil, 200, &out); len(out.Items) != 1 || out.Items[0].DeviceID != two {
		t.Fatalf("bo sees %+v", out.Items)
	}
}
