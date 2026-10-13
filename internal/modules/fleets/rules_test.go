package fleets

import (
	"strings"
	"testing"
)

func rulesOf(found []Finding) string {
	out := []string{}
	for _, f := range found {
		out = append(out, f.Rule)
	}
	return strings.Join(out, ",")
}

func TestCheckCompose(t *testing.T) {
	r := Rules{
		Registries: RegistryRules{Allowed: []string{"ghcr.io", "docker.io"}, ForbidLatest: true},
		Docker: DockerRules{ForbidPrivileged: true, ForbidHostNamespaces: true, ForbidBindMounts: true, AllowedBindPaths: []string{"/srv/data"},
			ForbidDevices: true, ForbidCapabilities: true, ForbidSysctls: true, RequireRestartPolicy: true, RequireMemoryLimit: true, RequiredLabels: []string{"team"}},
	}
	compliant := `services:
  web:
    image: ghcr.io/acme/web:1.4
    restart: unless-stopped
    mem_limit: 256m
    labels: [team=web]
    volumes:
      - data:/var/lib/web
      - /srv/data/web:/data
  worker:
    image: redis:7
    deploy:
      restart_policy: {condition: on-failure}
      resources: {limits: {memory: 64M}}
    labels: {team: web}
`
	if found := r.CheckCompose(compliant); len(found) != 0 {
		t.Fatalf("compliant file: %+v", found)
	}
	bad := `services:
  app:
    image: quay.io/acme/app
    privileged: true
    network_mode: host
    pid: host
    cap_add: [NET_ADMIN]
    devices: [/dev/fuse]
    sysctls: {net.core.somaxconn: 1024}
    security_opt: [seccomp=unconfined]
    volumes:
      - /etc:/host-etc:ro
      - type: bind
        source: /var/run/docker.sock
        target: /var/run/docker.sock
`
	got := rulesOf(r.CheckCompose(bad))
	for _, want := range []string{"registries", "docker.privileged", "docker.hostNamespaces", "docker.capabilities", "docker.devices", "docker.sysctls", "docker.bindMounts", "docker.restartPolicy", "docker.memoryLimit", "docker.labels"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	// An override file merges into the base service.
	if found := r.CheckCompose("services:\n  web:\n    image: ghcr.io/a/b:1\n", "services:\n  web:\n    privileged: true\n"); !strings.Contains(rulesOf(found), "docker.privileged") {
		t.Errorf("override not merged: %+v", found)
	}
	if found := r.CheckCompose("services: ["); len(found) != 1 || found[0].Rule != "compose" {
		t.Errorf("invalid YAML: %+v", found)
	}
}

func TestCheckImage(t *testing.T) {
	r := RegistryRules{Allowed: []string{"docker.io"}, RequireDigest: true, ForbidLatest: true}
	for image, want := range map[string]int{
		"nginx@sha256:" + strings.Repeat("a", 64): 0,
		"nginx":      2, // no digest, latest
		"nginx:1.29": 1, // no digest
		"ghcr.io/a/b@sha256:" + strings.Repeat("b", 64): 1,
		"registry.local:5000/app:${TAG}":                1,
	} {
		if found := r.CheckImage("x", image); len(found) != want {
			t.Errorf("%s: %+v", image, found)
		}
	}
}

func TestCheckManifests(t *testing.T) {
	text := `apiVersion: v1
kind: Service
metadata: {name: web}
spec: {type: LoadBalancer}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web, namespace: shop, labels: {team: web}}
spec:
  template:
    spec:
      hostNetwork: true
      volumes: [{name: root, hostPath: {path: /}}]
      containers:
      - name: web
        image: nginx:1.29
        securityContext: {privileged: true}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: report, namespace: shop, labels: {team: ops}}
spec:
  jobTemplate:
    spec:
      template:
        spec:
          securityContext: {runAsNonRoot: true}
          containers:
          - name: report
            image: busybox:1.37
            resources: {limits: {cpu: 100m, memory: 64Mi}}
`
	objects, err := ParseManifests(text, "")
	if err != nil || len(objects) != 3 || objects[0].Namespace != "default" {
		t.Fatalf("parse %+v %v", objects, err)
	}
	r := Rules{Kubernetes: KubernetesRules{ForbidDefaultNamespace: true, AllowedNamespaces: []string{"shop"}, ForbidPrivileged: true, ForbidHostNamespaces: true,
		ForbidHostPath: true, RequireResourceLimits: true, RequireNonRoot: true, AllowedServiceTypes: []string{"ClusterIP"}, RequiredLabels: []string{"team"}}}
	found := r.CheckManifests(objects)
	byResource := map[string][]string{}
	for _, f := range found {
		byResource[f.Resource] = append(byResource[f.Resource], f.Rule)
	}
	if got := strings.Join(byResource["default/service web"], ","); got != "kubernetes.namespace,kubernetes.namespace,kubernetes.labels,kubernetes.serviceType" {
		t.Errorf("service: %s", got)
	}
	if got := strings.Join(byResource["shop/deployment web"], ","); got != "kubernetes.hostNamespaces,kubernetes.hostPath" {
		t.Errorf("deployment: %s", got)
	}
	if got := strings.Join(byResource["shop/deployment web container web"], ","); got != "kubernetes.privileged,kubernetes.nonRoot,kubernetes.limits" {
		t.Errorf("container: %s", got)
	}
	if len(byResource["shop/cronjob report container report"])+len(byResource["shop/cronjob report"]) != 0 {
		t.Errorf("compliant cron job: %+v", byResource)
	}
	if _, err = ParseManifests("kind: Pod\n", ""); err == nil {
		t.Error("accepted an object without apiVersion and name")
	}
}

func TestMergeKeepsStrictest(t *testing.T) {
	a := Rules{Registries: RegistryRules{Allowed: []string{"docker.io", "ghcr.io"}}, SelfService: SelfServiceRules{MaxPerUser: 5}}
	b := Rules{Registries: RegistryRules{Allowed: []string{"ghcr.io"}}, Docker: DockerRules{ForbidPrivileged: true}, SelfService: SelfServiceRules{MaxPerUser: 2, RequireApproval: true}}
	m := merge([]Rules{a, b})
	if strings.Join(m.Registries.Allowed, ",") != "ghcr.io" || !m.Docker.ForbidPrivileged || m.SelfService.MaxPerUser != 2 || !m.SelfService.RequireApproval {
		t.Fatalf("merged %+v", m)
	}
	c := Rules{Registries: RegistryRules{Allowed: []string{"quay.io"}}}
	if got := merge([]Rules{b, c}).Registries.Allowed; len(got) != 1 || got[0] != "(none)" {
		t.Fatalf("disjoint allow lists must allow nothing: %v", got)
	}
}
