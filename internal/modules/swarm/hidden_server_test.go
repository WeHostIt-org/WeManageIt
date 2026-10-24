package swarm

import (
	"strings"
	"testing"
)

// A permission on a Swarm does not reveal its manager servers.
func TestSwarmHidesUnreadableManagers(t *testing.T) {
	reach := func(kind, id string) bool { return kind == "server" && id == "seen" }
	s := Swarm{Managers: []Manager{{EnvironmentID: "hidden", Name: "mgr-01"}, {EnvironmentID: "seen", Name: "mgr-02"}},
		HealthSummary: "Manager server mgr-01 is unreachable now (and 1 more)"}
	hidden := s.hiddenManagers(reach)
	s.hideServers(reach)
	if len(s.Managers) != 1 || s.Managers[0].Name != "mgr-02" || strings.Contains(s.HealthSummary, "mgr-01") {
		t.Fatalf("swarm %+v", s)
	}
	h := Health{Via: "mgr-01", Summary: "mgr-01 down", Problems: []string{"Manager server mgr-01 is down", "Node x is down"},
		Managers: []ManagerHealth{{EnvironmentID: "hidden", Name: "mgr-01"}, {EnvironmentID: "seen", Name: "mgr-02"}}}
	h.hideServers(hidden)
	if len(h.Managers) != 1 || h.Via != hiddenWord || strings.Contains(h.Summary+strings.Join(h.Problems, ""), "mgr-01") || h.Problems[1] != "Node x is down" {
		t.Fatalf("health %+v", h)
	}
	all := func(string, string) bool { return true }
	s = Swarm{Managers: []Manager{{EnvironmentID: "hidden", Name: "mgr-01"}}}
	if s.hideServers(all); len(s.Managers) != 1 {
		t.Fatal("unrestricted swarm changed")
	}
}
