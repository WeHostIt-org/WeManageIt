package deploypolicy

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func decoded(t *testing.T, s string) map[string]any {
	t.Helper()
	var o map[string]any
	if err := json.Unmarshal([]byte(s), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

// everyRule is each rule with its defaults, strict where it takes a list
// that has none.
func everyRule() []Rule {
	out := []Rule{}
	for _, r := range Rules {
		switch r.ID {
		case "registries":
			out = append(out, ruleOf(r.ID, "registry.example.com"))
		case "labels":
			out = append(out, ruleOf(r.ID, "owner"))
		case "published-ports":
			out = append(out, Rule{Rule: r.ID, Mode: Block, Max: 1})
		default:
			out = append(out, ruleOf(r.ID))
		}
	}
	return out
}

func brokenRules(items []Item) []string {
	out := []string{}
	for _, v := range Check(everyRule(), items, nil) {
		if !slices.Contains(out, v.Rule) {
			out = append(out, v.Rule)
		}
	}
	slices.Sort(out)
	return out
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s breaks %v, not %v", what, got, want)
	}
}

// docker stack deploy reads limits and the restart policy only under
// deploy, and Swarm restarts tasks by itself.
func TestSwarmStack(t *testing.T) {
	read := func(body string) []Item {
		t.Helper()
		items, _, err := FromCompose(Source{Files: []string{"services:\n  web:\n    image: registry.example.com/web:1@sha256:0\n" + body}, Swarm: true})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	health := "    healthcheck: {test: [CMD, 'true']}\n"
	same(t, "a stack done right", brokenRules(read(health+"    deploy: {labels: {owner: web}, resources: {limits: {memory: 1g, cpus: '1'}}}\n")))
	same(t, "settings of Compose only", brokenRules(read(health+"    labels: {owner: web}\n    mem_limit: 1g\n    cpus: 1\n    restart: always\n    deploy: {restart_policy: {condition: none}}\n")),
		"memory-limit", "cpu-limit", "restart-policy")
	same(t, "the host's network", brokenRules(read(health+"    labels: {owner: web}\n    networks: [outside]\n    deploy: {resources: {limits: {memory: 1g, cpus: '1'}}}\nnetworks:\n  outside: {external: true, name: host}\n")), "host-network")
}

func TestService(t *testing.T) {
	good := `{"Name":"web","Labels":{"owner":"web"},"TaskTemplate":{"ContainerSpec":{"Image":"registry.example.com/web:1@sha256:0","Healthcheck":{"Test":["CMD","true"]}},
 "Resources":{"Limits":{"MemoryBytes":1048576,"NanoCPUs":500000000}}}}`
	same(t, "a good service", brokenRules([]Item{FromService("web", decoded(t, good), nil)}))
	bad := `{"TaskTemplate":{"ContainerSpec":{"Image":"web:latest","CapabilityAdd":["CAP_SYS_ADMIN"],"Mounts":[{"Type":"bind","Source":"/var/run/docker.sock"}]},
 "Resources":{"Reservations":{"GenericResources":[{}]}},"RestartPolicy":{"Condition":"none"}},"EndpointSpec":{"Ports":[{},{}]}}`
	same(t, "a bad service", brokenRules([]Item{FromService("web", decoded(t, bad), []string{"host", "shared"})}), "host-network", "image-tag", "image-digest", "registries", "memory-limit",
		"cpu-limit", "health-check", "labels", "mounts", "devices", "capabilities", "restart-policy", "published-ports", "networks")
	bind := `{"TaskTemplate":{"ContainerSpec":{"Mounts":[{"Type":"volume","Source":"x","VolumeOptions":{"DriverConfig":{"Options":{"device":"/etc"}}}}]}}}`
	if v := Check([]Rule{ruleOf("mounts")}, []Item{FromService("web", decoded(t, bind), nil)}, nil); len(v) != 1 {
		t.Errorf("a volume bound to a folder of the server: %+v", v)
	}
}

func TestWorkload(t *testing.T) {
	container := `{"name":"app","image":"registry.example.com/web:1@sha256:0","readinessProbe":{},"resources":{"limits":{"memory":"64Mi","cpu":0.5}}}`
	deployment := func(pod string) map[string]any {
		return decoded(t, `{"kind":"Deployment","metadata":{"labels":{"owner":"web"}},"spec":{"template":{"spec":`+pod+`}}}`)
	}
	same(t, "a good Deployment", brokenRules(FromWorkload("web", deployment(`{"containers":[`+container+`]}`))))
	bad := `{"hostNetwork":true,"hostPID":true,"hostIPC":true,"volumes":[{"hostPath":{"path":"/"}}],"containers":[` + container + `,
 {"name":"side","image":"side","ports":[{"hostPort":80},{"hostPort":81}],"securityContext":{"privileged":true,"capabilities":{"add":["NET_ADMIN"]}},"resources":{"requests":{"example.com/gpu":1}}}]}`
	list := Check(everyRule(), FromWorkload("web", deployment(bad)), nil)
	got := []string{}
	for _, v := range list {
		got = append(got, v.Rule)
		pod := slices.Contains(podRules, v.Rule)
		if pod != (v.Item == "web") || !pod && v.Item != "web (side)" {
			t.Errorf("%s is about %q", v.Rule, v.Item)
		}
		if strings.Contains(v.Fix, "cap_add") || strings.Contains(v.Fix, "mem_limit") {
			t.Errorf("the fix of %s is for Compose: %s", v.Rule, v.Fix)
		}
	}
	slices.Sort(got)
	same(t, "a bad Deployment", slices.Compact(got), "host-network", "host-namespaces", "mounts", "published-ports", "privileged", "capabilities", "devices", "image-tag", "image-digest", "registries", "memory-limit", "cpu-limit", "health-check")

	// Every shape that holds pods, by shape and not by kind.
	root := `{"containers":[{"name":"app","image":"x:1","securityContext":{"privileged":true}}]}`
	for name, o := range map[string]string{
		"Pod":              `{"kind":"Pod","spec":` + root + `}`,
		"no kind":          `{"spec":` + root + `}`,
		"CronJob":          `{"kind":"CronJob","spec":{"jobTemplate":{"spec":{"template":{"spec":` + root + `}}}}}`,
		"PodTemplate":      `{"kind":"PodTemplate","template":{"spec":` + root + `}}`,
		"another resource": `{"kind":"Rollout","spec":{"template":{"spec":` + root + `}}}`,
		"init container":   `{"kind":"Pod","spec":{"containers":[{"name":"a"}],"initContainers":[{"name":"b","securityContext":{"privileged":true}}]}}`,
		"debug container":  `{"kind":"Pod","spec":{"containers":[{"name":"a"}],"ephemeralContainers":[{"name":"b","securityContext":{"privileged":true}}]}}`,
		"Windows host":     `{"kind":"Pod","spec":{"securityContext":{"windowsOptions":{"hostProcess":true}},"containers":[{"name":"a"}]}}`,
	} {
		if v := Check([]Rule{ruleOf("privileged")}, FromWorkload("x", decoded(t, o)), nil); len(v) != 1 {
			t.Errorf("%s: %+v", name, v)
		}
	}
	// Work that ends needs no health check and no endless restarts.
	job := decoded(t, `{"kind":"Job","spec":{"template":{"spec":{"restartPolicy":"Never","containers":[{"name":"a","image":"x:1"}]}}}}`)
	if v := Check([]Rule{ruleOf("health-check"), ruleOf("restart-policy", "always")}, FromWorkload("x", job), nil); len(v) != 0 {
		t.Errorf("a Job: %+v", v)
	}
	// A Service only opens ports, and only some do.
	port := Rule{Rule: "published-ports", Mode: Block, Max: 1}
	node := decoded(t, `{"kind":"Service","spec":{"type":"NodePort","ports":[{},{}]}}`)
	if v := Check(append(everyRule(), port), FromWorkload("x", node), nil); len(v) != 2 || v[0].Rule != "published-ports" {
		t.Errorf("a NodePort Service: %+v", v)
	}
	if items := FromWorkload("x", decoded(t, `{"kind":"Service","spec":{"type":"ClusterIP","ports":[{},{}]}}`)); len(items) != 0 {
		t.Errorf("a ClusterIP Service: %+v", items)
	}
	if items := FromWorkload("x", decoded(t, `{"kind":"ConfigMap","data":{}}`)); len(items) != 0 {
		t.Errorf("a ConfigMap: %+v", items)
	}
}

// A Swarm task's own container says nothing about restarts, and its
// stack's networks are its own.
func TestSwarmTaskFacts(t *testing.T) {
	c := map[string]any{"name": "shop_web.1.x", "restart": "no", "networks": []any{"ingress", "shop_default"}, "labels": map[string]any{"com.docker.swarm.service.name": "shop_web", "com.docker.stack.namespace": "shop"}}
	if v := Check([]Rule{ruleOf("restart-policy"), ruleOf("networks")}, []Item{FromFacts(c)}, nil); len(v) != 0 {
		t.Errorf("%+v", v)
	}
}
