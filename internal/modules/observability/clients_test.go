package observability

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real senders against Core's push addresses, run with Docker:
//
//	WMI_TEST_CLIENTS=1 go test ./internal/modules/observability -run TestRealClients
//
// Each one reads a file, or makes its own data, and must have what it sent
// stored under its token's server. WMI_TEST_CLIENTS may name the ones to
// run, separated by commas. The images can be set (WMI_IMAGE_TELEGRAF and
// so on) to test another version.

type realClient struct {
	name, image string
	// config is written to file, which the container sees as mount.
	config, file, mount string
	args                []string
	signal              string
	// logs is a body it must have stored; metric a metric name.
	logs, metric string
	// driver sends a container's own output with Docker's Loki driver.
	driver bool
	// says is what its own log must hold.
	says string
}

func clientImage(name, fallback string) string {
	if v := os.Getenv("WMI_IMAGE_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))); v != "" {
		return v
	}
	return fallback
}

func TestRealClients(t *testing.T) {
	which := os.Getenv("WMI_TEST_CLIENTS")
	if which == "" {
		t.Skip("WMI_TEST_CLIENTS runs real senders with Docker")
	}
	m, db := testModule(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA); err != nil {
		t.Fatal(err)
	}
	private, public := mux(m)
	srv := httptest.NewServer(public)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	addr, port, _ := strings.Cut(host, ":")
	_, tok := newIngestToken(t, private, []string{"metrics", "logs"}, envA)

	clients := []realClient{
		{name: "promtail", image: "grafana/promtail:latest", file: "promtail.yaml", mount: "/etc/promtail/config.yml", logs: "level=error hello from promtail", config: `
server: {disable: true}
positions: {filename: /tmp/positions.yaml}
clients: [{url: "URL/loki/api/v1/push", bearer_token: "TOKEN", batchwait: 200ms}]
scrape_configs:
  - job_name: files
    static_configs: [{targets: [localhost], labels: {job: promtail, __path__: /data/app.log}}]
`},
		{name: "alloy", image: "grafana/alloy:latest", file: "config.alloy", mount: "/etc/alloy/config.alloy", logs: "level=error hello from alloy", config: `
local.file_match "app" { path_targets = [{"__path__" = "/data/app.log", "job" = "alloy"}] }
loki.source.file "app" {
  targets    = local.file_match.app.targets
  forward_to = [loki.write.core.receiver]
}
loki.write "core" {
  endpoint {
    url          = "URL/loki/api/v1/push"
    bearer_token = "TOKEN"
    batch_wait   = "200ms"
  }
}
`},
		{name: "fluent-bit", image: "fluent/fluent-bit:latest", file: "fluent-bit.yaml", mount: "/etc/fb.yaml", args: []string{"/fluent-bit/bin/fluent-bit", "-c", "/etc/fb.yaml"}, logs: "level=error hello from fluent-bit", config: `
service: {flush: 1}
pipeline:
  inputs: [{name: tail, path: /data/app.log, read_from_head: true}]
  outputs:
    - {name: loki, match: "*", host: HOST, port: PORT, labels: "job=fluentbit", http_user: x, http_passwd: TOKEN, line_format: json, drop_single_key: raw}
`},
		{name: "fluent-bit-es", image: "fluent/fluent-bit:latest", file: "fluent-bit.yaml", mount: "/etc/fb.yaml", args: []string{"/fluent-bit/bin/fluent-bit", "-c", "/etc/fb.yaml"}, logs: "level=error hello from fluent-bit-es", config: `
service: {flush: 1}
pipeline:
  inputs: [{name: tail, path: /data/app.log, read_from_head: true, key: message}]
  outputs:
    - {name: es, match: "*", host: HOST, port: PORT, path: /ingest/elastic, index: fluent, http_user: x, http_passwd: TOKEN, suppress_type_name: on}
`},
		{name: "vector", image: "timberio/vector:latest-alpine", file: "vector.yaml", mount: "/etc/vector/vector.yaml", args: []string{"--config", "/etc/vector/vector.yaml"}, logs: "level=error hello from vector", config: `
sources:
  app: {type: file, include: [/data/app.log], read_from: beginning}
sinks:
  core:
    type: loki
    inputs: [app]
    endpoint: URL
    auth: {strategy: bearer, token: TOKEN}
    labels: {job: vector}
    encoding: {codec: text}
    batch: {timeout_secs: 1}
`},
		{name: "telegraf", image: "telegraf:alpine", file: "telegraf.conf", mount: "/etc/telegraf/telegraf.conf", metric: "telegraf_cpu_usage_idle", config: `
[agent]
  interval = "1s"
  flush_interval = "1s"
[[inputs.cpu]]
  name_prefix = "telegraf_"
[[outputs.influxdb_v2]]
  urls = ["URL/ingest/influx"]
  token = "TOKEN"
  organization = "any"
  bucket = "any"
`},
		// Lines Core cannot take, in a batch with good ones: Telegraf logs
		// the reason of each, and the good ones are kept.
		{name: "telegraf-partial", image: "telegraf:alpine", file: "telegraf.conf", mount: "/etc/telegraf/telegraf.conf", metric: "partial_ok_value",
			says: "line 2: invalid timestamp; line 3: ", config: `
[agent]
  interval = "1s"
  flush_interval = "1s"
[[inputs.cpu]]
  percpu = false
[[outputs.http]]
  url = "URL/ingest/influx/api/v2/write"
  data_format = "template"
  use_batch_format = true
  batch_template = "partial_ok value=1\npartial_bad value=1 yesterday\npartial_bad value=\n"
  [outputs.http.headers]
    Authorization = "Token TOKEN"
`},
		// The plugin must be installed: docker plugin install
		// grafana/loki-docker-driver --alias wmi-loki --grant-all-permissions
		{name: "docker", image: "busybox:latest", driver: true, logs: "level=error hello from docker"},
	}
	for _, c := range clients {
		if which != "1" && !strings.Contains(","+which+",", ","+c.name+",") {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			_ = os.Chmod(dir, 0o755)
			fill := strings.NewReplacer("URL", srv.URL, "TOKEN", tok, "HOST", addr, "PORT", port)
			write := func(name, body string) string {
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				return p
			}
			write("app.log", c.logs+"\n")
			name := "wmi-client-" + c.name + "-" + port
			args := []string{"run", "--rm", "-d", "--name", name, "--network", "host"}
			if c.driver {
				args = append(args, "--log-driver", "wmi-loki", "--log-opt", "loki-url=http://x:"+tok+"@"+host+"/loki/api/v1/push", "--log-opt", "loki-batch-wait=200ms")
				c.args = []string{"sh", "-c", "echo '" + c.logs + "'; sleep 60"}
			} else {
				args = append(args, "-v", dir+":/data", "-v", write(c.file, fill.Replace(c.config))+":"+c.mount+":ro")
			}
			if len(c.args) > 0 && strings.HasPrefix(c.args[0], "/") {
				args = append(args, "--entrypoint", c.args[0])
				c.args = c.args[1:]
			}
			args = append(append(args, clientImage(c.name, c.image)), c.args...)
			if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
				t.Fatalf("docker run: %v %s", err, out)
			}
			said := func() string {
				out, _ := exec.Command("docker", "logs", name).CombinedOutput()
				return string(out)
			}
			t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
			for end := time.Now().Add(40 * time.Second); ; time.Sleep(500 * time.Millisecond) {
				_ = m.Store.Flush(ctx)
				var env string
				var err error
				if c.metric != "" {
					err = m.Store.DB.QueryRow(ctx, `SELECT environment_id FROM obs_series WHERE metric=$1 LIMIT 1`, c.metric).Scan(&env)
				} else {
					err = m.Store.DB.QueryRow(ctx, `SELECT s.environment_id FROM obs_logs l JOIN obs_log_streams s ON s.id=l.stream_id WHERE l.body=$1 LIMIT 1`, c.logs).Scan(&env)
				}
				if err == nil && strings.Contains(said(), c.says) {
					if env != envA {
						t.Fatalf("stored under %q, not the token's server", env)
					}
					t.Log(c.name, "stored")
					return
				}
				if time.Now().After(end) {
					rows, _ := m.Store.DB.Query(ctx, `SELECT body FROM obs_logs LIMIT 5`)
					var bodies []string
					for rows.Next() {
						var b string
						_ = rows.Scan(&b)
						bodies = append(bodies, b)
					}
					t.Fatalf("nothing stored (%v); logs %q; it said:\n%s", err, bodies, said())
				}
			}
		})
	}
}

// The gateway add-on's own Compose file and Core's rendered settings, with
// StatsD sent to it: what each type becomes in Core, sets included.
func TestRealGateway(t *testing.T) {
	if which := os.Getenv("WMI_TEST_CLIENTS"); which != "1" && !strings.Contains(","+which+",", ",gateway,") {
		t.Skip("WMI_TEST_CLIENTS=gateway runs the Alloy Gateway with Docker")
	}
	m, db := testModule(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA); err != nil {
		t.Fatal(err)
	}
	private, public := mux(m)
	bridge, err := exec.Command("docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}").Output()
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", strings.TrimSpace(string(bridge))+":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: public, ReadHeaderTimeout: time.Minute}}
	srv.Start()
	defer srv.Close()
	m.CoreURL = func(context.Context) string { return srv.URL }
	tokID, _ := newIngestToken(t, private, []string{"metrics"}, envA)
	w := call(t, private, "POST", "/api/observe/ingest-sources", map[string]any{"name": "Apps", "protocol": "statsd", "tokenId": tokID, "enabled": true,
		"config": map[string]any{"flushSeconds": 5, "templates": []map[string]any{{"match": "shop.*.visitors", "name": "visitors", "labels": map[string]string{"site": "$1"}}}}}, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("listener: %d %s", w.Code, w.Body)
	}
	values, installed, _, err := m.ProvisionGateway(ctx, "gw", map[string]string{"STATSD_LISTENER": "Apps", "SYSLOG": "raw"})
	if err != nil {
		t.Fatal(err)
	}
	installed(ctx, "dep-1")
	for k, v := range map[string]string{"BIND_ADDRESS": "127.0.0.1", "OTLP_GRPC_PORT": "14317", "OTLP_HTTP_PORT": "14318", "SYSLOG_PORT": "11514", "STATSD_PORT": "18125", "GRAPHITE_PORT": "12003"} {
		values[k] = v
	}
	compose := func(args ...string) (string, error) {
		c := exec.Command("docker", append([]string{"compose", "-p", "wmi-gateway-test", "-f", "../addons/catalog/alloy-gateway/compose.yaml"}, args...)...)
		c.Env = os.Environ()
		for k, v := range values {
			c.Env = append(c.Env, k+"="+v)
		}
		out, err := c.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { _, _ = compose("down", "-v") })
	if out, err := compose("up", "-d"); err != nil {
		t.Fatalf("compose up: %v %s", err, out)
	}
	want := map[string]float64{"visitors": 3, "logins": 2, "queue": 7}
	got := map[string]float64{}
	// Lines without a standard syslog header, as firewall appliances write.
	const appliance = `<189>date=2026-12-28 time=10:00:00 devname="fw-1" type="traffic" srcip=203.0.113.7 dstip=192.0.2.10 action="deny"`
	lines := 0
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		// Two kinds of transport, and values seen twice.
		if u, err := net.Dial("udp", "127.0.0.1:18125"); err == nil {
			for _, line := range []string{"shop.eu.visitors:kim|s", "shop.eu.visitors:42|s", "shop.eu.visitors:kim|s", "logins:a|s|#env:prod", "queue:7|g", "hits:1|c", "took:5|ms"} {
				_, _ = u.Write([]byte(line))
			}
			_ = u.Close()
		}
		if c, err := net.Dial("tcp", "127.0.0.1:18125"); err == nil {
			_, _ = c.Write([]byte("shop.eu.visitors:lee|s\nlogins:b|s|#env:prod\n"))
			_ = c.Close()
		}
		if u, err := net.Dial("udp", "127.0.0.1:11514"); err == nil {
			_, _ = u.Write([]byte(appliance + "\n"))
			_ = u.Close()
		}
		_ = m.Store.Flush(ctx)
		if err := m.Store.DB.QueryRow(ctx, `SELECT count(*) FROM obs_logs WHERE body LIKE '%devname="fw-1"%srcip=203.0.113.7%'`).Scan(&lines); err != nil {
			t.Fatal(err)
		}
		rows, err := m.Store.DB.Query(ctx, `SELECT s.metric, max(x.value) FROM obs_series s JOIN obs_samples_head x ON x.series_id=s.id
			WHERE s.environment_id=$1 AND s.labels->>'wmi_source'='statsd' AND (s.metric<>'visitors' OR s.labels->>'site'='eu') AND (s.metric<>'logins' OR s.labels->>'env'='prod') GROUP BY 1`, envA)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var k string
			var v float64
			if err := rows.Scan(&k, &v); err != nil {
				t.Fatal(err)
			}
			got[k] = v
		}
		ok := lines > 0 && got["hits"] > 0 && got["took_count"] > 0
		for k, v := range want {
			ok = ok && got[k] == v
		}
		if ok {
			return
		}
	}
	out, _ := compose("logs", "--tail", "30")
	t.Fatalf("got %v and %d syslog lines, want %v, hits, took_count and a line:\n%s", got, lines, want, out)
}

// The real Datadog agent, sending to Core instead of Datadog: its own
// metrics and service checks, a log file, and what an application gives
// its DogStatsD port.
func TestRealDatadogAgent(t *testing.T) {
	if which := os.Getenv("WMI_TEST_CLIENTS"); which != "1" && !strings.Contains(","+which+",", ",datadog,") {
		t.Skip("WMI_TEST_CLIENTS=datadog runs the Datadog agent with Docker")
	}
	m, db := testModule(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA); err != nil {
		t.Fatal(err)
	}
	private, public := mux(m)
	srv := httptest.NewServer(public)
	defer srv.Close()
	_, tok := newIngestToken(t, private, []string{"metrics", "logs"}, envA)
	dir := t.TempDir()
	_ = os.Chmod(dir, 0o755)
	for name, body := range map[string]string{
		"app.log":   "level=error hello from datadog\n",
		"conf.yaml": "logs:\n  - {type: file, path: /data/app.log, service: web, source: shop, start_position: beginning}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	name := "wmi-client-datadog"
	args := []string{"run", "--rm", "-d", "--name", name, "--network", "host", "-v", dir + ":/data:ro", "-v", dir + ":/etc/datadog-agent/conf.d/shop.d:ro"}
	for _, e := range []string{"DD_API_KEY=" + tok, "DD_DD_URL=" + srv.URL + "/ingest/datadog", "DD_LOGS_ENABLED=true", "DD_LOGS_CONFIG_LOGS_DD_URL=" + srv.URL + "/ingest/datadog",
		"DD_LOGS_CONFIG_FORCE_USE_HTTP=true", "DD_HOSTNAME=web1", "DD_TAGS=env:prod", "DD_EXPECTED_TAGS_DURATION=87600h", "DD_APM_ENABLED=false", "DD_PROCESS_CONFIG_PROCESS_DISCOVERY_ENABLED=false",
		"DD_REMOTE_CONFIGURATION_ENABLED=false", "DD_AGENT_TELEMETRY_ENABLED=false", "DD_INVENTORIES_ENABLED=false"} {
		args = append(args, "-e", e)
	}
	if out, err := exec.Command("docker", append(args, clientImage("datadog", "datadog/agent:7"))...).CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	want := map[string]string{
		"a gauge":           `SELECT count(*) FROM obs_series WHERE metric='system_uptime' AND labels->>'host'='web1' AND labels->>'env'='prod'`,
		"a count":           `SELECT count(*) FROM obs_series s JOIN obs_samples_head x ON x.series_id=s.id WHERE metric='shop_hits' AND labels->>'a'='b' AND x.value >= 6`,
		"a distribution":    `SELECT count(*) FROM obs_series s JOIN obs_samples_head x ON x.series_id=s.id WHERE metric='shop_dist' AND labels->>'quantile'='0.5' AND x.value BETWEEN 4.9 AND 5.1`,
		"its highest":       `SELECT count(*) FROM obs_series s JOIN obs_samples_head x ON x.series_id=s.id WHERE metric='shop_dist' AND labels->>'quantile'='1' AND x.value=9`,
		"a service check":   `SELECT count(*) FROM obs_series s JOIN obs_samples_head x ON x.series_id=s.id WHERE metric='datadog_service_check' AND labels->>'check'='shop.up' AND x.value=1`,
		"a log":             `SELECT count(*) FROM obs_logs l JOIN obs_log_streams s ON s.id=l.stream_id WHERE l.body='level=error hello from datadog' AND s.labels->>'service_name'='web' AND s.labels->>'host'='web1'`,
		"an event":          `SELECT count(*) FROM obs_logs WHERE body=E'Deploy\nis live'`,
		"nothing elsewhere": `SELECT 1-least(1,count(*)) FROM obs_series WHERE environment_id<>'` + envA + `' OR labels->>'wmi_source'<>'datadog'`,
	}
	var missing []string
	for end := time.Now().Add(80 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Second) {
		if u, err := net.Dial("udp", "127.0.0.1:8125"); err == nil {
			for _, line := range []string{"shop.hits:3|c|#a:b", "shop.dist:5|d", "shop.dist:5|d", "shop.dist:9|d", "_sc|shop.up|1", "_e{6,7}:Deploy|is live"} {
				_, _ = u.Write([]byte(line))
			}
			_ = u.Close()
		}
		_ = m.Store.Flush(ctx)
		missing = missing[:0]
		for what, q := range want {
			var n int
			if err := m.Store.DB.QueryRow(ctx, q).Scan(&n); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if n == 0 {
				missing = append(missing, what)
			}
		}
		if len(missing) == 0 {
			return
		}
	}
	out, _ := exec.Command("docker", "logs", "--tail", "40", name).CombinedOutput()
	t.Fatalf("missing %v; pushes %+v\n%s", missing, m.pushes.get("datadog"), out)
}
