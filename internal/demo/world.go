package demo

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"time"
)

// The invented shop the demo manages: five servers, the Stacks on them and
// their containers. Names are generic, addresses come from the ranges
// reserved for documentation and domains are example.com's.

type host struct {
	ID, Name, OS, Kernel, Model string
	Address                     string
	Tags                        []string
	CPUs                        int
	MemoryGB, DiskGB            int64
	// CPU, Memory and Disk are typical usage in percent.
	CPU, Memory, Disk float64
	UptimeDays        int
	Reboot            bool
	Stacks            []stack
}

type stack struct {
	Name     string
	Services []service
}

type service struct {
	Name, Image string
	Port        int
	// State is running unless set; Health is a health check's result.
	State, Health string
	// CPU is a percentage of one core, Memory in MiB.
	CPU    float64
	Memory int64
	// Volume is a named volume, mounted at Mount.
	Volume, Mount string
	Command       string
	Log           []string
}

var fleet = []host{
	{ID: demoID("server", "edge-01"), Name: "edge-01", OS: "Debian GNU/Linux 13 (trixie)", Kernel: "6.12.57+deb13-amd64", Model: "KVM Virtual Machine", Address: "192.0.2.10",
		Tags: []string{"production", "edge"}, CPUs: 2, MemoryGB: 4, DiskGB: 40, CPU: 14, Memory: 46, Disk: 38, UptimeDays: 41,
		Stacks: []stack{{Name: "proxy", Services: []service{
			{Name: "traefik", Image: "traefik:v3.6", Port: 443, Health: "healthy", CPU: 6, Memory: 96, Volume: "proxy_certificates", Mount: "/certificates", Command: "traefik --providers.file.directory=/etc/traefik",
				Log: []string{"level=info msg=\"Configuration loaded from files\"", "level=info msg=\"Starting provider aggregator\"", "198.51.100.23 - \"GET / HTTP/2.0\" 200 5120 \"shop@file\" 14ms", "203.0.113.87 - \"GET /products HTTP/2.0\" 200 18233 \"shop@file\" 31ms", "level=warn msg=\"Slow upstream response\" router=shop@file duration=1.2s"}},
			{Name: "landing", Image: "nginx:1.29-alpine", Port: 8080, Health: "healthy", CPU: 1, Memory: 24, Command: "nginx -g daemon off;",
				Log: []string{"\"GET /healthz HTTP/1.1\" 200 2", "\"GET /index.html HTTP/1.1\" 200 4871"}},
		}}}},
	{ID: demoID("server", "app-01"), Name: "app-01", OS: "Ubuntu 24.04.3 LTS", Kernel: "6.8.0-88-generic", Model: "PowerEdge R660", Address: "192.0.2.21",
		Tags: []string{"production", "app"}, CPUs: 16, MemoryGB: 64, DiskGB: 960, CPU: 38, Memory: 61, Disk: 54, UptimeDays: 23,
		Stacks: []stack{
			{Name: "shop", Services: []service{
				{Name: "web", Image: "registry.example.com/shop/web:4.12.0", Port: 3000, Health: "healthy", CPU: 34, Memory: 612, Command: "node server.js",
					Log: []string{"level=info msg=\"request\" method=GET path=/ status=200 ms=21", "level=info msg=\"request\" method=GET path=/products status=200 ms=44", "level=info msg=\"cart updated\" items=3", "level=warn msg=\"inventory cache miss\" sku=EX-2041"}},
				{Name: "api", Image: "registry.example.com/shop/api:4.12.0", Port: 8000, Health: "healthy", CPU: 58, Memory: 840, Command: "/app/api serve",
					Log: []string{"level=info msg=\"order created\" order=100482", "level=info msg=\"payment confirmed\" order=100482 provider=test", "level=error msg=\"shipping quote timed out\" order=100479 retry=1", "level=info msg=\"shipping quote received\" order=100479"}},
				{Name: "worker", Image: "registry.example.com/shop/api:4.12.0", Health: "healthy", CPU: 12, Memory: 410, Command: "/app/api worker",
					Log: []string{"level=info msg=\"job done\" job=send-receipt ms=310", "level=info msg=\"job done\" job=resize-image ms=982"}},
				{Name: "cache", Image: "valkey/valkey:9.1-alpine", Health: "healthy", CPU: 3, Memory: 180, Command: "valkey-server --save ''",
					Log: []string{"* Ready to accept connections tcp"}},
			}},
			{Name: "search", Services: []service{
				{Name: "engine", Image: "opensearchproject/opensearch:3.3.0", Port: 9200, Health: "healthy", CPU: 22, Memory: 4096, Volume: "search_data", Mount: "/usr/share/opensearch/data", Command: "./opensearch-docker-entrypoint.sh opensearch",
					Log: []string{"[INFO ][o.o.c.r.a.AllocationService] Cluster health status changed from [YELLOW] to [GREEN]"}},
			}},
		}},
	{ID: demoID("server", "app-02"), Name: "app-02", OS: "Ubuntu 24.04.3 LTS", Kernel: "6.8.0-79-generic", Model: "PowerEdge R660", Address: "192.0.2.22",
		Tags: []string{"staging", "app"}, CPUs: 16, MemoryGB: 64, DiskGB: 960, CPU: 11, Memory: 34, Disk: 47, UptimeDays: 96, Reboot: true,
		Stacks: []stack{
			{Name: "shop-staging", Services: []service{
				{Name: "web", Image: "registry.example.com/shop/web:4.13.0-rc.1", Port: 3000, Health: "healthy", CPU: 4, Memory: 540, Command: "node server.js", Log: []string{"level=info msg=\"request\" method=GET path=/ status=200 ms=18"}},
				{Name: "api", Image: "registry.example.com/shop/api:4.13.0-rc.1", Port: 8000, Health: "unhealthy", CPU: 7, Memory: 690, Command: "/app/api serve",
					Log: []string{"level=error msg=\"migration 0148 is not applied\"", "level=warn msg=\"health check failing\" check=migrations"}},
			}},
			{Name: "wiki", Services: []service{
				{Name: "wiki", Image: "registry.example.com/tools/wiki:2.8", Port: 8090, State: "exited", CPU: 0, Memory: 0, Command: "/wiki", Log: []string{"shutting down"}},
			}},
		}},
	{ID: demoID("server", "db-01"), Name: "db-01", OS: "Debian GNU/Linux 13 (trixie)", Kernel: "6.12.57+deb13-amd64", Model: "ProLiant DL360 Gen11", Address: "192.0.2.31",
		Tags: []string{"production", "database"}, CPUs: 24, MemoryGB: 128, DiskGB: 1920, CPU: 27, Memory: 83, Disk: 81, UptimeDays: 64,
		Stacks: []stack{{Name: "databases", Services: []service{
			{Name: "postgres", Image: "postgres:18.1", Port: 5432, Health: "healthy", CPU: 64, Memory: 24576, Volume: "databases_postgres", Mount: "/var/lib/postgresql", Command: "postgres -c shared_buffers=16GB",
				Log: []string{"LOG:  checkpoint complete: wrote 18422 buffers (0.9%)", "LOG:  automatic vacuum of table \"shop.public.orders\": index scans: 1", "LOG:  duration: 1284.221 ms  statement: SELECT * FROM report_daily_sales"}},
			{Name: "exporter", Image: "quay.io/prometheuscommunity/postgres-exporter:v0.18.1", Port: 9187, Health: "healthy", CPU: 1, Memory: 32, Command: "/bin/postgres_exporter", Log: []string{"level=INFO msg=\"Listening on\" address=[::]:9187"}},
		}}}},
	{ID: demoID("server", "backup-01"), Name: "backup-01", OS: "Debian GNU/Linux 12 (bookworm)", Kernel: "6.1.0-41-amd64", Model: "X11 Storage Server", Address: "192.0.2.41",
		Tags: []string{"production", "backup"}, CPUs: 8, MemoryGB: 32, DiskGB: 48000, CPU: 6, Memory: 29, Disk: 66, UptimeDays: 152,
		Stacks: []stack{{Name: "object-storage", Services: []service{
			{Name: "storage", Image: "registry.example.com/tools/object-storage:1.9", Port: 9000, Health: "healthy", CPU: 9, Memory: 720, Volume: "object-storage_data", Mount: "/data", Command: "server /data", Log: []string{"level=info msg=\"PUT object\" bucket=backups size=8388608"}},
		}}}},
}

// demoID is a stable ID (a version 4 shaped UUID) for a named thing, so a
// link into the demo still works after a reset.
func demoID(kind, name string) string {
	h := sha256.Sum256([]byte("wemanageit-demo/" + kind + "/" + name))
	b := h[:16]
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func digestOf(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func serverByID(id string) *host {
	for i := range fleet {
		if fleet[i].ID == id {
			return &fleet[i]
		}
	}
	return nil
}

// container is one of a server's containers with the Stack it belongs to.
type container struct {
	service
	Stack string
	ID    string
	IP    string
}

func (s *host) containers() []container {
	out := []container{}
	for i, st := range s.Stacks {
		for k, sv := range st.Services {
			if sv.State == "" {
				sv.State = "running"
			}
			out = append(out, container{service: sv, Stack: st.Name, ID: digestOf(s.Name + "/" + st.Name + "/" + sv.Name), IP: fmt.Sprintf("172.%d.0.%d", 20+i, k+2)})
		}
	}
	return out
}

func (c container) name() string { return c.Stack + "-" + c.Name + "-1" }

// definition is a Stack's Compose file.
func (st stack) definition() string {
	var b strings.Builder
	b.WriteString("services:\n")
	volumes := []string{}
	for _, s := range st.Services {
		fmt.Fprintf(&b, "  %s:\n    image: %s\n    restart: unless-stopped\n", s.Name, s.Image)
		if s.Port != 0 {
			fmt.Fprintf(&b, "    ports:\n      - \"%d:%d\"\n", s.Port, s.Port)
		}
		if s.Volume != "" {
			short := strings.TrimPrefix(s.Volume, st.Name+"_")
			fmt.Fprintf(&b, "    volumes:\n      - %s:%s\n", short, s.Mount)
			volumes = append(volumes, short)
		}
	}
	if len(volumes) > 0 {
		b.WriteString("volumes:\n")
		for _, v := range volumes {
			fmt.Fprintf(&b, "  %s:\n", v)
		}
	}
	return b.String()
}

// wave is a smooth, repeatable variation between -1 and 1 for key at t: a
// daily rhythm with quicker ripples on it.
func wave(key string, t time.Time) float64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	phase := float64(h.Sum32()%1000) / 1000 * 2 * math.Pi
	x := float64(t.Unix())
	return 0.5*math.Sin(2*math.Pi*x/86400+phase) + 0.3*math.Sin(2*math.Pi*x/5400+2*phase) + 0.2*math.Sin(2*math.Pi*x/660+3*phase)
}

// usage is a server's CPU, memory and disk usage in percent at t. Disks
// fill slowly over the days before now.
func (s *host) usage(t time.Time) (cpu, memory, disk float64) {
	clamp := func(v float64) float64 { return math.Max(0.5, math.Min(98, v)) }
	cpu = clamp(s.CPU * (1 + 0.55*wave(s.Name+"/cpu", t)))
	memory = clamp(s.Memory * (1 + 0.06*wave(s.Name+"/memory", t)))
	disk = clamp(s.Disk - time.Since(t).Hours()/24*0.12)
	return cpu, memory, disk
}
