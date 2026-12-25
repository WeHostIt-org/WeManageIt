package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// fakeSwarm is the shared state of a Docker Swarm; each manager engine
// serves it through swarmManager.
type fakeSwarm struct {
	mu       sync.Mutex
	cluster  string
	nodes    map[string]map[string]any
	services map[string]map[string]any
	tasks    []map[string]any
	configs  map[string]map[string]any
	secrets  map[string]map[string]any
	networks map[string]map[string]any
	volumes  map[string]map[string]any
	logs     map[string]string
	requests []string
	serial   int
}

func newFakeSwarm(cluster string) *fakeSwarm {
	return &fakeSwarm{cluster: cluster, nodes: map[string]map[string]any{}, services: map[string]map[string]any{}, configs: map[string]map[string]any{},
		secrets: map[string]map[string]any{}, networks: map[string]map[string]any{}, volumes: map[string]map[string]any{}, logs: map[string]string{}}
}

// addNode adds a node; managers are reachable unless state is down.
func (s *fakeSwarm) addNode(id, hostname, role, state string, leader bool) {
	n := map[string]any{"ID": id, "Version": map[string]any{"Index": 1},
		"Spec":        map[string]any{"Name": "", "Role": role, "Availability": "active", "Labels": map[string]any{}},
		"Description": map[string]any{"Hostname": hostname, "Platform": map[string]any{"OS": "linux", "Architecture": "x86_64"}, "Resources": map[string]any{"NanoCPUs": 2e9, "MemoryBytes": 4 << 30}, "Engine": map[string]any{"EngineVersion": "27.3.1"}},
		"Status":      map[string]any{"State": state, "Addr": "10.0.0." + strconv.Itoa(len(s.nodes)+1)}}
	if role == "manager" {
		reach := "reachable"
		if state != "ready" {
			reach = "unreachable"
		}
		n["ManagerStatus"] = map[string]any{"Leader": leader, "Reachability": reach, "Addr": "10.0.0." + strconv.Itoa(len(s.nodes)+1) + ":2377"}
	}
	s.nodes[id] = n
}

func (s *fakeSwarm) id() string {
	s.serial++
	return fmt.Sprintf("obj%022d", s.serial)
}

func (s *fakeSwarm) seen(prefix string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, r := range s.requests {
		if strings.HasPrefix(r, prefix) {
			out = append(out, r)
		}
	}
	return out
}

// swarmManager is one manager node's engine.
type swarmManager struct {
	s      *fakeSwarm
	node   string
	worker bool
	// down is set by a test while Core's own checks ask the engine.
	down atomic.Bool
	// cluster overrides the Swarm's ID (a manager of another Swarm).
	cluster string
}

func findSwarmObject(objects map[string]map[string]any, ref string, name func(map[string]any) string) map[string]any {
	if o, ok := objects[ref]; ok {
		return o
	}
	for _, o := range objects {
		if name(o) == ref {
			return o
		}
	}
	return nil
}

func specName(o map[string]any) string {
	n, _ := o["Spec"].(map[string]any)["Name"].(string)
	return n
}

func (m *swarmManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s := m.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.down.Load() {
		w.WriteHeader(500)
		fmt.Fprint(w, `{"message":"engine down"}`)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	body, _ := io.ReadAll(r.Body)
	s.requests = append(s.requests, r.Method+" "+path+"?"+r.URL.RawQuery+" "+string(body))
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"message":%q}`, message)
	}
	write := func(v any) { json.NewEncoder(w).Encode(v) }
	parts := strings.Split(strings.Trim(path, "/"), "/")
	q := r.URL.Query()
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47","Version":"27.3.1"}`)
	case path == "/info":
		cluster := s.cluster
		if m.cluster != "" {
			cluster = m.cluster
		}
		managers := 0
		for _, n := range s.nodes {
			if n["ManagerStatus"] != nil {
				managers++
			}
		}
		write(map[string]any{"Swarm": map[string]any{"NodeID": m.node, "NodeAddr": "10.0.0.1", "LocalNodeState": "active", "ControlAvailable": !m.worker,
			"Nodes": len(s.nodes), "Managers": managers, "Cluster": map[string]any{"ID": cluster, "Spec": map[string]any{"Name": "default"}},
			"RemoteManagers": []any{map[string]any{"NodeID": m.node, "Addr": "10.0.0.1:2377"}}}})
	case path == "/swarm":
		write(map[string]any{"ID": s.cluster, "JoinTokens": map[string]any{"Worker": "SWMTKN-1-worker", "Manager": "SWMTKN-1-manager"}})
	case path == "/nodes":
		list := []any{}
		for _, n := range s.nodes {
			list = append(list, n)
		}
		write(list)
	case parts[0] == "nodes" && len(parts) >= 2:
		n := findSwarmObject(s.nodes, parts[1], func(o map[string]any) string { return o["Description"].(map[string]any)["Hostname"].(string) })
		if n == nil {
			fail(404, "node "+parts[1]+" not found")
			return
		}
		switch {
		case r.Method == "GET":
			write(n)
		case r.Method == "DELETE":
			if n["Spec"].(map[string]any)["Role"] == "manager" {
				fail(400, "node is a manager")
				return
			}
			delete(s.nodes, n["ID"].(string))
		case len(parts) == 3 && parts[2] == "update":
			if q.Get("version") != strconv.Itoa(n["Version"].(map[string]any)["Index"].(int)) {
				fail(500, "update out of sequence")
				return
			}
			var spec map[string]any
			json.Unmarshal(body, &spec)
			n["Spec"] = spec
			n["Version"] = map[string]any{"Index": n["Version"].(map[string]any)["Index"].(int) + 1}
		}
	case path == "/services/create":
		var spec map[string]any
		json.Unmarshal(body, &spec)
		if findSwarmObject(s.services, spec["Name"].(string), specName) != nil {
			fail(409, "rpc error: code = AlreadyExists desc = name conflicts with an existing object")
			return
		}
		id := s.id()
		s.services[id] = map[string]any{"ID": id, "Version": map[string]any{"Index": 1}, "Spec": spec, "CreatedAt": "2026-10-14T10:00:00Z", "UpdatedAt": "2026-10-14T10:00:00Z"}
		s.schedule(id)
		w.WriteHeader(201)
		write(map[string]any{"ID": id})
	case path == "/services" && r.Method == "GET":
		list := []any{}
		for id, svc := range s.services {
			out := map[string]any{}
			for k, v := range svc {
				out[k] = v
			}
			if r.URL.Query().Get("status") == "true" {
				running, desired := 0, 0
				for _, t := range s.tasks {
					if t["ServiceID"] == id && t["DesiredState"] == "running" {
						desired++
						if t["Status"].(map[string]any)["State"] == "running" {
							running++
						}
					}
				}
				out["ServiceStatus"] = map[string]any{"RunningTasks": running, "DesiredTasks": desired}
			}
			list = append(list, out)
		}
		write(list)
	case parts[0] == "services" && len(parts) >= 2:
		svc := findSwarmObject(s.services, parts[1], specName)
		if svc == nil {
			fail(404, "service "+parts[1]+" not found")
			return
		}
		id := svc["ID"].(string)
		switch {
		case r.Method == "GET" && len(parts) == 2:
			write(svc)
		case r.Method == "GET" && parts[2] == "logs":
			fmt.Fprint(w, s.logs[id])
		case r.Method == "DELETE":
			delete(s.services, id)
			kept := []map[string]any{}
			for _, t := range s.tasks {
				if t["ServiceID"] != id {
					kept = append(kept, t)
				}
			}
			s.tasks = kept
		case parts[2] == "update":
			if q.Get("version") != strconv.Itoa(svc["Version"].(map[string]any)["Index"].(int)) {
				fail(500, "update out of sequence")
				return
			}
			var spec map[string]any
			json.Unmarshal(body, &spec)
			if q.Get("rollback") == "previous" {
				prev, ok := svc["PreviousSpec"].(map[string]any)
				if !ok {
					fail(500, "service does not have a previous spec")
					return
				}
				spec = prev
			}
			svc["PreviousSpec"] = svc["Spec"]
			svc["Spec"] = spec
			svc["Version"] = map[string]any{"Index": svc["Version"].(map[string]any)["Index"].(int) + 1}
			s.schedule(id)
			write(map[string]any{"Warnings": []string{}})
		}
	case parts[0] == "configs" || parts[0] == "secrets":
		objects := s.configs
		if parts[0] == "secrets" {
			objects = s.secrets
		}
		switch {
		case len(parts) == 1 && r.Method == "GET":
			list := []any{}
			for _, o := range objects {
				out := map[string]any{"ID": o["ID"], "Version": o["Version"], "Spec": map[string]any{}, "CreatedAt": o["CreatedAt"]}
				for k, v := range o["Spec"].(map[string]any) {
					// Docker never returns secret data.
					if k != "Data" || parts[0] == "configs" {
						out["Spec"].(map[string]any)[k] = v
					}
				}
				list = append(list, out)
			}
			write(list)
		case len(parts) == 2 && parts[1] == "create":
			var spec map[string]any
			json.Unmarshal(body, &spec)
			if findSwarmObject(objects, spec["Name"].(string), specName) != nil {
				fail(409, "rpc error: code = AlreadyExists desc = "+parts[0]+" "+spec["Name"].(string)+" already exists")
				return
			}
			id := s.id()
			objects[id] = map[string]any{"ID": id, "Version": map[string]any{"Index": 1}, "Spec": spec, "CreatedAt": "2026-10-14T10:00:00Z"}
			w.WriteHeader(201)
			write(map[string]any{"ID": id})
		default:
			o := findSwarmObject(objects, parts[1], specName)
			if o == nil {
				fail(404, parts[0]+" "+parts[1]+" not found")
				return
			}
			switch {
			case r.Method == "GET":
				write(o)
			case r.Method == "DELETE":
				for _, svc := range s.services {
					cs := svc["Spec"].(map[string]any)["TaskTemplate"].(map[string]any)["ContainerSpec"].(map[string]any)
					key := map[string]string{"configs": "Configs", "secrets": "Secrets"}[parts[0]]
					refs, _ := cs[key].([]any)
					for _, ref := range refs {
						for _, v := range ref.(map[string]any) {
							if v == o["ID"] {
								fail(400, "rpc error: code = InvalidArgument desc = "+parts[0]+" '"+parts[1]+"' is in use by the following service: "+specName(svc))
								return
							}
						}
					}
				}
				delete(objects, o["ID"].(string))
			case len(parts) == 3 && parts[2] == "update":
				var spec map[string]any
				json.Unmarshal(body, &spec)
				o["Spec"].(map[string]any)["Labels"] = spec["Labels"]
				o["Version"] = map[string]any{"Index": o["Version"].(map[string]any)["Index"].(int) + 1}
			}
		}
	case path == "/networks" && r.Method == "GET":
		list := []any{}
		for _, n := range s.networks {
			list = append(list, n)
		}
		write(list)
	case path == "/networks/create":
		var in map[string]any
		json.Unmarshal(body, &in)
		if findSwarmObject(s.networks, in["Name"].(string), func(o map[string]any) string { return o["Name"].(string) }) != nil {
			fail(409, "network with name "+in["Name"].(string)+" already exists")
			return
		}
		id := s.id()
		in["Id"], in["Scope"], in["Containers"] = id, "swarm", map[string]any{}
		s.networks[id] = in
		w.WriteHeader(201)
		write(map[string]any{"Id": id})
	case parts[0] == "networks" && len(parts) == 2:
		n := findSwarmObject(s.networks, parts[1], func(o map[string]any) string { return o["Name"].(string) })
		if n == nil {
			fail(404, "network "+parts[1]+" not found")
			return
		}
		if r.Method == "DELETE" {
			if n["InUse"] == true {
				fail(403, "error while removing network: network "+n["Name"].(string)+" has active endpoints")
				return
			}
			delete(s.networks, n["Id"].(string))
			w.WriteHeader(204)
			return
		}
		write(n)
	case path == "/volumes" && r.Method == "GET":
		list := []any{}
		for _, v := range s.volumes {
			list = append(list, v)
		}
		write(map[string]any{"Volumes": list})
	case path == "/volumes/create":
		var in map[string]any
		json.Unmarshal(body, &in)
		name := in["Name"].(string)
		if s.volumes[name] != nil {
			fail(409, "volume "+name+" already exists")
			return
		}
		spec, _ := in["ClusterVolumeSpec"].(map[string]any)
		s.volumes[name] = map[string]any{"Name": name, "Driver": in["Driver"], "Labels": in["Labels"], "CreatedAt": "2026-10-14T10:00:00Z",
			"ClusterVolume": map[string]any{"ID": s.id(), "Version": map[string]any{"Index": 1}, "Spec": spec,
				"PublishStatus": []any{map[string]any{"NodeID": "w1", "State": "published"}}}}
		w.WriteHeader(201)
		write(s.volumes[name])
	case parts[0] == "volumes" && len(parts) == 2:
		v := s.volumes[parts[1]]
		if v == nil {
			fail(404, "get "+parts[1]+": no such volume")
			return
		}
		switch r.Method {
		case "GET":
			write(v)
		case "PUT":
			cv := v["ClusterVolume"].(map[string]any)
			if q.Get("version") != strconv.Itoa(cv["Version"].(map[string]any)["Index"].(int)) {
				fail(500, "update out of sequence")
				return
			}
			var in struct{ Spec map[string]any }
			json.Unmarshal(body, &in)
			cv["Spec"] = in.Spec
			cv["Version"] = map[string]any{"Index": cv["Version"].(map[string]any)["Index"].(int) + 1}
		case "DELETE":
			delete(s.volumes, parts[1])
			w.WriteHeader(204)
		}
	case parts[0] == "containers" && len(parts) == 3 && parts[2] == "json":
		if parts[1] != "legacy" {
			fail(404, "No such container: "+parts[1])
			return
		}
		write(map[string]any{"Id": fmt.Sprintf("%064d", 7), "Name": "/legacy", "Image": "sha256:abc",
			"Config":          map[string]any{"Image": "shop/legacy:1.4", "Env": []string{"MODE=prod"}, "Cmd": []string{"serve"}, "Labels": map[string]string{"team": "shop", "io.wemanageit.run-args": `["--memory","256m"]`}},
			"HostConfig":      map[string]any{"NetworkMode": "bridge", "RestartPolicy": map[string]any{"Name": "always"}, "PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostIp": "", "HostPort": "8088"}}}, "Memory": 268435456},
			"Mounts":          []any{map[string]any{"Type": "volume", "Name": "legacy-data", "Source": "/var/lib/docker/volumes/legacy-data/_data", "Destination": "/data", "RW": true}},
			"NetworkSettings": map[string]any{"Networks": map[string]any{"bridge": map[string]any{}}}, "State": map[string]any{"Running": true}})
	case path == "/tasks":
		var filters map[string][]string
		json.Unmarshal([]byte(q.Get("filters")), &filters)
		list := []any{}
		for _, t := range s.tasks {
			if len(filters["service"]) > 0 {
				svc := findSwarmObject(s.services, filters["service"][0], specName)
				if svc == nil || t["ServiceID"] != svc["ID"] {
					continue
				}
			}
			list = append(list, t)
		}
		write(list)
	default:
		fail(404, "page not found")
	}
}

// schedule replaces a service's tasks: replicas of it, or one per ready
// node when global, all running.
func (s *fakeSwarm) schedule(id string) {
	svc := s.services[id]
	spec := svc["Spec"].(map[string]any)
	kept := []map[string]any{}
	for _, t := range s.tasks {
		if t["ServiceID"] == id {
			t["DesiredState"] = "shutdown"
			t["Status"] = map[string]any{"State": "shutdown", "Timestamp": "2026-10-14T10:00:00Z", "Message": "shutdown"}
		}
		kept = append(kept, t)
	}
	s.tasks = kept
	replicas := 1
	mode, _ := spec["Mode"].(map[string]any)
	if rep, ok := mode["Replicated"].(map[string]any); ok {
		if n, ok := rep["Replicas"].(float64); ok {
			replicas = int(n)
		}
	}
	nodes := []string{}
	for nid, n := range s.nodes {
		if n["Status"].(map[string]any)["State"] == "ready" {
			nodes = append(nodes, nid)
		}
	}
	if _, global := mode["Global"]; global {
		replicas = len(nodes)
	}
	for i := 0; i < replicas; i++ {
		node := ""
		if len(nodes) > 0 {
			node = nodes[i%len(nodes)]
		}
		s.tasks = append(s.tasks, map[string]any{"ID": s.id(), "ServiceID": id, "Slot": i + 1, "NodeID": node, "DesiredState": "running",
			"Status": map[string]any{"State": "running", "Timestamp": "2026-10-14T10:01:00Z", "Message": "started", "ContainerStatus": map[string]any{"ContainerID": fmt.Sprintf("%064d", s.serial)}},
			"Spec":   spec["TaskTemplate"], "CreatedAt": "2026-10-14T10:00:00Z", "UpdatedAt": "2026-10-14T10:01:00Z"})
	}
}
