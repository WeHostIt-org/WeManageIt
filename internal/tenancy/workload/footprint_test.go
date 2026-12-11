package workload

import "testing"

// TestFootprint: what a container create body, an inspection and a Compose
// file reserve, as the per-server caps count it.
func TestFootprint(t *testing.T) {
	f, err := ContainerFootprint([]byte(`{"Image":"a","HostConfig":{"Memory":268435456,"NanoCpus":500000000,"PidsLimit":10}}`))
	if err != nil || f != (Footprint{Containers: 1, Memory: 256 << 20, MilliCPUs: 500}) {
		t.Fatalf("create %+v %v", f, err)
	}
	if f := InspectFootprint([]byte(`{"HostConfig":{"Memory":1048576,"CpuQuota":50000,"CpuPeriod":100000}}`)); f != (Footprint{Containers: 1, Memory: 1 << 20, MilliCPUs: 500}) {
		t.Fatalf("inspect %+v", f)
	}
	if f := InspectFootprint(nil); f != (Footprint{Containers: 1}) {
		t.Fatalf("unreadable inspection %+v", f)
	}
	if _, err := ContainerFootprint([]byte(`{"Image":"a"}`)); err == nil {
		t.Fatal("a body without limits was read")
	}
	def := "services:\n  web:\n    image: a\n    mem_limit: 512m\n    cpus: 0.5\n    pids_limit: 50\n    scale: 3\n" +
		"  db:\n    image: b\n    deploy:\n      replicas: 2\n      resources:\n        limits: {memory: 1g, cpus: \"2\", pids: 10}\n" +
		"  one:\n    image: c\n    mem_limit: 64MiB\n    cpus: 1\n    pids_limit: 5\n"
	f, err = ComposeFootprint(def)
	want := Footprint{Containers: 6, Memory: 3*(512<<20) + 2*(1<<30) + 64<<20, MilliCPUs: 3*500 + 2*2000 + 1000}
	if err != nil || f != want {
		t.Fatalf("compose %+v %v, want %+v", f, err, want)
	}
	if s := ComposeServices(def); len(s) != 3 || s[0] != "web" || s[2] != "one" {
		t.Fatalf("services %v", s)
	}
	for _, bad := range []string{"1x", "-1", "", "1p", "abc", "1e400"} {
		if _, err := ParseMemory(bad); err == nil {
			t.Errorf("memory %q read", bad)
		}
	}
	for in, want := range map[string]int64{"1g": 1 << 30, "1gb": 1 << 30, "512Mi": 512 << 20, "1024": 1024, "1.5k": 1536} {
		if got, err := ParseMemory(in); err != nil || got != want {
			t.Errorf("memory %q = %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"0", "-1", "x", "5000", "NaN", "Inf"} {
		if _, err := ParseCPUs(bad); err == nil {
			t.Errorf("cpus %q read", bad)
		}
	}
	if _, err := ComposeFootprint("services:\n  a:\n    image: a\n    mem_limit: 1m\n    cpus: 1\n    scale: 5000\n"); err == nil {
		t.Fatal("5000 replicas read")
	}
}

// TestComposeNetworks: the networks a Compose file makes Compose create.
func TestComposeNetworks(t *testing.T) {
	def := "services:\n  a:\n    image: a\n  b:\n    image: b\n    networks: [back, front]\n  c:\n    image: c\n    networks: {front: {aliases: [x]}}\n" +
		"  d:\n    image: d\n    network_mode: none\nnetworks:\n  back: {}\n  front: {}\n  unused: {}\n"
	got := ComposeNetworks(def)
	if len(got) != 3 || got[0] != "default" || got[1] != "back" || got[2] != "front" {
		t.Fatalf("networks %v", got)
	}
	if got := ComposeNetworks("services:\n  a:\n    image: a\n    network_mode: none\n"); len(got) != 0 {
		t.Fatalf("no networks %v", got)
	}
}
