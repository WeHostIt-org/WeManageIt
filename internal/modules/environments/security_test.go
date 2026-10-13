package environments

import (
	"errors"
	"strings"
	"testing"
)

func TestSecurityContainer(t *testing.T) {
	all := Security{DenyBindMounts: true, DenyPrivileged: true, DenyHostNamespaces: true, DenyDevices: true, DenyCapabilities: true}
	host := func(h map[string]any) map[string]any { return map[string]any{"Image": "nginx", "HostConfig": h} }
	allowed := []map[string]any{
		host(map[string]any{"Binds": []string{"data:/data"}, "Mounts": []map[string]any{{"Type": "volume", "Source": "v", "Target": "/v"}}, "NetworkMode": "bridge"}),
		host(map[string]any{"Privileged": false, "CapAdd": []string{}}),
		{"Image": "nginx"},
	}
	for _, c := range allowed {
		if err := all.CheckContainer("prod", c); err != nil {
			t.Errorf("%v refused: %v", c, err)
		}
	}
	refused := map[string]map[string]any{
		"bind mounts":           host(map[string]any{"Binds": []string{"/etc:/host-etc:ro"}}),
		"privileged":            host(map[string]any{"Privileged": true}),
		"host namespaces":       host(map[string]any{"PidMode": "host"}),
		"host devices":          host(map[string]any{"DeviceRequests": []map[string]any{{"Count": -1}}}),
		"added capabilities":    host(map[string]any{"SecurityOpt": []string{"seccomp=unconfined"}}),
		"bind mounts, host":     host(map[string]any{"Mounts": []map[string]any{{"Type": "bind"}}, "NetworkMode": "host"}),
		"privileged containers": host(map[string]any{"Privileged": true, "Sysctls": map[string]string{"net.ipv4.ip_forward": "1"}}),
	}
	for want, c := range refused {
		err := all.CheckContainer("prod", c)
		var r *Restricted
		if !errors.As(err, &r) || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "prod does not allow") {
			t.Errorf("%s: %v", want, err)
		}
	}
	// Only the chosen restrictions apply.
	if err := (Security{DenyPrivileged: true}).CheckContainer("dev", host(map[string]any{"Binds": []string{"/srv:/srv"}, "NetworkMode": "host"})); err != nil {
		t.Fatal(err)
	}
	if (Security{}).Any() || !(Security{DenyTerminals: true}).Any() {
		t.Fatal("Any")
	}
	if (Security{}).CheckTerminal("x") != nil || (Security{DenyTerminals: true}).CheckTerminal("x") == nil {
		t.Fatal("terminals")
	}
}

func TestSecurityCompose(t *testing.T) {
	all := Security{DenyBindMounts: true, DenyPrivileged: true, DenyHostNamespaces: true, DenyDevices: true, DenyCapabilities: true}
	ok := `services:
  web:
    image: nginx
    privileged: false
    volumes: [data:/data, "${VOLUME:-cache}:/cache", {type: volume, source: x, target: /x}]
    network_mode: bridge
volumes: {data: {}, cache: {}, x: {}}
`
	if err := all.CheckCompose("prod", []string{ok}, nil); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		file   string
		values map[string]string
	}{
		"bind mounts":               {"services: {a: {volumes: [./conf:/etc/app]}}", nil},
		"bind mounts ":              {"services: {a: {volumes: [{type: bind, source: /srv, target: /srv}]}}", nil},
		"bind mounts  ":             {"services: {a: {volumes: [\"${DATA}:/data\"]}}", map[string]string{"DATA": "/var/lib/data"}},
		"privileged containers":     {"services: {a: {privileged: \"${PRIV:-true}\"}}", nil},
		"host namespaces":           {"services: {a: {network_mode: host}}", nil},
		"host devices":              {"services: {a: {deploy: {resources: {reservations: {devices: [{capabilities: [gpu]}]}}}}}", nil},
		"added capabilities":        {"services: {a: {cap_add: [NET_ADMIN]}}", nil},
		"host namespaces, privileg": {"services: {a: {pid: host}, b: {privileged: true}}", nil},
	}
	for want, c := range cases {
		err := all.CheckCompose("prod", []string{ok, c.file}, c.values)
		if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(want)) {
			t.Errorf("%q: %v", want, err)
		}
	}
	if err := all.CheckCompose("prod", []string{"services: ["}, nil); err == nil {
		t.Fatal("unreadable file accepted")
	}
	// $$ escapes a dollar, so this is not a variable.
	if err := all.CheckCompose("prod", []string{`services: {a: {volumes: ["$${DATA}:/data"]}}`}, map[string]string{"DATA": "/x"}); err != nil {
		t.Fatal(err)
	}
}

func TestInterpolate(t *testing.T) {
	v := map[string]string{"A": "a", "E": ""}
	for in, want := range map[string]string{
		"$A ${A} ${B:-b} ${E:-e} ${E-e} ${B-x} $$A": "a a b e  x $A",
		"${A:+yes} ${E:+no} ${E+set} ${B+unset}":    "yes  set ",
		"${B:-${A}}":                                "a",
	} {
		if got := interpolate(in, v); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
