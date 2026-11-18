package agents

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
)

// TestDockerRestrictionOverview (Security 18, follow-up of 2026-11-17):
// agents report whether they run with -docker-restricted, and Core lists
// the Docker servers that run without it and what it would refuse there.
func TestDockerRestrictionOverview(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 3)
	restricted, restrictedKey := enroll(t, mux, token, "locked")
	open, openKey := enroll(t, mux, token, "open")
	old, oldKey := enroll(t, mux, token, "old")
	saved := agentprotocol.Restrictions
	defer func() { agentprotocol.Restrictions = saved }()
	for _, c := range []struct {
		value string
		id    agentprotocol.Identity
		key   []byte
	}{{"docker", restricted, restrictedKey}, {"none", open, openKey}, {"", old, oldKey}} {
		agentprotocol.Restrictions = c.value
		signed(t, mux, c.id, c.key, "lease", map[string]string{"ID": "missing"}, 410)
	}
	request(t, mux, "GET", "/api/agents/docker-restriction", nil, "operator", 403)
	var o RestrictionOverview
	if err := json.Unmarshal(request(t, mux, "GET", "/api/agents/docker-restriction", nil, "admin", 200), &o); err != nil {
		t.Fatal(err)
	}
	if o.Restricted != 1 || o.Unrestricted != 1 || o.Unknown != 1 || len(o.Servers) != 3 {
		t.Fatalf("overview: %+v", o)
	}
	for _, s := range o.Servers {
		want := map[string]string{"locked": "true", "open": "false", "old": "null"}[s.Name]
		got, _ := json.Marshal(s.Restricted)
		if string(got) != want || !s.Online {
			t.Fatalf("%s: restricted %s online %v", s.Name, got, s.Online)
		}
	}
	// The servers' list shows it too.
	var list []map[string]any
	_ = json.Unmarshal(request(t, mux, "GET", "/api/agents", nil, "admin", 200), &list)
	for _, s := range list {
		if s["name"] == "locked" && s["dockerRestricted"] != true {
			t.Fatalf("list: %v", s)
		}
	}

	// Checking a server asks what -docker-restricted would refuse there;
	// the agent's own container is left out.
	own := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, err := m.DB.Exec(context.Background(), `UPDATE agents SET container=$2 WHERE id::text=$1`, open.ID, own); err != nil {
		t.Fatal(err)
	}
	var asked []string
	m.RestrictionFindings = func(_ context.Context, id string) (environments.RestrictionFindings, error) {
		asked = append(asked, id)
		if id == old.ID {
			return environments.RestrictionFindings{}, errors.New("Docker is not running")
		}
		return environments.RestrictionFindings{
			Containers:        []environments.Finding{{ID: own, Name: "wemanageit-agent", Reasons: []string{"bind mounts"}}, {ID: "c2", Name: "traefik", Reasons: []string{"bind mounts"}}},
			Services:          []environments.Finding{},
			Stacks:            []environments.Finding{{ID: "s1", Name: "tools", Reasons: []string{"privileged containers"}}},
			CheckedContainers: 2, CheckedStacks: 1,
		}, nil
	}
	var c RestrictionCheck
	_ = json.Unmarshal(request(t, mux, "GET", "/api/agents/"+open.ID+"/docker-restriction", nil, "admin", 200), &c)
	if c.Findings == nil || len(c.Findings.Containers) != 1 || c.Findings.Containers[0].Name != "traefik" || len(c.Findings.Stacks) != 1 || c.Unchecked != "" {
		t.Fatalf("check: %+v", c)
	}
	c = RestrictionCheck{}
	_ = json.Unmarshal(request(t, mux, "GET", "/api/agents/"+old.ID+"/docker-restriction", nil, "admin", 200), &c)
	if c.Findings != nil || c.Unchecked == "" {
		t.Fatalf("failed check: %+v", c)
	}
	// A restricted server is not checked, nor an offline one.
	c = RestrictionCheck{}
	_ = json.Unmarshal(request(t, mux, "GET", "/api/agents/"+restricted.ID+"/docker-restriction", nil, "admin", 200), &c)
	if c.Findings != nil || c.Unchecked == "" {
		t.Fatalf("restricted server: %+v", c)
	}
	if _, err := m.DB.Exec(context.Background(), `UPDATE agents SET last_seen=now()-interval '1 hour' WHERE id::text=$1`, open.ID); err != nil {
		t.Fatal(err)
	}
	c = RestrictionCheck{}
	_ = json.Unmarshal(request(t, mux, "GET", "/api/agents/"+open.ID+"/docker-restriction", nil, "admin", 200), &c)
	if c.Findings != nil || c.Unchecked != "The server is offline" {
		t.Fatalf("offline server: %+v", c)
	}
	if len(asked) != 2 {
		t.Fatalf("servers asked: %v", asked)
	}
	request(t, mux, "GET", "/api/agents/"+open.ID+"/docker-restriction", nil, "operator", 403)
	request(t, mux, "GET", "/api/agents/00000000-0000-0000-0000-000000000000/docker-restriction", nil, "admin", 404)
	// An agent that stops reporting keeps no stale answer.
	agentprotocol.Restrictions = ""
	signed(t, mux, restricted, restrictedKey, "lease", map[string]string{"ID": "missing"}, 410)
	_ = json.Unmarshal(request(t, mux, "GET", "/api/agents/docker-restriction", nil, "admin", 200), &o)
	if o.Unknown != 2 || o.Restricted != 0 {
		t.Fatalf("after an older agent: %+v", o)
	}
}
