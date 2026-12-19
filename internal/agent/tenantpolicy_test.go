package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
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
	// networks, when set, replaces the network list.
	networks []any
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
	box := func(id, name string, l map[string]string) (*http.Response, error) {
		return answer(200, map[string]any{"Id": id, "Name": name, "Config": map[string]any{"Labels": l}})
	}
	switch r.URL.Path {
	case "/containers/mine/json", "/containers/" + idMine + "/json":
		return box(idMine, "/t7-mine", labels("7"))
	case "/containers/theirs/json":
		return box(idTheirs, "/t8-theirs", labels("8"))
	case "/containers/platform/json":
		return box(idOther, "/platform", map[string]string{})
	case "/containers/gift/json":
		// Labelled for tenant 7 (an image or a mount said so) but named by
		// Core for tenant 8.
		return box(idOther, "/t8-gift", labels("7"))
	case "/containers/squat/json":
		// Named like tenant 7's by the platform, without the label.
		return box(idOther, "/t7-squat", map[string]string{})
	case "/containers/short/json":
		// An ID prefix Docker resolved, answered without a full ID.
		return box("abc", "/t7-short", labels("7"))
	case "/networks":
		if f.networks != nil {
			return answer(200, f.networks)
		}
		return answer(200, []any{
			map[string]any{"Id": idNet, "Name": "t7-net", "Driver": "bridge", "Labels": labels("7"), "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "172.30.7.0/24"}}}},
			map[string]any{"Id": idOther, "Name": "t8-net", "Labels": labels("8"), "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "fd12:3456::/64"}}}},
			// Labelled for tenant 7 but not named by Core for it: not a
			// tenant network, so the fence does not treat it as one.
			map[string]any{"Id": idTheirs, "Name": "platform-net", "Driver": "bridge", "Labels": labels("7"), "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "10.9.0.0/16"}}}},
			// The platform's own network, unlabelled, in a public range.
			map[string]any{"Id": idMine, "Name": "web", "Driver": "bridge", "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "203.0.113.0/24"}}}},
		})
	case "/networks/mine":
		return answer(200, map[string]any{"Id": idNet, "Name": "t7-net", "Labels": labels("7")})
	case "/networks/theirs":
		return answer(200, map[string]any{"Id": idOther, "Name": "t8-net", "Labels": labels("8")})
	case "/volumes/t7-data":
		return answer(200, map[string]any{"Name": "t7-data", "Labels": labels("7")})
	case "/volumes/t8-data":
		return answer(200, map[string]any{"Name": "t8-data", "Labels": labels("8")})
	case "/images/nginx/json":
		return answer(200, map[string]any{"Id": "sha256:" + idOther, "Config": map[string]any{"Labels": map[string]string{"maintainer": "x"}}})
	case "/images/evil/json":
		return answer(200, map[string]any{"Id": "sha256:" + idOther, "Config": map[string]any{"Labels": map[string]string{"io.wemanageit.shared-bindings": `{"T":"PLATFORM_TOKEN"}`}}})
	case "/images/claims/json":
		return answer(200, map[string]any{"Id": "sha256:" + idOther, "Config": map[string]any{"Labels": map[string]string{"com.docker.compose.project": "t8-app"}}})
	case "/containers/json":
		if f := r.URL.Query().Get("filters"); strings.Contains(f, "com.docker.compose.project=") {
			switch {
			case strings.Contains(f, "=t7-app\""):
				return answer(200, []any{map[string]any{"Names": []string{"/t7-app-web-1"}, "Labels": labels("7")}})
			case strings.Contains(f, "=t7-squat\""):
				// A project the platform named like the tenant's.
				return answer(200, []any{map[string]any{"Names": []string{"/t7-squat-web-1"}, "Labels": map[string]string{}}})
			}
			return answer(200, []any{})
		}
		return answer(200, []any{
			map[string]any{"Labels": labels("8"), "Ports": []any{map[string]any{"PublicPort": 8080, "Type": "tcp"}}},
			map[string]any{"Labels": map[string]string{}, "Ports": []any{map[string]any{"PublicPort": 9000, "Type": "tcp"}}},
			map[string]any{"Labels": labels("7"), "Ports": []any{map[string]any{"PublicPort": 7000, "Type": "tcp"}}},
		})
	}
	return answer(404, map[string]string{"message": "No such object"})
}

var (
	idMine   = strings.Repeat("a", 64)
	idTheirs = strings.Repeat("b", 64)
	idNet    = strings.Repeat("c", 64)
	idOther  = strings.Repeat("d", 64)
)

func mustPrepare(t *testing.T, def string) string {
	out, err := workload.PrepareCompose(7, def)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tenantClient(t *testing.T) (*Client, *fakeDocker) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	c := testClient(t, pub)
	f := &fakeDocker{}
	c.docker = &http.Client{Transport: f}
	c.config.HostRoot = t.TempDir()
	c.fenceLoad = func(context.Context, string) error { return nil }
	c.fenceFlush = func(context.Context, []netip.Prefix) {}
	c.netnsCheck = func() (bool, bool) { return true, true }
	return c, f
}

func limitsBody(extra string) []byte {
	return []byte(`{"Image":"nginx","Labels":{"io.wemanageit.tenant":"7"},"HostConfig":{"Memory":1000000,"NanoCpus":1000,"PidsLimit":10,"NetworkMode":"t7-net","CapDrop":["NET_RAW"],"LogConfig":{"Type":"json-file","Config":{"max-size":"10m"}}` + extra + `}}`)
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
		"platform's project":    {Kind: "compose", Action: "down", Project: "t7-squat", Definition: mustPrepare(t, "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n")},
		"label without name":    {Kind: "docker", Method: "POST", Path: "/containers/gift/stop"},
		"name without label":    {Kind: "docker", Method: "POST", Path: "/containers/squat/stop"},
		"no full id":            {Kind: "docker", Method: "POST", Path: "/containers/short/stop"},
		"image reserved label":  {Kind: "docker", Method: "POST", Path: create, Body: []byte(strings.Replace(string(limitsBody("")), `"nginx"`, `"evil"`, 1))},
		"image compose label":   {Kind: "docker", Method: "POST", Path: create, Body: []byte(strings.Replace(string(limitsBody("")), `"nginx"`, `"claims"`, 1))},
		"image not on server":   {Kind: "docker", Method: "POST", Path: create, Body: []byte(strings.Replace(string(limitsBody("")), `"nginx"`, `"missing"`, 1))},
		"pull":                  {Kind: "docker", Method: "POST", Path: "/images/create?fromImage=nginx"},
		"internal pull":         {Kind: "docker", Method: "POST", Path: "/images/create?fromImage=10.0.0.5:5000/app"},
		"image path trick":      {Kind: "docker", Method: "POST", Path: create, Body: []byte(strings.Replace(string(limitsBody("")), `"nginx"`, `"a/../../containers/mine"`, 1))},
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
	} {
		if _, err := c.tenantTask(context.Background(), task); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A Compose file with what the policy allows passes the agent's second
	// reading of it too.
	def, err := workload.PrepareCompose(7, "services:\n  web:\n    image: nginx\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n"+
		"    ports: [\"8081:80\"]\n    volumes: [data:/d, /anon]\n    tmpfs: [/run]\n    security_opt: [no-new-privileges]\n    cap_drop: [ALL]\n    networks: [back]\n"+
		"  off:\n    image: nginx\n    network_mode: none\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 9\n"+
		"volumes:\n  data: {}\nnetworks:\n  back: {internal: true}\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "compose", Action: "deploy", Project: "t7-app", Definition: def, Tenant: "7"}); err != nil {
		t.Fatalf("allowed Compose file refused by the agent: %v", err)
	}
	// What runs names the objects checked by their full IDs, and the image
	// checked by its ID.
	stop, err := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/v1.45/containers/mine/stop?t=5", Tenant: "7"})
	if err != nil || stop.Path != "/v1.45/containers/"+idMine+"/stop?t=5" {
		t.Fatalf("stop not pinned to the container checked: %v %s", err, stop.Path)
	}
	connect, err := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/networks/mine/connect", Body: []byte(`{"Container":"mine"}`), Tenant: "7"})
	if err != nil || connect.Path != "/networks/"+idNet+"/connect" || !strings.Contains(string(connect.Body), idMine) {
		t.Fatalf("connect not pinned: %v %s %s", err, connect.Path, connect.Body)
	}
	created, err := c.tenantTask(context.Background(), agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/create?name=t7-web", Body: limitsBody(""), Tenant: "7"})
	if err != nil || !strings.Contains(string(created.Body), `"Image":"sha256:`+idOther+`"`) {
		t.Fatalf("create not pinned to the image checked: %v %s", err, created.Body)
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

// TestTenantSlots: tenant tasks of all tenants together run at most
// tenantConcurrent at once, in slots of their own, so a tenant's long
// Compose runs never hold the operation slots the platform's work needs;
// the next tenant task is refused until one ends.
func TestTenantSlots(t *testing.T) {
	c := &Client{tenantSlots: make(chan struct{}, tenantConcurrent)}
	var releases []func()
	for i := 0; i < tenantConcurrent; i++ {
		release, ok := c.tenantSlot()
		if !ok {
			t.Fatalf("tenant slot %d refused", i+1)
		}
		releases = append(releases, release)
	}
	if _, ok := c.tenantSlot(); ok {
		t.Fatal("a tenant task ran beyond the tenant slots")
	}
	releases[0]()
	if _, ok := c.tenantSlot(); !ok {
		t.Fatal("a freed tenant slot was not reused")
	}
}

// TestTenantFence: the fence lists each tenant network's subnet and bridge
// (and only networks Core named for a tenant), drops forged sources from a
// tenant bridge, drops traffic from tenant networks to metadata,
// link-local and private ranges, other tenant networks, every Docker
// network and the node, accepts only replies as established, and lets DNS
// and IPv6 neighbour discovery through. A tenant task is refused when the
// fence cannot be loaded, without the host root, and when the agent is not
// in the host's network namespace (nft would fence its own namespace).
func TestTenantFence(t *testing.T) {
	c, _ := tenantClient(t)
	if err := os.MkdirAll(filepath.Join(c.config.HostRoot, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.config.HostRoot, "etc", "resolv.conf"), []byte("nameserver 10.0.0.2\nnameserver 127.0.0.53\nnameserver 1.2.3.4; nameserver x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var script string
	var flushed [][]netip.Prefix
	c.fenceLoad = func(_ context.Context, s string) error { script = s; return nil }
	c.fenceFlush = func(_ context.Context, p []netip.Prefix) { flushed = append(flushed, p) }
	ok := agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/mine/json", Tenant: "7"}
	if _, err := c.tenantTask(context.Background(), ok); err != nil {
		t.Fatal(err)
	}
	bridge := `"br-` + idNet[:12] + `"`
	for _, want := range []string{
		"elements = { 172.30.7.0/24 }", "elements = { fd12:3456::/64 }", "elements = { " + bridge + `, "br-` + idOther[:12] + `" }`,
		"elements = { 10.9.0.0/16, 172.30.7.0/24, 203.0.113.0/24 }",
		"169.254.0.0/16", "168.63.129.16/32", "100.64.0.0/10", "fe80::/10", "10.0.0.0/8", "fc00::/7",
		"ct state established,related ct direction reply accept",
		"iifname " + bridge + " ip saddr != { 172.30.7.0/24 } drop", "iifname " + bridge + " meta nfproto ipv6 drop",
		"ip saddr 172.30.7.0/24 ip daddr 172.30.7.0/24 accept", "ip daddr { 10.0.0.2 } meta l4proto { tcp, udp } th dport 53 accept",
		"iifname @tenantif ip daddr { 10.0.0.0/8", "ip saddr @tenant4 ip daddr @tenant4 drop", "ip saddr @tenant4 ip daddr @docker4 drop",
		"iifname @tenantif ip6 daddr @docker6 drop",
		"iifname @tenantif icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit } ip6 hoplimit 255 accept",
		"hook input", "ip saddr @tenant4 drop", "iifname @tenantif drop\n", "delete table inet wmi_tenants",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("fence lacks %q:\n%s", want, script)
		}
	}
	for _, not := range []string{"ct state established,related accept", "127.0.0.53", "1.2.3.4;", "10.9.0.0/16 ip daddr", "203.0.113.0/24 }\n  }\n  set tenantif"} {
		if strings.Contains(script, not) {
			t.Fatalf("fence has %q:\n%s", not, script)
		}
	}
	// The established accept is the first rule of each chain, but only for
	// replies; the forged-source drops come before any accept by subnet.
	if strings.Index(script, "ip saddr != { 172.30.7.0/24 } drop") > strings.Index(script, "ip saddr 172.30.7.0/24 ip daddr 172.30.7.0/24 accept") {
		t.Fatalf("forged sources are dropped after the subnet accept:\n%s", script)
	}
	// Tracked connections of each tenant subnet are forgotten once.
	if len(flushed) != 1 || len(flushed[0]) != 2 {
		t.Fatalf("tenant subnets not flushed once: %v", flushed)
	}
	if _, err := c.tenantTask(context.Background(), ok); err != nil || len(flushed) != 1 {
		t.Fatalf("subnets flushed again: %v %v", err, flushed)
	}
	if got := conntrackArgs(netip.MustParsePrefix("172.30.7.0/24")); strings.Join(got, " ") != "conntrack -D -f ipv4 -s 172.30.7.0 --mask-src 255.255.255.0" {
		t.Fatalf("conntrack command: %v", got)
	}
	if got := conntrackArgs(netip.MustParsePrefix("fd12:3456::/64")); strings.Join(got, " ") != "conntrack -D -f ipv6 -s fd12:3456:: --mask-src ffff:ffff:ffff:ffff::" {
		t.Fatalf("conntrack command: %v", got)
	}
	if c.tenancyPolicy() != strconv.Itoa(workload.Version) {
		t.Fatal("a fencing agent does not report the tenant policy")
	}
	c.fenceLoad = func(context.Context, string) error { return errors.New("nft: not found") }
	if _, err := c.tenantTask(context.Background(), ok); err == nil || !strings.Contains(err.Error(), "fence") {
		t.Fatalf("ran without a fence: %v", err)
	}
	// In another network namespace (or when that cannot be told) the agent
	// neither loads the fence nor reports the policy.
	c.fenceLoad = func(context.Context, string) error { t.Fatal("fence loaded outside the host's namespace"); return nil }
	for _, ns := range [][2]bool{{false, true}, {false, false}, {true, false}} {
		c.netnsCheck = func() (bool, bool) { return ns[0], ns[1] }
		if _, err := c.tenantTask(context.Background(), ok); err == nil || !strings.Contains(err.Error(), "network namespace") {
			t.Fatalf("ran outside the host's network namespace (%v): %v", ns, err)
		}
		if c.tenancyPolicy() != "" {
			t.Fatalf("reported the tenant policy outside the host's network namespace (%v)", ns)
		}
	}
	c.config.HostRoot = ""
	if _, err := c.tenantTask(context.Background(), ok); err == nil || !strings.Contains(err.Error(), "host-root") {
		t.Fatalf("ran without the host root: %v", err)
	}
	if c.tenancyPolicy() != "" {
		t.Fatal("reported the tenant policy without the host root")
	}
}

// TestTenantFenceBridge: a tenant network whose bridge cannot be told
// fails the fence closed.
func TestTenantFenceBridge(t *testing.T) {
	for _, opts := range []map[string]string{{"com.docker.network.bridge.name": "br0; flush ruleset"}, {"com.docker.network.bridge.name": strings.Repeat("a", 16)}} {
		c, f := tenantClient(t)
		f.networks = []any{map[string]any{"Id": idNet, "Name": "t7-net", "Driver": "bridge", "Options": opts, "Labels": map[string]string{workload.Label: "7"}}}
		if err := c.tenantFence(context.Background()); err == nil || !strings.Contains(err.Error(), "bridge") {
			t.Fatalf("fence loaded with bridge %v: %v", opts, err)
		}
	}
	if got := mergePrefixes([]netip.Prefix{netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("10.1.0.0/16")}); len(got) != 2 {
		t.Fatalf("overlapping prefixes kept: %v", got)
	}
}
