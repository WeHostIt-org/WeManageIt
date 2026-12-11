package cloud

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestFindings lists billed servers that may not be needed, and changes
// nothing: no request but reads reaches the provider.
func TestFindings(t *testing.T) {
	c := newChanges(t, false)
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_providers SET max_servers=10`); err != nil {
		t.Fatal(err)
	}
	busy, quiet, failed, stopped := c.managed("fd-busy"), c.managed("fd-quiet"), c.managed("fd-failed"), c.managed("fd-off")
	c.fakeOf(stopped).Status = "off"
	c.fake.add(Hetzner, "found-x", nil)
	off := c.fake.add(Hetzner, "found-off", nil)
	c.fake.get(Hetzner, off).Status = "off"
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_servers SET state='enrol_failed' WHERE id::text=$1`, failed.ID); err != nil {
		t.Fatal(err)
	}
	envs := map[string]string{}
	for _, s := range []Server{busy, quiet} {
		c.fakeOf(s).Status = "running"
		id := platform.ID()
		envs[s.Name] = id
		if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, id, s.Name); err != nil {
			t.Fatal(err)
		}
	}
	c.sync(c.conn.ID)
	for name, id := range envs {
		if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_servers SET environment_id=$2::uuid,status='running' WHERE name=$1`, name, id); err != nil {
			t.Fatal(err)
		}
	}
	now := c.m.now()
	c.m.Samples = func(_ context.Context, servers []string, _ time.Time) (map[string][]Sample, error) {
		out := map[string][]Sample{}
		for h := 0; h < 24; h++ {
			at := now.Add(-time.Duration(h) * time.Hour)
			out[envs["fd-quiet"]] = append(out[envs["fd-quiet"]], Sample{At: at, CPU: 2, Memory: 30})
			out[envs["fd-busy"]] = append(out[envs["fd-busy"]], Sample{At: at, CPU: 2 + float64(h%3)*20, Memory: 30})
		}
		return out, nil
	}
	before := len(c.fake.calls)
	code, body := c.call("admin", "GET", "/api/cloud/findings", nil)
	var got Findings
	c.decode(code, 200, body, &got)
	kinds := map[string]string{}
	for _, f := range got.Findings {
		kinds[f.Name] = f.Kind
	}
	want := map[string]string{"fd-quiet": "idle", "fd-failed": "not_enrolled", "found-x": "unmanaged", "found-off": "unmanaged", "fd-off": "stopped"}
	for name, kind := range want {
		if kinds[name] != kind {
			t.Errorf("%s: %q, want %q (%v)", name, kinds[name], kind, kinds)
		}
	}
	if _, ok := kinds["fd-busy"]; ok {
		t.Error("a used server is listed:", kinds["fd-busy"])
	}
	if got.Monthly["EUR"] == "" {
		t.Error("no total:", got.Monthly)
	}
	c.fake.mu.Lock()
	calls := c.fake.calls[before:]
	c.fake.mu.Unlock()
	if len(calls) != 0 {
		t.Fatal("reading findings called the provider:", calls)
	}
	// A holder of View Cloud sees only the servers linked to Servers they
	// can read.
	c.rights[ReadRight] = true
	code, body = c.call("user", "GET", "/api/cloud/findings", nil)
	c.decode(code, 200, body, &got)
	if !got.Restricted || len(got.Findings) != 0 {
		t.Fatal("not filtered:", got.Findings)
	}
}

func TestIdle(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	flat := func(hours int, cpu float64) []Sample {
		var out []Sample
		for h := 0; h <= hours; h++ {
			out = append(out, Sample{At: now.Add(-time.Duration(h) * time.Hour), CPU: cpu})
		}
		return out
	}
	if idle(flat(24, 1), now) == "" {
		t.Fatal("a quiet day is not idle")
	}
	if idle(flat(6, 1), now) != "" {
		t.Fatal("six hours is too little to judge")
	}
	if idle(flat(24, 8), now) != "" {
		t.Fatal("8% average is not idle")
	}
	spike := append(flat(24, 1), Sample{At: now.Add(-time.Minute), CPU: 50})
	if idle(spike, now) != "" {
		t.Fatal("a spike is not idle")
	}
	if idle(flat(24, 1), now.Add(3*time.Hour)) != "" {
		t.Fatal("old readings are not enough")
	}
}
