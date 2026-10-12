package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/agent"
	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// TestDockerHelperProcess stands in for the Docker CLI on the agent's host:
// it records what it was asked to do and answers inspect with versions.
func TestDockerHelperProcess(t *testing.T) {
	if os.Getenv("DOCKER_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if log := os.Getenv("DOCKER_LOG"); log != "" {
		f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		fmt.Fprintln(f, strings.Join(args, " "))
		f.Close()
	}
	if len(args) > 0 && args[0] == "inspect" {
		fmt.Println("/gerbil fosrl/gerbil:1.2.1 sha256:" + strings.Repeat("2", 64))
		fmt.Println("/pangolin fosrl/pangolin:1.24.0 sha256:" + strings.Repeat("1", 64))
		fmt.Println("/traefik traefik:latest sha256:" + strings.Repeat("3", 64))
	}
	os.Exit(0)
}

// TestPangolinProtection protects a self-hosted Pangolin: the recipe finds
// its components, pauses Pangolin around a consistent copy of its config
// directory and database, records the exact images in each backup, and
// makes image updates wait for a verified backup; inventory exports are
// marked as evidence, not backups; and WeManageIt warns when it is only
// reachable through the Pangolin it would restore.
func TestPangolinProtection(t *testing.T) {
	vol := filepath.VolumeName(os.TempDir())
	f := newBackupFixture(t, func(c *agent.Config) {
		if vol != "" {
			c.BackupMounts = []agent.BackupMount{{Host: vol + `\`, Agent: vol + `\`}, {Host: "/" + strings.TrimSuffix(vol, ":"), Agent: vol + `\`}}
		}
	})
	config := f.files(map[string]string{"config/config.yml": "app:\n  dashboard_url: https://pangolin.example.com\n", "config/db/db.sqlite": "sqlite-bytes", "config/letsencrypt/acme.json": "{}"})
	configPath := filepath.Join(config, "config")
	component := func(name, image string, mounts ...map[string]any) map[string]any {
		if mounts == nil {
			mounts = []map[string]any{}
		}
		return map[string]any{"Id": strings.Repeat("c", 64), "Names": []string{"/" + name}, "Image": image, "ImageID": "sha256:" + strings.Repeat("d", 64), "State": "running", "Status": "Up 1 hour",
			"Labels": map[string]string{"com.docker.compose.project": "pangolin", "com.docker.compose.service": name}, "Ports": []any{}, "Mounts": mounts,
			"NetworkSettings": map[string]any{"Networks": map[string]any{"pangolin": map[string]string{"IPAddress": "172.30.0.2"}}}}
	}
	running := []any{
		component("pangolin", "fosrl/pangolin:1.24.0", map[string]any{"Type": "bind", "Source": configPath, "Destination": "/app/config"}),
		component("gerbil", "fosrl/gerbil:1.2.1"),
		component("traefik", "traefik:latest"),
	}
	f.mu.Lock()
	f.docker = func(w http.ResponseWriter, r *http.Request) {
		p := dockerVersion.ReplaceAllString(r.URL.Path, "")
		switch {
		case p == "/version":
			json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.45"})
		case strings.HasPrefix(p, "/containers/json"):
			f.mu.Lock()
			defer f.mu.Unlock()
			json.NewEncoder(w).Encode(running)
		default:
			json.NewEncoder(w).Encode(map[string]any{"Volumes": []any{}})
		}
	}
	f.mu.Unlock()
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "pangolin-backups", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "repo")}, "password": "p"}, 200))
	helper := map[string]any{"command": os.Args[0], "args": []string{"-test.run=TestDockerHelperProcess", "--"}}
	plan := func(body map[string]any, want int) pangolin.Protection {
		var out pangolin.Protection
		json.Unmarshal(f.call("POST", "/api/pangolin/protection/plan", body, want), &out)
		return out
	}
	base := map[string]any{"environmentId": f.server, "configPath": configPath, "repositoryId": repo, "docker": helper}
	for _, bad := range []map[string]any{
		{"environmentId": f.server, "configPath": "config", "repositoryId": repo},
		{"environmentId": f.server, "configPath": configPath, "repositoryId": repo, "database": "mysql"},
		{"environmentId": f.server, "configPath": configPath, "repositoryId": repo, "database": "postgres"},
		{"environmentId": f.server, "repositoryId": repo},
	} {
		plan(bad, 400)
	}
	recipe := plan(base, 200)
	roles := map[string]string{}
	for _, c := range recipe.Components {
		roles[c.Container] = c.Role + " " + c.Image
	}
	if len(recipe.Components) != 3 || roles["pangolin"] != "pangolin fosrl/pangolin:1.24.0" || roles["gerbil"] != "gerbil fosrl/gerbil:1.2.1" || roles["traefik"] != "traefik traefik:latest" {
		t.Fatalf("components %+v", recipe.Components)
	}
	if len(recipe.Warnings) != 1 || !strings.Contains(recipe.Warnings[0], "traefik runs traefik:latest, a moving tag") {
		t.Fatalf("warnings %+v", recipe.Warnings)
	}

	// The recipe is a backup policy, reviewed and saved through the usual
	// API, then run by the real agent.
	log := filepath.Join(f.dir, "docker.log")
	policy := recipe.Policy
	policy["env"] = map[string]string{"DOCKER_HELPER": "1", "DOCKER_LOG": log}
	id := idFrom(f.call("POST", "/api/backup-policies", policy, 200))
	f.call("PUT", "/api/backup-gate", map[string]any{"mode": "block", "maxAgeHours": 24, "copies": 1, "verifyDays": 7, "version": 1}, 200)
	gate := func() (bool, string) {
		var g struct {
			Passed    bool
			Resources []struct{ Name, Reason string }
		}
		json.Unmarshal(f.call("POST", "/api/backup-gate/check", map[string]string{"environmentId": f.server, "kind": "container", "target": "pangolin"}, 200), &g)
		reasons := []string{}
		for _, r := range g.Resources {
			reasons = append(reasons, r.Name+": "+r.Reason)
		}
		return g.Passed, strings.Join(reasons, "; ")
	}
	if passed, why := gate(); passed || !strings.Contains(why, "Never backed up") {
		t.Fatalf("gate before backup %v %s", passed, why)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+id+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("protection backup %s:\n%s", state, output)
	}
	calls, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	order := []string{}
	for _, l := range lines {
		order = append(order, strings.Fields(l)[0])
	}
	if strings.Join(order, ",") != "pause,inspect,unpause" || lines[0] != "pause pangolin" || lines[2] != "unpause pangolin" || !strings.Contains(lines[1], "gerbil pangolin traefik") {
		t.Fatalf("docker calls %q", lines)
	}
	var page struct {
		Items []struct{ ID, Source string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots?policy="+id, nil, 200), &page)
	sources := map[string]string{}
	for _, s := range page.Items {
		sources[s.Source] = s.ID
	}
	if sources["pangolin-config"] == "" || sources["pangolin-versions"] == "" {
		t.Fatalf("snapshots %+v", page.Items)
	}
	// A backup alone is not enough for the gate; a passed restore test is.
	if passed, why := gate(); passed || !strings.Contains(why, "Not verified") {
		t.Fatalf("gate before verification %v %s", passed, why)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+sources["pangolin-config"]+"/restore-test", map[string]any{"environmentId": f.server}, 202)); state != "succeeded" {
		t.Fatalf("restore test %s:\n%s", state, output)
	}
	if passed, why := gate(); !passed {
		t.Fatalf("gate after verified backup: %s", why)
	}

	// Inventory exports are evidence, and WeManageIt warns when it is only
	// reached through this Pangolin.
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	manage := "manage.example.com"
	p.Resources = []*pangolintest.Resource{{ResourceID: 1, NiceID: "wemanageit", Name: "WeManageIt", Mode: "http", FullDomain: &manage, SSO: true, Enabled: true, Org: "acme"}}
	p.Unlock()
	conn := newPangolinConnection(f, p, "Edge", "org-key", nil)
	f.call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	var export pangolin.Export
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+conn+"/export", nil, 200), &export)
	if export.Kind != "configuration-evidence" || !strings.Contains(export.Note, "It is not a backup") || len(export.Inventory.Resources) != 1 {
		t.Fatalf("export %+v", export)
	}
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/authentication/settings", nil, 200), &settings)
	settings["publicUrl"] = "https://manage.example.com"
	f.call("PUT", "/api/authentication/settings", settings, 200)
	body := map[string]any{"connectionId": conn}
	for k, v := range base {
		body[k] = v
	}
	if recipe = plan(body, 200); !strings.Contains(strings.Join(recipe.Warnings, "|"), "WeManageIt itself is reached through this Pangolin (manage.example.com)") {
		t.Fatalf("recovery path warnings %+v", recipe.Warnings)
	}
}
