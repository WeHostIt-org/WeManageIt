package changes

import (
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const (
	idA = "11111111-1111-4111-8111-111111111111"
	idB = "22222222-2222-4222-8222-222222222222"
)

// TestRelatedRanking: nearer on the map and nearer in time both count, a
// change to the object itself outranks an equally recent neighbour, and a
// very recent neighbour outranks an old change to the object.
func TestRelatedRanking(t *testing.T) {
	const lookback = 2 * time.Hour
	type c struct {
		name     string
		distance int
		before   time.Duration
		state    string
	}
	for _, x := range []struct {
		name string
		in   []c
		want string
	}{
		{"distance first", []c{{"far", 3, 5 * time.Minute, ""}, {"self", 0, 5 * time.Minute, ""}, {"next", 1, 5 * time.Minute, ""}, {"two", 2, 5 * time.Minute, ""}}, "self next two far"},
		{"time second", []c{{"early", 0, 100 * time.Minute, ""}, {"late", 0, 3 * time.Minute, ""}, {"middle", 0, 30 * time.Minute, ""}}, "late middle early"},
		{"a recent neighbour over an old change", []c{{"old self", 0, 110 * time.Minute, ""}, {"new next", 1, 2 * time.Minute, ""}}, "new next old self"},
		{"a neighbour never over an equal change", []c{{"next", 1, 10 * time.Minute, ""}, {"self", 0, 40 * time.Minute, ""}}, "self next"},
		{"failed before equal", []c{{"fine", 1, 10 * time.Minute, "succeeded"}, {"failed", 1, 10 * time.Minute, "failed"}}, "failed fine"},
		{"everything last among near", []c{{"core", -1, 10 * time.Minute, ""}, {"two", 2, 10 * time.Minute, ""}}, "two core"},
	} {
		slices.SortStableFunc(x.in, func(a, b c) int {
			if d := score(b.distance, b.before, lookback, b.state) - score(a.distance, a.before, lookback, a.state); d > 0 {
				return 1
			} else if d < 0 {
				return -1
			}
			return 0
		})
		var got []string
		for _, y := range x.in {
			got = append(got, y.name)
		}
		if s := strings.Join(got, " "); s != x.want {
			t.Errorf("%s: %s, want %s", x.name, s, x.want)
		}
	}
	for _, x := range []struct {
		distance int
		before   time.Duration
		want     string
	}{{0, 0, "On this object, at the same time"}, {0, time.Minute, "On this object, 1 minute before"}, {1, 12 * time.Minute, "1 step away on the service map, 12 minutes before"},
		{3, 5 * time.Minute, "3 steps away on the service map, 5 minutes before"}, {-1, 5 * time.Minute, "Applies to everything, 5 minutes before"}} {
		if got := why(x.distance, x.before); got != x.want {
			t.Errorf("why(%d, %s) = %q", x.distance, x.before, got)
		} else if strings.Contains(strings.ToLower(got), "cause") {
			t.Errorf("%q names a cause", got)
		}
	}
	// A Stack's deploy is about the Stack, not about everything on its Server.
	c2 := Change{Objects: []Object{{Kind: "stack", ID: idA}, {Kind: "server", ID: idB}}}
	if p := places(c2); len(p) != 1 || p[0].Kind != "stack" {
		t.Errorf("places %+v", p)
	}
}

func TestTimelineWords(t *testing.T) {
	for _, x := range []struct{ action, class, area, sentence string }{
		{"compose.deploy", Deploys, AreaDeployments, "Compose deployed"},
		{"container.restart", "", AreaRestarts, "Container restarted"},
		{"compose.stop", Deploys, AreaRestarts, "Compose stopped"},
		{"flow.run", Automation, AreaAutomation, "Flow run"},
		{"backup.restore", Restores, AreaBackups, "Backup restored"},
		{"updates.apply", Updates, AreaUpgrades, "Updates applied"},
		{"firewall.rule.create", "", AreaFirewall, "Firewall rule created"},
		{"secret.rotate", "", AreaSecrets, "Secret rotated"},
		{"secret.settings", "", AreaSecrets, "Secret settings changed"},
		{"cloud.instance.create", "", AreaCloud, "Cloud instance created"},
		{"user.create", "", AreaAccess, "User created"},
		{"uptime.settings", "", AreaSettings, "Uptime settings changed"},
		{"notify.route.save", "", AreaMonitoring, "Notify route saved"},
		{"something.new", "", AreaOther, "Something new"},
	} {
		if got := areaOf(x.action, x.class); got != x.area || !slices.Contains(Areas, got) {
			t.Errorf("areaOf(%s) = %s, want %s", x.action, got, x.area)
		}
		if got := sentence(x.action); got != x.sentence {
			t.Errorf("sentence(%s) = %q, want %q", x.action, got, x.sentence)
		}
	}
	for _, area := range pluginkit.ChangeAreas {
		if !slices.Contains(Areas, area) {
			t.Errorf("plugins may report changes in %s, which the timeline does not know", area)
		}
	}
	for _, x := range []struct{ action, resource, want string }{
		{"stack.save", idA, "stack:" + idA},
		{"environment.save", idA, "server:" + idA},
		{"uptime.monitor.save", "uptime-monitor:" + idA, "uptime-monitor:" + idA},
		{"container.restart", "container:" + idA + "/web", "container:" + idA + "/web"},
		{"container.remove", "container web", ""},
		{"container.x", "container:web", ""},
		{"firewall.rule.save", "server:not-an-id", ""},
		{"secret.save", "secret:" + idA, ""},
		{"user.create", idA, ""},
	} {
		got := ""
		if o, ok := auditObject(x.action, x.resource); ok {
			got = o.key()
		}
		if got != x.want {
			t.Errorf("auditObject(%s, %s) = %q, want %q", x.action, x.resource, got, x.want)
		}
	}
}

// TestTimelineReader: a person reads a change when they may read all of
// what it touched, or made it; what only the audit trail's readers see
// stays hidden from others, and an unnamed change does too.
func TestTimelineReader(t *testing.T) {
	stack, server := Object{Kind: "stack", ID: idA}, Object{Kind: "server", ID: idB}
	rd := &reader{user: platform.User{ID: "me"}, known: map[string]bool{}, reach: func(kind, id string) bool { return kind == "stack" && id == idA }, asset: func(id string) bool { return id == "a" }}
	for _, x := range []struct {
		name string
		c    record
		want bool
	}{
		{"what they may read", record{Change: Change{Objects: []Object{stack}}}, true},
		{"part of what it touched", record{Change: Change{Objects: []Object{stack, server}}}, false},
		{"another's server", record{Change: Change{Objects: []Object{server}}}, false},
		{"their own", record{Change: Change{Objects: []Object{server}}, actorID: "me"}, true},
		{"nothing named", record{}, false},
		{"staff only", record{Change: Change{Objects: []Object{stack}}, staff: true}, false},
		{"their asset", record{asset: "a"}, true},
		{"another asset", record{asset: "b"}, false},
		{"a container on a server they may not read", record{Change: Change{Objects: []Object{{Kind: "container", ID: idB + "/web"}}}}, false},
		{"a kind nobody can hold", record{Change: Change{Objects: []Object{{Kind: "secret", ID: idA}}}}, false},
	} {
		if got := rd.reads(x.c); got != x.want {
			t.Errorf("%s: %v", x.name, got)
		}
	}
	if trail := (&reader{trail: true, known: map[string]bool{}}); !trail.reads(record{staff: true}) || !trail.reads(record{}) {
		t.Error("the audit trail's readers miss changes")
	}
}
