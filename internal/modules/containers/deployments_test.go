package containers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func exampleInspection(t *testing.T) *inspection {
	t.Helper()
	var in inspection
	err := json.Unmarshal([]byte(`{"Id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Name":"/service","Image":"sha256:original","Config":{"Image":"nginx:alpine","Hostname":"aaaaaaaaaaaa","Env":["SECRET=retained"],"Cmd":["nginx","-g","daemon off;"],"Entrypoint":["/entrypoint"],"User":"1000","Healthcheck":{"Test":["CMD","true"]},"Labels":{"team":"ops"},"Volumes":{"/data":{}}},"HostConfig":{"RestartPolicy":{"Name":"on-failure","MaximumRetryCount":5},"NetworkMode":"appnet","Memory":1048576,"CapDrop":["ALL"],"PortBindings":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8080"}]}},"Mounts":[{"Type":"volume","Name":"existing-anonymous-volume","Destination":"/data","RW":true}],"NetworkSettings":{"Networks":{"appnet":{"NetworkID":"runtime","EndpointID":"runtime","IPAddress":"10.0.0.2","Aliases":["service","aaaaaaaaaaaa"],"IPAMConfig":null}}},"State":{"Running":true}}`), &in)
	if err != nil {
		t.Fatal(err)
	}
	return &in
}
func TestReplacementPreservesUneditedConfiguration(t *testing.T) {
	old := exampleInspection(t)
	form, err := inputFromInspection(old)
	if err != nil {
		t.Fatal(err)
	}
	form.Image = "nginx:new"
	cfg, err := replacementConfig(old, form)
	if err != nil {
		t.Fatal(err)
	}
	host := object(cfg["HostConfig"])
	if !reflect.DeepEqual(cfg["Healthcheck"], old.Config["Healthcheck"]) || cfg["User"] != "1000" || !reflect.DeepEqual(cfg["Entrypoint"], old.Config["Entrypoint"]) || host["Memory"] != float64(1048576) || !reflect.DeepEqual(host["RestartPolicy"], old.HostConfig["RestartPolicy"]) {
		t.Fatal("advanced configuration lost")
	}
	if _, ok := cfg["Hostname"]; ok {
		t.Fatal("runtime hostname copied")
	}
	mounts := host["Mounts"].([]any)
	if object(mounts[0])["Source"] != "existing-anonymous-volume" {
		t.Fatal("volume data would be lost")
	}
	network := object(object(cfg["NetworkingConfig"])["EndpointsConfig"])
	endpoint := object(network["appnet"])
	if endpoint["IPAddress"] != nil || endpoint["EndpointID"] != nil || !reflect.DeepEqual(endpoint["Aliases"], []string{"service"}) {
		t.Fatalf("runtime networking copied: %v", endpoint)
	}
	if old.HostConfig["Mounts"] != nil {
		t.Fatal("original snapshot mutated")
	}
	form.Env = []string{"NEW=value"}
	form.Command = []string{"sleep", "60"}
	form.Restart = "no"
	form.Ports = []Port{{Host: 9090, Container: 90, Bind: "0.0.0.0", Protocol: "udp"}}
	form.Mounts = []Mount{{Type: "bind", Source: "/srv/data", Target: "/data", ReadOnly: true}}
	form.Network = "newnet"
	form.Labels = map[string]string{"owner": "new"}
	cfg, err = replacementConfig(old, form)
	if err != nil {
		t.Fatal(err)
	}
	host = object(cfg["HostConfig"])
	if cfg["Image"] != "nginx:new" || !reflect.DeepEqual(cfg["Cmd"], form.Command) || host["NetworkMode"] != "newnet" || object(cfg["Labels"])["team"] != nil {
		t.Fatal("edited fields were not applied")
	}
}
func TestRejectUnsafeReplacement(t *testing.T) {
	for _, kind := range []string{"compose", "swarm", "auto-remove", "paused", "multi-network", "multiline"} {
		t.Run(kind, func(t *testing.T) {
			old := exampleInspection(t)
			switch kind {
			case "compose":
				old.Config["Labels"] = map[string]any{"com.docker.compose.project": "stack"}
			case "swarm":
				old.Config["Labels"] = map[string]any{"com.docker.swarm.service.name": "service"}
			case "auto-remove":
				old.HostConfig["AutoRemove"] = true
			case "paused":
				old.State.Paused = true
			case "multi-network":
				old.NetworkSettings.Networks["other"] = map[string]any{}
			case "multiline":
				old.Config["Env"] = []string{"A=line1\nline2"}
			}
			if _, err := inputFromInspection(old); err == nil {
				t.Fatal("unsupported replacement accepted")
			}
		})
	}
	old := exampleInspection(t)
	before := revision(old)
	old.State.Running = false
	if revision(old) == before {
		t.Fatal("state changes not detected")
	}
}
func TestExpandedCreateValidation(t *testing.T) {
	form := CreateInput{Name: "service", Image: "nginx", Restart: "no", Ports: []Port{{Host: 8080, Container: 80, Bind: "::1", Protocol: "tcp"}, {Host: 8081, Container: 80, Bind: "127.0.0.1", Protocol: "tcp"}}, Mounts: []Mount{{Type: "bind", Source: "/srv/data", Target: "/data", ReadOnly: true}}, Labels: map[string]string{"team": "ops"}}
	cfg, err := BuildConfig(form)
	if err != nil {
		t.Fatal(err)
	}
	ports := object(object(cfg["HostConfig"])["PortBindings"])["80/tcp"].([]map[string]string)
	if len(ports) != 2 {
		t.Fatal("duplicate container port binding overwritten")
	}
	form.Mounts = append(form.Mounts, form.Mounts[0])
	if _, err = BuildConfig(form); err == nil {
		t.Fatal("duplicate mount accepted")
	}
	form.Mounts = nil
	form.Labels = map[string]string{"com.docker.compose.project": "spoof"}
	if _, err = BuildConfig(form); err == nil {
		t.Fatal("orchestrator label accepted")
	}
}
func TestContainerMutationExclusion(t *testing.T) {
	m := &Module{}
	unlock, ok := m.tryMutation("https://engine/")
	if !ok {
		t.Fatal("initial lock failed")
	}
	if _, ok = m.tryMutation("https://engine"); ok {
		t.Fatal("overlap allowed")
	}
	other, ok := m.tryMutation("https://other")
	if !ok {
		t.Fatal("unrelated engine blocked")
	}
	other()
	unlock()
	unlock, ok = m.tryMutation("https://engine")
	if !ok {
		t.Fatal("lock not released")
	}
	unlock()
}
func TestReplacementExecutionAndRecovery(t *testing.T) {
	for _, mode := range []string{"success", "create-failure", "start-failure", "cancel", "recovery-failure", "stopped"} {
		t.Run(mode, func(t *testing.T) {
			old := exampleInspection(t)
			form, _ := inputFromInspection(old)
			cfg, _ := replacementConfig(old, form)
			if mode == "stopped" {
				old.State.Running = false
				form.Start = false
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			const candidate = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			var mu sync.Mutex
			var calls []string
			currentName := old.Name
			running := old.State.Running
			restart := "on-failure"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, r.Method+" "+r.URL.Path)
				switch {
				case r.URL.Path == "/containers/create":
					if mode == "create-failure" {
						http.Error(w, `{"message":"bad image"}`, 404)
						return
					}
					fmt.Fprintf(w, `{"Id":%q}`, candidate)
				case r.Method == "DELETE":
					if strings.Contains(r.URL.Path, old.ID) {
						t.Error("original deleted")
					}
					if r.URL.Query().Get("v") != "false" || r.URL.Query().Get("force") != "false" {
						t.Error("unsafe removal")
					}
					if mode == "recovery-failure" {
						http.Error(w, `{"message":"cannot remove"}`, 500)
						return
					}
					w.WriteHeader(204)
				case r.URL.Path == "/containers/"+old.ID+"/update":
					var body map[string]any
					_ = json.NewDecoder(r.Body).Decode(&body)
					restart = stringValue(object(body["RestartPolicy"])["Name"])
					fmt.Fprint(w, `{}`)
				case r.URL.Path == "/containers/"+old.ID+"/stop":
					running = false
					w.WriteHeader(204)
				case r.URL.Path == "/containers/"+old.ID+"/rename":
					currentName = "/" + r.URL.Query().Get("name")
					w.WriteHeader(204)
				case r.URL.Path == "/containers/"+old.ID+"/json":
					copy := *old
					copy.Name = currentName
					copy.State.Running = running
					_ = json.NewEncoder(w).Encode(copy)
				case r.URL.Path == "/containers/"+old.ID+"/start":
					running = true
					w.WriteHeader(204)
				case r.URL.Path == "/containers/"+candidate+"/start":
					if mode == "cancel" {
						cancel()
						return
					}
					if mode == "start-failure" || mode == "recovery-failure" {
						http.Error(w, `{"message":"port conflict"}`, 500)
						return
					}
					w.WriteHeader(204)
				default:
					w.WriteHeader(204)
				}
			}))
			defer srv.Close()
			e := &Engine{HTTP: srv.Client(), Base: srv.URL}
			var output bytes.Buffer
			err := runContainer(ctx, e, containerExecution{Input: form, Original: old, Config: cfg}, &output)
			mu.Lock()
			defer mu.Unlock()
			if mode == "success" || mode == "stopped" {
				if err != nil {
					t.Fatal(err)
				}
				if running || restart != "no" || !strings.HasPrefix(currentName, "/wmi-backup-") {
					t.Fatal("backup not safely retained")
				}
				if !strings.Contains(output.String(), "Replacement completed") {
					t.Fatal("no result")
				}
			} else {
				if err == nil {
					t.Fatal("failure not surfaced")
				}
				if mode == "start-failure" || mode == "cancel" {
					if !running || currentName != "/service" || restart != "on-failure" {
						t.Fatalf("recovery failed: %s", output.String())
					}
					if !strings.Contains(output.String(), "Recovery completed") {
						t.Fatal(output.String())
					}
				}
				if mode == "recovery-failure" && !strings.Contains(output.String(), "Recovery requires attention") {
					t.Fatal("missing recovery instructions")
				}
				if mode == "create-failure" && (len(calls) != 1 || !running) {
					t.Fatal("original touched before successful create")
				}
			}
		})
	}
}
func TestCreateStartFailureKeepsContainer(t *testing.T) {
	var deletes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			deletes++
		}
		if r.URL.Path == "/containers/create" {
			fmt.Fprint(w, `{"Id":"bbbbbbbbbbbb"}`)
			return
		}
		http.Error(w, `{"message":"cannot start"}`, 500)
	}))
	defer srv.Close()
	err := runContainer(context.Background(), &Engine{HTTP: srv.Client(), Base: srv.URL}, containerExecution{Input: CreateInput{Name: "service", Start: true}, Config: map[string]any{}}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "was created") || deletes != 0 {
		t.Fatal("partial creation result hidden", err)
	}
}

func TestStructuredAnonymousVolumeRetainsData(t *testing.T) {
	old := exampleInspection(t)
	old.HostConfig["Mounts"] = []any{map[string]any{"Type": "volume", "Source": "", "Target": "/data", "VolumeOptions": map[string]any{"NoCopy": true}}}
	input, err := inputFromInspection(old)
	if err != nil {
		t.Fatal(err)
	}
	config, err := replacementConfig(old, input)
	if err != nil {
		t.Fatal(err)
	}
	mounts := object(config["HostConfig"])["Mounts"].([]any)
	if object(mounts[0])["Source"] != "existing-anonymous-volume" || object(object(mounts[0])["VolumeOptions"])["NoCopy"] != true {
		t.Fatal("anonymous source or mount options lost")
	}
}

func TestLegacyAnonymousVolumeRetainsData(t *testing.T) {
	old := exampleInspection(t)
	old.HostConfig["Binds"] = []string{"/data"}
	input, _ := inputFromInspection(old)
	config, err := replacementConfig(old, input)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stringsValue(object(config["HostConfig"])["Binds"]), []string{"existing-anonymous-volume:/data"}) {
		t.Fatal("legacy anonymous volume lost")
	}
}
func TestDockerIdempotentStartStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotModified) }))
	defer srv.Close()
	engine := &Engine{HTTP: srv.Client(), Base: srv.URL}
	for _, path := range []string{"/containers/aaaaaaaaaaaa/start", "/containers/aaaaaaaaaaaa/stop?t=10"} {
		if _, err := engine.Call(context.Background(), "POST", path, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engine.Call(context.Background(), "POST", "/containers/aaaaaaaaaaaa/rename", nil); err == nil {
		t.Fatal("unexpected 304 accepted")
	}
}
