package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/tenancy/workload"
)

// fakeDocker answers inspects and lists for the agent's checks and records
// every request, so a test can show nothing that changes the node ran.
type fakeDocker struct {
	mu       sync.Mutex
	requests []string
}

func (f *fakeDocker) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	f.mu.Unlock()
	answer := func(status int, v any) (*http.Response, error) {
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
	}
	if r.Method != "GET" {
		return answer(500, map[string]string{"message": "the test docker refuses changes"})
	}
	labels := func(tenant string) map[string]string { return map[string]string{workload.Label: tenant} }
	switch r.URL.Path {
	case "/containers/mine/json":
		return answer(200, map[string]any{"Config": map[string]any{"Labels": labels("7")}})
	case "/containers/theirs/json":
		return answer(200, map[string]any{"Config": map[string]any{"Labels": labels("8")}})
	case "/containers/platform/json":
		return answer(200, map[string]any{"Config": map[string]any{"Labels": map[string]string{}}})
	case "/networks/mine":
		return answer(200, map[string]any{"Labels": labels("7")})
	case "/networks/theirs":
		return answer(200, map[string]any{"Labels": labels("8")})
	case "/volumes/t7-data":
		return answer(200, map[string]any{"Labels": labels("7")})
	case "/volumes/t8-data":
		return answer(200, map[string]any{"Labels": labels("8")})
	case "/containers/json":
		return answer(200, []any{
			map[string]any{"Labels": labels("8"), "Ports": []any{map[string]any{"PublicPort": 8080, "Type": "tcp"}}},
			map[string]any{"Labels": map[string]string{}, "Ports": []any{map[string]any{"PublicPort": 9000, "Type": "tcp"}}},
			map[string]any{"Labels": labels("7"), "Ports": []any{map[string]any{"PublicPort": 7000, "Type": "tcp"}}},
		})
	}
	return answer(404, map[string]string{"message": "No such object"})
}

func tenantClient(t *testing.T) (*Client, *fakeDocker) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	c := testClient(t, pub)
	f := &fakeDocker{}
	c.docker = &http.Client{Transport: f}
	return c, f
}

func limitsBody(extra string) []byte {
	return []byte(`{"Image":"nginx","Labels":{"io.wemanageit.tenant":"7"},"HostConfig":{"Memory":1000000,"NanoCpus":1000,"PidsLimit":10,"NetworkMode":"t7-net"` + extra + `}}`)
}

// TestTenantTaskRefused sends, as Core would if it were wrong or
// compromised, tenant tasks the policy forbids. The agent refuses every
// one before anything that changes the node reaches Docker.
func TestTenantTaskRefused(t *testing.T) {
	c, f := tenantClient(t)
	create := "/containers/create?name=t7-web"
	cases := map[string]agentprotocol.Task{
		"privileged":            {Kind: "docker", Method: "POST", Path: create, Body: limitsBody(`,"Privileged":true`)},
		"host network":          {Kind: "docker", Method: "POST", Path: create, Body: []byte(`{"Image":"x","Labels":{"io.wemanageit.tenant":"7"},"HostConfig":{"Memory":1,"NanoCpus":1,"PidsLimit":1,"NetworkMode":"host"}}`)},
		"docker socket":         {Kind: "docker", Method: "POST", Path: create, Body: limitsBody(`,"Binds":["/var/run/docker.sock:/s"]`)},
		"capability":            {Kind: "docker", Method: "POST", Path: create, Body: limitsBody(`,"CapAdd":["SYS_ADMIN"]`)},
		"device":                {Kind: "docker", Method: "POST", Path: create, Body: limitsBody(`,"Devices":[{"PathOnHost":"/dev/kvm"}]`)},
		"no limits":             {Kind: "docker", Method: "POST", Path: create, Body: []byte(`{"Image":"x","Labels":{"io.wemanageit.tenant":"7"},"HostConfig":{"NetworkMode":"t7-net"}}`)},
		"label of another":      {Kind: "docker", Method: "POST", Path: create, Body: []byte(strings.Replace(string(limitsBody("")), `"7"`, `"8"`, 1))},
		"name of another":       {Kind: "docker", Method: "POST", Path: "/containers/create?name=t8-web", Body: limitsBody("")},
		"other tenant network":  {Kind: "docker", Method: "POST", Path: create, Body: []byte(strings.Replace(string(limitsBody("")), "t7-net", "t8-net", 1))},
		"port of another":       {Kind: "docker", Method: "POST", Path: create, Body: limitsBody(`,"PortBindings":{"80/tcp":[{"HostPort":"8080"}]}`)},
		"port of the platform":  {Kind: "docker", Method: "POST", Path: create, Body: limitsBody(`,"PortBindings":{"80/tcp":[{"HostPort":"9000"}]}`)},
		"stop another's":        {Kind: "docker", Method: "POST", Path: "/containers/theirs/stop"},
		"stop the platform's":   {Kind: "docker", Method: "POST", Path: "/containers/platform/stop"},
		"stop a missing one":    {Kind: "docker", Method: "POST", Path: "/containers/missing/stop"},
		"delete another's":      {Kind: "docker", Method: "DELETE", Path: "/containers/theirs?force=1"},
		"logs of another":       {Kind: "docker", Method: "GET", Path: "/containers/theirs/logs?stdout=1"},
		"inspect another's":     {Kind: "docker", Method: "GET", Path: "/containers/theirs/json"},
		"delete their network":  {Kind: "docker", Method: "DELETE", Path: "/networks/theirs"},
		"join their network":    {Kind: "docker", Method: "POST", Path: "/networks/theirs/connect", Body: []byte(`{"Container":"mine"}`)},
		"connect their box":     {Kind: "docker", Method: "POST", Path: "/networks/mine/connect", Body: []byte(`{"Container":"theirs"}`)},
		"delete their volume":   {Kind: "docker", Method: "DELETE", Path: "/volumes/t8-data"},
		"exec":                  {Kind: "docker", Method: "POST", Path: "/containers/mine/exec", Body: []byte(`{"Cmd":["sh"],"Privileged":true}`)},
		"info":                  {Kind: "docker", Method: "GET", Path: "/info"},
		"swarm":                 {Kind: "docker", Method: "POST", Path: "/services/create", Body: []byte(`{}`)},
		"compose unlabelled":    {Kind: "compose", Action: "deploy", Project: "t7-app", Definition: "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n"},
		"compose privileged":    {Kind: "compose", Action: "deploy", Project: "t7-app", Definition: "services:\n  web:\n    image: a\n    privileged: true\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n    labels: {io.wemanageit.tenant: \"7\"}\n"},
		"compose other project": {Kind: "compose", Action: "down", Project: "t8-app", Definition: "services: {}"},
		"compose port taken":    {Kind: "compose", Action: "deploy", Project: "t7-app", Definition: "services:\n  web:\n    image: a\n    ports: [\"8080:80\"]\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n    labels: {io.wemanageit.tenant: \"7\"}\n"},
		"terminal":              {Kind: "terminal"},
		"host file":             {Kind: "host", Action: "read", Path: "etc/shadow"},
		"host script":           {Kind: agentprotocol.HostScriptTask},
		"bundle":                {Kind: "compose-v2", Project: "t7-app"},
		"git stack":             {Kind: "compose-tree-v3", Project: "t7-app"},
		"build":                 {Kind: "build"},
		"backup":                {Kind: "backup"},
		"artifact":              {Kind: "docker", Method: "GET", Path: "/containers/mine/json", Artifact: true, ArtifactSHA256: "00"},
		"malformed tenant":      {Kind: "docker", Method: "GET", Path: "/containers/mine/json", Tenant: "07"},
		"platform as tenant":    {Kind: "docker", Method: "GET", Path: "/containers/mine/json", Tenant: "1"},
	}
	for name, task := range cases {
		if task.Tenant == "" {
			task.Tenant = "7"
		}
		if _, err := c.tenantTask(context.Background(), task); err == nil {
			t.Errorf("%s: the agent accepted a forbidden tenant task", name)
		}
	}
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			t.Fatalf("a change reached Docker while checking: %s", r)
		}
	}
	// The answer for another tenant's object is the answer for a missing one.
	_, theirs := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/theirs/stop", Tenant: "7"})
	_, missing := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/missing/stop", Tenant: "7"})
	if theirs == nil || missing == nil || theirs.Error() != missing.Error() {
		t.Fatalf("another tenant's object answered differently from a missing one: %v / %v", theirs, missing)
	}
}

// TestTenantTaskAllowed: the tenant's own objects pass, list filters are
// forced to the tenant whatever was sent, and platform tasks are not
// touched.
func TestTenantTaskAllowed(t *testing.T) {
	c, _ := tenantClient(t)
	for name, task := range map[string]agentprotocol.Task{
		"stop mine":      {Kind: "docker", Method: "POST", Path: "/containers/mine/stop", Tenant: "7"},
		"logs":           {Kind: "docker", Method: "GET", Path: "/containers/mine/logs?stdout=1", Tenant: "7"},
		"connect":        {Kind: "docker", Method: "POST", Path: "/networks/mine/connect", Body: []byte(`{"Container":"mine"}`), Tenant: "7"},
		"volume":         {Kind: "docker", Method: "DELETE", Path: "/volumes/t7-data", Tenant: "7"},
		"own port again": {Kind: "docker", Method: "POST", Path: "/containers/create?name=t7-web", Body: limitsBody(`,"PortBindings":{"80/tcp":[{"HostPort":"7000"}]}`), Tenant: "7"},
		"pull":           {Kind: "docker", Method: "POST", Path: "/images/create?fromImage=nginx", Tenant: "7"},
	} {
		if _, err := c.tenantTask(context.Background(), task); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	list, err := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json?all=1&filters=%7B%7D", Tenant: "7"})
	if err != nil || !strings.Contains(list.Path, "io.wemanageit.tenant%3D7") {
		t.Fatalf("list filter not forced: %v %s", err, list.Path)
	}
	platform := agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/theirs/stop"}
	if got, err := c.tenantTask(context.Background(), platform); err != nil || got.Path != platform.Path {
		t.Fatalf("a platform task was changed or refused: %v", err)
	}
	// Without a pinned task key the tenant could be stripped in transit:
	// tenant work is refused.
	unsigned := testClient(t, nil)
	unsigned.docker = c.docker
	if _, err := unsigned.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/mine/stop", Tenant: "7"}); err == nil {
		t.Fatal("an agent without a task key accepted tenant work")
	}
}
