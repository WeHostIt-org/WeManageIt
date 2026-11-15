package environments

import (
	"errors"
	"strings"
	"testing"
)

// TestSecuritySharing checks the routes around the restrictions that reach
// another container's mounts or namespaces, or volumes and build contexts
// outside the project (security record 17, H-6).
func TestSecuritySharing(t *testing.T) {
	all := Security{DenyBindMounts: true, DenyPrivileged: true, DenyHostNamespaces: true, DenyDevices: true, DenyCapabilities: true}
	refused := map[string]struct{ file, want string }{
		"volumes_from container":   {"services: {a: {image: x, volumes_from: [\"container:wemanageit-agent-agent-1\"]}}", whatVolumesFrom},
		"volumes_from service":     {"services: {a: {image: x, volumes_from: [b]}, b: {image: y}}", whatVolumesFrom},
		"pid container":            {"services: {a: {image: x, pid: \"container:agent\"}}", whatSharedNamespaces},
		"ipc service":              {"services: {a: {image: x, ipc: \"service:b\"}}", whatSharedNamespaces},
		"network container":        {"services: {a: {image: x, network_mode: \"container:core\"}}", whatSharedNamespaces},
		"cgroup host":              {"services: {a: {image: x, cgroup: host}}", whatNamespaces},
		"host network external":    {"services: {a: {image: x, networks: [h]}}\nnetworks: {h: {external: true, name: host}}", whatNamespaces},
		"external volume":          {"services: {a: {image: x, volumes: [\"d:/data\"]}}\nvolumes: {d: {external: true, name: wemanageit_app-data}}", whatOtherVolumes},
		"external volume old":      {"volumes: {d: {external: {name: wemanageit_app-data}}}", whatOtherVolumes},
		"named volume":             {"volumes: {d: {name: wemanageit_app-data}}", whatOtherVolumes},
		"named volume variable":    {"volumes: {d: {name: \"${V}\"}}", whatOtherVolumes},
		"additional_contexts map":  {"services: {a: {build: {context: \"https://example.com/r.git\", additional_contexts: {h: /}}}}", whatBuild},
		"additional_contexts list": {"services: {a: {build: {context: \"https://example.com/r.git\", additional_contexts: [\"h=../..\"]}}}", whatBuild},
		"additional_contexts oci":  {"services: {a: {build: {context: \"https://example.com/r.git\", additional_contexts: {h: \"oci-layout:///srv/x\"}}}}", whatBuild},
		"dockerfile absolute":      {"services: {a: {build: {context: \"https://example.com/r.git\", dockerfile: /etc/shadow}}}", whatBuild},
		"dockerfile parent":        {"services: {a: {build: {context: \"https://example.com/r.git\", dockerfile: ../../x}}}", whatBuild},
		"build ssh":                {"services: {a: {build: {context: \"https://example.com/r.git\", ssh: [default]}}}", whatBuild},
		"npipe":                    {"services: {a: {image: x, volumes: [{type: npipe, source: '\\\\.\\pipe\\docker_engine', target: /p}]}}", whatBind},
	}
	for name, c := range refused {
		err := all.CheckCompose("prod", []string{c.file}, map[string]string{"V": "other"})
		var r *Restricted
		if !errors.As(err, &r) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	allowed := []string{
		"services: {a: {image: x, network_mode: \"service:b\"}, b: {image: y}}", // checked below with namespaces only off
		"services: {a: {build: {context: \"https://example.com/r.git\", dockerfile: docker/Dockerfile, additional_contexts: {base: \"docker-image://alpine\", s: \"service:b\"}}}}",
		"volumes: {d: {name: shop_d}}",
		"networks: {front: {}}",
	}
	for i, file := range allowed {
		s := all
		if i == 0 {
			s.DenyHostNamespaces = false
		}
		if err := s.CheckComposeProject("prod", "shop", []string{file}, nil); err != nil {
			t.Errorf("%s refused: %v", file, err)
		}
	}
	// Without a project name, any explicit volume name is outside it.
	if err := all.CheckCompose("prod", []string{"volumes: {d: {name: shop_d}}"}, nil); err == nil {
		t.Error("named volume accepted without a project")
	}

	host := func(h map[string]any) map[string]any { return map[string]any{"Image": "nginx", "HostConfig": h} }
	bindVolume := map[string]any{"Type": "volume", "Source": "v", "Target": "/h", "VolumeOptions": map[string]any{"DriverConfig": map[string]any{"Name": "local", "Options": map[string]string{"type": "none", "o": "bind", "device": "/"}}}}
	containers := map[string]struct {
		config map[string]any
		want   string
	}{
		"VolumesFrom":        {host(map[string]any{"VolumesFrom": []string{"wemanageit-agent-agent-1"}}), whatVolumesFrom},
		"Mounts bind driver": {host(map[string]any{"Mounts": []map[string]any{bindVolume}}), whatBind},
		"Mounts npipe":       {host(map[string]any{"Mounts": []map[string]any{{"Type": "npipe"}}}), whatBind},
		"PidMode container":  {host(map[string]any{"PidMode": "container:agent"}), whatSharedNamespaces},
		"NetworkMode cont.":  {host(map[string]any{"NetworkMode": "container:core"}), whatSharedNamespaces},
		"IpcMode container":  {host(map[string]any{"IpcMode": "container:core"}), whatSharedNamespaces},
		"CgroupnsMode host":  {host(map[string]any{"CgroupnsMode": "host"}), whatNamespaces},
	}
	for name, c := range containers {
		err := all.CheckContainer("prod", c.config)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	plainVolume := map[string]any{"Type": "volume", "Source": "v", "Target": "/v", "VolumeOptions": map[string]any{"DriverConfig": map[string]any{"Name": "local", "Options": map[string]string{"type": "tmpfs", "device": "tmpfs"}}}}
	if err := all.CheckContainer("prod", host(map[string]any{"Mounts": []map[string]any{plainVolume}, "IpcMode": "shareable"})); err != nil {
		t.Errorf("plain volume refused: %v", err)
	}
	// Swarm service mounts follow the same rule.
	spec := map[string]any{"TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Mounts": []map[string]any{bindVolume}}}}
	if err := all.CheckService("prod", spec); err == nil || !strings.Contains(err.Error(), whatBind) {
		t.Errorf("service bind driver: %v", err)
	}
}

// TestSecurityResolved checks the model Compose resolves (H-7): no
// interpolation is applied again, and the project's own volume names pass.
func TestSecurityResolved(t *testing.T) {
	deny := Security{DenyBindMounts: true, DenyHostNamespaces: true}
	ok := `{"name":"shop","services":{"web":{"image":"nginx","command":["sh","-c","echo $${HOME}"],"volumes":[{"type":"volume","source":"data","target":"/data"}],"networks":{"default":null}}},"networks":{"default":{"name":"shop_default"}},"volumes":{"data":{"name":"shop_data"}}}`
	if err := deny.CheckResolved("prod", "shop", []byte(ok)); err != nil {
		t.Fatal(err)
	}
	bind := `{"name":"shop","services":{"web":{"image":"nginx","volumes":[{"type":"bind","source":"/","target":"/host"}]}}}`
	if err := deny.CheckResolved("prod", "shop", []byte(bind)); err == nil || !strings.Contains(err.Error(), whatBind) {
		t.Fatalf("resolved bind: %v", err)
	}
	other := `{"name":"shop","volumes":{"data":{"name":"wemanageit_app-data","external":true}}}`
	if err := deny.CheckResolved("prod", "shop", []byte(other)); err == nil || !strings.Contains(err.Error(), whatOtherVolumes) {
		t.Fatalf("resolved external: %v", err)
	}
	if err := deny.CheckResolved("prod", "shop", []byte("not json")); err == nil {
		t.Fatal("unreadable model accepted")
	}
	if err := (Security{}).CheckResolved("prod", "shop", []byte("not json")); err != nil {
		t.Fatal("no restrictions should not check")
	}
}
