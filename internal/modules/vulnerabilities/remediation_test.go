package vulnerabilities

import (
	"strings"
	"testing"
	"time"
)

// TestWorse fails a step only on what got worse since before it: a
// container that was already unhealthy or stopped is not the step's doing.
func TestWorse(t *testing.T) {
	state := func(name string, running bool, health string) ContainerState {
		return ContainerState{Name: name, Running: running, Health: health}
	}
	before := []ContainerState{state("proxy", true, "unhealthy"), state("web", true, "healthy"), state("db", true, ""), state("job", false, ""), state("cache", true, "starting")}
	same := []ContainerState{state("proxy", true, "unhealthy"), state("web", true, "healthy"), state("db", true, ""), state("job", false, ""), state("cache", true, "healthy")}
	if p := worse(before, same); p != "" {
		t.Fatalf("already unhealthy failed the step: %q", p)
	}
	if got := strings.Join(alreadyUnhealthy(before), ", "); got != "proxy (unhealthy), job (not running)" {
		t.Fatalf("already unhealthy %q", got)
	}
	for _, c := range []struct {
		after ContainerState
		at    int
		want  string
	}{
		{state("web", true, "unhealthy"), 1, "web is unhealthy"},
		{state("db", true, "unhealthy"), 2, "db is unhealthy"},
		{state("db", false, ""), 2, "db is not running"},
		{state("cache", true, "starting"), 4, "cache is still starting"},
		{state("cache", true, "unhealthy"), 4, "cache is unhealthy"},
		// Recreated and starting again, but it was unhealthy before.
		{state("proxy", true, "starting"), 0, ""},
		{state("proxy", false, ""), 0, ""},
	} {
		after := append([]ContainerState{}, same...)
		after[c.at] = c.after
		if p := worse(before, after); p != c.want {
			t.Fatalf("%+v: %q, want %q", c.after, p, c.want)
		}
	}
}

func TestWindow(t *testing.T) {
	// Wednesday 2026-10-07 01:00 UTC.
	now := time.Date(2026, 10, 7, 1, 0, 0, 0, time.UTC)
	nightly := Window{Name: "Nightly", Days: []int{3}, Start: "00:30", End: "03:00", Timezone: "UTC"}
	if inside, _ := window([]Window{nightly}, now); !inside {
		t.Fatal("inside the window")
	}
	// Across midnight, starting the day before.
	late := Window{Name: "Late", Days: []int{2}, Start: "23:00", End: "02:00", Timezone: "UTC"}
	if inside, _ := window([]Window{late}, now); !inside {
		t.Fatal("inside a window that started yesterday")
	}
	// The next window, in another timezone.
	toronto := Window{Name: "Toronto", Days: []int{5}, Start: "22:00", End: "23:00", Timezone: "America/Toronto"}
	inside, next := window([]Window{toronto}, now)
	if inside || next == nil || !next.Equal(time.Date(2026, 10, 10, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("next %v %v", inside, next)
	}
	if inside, next = window(nil, now); inside || next != nil {
		t.Fatal("no windows")
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"https://deploy:s3cret@registry.example.org/v2/": "https://[redacted]@registry.example.org/v2/",
		"https://example.org/hook?token=abc123&x=1":      "https://example.org/hook?token=[redacted]&x=1",
		"ghcr.io/team/web:1":                             "ghcr.io/team/web:1",
		"api_key=XYZ password=hunter2":                   "api_key=[redacted] password=[redacted]",
	} {
		if got := redact(in); got != want {
			t.Fatalf("redact(%q) = %q", in, got)
		}
	}
}
