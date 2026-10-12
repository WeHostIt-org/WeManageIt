package containers

import "testing"

func TestParseSummary(t *testing.T) {
	inspect := []byte(`{"Id":"abc","Name":"/shop-api-1","Created":"2026-10-12T10:00:00Z","Image":"sha256:img",
 "State":{"Status":"running","ExitCode":0,"StartedAt":"2026-10-12T10:01:00Z","FinishedAt":"0001-01-01T00:00:00Z","Health":{"Status":"healthy"}},
 "RestartCount":2,"Config":{"Image":"shop/api:2","Env":["SECRET=x"],"Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"api","other":"y"}},
 "HostConfig":{"RestartPolicy":{"Name":"unless-stopped"},"NanoCpus":1500000000,"Memory":536870912},
 "NetworkSettings":{"Ports":{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"18080"}],"9000/udp":null},"Networks":{"shop_default":{"IPAddress":"172.20.0.5"},"edge":{"IPAddress":""}}},
 "Mounts":[{"Type":"bind","Source":"/srv/shop/config","Destination":"/config","RW":false},{"Type":"volume","Name":"shop_data","Source":"/var/lib/docker/volumes/shop_data/_data","Destination":"/data","RW":true}]}`)
	s, err := parseSummary(inspect, false)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "shop-api-1" || s.Image != "shop/api:2" || s.ImageID != "sha256:img" || s.Status != "Running · healthy" || s.RestartCount != 2 ||
		s.CPULimit != 1.5 || s.MemoryLimit != 536870912 || s.Project != "shop" || s.Service != "api" || s.StartedAt == nil || s.FinishedAt != nil {
		t.Fatalf("%+v", s)
	}
	if len(s.Ports) != 2 || s.Ports[0].Private != 8080 || s.Ports[0].Public != 18080 || s.Ports[1].Protocol != "udp" || s.Ports[1].Public != 0 {
		t.Fatalf("ports %+v", s.Ports)
	}
	if len(s.Networks) != 2 || s.Networks[0].Name != "edge" || s.Networks[1].IP != "172.20.0.5" {
		t.Fatalf("networks %+v", s.Networks)
	}
	// Host paths of bind mounts are for administrators; volume paths never show.
	if s.Mounts[0].Destination != "/config" || s.Mounts[0].Source != "" || !s.Mounts[0].ReadOnly || s.Mounts[1].Source != "" || s.Mounts[1].Name != "shop_data" {
		t.Fatalf("mounts %+v", s.Mounts)
	}
	if a, _ := parseSummary(inspect, true); a.Mounts[0].Source != "/srv/shop/config" || a.Mounts[1].Source != "" {
		t.Fatalf("admin mounts %+v", a.Mounts)
	}
	exited, _ := parseSummary([]byte(`{"Name":"/x","State":{"Status":"exited","ExitCode":137}}`), false)
	if exited.Status != "Exited with code 137" {
		t.Fatalf("%q", exited.Status)
	}
}

func TestUsageFrom(t *testing.T) {
	u := usageFrom([]byte(`{"read":"2026-10-12T10:00:00Z","cpu_stats":{"cpu_usage":{"total_usage":3000000000},"system_cpu_usage":20000000000,"online_cpus":4},
 "precpu_stats":{"cpu_usage":{"total_usage":2000000000},"system_cpu_usage":10000000000},"memory_stats":{"usage":600,"limit":1000,"stats":{"inactive_file":100}}}`))
	// 1e9 of 1e10 system time over 4 cores is 40% of one core.
	if u == nil || u.CPU != 40 || u.MemoryUsed != 500 || u.MemoryLimit != 1000 {
		t.Fatalf("%+v", u)
	}
	if usageFrom([]byte("{")) != nil {
		t.Fatal("invalid stats gave a sample")
	}
}
