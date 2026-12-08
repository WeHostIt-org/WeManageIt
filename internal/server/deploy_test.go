package server

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// coreEnvironment is every variable Core reads (os.Getenv in its main
// package and the platform package) and the image's start script reads.
func coreEnvironment(t *testing.T) map[string]bool {
	t.Helper()
	known := map[string]bool{"DOCKER_GID": true, "DOCKER_SOCKET": true, "WMI_RUN_AS_ROOT": true}
	getenv := regexp.MustCompile(`(?:os\.Getenv|get)\("([A-Z0-9_]+)"`)
	for _, dir := range []string{"../../cmd/server", "../platform", "."} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, _ := os.ReadFile(f)
			for _, m := range getenv.FindAllSubmatch(b, -1) {
				known[string(m[1])] = true
			}
		}
	}
	if !known["DATABASE_URL"] || !known["TLS"] || !known["SECURE_COOKIES"] {
		t.Fatalf("could not find Core's environment: %v", known)
	}
	return known
}

func yamlDocs(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var d map[string]any
		if err := dec.Decode(&d); err == io.EOF {
			return out
		} else if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if d != nil {
			out = append(out, d)
		}
	}
}

// get walks nested maps and lists: get(v, "spec", "template", 0).
func get(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

// TestDeploymentManifests keeps the Docker Swarm stack, the Kubernetes
// manifests and the AWS Fargate template true to Core: only variables Core
// reads, one Core at a time (stopped before the next starts), the image's
// unprivileged user with no capabilities and a read-only root with its
// scratch directories, probes on /readyz and /livez, secrets never inline,
// every bundled PostgreSQL with the lock table a restore needs, and (for
// CloudFormation) every reference resolving.
func TestDeploymentManifests(t *testing.T) {
	known := coreEnvironment(t)
	checkEnv := func(where string, names []string) {
		t.Helper()
		for _, n := range names {
			if !known[n] {
				t.Errorf("%s sets %s, which Core does not read", where, n)
			}
		}
	}

	// Docker Swarm.
	stack := yamlDocs(t, "../../deploy/swarm/stack.yaml")[0]
	app := get(stack, "services", "app").(map[string]any)
	var names []string
	for k := range app["environment"].(map[string]any) {
		names = append(names, k)
	}
	checkEnv("the Swarm stack", names)
	if get(app, "deploy", "replicas") != 1 || get(app, "deploy", "update_config", "order") != "stop-first" || get(app, "deploy", "rollback_config", "order") != "stop-first" {
		t.Errorf("Swarm: one Core, stopped before the next: %v", app["deploy"])
	}
	if !strings.Contains(get(app, "healthcheck", "test", 1).(string), "/readyz") || get(app, "cap_drop", 0) != "ALL" {
		t.Errorf("Swarm health check or capabilities: %v %v", app["healthcheck"], app["cap_drop"])
	}
	if get(stack, "secrets", "wemanageit_db_password", "external") != true || get(stack, "networks", "backend", "driver_opts", "encrypted") != "true" {
		t.Error("Swarm: the password is an external secret and the network is encrypted")
	}

	// Kubernetes.
	byKind := map[string]map[string]any{}
	for _, f := range []string{"wemanageit.yaml", "postgres.yaml"} {
		for _, d := range yamlDocs(t, filepath.Join("../../deploy/kubernetes", f)) {
			byKind[d["kind"].(string)+"/"+get(d, "metadata", "name").(string)] = d
		}
	}
	deploy := byKind["Deployment/wemanageit"]
	pod := get(deploy, "spec", "template", "spec")
	core := get(pod, "containers", 0)
	if get(deploy, "spec", "replicas") != 1 || get(deploy, "spec", "strategy", "type") != "Recreate" {
		t.Error("Kubernetes: one Core, recreated")
	}
	if get(pod, "securityContext", "runAsUser") != 10001 || get(core, "securityContext", "readOnlyRootFilesystem") != true || get(core, "securityContext", "capabilities", "drop", 0) != "ALL" {
		t.Error("Kubernetes: the wmi user, a read-only root and no capabilities")
	}
	mounts, _ := json.Marshal(get(core, "volumeMounts"))
	for _, p := range []string{`"/data"`, `"/tmp"`, `"/home/wmi"`} {
		if !strings.Contains(string(mounts), p) {
			t.Errorf("Kubernetes: %s is not mounted", p)
		}
	}
	names = nil
	tls := ""
	for _, e := range get(core, "env").([]any) {
		n := get(e, "name").(string)
		names = append(names, n)
		if n == "TLS" {
			tls = get(e, "value").(string)
		}
		if n == "DATABASE_URL" && get(e, "valueFrom", "secretKeyRef") == nil {
			t.Error("Kubernetes: DATABASE_URL comes from a Secret")
		}
	}
	checkEnv("the Kubernetes Deployment", names)
	scheme := map[string]string{"on": "HTTPS", "off": "HTTP"}[tls]
	for probe, path := range map[string]string{"startupProbe": "/readyz", "readinessProbe": "/readyz", "livenessProbe": "/livez"} {
		if get(core, probe, "httpGet", "path") != path || get(core, probe, "httpGet", "scheme") != scheme {
			t.Errorf("Kubernetes %s: %v", probe, get(core, probe))
		}
	}
	port := get(core, "ports", 0, "name")
	if get(byKind["Service/wemanageit"], "spec", "ports", 0, "targetPort") != port || get(byKind["Ingress/wemanageit"], "spec", "rules", 0, "http", "paths", 0, "backend", "service", "name") != "wemanageit" {
		t.Error("Kubernetes: the Service and Ingress reach the Deployment's port")
	}
	if get(byKind["StatefulSet/postgres"], "spec", "template", "spec", "containers", 0, "image") != "pgvector/pgvector:0.8.6-pg18-bookworm" || byKind["NetworkPolicy/postgres"] == nil {
		t.Error("Kubernetes: PostgreSQL 18 with pgvector behind a network policy")
	}
	// Every PostgreSQL we ship has the lock table a database restore needs.
	for where, command := range map[string]any{
		"Compose":    get(yamlDocs(t, "../../compose.yaml")[0], "services", "db", "command"),
		"Swarm":      get(stack, "services", "db", "command"),
		"Kubernetes": get(byKind["StatefulSet/postgres"], "spec", "template", "spec", "containers", 0, "args"),
	} {
		if c, _ := json.Marshal(command); !strings.Contains(string(c), `"max_locks_per_transaction=256"`) || !strings.Contains(string(c), `"max_connections=200"`) {
			t.Errorf("%s: PostgreSQL runs without max_locks_per_transaction=256 and max_connections=200: %s", where, c)
		}
	}
	kustom := yamlDocs(t, "../../deploy/kubernetes/kustomization.yaml")[0]
	for _, r := range kustom["resources"].([]any) {
		if _, err := os.Stat(filepath.Join("../../deploy/kubernetes", r.(string))); err != nil {
			t.Errorf("kustomization lists %s: %v", r, err)
		}
	}

	// AWS Fargate.
	cfn := yamlDocs(t, "../../deploy/aws/fargate.yaml")[0]
	params, _ := cfn["Parameters"].(map[string]any)
	resources, _ := cfn["Resources"].(map[string]any)
	conditions, _ := cfn["Conditions"].(map[string]any)
	defined := func(name string) bool {
		_, p := params[name]
		_, r := resources[name]
		return p || r || strings.HasPrefix(name, "AWS::")
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				switch k {
				case "Ref":
					if !defined(val.(string)) {
						t.Errorf("CloudFormation: Ref %s is not defined", val)
					}
				case "Fn::GetAtt":
					if !defined(get(val, 0).(string)) {
						t.Errorf("CloudFormation: GetAtt %v is not a resource", val)
					}
				case "Fn::If":
					if _, ok := conditions[get(val, 0).(string)]; !ok {
						t.Errorf("CloudFormation: condition %v is not defined", get(val, 0))
					}
				case "Fn::Sub":
					for _, m := range regexp.MustCompile(`\$\{([A-Za-z0-9:]+)\}`).FindAllStringSubmatch(val.(string), -1) {
						if !defined(m[1]) {
							t.Errorf("CloudFormation: Sub ${%s} is not defined", m[1])
						}
					}
				}
				walk(val)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(cfn)
	for name, r := range resources {
		deps, _ := get(r, "DependsOn").([]any)
		for _, d := range deps {
			if !defined(d.(string)) {
				t.Errorf("CloudFormation: %s depends on %v, which is not defined", name, d)
			}
		}
	}
	container := get(resources, "Task", "Properties", "ContainerDefinitions", 0)
	names = nil
	for _, e := range get(container, "Environment").([]any) {
		names = append(names, get(e, "Name").(string))
	}
	for _, e := range get(container, "Secrets").([]any) {
		names = append(names, get(e, "Name").(string))
	}
	checkEnv("the Fargate task", names)
	svc := get(resources, "Service", "Properties")
	if get(svc, "DesiredCount") != 1 || get(svc, "DeploymentConfiguration", "MinimumHealthyPercent") != 0 || get(svc, "DeploymentConfiguration", "MaximumPercent") != 100 {
		t.Error("Fargate: one Core, stopped before the next")
	}
	if get(container, "User") != "10001:10001" || get(container, "ReadonlyRootFilesystem") != true || get(container, "LinuxParameters", "Capabilities", "Drop", 0) != "ALL" {
		t.Error("Fargate: the wmi user, a read-only root and no capabilities")
	}
	if get(resources, "Targets", "Properties", "HealthCheckPath") != "/readyz" || get(resources, "Data", "Properties", "Encrypted") != true ||
		get(resources, "Task", "Properties", "Volumes", 0, "EFSVolumeConfiguration", "TransitEncryption") != "ENABLED" {
		t.Error("Fargate: the readiness health check and encrypted EFS")
	}
}
