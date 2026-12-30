package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
)

// seeder writes the sample data: through the API wherever it can, so what a
// visitor sees passed the same checks as anything a person would enter,
// and straight into the database for history that only time makes.
type seeder struct {
	ctx context.Context
	app *server.App
	db  *pgxpool.Pool
	// vault encrypts what Core keeps encrypted.
	vault *platform.Vault
	now   time.Time
	// ids are the IDs of what the API made, by kind and name.
	ids map[string]string
}

func (s *seeder) run() error {
	s.ids = map[string]string{}
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"people", s.people}, {"servers", s.servers}, {"usage", s.usage}, {"monitors", s.monitors},
		{"automation", s.automation}, {"executions", s.executions}, {"incidents", s.incidents}, {"work", s.work},
		{"docs", s.docs}, {"dashboards", s.dashboards}, {"costs", s.costs}, {"backups", s.backups},
		{"vulnerabilities", s.vulnerabilities}, {"first reads", s.warm}, {"audit", s.audit},
	} {
		if err := step.do(); err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
	}
	return nil
}

func (s *seeder) exec(sql string, args ...any) error {
	_, err := s.db.Exec(s.ctx, sql, args...)
	return err
}

// post creates something through the API and returns its answer.
func (s *seeder) post(path string, in any) (object, error) { return s.send("POST", path, in) }

func (s *seeder) send(method, path string, in any) (object, error) {
	b, err := call(s.ctx, s.app.Handler, method, path, in)
	if err != nil {
		return nil, err
	}
	out := object{}
	if len(b) > 0 && b[0] == '{' {
		err = json.Unmarshal(b, &out)
	}
	return out, err
}

// make creates something through the API and remembers its ID as key.
func (s *seeder) make(key, path string, in any) error {
	out, err := s.post(path, in)
	if err != nil {
		return err
	}
	id, _ := out["id"].(string)
	if id == "" {
		return fmt.Errorf("%s: no id in the answer", path)
	}
	s.ids[key] = id
	return nil
}

func (s *seeder) ago(d time.Duration) time.Time { return s.now.Add(-d) }

// people are the accounts named in the sample data. Their password hashes
// match no password, so none of them can sign in.
func (s *seeder) people() error {
	for _, p := range []struct{ name, display, role string }{
		{"alex", "Alex Example", "admin"}, {"sam", "Sam Sample", "operator"}, {"robin", "Robin Demo", "operator"}, {"jo", "Jo Placeholder", "viewer"},
	} {
		if err := s.exec(`INSERT INTO users(id,username,password_hash,role,display_name,email,created_at,last_seen_at) VALUES($1,$2,'!',$3,$4,$5,$6,$7)`,
			demoID("user", p.name), p.name, p.role, p.display, p.name+"@example.com", s.ago(200*24*time.Hour), s.ago(3*time.Hour)); err != nil {
			return err
		}
	}
	// Nothing can remember that a visitor saw the welcome page or What's New,
	// so neither opens by itself, which would be on every visit. Help still
	// has both, and the tours.
	return s.exec(`UPDATE onboarding_settings SET value='{"enabled":false}' WHERE tenant_id=1`)
}

func (s *seeder) servers() error {
	for i, h := range fleet {
		if err := s.exec(`INSERT INTO environments(id,name,endpoint,tags,kind,created_at) VALUES($1,$2,$3,$4,'docker',$5)`,
			h.ID, h.Name, "agent://"+h.ID, h.Tags, s.ago(time.Duration(180-i*7)*24*time.Hour)); err != nil {
			return err
		}
		if err := s.exec(`INSERT INTO agents(id,last_seen,version,platform,approved,peer_address,peer_seen,options) VALUES($1,now(),$2,'linux/amd64',true,$3,now(),'{}')`,
			h.ID, "1.0.0", h.Address); err != nil {
			return err
		}
		if err := s.exec(`INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, h.ID); err != nil {
			return err
		}
		for _, st := range h.Stacks {
			if err := s.exec(`INSERT INTO stacks(id,environment_id,name,definition,updated_at,version) VALUES($1,$2,$3,$4,$5,3)`,
				demoID("stack", st.Name), h.ID, st.Name, s.vault.Seal(st.definition()), s.ago(50*time.Hour)); err != nil {
				return err
			}
		}
	}
	return nil
}

// usage is a week of samples: every five minutes for the last day, every
// half hour before it.
func (s *seeder) usage() error {
	rows := [][]any{}
	for _, h := range fleet {
		total, disk := h.MemoryGB<<30, h.DiskGB<<30
		for at := s.ago(7 * 24 * time.Hour); at.Before(s.now); {
			c, m, d := h.usage(at)
			used := int64(float64(disk) * d / 100)
			disks, _ := json.Marshal([]object{{"mount": "/", "device": "/dev/sda1", "fsType": "ext4", "total": disk, "used": used}})
			rows = append(rows, []any{h.ID, at, float32(c), int64(float64(total) * m / 100), total, used, disk, disks})
			if s.now.Sub(at) > 24*time.Hour {
				at = at.Add(30 * time.Minute)
			} else {
				at = at.Add(5 * time.Minute)
			}
		}
	}
	if _, err := s.db.CopyFrom(s.ctx, pgx.Identifier{"host_metrics"}, []string{"environment_id", "at", "cpu", "memory_used", "memory_total", "disk_used", "disk_total", "disks"}, pgx.CopyFromRows(rows)); err != nil {
		return err
	}
	db, app2 := serverNamed("db-01"), serverNamed("app-02")
	for _, a := range []struct {
		key, typ, level string
		h               *host
		kind, id, name  string
		title, message  string
		from, to        time.Duration
	}{
		{"server:" + db.ID + ":disk", "server_usage_disk", "warning", db, "environment", db.ID, db.Name, "Disk usage on db-01 is high", "The disk at / is 81% full; the warning limit is 80%.", 9 * time.Hour, 0},
		{"container:" + app2.ID + "/shop-staging-api-1", "container_state", "critical", app2, "container", "shop-staging-api-1", "shop-staging-api-1", "shop-staging-api-1 is unhealthy", "Its health check has failed 12 times in a row.", 95 * time.Minute, 0},
		{"stack:" + demoID("stack", "wiki"), "stack_state", "warning", app2, "stack", demoID("stack", "wiki"), "wiki", "Stack wiki is stopped", "No service of the Stack is running.", 26 * time.Hour, 0},
		{"server:" + serverNamed("app-01").ID + ":cpu", "server_usage_cpu", "critical", serverNamed("app-01"), "environment", serverNamed("app-01").ID, "app-01", "CPU usage on app-01 was very high", "CPU usage was 96%; the critical limit is 95%.", 52 * time.Hour, 51 * time.Hour},
		{"container:" + serverNamed("edge-01").ID + "/proxy-traefik-1", "container_state", "critical", serverNamed("edge-01"), "container", "proxy-traefik-1", "proxy-traefik-1", "proxy-traefik-1 restarted", "It stopped and started again after 14 seconds.", 5 * 24 * time.Hour, 5*24*time.Hour - time.Minute},
	} {
		var end *time.Time
		if a.to > 0 {
			t := s.ago(a.to)
			end = &t
		}
		if err := s.exec(`INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title,message,started_at,resolved_at,tags) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			a.key, a.typ, a.level, a.h.ID, a.kind, a.id, a.name, a.title, a.message, s.ago(a.from), end, a.h.Tags); err != nil {
			return err
		}
	}
	return nil
}

func serverNamed(name string) *host { return serverByID(demoID("server", name)) }

// check is an uptime monitor of the sample data. Down is an outage's start
// and end before now.
type check struct {
	Name, Type string
	Spec       object
	Latency    float64
	Down       [2]time.Duration
	Message    string
}

var checks = []check{
	{Name: "Shop", Type: "http", Spec: object{"url": "https://shop.example.com/healthz"}, Latency: 118, Down: [2]time.Duration{53 * time.Hour, 52*time.Hour + 18*time.Minute}, Message: "503 - Service Unavailable"},
	{Name: "Shop API", Type: "http", Spec: object{"url": "https://api.example.com/healthz"}, Latency: 86, Down: [2]time.Duration{53 * time.Hour, 52*time.Hour + 14*time.Minute}, Message: "503 - Service Unavailable"},
	{Name: "Staging API", Type: "http", Spec: object{"url": "https://staging.example.com/healthz"}, Latency: 140, Down: [2]time.Duration{95 * time.Minute, -365 * 24 * time.Hour}, Message: "500 - Internal Server Error"},
	{Name: "Database", Type: "port", Spec: object{"hostname": "192.0.2.31", "port": 5432}, Latency: 3},
	{Name: "Edge Server", Type: "ping", Spec: object{"hostname": "192.0.2.10"}, Latency: 11},
}

func (c check) result(at, now time.Time) (status, latency int, message string) {
	if c.Down[0] > 0 && at.After(now.Add(-c.Down[0])) && at.Before(now.Add(-c.Down[1])) {
		return 0, 0, c.Message
	}
	message = "200 - OK"
	if c.Type != "http" {
		message = ""
	}
	return 1, int(math.Max(1, c.Latency*(1+0.4*wave(c.Name, at)))), message
}

func (s *seeder) monitors() error {
	for _, c := range checks {
		if err := s.make("monitor/"+c.Name, "/api/uptime/monitors", object{"name": c.Name, "type": c.Type, "spec": c.Spec, "intervalSeconds": 60}); err != nil {
			return err
		}
		id := s.ids["monitor/"+c.Name]
		// One result a minute for the last six hours, and the totals the
		// charts and the availability figures read.
		beats, was := [][]any{}, -1
		for at := s.ago(6 * time.Hour); !at.After(s.now); at = at.Add(time.Minute) {
			st, ms, msg := c.result(at, s.now)
			beats = append(beats, []any{id, at, int16(st), latencyOf(st, ms), msg, st != was})
			was = st
		}
		if _, err := s.db.CopyFrom(s.ctx, pgx.Identifier{"uptime_beats"}, []string{"monitor_id", "at", "status", "latency_ms", "message", "important"}, pgx.CopyFromRows(beats)); err != nil {
			return err
		}
		stats := [][]any{}
		for _, p := range []struct {
			name       string
			step, back time.Duration
		}{{"m", time.Minute, 24 * time.Hour}, {"h", time.Hour, 30 * 24 * time.Hour}, {"d", 24 * time.Hour, 90 * 24 * time.Hour}} {
			for b := s.now.Truncate(p.step).Add(-p.back); !b.After(s.now); b = b.Add(p.step) {
				up, down, sum, n, low, high := 0, 0, 0, 0, math.MaxInt32, 0
				sample := max(time.Minute, p.step/48)
				for at := b; at.Before(b.Add(p.step)) && !at.After(s.now); at = at.Add(sample) {
					st, ms, _ := c.result(at, s.now)
					weight := int(sample / time.Minute)
					if st == 0 {
						down += weight
						continue
					}
					up, sum, n, low, high = up+weight, sum+ms*weight, n+weight, min(low, ms), max(high, ms)
				}
				var lo, hi *int
				if n > 0 {
					lo, hi = &low, &high
				}
				stats = append(stats, []any{id, p.name, b, up, down, 0, int64(sum), n, lo, hi})
			}
		}
		if _, err := s.db.CopyFrom(s.ctx, pgx.Identifier{"uptime_stats"}, []string{"monitor_id", "period", "bucket", "up", "down", "maintenance", "latency_sum", "latency_n", "latency_min", "latency_max"}, pgx.CopyFromRows(stats)); err != nil {
			return err
		}
	}
	if err := s.beatsNow(); err != nil {
		return err
	}
	if err := s.exec(`UPDATE uptime_state SET last_change=$1`, s.ago(52*time.Hour)); err != nil {
		return err
	}
	if err := s.exec(`UPDATE uptime_state SET last_change=$1 WHERE status='down'`, s.ago(95*time.Minute)); err != nil {
		return err
	}
	shown := func(names ...string) []object {
		out := []object{}
		for _, n := range names {
			out = append(out, object{"monitorId": s.ids["monitor/"+n]})
		}
		return out
	}
	if err := s.make("page", "/api/uptime/pages", object{"name": "Example Shop", "title": "Example Shop Status", "slug": "example-shop", "description": "How the shop and its services are doing.", "theme": "auto", "published": true,
		"options": object{"refreshSeconds": 60, "showPoweredBy": true, "noindex": true}}); err != nil {
		return err
	}
	if _, err := s.send("PUT", "/api/uptime/pages/"+s.ids["page"], object{"name": "Example Shop", "title": "Example Shop Status", "slug": "example-shop", "description": "How the shop and its services are doing.", "theme": "auto", "published": true, "version": 1,
		"options": object{"refreshSeconds": 60, "showPoweredBy": true, "noindex": true},
		"groups":  []object{{"name": "Shop", "monitors": shown("Shop", "Shop API")}, {"name": "Infrastructure", "monitors": shown("Database", "Edge Server")}}}); err != nil {
		return err
	}
	return s.make("maintenance", "/api/uptime/maintenance", object{"title": "Weekly database maintenance", "description": "Short interruptions are possible.", "strategy": "recurring-weekday", "weekdays": []int{0}, "startTime": "02:00", "endTime": "03:00", "timezone": "UTC",
		"active": true, "monitorIds": []string{s.ids["monitor/Database"]}})
}

func latencyOf(status, ms int) *int {
	if status == 0 {
		return nil
	}
	return &ms
}

// beatsNow gives every monitor a current result, so none looks forgotten.
func (s *seeder) beatsNow() error {
	for _, c := range checks {
		st, ms, msg := c.result(s.now, s.now)
		status := "up"
		if st == 0 {
			status = "down"
		}
		if err := s.exec(`WITH m AS (SELECT id FROM uptime_monitors WHERE name=$1),
 b AS (INSERT INTO uptime_beats(monitor_id,at,status,latency_ms,message) SELECT id,$2::timestamptz,$3::smallint,$4::integer,$5::text FROM m
  WHERE NOT EXISTS(SELECT 1 FROM uptime_beats x WHERE x.monitor_id=m.id AND x.at>$2::timestamptz-interval '55 seconds'))
 UPDATE uptime_state SET status=$6::text,last_check=$2::timestamptz,latency_ms=$4::integer,message=$5::text WHERE monitor_id IN (SELECT id FROM m)`,
			c.Name, s.now, st, latencyOf(st, ms), msg, status); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) automation() error {
	if err := s.make("action/report", "/api/actions", object{"name": "daily-sales-report", "description": "Counts yesterday's orders and returns a short summary.", "runtime": "deno",
		"script": "export async function main(day = \"yesterday\") {\n  const orders = 482;\n  return { day, orders, average: 38.4 };\n}\n"}); err != nil {
		return err
	}
	if err := s.make("action/cleanup", "/api/actions", object{"name": "remove-old-exports", "description": "Lists exports older than 30 days.", "runtime": "bash",
		"script": "set -eu\nfind /exports -type f -mtime +30 -print\n"}); err != nil {
		return err
	}
	if err := s.make("procedure/nightly", "/api/procedures", object{"name": "Nightly Housekeeping", "description": "The sales report, then old exports.",
		"stages": []object{
			{"name": "Report", "steps": []object{{"action": "action.run", "targets": []string{s.ids["action/report"]}}}},
			{"name": "Clean up", "steps": []object{{"action": "action.run", "targets": []string{s.ids["action/cleanup"]}}}},
		}}); err != nil {
		return err
	}
	if err := s.make("schedule/nightly", "/api/schedules", object{"name": "Nightly Housekeeping", "procedureId": s.ids["procedure/nightly"], "expression": "0 2 * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true}); err != nil {
		return err
	}
	if err := s.make("flow/order", "/api/flows", object{"name": "Order Follow-up", "description": "Checks a new order and prepares the message to the customer.",
		"definition": object{"summary": "Order follow-up", "value": object{"modules": []object{
			{"id": "a", "summary": "Read the order", "value": object{"type": "rawscript", "language": "deno", "content": "export async function main(order = 100482) {\n  return { order, total: 59.9 };\n}\n", "input_transforms": object{}}},
			{"id": "b", "summary": "Write the message", "value": object{"type": "rawscript", "language": "deno", "content": "export async function main(total = 0) {\n  return `Thank you for your order of ${total}.`;\n}\n", "input_transforms": object{"total": object{"type": "javascript", "expr": "results.a.total"}}}},
		}}}}); err != nil {
		return err
	}
	if err := s.make("runbook/api", "/api/runbooks", object{"name": "Shop API Is Down", "description": "What to check first when the shop API stops answering.", "draft": object{"steps": []object{
		{"id": "look", "kind": "instruction", "section": "Diagnose", "title": "Open the API's log", "body": "Look for **migration** or **connection** errors in the last ten minutes."},
		{"id": "db", "kind": "check", "title": "Does the database answer?", "answers": []object{{"label": "Yes", "pass": true}, {"label": "No", "pass": false}}, "onFail": "Continue with the database runbook."},
		{"id": "tell", "kind": "input", "section": "Tell People", "title": "Record what customers see", "fields": []object{{"name": "impact", "label": "Impact", "type": "text", "required": true}}},
	}}}); err != nil {
		return err
	}
	_, err := s.post("/api/runbooks/"+s.ids["runbook/api"]+"/publish", object{"version": 1, "changeNote": "First version"})
	return err
}

// executions are two weeks of finished work.
func (s *seeder) executions() error {
	type run struct {
		kind, resource, label, actor, state, output string
		ago, took                                   time.Duration
	}
	shop, staging := "stack:"+demoID("stack", "shop"), "stack:"+demoID("stack", "shop-staging")
	runs := []run{
		{"compose.deploy", staging, "Deploy shop-staging", "sam", "succeeded", "Pulling web\nPulling api\nContainer shop-staging-web-1 Started\nContainer shop-staging-api-1 Started\n", 97 * time.Minute, 48 * time.Second},
		{"compose.deploy", shop, "Deploy shop", "alex", "succeeded", "Pulling web\nPulling api\nPulling worker\nContainer shop-web-1 Started\nContainer shop-api-1 Started\nContainer shop-worker-1 Started\n", 50 * time.Hour, 71 * time.Second},
		{"compose.deploy", shop, "Deploy shop", "alex", "failed", "Pulling api\nContainer shop-api-1 Error: the health check failed\n", 53 * time.Hour, 95 * time.Second},
		{"compose.restart", "stack:" + demoID("stack", "proxy"), "Restart proxy", "robin", "succeeded", "Container proxy-traefik-1 Restarted\n", 5 * 24 * time.Hour, 14 * time.Second},
	}
	for d := range 14 {
		state, out := "succeeded", "Stage Report: 1 of 1 succeeded\nStage Clean up: 1 of 1 succeeded\n"
		if d == 6 {
			state, out = "failed", "Stage Report: 1 of 1 succeeded\nStage Clean up: /exports is not mounted\n"
		}
		runs = append(runs, run{"procedure.run", "procedure:" + s.ids["procedure/nightly"], "Nightly Housekeeping", "alex", state, out, time.Duration(d)*24*time.Hour + 5*time.Hour, time.Duration(20+d) * time.Second})
	}
	for i, r := range runs {
		at := s.ago(r.ago)
		if err := s.exec(`INSERT INTO jobs(id,kind,resource,label,actor,actor_id,payload,state,output,created_at,started_at,finished_at,scrubbed) VALUES($1,$2,$3,$4,$5,$6,'',$7,$8,$9,$9,$10,true)`,
			demoID("job", fmt.Sprint(i)), r.kind, r.resource, r.label, r.actor, demoID("user", r.actor), r.state, r.output, at, at.Add(r.took)); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) incidents() error {
	alex, sam, robin := demoID("user", "alex"), demoID("user", "sam"), demoID("user", "robin")
	if err := s.make("oncall", "/api/oncall/schedules", object{"name": "Shop On-Call", "description": "Weekly, handed over on Monday morning.", "timezone": "UTC",
		"layers": []object{{"name": "Primary", "rotation": "weekly", "handoff": s.ago(21 * 24 * time.Hour).Truncate(24 * time.Hour).Add(9 * time.Hour), "participants": []string{alex, sam, robin}}}}); err != nil {
		return err
	}
	if err := s.make("escalation", "/api/escalation-policies", object{"name": "Shop", "description": "On-call first, then Alex.", "repeats": 1, "ackTimeoutMinutes": 30, "fallback": "admins",
		"steps": []object{{"delayMinutes": 10, "targets": []object{{"kind": "schedule", "id": s.ids["oncall"]}}}, {"delayMinutes": 15, "targets": []object{{"kind": "user", "id": alex}}}}}); err != nil {
		return err
	}
	for _, in := range []struct {
		title, summary, state, actor string
		severity                     int
		began, ended                 time.Duration
		notes                        []string
	}{
		{"Shop and API unavailable after a deploy", "The new API version did not pass its health check, so the proxy had nowhere to send requests.", "resolved", "alex", 1, 53 * time.Hour, 52*time.Hour + 14*time.Minute,
			[]string{"The deploy of 4.12.0 started two minutes before the first failed check.", "Migration 0147 needed a lock the report query held. The query was stopped and the deploy repeated."}},
		{"Staging API fails its health check", "Version 4.13.0-rc.1 expects migration 0148, which is not applied yet.", "acknowledged", "sam", 3, 95 * time.Minute, 0,
			[]string{"Only staging is affected. Waiting for the migration's review."}},
	} {
		key := "incident/" + in.title
		if err := s.make(key, "/api/incidents", object{"title": in.title, "summary": in.summary, "severity": in.severity}); err != nil {
			return err
		}
		id := s.ids[key]
		for _, n := range in.notes {
			if _, err := s.post("/api/incidents/"+id+"/notes", object{"body": n}); err != nil {
				return err
			}
		}
		verb := "acknowledge"
		if in.state == "resolved" {
			verb = "resolve"
		}
		if _, err := s.post("/api/incidents/"+id+"/"+verb, nil); err != nil {
			return err
		}
		var end *time.Time
		if in.ended > 0 {
			t := s.ago(in.ended)
			end = &t
		}
		began := s.ago(in.began)
		if err := s.exec(`UPDATE incidents SET triggered_at=$2::timestamptz,acknowledged_at=$3::timestamptz,resolved_at=$4::timestamptz,created_by=$5,created_by_name=$6,last_signal_at=$2::timestamptz,updated_at=COALESCE($4::timestamptz,$3::timestamptz) WHERE id=$1`,
			id, began, began.Add(4*time.Minute), end, demoID("user", in.actor), in.actor); err != nil {
			return err
		}
		if err := s.exec(`UPDATE incident_events e SET at=$2::timestamptz+n.i*interval '6 minutes' FROM (SELECT id,row_number() OVER (ORDER BY id)-1 AS i FROM incident_events WHERE incident_id=$1) n WHERE n.id=e.id`, id, began); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) lookup(sql string) (map[string]string, error) {
	out := map[string]string{}
	rows, err := s.db.Query(s.ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, id string
		if err = rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, rows.Err()
}

func (s *seeder) work() error {
	alex, sam, robin := demoID("user", "alex"), demoID("user", "sam"), demoID("user", "robin")
	if err := s.make("project", "/api/work/projects", object{"key": "SHOP", "name": "Example Shop", "description": "The online shop and everything it runs on.", "template": "software", "leadId": alex}); err != nil {
		return err
	}
	if err := s.exec(`INSERT INTO work_project_rules(tenant_id,id,project_id,principal_kind,principal_id,principal_name,permissions,created_by) VALUES(1,$1,$2,'everyone','','',$3,$4)`,
		demoID("rule", "shop"), s.ids["project"], []string{"browse", "create", "edit", "assign", "transition", "comment"}, alex); err != nil {
		return err
	}
	types, err := s.lookup(`SELECT name,id::text FROM work_issue_types`)
	if err != nil {
		return err
	}
	statuses, err := s.lookup(`SELECT name,id::text FROM work_statuses`)
	if err != nil {
		return err
	}
	var epic string
	sprint := []string{}
	for i, x := range []struct {
		typ, summary, description, status, priority, who string
		labels                                           []string
	}{
		{"Epic", "Faster checkout", "Fewer steps between the cart and the confirmation.", "In Progress", "high", alex, []string{"checkout"}},
		{"Story", "Remember the delivery address", "As a returning customer I do not want to type my address again.", "In Progress", "high", sam, []string{"checkout"}},
		{"Story", "Show delivery costs in the cart", "Customers leave when costs appear late.", "Done", "medium", robin, []string{"checkout"}},
		{"Bug", "Shipping quote times out on large orders", "Orders with more than 40 items wait longer than the client's limit.", "To Do", "high", sam, []string{"api"}},
		{"Task", "Apply migration 0148 to staging", "The release candidate needs it. Review the lock it takes first.", "In Progress", "highest", sam, []string{"database"}},
		{"Task", "Restart app-02 for its kernel update", "Announce it in the staging channel first.", "To Do", "medium", robin, []string{"servers"}},
		{"Task", "Free space on db-01", "The disk is over the warning limit. Old report tables can go to the archive.", "To Do", "high", robin, []string{"servers", "database"}},
		{"Bug", "Product images load slowly on phones", "", "Done", "medium", alex, []string{"web"}},
	} {
		in := object{"projectId": s.ids["project"], "typeId": types[x.typ], "summary": x.summary, "description": x.description, "priority": x.priority, "assigneeId": x.who, "labels": x.labels}
		if x.typ == "Story" {
			in["parentId"] = epic
		}
		out, err := s.post("/api/work/issues", in)
		if err != nil {
			return err
		}
		id, _ := out["id"].(string)
		if x.typ == "Epic" {
			epic = id
		} else {
			sprint = append(sprint, id)
		}
		if x.status != "To Do" {
			if _, err = s.post("/api/work/issues/"+id+"/transition", object{"statusId": statuses["In Progress"]}); err != nil {
				return err
			}
		}
		if x.status == "Done" {
			if _, err = s.post("/api/work/issues/"+id+"/transition", object{"statusId": statuses["Done"]}); err != nil {
				return err
			}
		}
		if err = s.exec(`UPDATE work_issues SET created_at=$2 WHERE id=$1`, id, s.ago(time.Duration(20-2*i)*24*time.Hour)); err != nil {
			return err
		}
		if i == 4 {
			if _, err = s.post("/api/work/issues/"+id+"/comments", object{"body": "The lock is short: under a second on a copy of the data."}); err != nil {
				return err
			}
		}
	}
	if err = s.make("board", "/api/work/boards", object{"projectId": s.ids["project"], "name": "Shop Sprint", "kind": "scrum"}); err != nil {
		return err
	}
	dates := object{"name": "Sprint 12", "goal": "The new checkout works on staging.", "startsOn": s.ago(4 * 24 * time.Hour).Format("2006-01-02"), "endsOn": s.now.Add(10 * 24 * time.Hour).Format("2006-01-02")}
	if err = s.make("sprint", "/api/work/boards/"+s.ids["board"]+"/sprints", dates); err != nil {
		return err
	}
	if _, err = s.post("/api/work/sprints/"+s.ids["sprint"]+"/issues", object{"add": sprint}); err != nil {
		return err
	}
	dates["version"] = 1
	_, err = s.post("/api/work/sprints/"+s.ids["sprint"]+"/start", dates)
	return err
}

func (s *seeder) docs() error {
	if err := s.make("space", "/api/docs/spaces", object{"name": "Operations Handbook", "key": "ops", "description": "How the example shop is run.", "visibility": "internal"}); err != nil {
		return err
	}
	for _, p := range []struct{ title, body string }{
		{"Welcome", "# Welcome\n\nThis is sample documentation in a demo of WeManageIt. Everything here is invented.\n\n- **Servers**: five, from `edge-01` to `backup-01`\n- **Stacks**: the shop, its staging copy, the databases and the proxy\n\nStart with *How We Deploy*.\n"},
		{"How We Deploy", "# How We Deploy\n\n1. Merge to the release branch.\n2. The new version reaches **staging** by itself.\n3. Check the status page and the staging board.\n4. Deploy the `shop` Stack.\n\n> A deploy waits while a change freeze is on.\n"},
		{"Database Maintenance", "# Database Maintenance\n\nEvery Sunday from 02:00 to 03:00 UTC. Checks are silenced during that hour.\n\n| Task | Usual time |\n|---|---|\n| Vacuum | 12 minutes |\n| Backup check | 8 minutes |\n"},
	} {
		if err := s.make("doc/"+p.title, "/api/docs/pages", object{"spaceId": s.ids["space"], "title": p.title, "body": p.body}); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) dashboards() error {
	if err := s.make("dashboard", "/api/dashboards", object{"name": "Operations", "description": "What needs attention now.", "template": "operator-home"}); err != nil {
		return err
	}
	if err := s.make("dashboard/host", "/api/dashboards", object{"name": "Server Health", "template": "host-health"}); err != nil {
		return err
	}
	start := s.now.Truncate(24 * time.Hour).Add(5 * 24 * time.Hour)
	return s.make("freeze", "/api/changes/freezes", object{"title": "Seasonal sale", "description": "No deploys while the sale runs.", "enabled": true, "mode": "approval", "appliesTo": "all", "deferred": "wait",
		"schedule": object{"strategy": "single", "active": true, "starts": start, "ends": start.Add(72 * time.Hour), "timezone": "UTC"},
		"scope":    object{"tags": []string{"production"}}, "classes": []string{"deploys", "updates"}, "approval": object{"roles": []string{"admin"}, "expiresHours": 24, "passMinutes": 60}, "override": object{"allowed": true, "maxMinutes": 60}})
}

func (s *seeder) costs() error {
	month := s.ago(120 * 24 * time.Hour).Format("2006-01")
	for _, h := range []struct{ server, amount string }{{"edge-01", "12.00"}, {"app-01", "189.00"}, {"app-02", "189.00"}, {"db-01", "245.00"}, {"backup-01", "96.00"}} {
		if _, err := s.post("/api/costs/manual", object{"name": h.server + " rental", "category": "Hosting", "targetKind": "server", "target": demoID("server", h.server), "amount": object{"amount": h.amount, "currency": "EUR"}, "cadence": "monthly", "starts": month}); err != nil {
			return err
		}
	}
	_, err := s.post("/api/costs/budgets", object{"name": "All Infrastructure", "scopeKind": "all", "amount": object{"amount": "800.00", "currency": "EUR"}, "warnAt": 80, "alertAt": 100, "enabled": true})
	return err
}

func (s *seeder) backups() error {
	repo, owner := demoID("repository", "offsite"), demoID("user", "alex")
	if err := s.exec(`INSERT INTO backup_repositories(id,name,url,password,kind,check_state,checked_at,size_bytes,uncompressed_bytes,measured_snapshots,measured_at,verify_status,verified_at) VALUES($1,'Offsite','rest:https://backup.example.com/shop',$5,'rest','ok',$2,$3,$4,28,$2,'ok',$2)`,
		repo, s.ago(6*time.Hour), int64(412)<<30, int64(1360)<<30, s.vault.Seal("")); err != nil {
		return err
	}
	for _, p := range []struct {
		name, server, path string
		added              int64
	}{{"Databases", "db-01", "/var/lib/postgresql", 3 << 30}, {"Shop Files", "app-01", "/srv/shop", 180 << 20}} {
		id := demoID("backup-policy", p.name)
		definition := object{"sources": []object{{"name": "files", "kind": "path", "paths": []string{p.path}}}, "excludes": []string{}, "hooks": []object{}, "retention": object{"keepDaily": 14, "keepWeekly": 8}}
		if err := s.exec(`INSERT INTO backup_policies(id,name,environment_id,enabled,definition,schedule,timezone,owner_id,created_at) VALUES($1,$2,$3,true,$4,'0 1 * * *','UTC',$5,$6)`,
			id, p.name, demoID("server", p.server), definition, owner, s.ago(100*24*time.Hour)); err != nil {
			return err
		}
		if err := s.exec(`INSERT INTO backup_policy_repositories(policy_id,repository_id,priority) VALUES($1,$2,0)`, id, repo); err != nil {
			return err
		}
		for d := range 14 {
			run, at, status, problem := demoID("backup-run", fmt.Sprint(p.name, d)), s.ago(time.Duration(d)*24*time.Hour+6*time.Hour), "succeeded", ""
			if d == 4 && p.server == "app-01" {
				status, problem = "failed", "Offsite did not answer within 30 seconds"
			}
			if err := s.exec(`INSERT INTO backup_runs(id,policy_id,trigger,status,error,started_at,finished_at) VALUES($1,$2,'schedule',$3,$4,$5,$6)`, run, id, status, problem, at, at.Add(time.Duration(6+d%3)*time.Minute)); err != nil {
				return err
			}
			if status != "succeeded" {
				continue
			}
			if err := s.exec(`INSERT INTO backup_snapshots(id,repository_key,repository_id,repository_name,snapshot,time,host,paths,tags,bytes,files,added,policy_id,policy_name,source,run_id,provenance,repository_url)
 VALUES($1,'offsite',$2,'Offsite',$3,$4,$5,$6,'[]',$7,$8,$9,$10,$11,'files',$12,'run','rest:https://backup.example.com/shop')`,
				demoID("snapshot", fmt.Sprint(p.name, d)), repo, digestOf(fmt.Sprint(p.name, d)), at, p.server, []string{p.path}, p.added*14, 48210, p.added, id, p.name, run); err != nil {
				return err
			}
		}
	}
	return nil
}

// vulnerabilities are invented: their advisory IDs exist in no database.
func (s *seeder) vulnerabilities() error {
	for _, a := range []struct {
		image, server, resource, project string
		findings                         []struct{ id, pkg, installed, fixed, severity, title string }
	}{
		{"registry.example.com/shop/api:4.12.0", "app-01", "shop-api-1", "shop", []struct{ id, pkg, installed, fixed, severity, title string }{
			{"DEMO-2026-0001", "example-tls", "3.0.14", "3.0.16", "critical", "Example: a crafted certificate stops the service"},
			{"DEMO-2026-0002", "example-json", "1.8.2", "1.8.4", "high", "Example: very deep input uses too much memory"},
			{"DEMO-2026-0003", "example-zip", "2.1.0", "", "medium", "Example: a long file name is cut off"},
		}},
		{"nginx:1.29-alpine", "edge-01", "proxy-landing-1", "proxy", []struct{ id, pkg, installed, fixed, severity, title string }{
			{"DEMO-2026-0004", "example-xml", "2.13.1", "2.13.3", "medium", "Example: an external entity is read"},
		}},
	} {
		id, env := demoID("artifact", a.image), demoID("server", a.server)
		if err := s.exec(`INSERT INTO vuln_artifacts(id,kind,identity,platform,name,sbom,format,generator,components) VALUES($1,'image',$2,'linux/amd64',$3,'','cyclonedx','sample data',$4)`, id, "sha256:"+digestOf(a.image), a.image, 184); err != nil {
			return err
		}
		if err := s.exec(`INSERT INTO vuln_links(artifact_id,environment_id,kind,resource,reference,running,project) VALUES($1,$2,'container',$3,$4,true,$5)`, id, env, a.resource, a.image, a.project); err != nil {
			return err
		}
		if err := s.exec(`INSERT INTO vuln_coverage(environment_id,scanned_at,scope,images,sboms) VALUES($1,$2,'containers',4,4)`, env, s.ago(7*time.Hour)); err != nil {
			return err
		}
		if err := s.exec(`INSERT INTO vuln_scans(id,artifact_id,scanner,scanner_version,status,findings,at) VALUES($1,$2,'grype','sample data','ok',$3,$4)`, demoID("scan", a.image), id, len(a.findings), s.ago(7*time.Hour)); err != nil {
			return err
		}
		score := map[string]float32{"critical": 9.8, "high": 7.5, "medium": 5.3}
		for i, f := range a.findings {
			if err := s.exec(`INSERT INTO vuln_findings(id,artifact_id,advisory,package,ecosystem,installed,fixed,status,severity,score,title,source,scanners,first_seen,last_seen,priority,bucket) VALUES($1,$2,$3,$4,'apk',$5,$6,'affected',$7,$8,$9,'sample data',ARRAY['grype'],$10,$11,$12,$13)`,
				demoID("finding", f.id), id, f.id, f.pkg, f.installed, f.fixed, f.severity, score[f.severity], f.title, s.ago(time.Duration(9+i)*24*time.Hour), s.ago(7*time.Hour), int(score[f.severity]*10), map[string]string{"critical": "now", "high": "soon"}[f.severity]); err != nil {
				return err
			}
		}
	}
	return nil
}

// warm reads every list once while the database still takes writes: many
// areas make their default settings, or a row for the person asking, the
// first time somebody looks.
func (s *seeder) warm() error {
	for _, op := range api.AuthOperations() {
		if op.Method == http.MethodGet && allowed[op.Path] && !strings.Contains(op.Path, "{") {
			// Some answer an error without a parameter; only the side effect counts.
			_, _ = call(s.ctx, s.app.Handler, op.Method, op.Path, nil)
		}
	}
	return s.ctx.Err()
}

// audit replaces what making the sample data recorded with a few entries
// that read like a week's work.
func (s *seeder) audit() error {
	if err := s.exec(`DELETE FROM audit`); err != nil {
		return err
	}
	for _, e := range []struct {
		actor, action, resource, outcome string
		ago                              time.Duration
	}{
		{"robin", "stack.restart", "proxy", "success", 5 * 24 * time.Hour}, {"alex", "stack.deploy", "shop", "failure", 53 * time.Hour}, {"alex", "stack.deploy", "shop", "success", 50 * time.Hour},
		{"jo", "auth.login", "jo", "success", 27 * time.Hour}, {"sam", "stack.deploy", "shop-staging", "success", 97 * time.Minute}, {"sam", "incident.acknowledge", "Staging API fails its health check", "success", 91 * time.Minute},
	} {
		if err := s.exec(`INSERT INTO audit(actor,actor_id,action,resource,outcome,created_at) VALUES($1,$2,$3,$4,$5,$6)`, e.actor, demoID("user", e.actor), e.action, e.resource, e.outcome, s.ago(e.ago)); err != nil {
			return err
		}
	}
	return nil
}
