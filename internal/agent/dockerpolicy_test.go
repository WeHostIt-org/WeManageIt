package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/terminal"
)

// TestDockerRestricted (Security 18, M-12): with -docker-restricted the
// agent refuses what would give Core root on the host, whatever Core sends;
// without it, requests pass as before.
func TestDockerRestricted(t *testing.T) {
	open := &Client{}
	strict := &Client{config: Config{DockerRestricted: true}, ownName: "wemanageit-agent"}
	saved := agentprotocol.Container
	agentprotocol.Container = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	defer func() { agentprotocol.Container = saved }()

	root := `{"Image":"alpine","HostConfig":{"Privileged":true,"Binds":["/:/host"]}}`
	if err := open.checkDocker("POST", "/v1.45/containers/create", []byte(root)); err != nil {
		t.Fatalf("unrestricted agent refused: %v", err)
	}
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/v1.45/containers/create?name=x", root},
		{"POST", "/containers/create", `{"HostConfig":{"Binds":["/etc:/etc"]}}`},
		{"POST", "/containers/create", `{"HostConfig":{"Mounts":[{"Type":"bind","Source":"/"}]}}`},
		{"POST", "/containers/create", `{"HostConfig":{"PidMode":"host"}}`},
		{"POST", "/containers/create", `{"HostConfig":{"NetworkMode":"host"}}`},
		{"POST", "/containers/create", `{"HostConfig":{"CapAdd":["SYS_ADMIN"]}}`},
		{"POST", "/containers/create", `{"HostConfig":{"Devices":[{"PathOnHost":"/dev/sda"}]}}`},
		{"POST", "/containers/abc/exec", `{"Privileged":true,"Cmd":["sh"]}`},
		{"POST", "/containers/wemanageit-agent/exec", `{"Cmd":["sh"]}`},
		{"PUT", "/containers/0123456789ab/archive?path=/", ``},
		{"POST", "/plugins/pull?remote=evil", `[]`},
		{"POST", "/build", ``},
		{"POST", "/services/create", `{"TaskTemplate":{"ContainerSpec":{"Mounts":[{"Type":"bind","Source":"/"}]}}}`},
	} {
		err := strict.checkDocker(c.method, c.path, []byte(c.body))
		if err == nil || !strings.Contains(err.Error(), "-docker-restricted") {
			t.Errorf("%s %s %s: %v", c.method, c.path, c.body, err)
		}
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/containers/json", ``},
		{"POST", "/containers/create", `{"Image":"nginx","HostConfig":{"Binds":["data:/data"],"PortBindings":{"80/tcp":[{"HostPort":"8080"}]}}}`},
		{"POST", "/containers/abc/exec", `{"Cmd":["sh"]}`},
		{"POST", "/containers/abc/start", ``},
		{"POST", "/images/create?fromImage=nginx", ``},
	} {
		if err := strict.checkDocker(c.method, c.path, []byte(c.body)); err != nil {
			t.Errorf("%s %s refused: %v", c.method, c.path, err)
		}
	}
	// Compose definitions, with a bundle's extra files and variables.
	if err := strict.checkCompose("services:\n  web:\n    image: nginx\n    volumes: [data:/data]\nvolumes: {data: {}}\n", nil); err != nil {
		t.Fatalf("plain Compose refused: %v", err)
	}
	if err := strict.checkCompose("services:\n  x:\n    image: alpine\n    privileged: true\n", nil); err == nil {
		t.Fatal("privileged Compose service accepted")
	}
	opts, _ := json.Marshal(map[string]any{"configuration": map[string]any{"files": []map[string]string{{"name": "override.yaml", "content": "services:\n  web:\n    volumes: ['${ROOT}:/host']\n"}}}, "variables": map[string]string{"ROOT": "/"}})
	if err := strict.checkCompose("services:\n  web:\n    image: nginx\n", opts); err == nil {
		t.Fatal("bind mount in a bundle override accepted")
	}
	if strict.refuseUnchecked("image builds") == nil || open.refuseUnchecked("image builds") != nil {
		t.Fatal("unchecked archives")
	}
	// Projects from repositories run with the same checks, on the files
	// Compose resolves after extraction (stacks.confineProjectFiles).
	env := strict.restrictProject(environments.Environment{Security: environments.Security{DenyTerminals: true}})
	if env.Security != strictDocker.Union(environments.Security{DenyTerminals: true}) || env.Name != restrictedServer {
		t.Fatalf("restricted project environment: %+v", env)
	}
	if env := open.restrictProject(environments.Environment{}); env.Security.Any() {
		t.Fatalf("unrestricted project environment: %+v", env)
	}
	if strict.checkExecTerminal("wemanageit-agent") == nil || strict.checkExecTerminal("web") != nil {
		t.Fatal("terminal in the agent's own container")
	}
}

// TestTunnelPorts (Security 18, M-12): -tunnel-ports limits tunnels.
func TestTunnelPorts(t *testing.T) {
	if (&Client{}).tunnelAllowed(5432) != nil {
		t.Fatal("no -tunnel-ports: any port")
	}
	c := &Client{config: Config{Tunnel: true, TunnelPorts: []int{22, 9000}}}
	if c.tunnelAllowed(22) != nil || c.tunnelAllowed(9000) != nil || c.tunnelAllowed(5432) == nil {
		t.Fatal("-tunnel-ports not enforced")
	}
	if _, err := c.openTerminal(t.Context(), terminal.Spec{Mode: "tcp", Port: 5432}); err == nil {
		t.Fatal("tunnel opened to a port outside -tunnel-ports")
	}
}

// TestBundleCommandOnlyInV3: a Stack command (Options.Run) is refused in
// any Compose bundle but the v3 kind, which is the only one Core sends it in.
func TestBundleCommandOnlyInV3(t *testing.T) {
	withRun := []byte(`{"run":"update","configuration":{"source":"host"}}`)
	if err := checkBundleCommand("compose-v2", withRun); err == nil || !strings.Contains(err.Error(), agentprotocol.ComposeV3Task) {
		t.Fatalf("v2 with a command: %v", err)
	}
	if err := checkBundleCommand(agentprotocol.ComposeV3Task, withRun); err != nil {
		t.Fatalf("v3 with a command: %v", err)
	}
	for _, body := range [][]byte{nil, []byte(`{"pull":true}`), []byte(`{"run":""}`)} {
		if err := checkBundleCommand("compose-v2", body); err != nil {
			t.Fatalf("v2 without a command %s: %v", body, err)
		}
	}
	if err := checkBundleCommand("compose-v2", []byte(`{`)); err == nil {
		t.Fatal("unreadable options accepted")
	}
}
