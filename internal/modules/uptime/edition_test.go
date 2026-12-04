package uptime

import (
	"errors"
	"testing"
)

// TestResourceServed: in an edition without stacks, Kubernetes, Swarm or
// containers (WeMonitorIt), monitors of those cannot be saved; containers
// through a Docker socket host and Servers can. The full edition (no
// Serves) allows every type.
func TestResourceServed(t *testing.T) {
	status := map[string]bool{"uptime": true, "agents": true, "environments": true}
	m := &Module{Serves: func(module string) bool { return status[module] }}
	for _, kind := range []string{TypeStack, TypeKubernetes, TypeSwarm} {
		if err := m.resourceServed(kind, &Resource{}); !errors.Is(err, ErrTypeNotIncluded) {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if err := m.resourceServed("docker", &Resource{EnvironmentID: "4f0c2b8e-1d43-4b8f-9a55-0c9b1e7f6a21", Name: "web"}); err == nil {
		t.Error("container on a Server allowed without containers")
	}
	if err := m.resourceServed("docker", &Resource{DockerHostID: "4f0c2b8e-1d43-4b8f-9a55-0c9b1e7f6a21", Name: "web"}); err != nil {
		t.Errorf("container on a Docker socket host: %v", err)
	}
	if err := m.resourceServed(TypeServer, &Resource{EnvironmentID: "4f0c2b8e-1d43-4b8f-9a55-0c9b1e7f6a21"}); err != nil {
		t.Errorf("server: %v", err)
	}
	full := &Module{}
	for _, kind := range []string{TypeStack, TypeKubernetes, TypeSwarm, TypeServer, "docker"} {
		if err := full.resourceServed(kind, &Resource{EnvironmentID: "4f0c2b8e-1d43-4b8f-9a55-0c9b1e7f6a21"}); err != nil {
			t.Errorf("full edition %s: %v", kind, err)
		}
	}
}
