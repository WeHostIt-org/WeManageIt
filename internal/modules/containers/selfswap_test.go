package containers

import (
	"encoding/json"
	"reflect"
	"testing"
)

// An upgrade keeps what the container was created with, Compose labels
// included, and lets the new image supply its own defaults.
func TestUpgradeConfigFollowsNewImage(t *testing.T) {
	var old inspection
	if err := json.Unmarshal([]byte(`{"Id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Name":"/wemanageit-app-1","Image":"sha256:old",
 "Config":{"Image":"registry.example/wemanageit/server:latest","Hostname":"aaaaaaaaaaaa","Env":["DATABASE_HOST=db:5432","PATH=/usr/bin","LISTEN_ADDR=0.0.0.0:8080"],
  "Entrypoint":["/sbin/tini","--","/app/wemanageit"],"Healthcheck":{"Test":["CMD","old"]},"ExposedPorts":{"8080/tcp":{}},"Volumes":{"/data":{}},
  "Labels":{"com.docker.compose.project":"wemanageit","com.docker.compose.service":"app","org.opencontainers.image.version":"1.4.0"}},
 "HostConfig":{"RestartPolicy":{"Name":"unless-stopped"},"NetworkMode":"wemanageit_default","Binds":["/var/run/docker.sock:/var/run/docker.sock"],
  "Mounts":[{"Type":"volume","Source":"wemanageit_app-data","Target":"/data"}],"PortBindings":{"8080/tcp":[{"HostPort":"9387"}]}},
 "Mounts":[{"Type":"volume","Name":"wemanageit_app-data","Destination":"/data","RW":true},{"Type":"volume","Name":"anon123","Destination":"/cache","RW":true}],
 "NetworkSettings":{"Networks":{"wemanageit_default":{"Aliases":["wemanageit-app-1","app","aaaaaaaaaaaa"]}}},"State":{"Running":true}}`), &old); err != nil {
		t.Fatal(err)
	}
	defaults := map[string]any{
		"Env":          []any{"PATH=/usr/bin", "LISTEN_ADDR=0.0.0.0:8080"},
		"Entrypoint":   []any{"/sbin/tini", "--", "/app/wemanageit"},
		"Healthcheck":  map[string]any{"Test": []any{"CMD", "old"}},
		"ExposedPorts": map[string]any{"8080/tcp": map[string]any{}},
		"Volumes":      map[string]any{"/data": map[string]any{}},
		"Labels":       map[string]any{"org.opencontainers.image.version": "1.4.0"},
	}
	cfg := upgradeConfig(&old, defaults, "registry.example/wemanageit/server:latest")
	if cfg["Image"] != "registry.example/wemanageit/server:latest" {
		t.Errorf("image %v", cfg["Image"])
	}
	if !reflect.DeepEqual(cfg["Env"], []string{"DATABASE_HOST=db:5432"}) {
		t.Errorf("env %v", cfg["Env"])
	}
	for _, key := range []string{"Entrypoint", "Healthcheck", "Hostname"} {
		if _, ok := cfg[key]; ok {
			t.Errorf("%s should come from the new image: %v", key, cfg[key])
		}
	}
	labels := cfg["Labels"].(map[string]any)
	if labels["com.docker.compose.service"] != "app" || labels["org.opencontainers.image.version"] != nil {
		t.Errorf("labels %v", labels)
	}
	host := cfg["HostConfig"].(map[string]any)
	if host["RestartPolicy"].(map[string]any)["Name"] != "unless-stopped" || len(host["Binds"].([]any)) != 1 {
		t.Errorf("host config %v", host)
	}
	mounts := host["Mounts"].([]any)
	if len(mounts) != 2 || mounts[1].(map[string]any)["Source"] != "anon123" {
		t.Errorf("anonymous volume not kept: %v", mounts)
	}
	endpoint := cfg["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any)["wemanageit_default"].(map[string]any)
	if !reflect.DeepEqual(endpoint["Aliases"], []string{"wemanageit-app-1", "app"}) {
		t.Errorf("aliases %v", endpoint["Aliases"])
	}
}
