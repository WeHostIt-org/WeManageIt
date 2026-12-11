package cloud

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOneDeletePath: outside the providers themselves, a provider's Delete
// is called in one place only, sendDestroy, after mayDestroy and owned.
// Scale-in has no delete of its own.
func TestOneDeletePath(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	var callers []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Delete" && fn.Recv != nil {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "p" {
						callers = append(callers, fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	if len(callers) != 1 || callers[0] != "sendDestroy" {
		t.Fatal("a provider's Delete is called from:", callers)
	}
}

// work is the Workloads hook of a test: every Server is empty and fresh
// unless set otherwise.
type work struct {
	s   *scaler
	set map[string]Workload
	err map[string]error
	// live is what the engine itself answers (fresh reads), when it
	// differs from the cache; fresh counts those reads.
	live  map[string]Workload
	fresh int
}

func (s *scaler) workloads() *work {
	w := &work{s: s, set: map[string]Workload{}, err: map[string]error{}, live: map[string]Workload{}}
	s.m.Workloads = func(_ context.Context, env string, fresh bool) (Workload, error) {
		s.smu.Lock()
		defer s.smu.Unlock()
		if e := w.err[env]; e != nil {
			return Workload{}, e
		}
		if fresh {
			w.fresh++
			if x, ok := w.live[env]; ok {
				return x, nil
			}
		}
		if x, ok := w.set[env]; ok {
			return x, nil
		}
		return Workload{At: s.m.now()}, nil
	}
	return w
}

func (w *work) put(env string, x Workload) {
	w.s.smu.Lock()
	defer w.s.smu.Unlock()
	w.set[env] = x
}

// twoServers makes an Act pool (least 1, most 3) with two enrolled
// servers, the second the newest, with scale-in on.
func (s *scaler) twoServers() (Pool, []member) {
	s.t.Helper()
	conn, _ := s.m.connection(s.ctx, s.conn.ID)
	cin := ConnectionInput{Name: conn.Name, Sync: true, Actions: true, Destroy: true, MaxServers: 10, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "100", Revision: conn.Revision}
	code, body := s.call("admin", "PUT", "/api/cloud/providers/"+s.conn.ID, cin)
	s.decode(code, 200, body, nil)
	in := s.poolInput("game", 3)
	in.MinSize, in.Mode = 2, "act"
	p := s.addPool(in)
	for i := 0; i < 3; i++ {
		s.tick()
		s.tick()
		s.enrolAll(p)
		s.advance(15 * time.Minute)
	}
	p = s.poolNow(p.ID)
	if p.Enrolled != 2 {
		s.t.Fatalf("not two servers: %+v", p)
	}
	// Then the least is lowered and scale-in turned on.
	in = poolToInputGo(p)
	in.MinSize, in.ScaleIn = 1, true
	code, body = s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in)
	s.decode(code, 200, body, &p)
	list, err := s.m.members(s.ctx, s.m.DB, p.ID)
	if err != nil || len(list) != 2 {
		s.t.Fatal(err, list)
	}
	return p, list
}

func (s *scaler) drained(p Pool) []string {
	var out []string
	rows, _ := s.m.DB.Query(s.ctx, `SELECT name FROM cloud_servers WHERE pool_id::text=$1 AND drain_at IS NOT NULL`, p.ID)
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		out = append(out, n)
	}
	rows.Close()
	return out
}

func (s *scaler) deletes() int { return s.fake.callCount("DELETE ") }

// TestScaleInOffByDefault: a pool does not scale in until an administrator
// turns it on, however low the use.
func TestScaleInOffByDefault(t *testing.T) {
	s := newScaler(t, false)
	s.workloads()
	p, _ := s.twoServers()
	in := poolToInputGo(p)
	in.ScaleIn = false
	code, body := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in)
	s.decode(code, 200, body, &p)
	if emptyPoolInput := (PoolInput{}); emptyPoolInput.ScaleIn {
		t.Fatal("scale-in is on by default")
	}
	for i := 0; i < 5; i++ {
		s.load(p, 5)
		s.tick()
	}
	if got := s.poolNow(p.ID); len(s.drained(p)) != 0 || s.deletes() != 0 || !strings.Contains(got.Decision, "scaling in is off") {
		t.Fatalf("scaled in with scale-in off: %+v", got)
	}
	// Turning it on is an administrator's change with a recent sign-in.
	in = poolToInputGo(s.poolNow(p.ID))
	in.ScaleIn = true
	if code, _ := s.call("user", "PUT", "/api/cloud/pools/"+p.ID, in); code != 403 {
		t.Fatal("a person who is not an administrator turned scale-in on:", code)
	}
	s.rights[DestroyRight] = false
	if code, _ := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 403 {
		t.Fatal("an administrator without the Destroy right turned scale-in on:", code)
	}
	s.rights[DestroyRight] = true
	s.stepUp = false
	if code, _ := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 403 {
		t.Fatal("scale-in was turned on without a recent sign-in:", code)
	}
}

// TestScaleIn: on a sustained low signal the newest empty server is
// drained, watched for the drain time, and destroyed through the single
// destroy path; the pool never goes below its least servers.
func TestScaleIn(t *testing.T) {
	s := newScaler(t, false)
	s.workloads()
	p, list := s.twoServers()
	newest := list[0]
	s.advance(time.Hour)
	s.load(p, 5)
	s.tick()
	if d := s.drained(p); len(d) != 1 || d[0] != newest.name {
		t.Fatalf("drained %v, want %s: %+v", d, newest.name, s.poolNow(p.ID))
	}
	s.load(p, 5)
	s.tick()
	if s.deletes() != 0 || !strings.Contains(s.poolNow(p.ID).Decision, "Draining") {
		t.Fatal("removed before the drain time:", s.poolNow(p.ID).Decision)
	}
	s.advance(time.Duration(p.DrainMinutes) * time.Minute)
	s.load(p, 5)
	s.tick()
	var o Operation
	_ = s.m.DB.QueryRow(s.ctx, `SELECT id::text FROM cloud_operations WHERE pool_id=$1 AND kind='destroy'`, p.ID).Scan(&o.ID)
	if o.ID == "" {
		t.Fatalf("no destroy asked: %+v", s.poolNow(p.ID))
	}
	s.tick()
	if got := s.op(o.ID); got.State != "done" || got.Origin != "autoscale" || s.deletes() != 1 || s.fake.callCount("DELETE /hetzner/v1/servers/"+newest.ext) != 1 {
		t.Fatalf("the destroy: %+v deletes %d", got, s.deletes())
	}
	// At its least servers it stays.
	s.sync(s.conn.ID)
	for i := 0; i < 3; i++ {
		s.advance(2 * time.Hour)
		s.load(p, 5)
		s.tick()
	}
	if got := s.poolNow(p.ID); s.deletes() != 1 || got.Size != 1 || !strings.Contains(got.Decision, "least servers") {
		t.Fatalf("went below its least: %+v deletes %d", got, s.deletes())
	}
}

// TestScaleInNever: a server with containers, Docker volumes, provider
// volumes, protection, state that is old or unreadable, or whose provider
// ID was recovered from tags, is never drained; a server that is not the
// pool's by record (tagged by hand, found) is never a member at all.
func TestScaleInNever(t *testing.T) {
	s := newScaler(t, false)
	w := s.workloads()
	p, list := s.twoServers()
	_, installation, _ := s.m.settings(s.ctx)
	// Servers that carry the pool's tag but are not its by record.
	s.fake.add(Hetzner, "game-hand", map[string]string{tagPool: p.ID})
	s.fake.add(Hetzner, "game-copy", map[string]string{tagInstall: installation, tagPool: p.ID})
	s.sync(s.conn.ID)
	if got := s.poolNow(p.ID); got.Size != 2 {
		t.Fatal("tagged servers counted as the pool's:", got.Size)
	}
	set := func(f func(env string)) {
		for _, x := range list {
			f(x.env)
		}
	}
	reset := func() {
		w.s.smu.Lock()
		w.set, w.err = map[string]Workload{}, map[string]error{}
		w.s.smu.Unlock()
		_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET protected=false,provider_protected=false,volumes=0,bound='answer' WHERE pool_id::text=$1`, p.ID)
	}
	cases := []struct {
		name string
		f    func()
	}{
		{"containers", func() { set(func(e string) { w.put(e, Workload{Containers: 1, At: s.m.now()}) }) }},
		{"docker volumes", func() { set(func(e string) { w.put(e, Workload{Volumes: 2, At: s.m.now()}) }) }},
		{"old state", func() { set(func(e string) { w.put(e, Workload{At: s.m.now().Add(-11 * time.Minute)}) }) }},
		{"unreadable", func() {
			set(func(e string) { w.s.smu.Lock(); w.err[e] = errors.New("engine down"); w.s.smu.Unlock() })
		}},
		{"protected", func() {
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET protected=true WHERE pool_id::text=$1`, p.ID)
		}},
		{"provider protected", func() {
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET provider_protected=true WHERE pool_id::text=$1`, p.ID)
		}},
		{"volumes", func() { _, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET volumes=1 WHERE pool_id::text=$1`, p.ID) }},
		{"bound by tag", func() { _, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET bound='tag' WHERE pool_id::text=$1`, p.ID) }},
	}
	for _, tc := range cases {
		reset()
		tc.f()
		s.advance(2 * time.Hour)
		s.load(p, 5)
		s.tick()
		if d := s.drained(p); len(d) != 0 {
			t.Fatalf("%s: drained %v", tc.name, d)
		}
	}
	if s.deletes() != 0 {
		t.Fatal("something was destroyed")
	}
	// Without the hook (an edition with no containers) nothing is removed.
	reset()
	s.m.Workloads = nil
	s.advance(2 * time.Hour)
	s.load(p, 5)
	s.tick()
	if len(s.drained(p)) != 0 {
		t.Fatal("drained without knowing what the server runs")
	}
	// The control: with all of it cleared, the same pool drains.
	s.workloads()
	s.advance(2 * time.Hour)
	s.load(p, 5)
	s.tick()
	if len(s.drained(p)) != 1 {
		t.Fatalf("the control did not drain: %+v", s.poolNow(p.ID))
	}
}

// TestScaleInUndrain: a container that appears on a draining server ends
// the drain; nothing is destroyed.
func TestScaleInUndrain(t *testing.T) {
	s := newScaler(t, false)
	w := s.workloads()
	p, list := s.twoServers()
	s.advance(time.Hour)
	s.load(p, 5)
	s.tick()
	if len(s.drained(p)) != 1 {
		t.Fatal("not drained")
	}
	w.put(list[0].env, Workload{Containers: 3, At: s.m.now()})
	s.advance(time.Minute)
	s.tick()
	if len(s.drained(p)) != 0 || s.events(p, "undrain") != 1 {
		t.Fatalf("the drain did not end: %+v", s.poolNow(p.ID))
	}
	s.advance(time.Hour)
	s.tick()
	if s.deletes() != 0 {
		t.Fatal("a server with containers was destroyed")
	}
}

// TestScaleInRecheck: a removal waiting in Approvals is checked again just
// before the delete: containers that appeared, or scale-in turned off,
// stop it without sending anything.
func TestScaleInRecheck(t *testing.T) {
	for _, change := range []string{"containers", "scale-in off", "pool stopped", "moved"} {
		s := newScaler(t, false)
		w := s.workloads()
		p, _ := s.twoServers()
		// Settings now ask for an approval of every destroy: the pool's
		// removal waits there even in Act.
		st, _, _ := s.m.settings(s.ctx)
		st.ApproveDestroy = true
		code, body := s.call("admin", "PUT", "/api/cloud/settings", st)
		s.decode(code, 200, body, nil)
		s.advance(time.Hour)
		s.load(p, 5)
		s.tick()
		s.advance(time.Duration(p.DrainMinutes) * time.Minute)
		s.load(p, 5)
		s.tick()
		var o Operation
		_ = s.m.DB.QueryRow(s.ctx, `SELECT id::text FROM cloud_operations WHERE pool_id=$1 AND kind='destroy'`, p.ID).Scan(&o.ID)
		if o.ID == "" || s.op(o.ID).State != "approval" {
			t.Fatalf("%s: no removal waiting: %+v", change, s.poolNow(p.ID))
		}
		victim := s.serverOf(s.op(o.ID))
		switch change {
		case "containers":
			w.put(victim.EnvironmentID, Workload{Containers: 1, At: s.m.now()})
		case "scale-in off":
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_pools SET scale_in=false WHERE id::text=$1`, p.ID)
		case "pool stopped":
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_pools SET state='stopped' WHERE id::text=$1`, p.ID)
		case "moved":
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET pool_id=NULL WHERE id::text=$1`, victim.ID)
		}
		s.approve(s.op(o.ID), "approved")
		s.advance(time.Minute)
		s.m.execute(s.ctx)
		if got := s.op(o.ID); got.State != "failed" || s.deletes() != 0 {
			t.Fatalf("%s: the removal ran: %+v", change, got)
		}
	}
}
