package server

import (
	"encoding/base64"
	"strings"
	"testing"
)

// TestSwarmConfigsAndSecrets covers WMI-0076–WMI-0081: configs and secrets
// with labels and template drivers, attached to services as files, and
// rotated onto the services that use them.
func TestSwarmConfigsAndSecrets(t *testing.T) {
	f := newSwarmFixture(t)
	configs, secrets := f.path("/configs"), f.path("/secrets")
	f.call(f.viewer, "POST", configs, map[string]any{"name": "app_config", "data": "a: 1"}, 403)
	for _, bad := range []map[string]any{
		{"name": "bad name", "data": "x"},
		{"name": "app_config", "data": ""},
		{"name": "app_config", "data": "x", "templating": "Bad Driver"},
		{"name": "app_config", "data": "x", "driver": "vault"},
		{"name": "app_config", "data": "x", "labels": map[string]string{"bad key": "x"}},
	} {
		f.call(f.admin, "POST", configs, bad, 400)
	}
	f.call(f.admin, "POST", configs, map[string]any{"name": "app_config", "data": "listen: {{ env \"PORT\" }}", "labels": map[string]string{"team": "shop"}, "templating": "golang"}, 201)
	f.call(f.admin, "POST", configs, map[string]any{"name": "app_config", "data": "again"}, 409)
	created := f.s.seen("POST /configs/create")
	if !strings.Contains(created[0], `"Templating":{"Name":"golang"}`) || !strings.Contains(created[0], base64.StdEncoding.EncodeToString([]byte(`listen: {{ env "PORT" }}`))) || !strings.Contains(created[0], `"team":"shop"`) {
		t.Fatalf("config create %s", created[0])
	}
	f.call(f.admin, "POST", secrets, map[string]any{"name": "db_password", "data": "hunter2-long", "labels": map[string]string{"rotate": "monthly"}}, 201)
	f.call(f.admin, "POST", secrets, map[string]any{"name": "vaulted", "driver": "vault-plugin:latest", "driverOptions": map[string]string{"path": "kv/db"}}, 201)
	if req := f.s.seen("POST /secrets/create"); !strings.Contains(req[1], `"Driver":{"Name":"vault-plugin:latest","Options":{"path":"kv/db"}}`) || strings.Contains(req[1], `"Data"`) {
		t.Fatalf("driver secret %s", req[1])
	}

	// Services take configs and secrets as files.
	f.call(f.admin, "POST", f.path("/services"), map[string]any{"name": "api", "image": "shop/api:1",
		"configs": []map[string]any{{"name": "app_config", "target": "/etc/app.yaml", "mode": "0440", "uid": "1000"}},
		"secrets": []map[string]any{{"name": "db_password"}}}, 201)
	svc := f.s.seen("POST /services/create")[0]
	for _, want := range []string{`"ConfigName":"app_config"`, `"Name":"/etc/app.yaml"`, `"Mode":288`, `"UID":"1000"`, `"SecretName":"db_password"`, `"Name":"db_password"`} {
		if !strings.Contains(svc, want) {
			t.Fatalf("service lacks %s: %s", want, svc)
		}
	}
	var detail struct {
		Input struct {
			Configs, Secrets []struct{ Name, Target, Mode string }
		}
	}
	f.decode(f.call(f.viewer, "GET", f.path("/services/api"), nil, 200), &detail)
	if detail.Input.Configs[0].Name != "app_config" || detail.Input.Configs[0].Mode != "0440" || detail.Input.Secrets[0].Target != "db_password" {
		t.Fatalf("service detail %+v", detail.Input)
	}

	type object struct {
		ID, Name, Base, Templating, Driver string
		Labels                             map[string]string
		UsedBy                             []string
		Data                               *string
		Version                            int
	}
	var list []object
	f.decode(f.call(f.viewer, "GET", configs, nil, 200), &list)
	if len(list) != 1 || list[0].Base != "app_config" || list[0].Templating != "golang" || list[0].UsedBy[0] != "api" || list[0].Data != nil {
		t.Fatalf("configs %+v", list)
	}
	var one object
	f.decode(f.call(f.viewer, "GET", configs+"/app_config", nil, 200), &one)
	if one.Data == nil || *one.Data != `listen: {{ env "PORT" }}` {
		t.Fatalf("config %+v", one)
	}
	if raw := string(f.call(f.viewer, "GET", secrets+"/db_password", nil, 200)); strings.Contains(raw, "hunter2") || strings.Contains(raw, `"data"`) {
		t.Fatalf("secret read %s", raw)
	}
	f.decode(f.call(f.viewer, "GET", secrets, nil, 200), &list)
	if len(list) != 2 || list[0].UsedBy[0] != "api" || list[1].Driver != "vault-plugin:latest" {
		t.Fatalf("secrets %+v", list)
	}

	// Labels are the only change; stack and rotation labels stay.
	f.s.mu.Lock()
	for _, c := range f.s.configs {
		c["Spec"].(map[string]any)["Labels"].(map[string]any)["com.docker.stack.namespace"] = "shop"
	}
	f.s.mu.Unlock()
	f.call(f.viewer, "PUT", configs+"/app_config", map[string]any{"labels": map[string]string{"team": "web"}}, 403)
	f.call(f.admin, "PUT", configs+"/app_config", map[string]any{"labels": map[string]string{"team": "web"}, "version": 9}, 409)
	f.call(f.admin, "PUT", configs+"/app_config", map[string]any{"labels": map[string]string{"team": "web"}}, 200)
	f.decode(f.call(f.viewer, "GET", configs+"/app_config", nil, 200), &one)
	if one.Labels["team"] != "web" || one.Labels["com.docker.stack.namespace"] != "shop" {
		t.Fatalf("labels %+v", one.Labels)
	}

	// In use: refused.
	if msg := string(f.call(f.admin, "DELETE", configs+"/app_config", nil, 409)); !strings.Contains(msg, "in use") {
		t.Fatal(msg)
	}

	// Rotation creates the next version, moves the service, removes the old.
	type rotation struct {
		ID, Name, Retained string
		Updated            []string
		Failed             map[string]string
		Removed            bool
	}
	var rot rotation
	f.call(f.viewer, "POST", configs+"/app_config/rotate", map[string]any{"data": "listen: 9090"}, 403)
	f.call(f.admin, "POST", configs+"/app_config/rotate", map[string]any{"data": ""}, 400)
	f.decode(f.call(f.admin, "POST", configs+"/app_config/rotate", map[string]any{"data": "listen: 9090", "removeOld": true}, 200), &rot)
	if rot.Name != "app_config.v2" || len(rot.Updated) != 1 || rot.Updated[0] != "api" || len(rot.Failed) != 0 || !rot.Removed {
		t.Fatalf("rotation %+v", rot)
	}
	update := f.s.seen("POST /services/")
	last := update[len(update)-1]
	if !strings.Contains(last, `"ConfigID":"`+rot.ID+`"`) || !strings.Contains(last, `"ConfigName":"app_config.v2"`) || !strings.Contains(last, `"Name":"/etc/app.yaml"`) {
		t.Fatalf("service update %s", last)
	}
	f.decode(f.call(f.viewer, "GET", configs, nil, 200), &list)
	if len(list) != 1 || list[0].Name != "app_config.v2" || list[0].Base != "app_config" || list[0].Labels["io.wemanageit.rotation.base"] != "app_config" ||
		list[0].Labels["com.docker.stack.namespace"] != "shop" || list[0].Templating != "golang" || list[0].UsedBy[0] != "api" {
		t.Fatalf("rotated %+v", list)
	}
	f.decode(f.call(f.admin, "POST", configs+"/app_config.v2/rotate", map[string]any{"data": "listen: 9091", "removeOld": true}, 200), &rot)
	if rot.Name != "app_config.v3" {
		t.Fatalf("second rotation %+v", rot)
	}

	// A secret kept for rollback; one held by a driver is rotated there.
	f.decode(f.call(f.admin, "POST", secrets+"/db_password/rotate", map[string]any{"data": "correct-horse"}, 200), &rot)
	if rot.Name != "db_password.v2" || rot.Removed || !strings.Contains(rot.Retained, "Kept db_password") || rot.Updated[0] != "api" {
		t.Fatalf("secret rotation %+v", rot)
	}
	f.call(f.admin, "POST", secrets+"/vaulted/rotate", map[string]any{"data": "x"}, 409)
	f.decode(f.call(f.viewer, "GET", secrets, nil, 200), &list)
	if len(list) != 3 || len(list[0].UsedBy)+len(list[1].UsedBy) != 1 {
		t.Fatalf("secrets after rotation %+v", list)
	}
	f.call(f.admin, "DELETE", secrets+"/db_password", nil, 200)
	f.call(f.admin, "DELETE", secrets+"/db_password", nil, 404)
}
